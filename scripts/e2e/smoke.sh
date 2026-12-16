# Shared fixture and assertions for the local Kubernetes smoke-test backends.
# The caller provides kube, guest_registry_reachable, step, die, and the cluster settings.
# Every project a run creates has a slug starting with $project_slug, so the
# backends can clean up its namespaces and images by that prefix.

images=(
    canette-api:apps/api/Dockerfile
    canette-ui:apps/ui/Dockerfile
    canette-builder:apps/builder/Dockerfile
    canette-builder-git-init:apps/builder/images/git-init/Dockerfile
    canette-builder-image-build:apps/builder/images/image-build/Dockerfile
    canette-controller:apps/controller/Dockerfile
    canette-logstreamer:apps/logstreamer/Dockerfile
    canette-authgate:apps/authgate/Dockerfile
)

init_smoke_run() {
    run_id="$(openssl rand -hex 4)"
    namespace="canette-e2e-$run_id"
    tag="git-${sha:0:12}-$run_id"
    project_slug="smoke-$run_id"
    app_slug=hello
    app_host="$app_slug-$project_slug.$domain"
    git_host="fixture-git.$namespace.svc.cluster.local"
    marker="canette-e2e-$run_id"
    work="$(mktemp -d "${TMPDIR:-/tmp}/canette-e2e.XXXXXXXX")"
    release_created=false
    project_id=''
    deployment_id=''
    account_created=false
    stage=setup
}

https() {
    local host="$1"
    shift
    curl --silent --show-error --noproxy '*' --connect-timeout 5 --max-time 25 \
        --cacert "$ca" --resolve "$host:443:$node_ip" "$@"
}

api() {
    local method="$1" path="$2" code
    shift 2
    code="$(https "$ui_host" --request "$method" --header "Origin: https://$ui_host" \
        --cookie "$cookie" --cookie-jar "$cookie" --output "$work/response.json" \
        --write-out '%{http_code}' "$@" "https://$ui_host$path")" || return
    if [[ "$code" != 2?? ]]; then
        printf '%s %s returned HTTP %s\n' "$method" "$path" "$code" >&2
        jq -r '[.code, .error, .message] | map(select(type == "string")) | join(" ")' "$work/response.json" >&2 || true
        return 1
    fi
    cat "$work/response.json"
}

post_json() {
    api POST "$1" --header 'Content-Type: application/json' --data-binary @-
}

retry() {
    local timeout="$1"
    shift
    local deadline=$((SECONDS + timeout))
    until "$@"; do
        (( SECONDS < deadline )) || return 1
        sleep 3
    done
}

run_canette_smoke() {
    install_canette
    create_git_fixture
    deploy_fixture_app
    if "${railpack:-false}"; then
        check_railpack_frontend
        check_hardened_workload
    fi
    if "${scan:-false}"; then
        check_scan_results
    fi
    check_build_egress
}

# scan_values enables Trivy scanning for --scan. Not mandatory, so the
# deployment goes live whatever the scan finds.
scan_values() {
    if "${scan:-false}"; then
        printf '%s\n' --set-string security.scan.provider=trivy --set-string security.scan.enabled=true
    fi
}

# fixture_egress is the buildkit.extraEgress rule that lets build Jobs clone
# from the in-cluster Git fixture: the documented recipe for a Git server in
# the cluster. Without it the build-jobs NetworkPolicy blocks the clone.
fixture_egress() {
    jq -cn --arg ns "$namespace" '[{
        to: [{namespaceSelector: {matchLabels: {"kubernetes.io/metadata.name": $ns}},
              podSelector: {matchLabels: {app: "fixture-git"}}}],
        ports: [{protocol: "TCP", port: 2222}]
    }]'
}

# check_build_egress checks the build-jobs NetworkPolicy directly. A probe pod
# labelled like a build Job reaches the Git fixture (allowed by
# buildkit.extraEgress) but not a listener on a private pod address, which an
# unlabelled probe does reach, so a block isn't mistaken for a broken target.
# Each target gets about 30 seconds before it counts as blocked: on K3s, a pod
# that has only just started may not be reachable yet.
# K3s enforces NetworkPolicy through its embedded kube-router.
check_build_egress() {
    stage=build-egress
    if [[ "${network_policy_enforced:-true}" != true ]]; then
        printf 'SKIP build Job egress check: this backend'"'"'s CNI may not enforce NetworkPolicy\n'
        return
    fi
    step 'Checking the build Job egress policy'
    local build_ns="$namespace-build" target="egress-target.$namespace.svc.cluster.local"
    kube -n "$namespace" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Service
metadata:
  name: egress-target
spec:
  selector:
    app: egress-target
  ports:
    - port: 8080
---
apiVersion: v1
kind: Pod
metadata:
  name: egress-target
  labels:
    app: egress-target
spec:
  automountServiceAccountToken: false
  containers:
    - name: listen
      image: alpine:3.23
      command: [/bin/sh, -ec, 'apk add --no-cache netcat-openbsd >/dev/null; exec nc -lk 8080']
      readinessProbe:
        tcpSocket:
          port: 8080
YAML
    kube -n "$namespace" wait --for=condition=Ready pod/egress-target --timeout=120s >/dev/null ||
        die 'The egress test listener did not start.'

    # probe <name> <builder label: true|false> prints "<host:port>=open|blocked" lines.
    probe() {
        local name="$1" labelled="$2" labels=''
        [[ "$labelled" == true ]] && labels='canette.dev/component: builder'
        kube -n "$build_ns" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $name
  labels:
    app: egress-probe
    $labels
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  containers:
    - name: probe
      image: alpine:3.23
      command:
        - /bin/sh
        - -c
        - |
          apk add --no-cache netcat-openbsd >/dev/null || exit 1
          for t in $target:8080 fixture-git.$namespace.svc.cluster.local:2222; do
            r=blocked
            for i in 1 2 3 4 5 6; do
              if nc -z -w 5 "\${t%:*}" "\${t##*:}"; then r=open; break; fi
              sleep 1
            done
            echo "\$t=\$r"
          done
YAML
        kube -n "$build_ns" wait --for=jsonpath='{.status.phase}'=Succeeded "pod/$name" --timeout=180s >/dev/null ||
            die "The egress probe $name did not finish."
        kube -n "$build_ns" logs "$name" | tee -a "$work/build-egress.log"
        kube -n "$build_ns" delete pod "$name" --wait=false >/dev/null
    }
    local open_result builder_result
    open_result="$(probe "egress-open-$run_id" false)"
    builder_result="$(probe "egress-builder-$run_id" true)"
    kube -n "$namespace" delete pod/egress-target service/egress-target --wait=false >/dev/null

    [[ "$open_result" == *"$target:8080=open"* ]] ||
        die 'An unlabelled pod in the build namespace could not reach the egress test listener.'
    [[ "$builder_result" == *"$target:8080=blocked"* ]] ||
        die 'A build Job pod reached a private pod address: the build-jobs NetworkPolicy is not enforced.'
    [[ "$builder_result" == *"fixture-git.$namespace.svc.cluster.local:2222=open"* ]] ||
        die 'A build Job pod could not reach the Git fixture allowed by buildkit.extraEgress.'
    printf 'PASS build Job egress: private addresses blocked, buildkit.extraEgress allowed\n'
}

install_canette() {
    stage=install
    step "Installing Canette in $namespace"
    kube create namespace "$namespace" --dry-run=client -o json |
        jq --arg label "$infra_label" '.metadata.labels[$label] = "run"' | kube create -f -
    release_created=true
    helm --kubeconfig "$kubeconfig" install "$release" "$chart_dir" \
        -n "$namespace" --wait --timeout 8m \
        --set-string "domain=$domain" --set-string "ui.hostname=$ui_host" \
        --set-string "controller.gateway.name=$gateway_name" \
        --set-string "controller.gateway.namespace=$gateway_namespace" \
        --set-string "image.repo=$image_repo" --set-string "image.tag=$tag" \
        --set-string postgres.persistence.size=1Gi --set-string registry.persistence.size=2Gi \
        --set-json "buildkit.extraEgress=$(fixture_egress)" \
        $(scan_values) \
        2>&1 | tee "$work/helm.log"
    kube -n "$namespace" wait '--for=jsonpath={.status.phase}=Bound' \
        pvc/postgres-data pvc/registry-data --timeout=60s

    registry_reachable() {
        [[ "$(https "$registry_host" -o /dev/null -w '%{http_code}' "https://$registry_host/v2/" 2>/dev/null)" == 401 ]]
    }
    retry 90 registry_reachable || die 'The host did not reach the authenticated registry over HTTPS.'
    retry 30 guest_registry_reachable || die 'The Kubernetes node could not resolve or verify the registry HTTPS endpoint.'
    retry 60 api GET /api/v1/signup-settings >/dev/null || die 'The UI HTTPS route did not proxy requests to the API.'
}

create_git_fixture() {
    stage=git-fixture
    step 'Creating a local Git repository and SSH service'
    mkdir "$work/fixture"
    local fixture_files=(Dockerfile index.html canette.yaml)
    if "${railpack:-false}"; then
        # No Dockerfile, so railpack plans and builds the app: a Node server
        # with no dependencies that serves index.html on the injected PORT.
        fixture_files=(package.json server.js index.html canette.yaml)
        cat >"$work/fixture/package.json" <<'JSON'
{
  "name": "canette-e2e-fixture",
  "version": "1.0.0",
  "private": true,
  "engines": { "node": "22" },
  "scripts": { "start": "node server.js" }
}
JSON
        cat >"$work/fixture/server.js" <<'JS'
const http = require("node:http")
const fs = require("node:fs")
const path = require("node:path")

const body = fs.readFileSync(path.join(__dirname, "index.html"))
http
  .createServer((req, res) => {
    res.writeHead(200, { "Content-Type": "text/plain" })
    res.end(body)
  })
  .listen(Number(process.env.PORT || 8080))
JS
    elif "${scan:-false}"; then
        # An old Alpine release has OS-package vulnerabilities with fixes
        # published since, so the scan has findings to store.
        # Alpine's busybox has no httpd, so take the busybox image's. It must
        # keep the name busybox: busybox picks the applet from its own name.
        cat >"$work/fixture/Dockerfile" <<'DOCKERFILE'
FROM alpine:3.19.0
COPY --from=busybox:1.37.0-musl /bin/busybox /usr/local/bin/busybox
COPY index.html /www/index.html
EXPOSE 8080
CMD ["/usr/local/bin/busybox", "httpd", "-f", "-p", "8080", "-h", "/www"]
DOCKERFILE
    else
        cat >"$work/fixture/Dockerfile" <<'DOCKERFILE'
FROM busybox:1.37.0
COPY index.html /www/index.html
EXPOSE 8080
CMD ["httpd", "-f", "-p", "8080", "-h", "/www"]
DOCKERFILE
    fi
    printf '%s\n' "$marker" >"$work/fixture/index.html"
    # A readiness probe, so a fixture that doesn't serve fails the rollout
    # instead of going live and crash-looping.
    cat >"$work/fixture/canette.yaml" <<'YAML'
healthcheck:
  path: /
  initial_delay: 1
  period: 2
YAML
    if "${railpack:-false}"; then
        # The hardened-mode recipe for railpack apps from the docs
        # (security/hardened-mode.mdx), checked by check_hardened_workload.
        cat >>"$work/fixture/canette.yaml" <<'YAML'
security:
  hardened: true
env:
  HOME: /tmp
YAML
    fi
    git -C "$work/fixture" init -q -b main
    git -C "$work/fixture" add "${fixture_files[@]}"
    git -C "$work/fixture" -c user.name='Canette E2E' -c user.email=fixture@example.test \
        -c commit.gpgsign=false commit -qm "Canette E2E fixture $run_id"
    fixture_sha="$(git -C "$work/fixture" rev-parse HEAD)"
    git -C "$work/fixture" bundle create "$work/fixture.bundle" main
    ssh-keygen -q -t ed25519 -N '' -f "$work/ssh-host"
    ssh-keygen -q -t ed25519 -N '' -f "$work/ssh-client"
    awk -v host="[$git_host]:2222" '{print host, $1, $2}' "$work/ssh-host.pub" >"$work/known_hosts"
    kube -n "$namespace" create configmap fixture-repository --from-file="source.bundle=$work/fixture.bundle"
    kube -n "$namespace" create secret generic fixture-ssh \
        --from-file="host=$work/ssh-host" --from-file="authorized_keys=$work/ssh-client.pub"
    kube -n "$namespace" apply -f - <<'YAML'
apiVersion: v1
kind: Service
metadata:
  name: fixture-git
spec:
  selector:
    app: fixture-git
  ports:
    - name: ssh
      port: 2222
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: fixture-git
spec:
  replicas: 1
  selector:
    matchLabels:
      app: fixture-git
  template:
    metadata:
      labels:
        app: fixture-git
    spec:
      automountServiceAccountToken: false
      containers:
        - name: sshd
          image: alpine:3.23
          command:
            - /bin/sh
            - -ec
            - |
              apk add --no-cache git openssh-server
              adduser -D -h /home/git git
              passwd -d git
              mkdir -p /run/sshd
              mkdir -m 700 /home/git/.ssh
              install -m 600 /keys/authorized_keys /home/git/.ssh/authorized_keys
              git clone --bare /fixture/source.bundle /home/git/fixture.git
              chown -R git:git /home/git
              chmod go-w /home/git
              install -m 600 /keys/host /run/fixture-host-key
              exec /usr/sbin/sshd -D -e -f /dev/null -o Port=2222 \
                -o HostKey=/run/fixture-host-key -o AuthorizedKeysFile=.ssh/authorized_keys \
                -o AllowUsers=git -o PermitRootLogin=no -o PasswordAuthentication=no \
                -o KbdInteractiveAuthentication=no -o DisableForwarding=yes \
                -o 'ForceCommand=git upload-pack /home/git/fixture.git'
          readinessProbe:
            tcpSocket:
              port: 2222
          volumeMounts:
            - name: repository
              mountPath: /fixture
              readOnly: true
            - name: keys
              mountPath: /keys
              readOnly: true
      volumes:
        - name: repository
          configMap:
            name: fixture-repository
        - name: keys
          secret:
            secretName: fixture-ssh
YAML
    kube -n "$namespace" rollout status deployment/fixture-git --timeout=180s
}

deploy_fixture_app() {
    stage=canette-api
    step 'Signing in and triggering a Git deployment through the Canette API'
    email="e2e-$run_id@example.test"
    password="Canette!$(openssl rand -hex 16)"
    jq -n --arg email "$email" --arg password "$password" \
        '{name:"Canette E2E",email:$email,password:$password}' | post_json /api/auth/sign-up/email >/dev/null
    account_created=true
    jq -n --arg email "$email" --arg password "$password" \
        '{email:$email,password:$password}' | post_json /api/auth/sign-in/email >/dev/null

    team_id="$(api GET /api/v1/teams | jq -er '.[0].id')"
    project_id="$(jq -n --arg teamId "$team_id" --arg slug "$project_slug" \
        '{teamId:$teamId,name:"Smoke test",slug:$slug}' | post_json /api/v1/projects | jq -er .id)"
    credential_id="$(jq -n --rawfile key "$work/ssh-client" --rawfile hosts "$work/known_hosts" \
        '{name:"Local fixture",provider:"generic",type:"ssh_key",value:$key,sshKnownHosts:$hosts}' |
        post_json "/api/v1/teams/$team_id/credentials" | jq -er .id)"
    git_url="ssh://git@$git_host:2222/home/git/fixture.git"
    app_id="$(jq -n --arg slug "$app_slug" --arg gitUrl "$git_url" --arg credential "$credential_id" \
        '{name:"Hello",slug:$slug,sourceType:"git",deploymentType:"web",gitUrl:$gitUrl,gitBranch:"main",gitCredentialId:$credential,port:8080}' |
        post_json "/api/v1/projects/$project_id/apps" | jq -er .id)"
    deployment_id="$(printf '{}\n' | post_json "/api/v1/apps/$app_id/deployments" | jq -er .id)"

    stage=deployment
    step "Waiting for deployment $deployment_id"
    # A railpack build downloads its frontend, base images and Node.
    local wait_minutes=7
    "${railpack:-false}" && wait_minutes=15
    "${scan:-false}" && wait_minutes=$((wait_minutes + 10))
    deadline=$((SECONDS + wait_minutes * 60))
    previous=''
    while (( SECONDS < deadline )); do
        api GET "/api/v1/apps/$app_id/deployments" |
            jq -ce --arg id "$deployment_id" '.items[] | select(.id == $id)' >"$work/deployment.json"
        status="$(jq -er .status "$work/deployment.json")"
        if [[ "$status" != "$previous" ]]; then
            printf '  %s\n' "$status"
            previous="$status"
        fi
        case "$status" in
            live) break ;;
            failed|stopped) die "$(jq -r '.errorMessage // .status' "$work/deployment.json")" ;;
        esac
        sleep 3
    done
    [[ "$previous" == live ]] || die "Deployment did not reach live within $wait_minutes minutes."
    digest="$(jq -er --arg sha "$fixture_sha" '
        select(.commitSha == $sha) | .imageDigest | select(test("^sha256:[a-f0-9]{64}$"))
    ' "$work/deployment.json")" || die 'The deployment did not report the fixture commit and a built image digest.'

    stage=https-assertion
    step 'Verifying the workload image and public HTTPS response'
    app_namespace="$(kube get namespace -l "canette.dev/project-id=$project_id" -o json |
        jq -er '.items | select(length == 1) | .[0].metadata.name')"
    kube -n "$app_namespace" get pods -l "canette.dev/deployment=$deployment_id" -o json |
        jq -e --arg image "$registry_host/$project_slug/$app_slug@$digest" '
            any(.items[];
                . as $pod
                | any(.spec.containers[] | select(.image == $image) | .name;
                    . as $name
                    | any($pod.status.containerStatuses[]?;
                        .name == $name and .ready == true and (.imageID | length > 0))))
        ' >/dev/null || die 'No ready pod is running the candidate app image from the bundled registry.'
    live_url="https://$app_host"
    live_url_reported() {
        [[ "$(api GET "/api/v1/apps/$app_id" | jq -r '.liveUrl // ""')" == "$live_url" ]]
    }
    retry 30 live_url_reported || die "Canette did not report the expected live URL $live_url."
    fixture_responds() {
        local body
        body="$(https "$app_host" --fail "$live_url" 2>/dev/null)" && [[ "$body" == "$marker" ]]
    }
    retry 60 fixture_responds || die "HTTPS response never matched the fixture at $live_url."
    printf '\nPASS %s deployed fixture %s at %s\n' "$sha" "$fixture_sha" "$live_url"
}

# check_railpack_frontend checks that the build used the railpack frontend
# pinned to the CLI version in the image-build Dockerfile, not :latest.
check_railpack_frontend() {
    stage=railpack
    step 'Checking the railpack frontend version'
    local version want
    version="$(git -C "$repo" show "$sha:apps/builder/images/image-build/Dockerfile" | sed -n 's/^ARG RAILPACK_VERSION=//p')"
    [[ -n "$version" ]] || die 'No RAILPACK_VERSION in the image-build Dockerfile.'
    want="ghcr.io/railwayapp/railpack-frontend:v$version"
    api GET "/api/v1/deployments/$deployment_id/logs" >"$work/build-logs.json" ||
        die 'The API did not return the build log.'
    jq -e --arg line "Using railpack frontend $want" 'any(.items[]; .line | contains($line))' \
        "$work/build-logs.json" >/dev/null ||
        die "The build log does not show the pinned frontend $want."
    printf 'PASS railpack %s built the fixture with %s\n' "$version" "$want"
}

# check_hardened_workload checks that the railpack fixture, which serves its
# marker (checked by deploy_fixture_app), runs with the hardened-mode settings
# its canette.yaml asks for: the docs' recipe for railpack apps.
check_hardened_workload() {
    stage=hardened
    step 'Checking the railpack fixture runs in hardened mode'
    kube -n "$app_namespace" get pods -l "canette.dev/deployment=$deployment_id" -o json >"$work/hardened-pods.json"
    jq -e --arg app "$app_slug" '
        .items | length > 0 and all(.[];
            .spec.securityContext.fsGroup == 10001
            and any(.spec.containers[]; .name == $app
                and .securityContext.readOnlyRootFilesystem == true
                and .securityContext.runAsNonRoot == true
                and .securityContext.runAsUser == 10001
                and .securityContext.runAsGroup == 10001
                and .securityContext.capabilities.drop == ["ALL"]
                and any(.volumeMounts[]?; .mountPath == "/tmp")))
    ' "$work/hardened-pods.json" >/dev/null ||
        die 'The fixture pods do not run with the hardened-mode security context.'
    printf 'PASS hardened mode: railpack fixture serves as UID 10001 with a read-only root filesystem\n'
}

# check_scan_results checks that the fixture's scan stored a verdict and
# findings: the old Alpine base has OS-package vulnerabilities with fixes.
# With --railpack it only requires a stored verdict, and prints the fixable
# counts per class to compare railpack versions.
check_scan_results() {
    stage=scan
    step 'Checking the stored image scan results'
    local scan_status
    scan_status="$(jq -r '.scanStatus // ""' "$work/deployment.json")"
    case "$scan_status" in
        pass|fail) ;;
        error) die 'The image scan errored. The build log has the Trivy output.' ;;
        *) die "The deployment has no scan result (scanStatus: ${scan_status:-none})." ;;
    esac
    jq -e '.scanSummary | .fixInfo == true and (.fixable | type == "object") and (.threshold | type == "string")' \
        "$work/deployment.json" >/dev/null || die 'The scan summary lacks fixable counts.'
    api GET "/api/v1/deployments/$deployment_id/scan" >"$work/scan.json" ||
        die 'The API did not return the stored scan findings.'
    if "${railpack:-false}"; then
        local counts
        counts="$(jq -r '
            def count(c): [.findings[] | select(.class == c)] as $f
                | "\($f | length) (\([$f[] | select((.fixed // "") != "")] | length) fixable)";
            "\(.total) findings; base image \(count("os-pkgs")), app dependencies \(count("lang-pkgs"))"
        ' "$work/scan.json")"
        printf 'PASS image scan: %s, %s\n' "$scan_status" "$counts"
        # In GitHub Actions, show the counts on the run page, so a railpack
        # bump PR can be compared with main without reading the log.
        if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
            printf '### Image scan (railpack %s)\n\n%s: %s\n' \
                "$(git -C "$repo" show "$sha:apps/builder/images/image-build/Dockerfile" | sed -n 's/^ARG RAILPACK_VERSION=//p')" \
                "$scan_status" "$counts" >>"$GITHUB_STEP_SUMMARY"
        fi
        return
    fi
    jq -e '
        .fixInfo == true and .total > 0 and (.findings | length > 0)
        and any(.findings[]; .class == "os-pkgs" and (.fixed // "") != "" and (.id | length > 0) and (.pkg | length > 0))
    ' "$work/scan.json" >/dev/null ||
        die 'The stored findings do not include a fixable OS-package vulnerability from the Alpine base.'
    printf 'PASS image scan: %s, %s\n' "$scan_status" "$(jq -r '
        "\(.total) findings, \([.findings[] | select((.fixed // "") != "")] | length) fixable"' "$work/scan.json")"
}

# run_lifecycle_tests runs the Go lifecycle scenarios (tests/lifecycle) against
# the release the smoke test installed, using its account and Git fixture.
run_lifecycle_tests() {
    stage=lifecycle
    step 'Running the lifecycle scenarios'
    local run_env="$work/lifecycle-env.json"
    jq -n \
        --arg kubeconfig "$kubeconfig" --arg release "$release" --arg releaseNamespace "$namespace" \
        --arg chartDir "$chart_dir" --arg domain "$domain" --arg uiHost "$ui_host" --arg nodeIP "$node_ip" \
        --arg caFile "$ca" --arg email "$email" --arg password "$password" --arg teamID "$team_id" \
        --arg credentialID "$credential_id" --arg gitURL "$git_url" --arg projectSlugPrefix "$project_slug" \
        --arg gatewayName "$gateway_name" --arg gatewayNamespace "$gateway_namespace" \
        '$ARGS.named' >"$run_env"
    local args=(test -tags lifecycle -count=1 -timeout "${LIFECYCLE_TIMEOUT:-90m}" -v)
    [[ -z "${LIFECYCLE_RUN:-}" ]] || args+=(-run "$LIFECYCLE_RUN")
    (cd "$repo/tests/lifecycle" && LIFECYCLE_ENV="$run_env" go "${args[@]}" ./...) 2>&1 |
        tee "$work/lifecycle.log"
    printf '\nPASS %s lifecycle scenarios\n' "$sha"
}

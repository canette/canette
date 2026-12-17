#!/usr/bin/env bash
# Build each railpack fixture in tests/fixtures/railpack with the railpack and
# BuildKit versions canette ships, the way canette-build does, and check that
# it serves when run with the hardened-mode recipe from its canette.yaml.
set -euo pipefail

usage() {
    cat <<'USAGE'
Usage: scripts/e2e/railpack-hardened.sh [STACK...]

Builds the fixtures in tests/fixtures/railpack (all of them, or the STACKs
named) with the railpack and BuildKit versions pinned in
apps/builder/images/image-build/Dockerfile: railpack prepare, then buildctl
with the pinned railpack frontend, as canette-build does. Each image then runs
with its canette.yaml hardened-mode settings, the same as the controller
applies them: read-only root filesystem, the recipe's user (default 10001) as
UID and GID, all capabilities dropped, no privilege escalation, a tmpfs for
each writable path (default /tmp), PORT and the recipe's env. A fixture passes
when GET / answers with canette-hardened-<stack>.

Requires Linux (x86_64 or arm64) with Docker that can run a privileged
container (for buildkitd), curl and yq (mikefarah, v4). Downloads the railpack
and buildctl release binaries. In GitHub Actions, the results also go to the
job summary.
USAGE
}

die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*" >&2; }

for arg in "$@"; do
    case "$arg" in
        --help|-h) usage; exit 0 ;;
        -*) usage >&2; exit 2 ;;
    esac
done

[[ "$(uname -s)" == Linux ]] || die 'Run this script on Linux.'
case "$(uname -m)" in
    x86_64|amd64) rp_arch=x86_64 bk_arch=amd64 ;;
    aarch64|arm64) rp_arch=arm64 bk_arch=arm64 ;;
    *) die "Unsupported CPU: $(uname -m)" ;;
esac
for cmd in docker curl yq tar; do
    command -v "$cmd" >/dev/null || die "Missing command: $cmd"
done
yq --version | grep -q 'mikefarah' || die 'yq must be mikefarah/yq v4 (https://github.com/mikefarah/yq).'

repo="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
fixtures="$repo/tests/fixtures/railpack"
dockerfile="$repo/apps/builder/images/image-build/Dockerfile"
railpack_version="$(sed -n 's/^ARG RAILPACK_VERSION=//p' "$dockerfile")"
buildkit_version="$(sed -n 's/^ARG BUILDKIT_VERSION=//p' "$dockerfile")"
[[ -n "$railpack_version" && -n "$buildkit_version" ]] ||
    die "No RAILPACK_VERSION or BUILDKIT_VERSION in $dockerfile."
frontend="ghcr.io/railwayapp/railpack-frontend:v$railpack_version"

if (( $# > 0 )); then
    stacks=("$@")
else
    stacks=()
    for dir in "$fixtures"/*/; do
        stacks+=("$(basename "$dir")")
    done
fi
for stack in "${stacks[@]}"; do
    [[ -f "$fixtures/$stack/canette.yaml" ]] || die "No fixture $fixtures/$stack/canette.yaml."
done

work="$(mktemp -d)"
buildkitd="canette-railpack-buildkitd-$$"
containers=()
images=()
cleanup() {
    for c in "${containers[@]}"; do docker rm -f "$c" >/dev/null 2>&1 || true; done
    for i in "${images[@]}"; do docker rmi -f "$i" >/dev/null 2>&1 || true; done
    docker rm -f "$buildkitd" >/dev/null 2>&1 || true
    rm -rf "$work"
}
trap cleanup EXIT

step "Downloading railpack $railpack_version and buildctl $buildkit_version"
mkdir -p "$work/bin" "$work/home"
curl -fsSL "https://github.com/railwayapp/railpack/releases/download/v${railpack_version}/railpack-v${railpack_version}-${rp_arch}-unknown-linux-musl.tar.gz" |
    tar -xz -C "$work/bin" railpack
curl -fsSL "https://github.com/moby/buildkit/releases/download/v${buildkit_version}/buildkit-v${buildkit_version}.linux-${bk_arch}.tar.gz" |
    tar -xz --strip-components=1 -C "$work/bin" bin/buildctl
export PATH="$work/bin:$PATH"

step "Starting buildkitd (moby/buildkit:v$buildkit_version)"
docker run -d --name "$buildkitd" --privileged "moby/buildkit:v$buildkit_version" >/dev/null
export BUILDKIT_HOST="docker-container://$buildkitd"
for _ in $(seq 1 30); do
    buildctl debug workers >/dev/null 2>&1 && break
    sleep 1
done
buildctl debug workers >/dev/null || die 'buildkitd did not start.'

# build_fixture STACK IMAGE plans and builds a fixture as canette-build does:
# railpack prepare in a clean environment, then the pinned frontend. It runs
# under `if`, where errexit is off, so each step checks its own status.
build_fixture() {
    local stack="$1" image="$2" plan="$work/plan-$1"
    mkdir -p "$plan"
    env -i PATH="$PATH" HOME="$work/home" TMPDIR="$work" \
        railpack prepare "$fixtures/$stack" \
        --plan-out "$plan/railpack-plan.json" --info-out "$plan/railpack-info.json" || return 1
    buildctl build --progress plain \
        --frontend gateway.v0 \
        --opt "source=$frontend" \
        --local "context=$fixtures/$stack" \
        --local "dockerfile=$plan" \
        --opt filename=railpack-plan.json \
        --output "type=docker,name=$image" | docker load
}

# run_fixture STACK IMAGE runs the image with the fixture's hardened-mode
# recipe and waits for it to answer. Sets debian to the image's OS. Also runs
# under `if`, so failures return explicitly.
run_fixture() {
    local stack="$1" image="$2" config="$fixtures/$1/canette.yaml"
    local name="canette-railpack-$1-$$" user port addr body=""
    [[ "$(yq '.security.hardened // false' "$config")" == true ]] ||
        { echo "$config doesn't set security.hardened: true." >&2; return 1; }
    [[ "$(yq '.security.read_only_root_filesystem // true' "$config")" == true ]] ||
        { echo "$config turns off the read-only root filesystem; the fixtures test the full preset." >&2; return 1; }
    user="$(yq '.security.user // 10001' "$config")"
    port="$(yq '.runtime.port // 3000' "$config")"
    local args=(
        --read-only
        --user "$user:$user"
        --cap-drop ALL
        --security-opt no-new-privileges
        -e "PORT=$port"
        -p "127.0.0.1::$port"
    )
    local path entry
    while IFS= read -r path; do
        [[ -n "$path" ]] && args+=(--tmpfs "$path:mode=1777")
    done < <(yq '(.security.writable_paths // ["/tmp"]) | .[]' "$config")
    while IFS= read -r entry; do
        [[ -n "$entry" ]] && args+=(-e "$entry")
    done < <(yq '(.env // {}) | to_entries | .[] | .key + "=" + (.value | tostring)' "$config")

    containers+=("$name")
    docker run -d --name "$name" "${args[@]}" "$image" >/dev/null || return 1
    addr="$(docker port "$name" "$port/tcp" | head -n1)"
    [[ -n "$addr" ]] || { echo "No published port for the $stack container." >&2; return 1; }
    for _ in $(seq 1 90); do
        if [[ "$(docker inspect -f '{{.State.Running}}' "$name")" != true ]]; then
            echo "The $stack container exited:" >&2
            docker logs --tail 50 "$name" >&2 || true
            return 1
        fi
        body="$(curl -fsS --max-time 5 "http://$addr/" 2>/dev/null || true)"
        [[ "$body" == *"canette-hardened-$stack"* ]] && break
        sleep 1
    done
    if [[ "$body" != *"canette-hardened-$stack"* ]]; then
        echo "The $stack app did not answer GET / with canette-hardened-$stack within 90 seconds:" >&2
        docker logs --tail 50 "$name" >&2 || true
        return 1
    fi
    debian="$(docker exec "$name" sh -c '. /etc/os-release && echo "$PRETTY_NAME"' 2>/dev/null || echo unknown)"
}

results=()
failed=0
for stack in "${stacks[@]}"; do
    image="canette-railpack-fixture-$stack:$$"
    images+=("$image")
    debian=""
    step "Building $stack with railpack $railpack_version"
    if ! build_fixture "$stack" "$image"; then
        results+=("| $stack | build failed | |")
        failed=1
        continue
    fi
    step "Running $stack in hardened mode"
    if run_fixture "$stack" "$image"; then
        printf 'PASS %s serves in hardened mode (%s)\n' "$stack" "$debian"
        results+=("| $stack | pass | $debian |")
    else
        printf 'FAIL %s does not serve in hardened mode\n' "$stack"
        results+=("| $stack | **fail** | $debian |")
        failed=1
    fi
done

summary="$(
    printf '### Hardened-mode recipes (railpack %s, BuildKit %s)\n\n' "$railpack_version" "$buildkit_version"
    printf '| Stack | Result | Base image |\n|---|---|---|\n'
    printf '%s\n' "${results[@]}"
)"
printf '\n%s\n' "$summary"
if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '%s\n' "$summary" >>"$GITHUB_STEP_SUMMARY"
fi
exit "$failed"

#!/usr/bin/env bash
# Checks that every place naming a pinned image uses the same version as its
# source of truth: the default Trivy image (the Helm chart) and BuildKit (the
# image-build Dockerfile, whose buildctl must match the chart's buildkitd).
# Renovate updates them together (renovate.json); this catches a hand edit
# that misses one.
set -euo pipefail

cd "$(dirname "$0")/.."

status=0

# check NAME WANT SOURCE FILE... fails when a FILE names no NAME:<tag> image, or
# one whose tag isn't WANT. A tag ends at a quote, backtick, space, bracket,
# pipe, comma or hyphen (so moby/buildkit:v1.2.3-rootless reads as v1.2.3), and
# a trailing full stop is dropped.
check() {
    local name="$1" want="$2" source="$3" file found image ok=true
    shift 3
    for file in "$@"; do
        found="$(grep -Eo "$name:[^\"\` )|,-]+" "$file" | sed 's/\.$//' || true)"
        if [[ -z "$found" ]]; then
            echo "::error file=$file::No $name image found; expected $want." >&2
            status=1 ok=false
            continue
        fi
        while read -r image; do
            if [[ "$image" != "$want" ]]; then
                echo "::error file=$file::$image does not match $want in $source." >&2
                status=1 ok=false
            fi
        done <<<"$found"
    done
    if "$ok"; then
        echo "$name versions match: $want"
    fi
}

chart=charts/canette/values.yaml
trivy="$(grep -Eo 'aquasec/trivy:[0-9]+\.[0-9]+\.[0-9]+' "$chart" | head -n1 || true)"
if [[ -z "$trivy" ]]; then
    echo "::error file=$chart::No aquasec/trivy:<version> image found." >&2
    status=1
else
    check aquasec/trivy "$trivy" "$chart" \
        apps/builder/main.go \
        apps/docs/content/docs/self-hosting/helm.mdx \
        apps/docs/content/docs/self-hosting/env-vars.mdx
fi

dockerfile=apps/builder/images/image-build/Dockerfile
buildkit="$(sed -nE 's/^ARG BUILDKIT_VERSION=([0-9]+\.[0-9]+\.[0-9]+)$/\1/p' "$dockerfile")"
if [[ -z "$buildkit" ]]; then
    echo "::error file=$dockerfile::No ARG BUILDKIT_VERSION=<version> found." >&2
    status=1
else
    check moby/buildkit "moby/buildkit:v$buildkit" "$dockerfile" \
        charts/canette/templates/_helpers.tpl \
        charts/canette/values.yaml \
        charts/canette/README.md \
        apps/docs/content/docs/self-hosting/helm.mdx
fi

exit "$status"

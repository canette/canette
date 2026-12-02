#!/usr/bin/env bash
# Checks that every place naming the default Trivy image uses the version
# pinned in the Helm chart. Renovate updates them together; this catches a
# hand edit that misses one.
set -euo pipefail

cd "$(dirname "$0")/.."

chart=charts/canette/values.yaml
want="$(grep -Eo 'aquasec/trivy:[0-9]+\.[0-9]+\.[0-9]+' "$chart" | head -n1)"
if [[ -z "$want" ]]; then
    echo "::error file=$chart::No aquasec/trivy:<version> image found." >&2
    exit 1
fi

status=0
for file in \
    apps/builder/main.go \
    apps/docs/content/docs/self-hosting/helm.mdx \
    apps/docs/content/docs/self-hosting/env-vars.mdx; do
    found="$(grep -Eo 'aquasec/trivy:[^"` )|]+' "$file" || true)"
    if [[ -z "$found" ]]; then
        echo "::error file=$file::No aquasec/trivy image found; expected $want." >&2
        status=1
        continue
    fi
    while read -r image; do
        if [[ "$image" != "$want" ]]; then
            echo "::error file=$file::$image does not match $want in $chart." >&2
            status=1
        fi
    done <<<"$found"
done

if [[ "$status" -eq 0 ]]; then
    echo "Trivy image versions match: $want"
fi
exit "$status"

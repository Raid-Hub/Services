#!/usr/bin/env bash
# Cross-compiles every app and tool for the production host and packs them,
# with a VERSION file and the host activation script, into <out>/release.tar.gz.
#
#   build-release.sh <out-dir> <git-sha>
#
# Builds are reproducible (-trimpath, no VCS stamping) so the host can tell
# which apps actually changed by comparing binaries.
set -euo pipefail

OUT=${1:?out dir required}
SHA=${2:?git sha required}
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

STAGE="$OUT/stage"
rm -rf "$OUT"
mkdir -p "$STAGE/.deploy"

export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
for dir in apps/* tools/*; do
	[[ -f "$dir/main.go" ]] || continue
	go build -trimpath -buildvcs=false -o "$STAGE/$(basename "$dir")" "./$dir"
done

printf '%s\nbuilt %s\n' "$SHA" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$STAGE/VERSION"
cp scripts/deploy/activate-release.sh "$STAGE/.deploy/activate-release.sh"

tar -czf "$OUT/release.tar.gz" -C "$STAGE" .
ls -l "$STAGE" | awk 'NR>1 {print $5, $9}'

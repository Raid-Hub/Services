#!/usr/bin/env bash
# Runs on the production host. Unpacks a release tarball into
# /RaidHub/releases/<sha>, points /RaidHub/bin at it, and restarts only the
# systemd apps whose binary differs from the previously active release.
#
#   activate-release.sh deploy <sha> <release.tar.gz>
#   activate-release.sh rollback <sha>
#
# Binaries not present in a new tarball are carried forward from whatever
# /RaidHub/bin points at, so tools that predate this layout (including the
# first cutover from the git checkout) keep working.
set -euo pipefail

ROOT=${RAIDHUB_ROOT:-/RaidHub}
RELEASES="$ROOT/releases"
BIN="$ROOT/bin"
APPS=(atlas hermes iris zeus)
KEEP=5
SETTLE_SECONDS=${SETTLE_SECONDS:-8}

active_release() {
	if [[ -L "$BIN" ]]; then readlink -f "$BIN"; fi
}

switch_to() {
	ln -sfn "$1" "$BIN.next"
	mv -T "$BIN.next" "$BIN"
}

restart_apps() {
	local previous="$1" release="$2" changed=()
	for app in "${APPS[@]}"; do
		if [[ ! -f "$release/$app" ]]; then continue; fi
		if [[ -z "$previous" || ! -f "$previous/$app" ]] || ! cmp -s "$previous/$app" "$release/$app"; then
			changed+=("$app")
		fi
	done
	echo "apps to restart: ${changed[*]:-(none)}"
	for app in "${changed[@]}"; do
		systemctl restart "$app"
	done
	sleep "$SETTLE_SECONDS"
	for app in "${changed[@]}"; do
		if ! systemctl is-active --quiet "$app"; then
			echo "$app failed to stay up after restart" >&2
			return 1
		fi
	done
}

deploy() {
	local sha="$1" tarball="$2" release="$RELEASES/$1" previous
	previous=$(active_release)
	mkdir -p "$RELEASES"

	if [[ -d "$release" ]]; then
		echo "release $sha already present, reactivating"
	else
		local staging="$RELEASES/.staging-$sha"
		rm -rf "$staging"
		mkdir -p "$staging"
		if [[ -n "$previous" && -d "$previous" ]]; then
			cp -a --link "$previous"/. "$staging"/
			rm -rf "$staging"/*.bak-* "$staging/.deploy"
		fi
		tar -xzf "$tarball" --unlink-first -C "$staging"
		chmod 755 "$staging"/*
		mv -T "$staging" "$release"
	fi

	switch_to "$release"

	if ! restart_apps "$previous" "$release"; then
		echo "rolling back to $previous" >&2
		switch_to "$previous"
		restart_apps "" "$previous" || true
		exit 1
	fi

	ls -1dt "$RELEASES"/*/ 2>/dev/null | tail -n +$((KEEP + 1)) | while read -r old; do
		[[ "$(readlink -f "$old")" == "$(readlink -f "$BIN")" ]] || rm -rf "$old"
	done
	echo "active release: $(cat "$release/VERSION" 2>/dev/null | head -1)"
}

rollback() {
	local release="$RELEASES/$1" previous
	[[ -d "$release" ]] || { echo "no such release: $1" >&2; exit 1; }
	previous=$(active_release)
	switch_to "$release"
	restart_apps "$previous" "$release"
}

case "${1:-}" in
deploy) deploy "${2:?sha required}" "${3:?tarball required}" ;;
rollback) rollback "${2:?sha required}" ;;
*) echo "usage: $0 deploy <sha> <tarball> | rollback <sha>" >&2; exit 2 ;;
esac

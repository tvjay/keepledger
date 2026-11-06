#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Checks, builds, lints and installs the keepledger .deb, and optionally
# publishes it. Run as root on a Debian 13 (trixie) amd64 machine:
#
#   scripts/release.sh            checks, build, lintian, install test
#   scripts/release.sh --publish  all of the above, then upload to the Gitea
#                                 Debian registry and reinstall from apt
#
# --publish needs a clean checkout of a vX.Y.Z tag and a Gitea token (see
# scripts/publish.sh).
#
# The install test depends on the machine:
#   - marked with /etc/keepledger-test-vm: the full lifecycle test, which
#     PURGES keepledger and all of its data;
#   - not marked: an in-place upgrade that keeps all data (a backup is made
#     first) and refuses to downgrade.
# Either way the new version is left installed and running.
set -euo pipefail
cd "$(dirname "$0")/.."

publish=""
case "${1:-}" in
"") ;;
--publish) publish=1 ;;
*)
	echo "usage: release.sh [--publish]" >&2
	exit 2
	;;
esac

[[ $EUID -eq 0 ]] || { echo "release.sh must run as root (the install test uses apt)" >&2; exit 1; }
if [[ -f /etc/keepledger-test-vm ]]; then
	install_mode=package
	echo "Test machine: the install test will purge keepledger and its data."
else
	install_mode=upgrade
	echo "Not a test machine: keepledger will be upgraded in place, keeping data."
fi

if [[ -n "$publish" ]]; then
	[[ -z "$(git status --porcelain)" ]] || { echo "--publish needs a clean working tree" >&2; exit 1; }
	git describe --exact-match --tags --match 'v[0-9]*' HEAD >/dev/null 2>&1 ||
		{ echo "--publish needs HEAD to be a vX.Y.Z tag" >&2; exit 1; }
fi

bash scripts/checks.sh
bash scripts/build.sh

echo "== lintian"
lintian --fail-on error,warning --info dist/*.deb

deb=$(ls dist/keepledger_*_amd64.deb)
bash scripts/install-test.sh "$install_mode" "$deb"

if [[ -n "$publish" ]]; then
	bash scripts/publish.sh
	# shellcheck source=/dev/null
	source dist/publish.env
	bash scripts/install-test.sh repo "$server" "$owner" "$component" "$version"
fi

echo "Done: $deb"

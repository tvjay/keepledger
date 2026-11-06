#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Fast development deploy: builds keepledgerd from this checkout, swaps it
# into an installed keepledger, and restarts it. Run as root on the server,
# in a checkout of this repository.
#
# No checks, tests, lint or packaging: use scripts/release.sh for those.
# If the new build will change the database's structure, the server backs
# the database up itself before doing so. The swapped binary differs from
# the installed package until the next package install replaces it.
set -euo pipefail
cd "$(dirname "$0")/.."

[[ $# -eq 0 ]] || { echo "usage: dev-deploy.sh" >&2; exit 2; }
[[ $EUID -eq 0 ]] || { echo "dev-deploy.sh must run as root" >&2; exit 1; }
[[ -x /usr/bin/keepledgerd ]] || { echo "keepledger isn't installed; install a package first" >&2; exit 1; }

COMMIT=$(git rev-parse HEAD)
VERSION=$(bash scripts/version.sh)
[[ -z "$(git status --porcelain)" ]] || VERSION+=".dirty"
echo "== Building $VERSION"

(
	cd web
	# Reinstall npm packages only when the lockfile changed.
	if [[ ! -f node_modules/.package-lock.json || package-lock.json -nt node_modules/.package-lock.json ]]; then
		npm ci --no-audit --no-fund
	fi
	npm run build --silent >/dev/null
)

mkdir -p build
ldflags="-s -w"
ldflags+=" -X github.com/tvjay/keepledger/internal/buildinfo.Version=${VERSION}"
ldflags+=" -X github.com/tvjay/keepledger/internal/buildinfo.Commit=${COMMIT}"
ldflags+=" -X github.com/tvjay/keepledger/internal/buildinfo.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o build/keepledgerd ./cmd/keepledgerd

echo "== Installing and restarting"
install -m 0755 build/keepledgerd /usr/bin/keepledgerd
systemctl restart keepledger

for _ in $(seq 1 20); do
	if curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
		echo "Deployed $VERSION"
		exit 0
	fi
	sleep 0.5
done
journalctl -u keepledger -n 30 --no-pager || true
echo "keepledger did not come back healthy" >&2
exit 1

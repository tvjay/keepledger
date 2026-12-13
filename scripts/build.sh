#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Builds the web UI, runs the Go tests, compiles the binaries and packages
# dist/keepledger_<version>_amd64.deb. Needs Go, Node.js/npm and git.
#
# Version: $VERSION if set, otherwise from scripts/version.sh (X.Y.Z on a
# release tag, X.Y.Z+dev.N.g<commit> after one).
set -euo pipefail
cd "$(dirname "$0")/.."

NFPM_VERSION=v2.41.0
MAINTAINER="TVJAY <11197859+tvjay@users.noreply.github.com>"

COMMIT=$(git rev-parse HEAD)
VERSION="${VERSION:-$(bash scripts/version.sh)}"
export VERSION
echo "Building keepledger $VERSION ($COMMIT)"

rm -rf build dist
mkdir -p build dist

echo "== Web UI"
(
	cd web
	if [[ -f package-lock.json ]]; then
		npm ci --no-audit --no-fund
	else
		npm install --no-audit --no-fund
	fi
	# Fails the build if a bundled dependency's license isn't GPL-3 compatible.
	npx --yes license-checker@25.0.1 --production --excludePrivatePackages \
		--onlyAllow 'MIT;ISC;BSD-2-Clause;BSD-3-Clause;Apache-2.0;0BSD' \
		--plainVertical > ../build/npm-licenses.txt
	npm run build
)

echo "== Go tests"
go test ./...

echo "== Binaries"
ldflags="-s -w"
ldflags+=" -X github.com/tvjay/keepledger/internal/buildinfo.Version=${VERSION}"
ldflags+=" -X github.com/tvjay/keepledger/internal/buildinfo.Commit=${COMMIT}"
ldflags+=" -X github.com/tvjay/keepledger/internal/buildinfo.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
for cmd in keepledgerd; do
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$ldflags" -o "build/$cmd" "./cmd/$cmd"
done

echo "== Package docs"
# Debian requires the license in /usr/share/doc/<package>/copyright. This
# is the plain (not machine-readable) form.
# Debian policy has a GPL package point to /usr/share/common-licenses/GPL-3
# instead of embedding the text (lintian: copyright-file-contains-full-gpl-license).
{
	cat <<EOF
keepledger
Source: https://github.com/tvjay/keepledger
Contact: ${MAINTAINER}

Copyright (C) 2026 TVJAY

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published
by the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

On Debian systems, the full text of the GNU General Public License
version 3 can be found in /usr/share/common-licenses/GPL-3.

EOF
} > build/copyright

# Upstream Go ships GOROOT/LICENSE; Debian's golang packages move it to
# /usr/share/doc/golang-<version>-src/copyright.
go_license=""
for f in "$(go env GOROOT)/LICENSE" /usr/share/doc/golang-*-src/copyright; do
	if [[ -f "$f" ]]; then
		go_license="$f"
		break
	fi
done
[[ -n "$go_license" ]] || { echo "Go license file not found" >&2; exit 1; }

# Go modules compiled into the binaries. Each must ship a license file in
# a permissive, GPL-3 compatible family (MIT, BSD, ISC, Apache-2.0).
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/... |
	sort -u > build/go-modules.txt
: > build/go-licenses.txt
while read -r mod_path mod_version mod_dir; do
	lic=$(find "$mod_dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' \) | sort | head -1)
	[[ -n "$lic" ]] || { echo "Go module $mod_path has no license file" >&2; exit 1; }
	if ! grep -qE 'Permission is hereby granted|Redistribution and use in source and binary forms|Apache License|Permission to use, copy, modify, and/or distribute' "$lic"; then
		echo "Go module $mod_path: license in $lic is not a recognised permissive license; review it" >&2
		exit 1
	fi
	{
		echo "-- $mod_path $mod_version"
		echo
		cat "$lic"
		echo
	} >> build/go-licenses.txt
done < build/go-modules.txt

{
	echo "keepledger includes the following third-party software."
	echo
	echo "== Go standard library and runtime (BSD-3-Clause) =="
	echo
	cat "$go_license"
	echo
	echo "== Go modules =="
	echo
	cat build/go-licenses.txt
	echo "== Web UI dependencies (npm) =="
	echo
	cat build/npm-licenses.txt
} > build/THIRD-PARTY-NOTICES

# Debian changelog. Its version must match the package version, which nfpm
# derives from the semver: the first "-" becomes "~" (so pre-releases sort
# before the release) and the Debian revision "-1" is appended.
DEB_VERSION="$(printf '%s' "$VERSION" | sed 's/-/~/')-1"
cat > build/changelog.Debian <<EOF
keepledger (${DEB_VERSION}) trixie; urgency=medium

  * Build of commit ${COMMIT:0:12}. Release notes are on the project
    releases page.

 -- ${MAINTAINER}  $(date -u -R)
EOF
gzip -9n build/changelog.Debian

for page in packaging/man/*.8; do
	gzip -9n -c "$page" > "build/$(basename "$page").gz"
done

echo "== Debian package"
go install "github.com/goreleaser/nfpm/v2/cmd/nfpm@${NFPM_VERSION}"
"$(go env GOPATH)/bin/nfpm" pkg --config packaging/nfpm.yaml --packager deb --target dist/
ls -l dist/

#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Source checks that run before the build: formatting, vet and a secret scan
# of the full git history. Needs Go and git.
set -euo pipefail
cd "$(dirname "$0")/.."

GITLEAKS_VERSION=v8.21.2

echo "== gofmt"
unformatted=$(gofmt -l cmd internal web/*.go)
if [[ -n "$unformatted" ]]; then
	echo "These files need gofmt:"
	echo "$unformatted"
	exit 1
fi

echo "== go vet"
go vet ./...

echo "== gitleaks"
go install "github.com/zricethezav/gitleaks/v8@${GITLEAKS_VERSION}"
"$(go env GOPATH)/bin/gitleaks" git --redact --no-banner .

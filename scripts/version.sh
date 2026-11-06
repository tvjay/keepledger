#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Prints the version of this checkout:
#   - HEAD tagged vX.Y.Z:            X.Y.Z
#   - N commits after tag vX.Y.Z:    X.Y.Z+dev.N.g<short commit>
#   - before any release tag:        0.0.0-dev.<commit count>.g<short commit>
# Each sorts after the one before it for apt, so a development build after
# a release upgrades it instead of looking like a downgrade. The "g" keeps
# an all-digit hash valid semver.
set -euo pipefail
cd "$(dirname "$0")/.."

if tag=$(git describe --exact-match --tags --match 'v[0-9]*' HEAD 2>/dev/null); then
	echo "${tag#v}"
elif described=$(git describe --tags --long --match 'v[0-9]*' HEAD 2>/dev/null); then
	# vX.Y.Z-N-gSHA
	base=${described%-*-g*}
	rest=${described#"$base"-}
	echo "${base#v}+dev.${rest%%-*}.${rest#*-}"
else
	echo "0.0.0-dev.$(git rev-list --count HEAD).g$(git rev-parse --short HEAD)"
fi

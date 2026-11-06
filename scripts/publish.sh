#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Uploads dist/*.deb to the Gitea Debian package registry. Pre-release
# versions (containing ~) go to the "testing" component, others to "main".
#
# The Gitea server and owner come from the "origin" remote
# (http://<server>/<owner>/keepledger.git) unless GITEA_URL and GITEA_OWNER
# are set. The token (write:package scope only) is read from $GITEA_TOKEN or
# from $GITEA_TOKEN_FILE (default ~/.config/keepledger/gitea-token).
#
# Writes dist/publish.env with the server, owner, component and version.
set -euo pipefail
cd "$(dirname "$0")/.."

origin=$(git remote get-url origin)
origin="${origin%.git}"
server="${GITEA_URL:-${origin%/*/*}}"
owner="${GITEA_OWNER:-$(basename "${origin%/*}")}"

token_file="${GITEA_TOKEN_FILE:-$HOME/.config/keepledger/gitea-token}"
if [[ -z "${GITEA_TOKEN:-}" ]]; then
	[[ -r "$token_file" ]] || { echo "Set GITEA_TOKEN or create $token_file (write:package scope)" >&2; exit 1; }
	GITEA_TOKEN=$(<"$token_file")
fi

deb=$(ls dist/keepledger_*_amd64.deb)
version=$(dpkg-deb -f "$deb" Version)
component=main
[[ "$version" == *"~"* ]] && component=testing

url="$server/api/packages/$owner/debian/pool/trixie/$component/upload"
echo "Uploading $deb ($version) to $server, $owner, trixie/$component"
curl --fail-with-body --silent --show-error \
	--user "$owner:$GITEA_TOKEN" --upload-file "$deb" "$url"
printf 'server=%q\nowner=%q\ncomponent=%q\nversion=%q\n' \
	"$server" "$owner" "$component" "$version" > dist/publish.env

#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Install tests for the .deb, run as root on Debian 13 by scripts/release.sh.
#
#   install-test.sh package <deb>   full lifecycle test (DESTRUCTIVE)
#   install-test.sh upgrade <deb>   upgrade in place, keeping data
#   install-test.sh repo <server> <owner> <component> <version>
#                                   install that version from the apt repo
#
# "package" purges keepledger and all of its data, so it refuses to run
# unless the machine is marked as a test VM with /etc/keepledger-test-vm.
# "upgrade" and "repo" keep data and run anywhere. Every mode leaves the
# version it tested installed and running.
set -euo pipefail

MARKER=/etc/keepledger-test-vm
export DEBIAN_FRONTEND=noninteractive

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

[[ $EUID -eq 0 ]] || fail "must run as root"
[[ -d /run/systemd/system ]] || fail "systemd is not running"

expect_mode() {
	local want="$1" path="$2" got
	got=$(stat -c '%a %U %G' "$path") || fail "$path is missing"
	[[ "$got" == "$want" ]] || fail "$path is '$got', want '$want'"
	echo "ok: $path $got"
}

check_files() {
	getent passwd keepledger >/dev/null || fail "keepledger user was not created"
	expect_mode "750 keepledger keepledger" /var/lib/keepledger
	expect_mode "750 keepledger keepledger" /var/lib/keepledger/attachments
	expect_mode "750 keepledger keepledger" /var/backups/keepledger
	expect_mode "640 root keepledger" /etc/keepledger/secret.key
	expect_mode "644 root root" /etc/keepledger/config.toml
}

check_running() {
	local want="$1" healthy=""
	[[ "$(dpkg-query -W -f='${Version}' keepledger)" == "$want" ]] || fail "installed version is not $want"
	systemctl is-enabled --quiet keepledger || fail "service is not enabled"
	# Long enough for a restart by systemd (RestartSec=5) after a restore.
	for _ in $(seq 1 40); do
		if systemctl is-active --quiet keepledger && curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
			healthy=1
			break
		fi
		sleep 0.5
	done
	if [[ -z "$healthy" ]]; then
		journalctl -u keepledger -n 30 --no-pager || true
		fail "service is not healthy"
	fi
	curl -fsS http://127.0.0.1:8080/ | grep -q '<div id="root">' || fail "web UI not served"
	echo "ok: keepledger $want running and healthy"
}

# --- Application checks, through the HTTP API ---

API=http://127.0.0.1:8080
JAR_DIR=$(mktemp -d)
trap 'rm -rf "$JAR_DIR"' EXIT
CI_PASSWORD="ci test password 123"

# api <cookie-jar-name> <method> <path> [json]
api() {
	local jar="$JAR_DIR/$1" method="$2" path="$3" body="${4:-}"
	if [[ "$method" == GET ]]; then
		curl -fsS -b "$jar" -c "$jar" "$API$path"
	else
		[[ -n "$body" ]] || body='{}'
		curl -fsS -b "$jar" -c "$jar" -X "$method" -H 'Content-Type: application/json' --data "$body" "$API$path"
	fi
}

# api_status prints only the HTTP status code.
api_status() {
	local jar="$JAR_DIR/$1" method="$2" path="$3" body="${4:-}"
	[[ -n "$body" ]] || body='{}'
	curl -sS -o /dev/null -w '%{http_code}' -b "$jar" -c "$jar" -X "$method" \
		-H 'Content-Type: application/json' --data "$body" "$API$path"
}

# json_id prints the first "id" in a JSON object.
json_id() {
	grep -o '"id":[0-9]*' | head -1 | cut -d: -f2
}

test_app() {
	local acct cat txn_body
	echo "== First-run setup"
	expect_mode "640 keepledger keepledger" /var/lib/keepledger/keepledger.db
	api admin GET /api/session | grep -q '"setup_required":true' || fail "session does not report setup required"
	api admin POST /api/setup '{"username":"ci-admin","password":"'"$CI_PASSWORD"'"}' >/dev/null ||
		fail "setup failed"
	[[ "$(api_status admin POST /api/setup '{"username":"ci-again","password":"'"$CI_PASSWORD"'"}')" == 400 ]] ||
		fail "setup could be run twice"
	echo "ok: admin created through setup"

	echo "== Ledger"
	acct=$(api admin POST /api/accounts '{"name":"CI Checking","type":"checking","opening_balance":100000,"opening_date":"2026-01-01"}' | json_id)
	cat=$(api admin POST /api/categories '{"name":"CI Food","kind":"expense"}' | json_id)
	[[ -n "$acct" && -n "$cat" ]] || fail "could not create account and category"
	txn_body='{"date":"2026-01-05","payee":"CI","postings":[{"account_id":'"$acct"',"amount":-2500},{"category_id":'"$cat"',"amount":2500}]}'
	api admin POST /api/transactions "$txn_body" >/dev/null || fail "could not create a transaction"
	api admin GET "/api/accounts/$acct/register" | grep -q '"balance":97500' || fail "register balance is wrong"
	echo "ok: account, category, transaction and register"

	echo "== Read-only user"
	api admin POST /api/users '{"username":"ci-viewer","password":"'"$CI_PASSWORD"'","role":"viewer"}' >/dev/null ||
		fail "could not create the viewer"
	api viewer POST /api/login '{"username":"ci-viewer","password":"'"$CI_PASSWORD"'"}' >/dev/null || fail "viewer login failed"
	api viewer GET /api/accounts | grep -q '"CI Checking"' || fail "viewer can't read accounts"
	[[ "$(api_status viewer POST /api/accounts '{"name":"Nope","type":"cash"}')" == 403 ]] || fail "viewer was allowed to create an account"
	[[ "$(api_status viewer POST /api/transactions "$txn_body")" == 403 ]] || fail "viewer was allowed to add a transaction"
	echo "ok: viewer can read, can't write"

	echo "== Database check and backup"
	api admin GET /api/check | grep -q '"ok":true' || fail "database check failed"
	api admin POST /api/backups >/dev/null || fail "backup failed"
	local manual
	manual=$(ls /var/backups/keepledger/keepledger-*-manual.db 2>/dev/null | head -1)
	[[ -n "$manual" ]] || fail "backup wrote no file"
	expect_mode "640 keepledger keepledger" "$manual"
}

test_restore() {
	local name
	echo "== Backup and restore"
	name=$(api admin POST /api/backups | grep -o '"name":"[^"]*"' | head -1 | cut -d'"' -f4)
	[[ -n "$name" ]] || fail "backup did not report a file"
	api admin POST /api/accounts '{"name":"CI After Backup","type":"cash"}' >/dev/null
	api admin POST "/api/backups/$name/restore" '{"current_password":"'"$CI_PASSWORD"'","confirm":"RESTORE"}' |
		grep -q '"restarting":true' || fail "restore was not accepted"
	sleep 2
	check_running "$(dpkg-query -W -f='${Version}' keepledger)"
	api admin GET /api/accounts | grep -q '"CI Checking"' || fail "restored database is missing data"
	if api admin GET /api/accounts | grep -q '"CI After Backup"'; then
		fail "restore did not roll back a later change"
	fi
	ls /var/backups/keepledger/keepledger-*-pre-restore.db >/dev/null 2>&1 || fail "no pre-restore safety backup"
	api admin GET /api/audit | grep -q '"action":"restore"' || fail "restore not in the audit log"
	echo "ok: restore rolled back to the backup and kept a safety copy"
}

# Version currently published in the apt repository, if one is configured.
published_version() {
	[[ -f /etc/apt/sources.list.d/keepledger.sources ]] || return 0
	apt-get update -qq
	apt-cache policy keepledger | awk '/Candidate:/ && $2 != "(none)" { print $2 }'
}

test_package() {
	local deb="$1" version prev key_before
	version=$(dpkg-deb -f "$deb" Version)
	[[ -f "$MARKER" ]] || fail "$MARKER not found; refusing to run destructive tests on a machine not marked as a test VM"

	echo "== Clean start"
	apt-get purge -y keepledger >/dev/null 2>&1 || true
	[[ ! -e /var/lib/keepledger ]] || fail "/var/lib/keepledger left over after purge"

	prev=$(published_version)
	if [[ -n "$prev" ]] && dpkg --compare-versions "$version" gt "$prev"; then
		echo "== Upgrade from published $prev"
		apt-get install -y "keepledger=$prev"
		check_running "$prev"
		key_before=$(sha256sum /etc/keepledger/secret.key)
		apt-get install -y "$deb"
		check_running "$version"
		[[ "$(sha256sum /etc/keepledger/secret.key)" == "$key_before" ]] || fail "secret.key changed on upgrade"
		apt-get purge -y keepledger
	fi

	echo "== Install"
	apt-get install -y "$deb"
	check_files
	check_running "$version"
	test_app

	echo "== Reinstall keeps secret.key and data"
	key_before=$(sha256sum /etc/keepledger/secret.key)
	apt-get install -y --reinstall "$deb"
	[[ "$(sha256sum /etc/keepledger/secret.key)" == "$key_before" ]] || fail "secret.key changed on reinstall"
	check_running "$version"
	api admin GET /api/accounts | grep -q '"CI Checking"' || fail "data or session lost on reinstall"
	echo "ok: data and session kept"

	test_restore

	echo "== Remove stops the service and keeps data"
	apt-get remove -y keepledger
	if systemctl is-active --quiet keepledger; then
		fail "service still running after remove"
	fi
	[[ -f /var/lib/keepledger/keepledger.db ]] || fail "database deleted on remove"
	[[ -d /var/lib/keepledger ]] || fail "data directory deleted on remove"
	[[ -f /etc/keepledger/secret.key ]] || fail "secret.key deleted on remove"

	echo "== Purge deletes data"
	apt-get purge -y keepledger
	for path in /var/lib/keepledger /var/backups/keepledger /etc/keepledger; do
		[[ ! -e "$path" ]] || fail "$path still exists after purge"
	done

	echo "== Final install, left running"
	apt-get install -y "$deb"
	check_running "$version"
	echo "Package test passed"
}

test_repo() {
	local server="$1" owner="$2" component="$3" version="$4"

	install -d -m 0755 /etc/apt/keyrings
	curl -fsSL "$server/api/packages/$owner/debian/repository.key" -o /etc/apt/keyrings/keepledger.asc
	cat > /etc/apt/sources.list.d/keepledger.sources <<EOF
Types: deb
URIs: $server/api/packages/$owner/debian
Suites: trixie
Components: $component
Signed-By: /etc/apt/keyrings/keepledger.asc
EOF

	# Treat any update warning as an error, so a rejected repository
	# signature (apt 3.0 / sqv) fails the release.
	apt-get update -o APT::Update::Error-Mode=any
	apt-get install -y --reinstall --allow-downgrades "keepledger=$version"
	check_running "$version"
	echo "Installed keepledger $version from the apt repository"
}

# test_upgrade installs deb over whatever is there, without touching data,
# and checks the result. Downgrades are refused. When the new version
# changes the database's structure, the server must have backed it up
# first (it logs that it did).
test_upgrade() {
	local deb="$1" version installed="" had_db="" since
	version=$(dpkg-deb -f "$deb" Version)
	installed=$(dpkg-query -W -f='${Version}' keepledger 2>/dev/null || true)
	if [[ -n "$installed" ]] && dpkg --compare-versions "$version" lt "$installed"; then
		fail "$version is older than the installed $installed; refusing to downgrade"
	fi
	[[ -f /var/lib/keepledger/keepledger.db ]] && had_db=1
	since=$(date '+%Y-%m-%d %H:%M:%S')

	echo "== Upgrade in place: ${installed:-not installed} -> $version"
	apt-get install -y "$deb"
	check_files
	check_running "$version"
	if [[ -n "$had_db" ]]; then
		[[ -s /var/lib/keepledger/keepledger.db ]] || fail "database is missing after the upgrade"
		if journalctl -u keepledger --since "$since" --no-pager | grep -q 'database will be upgraded'; then
			ls /var/backups/keepledger/keepledger-*-pre-upgrade.db >/dev/null 2>&1 || fail "no pre-upgrade backup was made"
			echo "ok: database upgraded after a pre-upgrade backup"
		fi
	fi
	if systemctl list-unit-files keepledger-backup.timer 2>/dev/null | grep -q keepledger-backup; then
		fail "the old backup timer is still installed"
	fi
	echo "Upgrade test passed"
}

case "${1:-}" in
package) test_package "$(realpath "${2:?deb path required}")" ;;
upgrade) test_upgrade "$(realpath "${2:?deb path required}")" ;;
repo) test_repo "${2:?}" "${3:?}" "${4:?}" "${5:?}" ;;
*) fail "usage: install-test.sh package <deb> | upgrade <deb> | repo <server> <owner> <component> <version>" ;;
esac

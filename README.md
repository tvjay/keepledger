# keepledger

Self-hosted personal finance **record keeping**: a Quicken replacement for people who want an accurate, permanent record of their accounts, transactions, receipts and cost basis, without the budgeting.

> **Status:** early development (Phase 1, core ledger). Try it, but keep your real records elsewhere for now.

## Screenshots

Made-up demo data; nothing here is real.

![Overview: income and expenses, account balances and net worth](docs/screenshots/overview.jpg)

![A Quicken-style register with splits, transfers and cleared status](docs/screenshots/register.jpg)

![Reports: income and expenses by month, and net worth over time](docs/screenshots/reports.jpg)

## Features

Working now:

- Accounts and a Quicken-style register with splits, transfers, tags and cleared status
- Income and expense categories, nested ("Auto:Fuel")
- Balances as of any date, and income and expenses by category
- Reconciliation against statements
- Invoices you are waiting on, with due dates and overdue amounts; marking one paid records the deposit or links one already there. Each user can hide the page under Settings → Preferences
- Import from Quicken (QIF), with a preview and undo
- Bank sync through [SimpleFIN](https://www.simplefin.org/) (read-only): downloads wait for review, to be matched to what you recorded or added
- Admin and read-only users, with an audit log of every change
- Nightly backups, a backup before upgrades that change the database, and restore, all from the web UI

Planned:

- Import from OFX/QFX and CSV
- Receipt and statement attachments
- Investment lots and cost basis
- Tax-line and payee reports, and full export

Budgets, goals and forecasting are deliberately out of scope.

## Installing

### From a downloaded .deb (simplest)

On Debian 13 (trixie) amd64, download `keepledger_<version>_amd64.deb` from the [Releases page](https://github.com/tvjay/keepledger/releases) and install it:

```sh
sudo apt install ./keepledger_<version>_amd64.deb
```

`apt` installs the dependencies and sets up the service. Upgrade later by installing a newer `.deb` the same way; your data is kept.

### From a Debian package registry

keepledger also ships from a Gitea Debian package registry. Replace `<gitea>` and `<owner>` with your Gitea server and package owner.

Download the repository signing key:

```bash
sudo curl -o /etc/apt/keyrings/keepledger.asc https://<gitea>/api/packages/<owner>/debian/repository.key
```

Create `/etc/apt/sources.list.d/keepledger.sources`:

```
Types: deb
URIs: https://<gitea>/api/packages/<owner>/debian
Suites: trixie
Components: main
Signed-By: /etc/apt/keyrings/keepledger.asc
```

Install:

```bash
sudo apt update && sudo apt install keepledger
```

The service listens on `127.0.0.1:8080`. Settings are in `/etc/keepledger/config.toml`, and data is in `/var/lib/keepledger`. Removing the package keeps your data; only `apt purge` deletes it.

To reach it from other machines, put a reverse proxy with HTTPS in front of it; `/usr/share/doc/keepledger/nginx.conf.example` is a starting point.

### First run

Open the web UI and create the admin account. Until an admin exists, whoever opens the web UI first can create it, so do this right after installing. Add more users, including read-only ones, under **Settings → Users**.

### Bank sync

Bank sync uses [SimpleFIN Bridge](https://bridge.simplefin.org/), a paid third-party service that reads your bank. Check there that your bank is supported. Create a setup token on its site and paste it into the **Bank** page. keepledger downloads every six hours, and when you press **Sync now**; nothing enters your accounts until you review it. When you connect or press **Sync now**, choose the last 30, 60 or 90 days (automatic downloads reach back about 45); your bank may provide less. Bring in older history with the Quicken import.

The connection is stored encrypted with `/etc/keepledger/secret.key`, which database backups don't include. After restoring on another server, disconnect and connect again with a new token.

### Administration

Everything is done in the web UI, under **Settings**:

- **Users:** add, rename and remove logins, and reset their passwords.
- **Import:** Quicken QIF files, with a preview and undo.
- **Rules:** automatic transaction rules (if the description, amount, direction or account matches, then set the payee and category or transfer). Downloads on the Bank page are filled in by them, and they can be run over recorded transactions with a preview.
- **Backups:** list, download and delete backups, back up now (everything, or just transactions, categories or invoices, each restorable on its own without touching the rest), restore a backup, set the automatic backup schedule and how long backups are kept, and check the database (integrity, and that every transaction balances).
- **Preferences → Reset:** delete all financial data and start over (a backup is made first).

The server backs up the database automatically, by default every night at 03:15 (server time), keeping 30 days and always at least the newest 7, in `/var/backups/keepledger`. Change the schedule and retention under **Settings → Backups**. Before a new version changes the database's structure, it backs up first. A restore restarts the server, which saves the current database as a `pre-restore` backup before replacing it.

If the only admin forgets their password, set a new one on the server (it is prompted for):

```bash
sudo keepledgerd --reset-password <name>
```

## Development

| Path | Contents |
|---|---|
| `cmd/keepledgerd` | Web server |
| `internal/ledger` | Double-entry ledger: accounts, categories, transactions, invoices, reports |
| `internal/simplefin`, `internal/banksync` | SimpleFIN client; the encrypted connection and its schedule |
| `internal/auth`, `internal/audit` | Users, sessions, roles, audit log |
| `internal/db`, `internal/backup`, `internal/maint` | SQLite, migrations, backups, restore, nightly backups and the database check |
| `internal/server` | JSON API and role enforcement |
| `web/` | React + Vite UI, embedded into the server binary |
| `packaging/` | nfpm config, systemd unit, sysusers/tmpfiles, maintainer scripts |
| `scripts/build.sh` | Full build: UI, tests, binaries, `.deb` |
| `scripts/checks.sh` | gofmt, `go vet` and a gitleaks secret scan |
| `scripts/install-test.sh` | Install, upgrade, remove and purge tests under systemd |
| `scripts/publish.sh` | Upload the `.deb` to a Gitea Debian package registry |
| `scripts/release.sh` | All of the above, in order |
| `scripts/dev-deploy.sh` | Fast development deploy: rebuild and swap the server binary of an installed keepledger, then restart (no tests or packaging) |

Building needs Go 1.24+, Node.js 20+ and git on Linux. On Debian 13: `apt install golang-go nodejs npm git`.

```bash
bash scripts/build.sh
```

### Releasing

On GitHub, pushing a `vX.Y.Z` tag runs `.github/workflows/release.yml`: the same checks, build and `lintian` run on Debian 13, then it creates the release and attaches the `.deb` (or adds it to a release you already made for that tag). **Run workflow** on the Actions page builds the current branch and keeps the `.deb` as an artifact without releasing.

To build by hand instead, use a Debian 13 (trixie) amd64 machine with the build tools plus `lintian` and `curl`. As root, in a checkout of this repository:

```bash
bash scripts/release.sh
```

This runs the checks, builds the `.deb`, lints it, and installs it. What the install step does depends on the machine:

- **A disposable test machine**, marked with the file `/etc/keepledger-test-vm`: the full lifecycle test. It installs, sets up, adds data, backs up, restores, removes and **purges keepledger with all of its data**, then leaves a fresh install waiting for first-run setup.
- **Any other machine**, such as one you use: an in-place upgrade. It keeps all data, makes a backup first, refuses to downgrade, and checks the database afterwards. To publish, check out a release tag such as `v0.1.0` and run `bash scripts/release.sh --publish`. It uploads to the Gitea Debian registry of the `origin` remote and then reinstalls from apt. The token, with only the `write:package` scope, goes in `/root/.config/keepledger/gitea-token`. Tags with a pre-release suffix (`v0.1.0-rc1`) publish to the `testing` component instead of `main`.

## License

keepledger is free software under the [GNU General Public License v3.0 or later](LICENSE). The version shown at the bottom of the sidebar links to the source of the running build for this reason (configure `source_url` for your fork).

Contributions are welcome; see [CONTRIBUTING.md](CONTRIBUTING.md).

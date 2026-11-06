-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Server-wide settings changed from the web UI (the backup schedule and
-- retention for now), as JSON values by key. A missing key means the
-- built-in default.

CREATE TABLE settings (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

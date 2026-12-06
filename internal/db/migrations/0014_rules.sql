-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Automatic transaction rules: "if" conditions that match a downloaded or
-- recorded transaction and "then" actions that set its payee and category
-- (or transfer account). Rules run in position order. conditions is a JSON
-- array; the ledger package validates it.

CREATE TABLE rules (
	id                  INTEGER PRIMARY KEY,
	position            INTEGER NOT NULL,
	name                TEXT NOT NULL DEFAULT '',
	enabled             INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	match_all           INTEGER NOT NULL DEFAULT 1 CHECK (match_all IN (0, 1)),
	conditions          TEXT NOT NULL,
	set_payee           TEXT NOT NULL DEFAULT '',
	category_id         INTEGER REFERENCES categories (id) ON DELETE SET NULL,
	transfer_account_id INTEGER REFERENCES accounts (id) ON DELETE SET NULL,
	stop                INTEGER NOT NULL DEFAULT 0 CHECK (stop IN (0, 1)),
	created_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	updated_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX rules_position ON rules (position);

-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Core ledger. Money is stored as integer cents. Every transaction's
-- postings sum to zero (checked by the ledger package, which is the only
-- writer). Dates are ISO 8601 text: 'YYYY-MM-DD' for transaction dates,
-- 'YYYY-MM-DDTHH:MM:SSZ' (UTC) for timestamps.

CREATE TABLE users (
	id            INTEGER PRIMARY KEY,
	username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
	password_hash TEXT NOT NULL,
	role          TEXT NOT NULL CHECK (role IN ('admin', 'viewer')),
	created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- Only a SHA-256 of each session token is stored.
CREATE TABLE sessions (
	token_hash   BLOB PRIMARY KEY,
	user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	created_at   TEXT NOT NULL,
	expires_at   TEXT NOT NULL,
	last_seen_at TEXT NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE accounts (
	id           INTEGER PRIMARY KEY,
	name         TEXT NOT NULL UNIQUE COLLATE NOCASE,
	type         TEXT NOT NULL CHECK (type IN (
		'checking', 'savings', 'credit_card', 'cash', 'loan',
		'asset', 'liability', 'brokerage', 'retirement')),
	institution  TEXT NOT NULL DEFAULT '',
	number_last4 TEXT NOT NULL DEFAULT '',
	currency     TEXT NOT NULL DEFAULT 'USD',
	opened_on    TEXT,
	closed       INTEGER NOT NULL DEFAULT 0 CHECK (closed IN (0, 1)),
	notes        TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- Income and expense categories, nested Quicken-style ("Auto:Fuel").
CREATE TABLE categories (
	id        INTEGER PRIMARY KEY,
	parent_id INTEGER REFERENCES categories (id) ON DELETE RESTRICT,
	name      TEXT NOT NULL,
	kind      TEXT NOT NULL CHECK (kind IN ('income', 'expense')),
	tax_line  TEXT NOT NULL DEFAULT '',
	hidden    INTEGER NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1))
);
CREATE UNIQUE INDEX categories_name ON categories (ifnull(parent_id, 0), name COLLATE NOCASE);

-- kind 'opening' marks an account's opening balance, which reports leave
-- out of income and expense totals.
CREATE TABLE transactions (
	id           INTEGER PRIMARY KEY,
	date         TEXT NOT NULL CHECK (date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
	payee        TEXT NOT NULL DEFAULT '',
	memo         TEXT NOT NULL DEFAULT '',
	check_number TEXT NOT NULL DEFAULT '',
	kind         TEXT NOT NULL DEFAULT 'normal' CHECK (kind IN ('normal', 'opening')),
	created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX transactions_date ON transactions (date);

-- One line of a transaction. A posting is to an account (money moving in or
-- out of it), to a category, or to neither (uncategorized), never both.
-- Status is the account side's cleared state.
CREATE TABLE postings (
	id             INTEGER PRIMARY KEY,
	transaction_id INTEGER NOT NULL REFERENCES transactions (id) ON DELETE CASCADE,
	account_id     INTEGER REFERENCES accounts (id) ON DELETE RESTRICT,
	category_id    INTEGER REFERENCES categories (id) ON DELETE RESTRICT,
	amount         INTEGER NOT NULL,
	memo           TEXT NOT NULL DEFAULT '',
	status         TEXT NOT NULL DEFAULT 'uncleared' CHECK (status IN ('uncleared', 'cleared', 'reconciled')),
	CHECK (account_id IS NULL OR category_id IS NULL)
);
CREATE INDEX postings_transaction ON postings (transaction_id);
CREATE INDEX postings_account ON postings (account_id);
CREATE INDEX postings_category ON postings (category_id);

CREATE TABLE tags (
	id   INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE COLLATE NOCASE
);

CREATE TABLE transaction_tags (
	transaction_id INTEGER NOT NULL REFERENCES transactions (id) ON DELETE CASCADE,
	tag_id         INTEGER NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
	PRIMARY KEY (transaction_id, tag_id)
);

-- Append-only record of every change. Usernames are copied in so entries
-- stay readable after a user is deleted.
CREATE TABLE audit_log (
	id        INTEGER PRIMARY KEY,
	at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	user_id   INTEGER,
	username  TEXT NOT NULL,
	action    TEXT NOT NULL,
	entity    TEXT NOT NULL,
	entity_id INTEGER,
	before    TEXT,
	after     TEXT
);

CREATE TRIGGER audit_log_no_update BEFORE UPDATE ON audit_log
BEGIN
	SELECT raise(ABORT, 'audit_log is append-only');
END;

CREATE TRIGGER audit_log_no_delete BEFORE DELETE ON audit_log
BEGIN
	SELECT raise(ABORT, 'audit_log is append-only');
END;

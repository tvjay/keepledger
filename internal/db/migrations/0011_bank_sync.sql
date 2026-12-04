-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Bank sync (SimpleFIN). Downloaded transactions wait in bank_transactions
-- until someone adds them to the ledger, matches them to a transaction
-- already there, or dismisses them. The access URL is stored encrypted.

CREATE TABLE bank_connection (
	id           INTEGER PRIMARY KEY CHECK (id = 1),
	access       BLOB NOT NULL, -- AES-GCM: nonce then ciphertext
	connected_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE bank_accounts (
	id           INTEGER PRIMARY KEY,
	remote_conn  TEXT NOT NULL,
	remote_id    TEXT NOT NULL,
	org          TEXT NOT NULL,
	name         TEXT NOT NULL,
	currency     TEXT NOT NULL,
	balance      INTEGER NOT NULL,
	balance_date TEXT NOT NULL,
	-- The keepledger account it feeds; NULL until chosen.
	account_id   INTEGER REFERENCES accounts (id) ON DELETE SET NULL,
	ignored      INTEGER NOT NULL DEFAULT 0 CHECK (ignored IN (0, 1)),
	-- Downloads dated before this are not offered for review.
	import_from  TEXT,
	UNIQUE (remote_conn, remote_id)
);

CREATE TABLE bank_transactions (
	id              INTEGER PRIMARY KEY,
	bank_account_id INTEGER NOT NULL REFERENCES bank_accounts (id) ON DELETE CASCADE,
	remote_id       TEXT NOT NULL,
	date            TEXT NOT NULL,
	amount          INTEGER NOT NULL,
	description     TEXT NOT NULL,
	state           TEXT NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'added', 'matched', 'dismissed')),
	-- Set while added or matched. If that transaction is deleted this goes
	-- NULL and the download is waiting for review again.
	transaction_id  INTEGER REFERENCES transactions (id) ON DELETE SET NULL,
	-- Matching marked the account line cleared, so undoing it unmarks it.
	cleared_by_us   INTEGER NOT NULL DEFAULT 0 CHECK (cleared_by_us IN (0, 1)),
	handled_at      TEXT,
	UNIQUE (bank_account_id, remote_id)
);
CREATE INDEX bank_transactions_transaction ON bank_transactions (transaction_id);

CREATE TABLE sync_runs (
	id        INTEGER PRIMARY KEY,
	at        TEXT NOT NULL,
	username  TEXT NOT NULL,
	ok        INTEGER NOT NULL CHECK (ok IN (0, 1)),
	downloaded INTEGER NOT NULL,
	messages  TEXT NOT NULL -- JSON array of strings
);

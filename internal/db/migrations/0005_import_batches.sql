-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Imports (Quicken QIF for now). Everything an import creates carries its
-- batch ID, so the whole import can be undone. The same file (by SHA-256)
-- can't be imported twice unless the earlier import was undone.

CREATE TABLE import_batches (
	id        INTEGER PRIMARY KEY,
	at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	username  TEXT NOT NULL,
	source    TEXT NOT NULL,
	filename  TEXT NOT NULL,
	sha256    TEXT NOT NULL,
	summary   TEXT NOT NULL,
	undone_at TEXT
);
CREATE UNIQUE INDEX import_batches_active_file ON import_batches (sha256) WHERE undone_at IS NULL;

ALTER TABLE accounts ADD COLUMN import_batch_id INTEGER REFERENCES import_batches (id);
ALTER TABLE categories ADD COLUMN import_batch_id INTEGER REFERENCES import_batches (id);
ALTER TABLE transactions ADD COLUMN import_batch_id INTEGER REFERENCES import_batches (id);
CREATE INDEX transactions_import_batch ON transactions (import_batch_id);

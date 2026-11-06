-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Statement reconciliation. While a reconciliation is in progress, the
-- user marks postings cleared; finishing turns every cleared posting in the
-- account into a reconciled one, recorded against the reconciliation, and
-- locks its amount, date and account.

CREATE TABLE reconciliations (
	id                        INTEGER PRIMARY KEY,
	account_id                INTEGER NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
	statement_date            TEXT NOT NULL,
	statement_balance         INTEGER NOT NULL,
	status                    TEXT NOT NULL CHECK (status IN ('in_progress', 'finished')),
	adjustment_transaction_id INTEGER REFERENCES transactions (id) ON DELETE SET NULL,
	username                  TEXT NOT NULL,
	started_at                TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	finished_at               TEXT
);
CREATE UNIQUE INDEX reconciliations_one_open ON reconciliations (account_id) WHERE status = 'in_progress';
CREATE INDEX reconciliations_account ON reconciliations (account_id, statement_date);

ALTER TABLE postings ADD COLUMN reconciliation_id INTEGER REFERENCES reconciliations (id) ON DELETE SET NULL;
CREATE INDEX postings_reconciliation ON postings (reconciliation_id);

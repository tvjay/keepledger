-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Invoices sent and waiting to be paid. An invoice is not part of the
-- ledger: it changes no balance or report until it is marked paid, which
-- records a deposit and links it here. An invoice is open while it has no
-- payment, so deleting that transaction reopens it.

CREATE TABLE invoices (
	id                     INTEGER PRIMARY KEY,
	number                 TEXT NOT NULL DEFAULT '',
	client                 TEXT NOT NULL,
	issued_on              TEXT NOT NULL CHECK (issued_on GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
	due_on                 TEXT NOT NULL CHECK (due_on GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
	amount                 INTEGER NOT NULL CHECK (amount > 0),
	category_id            INTEGER REFERENCES categories (id) ON DELETE SET NULL,
	memo                   TEXT NOT NULL DEFAULT '',
	payment_transaction_id INTEGER REFERENCES transactions (id) ON DELETE SET NULL,
	created_at             TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	updated_at             TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX invoices_due ON invoices (due_on);
CREATE INDEX invoices_category ON invoices (category_id);
CREATE UNIQUE INDEX invoices_payment ON invoices (payment_transaction_id);

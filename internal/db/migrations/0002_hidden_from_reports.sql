-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Transactions can be hidden from income and expense reports (for example
-- a purchase that was reimbursed, and the reimbursement). They still count
-- in the register, account balances and reconciliation.

ALTER TABLE transactions ADD COLUMN hidden_from_reports INTEGER NOT NULL DEFAULT 0
	CHECK (hidden_from_reports IN (0, 1));

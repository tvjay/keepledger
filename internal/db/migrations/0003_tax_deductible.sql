-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Transactions can be marked tax deductible, for the tax deduction report.

ALTER TABLE transactions ADD COLUMN tax_deductible INTEGER NOT NULL DEFAULT 0
	CHECK (tax_deductible IN (0, 1));

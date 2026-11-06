-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Categories can be marked tax deductible. Choosing one in a transaction
-- marks the transaction tax deductible (which can then be unmarked).

ALTER TABLE categories ADD COLUMN tax_deductible INTEGER NOT NULL DEFAULT 0
	CHECK (tax_deductible IN (0, 1));

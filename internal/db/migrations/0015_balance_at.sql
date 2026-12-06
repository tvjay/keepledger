-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- When SimpleFIN last got a bank account's data from the bank, to the
-- second (balance_date keeps only the day). Empty until the next download.

ALTER TABLE bank_accounts ADD COLUMN balance_at TEXT NOT NULL DEFAULT '';

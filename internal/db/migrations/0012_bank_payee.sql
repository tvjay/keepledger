-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- The tidier payee name some banks' downloads carry beside the description.

ALTER TABLE bank_transactions ADD COLUMN bank_payee TEXT NOT NULL DEFAULT '';

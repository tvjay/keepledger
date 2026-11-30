-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- An invoice's payment is either a deposit made by marking it paid, or one
-- that was already recorded (typed in or imported) and linked to it.
-- Reopening deletes the first kind and only unlinks the second. Meaningful
-- only while payment_transaction_id is set.

ALTER TABLE invoices ADD COLUMN payment_linked INTEGER NOT NULL DEFAULT 0 CHECK (payment_linked IN (0, 1));

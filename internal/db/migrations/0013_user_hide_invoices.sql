-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- A user who doesn't bill anyone can hide the Invoices page.

ALTER TABLE users ADD COLUMN hide_invoices INTEGER NOT NULL DEFAULT 0 CHECK (hide_invoices IN (0, 1));

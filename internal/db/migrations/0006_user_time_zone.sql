-- SPDX-License-Identifier: AGPL-3.0-or-later
--
-- Each user's time zone for showing timestamps (IANA name such as
-- "America/New_York"); empty means the browser's own time zone.

ALTER TABLE users ADD COLUMN time_zone TEXT NOT NULL DEFAULT '';

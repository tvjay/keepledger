// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Timestamps (audit log, imports) are stored in UTC and shown in the
// signed-in user's chosen time zone, or the browser's when none is set.

let zone = ''

// setDisplayTimeZone is called by the app shell with the user's setting.
export function setDisplayTimeZone(tz) {
  zone = tz || ''
}

export function browserTimeZone() {
  return Intl.DateTimeFormat().resolvedOptions().timeZone
}

// displayTimeZone is the zone timestamps are shown in.
export function displayTimeZone() {
  return zone || browserTimeZone()
}

// formatTimestamp("2026-11-02T01:30:12Z") -> "Nov 1, 2026, 9:30:12 PM EDT".
export function formatTimestamp(iso, tz = displayTimeZone()) {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  try {
    return new Intl.DateTimeFormat('en-US', {
      timeZone: tz,
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: 'numeric',
      minute: '2-digit',
      second: '2-digit',
      timeZoneName: 'short',
    }).format(d)
  } catch {
    // A zone this browser doesn't know: fall back to UTC.
    return `${iso.replace('T', ' ').replace('Z', '')} UTC`
  }
}

// Common US zones first; the full list comes from the browser.
export const COMMON_TIME_ZONES = [
  ['America/New_York', 'Eastern'],
  ['America/Chicago', 'Central'],
  ['America/Denver', 'Mountain'],
  ['America/Phoenix', 'Arizona'],
  ['America/Los_Angeles', 'Pacific'],
  ['America/Anchorage', 'Alaska'],
  ['Pacific/Honolulu', 'Hawaii'],
  ['UTC', 'UTC'],
]

export function allTimeZones() {
  try {
    return Intl.supportedValuesOf('timeZone')
  } catch {
    return COMMON_TIME_ZONES.map(([z]) => z)
  }
}

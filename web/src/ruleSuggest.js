// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Suggests what a rule should match from a bank description: the merchant,
// without the card, date, city and store number that differ every time.

const PREFIX =
  /^(debit card purchase at|recurring purchase at|pre-authorization debit at|card transaction\s*:|merchant payment|pos (?:debit|purchase)(?: at)?|purchase at|checkcard)\s*/i

export function merchantKey(description) {
  let s = String(description).trim()
  s = s.replace(PREFIX, '')
  // What follows the merchant: city, " - " details, date, card.
  s = s.split(/,| - | on \d{6}| from card#/i)[0]
  // "AMAZON MKTPL*AB12C" -> "AMAZON MKTPL": a code after the star differs
  // every time. A name after it ("SPO*MERCHANT") is the merchant; keep it.
  const star = s.indexOf('*')
  if (star >= 4 && /^\s*\S*\d\S*\s*$/.test(s.slice(star + 1))) s = s.slice(0, star)
  s = s.replace(/\s*#\S*$/, '')
  // Trailing store numbers and codes.
  let words = s.trim().split(/\s+/).filter(Boolean)
  while (words.length > 1 && /\d/.test(words[words.length - 1])) words.pop()
  s = words.join(' ').trim()
  return (s || String(description).trim()).slice(0, 60)
}

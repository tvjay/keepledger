// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Money is integer cents everywhere; these convert for display and input
// without going through floating point.

const usd = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD' })

// formatCents(-123456) -> "-$1,234.56"
export function formatCents(cents) {
  // Exact for any amount below 2^53 cents (about $90 trillion).
  return usd.format(cents / 100)
}

// centsToInput(-123456) -> "-1234.56"
export function centsToInput(cents) {
  const sign = cents < 0 ? '-' : ''
  const abs = Math.abs(cents)
  return `${sign}${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, '0')}`
}

// parseAmount("$1,234.5") -> 123450; parseAmount("(12)") -> -1200.
// Returns null for anything that isn't an amount.
export function parseAmount(text) {
  let s = String(text).trim().replace(/[$,\s]/g, '')
  let negative = false
  if (/^\(.*\)$/.test(s)) {
    negative = true
    s = s.slice(1, -1)
  }
  if (s.startsWith('-')) {
    negative = !negative
    s = s.slice(1)
  } else if (s.startsWith('+')) {
    s = s.slice(1)
  }
  const m = /^(\d*)(?:\.(\d{0,2}))?$/.exec(s)
  if (!m || (m[1] === '' && (m[2] ?? '') === '')) return null
  const cents = Number(m[1] || '0') * 100 + Number((m[2] ?? '').padEnd(2, '0'))
  if (!Number.isSafeInteger(cents)) return null
  return negative ? -cents : cents
}

// isoDate formats a local date as YYYY-MM-DD.
export function isoDate(d) {
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export const today = () => isoDate(new Date())

// categoryDepth("Auto:Fuel") is 1: how many levels below the top a category is.
export const categoryDepth = (c) => c.full_name.split(':').length - 1

export const ACCOUNT_TYPES = [
  ['checking', 'Checking'],
  ['savings', 'Savings'],
  ['credit_card', 'Credit card'],
  ['cash', 'Cash'],
  ['loan', 'Loan'],
  ['asset', 'Asset'],
  ['liability', 'Liability'],
  ['brokerage', 'Brokerage'],
  ['retirement', 'Retirement'],
]

export const accountTypeLabel = (type) => ACCOUNT_TYPES.find(([t]) => t === type)?.[1] ?? type

// Sidebar groups, in order.
export const ACCOUNT_GROUPS = [
  ['Banking', ['checking', 'savings', 'cash']],
  ['Credit cards', ['credit_card']],
  ['Investments', ['brokerage', 'retirement']],
  ['Property and debt', ['asset', 'loan', 'liability']],
]

// categoryLabel indents a subcategory under its parent in a <select> (the
// list is sorted by full name); non-breaking spaces survive option text.
export const categoryLabel = (c) => '\u00a0'.repeat(categoryDepth(c) * 4) + c.name

export const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`

// toBase64 encodes file bytes for a JSON upload, in chunks so large files
// don't overflow the argument limit.
export function toBase64(buffer) {
  const bytes = new Uint8Array(buffer)
  let binary = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return window.btoa(binary)
}

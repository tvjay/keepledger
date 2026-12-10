// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Settings > Close books (admins): close a finished year so its transactions
// can no longer be added, changed or deleted, after a checklist of loose ends.
import { useCallback, useEffect, useState } from 'react'
import { get, put } from '../api.js'
import { formatCents } from '../money.js'

const plural = (n, word) => `${n.toLocaleString()} ${word}${n === 1 ? '' : 's'}`

// formatDay shows YYYY-MM-DD as a long date without time zone shifts.
const formatDay = (d) =>
  new Date(`${d}T12:00:00`).toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' })

export default function CloseBooks() {
  const [status, setStatus] = useState(null)
  const [year, setYear] = useState(new Date().getFullYear() - 1)
  const [check, setCheck] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    get('/api/books')
      .then(setStatus)
      .catch((err) => setError(err.message))
  }, [])
  useEffect(load, [load])
  useEffect(() => {
    let current = true
    setCheck(null)
    get(`/api/books/year?year=${year}`)
      .then((c) => current && setCheck(c))
      .catch((err) => current && setError(err.message))
    return () => {
      current = false
    }
  }, [year])

  const set = (through) => {
    setBusy(true)
    setError(null)
    put('/api/books/lock', { closed_through: through })
      .then(setStatus)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  if (!status) return error ? <p className="error">{error}</p> : <p className="muted">Loading…</p>
  const closed = status.closed_through
  const yearEnd = `${year}-12-31`
  const already = closed >= yearEnd
  const loose = check ? check.uncategorized + check.uncleared + check.waiting + check.unreconciled.length : 0

  return (
    <>
      <div className="card">
        <h2>Close books</h2>
        {closed ? (
          <p>
            The books are closed through <strong>{formatDay(closed)}</strong>. Transactions dated on or before then can't be
            added, changed or deleted, and imports and rules skip them. Marking lines cleared and reconciling still work.
          </p>
        ) : (
          <p className="muted">
            Nothing is closed. Closing a year you have filed keeps its numbers from changing by accident: a late bank
            download, a rule, an import or an edit can't touch it.
          </p>
        )}
        {error && <p className="error">{error}</p>}
        {closed && (
          <p>
            <button
              className="secondary"
              disabled={busy}
              onClick={() =>
                window.confirm(
                  `Reopen all of it? Transactions through ${formatDay(closed)} can be changed again. This is recorded in the audit log.`,
                ) && set('')
              }
            >
              Reopen the books
            </button>
          </p>
        )}
      </div>

      <div className="card">
        <h2>Close a year</h2>
        <label className="inline">
          Year{' '}
          <input
            type="number"
            className="num"
            min="1900"
            max={new Date().getFullYear()}
            value={year}
            onChange={(e) => setYear(Number(e.target.value))}
          />
        </label>
        {check && (
          <>
            <dl className="totals">
              <div>
                <dt>Income</dt>
                <dd>{formatCents(check.income)}</dd>
              </div>
              <div>
                <dt>Expenses</dt>
                <dd>{formatCents(check.expenses)}</dd>
              </div>
              <div>
                <dt>Net</dt>
                <dd className={check.income - check.expenses < 0 ? 'negative' : 'positive'}>
                  {formatCents(check.income - check.expenses)}
                </dd>
              </div>
            </dl>
            <p className="muted">{plural(check.transactions, 'transaction')} in {year}.</p>
            {check.transactions > 0 && (
              <>
                <h3>Loose ends</h3>
                {loose === 0 && <p className="check-ok">✓ Nothing left to review, categorize, clear or reconcile.</p>}
                <ul className="warnings">
                  {check.waiting > 0 && (
                    <li>
                      {plural(check.waiting, 'bank download')} dated {year} not reviewed yet. <a href="#/bank">Open Bank</a>. After
                      closing, these can't be added.
                    </li>
                  )}
                  {check.uncategorized > 0 && (
                    <li>{plural(check.uncategorized, 'transaction')} without a category.</li>
                  )}
                  {check.uncleared > 0 && <li>{plural(check.uncleared, 'line')} not cleared yet.</li>}
                  {check.unreconciled.length > 0 && (
                    <li>Not fully reconciled: {check.unreconciled.join(', ')}.</li>
                  )}
                </ul>
              </>
            )}
            <div className="actions">
              <button
                disabled={busy || already}
                onClick={() =>
                  window.confirm(
                    `Close the books through ${formatDay(yearEnd)}? ${plural(check.transactions, 'transaction')} dated up to then can no longer be added, changed or deleted. You can reopen the books later.${loose > 0 ? ' There are loose ends listed.' : ''}`,
                  ) && set(yearEnd)
                }
              >
                {already ? `Already closed through ${year}` : `Close the books through December 31, ${year}`}
              </button>
            </div>
          </>
        )}
        <p className="muted small-note">
          Restoring a backup brings back its own closing date along with its data. Resetting the data removes it.
        </p>
      </div>
    </>
  )
}

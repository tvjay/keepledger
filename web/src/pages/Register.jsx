// SPDX-License-Identifier: AGPL-3.0-or-later
import { useCallback, useEffect, useMemo, useState } from 'react'
import { get, put } from '../api.js'
import { accountTypeLabel, formatCents } from '../money.js'
import AccountForm from './AccountForm.jsx'
import TransactionEditor from './TransactionEditor.jsx'
import BulkCategory from './BulkCategory.jsx'
import { navigate } from '../nav.js'

// The register's sort order is remembered per browser. Storage can be
// unavailable (private windows), so failures fall back to oldest first.
const ORDER_KEY = 'keepledger.register.newestFirst'

function loadNewestFirst() {
  try {
    return window.localStorage.getItem(ORDER_KEY) === 'true'
  } catch {
    return false
  }
}

function saveNewestFirst(value) {
  try {
    window.localStorage.setItem(ORDER_KEY, String(value))
  } catch {
    // Not remembered; fine.
  }
}

const STATUS_MARK = { uncleared: '', cleared: 'c', reconciled: 'R' }

// Column sorts other than by date. dir is 1 for ascending, -1 for
// descending. Amount sorts keep rows of the other kind at the bottom.
const paid = (r) => Math.max(-r.amount, 0)
const deposited = (r) => Math.max(r.amount, 0)
const byAmount = (value) => (x, y, dir) => (value(x) === 0) - (value(y) === 0) || dir * (value(x) - value(y))
const SORTS = {
  payee: (x, y, dir) => dir * x.payee.localeCompare(y.payee, undefined, { sensitivity: 'base' }),
  payment: byAmount(paid),
  deposit: byAmount(deposited),
}
// Payees start A to Z, amounts largest first.
const FIRST_DIR = { payee: 1, payment: -1, deposit: -1 }

export default function Register({ accountId, accounts, categories, isAdmin, onChanged }) {
  const [register, setRegister] = useState(null)
  const [error, setError] = useState(null)
  const [filter, setFilter] = useState('')
  const [unclearedOnly, setUnclearedOnly] = useState(false)
  const [editing, setEditing] = useState(null) // null, 'new', or a transaction ID
  const [editingAccount, setEditingAccount] = useState(false)
  const [newestFirst, setNewestFirst] = useState(loadNewestFirst)
  const [sort, setSort] = useState(null) // null for by date, or { by, dir: 1 up, -1 down }
  const [selected, setSelected] = useState(() => new Set()) // transaction IDs
  const [closedThrough, setClosedThrough] = useState('') // books closed through this date
  useEffect(() => {
    get('/api/books')
      .then((b) => setClosedThrough(b.closed_through))
      .catch(() => {})
  }, [])

  const load = useCallback(() => {
    get(`/api/accounts/${accountId}/register`)
      .then((r) => {
        setRegister(r)
        setError(null)
      })
      .catch((err) => setError(err.message))
  }, [accountId])
  useEffect(load, [load])

  const changed = () => {
    load()
    onChanged()
  }

  const toggleCleared = (row) => {
    if (!isAdmin || row.status === 'reconciled') return
    const status = row.status === 'cleared' ? 'uncleared' : 'cleared'
    put(`/api/postings/${row.posting_id}/status`, { status })
      .then(changed)
      .catch((err) => setError(err.message))
  }

  // Oldest first unless the user flipped it (the server sends oldest first).
  const rows = useMemo(() => {
    if (!register) return []
    const f = filter.trim().toLowerCase()
    let all = newestFirst ? [...register.rows].reverse() : register.rows
    // Once everything has cleared, fall back to showing all rows.
    if (unclearedOnly && register.rows.some((r) => r.status === 'uncleared')) {
      all = all.filter((r) => r.status === 'uncleared')
    }
    // Other sorts keep the date order among equal rows.
    if (sort) {
      all = [...all].sort((x, y) => SORTS[sort.by](x, y, sort.dir))
    }
    if (!f) return all
    return all.filter((r) =>
      [
        r.payee,
        r.memo,
        r.counterpart,
        r.check_number,
        r.date,
        ...r.tags,
        r.tax_deductible ? 'tax' : '',
        r.hidden_from_reports ? 'hidden' : '',
      ].some((v) => v.toLowerCase().includes(f)),
    )
  }, [register, filter, newestFirst, unclearedOnly, sort])

  // From another sort, the date button goes back to the date order as it was.
  const toggleOrder = () => {
    if (sort) {
      setSort(null)
      return
    }
    setNewestFirst(!newestFirst)
    saveNewestFirst(!newestFirst)
  }

  const sortBy = (by) => setSort({ by, dir: sort?.by === by ? -sort.dir : FIRST_DIR[by] })
  const arrow = (by) => (sort?.by !== by ? '' : sort.dir === 1 ? '▲' : '▼')

  // Checkboxes appear while searching or sorting by another column. Only rows on
  // screen are ever changed, so narrowing the search narrows the selection.
  const selecting = isAdmin && (filter.trim() !== '' || sort !== null)
  const selectable = selecting ? [...new Set(rows.filter((r) => r.categorizable).map((r) => r.transaction_id))] : []
  const chosen = selectable.filter((id) => selected.has(id))
  const select = (ids, on) => {
    const next = new Set(selected)
    ids.forEach((id) => (on ? next.add(id) : next.delete(id)))
    setSelected(next)
  }

  if (error && !register) return <p className="error">{error}</p>
  if (!register) return <p className="muted">Loading…</p>
  const a = register.account
  const uncleared = register.rows.filter((r) => r.status === 'uncleared')
  const unclearedTotal = a.balance - a.cleared_balance
  const allCleared = uncleared.length === 0

  if (editingAccount) {
    return (
      <AccountForm
        account={a}
        onSaved={() => {
          setEditingAccount(false)
          changed()
        }}
        onDeleted={() => {
          onChanged()
          navigate('')
        }}
        onCancel={() => setEditingAccount(false)}
      />
    )
  }

  return (
    <section className="register">
      <div className="register-head">
        <div>
          <h1>
            {a.name} {a.closed && <span className="badge">closed</span>}
          </h1>
          <p className="muted">
            {accountTypeLabel(a.type)}
            {a.institution && ` · ${a.institution}`}
            {a.number_last4 && ` · …${a.number_last4}`}
          </p>
        </div>
        <dl className="balances">
          <div>
            <dt>Balance</dt>
            <dd className={a.balance < 0 ? 'negative' : ''}>{formatCents(a.balance)}</dd>
          </div>
          <div>
            <dt>Cleared</dt>
            <dd className={a.cleared_balance < 0 ? 'negative' : ''}>{formatCents(a.cleared_balance)}</dd>
          </div>
          <div>
            <dt>Uncleared</dt>
            <dd className={allCleared ? 'cleared-ok' : 'cleared-pending'}>{formatCents(unclearedTotal)}</dd>
          </div>
        </dl>
      </div>

      {/* Only shown when something is waiting to clear. */}
      {!allCleared && (
        <div className="clear-status">
          <span>
            {uncleared.length} {uncleared.length === 1 ? 'transaction hasn’t' : 'transactions haven’t'} cleared yet,{' '}
            {unclearedTotal === 0
              ? 'but they add up to $0.00, so the balances match.'
              : `so the balance differs from the cleared balance by ${formatCents(unclearedTotal)}.`}
          </span>
          <button type="button" className="link" onClick={() => setUnclearedOnly(!unclearedOnly)}>
            {unclearedOnly ? 'Show all transactions' : 'Show only uncleared'}
          </button>
        </div>
      )}

      {closedThrough && (
        <p className="hint">
          The books are closed through {closedThrough}: transactions up to then can’t be added, changed or deleted.
          {isAdmin && <> <a href="#/settings/books">Close books</a></>}
        </p>
      )}
      <div className="toolbar">
        <input
          type="search"
          placeholder='Filter by payee, category, memo, tag, "tax"…'
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
        <a className="button secondary" href={`/api/accounts/${accountId}/register.csv`} download>
          Download CSV
        </a>
        {isAdmin && (
          <>
            <button onClick={() => setEditing('new')}>New transaction</button>
            <button className="secondary" onClick={() => navigate(`account/${accountId}/reconcile`)}>
              Reconcile
            </button>
            <button className="secondary" onClick={() => setEditingAccount(true)}>
              Edit account
            </button>
          </>
        )}
      </div>
      {error && <p className="error">{error}</p>}

      {chosen.length > 0 && (
        <BulkCategory
          ids={chosen}
          categories={categories}
          onCategoryAdded={onChanged}
          onSaved={() => {
            setSelected(new Set())
            changed()
          }}
          onClear={() => setSelected(new Set())}
        />
      )}

      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              {selecting && (
                <th className="check-col">
                  <input
                    type="checkbox"
                    checked={selectable.length > 0 && chosen.length === selectable.length}
                    onChange={(e) => select(selectable, e.target.checked)}
                    disabled={selectable.length === 0}
                    aria-label="Select all shown"
                  />
                </th>
              )}
              <th>
                <button
                  type="button"
                  className="sort"
                  onClick={toggleOrder}
                  title={newestFirst ? 'Newest first; click for oldest first' : 'Oldest first; click for newest first'}
                  aria-label={newestFirst ? 'Date, newest first' : 'Date, oldest first'}
                >
                  Date {sort ? '' : newestFirst ? '▼' : '▲'}
                </button>
              </th>
              <th>Num</th>
              <th>
                <button type="button" className="sort" onClick={() => sortBy('payee')} title="Sort by payee">
                  Payee {arrow('payee')}
                </button>
              </th>
              <th>Category</th>
              <th>Memo</th>
              <th title="Cleared status">Clr</th>
              <th className="num">
                <button type="button" className="sort" onClick={() => sortBy('payment')} title="Sort by payment">
                  Payment {arrow('payment')}
                </button>
              </th>
              <th className="num">
                <button type="button" className="sort" onClick={() => sortBy('deposit')} title="Sort by deposit">
                  Deposit {arrow('deposit')}
                </button>
              </th>
              <th className="num">Balance</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr
                key={r.posting_id}
                onClick={() => setEditing(r.transaction_id)}
                className={r.hidden_from_reports ? 'clickable hidden-row' : 'clickable'}
              >
                {selecting && (
                  <td className="check-col" onClick={(e) => e.stopPropagation()}>
                    <input
                      type="checkbox"
                      checked={r.categorizable && selected.has(r.transaction_id)}
                      onChange={(e) => select([r.transaction_id], e.target.checked)}
                      disabled={!r.categorizable}
                      title={r.categorizable ? undefined : 'Splits, transfers and opening balances are changed one at a time'}
                      aria-label={`Select ${r.date} ${r.payee}`}
                    />
                  </td>
                )}
                <td className="nowrap">{r.date}</td>
                <td>{r.check_number}</td>
                <td>
                  {r.payee}
                  {r.tax_deductible && (
                    <span className="badge tax" title="Tax deductible">
                      tax
                    </span>
                  )}
                  {r.hidden_from_reports && (
                    <span className="badge subtle" title="Hidden from income and expense reports">
                      hidden
                    </span>
                  )}
                </td>
                <td>
                  {r.counterpart}
                  {r.tags.length > 0 && <span className="tags"> {r.tags.map((t) => `#${t}`).join(' ')}</span>}
                </td>
                <td className="memo">{r.memo}</td>
                <td
                  className={`status ${isAdmin && r.status !== 'reconciled' ? 'toggle' : ''}`}
                  onClick={(e) => {
                    e.stopPropagation()
                    toggleCleared(r)
                  }}
                  title={r.status}
                >
                  {STATUS_MARK[r.status]}
                </td>
                <td className="num">{r.amount < 0 ? formatCents(-r.amount) : ''}</td>
                <td className="num">{r.amount > 0 ? formatCents(r.amount) : ''}</td>
                <td className={`num ${r.balance < 0 ? 'negative' : ''}`}>{formatCents(r.balance)}</td>
              </tr>
            ))}
            {rows.length === 0 && (
              <tr>
                <td colSpan={selecting ? 10 : 9} className="muted center">
                  {filter || unclearedOnly ? 'No matching transactions.' : 'No transactions yet.'}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {editing !== null && (
        <TransactionEditor
          accountId={accountId}
          transactionId={editing === 'new' ? null : editing}
          accounts={accounts}
          categories={categories}
          readOnly={!isAdmin}
          onCategoryAdded={onChanged}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null)
            changed()
          }}
        />
      )}
    </section>
  )
}

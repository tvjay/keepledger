// SPDX-License-Identifier: AGPL-3.0-or-later
import { useCallback, useEffect, useMemo, useState } from 'react'
import { get, put } from '../api.js'
import { accountTypeLabel, formatCents } from '../money.js'
import AccountForm from './AccountForm.jsx'
import TransactionEditor from './TransactionEditor.jsx'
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

export default function Register({ accountId, accounts, categories, isAdmin, onChanged }) {
  const [register, setRegister] = useState(null)
  const [error, setError] = useState(null)
  const [filter, setFilter] = useState('')
  const [unclearedOnly, setUnclearedOnly] = useState(false)
  const [editing, setEditing] = useState(null) // null, 'new', or a transaction ID
  const [editingAccount, setEditingAccount] = useState(false)
  const [newestFirst, setNewestFirst] = useState(loadNewestFirst)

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
  }, [register, filter, newestFirst, unclearedOnly])

  const toggleOrder = () => {
    setNewestFirst(!newestFirst)
    saveNewestFirst(!newestFirst)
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

      <div className="toolbar">
        <input
          type="search"
          placeholder='Filter by payee, category, memo, tag, "tax"…'
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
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

      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>
                <button
                  type="button"
                  className="sort"
                  onClick={toggleOrder}
                  title={newestFirst ? 'Newest first; click for oldest first' : 'Oldest first; click for newest first'}
                  aria-label={newestFirst ? 'Date, newest first' : 'Date, oldest first'}
                >
                  Date {newestFirst ? '▼' : '▲'}
                </button>
              </th>
              <th>Num</th>
              <th>Payee</th>
              <th>Category</th>
              <th>Memo</th>
              <th title="Cleared status">Clr</th>
              <th className="num">Payment</th>
              <th className="num">Deposit</th>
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
                <td colSpan={9} className="muted center">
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

// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Reconcile an account against a statement: confirm the ending date and
// balance (today's, unless changed),tick off the transactions that appear on it until the
// difference is zero, then finish. Finished reconciliations lock their
// transactions; the most recent one can be undone.
import { useCallback, useEffect, useMemo, useState } from 'react'
import { get, post, put } from '../api.js'
import { formatCents, parseAmount, centsToInput, today } from '../money.js'
import { formatTimestamp } from '../time.js'
import { navigate } from '../nav.js'

const OWED = ['credit_card', 'loan', 'liability']

// A new reconciliation starts out as of today: the bank's balance for an
// account that syncs, otherwise what the account holds today.
function StatementForm({ view, bank, initial, onSaved, onCancel, isAdmin }) {
  const a = view.account
  const now = today()
  const todaysBalance =
    bank?.balance ?? view.lines.filter((l) => l.date <= now).reduce((sum, l) => sum + l.amount, view.reconciled_balance)
  const [date, setDate] = useState(initial?.statement_date ?? now)
  const [balance, setBalance] = useState(centsToInput(initial?.statement_balance ?? todaysBalance))
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const submit = (e) => {
    e.preventDefault()
    const cents = parseAmount(balance)
    if (cents === null) {
      setError('Enter the ending balance from the statement, e.g. 1234.56.')
      return
    }
    setBusy(true)
    post(`/api/accounts/${a.id}/reconcile`, { statement_date: date, statement_balance: cents })
      .then(onSaved)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>{initial ? 'Statement details' : 'Start reconciling'}</h2>
      <p className="muted">
        {view.last
          ? `Last reconciled statement: ${view.last.statement_date}, ending balance ${formatCents(view.last.statement_balance)}. `
          : 'This account has not been reconciled yet. '}
        Opening balance for this statement: <strong>{formatCents(view.reconciled_balance)}</strong>.
      </p>
      <fieldset disabled={busy || !isAdmin}>
        <div className="row">
          <label>
            Statement ending date
            <input type="date" value={date} onChange={(e) => setDate(e.target.value)} required />
          </label>
          <label>
            Statement ending balance
            <input
              value={balance}
              onChange={(e) => setBalance(e.target.value)}
              inputMode="decimal"
              placeholder="0.00"
              onFocus={(e) => e.target.select()}
              autoFocus
              required
            />
          </label>
        </div>
        {!initial && (
          <p className="muted small-note">
            {bank
              ? `Filled in with the bank's balance as of ${bank.balance_date}.`
              : "Filled in with this account's balance today."}{' '}
            Change both to match a statement.
          </p>
        )}
        {OWED.includes(a.type) && (
          <p className="muted small-note">For a card or loan, enter what you owe as a negative number, e.g. -1250.00.</p>
        )}
      </fieldset>
      {error && <p className="error">{error}</p>}
      {isAdmin && (
        <div className="actions">
          <button type="submit" disabled={busy}>
            {initial ? 'Save' : 'Start'}
          </button>
          {onCancel && (
            <button type="button" className="secondary" onClick={onCancel}>
              Cancel
            </button>
          )}
        </div>
      )}
    </form>
  )
}

function LineTable({ title, lines, isAdmin, onToggle, onMarkAll, busy }) {
  const allCleared = lines.length > 0 && lines.every((l) => l.status === 'cleared')
  const total = lines.filter((l) => l.status === 'cleared').reduce((s, l) => s + l.amount, 0)
  return (
    <div className="reconcile-side">
      <div className="reconcile-side-head">
        <h3>{title}</h3>
        <span className="muted">
          {lines.filter((l) => l.status === 'cleared').length} of {lines.length} checked · {formatCents(Math.abs(total))}
        </span>
      </div>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th className="check-col">
                {isAdmin && lines.length > 0 && (
                  <input
                    type="checkbox"
                    checked={allCleared}
                    onChange={() => onMarkAll(lines, !allCleared)}
                    disabled={busy}
                    aria-label={`Mark all ${title.toLowerCase()}`}
                  />
                )}
              </th>
              <th>Date</th>
              <th>Num</th>
              <th>Payee</th>
              <th className="num">Amount</th>
            </tr>
          </thead>
          <tbody>
            {lines.map((l) => (
              <tr
                key={l.posting_id}
                className={`${isAdmin ? 'clickable' : ''} ${l.status === 'cleared' ? 'checked' : ''}`}
                onClick={() => isAdmin && onToggle(l)}
              >
                <td className="check-col">
                  <input
                    type="checkbox"
                    checked={l.status === 'cleared'}
                    readOnly
                    disabled={!isAdmin}
                    tabIndex={-1}
                    aria-label={`${l.payee} ${formatCents(l.amount)}`}
                  />
                </td>
                <td className="nowrap">{l.date}</td>
                <td>{l.check_number}</td>
                <td>
                  {l.payee}
                  <div className="muted small-line">{l.counterpart}</div>
                </td>
                <td className="num">{formatCents(Math.abs(l.amount))}</td>
              </tr>
            ))}
            {lines.length === 0 && (
              <tr>
                <td colSpan={5} className="muted center">
                  None
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  )
}

export default function Reconcile({ accountId, isAdmin, onChanged }) {
  const [view, setView] = useState(null)
  const [bank, setBank] = useState(null)
  const [history, setHistory] = useState([])
  const [error, setError] = useState(null)
  const [notice, setNotice] = useState(null)
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState(false)
  const [showLater, setShowLater] = useState(false)

  const load = useCallback(() => {
    Promise.all([
      get(`/api/accounts/${accountId}/reconcile`),
      get(`/api/accounts/${accountId}/reconciliations`),
      // Only a convenience: reconciling works without it.
      get('/api/bank').catch(() => null),
    ])
      .then(([v, h, b]) => {
        setBank(b?.accounts?.find((x) => x.account_id === accountId) ?? null)
        setView(v)
        setHistory(h)
        setError(null)
      })
      .catch((err) => setError(err.message))
  }, [accountId])
  useEffect(load, [load])

  const current = view?.current
  const { inStatement, later } = useMemo(() => {
    if (!view || !current) return { inStatement: [], later: [] }
    return {
      inStatement: view.lines.filter((l) => l.date <= current.statement_date),
      later: view.lines.filter((l) => l.date > current.statement_date),
    }
  }, [view, current])

  if (error && !view) return <p className="error">{error}</p>
  if (!view) return <p className="muted">Loading…</p>
  const a = view.account
  const laterChecked = later.filter((l) => l.status === 'cleared')

  // Toggle one line, updating the totals at once and confirming with the server.
  const toggle = (line) => {
    const status = line.status === 'cleared' ? 'uncleared' : 'cleared'
    const delta = status === 'cleared' ? line.amount : -line.amount
    setView({
      ...view,
      cleared_balance: view.cleared_balance + delta,
      lines: view.lines.map((l) => (l.posting_id === line.posting_id ? { ...l, status } : l)),
    })
    put(`/api/postings/${line.posting_id}/status`, { status }).catch((err) => {
      setError(err.message)
      load()
    })
  }

  const markAll = (lines, cleared) => {
    setBusy(true)
    post(`/api/accounts/${a.id}/cleared`, { posting_ids: lines.map((l) => l.posting_id), cleared })
      .then(load)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const run = (promise, message) => {
    setBusy(true)
    setNotice(null)
    promise
      .then(() => {
        setError(null)
        setNotice(message)
        load()
        onChanged()
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const difference = current ? current.statement_balance - view.cleared_balance : 0

  const finish = (adjust) => {
    if (
      adjust &&
      !window.confirm(
        `Finish with a ${formatCents(difference)} "Reconciliation adjustment" transaction dated ${current.statement_date}?`,
      )
    ) {
      return
    }
    run(post(`/api/reconciliations/${current.id}/finish`, { adjust }), `Reconciled through ${current.statement_date}.`)
  }

  const cancel = () => {
    if (window.confirm('Stop this reconciliation? Transactions you checked stay marked cleared.')) {
      run(post(`/api/reconciliations/${current.id}/cancel`), 'Reconciliation cancelled.')
    }
  }

  const undo = (r) => {
    if (
      window.confirm(
        `Undo the reconciliation of the ${r.statement_date} statement? Its ${r.lines} transactions go back to cleared and unlocked${
          r.adjustment_transaction_id ? ', and its adjustment transaction is deleted' : ''
        }.`,
      )
    ) {
      run(post(`/api/reconciliations/${r.id}/undo`), `Undid the ${r.statement_date} reconciliation.`)
    }
  }

  return (
    <section className="reconcile">
      <p>
        <a href={`#/account/${a.id}`}>← {a.name} register</a>
      </p>
      <h1>Reconcile {a.name}</h1>
      {notice && <p className="notice">{notice}</p>}
      {error && <p className="error">{error}</p>}

      {!current && <StatementForm view={view} bank={bank} onSaved={load} isAdmin={isAdmin} />}

      {current && editing && (
        <StatementForm
          view={view}
          initial={current}
          isAdmin={isAdmin}
          onSaved={() => {
            setEditing(false)
            load()
          }}
          onCancel={() => setEditing(false)}
        />
      )}

      {current && (
        <>
          <div className="reconcile-bar">
            <dl className="balances">
              <div>
                <dt>Statement ({current.statement_date})</dt>
                <dd>{formatCents(current.statement_balance)}</dd>
              </div>
              <div>
                <dt>Cleared balance</dt>
                <dd>{formatCents(view.cleared_balance)}</dd>
              </div>
              <div>
                <dt>Difference</dt>
                <dd className={difference === 0 ? 'cleared-ok' : 'negative'}>{formatCents(difference)}</dd>
              </div>
            </dl>
            {isAdmin && (
              <div className="actions">
                <button onClick={() => finish(false)} disabled={busy || difference !== 0}>
                  Finish
                </button>
                {difference !== 0 && (
                  <button className="secondary" onClick={() => finish(true)} disabled={busy}>
                    Finish with adjustment
                  </button>
                )}
                {!editing && (
                  <button className="secondary" onClick={() => setEditing(true)} disabled={busy}>
                    Edit statement
                  </button>
                )}
                <button className="danger" onClick={cancel} disabled={busy}>
                  Cancel
                </button>
              </div>
            )}
          </div>
          <p className="muted small-note">
            Opening balance {formatCents(view.reconciled_balance)} (everything already reconciled). Check each transaction
            that appears on the statement until the difference is $0.00.
          </p>

          <div className="reconcile-grid">
            <LineTable
              title="Payments and charges"
              lines={inStatement.filter((l) => l.amount < 0)}
              isAdmin={isAdmin}
              onToggle={toggle}
              onMarkAll={markAll}
              busy={busy}
            />
            <LineTable
              title="Deposits and credits"
              lines={inStatement.filter((l) => l.amount >= 0)}
              isAdmin={isAdmin}
              onToggle={toggle}
              onMarkAll={markAll}
              busy={busy}
            />
          </div>

          {laterChecked.length > 0 && (
            <div className="clear-status">
              <span>
                {laterChecked.length} transaction{laterChecked.length === 1 ? ' dated after the statement is' : 's dated after the statement are'}{' '}
                checked ({formatCents(laterChecked.reduce((s, l) => s + l.amount, 0))}) and count toward the cleared balance.
                Uncheck {laterChecked.length === 1 ? 'it' : 'them'} unless {laterChecked.length === 1 ? 'it appears' : 'they appear'}{' '}
                on this statement.
              </span>
              {isAdmin && (
                <button className="link" onClick={() => markAll(laterChecked, false)} disabled={busy}>
                  Uncheck {laterChecked.length === 1 ? 'it' : 'them'}
                </button>
              )}
            </div>
          )}
          {later.length > 0 && (
            <p>
              <button className="link" onClick={() => setShowLater(!showLater)}>
                {showLater ? 'Hide' : 'Show'} {later.length} transaction{later.length === 1 ? '' : 's'} dated after{' '}
                {current.statement_date}
              </button>
            </p>
          )}
          {showLater && (
            <div className="reconcile-grid">
              <LineTable
                title="Later payments"
                lines={later.filter((l) => l.amount < 0)}
                isAdmin={isAdmin}
                onToggle={toggle}
                onMarkAll={markAll}
                busy={busy}
              />
              <LineTable
                title="Later deposits"
                lines={later.filter((l) => l.amount >= 0)}
                isAdmin={isAdmin}
                onToggle={toggle}
                onMarkAll={markAll}
                busy={busy}
              />
            </div>
          )}
        </>
      )}

      <h2>Reconciliation history</h2>
      {history.length === 0 ? (
        <p className="muted">No statements reconciled yet.</p>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Statement date</th>
              <th className="num">Ending balance</th>
              <th className="num">Transactions</th>
              <th>Adjustment</th>
              <th>Finished</th>
              <th>By</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {history.map((r, i) => (
              <tr key={r.id}>
                <td>{r.statement_date}</td>
                <td className="num">{formatCents(r.statement_balance)}</td>
                <td className="num">{r.lines}</td>
                <td>{r.adjustment_transaction_id ? 'Yes' : ''}</td>
                <td className="nowrap">{r.finished_at ? formatTimestamp(r.finished_at) : ''}</td>
                <td>{r.username}</td>
                <td className="actions-cell">
                  {isAdmin && i === 0 && !current && (
                    <button className="link danger" onClick={() => undo(r)} disabled={busy}>
                      Undo
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <p>
        <button className="secondary" onClick={() => navigate(`account/${a.id}`)}>
          Back to register
        </button>
      </p>
    </section>
  )
}

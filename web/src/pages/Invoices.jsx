// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Invoices sent and waiting to be paid. They change no balance or report
// until marked paid, which records the deposit.
import { useCallback, useEffect, useState } from 'react'
import { del, get, post, put, useGet } from '../api.js'
import { categoryDepth, centsToInput, formatCents, isoDate, parseAmount, today } from '../money.js'

// daysUntil("2026-12-01") is how many days from today that is; negative
// once it has passed.
const daysUntil = (date) => Math.round((Date.parse(date) - Date.parse(today())) / 86400000)

const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`

function dueLabel(invoice) {
  const days = daysUntil(invoice.due_on)
  if (days < 0) return `${plural(-days, 'day')} overdue`
  if (days === 0) return 'Due today'
  return `Due in ${plural(days, 'day')}`
}

const total = (list) => list.reduce((s, v) => s + v.amount, 0)

// addDays("2026-01-31", 30) -> "2026-03-02".
function addDays(date, n) {
  const [y, m, d] = date.split('-').map(Number)
  return isoDate(new Date(y, m - 1, d + n))
}

const TERMS_DAYS = 30

// Subcategories are indented under their parent with non-breaking spaces,
// which option text keeps.
const categoryLabel = (c) => String.fromCharCode(160).repeat(categoryDepth(c) * 4) + c.name

export default function Invoices({ accounts, categories, isAdmin, onChanged }) {
  const [invoices, setInvoices] = useState(null)
  const [error, setError] = useState(null)
  const [editing, setEditing] = useState(null) // an invoice, or 'new'
  const [paying, setPaying] = useState(null)
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    get('/api/invoices')
      .then((list) => {
        setInvoices(list)
        setError(null)
      })
      .catch((err) => setError(err.message))
  }, [])
  useEffect(load, [load])

  if (!invoices) {
    return error ? <p className="error">{error}</p> : <p className="muted">Loading…</p>
  }

  const open = invoices.filter((v) => !v.paid_on)
  const paid = invoices.filter((v) => v.paid_on).sort((a, b) => b.paid_on.localeCompare(a.paid_on) || b.id - a.id)
  const overdue = open.filter((v) => daysUntil(v.due_on) < 0)
  const soon = open.filter((v) => daysUntil(v.due_on) >= 0 && daysUntil(v.due_on) <= TERMS_DAYS)
  const accountName = (id) => accounts.find((a) => a.id === id)?.name

  // accountsChanged: the change also added or removed a transaction.
  const done = (accountsChanged) => {
    setEditing(null)
    setPaying(null)
    load()
    if (accountsChanged) onChanged()
  }

  const reopen = (v) => {
    const where = accountName(v.paid_account_id) ?? 'the account'
    const what = v.payment_linked
      ? `The linked deposit stays in ${where}.`
      : `The ${formatCents(v.amount)} payment from ${v.client} will be deleted from ${where}.`
    if (!window.confirm(`Reopen this invoice? ${what}`)) return
    setBusy(true)
    post(`/api/invoices/${v.id}/reopen`)
      .then(() => done(true))
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const remove = (v) => {
    if (!window.confirm('Remove this paid invoice from the list? Its payment stays in the register.')) return
    setBusy(true)
    del(`/api/invoices/${v.id}`)
      .then(() => done(false))
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <section>
      <h1>Invoices</h1>
      <p className="muted">
        Money you're waiting on. Nothing here counts in balances or reports until you mark it paid.
      </p>
      {error && <p className="error">{error}</p>}

      <dl className="totals plain">
        <div>
          <dt>Waiting on</dt>
          <dd>{formatCents(total(open))}</dd>
          <span className="muted">{plural(open.length, 'invoice')}</span>
        </div>
        <div>
          <dt>Overdue</dt>
          <dd>
            <span className={overdue.length > 0 ? 'negative' : ''}>{formatCents(total(overdue))}</span>
          </dd>
          <span className="muted">{plural(overdue.length, 'invoice')}</span>
        </div>
        <div>
          <dt>Due in the next {TERMS_DAYS} days</dt>
          <dd>{formatCents(total(soon))}</dd>
          <span className="muted">{plural(soon.length, 'invoice')}</span>
        </div>
      </dl>

      {isAdmin && (
        <p>
          <button onClick={() => setEditing('new')}>Add invoice</button>
        </p>
      )}

      <h2>Open</h2>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Due</th>
              <th>Status</th>
              <th>Client</th>
              <th>Invoice</th>
              <th>Sent</th>
              <th className="num">Amount</th>
              {isAdmin && <th />}
            </tr>
          </thead>
          <tbody>
            {open.map((v) => (
              <tr key={v.id}>
                <td className="nowrap">{v.due_on}</td>
                <td className={`nowrap ${daysUntil(v.due_on) < 0 ? 'negative' : ''}`}>{dueLabel(v)}</td>
                <td>
                  {v.client}
                  {v.memo && <div className="tags">{v.memo}</div>}
                </td>
                <td>{v.number}</td>
                <td className="nowrap">{v.issued_on}</td>
                <td className="num">{formatCents(v.amount)}</td>
                {isAdmin && (
                  <td className="nowrap">
                    <div className="actions-cell">
                      <button className="link" onClick={() => setPaying(v)}>
                        Mark paid
                      </button>
                      <button className="link" onClick={() => setEditing(v)}>
                        Edit
                      </button>
                    </div>
                  </td>
                )}
              </tr>
            ))}
            {open.length === 0 && (
              <tr>
                <td colSpan={isAdmin ? 7 : 6} className="muted center">
                  No open invoices.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {paid.length > 0 && (
        <>
          <h2>Paid</h2>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Paid</th>
                  <th>Client</th>
                  <th>Invoice</th>
                  <th>Into</th>
                  <th className="num">Amount</th>
                  {isAdmin && <th />}
                </tr>
              </thead>
              <tbody>
                {paid.map((v) => (
                  <tr key={v.id}>
                    <td className="nowrap">{v.paid_on}</td>
                    <td>{v.client}</td>
                    <td>{v.number}</td>
                    <td>
                      <a href={`#/account/${v.paid_account_id}`}>{accountName(v.paid_account_id)}</a>
                    </td>
                    <td className="num">{formatCents(v.amount)}</td>
                    {isAdmin && (
                      <td className="nowrap">
                        <div className="actions-cell">
                          <button className="link" onClick={() => reopen(v)} disabled={busy}>
                            Reopen
                          </button>
                          <button className="link danger" onClick={() => remove(v)} disabled={busy}>
                            Remove
                          </button>
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}

      {editing !== null && (
        <InvoiceForm
          invoice={editing === 'new' ? null : editing}
          invoices={invoices}
          categories={categories}
          onClose={() => setEditing(null)}
          onSaved={() => done(false)}
        />
      )}
      {paying && (
        <PayForm
          invoice={paying}
          accounts={accounts}
          categories={categories}
          lastAccountId={paid[0]?.paid_account_id}
          onClose={() => setPaying(null)}
          onSaved={() => done(true)}
        />
      )}
    </section>
  )
}

function InvoiceForm({ invoice, invoices, categories, onClose, onSaved }) {
  const [form, setForm] = useState(() => {
    if (invoice) {
      return {
        client: invoice.client,
        number: invoice.number,
        issued_on: invoice.issued_on,
        due_on: invoice.due_on,
        amount: centsToInput(invoice.amount),
        category_id: invoice.category_id ?? '',
        memo: invoice.memo,
      }
    }
    // Start with the category used last.
    const latest = invoices.reduce((a, v) => (!a || v.id > a.id ? v : a), null)
    return {
      client: '',
      number: '',
      issued_on: today(),
      due_on: addDays(today(), TERMS_DAYS),
      amount: '',
      category_id: latest?.category_id ?? '',
      memo: '',
    }
  })
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const set = (field) => (e) => setForm({ ...form, [field]: e.target.value })

  // Moving the invoice date keeps the same number of days to pay.
  const setIssued = (e) => {
    const issued = e.target.value
    const terms = Math.round((Date.parse(form.due_on) - Date.parse(form.issued_on)) / 86400000)
    const keep = issued && Number.isFinite(terms) && terms >= 0
    setForm({ ...form, issued_on: issued, due_on: keep ? addDays(issued, terms) : form.due_on })
  }

  const run = (promise) => {
    setBusy(true)
    promise
      .then(onSaved)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const save = (e) => {
    e.preventDefault()
    const amount = parseAmount(form.amount)
    if (amount === null || amount <= 0) {
      setError('Enter an amount greater than zero.')
      return
    }
    const body = { ...form, amount, category_id: form.category_id ? Number(form.category_id) : null }
    run(invoice ? put(`/api/invoices/${invoice.id}`, body) : post('/api/invoices', body))
  }

  const clients = [...new Set(invoices.map((v) => v.client))].sort((a, b) => a.localeCompare(b))
  const income = categories.filter((c) => c.kind === 'income' && (!c.hidden || c.id === invoice?.category_id))

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={save}>
        <h2>{invoice ? 'Edit invoice' : 'New invoice'}</h2>
        <fieldset disabled={busy}>
          <div className="row">
            <label className="grow">
              Client
              <input value={form.client} onChange={set('client')} list="invoice-clients" maxLength={200} autoFocus required />
              <datalist id="invoice-clients">
                {clients.map((c) => (
                  <option key={c} value={c} />
                ))}
              </datalist>
            </label>
            <label>
              Invoice number
              <input value={form.number} onChange={set('number')} maxLength={50} />
            </label>
          </div>
          <div className="row">
            <label>
              Sent
              <input type="date" value={form.issued_on} onChange={setIssued} required />
            </label>
            <label>
              Due
              <input type="date" value={form.due_on} min={form.issued_on} onChange={set('due_on')} required />
            </label>
            <label>
              Amount
              <input value={form.amount} onChange={set('amount')} inputMode="decimal" placeholder="0.00" required />
            </label>
          </div>
          <label>
            Income category
            <select value={form.category_id} onChange={set('category_id')}>
              <option value="">Uncategorized</option>
              {income.map((c) => (
                <option key={c.id} value={c.id}>
                  {categoryLabel(c)}
                </option>
              ))}
            </select>
          </label>
          <label>
            Memo
            <input value={form.memo} onChange={set('memo')} maxLength={500} />
          </label>
        </fieldset>
        {error && <p className="error">{error}</p>}
        <div className="actions">
          <button type="submit" disabled={busy}>
            Save
          </button>
          <button type="button" className="secondary" onClick={onClose}>
            Cancel
          </button>
          {invoice && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => {
                if (window.confirm('Delete this invoice? This cannot be undone (it stays in the audit log).')) {
                  run(del(`/api/invoices/${invoice.id}`))
                }
              }}
            >
              Delete
            </button>
          )}
        </div>
      </form>
    </div>
  )
}

// PayForm marks an invoice paid, either by recording the deposit or by
// linking one already in a register, so the money isn't counted twice.
function PayForm({ invoice, accounts, categories, lastAccountId, onClose, onSaved }) {
  const choices = accounts.filter((a) => !a.closed)
  const initial =
    choices.find((a) => a.id === lastAccountId) ?? choices.find((a) => a.type === 'checking') ?? choices[0]
  const { data: found, error: findError } = useGet(`/api/invoices/${invoice.id}/candidates`)
  // 'new', a transaction ID, or null until chosen. With no matching
  // deposit, recording a new one is the only choice.
  const [picked, setPicked] = useState(null)
  const choice = picked ?? (found?.length === 0 || findError ? 'new' : null)
  const [date, setDate] = useState(today())
  const [accountId, setAccountId] = useState(initial?.id ?? '')
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const ready = choice === 'new' ? choices.length > 0 && date !== '' : choice !== null

  const save = (e) => {
    e.preventDefault()
    if (!ready) return
    setBusy(true)
    const request =
      choice === 'new'
        ? post(`/api/invoices/${invoice.id}/pay`, { date, account_id: Number(accountId) })
        : post(`/api/invoices/${invoice.id}/link`, { transaction_id: choice })
    request
      .then(() => onSaved())
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const describe = (c) => {
    const account = accounts.find((a) => a.id === c.account_id)?.name
    const category = c.split
      ? 'Split'
      : (categories.find((x) => x.id === c.category_id)?.full_name ?? 'Uncategorized')
    return [c.payee || '(no payee)', account, category, c.memo].filter(Boolean).join(' · ')
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={save}>
        <h2>Mark paid</h2>
        <p>
          {invoice.client}
          {invoice.number && `, invoice ${invoice.number}`}: <strong>{formatCents(invoice.amount)}</strong>
        </p>
        {!found && !findError && <p className="muted">Looking for a matching deposit…</p>}
        {findError && <p className="error">Couldn't look for matching deposits: {findError}</p>}
        <fieldset disabled={busy}>
          {found?.length > 0 && (
            <>
              <p>
                {found.length === 1 ? 'A deposit' : 'Deposits'} of this amount {found.length === 1 ? 'is' : 'are'}{' '}
                already recorded. Is one of them this payment?
              </p>
              <div className="choices">
                {found.map((c) => (
                  <label key={c.transaction_id} className="check">
                    <input
                      type="radio"
                      name="payment"
                      checked={choice === c.transaction_id}
                      onChange={() => setPicked(c.transaction_id)}
                    />
                    <span>
                      <strong>{c.date}</strong> {describe(c)}
                    </span>
                  </label>
                ))}
              </div>
              <label className="check">
                <input type="radio" name="payment" checked={choice === 'new'} onChange={() => setPicked('new')} />
                <span>None of these: record a new deposit</span>
              </label>
            </>
          )}
          {choice === 'new' && (
            <div className="row">
              <label>
                Date received
                <input type="date" value={date} onChange={(e) => setDate(e.target.value)} required />
              </label>
              <label className="grow">
                Deposit into
                <select value={accountId} onChange={(e) => setAccountId(e.target.value)} required>
                  {choices.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </label>
            </div>
          )}
        </fieldset>
        {choice === 'new' && <p className="muted">This adds the deposit to that account.</p>}
        {choice !== null && choice !== 'new' && (
          <p className="muted">The deposit stays as it is, including its category.</p>
        )}
        {choice === 'new' && choices.length === 0 && <p className="hint">Add an account first.</p>}
        {error && <p className="error">{error}</p>}
        <div className="actions">
          <button type="submit" disabled={busy || !ready}>
            {choice !== null && choice !== 'new' ? 'Link deposit' : 'Record payment'}
          </button>
          <button type="button" className="secondary" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </div>
  )
}

// OpenInvoicesNote is the Overview's one-line reminder; it shows nothing
// when there are no open invoices.
export function OpenInvoicesNote() {
  const { data } = useGet('/api/invoices')
  const open = data?.filter((v) => !v.paid_on) ?? []
  if (open.length === 0) return null
  const overdue = open.filter((v) => daysUntil(v.due_on) < 0)
  return (
    <p className="hint">
      <a href="#/invoices">{plural(open.length, 'open invoice')}</a>: {formatCents(total(open))} waiting
      {overdue.length > 0 && (
        <span className="negative">
          , {formatCents(total(overdue))} overdue ({overdue.length})
        </span>
      )}
      .
    </p>
  )
}

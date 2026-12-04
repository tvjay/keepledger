// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Add or edit a transaction from one account's point of view, Quicken-style:
// a payment or deposit, paid to (or from) one category or account, or split
// across several. Underneath, it builds postings that sum to zero.
import { useEffect, useState } from 'react'
import { del, get, post, put } from '../api.js'
import { categoryDepth, centsToInput, formatCents, parseAmount, today } from '../money.js'
import NewCategory from './NewCategory.jsx'

const emptyLine = () => ({ target: '', amount: '', memo: '' })

const TRANSFER_PAYEE = 'Transfer'

// Subcategories are indented under their parent (the list is sorted by full
// name, so children follow it). Option text collapses ordinary spaces but
// keeps non-breaking ones.
const NBSP = String.fromCharCode(160)

function categoryLabel(c) {
  const name = NBSP.repeat(categoryDepth(c) * 4) + c.name
  return c.tax_deductible ? `${name} (tax deductible)` : name
}

// target strings: '' uncategorized, 'c:<id>' category, 'a:<id>' account.
const targetOf = (p) => (p.account_id ? `a:${p.account_id}` : p.category_id ? `c:${p.category_id}` : '')

function postingFor(target) {
  if (target.startsWith('a:')) return { account_id: Number(target.slice(2)) }
  if (target.startsWith('c:')) return { category_id: Number(target.slice(2)) }
  return {}
}

// Info is an explanation shown while its mark is hovered, or focused by a tap
// or the keyboard. It isn't a button, so it works in a read-only form too.
function Info({ label, children }) {
  return (
    <span className="info" tabIndex={0} aria-label={label}>
      ⓘ
      <span className="info-tip" role="tooltip">
        {children}
      </span>
    </span>
  )
}

export default function TransactionEditor({ accountId, transactionId, accounts, categories, readOnly, onClose, onSaved, onCategoryAdded }) {
  const [loaded, setLoaded] = useState(transactionId === null)
  const [form, setForm] = useState({
    date: today(),
    check_number: '',
    payee: '',
    memo: '',
    direction: 'payment',
    amount: '',
    status: 'uncleared',
    tags: '',
    kind: 'normal',
    hidden_from_reports: false,
    tax_deductible: false,
  })
  const [lines, setLines] = useState([emptyLine()])
  const [loadedMemo, setLoadedMemo] = useState(false) // a line came with a memo
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  // The line a new category is being added for, and ones added here, kept
  // until the reloaded list has them.
  const [addingFor, setAddingFor] = useState(null)
  const [added, setAdded] = useState([])

  useEffect(() => {
    if (transactionId === null) return
    get(`/api/transactions/${transactionId}`)
      .then((t) => {
        // This account's line is the "main" one; the rest are where the
        // money went or came from.
        const mainIdx = Math.max(0, t.postings.findIndex((p) => p.account_id === accountId))
        const main = t.postings[mainIdx]
        const dir = main.amount > 0 ? 1 : -1
        setForm({
          date: t.date,
          check_number: t.check_number,
          payee: t.payee,
          memo: t.memo,
          direction: dir > 0 ? 'deposit' : 'payment',
          amount: centsToInput(Math.abs(main.amount)),
          status: main.status,
          tags: t.tags.join(', '),
          kind: t.kind,
          hidden_from_reports: t.hidden_from_reports,
          tax_deductible: t.tax_deductible,
        })
        const others = t.postings.filter((_, i) => i !== mainIdx)
        setLines(
          others.map((p) => ({
            target: targetOf(p),
            amount: centsToInput(-p.amount * dir),
            memo: p.memo,
          })),
        )
        setLoadedMemo(others.some((p) => p.memo !== ''))
        setLoaded(true)
      })
      .catch((err) => setError(err.message))
  }, [transactionId, accountId])

  const set = (field) => (e) => setForm({ ...form, [field]: e.target.value })
  // created is the category behind value when it was only just added.
  const setLine = (i, field, value, created) => {
    if (value === 'new') {
      setAddingFor(i)
      return
    }
    setLines(lines.map((l, j) => (j === i ? { ...l, [field]: value } : l)))
    // Choosing a tax-deductible category marks the transaction deductible
    // (it can still be unchecked).
    if (field === 'target' && value.startsWith('c:')) {
      const cat = created ?? allCategories.find((c) => c.id === Number(value.slice(2)))
      if (cat?.tax_deductible) setForm((f) => ({ ...f, tax_deductible: true }))
    }
    // A transfer gets the payee "Transfer", unless one was typed. Choosing
    // something else takes the automatic "Transfer" back out.
    if (field === 'target' && lines.length === 1) {
      const transfer = value.startsWith('a:')
      setForm((f) => {
        if (transfer && f.payee.trim() === '') return { ...f, payee: TRANSFER_PAYEE }
        if (!transfer && f.payee === TRANSFER_PAYEE) return { ...f, payee: '' }
        return f
      })
    }
  }

  const allCategories = [...categories, ...added.filter((a) => !categories.some((c) => c.id === a.id))]
  const categoryAdded = (c) => {
    // The server's answer may lack the full name the list is shown with.
    const parent = allCategories.find((p) => p.id === c.parent_id)
    const full = { ...c, full_name: c.full_name || (parent ? `${parent.full_name}:${c.name}` : c.name) }
    setAdded((list) => [...list, full])
    setLine(addingFor, 'target', `c:${c.id}`, full)
    setAddingFor(null)
    onCategoryAdded()
  }

  const total = parseAmount(form.amount)
  // Reconciled transactions keep their date and amounts (the server enforces
  // it too); payee, categories, memo and tags can still change.
  const locked = form.status === 'reconciled'
  const split = lines.length > 1
  // A line has its own memo only to tell split lines apart, so a single
  // line shows one only if it already has it.
  const lineMemo = split || loadedMemo || (lines[0]?.memo ?? '') !== ''
  const lineAmounts = lines.map((l) => (split ? parseAmount(l.amount) : total))
  const assigned = lineAmounts.reduce((s, a) => s + (a ?? 0), 0)
  const remaining = total === null ? null : total - assigned

  const save = (e) => {
    e.preventDefault()
    if (total === null || total < 0) {
      setError('Enter the amount as a positive number; choose Payment or Deposit for the direction.')
      return
    }
    if (lineAmounts.some((a) => a === null)) {
      setError('Every split line needs an amount.')
      return
    }
    if (remaining !== 0) {
      setError(`Split lines must add up to the total; ${formatCents(remaining)} is unassigned.`)
      return
    }
    const dir = form.direction === 'deposit' ? 1 : -1
    const body = {
      date: form.date,
      check_number: form.check_number,
      payee: form.payee,
      memo: form.memo,
      hidden_from_reports: form.hidden_from_reports,
      tax_deductible: form.tax_deductible,
      tags: form.tags
        .split(',')
        .map((t) => t.trim())
        .filter(Boolean),
      postings: [
        { account_id: accountId, amount: dir * total, status: form.status, memo: '' },
        ...lines.map((l, i) => ({ ...postingFor(l.target), amount: -dir * lineAmounts[i], memo: l.memo })),
      ],
    }
    setBusy(true)
    const req = transactionId === null ? post('/api/transactions', body) : put(`/api/transactions/${transactionId}`, body)
    req
      .then(onSaved)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const remove = () => {
    if (!window.confirm('Delete this transaction? This cannot be undone (it stays in the audit log).')) return
    setBusy(true)
    del(`/api/transactions/${transactionId}`)
      .then(onSaved)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  // Income first for deposits, expenses first for payments.
  const kinds = form.direction === 'deposit' ? ['income', 'expense'] : ['expense', 'income']
  const kindLabel = { income: 'Income', expense: 'Expense' }
  const targetOptions = (current) => {
    const groups = kinds.map((kind) => [
      kindLabel[kind],
      allCategories
        .filter((c) => c.kind === kind && (!c.hidden || current === `c:${c.id}`))
        .map((c) => [`c:${c.id}`, categoryLabel(c)]),
    ])
    groups.push([
      'Transfer to/from account',
      accounts
        .filter((a) => a.id !== accountId && (!a.closed || current === `a:${a.id}`))
        .map((a) => [`a:${a.id}`, `[${a.name}]`]),
    ])
    return (
      <>
        <option value="">Uncategorized</option>
        <option value="new">+ New category…</option>
        {groups
          .filter(([, options]) => options.length > 0)
          .map(([label, options]) => (
            <optgroup key={label} label={label}>
              {options.map(([value, text]) => (
                <option key={value} value={value}>
                  {text}
                </option>
              ))}
            </optgroup>
          ))}
      </>
    )
  }

  const targetSelect = (l, i) => (
    <select value={addingFor === i ? 'new' : l.target} onChange={(e) => setLine(i, 'target', e.target.value)}>
      {targetOptions(l.target)}
    </select>
  )
  const memoInput = (l, i) => <input value={l.memo} onChange={(e) => setLine(i, 'memo', e.target.value)} maxLength={1000} />

  const title = readOnly ? 'Transaction' : transactionId === null ? 'New transaction' : 'Edit transaction'

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={save}>
        <h2>
          {title}
          {form.kind === 'opening' && <span className="badge">opening balance</span>}
        </h2>
        {!loaded && !error && <p className="muted">Loading…</p>}
        {loaded && (
          <fieldset disabled={readOnly || busy}>
            <div className="row">
              <label>
                Date
                <input type="date" value={form.date} onChange={set('date')} disabled={locked} required />
              </label>
              <label className="small">
                Num
                <input value={form.check_number} onChange={set('check_number')} maxLength={20} />
              </label>
              <label className="grow">
                Payee
                <input value={form.payee} onChange={set('payee')} maxLength={200} autoFocus={!readOnly} />
              </label>
            </div>
            <div className="row">
              <label>
                Type
                <select value={form.direction} onChange={set('direction')} disabled={locked}>
                  <option value="payment">Payment (money out)</option>
                  <option value="deposit">Deposit (money in)</option>
                </select>
              </label>
              <label>
                Amount
                <input
                  value={form.amount}
                  onChange={set('amount')}
                  inputMode="decimal"
                  placeholder="0.00"
                  disabled={locked}
                  required
                />
              </label>
              <label>
                Status
                <select value={form.status} onChange={set('status')} disabled={locked}>
                  <option value="uncleared">Uncleared</option>
                  <option value="cleared">Cleared</option>
                  {locked && <option value="reconciled">Reconciled</option>}
                </select>
              </label>
            </div>

            {locked && !readOnly && (
              <p className="hint">
                This transaction is reconciled, so its date and amounts are locked. You can still change the payee,
                category, memo and tags.
              </p>
            )}
            {split ? (
              <table className="lines">
                <thead>
                  <tr>
                    <th>Split</th>
                    <th>Line memo</th>
                    <th className="num">Amount</th>
                    {!readOnly && <th />}
                  </tr>
                </thead>
                <tbody>
                  {lines.map((l, i) => (
                    <tr key={i}>
                      <td>{targetSelect(l, i)}</td>
                      <td>{memoInput(l, i)}</td>
                      <td>
                        <input
                          className="num"
                          value={l.amount}
                          disabled={locked}
                          onChange={(e) => setLine(i, 'amount', e.target.value)}
                          inputMode="decimal"
                          placeholder="0.00"
                        />
                      </td>
                      {!readOnly && (
                        <td>
                          <button
                            type="button"
                            className="link"
                            onClick={() => {
                              setAddingFor(null)
                              setLines(lines.filter((_, j) => j !== i))
                            }}
                          >
                            Remove
                          </button>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              lines.map((l, i) => (
                <div className="row" key={i}>
                  <label className="grow">
                    Category or transfer
                    {targetSelect(l, i)}
                  </label>
                  {lineMemo && (
                    <label className="grow">
                      Line memo
                      {memoInput(l, i)}
                    </label>
                  )}
                </div>
              ))
            )}
            {addingFor !== null && (
              <NewCategory
                categories={allCategories}
                defaultKind={kinds[0]}
                onCreated={categoryAdded}
                onCancel={() => setAddingFor(null)}
              />
            )}
            {!readOnly && (
              <p className="split-tools">
                <button
                  type="button"
                  className="link"
                  onClick={() => {
                    // Going from one line to a split: the first line keeps the full amount.
                    const first = split ? lines : [{ ...lines[0], amount: form.amount }]
                    setLines([...first, emptyLine()])
                  }}
                >
                  {split ? 'Add split line' : 'Split this transaction'}
                </button>
                {split && remaining !== null && (
                  <span className={remaining === 0 ? 'muted' : 'error'}>
                    {remaining === 0 ? 'Fully assigned' : `Unassigned: ${formatCents(remaining)}`}
                  </span>
                )}
              </p>
            )}

            <label>
              Memo
              <input value={form.memo} onChange={set('memo')} maxLength={1000} />
            </label>
            <label>
              Tags (comma-separated)
              <input value={form.tags} onChange={set('tags')} placeholder="e.g. vacation, rental" />
            </label>
            <div className="options">
              <span className="option">
                <label className="check">
                  <input
                    type="checkbox"
                    checked={form.tax_deductible}
                    onChange={(e) => setForm({ ...form, tax_deductible: e.target.checked })}
                  />{' '}
                  Tax deductible
                </label>
                <Info label="About tax deductible">
                  Included in the tax deduction report. Checked automatically when you choose a tax-deductible category.
                </Info>
              </span>
              <span className="option">
                <label className="check">
                  <input
                    type="checkbox"
                    checked={form.hidden_from_reports}
                    onChange={(e) => setForm({ ...form, hidden_from_reports: e.target.checked })}
                  />{' '}
                  Hide from reports
                </label>
                <Info label="About hiding from reports">
                  For money that nets out, like a purchase that was reimbursed (hide both the purchase and the
                  reimbursement). It stays out of income and expense reports but still counts in this register, account
                  balances and reconciliation.
                </Info>
              </span>
            </div>
          </fieldset>
        )}
        {error && <p className="error">{error}</p>}
        <div className="actions">
          {!readOnly && loaded && (
            <button type="submit" disabled={busy}>
              Save
            </button>
          )}
          <button type="button" className="secondary" onClick={onClose}>
            {readOnly ? 'Close' : 'Cancel'}
          </button>
          {!readOnly && transactionId !== null && loaded && !locked && (
            <button type="button" className="danger" onClick={remove} disabled={busy}>
              Delete
            </button>
          )}
        </div>
      </form>
    </div>
  )
}

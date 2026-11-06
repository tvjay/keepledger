// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { del, post, put } from '../api.js'
import { ACCOUNT_TYPES, parseAmount, today } from '../money.js'

// Create an account (account is undefined) or edit one.
export default function AccountForm({ account, onSaved, onDeleted, onCancel }) {
  const editing = Boolean(account)
  const [form, setForm] = useState({
    name: account?.name ?? '',
    type: account?.type ?? 'checking',
    institution: account?.institution ?? '',
    number_last4: account?.number_last4 ?? '',
    opened_on: account?.opened_on ?? '',
    closed: account?.closed ?? false,
    notes: account?.notes ?? '',
    opening_balance: '',
    opening_date: today(),
  })
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const set = (field) => (e) =>
    setForm({ ...form, [field]: e.target.type === 'checkbox' ? e.target.checked : e.target.value })

  const save = (e) => {
    e.preventDefault()
    const body = {
      name: form.name,
      type: form.type,
      institution: form.institution,
      number_last4: form.number_last4,
      opened_on: form.opened_on || null,
      closed: form.closed,
      notes: form.notes,
    }
    if (!editing) {
      const opening = form.opening_balance.trim() === '' ? 0 : parseAmount(form.opening_balance)
      if (opening === null) {
        setError('Opening balance must be an amount, e.g. 1234.56 or -500 for money owed.')
        return
      }
      body.opening_balance = opening
      body.opening_date = form.opening_date
    }
    setBusy(true)
    const req = editing ? put(`/api/accounts/${account.id}`, body) : post('/api/accounts', body)
    req
      .then(onSaved)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const remove = () => {
    if (!window.confirm(`Delete the account "${account.name}"?`)) return
    setBusy(true)
    del(`/api/accounts/${account.id}`)
      .then(onDeleted)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const owed = ['credit_card', 'loan', 'liability'].includes(form.type)

  return (
    <form className="card" onSubmit={save}>
      <h1>{editing ? `Edit ${account.name}` : 'Add account'}</h1>
      <fieldset disabled={busy}>
        <div className="row">
          <label className="grow">
            Name
            <input value={form.name} onChange={set('name')} maxLength={100} required autoFocus />
          </label>
          <label>
            Type
            <select value={form.type} onChange={set('type')}>
              {ACCOUNT_TYPES.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
        </div>
        <div className="row">
          <label className="grow">
            Institution
            <input value={form.institution} onChange={set('institution')} maxLength={100} />
          </label>
          <label className="small">
            Last 4 digits
            <input value={form.number_last4} onChange={set('number_last4')} maxLength={4} pattern="[0-9]{0,4}" />
          </label>
          <label>
            Opened
            <input type="date" value={form.opened_on} onChange={set('opened_on')} />
          </label>
        </div>
        {!editing && (
          <div className="row">
            <label>
              Opening balance
              <input value={form.opening_balance} onChange={set('opening_balance')} inputMode="decimal" placeholder="0.00" />
            </label>
            <label>
              As of
              <input type="date" value={form.opening_date} onChange={set('opening_date')} />
            </label>
          </div>
        )}
        {!editing && owed && (
          <p className="muted">For a card or loan, enter what you owe as a negative number, e.g. -1250.00.</p>
        )}
        <label>
          Notes
          <textarea value={form.notes} onChange={set('notes')} rows={3} maxLength={2000} />
        </label>
        {editing && (
          <label className="check">
            <input type="checkbox" checked={form.closed} onChange={set('closed')} /> Closed (hidden from the sidebar; history is kept)
          </label>
        )}
      </fieldset>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="submit" disabled={busy}>
          {editing ? 'Save' : 'Add account'}
        </button>
        <button type="button" className="secondary" onClick={onCancel}>
          Cancel
        </button>
        {editing && (
          <button type="button" className="danger" onClick={remove} disabled={busy}>
            Delete account
          </button>
        )}
      </div>
    </form>
  )
}

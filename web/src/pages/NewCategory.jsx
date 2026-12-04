// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Add a category without leaving the form that needs it. It sits inside
// that form, so it has no form of its own: Enter adds the category rather
// than saving the form around it.
import { useState } from 'react'
import { post } from '../api.js'

export default function NewCategory({ categories, defaultKind, onCreated, onCancel }) {
  const [name, setName] = useState('')
  const [parentId, setParentId] = useState('')
  const [kind, setKind] = useState(defaultKind)
  const [taxDeductible, setTaxDeductible] = useState(false)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  // A subcategory is the same kind as its parent.
  const parent = categories.find((c) => c.id === Number(parentId))

  const add = () => {
    if (busy || !name.trim()) return
    setBusy(true)
    setError(null)
    post('/api/categories', {
      name,
      kind: parent ? parent.kind : kind,
      parent_id: parent ? parent.id : null,
      tax_line: '',
      hidden: false,
      tax_deductible: taxDeductible,
    })
      .then(onCreated)
      .catch((err) => {
        setError(err.message)
        setBusy(false)
      })
  }

  const onKeyDown = (e) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      add()
    }
  }

  return (
    <div className="new-category" onKeyDown={onKeyDown}>
      <div className="row">
        <label className="grow">
          New category name
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} autoFocus />
        </label>
        <label>
          Inside
          <select value={parentId} onChange={(e) => setParentId(e.target.value)}>
            <option value="">(top level)</option>
            {categories.map((c) => (
              <option key={c.id} value={c.id}>
                {c.full_name}
              </option>
            ))}
          </select>
        </label>
        {!parent && (
          <label>
            Kind
            <select value={kind} onChange={(e) => setKind(e.target.value)}>
              <option value="expense">Expense</option>
              <option value="income">Income</option>
            </select>
          </label>
        )}
      </div>
      <label className="check">
        <input type="checkbox" checked={taxDeductible} onChange={(e) => setTaxDeductible(e.target.checked)} /> Tax
        deductible
      </label>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="button" onClick={add} disabled={busy || !name.trim()}>
          Add category
        </button>
        <button type="button" className="secondary" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
    </div>
  )
}

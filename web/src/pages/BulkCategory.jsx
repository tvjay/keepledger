// SPDX-License-Identifier: AGPL-3.0-or-later
//
// The bar that puts the register's checked transactions in one category.
import { useState } from 'react'
import { post } from '../api.js'
import NewCategory from './NewCategory.jsx'

export default function BulkCategory({ ids, categories, onCategoryAdded, onSaved, onClear }) {
  const [categoryId, setCategoryId] = useState('')
  const [adding, setAdding] = useState(false)
  const [added, setAdded] = useState(null) // made here, until the list reloads
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const choices = categories.filter((c) => !c.hidden)
  if (added && !choices.some((c) => c.id === added.id)) choices.push(added)

  const choose = (value) => {
    if (value === 'new') setAdding(true)
    else setCategoryId(value)
  }

  const apply = () => {
    setBusy(true)
    setError(null)
    post('/api/transactions/category', { ids, category_id: Number(categoryId) })
      .then(onSaved)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <div className="bulk-bar">
      <div className="bulk-row">
        <strong>{ids.length} selected</strong>
        <select value={categoryId} onChange={(e) => choose(e.target.value)} aria-label="Category for selected">
          <option value="">Choose a category…</option>
          <option value="new">+ New category…</option>
          {choices.map((c) => (
            <option key={c.id} value={c.id}>
              {c.full_name}
            </option>
          ))}
        </select>
        <button type="button" onClick={apply} disabled={busy || !categoryId}>
          Set category
        </button>
        <button type="button" className="secondary" onClick={onClear} disabled={busy}>
          Clear selection
        </button>
      </div>
      {adding && (
        <NewCategory
          categories={choices}
          defaultKind="expense"
          onCreated={(c) => {
            setAdded(c)
            setCategoryId(String(c.id))
            setAdding(false)
            onCategoryAdded()
          }}
          onCancel={() => setAdding(false)}
        />
      )}
      {error && <p className="error">{error}</p>}
    </div>
  )
}

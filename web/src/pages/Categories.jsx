// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { del, post, put } from '../api.js'
import { categoryDepth } from '../money.js'
import { STARTER_CATEGORIES } from '../starterCategories.js'

const blank = { name: '', kind: 'expense', parent_id: '', tax_line: '', hidden: false, tax_deductible: false }

function CategoryFields({ value, onChange, categories, selfId }) {
  const set = (field) => (e) =>
    onChange({ ...value, [field]: e.target.type === 'checkbox' ? e.target.checked : e.target.value })
  // A category can't be moved under itself or its own subcategories.
  const blocked = new Set()
  if (selfId) {
    blocked.add(selfId)
    let grew = true
    while (grew) {
      grew = false
      for (const c of categories) {
        if (c.parent_id && blocked.has(c.parent_id) && !blocked.has(c.id)) {
          blocked.add(c.id)
          grew = true
        }
      }
    }
  }
  return (
    <div className="row">
      <label className="grow">
        Name
        <input value={value.name} onChange={set('name')} maxLength={100} required />
      </label>
      <label>
        Inside
        <select value={value.parent_id} onChange={set('parent_id')}>
          <option value="">(top level)</option>
          {categories
            .filter((c) => !blocked.has(c.id))
            .map((c) => (
              <option key={c.id} value={c.id}>
                {c.full_name}
              </option>
            ))}
        </select>
      </label>
      {!value.parent_id && (
        <label>
          Kind
          <select value={value.kind} onChange={set('kind')}>
            <option value="expense">Expense</option>
            <option value="income">Income</option>
          </select>
        </label>
      )}
      <label>
        Tax line
        <input value={value.tax_line} onChange={set('tax_line')} maxLength={100} placeholder="optional" />
      </label>
      <label className="check">
        <input type="checkbox" checked={value.tax_deductible} onChange={set('tax_deductible')} /> Tax deductible
      </label>
      {selfId && (
        <label className="check">
          <input type="checkbox" checked={value.hidden} onChange={set('hidden')} /> Hidden
        </label>
      )}
    </div>
  )
}

const toBody = (v) => ({
  name: v.name,
  kind: v.kind,
  parent_id: v.parent_id ? Number(v.parent_id) : null,
  tax_line: v.tax_line,
  hidden: v.hidden,
  tax_deductible: v.tax_deductible,
})

export default function Categories({ categories, isAdmin, onChanged, embedded }) {
  const [adding, setAdding] = useState(blank)
  const [editId, setEditId] = useState(null)
  const [editValue, setEditValue] = useState(blank)
  const [error, setError] = useState(null)
  // Errors from saving or deleting the category being edited show in its
  // own form, not at the top of a long page.
  const [editError, setEditError] = useState(null)
  const [busy, setBusy] = useState(false)

  const run = (promise, after, showError = setError) => {
    setBusy(true)
    promise
      .then(() => {
        showError(null)
        after?.()
        onChanged()
      })
      .catch((err) => showError(err.message))
      .finally(() => setBusy(false))
  }

  // Subcategories at any depth below c.
  const descendants = (c) => categories.filter((d) => d.full_name.startsWith(c.full_name + ':'))

  const confirmDelete = (c) => {
    const n = descendants(c).length
    const sub = n === 0 ? '' : n === 1 ? ' and its subcategory' : ` and its ${n} subcategories`
    return window.confirm(`Delete "${c.full_name}"${sub}?`)
  }

  const startEdit = (c) => {
    setEditError(null)
    setEditId(c.id)
    setEditValue({
      name: c.name,
      kind: c.kind,
      parent_id: c.parent_id ?? '',
      tax_line: c.tax_line,
      hidden: c.hidden,
      tax_deductible: c.tax_deductible,
    })
  }

  const section = (kind, label) => {
    const list = categories.filter((c) => c.kind === kind)
    return (
      <>
        <h2>{label}</h2>
        {list.length === 0 && <p className="muted">None yet.</p>}
        <ul className="categories">
          {list.map((c) =>
            editId === c.id ? (
              <li key={c.id}>
                <form
                  onSubmit={(e) => {
                    e.preventDefault()
                    run(put(`/api/categories/${c.id}`, toBody(editValue)), () => setEditId(null), setEditError)
                  }}
                >
                  <fieldset disabled={busy}>
                    <CategoryFields value={editValue} onChange={setEditValue} categories={categories} selfId={c.id} />
                    {editError && <p className="error">{editError}</p>}
                    <div className="actions">
                      <button type="submit">Save</button>
                      <button type="button" className="secondary" onClick={() => setEditId(null)}>
                        Cancel
                      </button>
                      <button
                        type="button"
                        className="danger"
                        onClick={() => {
                          if (confirmDelete(c)) {
                            run(del(`/api/categories/${c.id}`), () => setEditId(null), setEditError)
                          }
                        }}
                      >
                        Delete
                      </button>
                    </div>
                  </fieldset>
                </form>
              </li>
            ) : (
              <li key={c.id} style={{ paddingLeft: `${0.9 + categoryDepth(c) * 1.5}rem` }} className={c.hidden ? 'muted' : ''}>
                <span>{c.name}</span>
                {c.tax_line && <span className="badge">{c.tax_line}</span>}
                {c.hidden && <span className="badge">hidden</span>}
                {c.tax_deductible && <span className="tax-text">Tax deductible</span>}
                {isAdmin && (
                  <button className="link" onClick={() => startEdit(c)}>
                    Edit
                  </button>
                )}
              </li>
            ),
          )}
        </ul>
      </>
    )
  }

  const addStarterSet = async () => {
    setBusy(true)
    setError(null)
    try {
      for (const [name, kind, children] of STARTER_CATEGORIES) {
        const parent = await post('/api/categories', { name, kind, parent_id: null, tax_line: '', hidden: false, tax_deductible: false })
        for (const child of children) {
          await post('/api/categories', { name: child, kind, parent_id: parent.id, tax_line: '', hidden: false, tax_deductible: false })
        }
      }
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(false)
      onChanged()
    }
  }

  return (
    <section>
      {!embedded && <h1>Categories</h1>}
      {isAdmin && categories.length === 0 && (
        <div className="card">
          <h2>Start with a common set?</h2>
          <p>
            Adds about 60 everyday income and expense categories (Salary, Groceries, Utilities:Electric, Taxes:Property and
            so on). You can rename, hide or delete any of them. Skip this if you'll import your categories from Quicken.
          </p>
          <button onClick={addStarterSet} disabled={busy}>
            {busy ? 'Adding…' : 'Add common categories'}
          </button>
        </div>
      )}
      {isAdmin && (
        <form
          className="card"
          onSubmit={(e) => {
            e.preventDefault()
            run(post('/api/categories', toBody(adding)), () => setAdding({ ...blank, kind: adding.kind }))
          }}
        >
          <h2>Add a category</h2>
          <fieldset disabled={busy}>
            <CategoryFields value={adding} onChange={setAdding} categories={categories} />
            <div className="actions">
              <button type="submit">Add</button>
            </div>
          </fieldset>
        </form>
      )}
      {error && <p className="error">{error}</p>}
      {section('expense', 'Expense')}
      {section('income', 'Income')}
    </section>
  )
}

// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Settings > Rules: automatic transaction rules. "If" conditions match
// downloaded and recorded transactions; "then" actions set the payee and
// category (or transfer). Rules run top to bottom, so a later rule can
// override an earlier one. Downloads on the Bank page are filled in by the
// rules as they are reviewed; "Run on recorded transactions" applies them to
// what's already in the ledger.
import { useCallback, useEffect, useState } from 'react'
import { del, get, post, put } from '../api.js'
import { categoryDepth, centsToInput, formatCents, parseAmount } from '../money.js'
import { merchantKey } from '../ruleSuggest.js'

const TEXT_OPS = [
  ['contains', 'contains'],
  ['starts_with', 'starts with'],
  ['ends_with', 'ends with'],
  ['equals', 'is exactly'],
]
const AMOUNT_OPS = [
  ['equals', 'is'],
  ['at_least', 'is at least'],
  ['at_most', 'is at most'],
]
const FIELDS = [
  ['description', 'Description or payee'],
  ['amount', 'Amount'],
  ['direction', 'Money'],
  ['account', 'Account'],
]

const newCondition = (field) => {
  switch (field) {
    case 'amount':
      return { field, op: 'equals', text: '', number: 0 }
    case 'direction':
      return { field, op: 'is', text: 'out', number: 0 }
    case 'account':
      return { field, op: 'is', text: '', number: 0 }
    default:
      return { field: 'description', op: 'contains', text: '', number: 0 }
  }
}

const blankRule = () => ({
  name: '',
  enabled: true,
  match_all: true,
  conditions: [newCondition('description')],
  set_payee: '',
  category_id: null,
  transfer_account_id: null,
  stop: false,
})

const categoryLabel = (c) => String.fromCharCode(160).repeat(categoryDepth(c) * 4) + c.name

// describe says in words what a rule matches.
function describe(rule, accounts) {
  const parts = rule.conditions.map((c) => {
    switch (c.field) {
      case 'description':
        return `description ${TEXT_OPS.find(([o]) => o === c.op)?.[1] ?? c.op} “${c.text}”`
      case 'amount':
        return `amount ${AMOUNT_OPS.find(([o]) => o === c.op)?.[1] ?? c.op} ${formatCents(c.number)}`
      case 'direction':
        return c.text === 'in' ? 'money in' : 'money out'
      default:
        return `in ${accounts.find((a) => a.id === c.number)?.name ?? 'an account that is gone'}`
    }
  })
  return parts.join(rule.match_all ? ' and ' : ' or ')
}

function doing(rule, categories, accounts) {
  const parts = []
  if (rule.set_payee) parts.push(`payee “${rule.set_payee}”`)
  const cat = categories.find((c) => c.id === rule.category_id)
  if (cat) parts.push(`category ${cat.full_name}`)
  const acct = accounts.find((a) => a.id === rule.transfer_account_id)
  if (acct) parts.push(`transfer to ${acct.name}`)
  return parts.length ? `set ${parts.join(', ')}` : 'does nothing yet (its category or account was deleted)'
}

export default function Rules({ categories, accounts, isAdmin }) {
  const [rules, setRules] = useState(null)
  const [error, setError] = useState(null)
  const [editing, setEditing] = useState(null) // a rule, or blankRule() for a new one
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    get('/api/rules')
      .then((r) => {
        setRules(r)
        setError(null)
      })
      .catch((err) => setError(err.message))
  }, [])
  useEffect(load, [load])

  const run = (fn) => {
    setBusy(true)
    setError(null)
    return fn()
      .then(load)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const move = (i, by) => {
    const ids = rules.map((r) => r.id)
    ;[ids[i], ids[i + by]] = [ids[i + by], ids[i]]
    run(() => put('/api/rules/order', { ids }))
  }
  const toggle = (r) => run(() => put(`/api/rules/${r.id}`, { ...r, enabled: !r.enabled }))
  const remove = (r) => {
    if (window.confirm(`Delete the rule “${r.name || describe(r, accounts)}”?`)) run(() => del(`/api/rules/${r.id}`))
  }

  return (
    <>
      <div className="card">
        <h2>Automatic rules</h2>
        <p className="muted">
          A rule says “if a transaction looks like this, then set its payee and category”. Rules fill in downloaded
          transactions on the Bank page while you review them (you can still change anything), so the same payees and
          categories don't need fixing again and again. They run from the top; when several match, later ones override
          earlier ones.
        </p>
        {error && <p className="error">{error}</p>}
        {rules && rules.length === 0 && !editing && <p className="muted">No rules yet.</p>}
        {rules && rules.length > 0 && (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>If</th>
                  <th>Then</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {rules.map((r, i) => (
                  <tr key={r.id} className={r.enabled ? '' : 'muted'}>
                    <td>
                      {r.name && <strong>{r.name}: </strong>}
                      {describe(r, accounts)}
                    </td>
                    <td>
                      {doing(r, categories, accounts)}
                      {r.stop && ' · then stop'}
                      {!r.enabled && ' · off'}
                    </td>
                    <td className="actions-cell">
                      {isAdmin && (
                        <>
                          <button type="button" className="link" onClick={() => move(i, -1)} disabled={busy || i === 0} aria-label="Move up">
                            ↑
                          </button>
                          <button
                            type="button"
                            className="link"
                            onClick={() => move(i, 1)}
                            disabled={busy || i === rules.length - 1}
                            aria-label="Move down"
                          >
                            ↓
                          </button>
                          <button type="button" className="link" onClick={() => toggle(r)} disabled={busy}>
                            {r.enabled ? 'Turn off' : 'Turn on'}
                          </button>
                          <button type="button" className="link" onClick={() => setEditing(r)}>
                            Edit
                          </button>
                          <button type="button" className="link danger" onClick={() => remove(r)} disabled={busy}>
                            Delete
                          </button>
                        </>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {isAdmin && !editing && (
          <div className="actions">
            <button type="button" onClick={() => setEditing(blankRule())}>
              New rule
            </button>
          </div>
        )}
      </div>

      {editing && (
        <RuleForm
          key={editing.id ?? 'new'}
          initial={editing}
          categories={categories}
          accounts={accounts}
          onCancel={() => setEditing(null)}
          onSaved={() => {
            setEditing(null)
            load()
          }}
        />
      )}

      {isAdmin && rules && !editing && <Suggestions rules={rules} categories={categories} onCreated={load} />}

      {isAdmin && rules && rules.length > 0 && <RunRules />}
    </>
  )
}

function RuleForm({ initial, categories, accounts, onCancel, onSaved }) {
  const [form, setForm] = useState({
    ...initial,
    // Amount conditions are edited as dollars.
    conditions: initial.conditions.map((c) => (c.field === 'amount' ? { ...c, text: centsToInput(c.number) } : c)),
  })
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const set = (patch) => setForm((f) => ({ ...f, ...patch }))
  const setCond = (i, patch) => set({ conditions: form.conditions.map((c, j) => (j === i ? { ...c, ...patch } : c)) })

  // "c12" is a category, "a3" a transfer to that account.
  const target = form.category_id ? `c${form.category_id}` : form.transfer_account_id ? `a${form.transfer_account_id}` : ''
  const setTarget = (v) =>
    set({
      category_id: v.startsWith('c') ? Number(v.slice(1)) : null,
      transfer_account_id: v.startsWith('a') ? Number(v.slice(1)) : null,
    })

  const submit = (e) => {
    e.preventDefault()
    const conditions = []
    for (const c of form.conditions) {
      if (c.field === 'amount') {
        const cents = parseAmount(c.text)
        if (cents === null || cents < 0) return setError('Enter the amount as a positive number, like 12.50.')
        conditions.push({ ...c, number: cents, text: '' })
      } else {
        conditions.push(c)
      }
    }
    setBusy(true)
    setError(null)
    const body = { ...form, conditions }
    const req = form.id ? put(`/api/rules/${form.id}`, body) : post('/api/rules', body)
    req
      .then(onSaved)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>{form.id ? 'Edit rule' : 'New rule'}</h2>
      <fieldset disabled={busy}>
        <label>
          Name (optional)
          <input value={form.name} maxLength={100} onChange={(e) => set({ name: e.target.value })} />
        </label>

        <h3 className="subhead">If</h3>
        {form.conditions.length > 1 && (
          <label>
            Match
            <select value={form.match_all ? 'all' : 'any'} onChange={(e) => set({ match_all: e.target.value === 'all' })}>
              <option value="all">all of these</option>
              <option value="any">any of these</option>
            </select>
          </label>
        )}
        {form.conditions.map((c, i) => (
          <div className="row" key={i}>
            <label>
              <span className="sr-only">Field</span>
              <select value={c.field} onChange={(e) => setCond(i, newCondition(e.target.value))}>
                {FIELDS.map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
              </select>
            </label>
            {c.field === 'description' && (
              <>
                <label>
                  <span className="sr-only">How</span>
                  <select value={c.op} onChange={(e) => setCond(i, { op: e.target.value })}>
                    {TEXT_OPS.map(([v, l]) => (
                      <option key={v} value={v}>
                        {l}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="grow">
                  <span className="sr-only">Text</span>
                  <input value={c.text} maxLength={200} placeholder="e.g. STARBUCKS" onChange={(e) => setCond(i, { text: e.target.value })} required />
                </label>
              </>
            )}
            {c.field === 'amount' && (
              <>
                <label>
                  <span className="sr-only">How</span>
                  <select value={c.op} onChange={(e) => setCond(i, { op: e.target.value })}>
                    {AMOUNT_OPS.map(([v, l]) => (
                      <option key={v} value={v}>
                        {l}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  <span className="sr-only">Amount</span>
                  <input value={c.text} inputMode="decimal" placeholder="0.00" onChange={(e) => setCond(i, { text: e.target.value })} required />
                </label>
              </>
            )}
            {c.field === 'direction' && (
              <label>
                <span className="sr-only">Direction</span>
                <select value={c.text} onChange={(e) => setCond(i, { text: e.target.value })}>
                  <option value="out">is going out (spending)</option>
                  <option value="in">is coming in (deposit)</option>
                </select>
              </label>
            )}
            {c.field === 'account' && (
              <label>
                <span className="sr-only">Account</span>
                <select value={c.number || ''} onChange={(e) => setCond(i, { number: Number(e.target.value) })} required>
                  <option value="">Choose an account…</option>
                  {accounts.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {form.conditions.length > 1 && (
              <button type="button" className="link danger" onClick={() => set({ conditions: form.conditions.filter((_, j) => j !== i) })}>
                Remove
              </button>
            )}
          </div>
        ))}
        <div className="actions">
          <button type="button" className="secondary" onClick={() => set({ conditions: [...form.conditions, newCondition('description')] })}>
            Add condition
          </button>
        </div>

        <h3 className="subhead">Then</h3>
        <div className="row">
          <label className="grow">
            Set the payee to
            <input value={form.set_payee} maxLength={200} placeholder="leave empty to keep it" onChange={(e) => set({ set_payee: e.target.value })} />
          </label>
          <label>
            Set the category to
            <select value={target} onChange={(e) => setTarget(e.target.value)}>
              <option value="">(leave as is)</option>
              {['expense', 'income'].map((kind) => (
                <optgroup key={kind} label={kind === 'expense' ? 'Expenses' : 'Income'}>
                  {categories
                    .filter((c) => c.kind === kind && (!c.hidden || `c${c.id}` === target))
                    .map((c) => (
                      <option key={c.id} value={`c${c.id}`}>
                        {categoryLabel(c)}
                      </option>
                    ))}
                </optgroup>
              ))}
              <optgroup label="Transfer to (downloads only)">
                {accounts
                  .filter((a) => !a.closed)
                  .map((a) => (
                    <option key={a.id} value={`a${a.id}`}>
                      {a.name}
                    </option>
                  ))}
              </optgroup>
            </select>
          </label>
        </div>
        <label className="check">
          <input type="checkbox" checked={form.stop} onChange={(e) => set({ stop: e.target.checked })} /> Don't run any later
          rules after this one matches
        </label>
        <label className="check">
          <input type="checkbox" checked={form.enabled} onChange={(e) => set({ enabled: e.target.checked })} /> Rule is on
        </label>
      </fieldset>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="submit" disabled={busy}>
          Save rule
        </button>
        <button type="button" className="secondary" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  )
}

// RunRules previews, then applies, the rules on transactions already in the
// ledger.
function RunRules() {
  const [onlyUncategorized, setOnly] = useState(true)
  const [changes, setChanges] = useState(null)
  const [picked, setPicked] = useState(new Set())
  const [error, setError] = useState(null)
  const [done, setDone] = useState(null)
  const [busy, setBusy] = useState(false)

  const preview = () => {
    setBusy(true)
    setError(null)
    setDone(null)
    post('/api/rules/preview', { only_uncategorized: onlyUncategorized })
      .then((c) => {
        setChanges(c)
        setPicked(new Set(c.map((x) => x.transaction_id)))
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const apply = () => {
    setBusy(true)
    setError(null)
    post('/api/rules/apply', { ids: [...picked], only_uncategorized: onlyUncategorized })
      .then((r) => {
        setDone(`Changed ${r.changed} transaction${r.changed === 1 ? '' : 's'}.`)
        setChanges(null)
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const toggle = (id) =>
    setPicked((p) => {
      const next = new Set(p)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  return (
    <div className="card">
      <h2>Run on recorded transactions</h2>
      <p className="muted">
        Apply the rules to transactions already in the ledger, such as imported ones. You see what would change first.
        Splits, transfers and opening balances are skipped, and rules that set a transfer don't apply here.
      </p>
      <label className="check">
        <input type="checkbox" checked={onlyUncategorized} onChange={(e) => setOnly(e.target.checked)} /> Don't change
        the category of a transaction that already has one
      </label>
      <div className="actions">
        <button type="button" className="secondary" onClick={preview} disabled={busy}>
          {busy && !changes ? 'Checking…' : 'Preview changes'}
        </button>
      </div>
      {error && <p className="error">{error}</p>}
      {done && <p className="notice">{done}</p>}
      {changes && changes.length === 0 && <p className="muted">Nothing would change.</p>}
      {changes && changes.length > 0 && (
        <>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th />
                  <th>Date</th>
                  <th>Account</th>
                  <th>Payee</th>
                  <th>Category</th>
                  <th className="num">Amount</th>
                  <th>Rule</th>
                </tr>
              </thead>
              <tbody>
                {changes.map((c) => (
                  <tr key={c.transaction_id}>
                    <td>
                      <input
                        type="checkbox"
                        aria-label="Change this transaction"
                        checked={picked.has(c.transaction_id)}
                        onChange={() => toggle(c.transaction_id)}
                      />
                    </td>
                    <td className="nowrap">{c.date}</td>
                    <td>{c.account}</td>
                    <td>{c.new_payee ? `${c.payee || '(none)'} → ${c.new_payee}` : c.payee}</td>
                    <td>{c.new_category ? `${c.category || '(none)'} → ${c.new_category}` : c.category}</td>
                    <td className="num">{formatCents(c.amount)}</td>
                    <td>{c.rule}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="actions">
            <button type="button" onClick={apply} disabled={busy || picked.size === 0}>
              {busy ? 'Applying…' : `Change ${picked.size} transaction${picked.size === 1 ? '' : 's'}`}
            </button>
          </div>
        </>
      )}
    </div>
  )
}

// A merchant needs this many recorded downloads, nearly all in one
// category, before a rule is suggested.
const MIN_SEEN = 3
const MIN_SHARE = 0.8

// suggest groups the recorded downloads by merchant and proposes a rule for
// each that was always handled the same way, unless a rule already covers it.
function suggest(history, rules) {
  const groups = new Map()
  for (const h of history) {
    const key = merchantKey(h.description).toUpperCase()
    if (!key) continue
    const g = groups.get(key) ?? { match: merchantKey(h.description), n: 0, cats: new Map(), payees: new Map() }
    g.n++
    g.cats.set(h.category_id, (g.cats.get(h.category_id) ?? 0) + 1)
    if (h.payee) g.payees.set(h.payee, (g.payees.get(h.payee) ?? 0) + 1)
    groups.set(key, g)
  }
  const top = (m) => [...m.entries()].sort((a, b) => b[1] - a[1])[0]
  const covered = (key) =>
    rules.some((r) =>
      r.conditions.some((c) => {
        if (c.field !== 'description') return false
        const t = c.text.toUpperCase()
        return key.includes(t) || t.includes(key)
      }),
    )
  const out = []
  for (const [key, g] of groups) {
    if (g.n < MIN_SEEN || covered(key)) continue
    const [category, seen] = top(g.cats)
    if (seen / g.n < MIN_SHARE) continue
    const [payee, payeeSeen] = g.payees.size ? top(g.payees) : ['', 0]
    out.push({
      key,
      match: g.match,
      n: g.n,
      category_id: category,
      set_payee: payee && payeeSeen / g.n >= 0.6 ? payee : '',
    })
  }
  return out.sort((a, b) => b.n - a.n)
}

// Suggestions offers rules for merchants that were always recorded the same
// way, one click to make them.
function Suggestions({ rules, categories, onCreated }) {
  const [history, setHistory] = useState(null)
  const [picked, setPicked] = useState(new Set())
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    get('/api/rules/history')
      .then(setHistory)
      .catch((err) => setError(err.message))
  }, [rules])

  const list = history ? suggest(history, rules) : []
  const keys = list.map((x) => x.key).join('|')
  useEffect(() => {
    setPicked(new Set(keys ? keys.split('|') : []))
  }, [keys])

  if (!history || list.length === 0) return error ? <p className="error">{error}</p> : null

  const create = async () => {
    setBusy(true)
    setError(null)
    try {
      for (const x of list.filter((x) => picked.has(x.key))) {
        await post('/api/rules', {
          name: '',
          enabled: true,
          match_all: true,
          conditions: [{ field: 'description', op: 'contains', text: x.match, number: 0 }],
          set_payee: x.set_payee,
          category_id: x.category_id,
          transfer_account_id: null,
          stop: false,
        })
      }
    } catch (err) {
      setError(err.message)
    }
    setBusy(false)
    onCreated()
  }

  const toggle = (key) =>
    setPicked((p) => {
      const next = new Set(p)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })

  return (
    <div className="card">
      <h2>Suggested rules</h2>
      <p className="muted">
        You've handled these the same way every time. Tick the ones to make automatic.
      </p>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th />
              <th>When the description contains</th>
              <th>Set payee</th>
              <th>Set category</th>
              <th className="num">Seen</th>
            </tr>
          </thead>
          <tbody>
            {list.map((x) => (
              <tr key={x.key}>
                <td>
                  <input type="checkbox" aria-label="Make this rule" checked={picked.has(x.key)} onChange={() => toggle(x.key)} />
                </td>
                <td>{x.match}</td>
                <td>{x.set_payee || <span className="muted">(keep as is)</span>}</td>
                <td>{categories.find((c) => c.id === x.category_id)?.full_name ?? '?'}</td>
                <td className="num">{x.n}×</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="button" onClick={create} disabled={busy || picked.size === 0}>
          {busy ? 'Creating…' : `Make ${picked.size} rule${picked.size === 1 ? '' : 's'}`}
        </button>
      </div>
    </div>
  )
}

// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Bank sync through SimpleFIN: review what was downloaded, choose which
// accounts the bank's accounts feed, and manage the connection. Nothing
// downloaded changes the books until it is accepted here.
import { useCallback, useEffect, useState } from 'react'
import { get, post, put } from '../api.js'
import { ACCOUNT_TYPES, categoryLabel, centsToInput, formatCents, parseAmount, plural, toBase64 } from '../money.js'
import { formatTimestamp } from '../time.js'
import NewCategory from './NewCategory.jsx'
import { merchantKey } from '../ruleSuggest.js'

// DaysSelect chooses how far back a download reaches.
function DaysSelect({ days, setDays, disabled }) {
  return (
    <select aria-label="How far back to download" value={days} disabled={disabled} onChange={(e) => setDays(Number(e.target.value))}>
      {[30, 60, 90].map((n) => (
        <option key={n} value={n}>
          Last {n} days
        </option>
      ))}
    </select>
  )
}

const money = (cents) => <span className={cents < 0 ? 'amount negative' : 'amount'}>{formatCents(cents)}</span>

export default function Bank({ accounts, categories, isAdmin, onChanged }) {
  const [data, setData] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [importing, setImporting] = useState(false)

  const load = useCallback(
    () =>
      Promise.all([get('/api/bank'), get('/api/bank/review')])
        .then(([status, review]) => setData({ status, review }))
        .catch((err) => setError(err.message)),
    [],
  )
  useEffect(() => {
    load()
  }, [load])

  // run makes a change, then reloads. It resolves to whether it worked.
  const run = (request) => {
    setBusy(true)
    setError(null)
    return request()
      .then(
        () => true,
        (err) => {
          setError(err.message)
          return false
        },
      )
      .then((ok) =>
        load().then(() => {
          onChanged()
          setBusy(false)
          return ok
        }),
      )
  }

  if (!data) {
    return error ? <p className="error">{error}</p> : <p className="muted">Loading…</p>
  }
  const { status, review } = data
  const connected = status.connected_at !== ''
  const last = status.runs[0]
  const unchosen = status.accounts.filter((a) => !a.ignored && a.account_id === null)
  const props = { accounts, categories, isAdmin, busy, run, onChanged, bankAccounts: status.accounts }

  return (
    <section>
      <h1>Bank</h1>
      <p className="muted">
        Transactions downloaded through SimpleFIN or imported from a bank's file. Nothing changes your accounts until it is accepted here.
      </p>
      {error && <p className="error">{error}</p>}

      {!connected && (isAdmin ? <Connect {...props} /> : <p className="hint">No bank is connected.</p>)}

      {(connected || isAdmin) && (
        <p className="muted bank-bar">
          {connected && (last ? `Last synced ${formatTimestamp(last.at)}.` : 'Not synced yet.')}
          {isAdmin && connected && (
            <button className="secondary" disabled={busy} onClick={() => run(() => post('/api/bank/sync'))}>
              {busy ? 'Working…' : 'Sync now'}
            </button>
          )}
          {isAdmin && (
            <button className="secondary" disabled={busy} onClick={() => setImporting(!importing)}>
              {importing ? 'Close file import' : 'Import a file…'}
            </button>
          )}
        </p>
      )}
      {connected && <DataAge accounts={status.accounts} />}
      {last &&
        last.messages.map((m, i) => (
          <p key={i} className={last.ok ? 'hint' : 'error'}>
            {m}
          </p>
        ))}
      {unchosen.length > 0 && (
        <p className="hint">
          {plural(unchosen.length, 'bank account')} not set up yet. Under Bank accounts below, choose where each one goes or create a new
          account for it.
        </p>
      )}

      {isAdmin && importing && <FileImport {...props} onClose={() => setImporting(false)} />}

      {(status.accounts.length > 0 || review.waiting.length > 0 || review.handled.length > 0) && (
        <>
          <Waiting list={review.waiting} {...props} />
          <Handled list={review.handled} {...props} />
        </>
      )}
      {status.accounts.length > 0 && <BankAccounts {...props} />}

      {connected && isAdmin && (
        <p>
          <button
            className="link danger"
            disabled={busy}
            onClick={() =>
              window.confirm(
                'Disconnect from SimpleFIN? Your transactions stay. To connect again you will need a new setup token.',
              ) && run(() => post('/api/bank/disconnect'))
            }
          >
            Disconnect
          </button>
        </p>
      )}
    </section>
  )
}

// FileImport reads a file downloaded from a bank's website (OFX, QFX or CSV)
// into the review list below. A preview says what it would add first.
function FileImport({ accounts, busy, run, onClose }) {
  const [accountId, setAccountId] = useState('')
  const [file, setFile] = useState(null) // { name, base64 }
  const [preview, setPreview] = useState(null)
  const [error, setError] = useState(null)
  const [working, setWorking] = useState(false)
  const open = accounts.filter((a) => !a.closed)

  const send = (f, id, dryRun) =>
    post('/api/bank/import-file', { account_id: Number(id), filename: f.name, content_base64: f.base64, dry_run: dryRun })

  const check = async (f, id) => {
    setPreview(null)
    setError(null)
    if (!f || !id) return
    setWorking(true)
    try {
      setPreview(await send(f, id, true))
    } catch (err) {
      setError(err.message)
    } finally {
      setWorking(false)
    }
  }
  const choose = async (e) => {
    const picked = e.target.files?.[0]
    e.target.value = ''
    if (!picked) return
    const f = { name: picked.name, base64: toBase64(await picked.arrayBuffer()) }
    setFile(f)
    check(f, accountId)
  }
  const pickAccount = (e) => {
    setAccountId(e.target.value)
    check(file, e.target.value)
  }
  const doImport = () =>
    run(() => send(file, accountId, false)).then((ok) => {
      if (ok) {
        setFile(null)
        setPreview(null)
      }
    })

  return (
    <div className="card">
      <h2>Import a file from your bank</h2>
      <p className="muted">
        OFX, QFX or CSV (with column names such as Date, Description, Amount). The transactions join the list below for
        review; ones already here are skipped.
      </p>
      <fieldset disabled={busy || working} className="row">
        <label>
          Into account
          <select value={accountId} onChange={pickAccount}>
            <option value="">Choose…</option>
            {open.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
        </label>
        <label className="file-pick">
          <input type="file" accept=".ofx,.qfx,.csv,.txt,text/csv" onChange={choose} />
        </label>
      </fieldset>
      {working && <p className="muted">Reading…</p>}
      {error && <p className="error">{error}</p>}
      {preview && (
        <>
          <p>
            {plural(preview.total, 'transaction')} in {file.name}: <strong>{preview.new} new</strong>
            {preview.new > 0 && ` (${preview.first} to ${preview.last})`}, {preview.already} already here.
          </p>
          {preview.sample.length > 0 && (
            <table>
              <tbody>
                {preview.sample.map((r) => (
                  <tr key={r.id}>
                    <td className="nowrap">{r.date}</td>
                    <td>{r.description}</td>
                    <td className="num">{money(r.amount)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <div className="actions">
            <button disabled={busy || preview.new === 0} onClick={doImport}>
              Add {plural(preview.new, 'transaction')} to review
            </button>
            <button
              className="secondary"
              onClick={() => {
                setFile(null)
                setPreview(null)
              }}
            >
              Cancel
            </button>
          </div>
        </>
      )}
    </div>
  )
}

function Connect({ busy, run }) {
  const [token, setToken] = useState('')
  const [days, setDays] = useState(30)
  const submit = (e) => {
    e.preventDefault()
    run(() => post('/api/bank/connect', { setup_token: token, days })).then((ok) => ok && setToken(''))
  }
  return (
    <form className="card" onSubmit={submit}>
      <h2>Connect your bank</h2>
      <p className="muted">
        Sign up at{' '}
        <a href="https://bridge.simplefin.org/" target="_blank" rel="noreferrer">
          SimpleFIN Bridge
        </a>
        , connect your bank there, then create a setup token and paste it here. The token works once. keepledger can
        only read: it can't move money.
      </p>
      <fieldset disabled={busy}>
        <label>
          Setup token
          <textarea rows="3" value={token} onChange={(e) => setToken(e.target.value)} autoComplete="off" required />
        </label>
        <label>
          Download
          <DaysSelect days={days} setDays={setDays} />
        </label>
      </fieldset>
      <div className="actions">
        <button type="submit" disabled={busy || !token.trim()}>
          {busy ? 'Connecting…' : 'Connect'}
        </button>
      </div>
    </form>
  )
}

// Waiting is the review list. The fields the user changes are kept here, by
// download, so Add all records exactly what the rows show.
function Waiting({ list, ...props }) {
  const { accounts, isAdmin, busy, run } = props
  const [edits, setEdits] = useState({})
  const change = (id, patch) => setEdits((all) => ({ ...all, [id]: { ...all[id], ...patch } }))

  // "c12" is a category, "a3" a transfer to that account.
  const rows = list.map((d) => {
    const edit = edits[d.id] ?? {}
    const payee = edit.payee ?? d.payee
    const target = edit.target ?? (d.category_id ? `c${d.category_id}` : d.transfer_account_id ? `a${d.transfer_account_id}` : '')
    const asNew = edit.asNew ?? false // add it even though a match was found
    const remember = edit.remember ?? false // also make a rule from this one
    const match = edit.match ?? merchantKey(d.description)
    return { d, payee, target, asNew, remember, match, matching: Boolean(d.match) && !asNew }
  })
  const matched = rows.filter((r) => r.matching)
  const unmatched = rows.filter((r) => !r.matching)
  const uncategorized = unmatched.filter((r) => r.target === '').length

  // The rule that makes a row's choices automatic next time.
  const ruleFor = ({ d, payee, target, match }) => ({
    name: '',
    enabled: true,
    match_all: true,
    conditions: [{ field: 'description', op: 'contains', text: match.trim(), number: 0 }],
    set_payee: payee.trim() && payee !== d.description ? payee.trim() : '',
    category_id: target.startsWith('c') ? Number(target.slice(1)) : null,
    transfer_account_id: target.startsWith('a') ? Number(target.slice(1)) : null,
    stop: false,
  })

  const accept = (some) =>
    run(async () => {
      await post('/api/bank/accept', {
        matches: some.filter((r) => r.matching).map((r) => ({ id: r.d.id, transaction_id: r.d.match.transaction_id })),
        adds: some
          .filter((r) => !r.matching)
          .map(({ d, payee, target }) => ({
            id: d.id,
            payee,
            memo: payee === d.description ? '' : d.description,
            category_id: target.startsWith('c') ? Number(target.slice(1)) : null,
            transfer_account_id: target.startsWith('a') ? Number(target.slice(1)) : null,
          })),
      })
      // Rules after the add, so a rule that can't be saved doesn't undo it.
      const made = new Set()
      for (const r of some.filter((r) => r.remember && !r.matching && r.match.trim())) {
        const rule = ruleFor(r)
        const key = JSON.stringify(rule)
        if (made.has(key)) continue
        made.add(key)
        try {
          await post('/api/rules', rule)
        } catch (err) {
          throw new Error(`Added, but the rule for “${r.match}” wasn't saved: ${err.message}`)
        }
      }
    })
  const addAll = () => {
    const parts = []
    if (unmatched.length > 0) {
      const without = uncategorized > 0 ? ` (${uncategorized} uncategorized)` : ''
      parts.push(`${plural(unmatched.length, 'new transaction')} will be added${without}.`)
    }
    if (matched.length > 0) {
      parts.push(`${matched.length} already recorded will be matched, not added again.`)
    }
    if (window.confirm(`Add all ${rows.length}? ${parts.join(' ')}`)) accept(rows)
  }

  return (
    <>
      <div className="card-head">
        <h2>To review ({list.length})</h2>
        {isAdmin && (
          <div className="bank-all">
            {matched.length > 1 && unmatched.length > 0 && (
              <button className="secondary" disabled={busy} onClick={() => accept(matched)}>
                Accept all {matched.length} matches
              </button>
            )}
            {rows.length > 1 && (
              <button disabled={busy} onClick={addAll}>
                Add all {rows.length}
              </button>
            )}
          </div>
        )}
      </div>
      <div className="table-wrap">
        <table className="bank-review">
          <thead>
            <tr>
              <th>Date</th>
              <th>Account</th>
              <th>From the bank</th>
              <th className="num">Amount</th>
              <th>Record as</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <Row
                key={r.d.id}
                {...r}
                accountName={accounts.find((a) => a.id === r.d.account_id)?.name}
                change={(patch) => change(r.d.id, patch)}
                accept={() => accept([r])}
                {...props}
              />
            ))}
            {list.length === 0 && (
              <tr>
                <td colSpan="5" className="muted center">
                  Nothing to review.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </>
  )
}

function Row({ d, payee, target, asNew, remember, match, matching, accountName, change, accept, accounts, categories, isAdmin, busy, run, onChanged }) {
  const [adding, setAdding] = useState(false)
  const dismiss = () => run(() => post(`/api/bank/transactions/${d.id}/dismiss`))

  return (
    <tr>
      <td className="nowrap">{d.date}</td>
      <td>{accountName}</td>
      <td>{d.description}</td>
      <td className="num">{money(d.amount)}</td>
      <td>
        {matching ? (
          <div>
            Already recorded: <strong>{d.match.payee || '(no payee)'}</strong> on {d.match.date}
            {d.match.check_number && `, number ${d.match.check_number}`}
          </div>
        ) : (
          isAdmin && (
            <div className="bank-fields">
              <input aria-label="Payee" value={payee} maxLength="200" onChange={(e) => change({ payee: e.target.value })} />
              <select
                aria-label="Category or transfer"
                value={adding ? 'new' : target}
                onChange={(e) => {
                  setAdding(e.target.value === 'new')
                  if (e.target.value !== 'new') change({ target: e.target.value })
                }}
              >
                <option value="">Uncategorized</option>
                <option value="new">+ New category…</option>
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
                <optgroup label="Transfer">
                  {accounts
                    .filter((a) => !a.closed && a.id !== d.account_id)
                    .map((a) => (
                      <option key={a.id} value={`a${a.id}`}>
                        {a.name}
                      </option>
                    ))}
                </optgroup>
              </select>
              {adding && (
                <NewCategory
                  categories={categories}
                  defaultKind={d.amount < 0 ? 'expense' : 'income'}
                  onCreated={(c) => {
                    change({ target: `c${c.id}` })
                    setAdding(false)
                    onChanged()
                  }}
                  onCancel={() => setAdding(false)}
                />
              )}
              {d.rule ? (
                <div className="muted small-note">Rule: {d.rule}</div>
              ) : (
                <div className="bank-remember">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={remember}
                      disabled={!target && (!payee.trim() || payee === d.description)}
                      onChange={(e) => change({ remember: e.target.checked })}
                    />{' '}
                    Remember: do this for every description containing
                  </label>
                  {remember && (
                    <input
                      aria-label="Description contains"
                      value={match}
                      maxLength="200"
                      onChange={(e) => change({ match: e.target.value })}
                    />
                  )}
                </div>
              )}
            </div>
          )
        )}
        {isAdmin && (
          <div className="actions-cell">
            <button className="link" disabled={busy} onClick={accept}>
              {matching ? 'Accept match' : 'Add'}
            </button>
            {d.match && (
              <button className="link" disabled={busy} onClick={() => change({ asNew: !asNew })}>
                {asNew ? 'Use the match' : 'Not the same'}
              </button>
            )}
            <button className="link danger" disabled={busy} onClick={dismiss}>
              Dismiss
            </button>
          </div>
        )}
      </td>
    </tr>
  )
}

// DataAge says how old SimpleFIN's copy of the bank's data is. Syncing only
// fetches what SimpleFIN already has, and it refreshes from the bank about
// once a day, so new transactions can't appear before it does.
function DataAge({ accounts }) {
  const times = accounts
    .filter((a) => !a.ignored && a.balance_at)
    .map((a) => new Date(a.balance_at))
    .filter((d) => !Number.isNaN(d.getTime()))
  if (times.length === 0) return null
  const oldest = new Date(Math.min(...times.map((d) => d.getTime())))
  const hours = Math.max(0, (Date.now() - oldest.getTime()) / 3600000)
  const age = hours < 1 ? 'less than an hour' : hours < 48 ? `${Math.floor(hours)} hour${Math.floor(hours) === 1 ? '' : 's'}` : `${Math.floor(hours / 24)} days`
  const stale = hours >= 30
  return (
    <p className={stale ? 'hint' : 'muted'}>
      SimpleFIN last got your bank's data {age} ago ({formatTimestamp(oldest.toISOString())}).{' '}
      {stale
        ? "That's older than usual: SimpleFIN normally refreshes about once a day, and newer transactions can't appear here until it does. If it stays this old, check the connection in your SimpleFIN account."
        : "Syncing here fetches what SimpleFIN already has; it refreshes from the bank about once a day, so very recent transactions may not be here yet."}
    </p>
  )
}

function BankAccounts({ bankAccounts, ...props }) {
  // The bank account a new account is being filled in for.
  const [creating, setCreating] = useState(null)
  const bank = bankAccounts.find((b) => b.id === creating && b.account_id === null)
  return (
    <>
      <h2>Bank accounts</h2>
      {props.isAdmin && (
        <p className="muted">
          Your bank may offer less. Anything dated before an account's Starting date is not offered for review.
        </p>
      )}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>At the bank</th>
              <th className="num">Bank balance</th>
              <th>Goes to</th>
              <th>Starting</th>
              <th className="num">keepledger balance</th>
            </tr>
          </thead>
          <tbody>
            {bankAccounts.map((b) => (
              <BankAccountRow
                key={b.id}
                b={b}
                bankAccounts={bankAccounts}
                creating={b.id === bank?.id}
                onCreate={(on) => setCreating(on ? b.id : null)}
                {...props}
              />
            ))}
          </tbody>
        </table>
      </div>
      {bank && <NewAccount key={bank.id} b={bank} onClose={() => setCreating(null)} {...props} />}
    </>
  )
}

// guessType picks a likely account type from the bank's name for it.
function guessType(name) {
  if (/saving|money market/i.test(name)) return 'savings'
  if (/credit|card|visa|mastercard|amex/i.test(name)) return 'credit_card'
  if (/loan|mortgage/i.test(name)) return 'loan'
  return 'checking'
}

function NewAccount({ b, busy, run, onClose }) {
  const [name, setName] = useState(b.name)
  const [type, setType] = useState(() => guessType(b.name))
  const [opening, setOpening] = useState(centsToInput(b.opening_balance))
  const [date, setDate] = useState(b.opening_date)
  const [invalid, setInvalid] = useState(false)

  const submit = (e) => {
    e.preventDefault()
    const cents = opening.trim() === '' ? 0 : parseAmount(opening)
    setInvalid(cents === null)
    if (cents === null) return
    run(() =>
      post(`/api/bank/accounts/${b.id}/create`, { name, type, opening_balance: cents, opening_date: date }),
    ).then((ok) => ok && onClose())
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>New account for {b.name}</h2>
      <fieldset disabled={busy}>
        <div className="row">
          <label className="grow">
            Name
            <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} required autoFocus />
          </label>
          <label>
            Type
            <select value={type} onChange={(e) => setType(e.target.value)}>
              {ACCOUNT_TYPES.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
        </div>
        <div className="row">
          <label>
            Opening balance
            <input value={opening} onChange={(e) => setOpening(e.target.value)} inputMode="decimal" />
          </label>
          <label>
            As of
            <input type="date" value={date} onChange={(e) => setDate(e.target.value)} required />
          </label>
        </div>
        <p className="muted">
          The opening balance is the bank's balance less the downloaded transactions, so the two agree once you have
          added them all. Money owed is negative.
        </p>
      </fieldset>
      {invalid && <p className="error">Opening balance must be an amount, such as 1234.56 or -500.</p>}
      <div className="actions">
        <button type="submit" disabled={busy}>
          Create account
        </button>
        <button type="button" className="secondary" onClick={onClose} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  )
}

function BankAccountRow({ b, bankAccounts, creating, onCreate, accounts, isAdmin, busy, run }) {
  const choice = b.ignored ? 'ignore' : String(b.account_id ?? '')
  // With no date chosen, review starts at the earliest one downloaded.
  const starting = b.import_from ?? b.first_date
  const save = (value, from) => {
    // A new account is filled in below the table before anything changes.
    onCreate(value === 'new')
    if (value === 'new') return
    run(() =>
      put(`/api/bank/accounts/${b.id}`, {
        account_id: value === '' || value === 'ignore' ? null : Number(value),
        ignored: value === 'ignore',
        import_from: from || null,
      }),
    )
  }
  const taken = new Set(bankAccounts.filter((o) => o.id !== b.id).map((o) => o.account_id))
  const name = accounts.find((a) => a.id === b.account_id)?.name
  const differs = b.ledger_balance !== null && b.ledger_balance !== b.balance
  return (
    <tr>
      <td>
        {b.name}
        <div className="tags">{b.org}</div>
      </td>
      <td className="num">
        {money(b.balance)}
        <div className="tags">{b.balance_date}</div>
      </td>
      <td>
        {isAdmin ? (
          <select
            aria-label={`Where ${b.name} goes`}
            value={creating ? 'new' : choice}
            disabled={busy}
            onChange={(e) => save(e.target.value, b.import_from)}
          >
            <option value="">Not set up</option>
            <option value="ignore">Ignore this account</option>
            {b.account_id === null && <option value="new">Create new account…</option>}
            {accounts
              .filter((a) => a.id === b.account_id || (!a.closed && !taken.has(a.id) && a.currency === b.currency))
              .map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
          </select>
        ) : (
          (name ?? (b.ignored ? 'Ignored' : 'Not set up'))
        )}
        {b.to_review > 0 && <div className="tags">{b.to_review} to review</div>}
      </td>
      <td>
        {isAdmin ? (
          <input
            key={starting}
            type="date"
            aria-label={`Review ${b.name} transactions starting`}
            title="Downloads dated before this are not offered for review"
            defaultValue={starting}
            disabled={busy || b.ignored}
            onBlur={(e) => e.target.value !== starting && save(choice, e.target.value)}
          />
        ) : (
          starting
        )}
      </td>
      <td className="num">
        {b.ledger_balance !== null && money(b.ledger_balance)}
        {differs && <div className="tags">differs by {formatCents(Math.abs(b.balance - b.ledger_balance))}</div>}
      </td>
    </tr>
  )
}

const HANDLED = { added: 'Added', matched: 'Matched', dismissed: 'Dismissed' }

function Handled({ list, accounts, isAdmin, busy, run }) {
  if (list.length === 0) return null
  const undo = (d) => {
    if (
      d.state === 'added' &&
      !window.confirm('Undo? The transaction added from this download will be deleted, and it goes back to review.')
    )
      return
    run(() => post(`/api/bank/transactions/${d.id}/undo`))
  }
  return (
    <details className="bank-handled">
      <summary>Recently reviewed ({list.length})</summary>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Date</th>
              <th>Account</th>
              <th>From the bank</th>
              <th className="num">Amount</th>
              <th>Result</th>
              {isAdmin && <th />}
            </tr>
          </thead>
          <tbody>
            {list.map((d) => (
              <tr key={d.id}>
                <td className="nowrap">{d.date}</td>
                <td>{accounts.find((a) => a.id === d.account_id)?.name}</td>
                <td>{d.description}</td>
                <td className="num">{money(d.amount)}</td>
                <td>{HANDLED[d.state]}</td>
                {isAdmin && (
                  <td>
                    <button className="link" disabled={busy} onClick={() => undo(d)}>
                      Undo
                    </button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  )
}

// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Settings > Backups (admins): the server's backups, backing up now,
// downloading, restoring, deleting, and the database check. A restore restarts the
// server, which applies it on the way up; the page waits, then reloads.
import { useCallback, useEffect, useRef, useState } from 'react'
import { del, get, post, put } from '../api.js'
import { formatTimestamp } from '../time.js'
import { DangerConfirm } from '../confirm.jsx'

const REASONS = {
  nightly: 'Daily (automatic)',
  weekly: 'Weekly (automatic)',
  manual: 'Backed up from this page',
  'pre-upgrade': 'Before an upgrade',
  'pre-restore': 'Before a restore',
  'pre-clear': 'Before a reset',
  'pre-deploy': 'Before a deploy',
}

// What a backup holds. "all" is everything; the rest are parts that can be
// backed up and restored on their own.
const SCOPES = {
  all: 'Everything',
  transactions: 'Transactions',
  categories: 'Categories',
  invoices: 'Invoices',
  rules: 'Automatic rules',
}

const SCOPE_HELP = {
  all: 'Everything: accounts, transactions, categories, invoices, users and settings.',
  transactions: 'Transactions with their splits, tags, reconciliations and import history. Not accounts or categories.',
  categories: 'The category list, with its tax settings.',
  invoices: 'Invoices, paid and unpaid.',
  rules: 'The automatic transaction rules.',
}

const reasonLabel = (r) => REASONS[r] ?? (r?.startsWith('part-') ? 'Backed up from this page' : r || 'Backup')

function formatSize(bytes) {
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

export default function Backups() {
  const [list, setList] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [restoring, setRestoring] = useState(null) // backup chosen to restore
  const [scope, setScope] = useState('all') // what Back up now copies

  const load = useCallback(() => {
    get('/api/backups')
      .then((l) => {
        setList(l)
        setError(null)
      })
      .catch((err) => setError(err.message))
  }, [])
  useEffect(load, [load])

  const backupNow = () => {
    setBusy(true)
    post('/api/backups', { scope })
      .then((l) => {
        setList(l)
        setError(null)
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  const remove = (b) => {
    const newest = list.backups[0]?.name === b.name
    const warning = newest ? '\n\nThis is the newest backup.' : ''
    if (!window.confirm(`Delete the backup from ${formatTimestamp(b.time)}? This can't be undone.${warning}`)) return
    setBusy(true)
    if (restoring?.name === b.name) setRestoring(null)
    del(`/api/backups/${encodeURIComponent(b.name)}`)
      .then((l) => {
        setList(l)
        setError(null)
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <>
      <div className="card">
        <h2>Backups</h2>
        <p className="muted">
          {list?.next_run
            ? `Next automatic backup: ${formatTimestamp(list.next_run)}.`
            : list
              ? 'Automatic backups are off.'
              : ''}{' '}
          The server also backs up before an upgrade changes the database.
        </p>
        <div className="row">
          <label>
            Back up
            <select value={scope} onChange={(e) => setScope(e.target.value)} disabled={busy}>
              {Object.entries(SCOPES).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </label>
        </div>
        <p className="muted small-note">{SCOPE_HELP[scope]}</p>
        <div className="actions">
          <button type="button" onClick={backupNow} disabled={busy}>
            {busy ? 'Backing up…' : 'Back up now'}
          </button>
        </div>
        {error && <p className="error">{error}</p>}
        {list && list.backups.length === 0 && <p className="muted">No backups yet.</p>}
        {list && list.backups.length > 0 && (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>When</th>
                  <th>What</th>
                  <th>Why</th>
                  <th className="num">Size</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {list.backups.map((b) => (
                  <tr key={b.name}>
                    <td>{formatTimestamp(b.time)}</td>
                    <td>{SCOPES[b.scope] ?? 'Everything'}</td>
                    <td>{reasonLabel(b.reason)}</td>
                    <td className="num">{formatSize(b.size)}</td>
                    <td className="actions-cell">
                      <a href={`/api/backups/${encodeURIComponent(b.name)}/download`} download={b.name}>
                        Download
                      </a>
                      <button type="button" className="link" onClick={() => setRestoring(b)}>
                        Restore…
                      </button>
                      <button type="button" className="link danger" onClick={() => remove(b)} disabled={busy}>
                        Delete
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {list && <ScheduleForm list={list} onSaved={setList} />}

      {restoring && <Restore backup={restoring} onCancel={() => setRestoring(null)} />}

      <Check />
    </>
  )
}

const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

// ScheduleForm sets how often automatic backups run and how long backups
// are kept. Times are the server's.
function ScheduleForm({ list, onSaved }) {
  const [form, setForm] = useState(list.schedule)
  const [error, setError] = useState(null)
  const [saved, setSaved] = useState(false)
  const [busy, setBusy] = useState(false)
  const changed = JSON.stringify(form) !== JSON.stringify(list.schedule)
  const set = (key, number) => (e) => {
    setSaved(false)
    setForm({ ...form, [key]: number ? Number(e.target.value) : e.target.value })
  }

  const submit = (e) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    put('/api/backups/schedule', form)
      .then((l) => {
        onSaved(l)
        setForm(l.schedule)
        setSaved(true)
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>Automatic backups</h2>
      <fieldset disabled={busy}>
        <div className="row">
          <label>
            How often
            <select value={form.frequency} onChange={set('frequency')}>
              <option value="daily">Every day</option>
              <option value="weekly">Every week</option>
              <option value="off">Off</option>
            </select>
          </label>
          {form.frequency === 'weekly' && (
            <label>
              On
              <select value={form.weekday} onChange={set('weekday', true)}>
                {WEEKDAYS.map((d, i) => (
                  <option key={d} value={i}>
                    {d}
                  </option>
                ))}
              </select>
            </label>
          )}
          {form.frequency !== 'off' && (
            <label>
              At ({list.server_zone}, server time)
              <input type="time" value={form.time} onChange={set('time')} required />
            </label>
          )}
        </div>
        <h3 className="subhead">Keep backups</h3>
        <div className="row">
          <label>
            For (days)
            <input
              type="number"
              min="1"
              max="3650"
              value={form.retention_days}
              onChange={set('retention_days', true)}
              required
            />
          </label>
          <label>
            But always keep at least
            <input type="number" min="1" max="1000" value={form.min_keep} onChange={set('min_keep', true)} required />
          </label>
        </div>
        <p className="muted small-note">
          Older backups of every kind, including manual ones, are deleted after each automatic backup, except the newest{' '}
          {form.min_keep || 1}.
          {form.frequency === 'off' && ' With automatic backups off, nothing is deleted.'}
        </p>
      </fieldset>
      {error && <p className="error">{error}</p>}
      {saved && !changed && <p className="notice">Saved.</p>}
      <div className="actions">
        <button type="submit" disabled={busy || !changed}>
          Save
        </button>
      </div>
    </form>
  )
}

// Restore asks for the password and a typed RESTORE, then waits for the
// server to come back and reloads the page.
function Restore({ backup, onCancel }) {
  const [state, setState] = useState('ask') // ask, restarting, slow
  // Set when the page closes, so the wait below stops polling.
  const closed = useRef(false)
  useEffect(
    () => () => {
      closed.current = true
    },
    [],
  )

  const restore = (password, confirm) =>
    post(`/api/backups/${encodeURIComponent(backup.name)}/restore`, { current_password: password, confirm }).then(
      () => {
        setState('restarting')
        waitForServer(() => closed.current).then((ok) => {
          if (ok) window.location.reload()
          else if (!closed.current) setState('slow')
        })
      },
    )

  if (state === 'restarting' || state === 'slow') {
    return (
      <div className="card danger-zone">
        <h2>Restoring…</h2>
        {state === 'restarting' ? (
          <p>keepledger is restarting to restore the backup. This page reloads by itself when it's back.</p>
        ) : (
          <p className="error">
            keepledger hasn't come back yet. Wait a moment and reload the page; if it still doesn't answer, check the
            server's log (<code>journalctl -u keepledger</code>).
          </p>
        )}
      </div>
    )
  }

  return (
    <DangerConfirm
      title="Restore this backup?"
      word="RESTORE"
      action="Restore this backup"
      busyAction="Restoring…"
      onConfirm={restore}
      onCancel={onCancel}
    >
      <p>
        <strong>{formatTimestamp(backup.time)}</strong> ({reasonLabel(backup.reason).toLowerCase()})
      </p>
      {backup.scope === 'all' ? (
        <p>
          Everything goes back to how it was then: accounts, transactions, categories, <strong>and users and
          passwords</strong>. Anything changed since is replaced.
        </p>
      ) : (
        <p>
          Only the <strong>{SCOPES[backup.scope].toLowerCase()}</strong> go back to how they were then; anything
          changed in them since is replaced. Everything else stays as it is. If that would leave a record pointing at
          something that's no longer there, nothing is restored.
        </p>
      )}
      <p className="muted">
        The current database is backed up first, so this can be undone by restoring that backup. keepledger restarts to
        do it; you may need to log in again.
      </p>
    </DangerConfirm>
  )
}

// waitForServer waits for the server to go down and come back (up to a
// minute), resolving true once it answers again. It gives up early, false,
// once stop() is true (the page was closed).
async function waitForServer(stop) {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
  await sleep(2000)
  for (let i = 0; i < 60 && !stop(); i++) {
    try {
      const res = await fetch('/healthz', { cache: 'no-store' })
      if (res.ok) return true
    } catch {
      // Still restarting.
    }
    await sleep(1000)
  }
  return false
}

function Check() {
  const [result, setResult] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const run = () => {
    setBusy(true)
    setError(null)
    get('/api/check')
      .then(setResult)
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <div className="card">
      <h2>Database check</h2>
      <p className="muted">
        Checks that the database file is intact and consistent, and that every transaction balances.
      </p>
      <div className="actions">
        <button type="button" className="secondary" onClick={run} disabled={busy}>
          {busy ? 'Checking…' : 'Check database'}
        </button>
      </div>
      {error && <p className="error">{error}</p>}
      {result &&
        (result.ok ? (
          <p className="notice">✓ The database is intact and every transaction balances.</p>
        ) : (
          <div className="error">
            <p>
              <strong>Problems found.</strong> Restoring a recent backup is the safest fix.
            </p>
            <ul>
              {result.integrity !== 'ok' && <li>Integrity check: {result.integrity}</li>}
              {result.foreign_key_problems > 0 && <li>{result.foreign_key_problems} broken links between records</li>}
              {result.unbalanced.length > 0 && (
                <li>
                  {result.unbalanced.length} transactions don't balance (IDs {result.unbalanced.slice(0, 20).join(', ')}
                  {result.unbalanced.length > 20 ? ', …' : ''})
                </li>
              )}
            </ul>
          </div>
        ))}
    </div>
  )
}

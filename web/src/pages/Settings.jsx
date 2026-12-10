// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Settings. The version is at the foot of the sidebar.
import { useEffect, useMemo, useState } from 'react'
import { post } from '../api.js'
import { allTimeZones, browserTimeZone, COMMON_TIME_ZONES, formatTimestamp } from '../time.js'
import { DangerConfirm } from '../confirm.jsx'
import Account from './Account.jsx'
import Categories from './Categories.jsx'
import Users from './Users.jsx'
import AuditLog from './AuditLog.jsx'
import Import from './Import.jsx'
import Backups from './Backups.jsx'
import Rules from './Rules.jsx'
import CloseBooks from './CloseBooks.jsx'

// In the order shown, roughly by how often they're used: the data, then
// your own settings, then administration. Read-only users see only those not
// marked admin; the first tab they can see is the one Settings opens on.
const TABS = [
  ['categories', 'Categories'],
  ['rules', 'Rules', 'admin'],
  ['import', 'Import', 'admin'],
  ['books', 'Close books', 'admin'],
  ['backups', 'Backups', 'admin'],
  ['preferences', 'Preferences'],
  ['account', 'Your account'],
  ['users', 'Users', 'admin'],
  ['audit', 'Audit log', 'admin'],
]

export default function Settings({ tab, user, accounts, categories, onUserChanged, onChanged }) {
  const isAdmin = user.role === 'admin'
  const tabs = TABS.filter(([, , only]) => isAdmin || only !== 'admin')
  const available = tabs.map(([t]) => t)
  // Reset (once its own "clear" tab) is now on Preferences.
  const requested = tab === 'clear' ? 'preferences' : tab
  const current = available.includes(requested) ? requested : available[0]

  let body
  if (current === 'preferences')
    body = (
      <>
        <Preferences user={user} onUserChanged={onUserChanged} />
        <Pages user={user} onUserChanged={onUserChanged} />
        {isAdmin && <Reset onChanged={onChanged} />}
      </>
    )
  else if (current === 'categories')
    body = <Categories categories={categories} isAdmin={isAdmin} onChanged={onChanged} embedded />
  else if (current === 'rules') body = <Rules categories={categories} accounts={accounts} isAdmin={isAdmin} />
  else if (current === 'users') body = <Users me={user} embedded />
  else if (current === 'import') body = <Import onChanged={onChanged} embedded />
  else if (current === 'books') body = <CloseBooks />
  else if (current === 'backups') body = <Backups />
  else if (current === 'audit') body = <AuditLog embedded />
  else body = <Account user={user} onUserChanged={onUserChanged} embedded />

  const link = ([t, label]) => (
    <a key={t} href={`#/settings/${t}`} className={t === current ? 'active' : ''}>
      {label}
    </a>
  )

  return (
    <section>
      <h1>Settings</h1>
      <nav className="tabs">
        {tabs.map(link)}
      </nav>
      {body}
    </section>
  )
}

// Clock ticks on its own so the rest of the form doesn't re-render each second.
function Clock({ tz }) {
  const [now, setNow] = useState(() => new Date().toISOString())
  useEffect(() => {
    const t = setInterval(() => setNow(new Date().toISOString()), 1000)
    return () => clearInterval(t)
  }, [])
  return formatTimestamp(now, tz)
}

function Preferences({ user, onUserChanged }) {
  const [tz, setTz] = useState(user.time_zone)
  const [error, setError] = useState(null)
  const [saved, setSaved] = useState(false)
  const [busy, setBusy] = useState(false)

  const others = useMemo(() => {
    const common = new Set(COMMON_TIME_ZONES.map(([z]) => z))
    return allTimeZones().filter((z) => !common.has(z))
  }, [])

  const save = (e) => {
    e.preventDefault()
    setBusy(true)
    setSaved(false)
    post('/api/me/preferences', { time_zone: tz })
      .then((s) => {
        setError(null)
        setSaved(true)
        onUserChanged(s.user)
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card" onSubmit={save}>
      <h2>Time zone</h2>
      <p className="muted">
        Used for times in the audit log and import history. Transaction dates are calendar dates and don't change.
      </p>
      <fieldset disabled={busy}>
        <div className="row">
          <label className="grow">
            Show times in
            <select value={tz} onChange={(e) => setTz(e.target.value)}>
              <option value="">This browser's time zone ({browserTimeZone()})</option>
              <optgroup label="United States">
                {COMMON_TIME_ZONES.map(([z, label]) => (
                  <option key={z} value={z}>
                    {label} ({z})
                  </option>
                ))}
              </optgroup>
              <optgroup label="All time zones">
                {others.map((z) => (
                  <option key={z} value={z}>
                    {z.replaceAll('_', ' ')}
                  </option>
                ))}
              </optgroup>
            </select>
          </label>
        </div>
        <p className="muted small-note">Right now there: <Clock tz={tz || browserTimeZone()} /></p>
      </fieldset>
      {error && <p className="error">{error}</p>}
      {saved && <p className="notice">Saved.</p>}
      <div className="actions">
        <button type="submit" disabled={busy || tz === user.time_zone}>
          Save
        </button>
      </div>
    </form>
  )
}

// Pages chooses which optional pages this user sees. It saves at once.
function Pages({ user, onUserChanged }) {
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const save = (e) => {
    setBusy(true)
    post('/api/me/preferences', { hide_invoices: !e.target.checked })
      .then((s) => {
        setError(null)
        onUserChanged(s.user)
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <div className="card">
      <h2>Pages</h2>
      <label className="check">
        <input type="checkbox" checked={!user.hide_invoices} onChange={save} disabled={busy} /> Show Invoices
      </label>
      <p className="muted small-note">
        Only changes what you see. Turning it off removes Invoices from the menu and Overview; any invoices are kept.
      </p>
      {error && <p className="error">{error}</p>}
    </div>
  )
}

// Reset deletes all financial data after the admin's password and a typed
// DELETE. The server backs up the database first.
function Reset({ onChanged }) {
  const [result, setResult] = useState(null)

  const reset = (password, confirm) =>
    post('/api/clear-all', { current_password: password, confirm }).then((r) => {
      setResult(r)
      onChanged()
    })

  return (
    <DangerConfirm
      title="Reset"
      word="DELETE"
      action="Delete all financial data"
      busyAction="Resetting…"
      onConfirm={reset}
      notice={
        result && (
          <p className="notice">
            Reset complete: all financial data was deleted. Backup: <code>{result.backup}</code>
          </p>
        )
      }
    >
      <p>
        Permanently deletes <strong>all financial data</strong>: every account, transaction, category, tag,
        reconciliation, import and bank download. Use it to start over, for example before importing from Quicken again.
      </p>
      <p className="muted">
        Users, their passwords and settings, and the audit log are kept. A backup of the database is made first, so an
        administrator can restore it from <a href="#/settings/backups">Settings → Backups</a>.
      </p>
    </DangerConfirm>
  )
}


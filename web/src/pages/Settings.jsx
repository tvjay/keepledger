// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Settings: your own account and preferences first, then (for admins) the
// tools that affect everyone. The version is at the foot of the sidebar.
import { useEffect, useState } from 'react'
import { post } from '../api.js'
import { allTimeZones, browserTimeZone, COMMON_TIME_ZONES, formatTimestamp } from '../time.js'
import Account from './Account.jsx'
import Users from './Users.jsx'
import AuditLog from './AuditLog.jsx'
import Import from './Import.jsx'
import Backups from './Backups.jsx'

const PERSONAL = [
  ['account', 'Your account'],
  ['preferences', 'Preferences'],
]
const ADMIN = [
  ['users', 'Users'],
  ['import', 'Import'],
  ['backups', 'Backups'],
  ['audit', 'Audit log'],
]

export default function Settings({ tab, user, onUserChanged, onChanged }) {
  const isAdmin = user.role === 'admin'
  const available = [...PERSONAL, ...(isAdmin ? ADMIN : [])].map(([t]) => t)
  // Reset (once its own "clear" tab) is now on Preferences.
  const requested = tab === 'clear' ? 'preferences' : tab
  const current = available.includes(requested) ? requested : 'account'

  let body
  if (current === 'preferences')
    body = (
      <>
        <Preferences user={user} onUserChanged={onUserChanged} />
        {isAdmin && <Reset onChanged={onChanged} />}
      </>
    )
  else if (current === 'users') body = <Users me={user} embedded />
  else if (current === 'import') body = <Import onChanged={onChanged} embedded />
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
        {PERSONAL.map(link)}
        {isAdmin && ADMIN.map(link)}
      </nav>
      {body}
    </section>
  )
}

function Preferences({ user, onUserChanged }) {
  const [tz, setTz] = useState(user.time_zone)
  const [error, setError] = useState(null)
  const [saved, setSaved] = useState(false)
  const [busy, setBusy] = useState(false)
  const [now, setNow] = useState(() => new Date().toISOString())

  useEffect(() => {
    const t = setInterval(() => setNow(new Date().toISOString()), 1000)
    return () => clearInterval(t)
  }, [])

  const common = new Set(COMMON_TIME_ZONES.map(([z]) => z))
  const others = allTimeZones().filter((z) => !common.has(z))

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
        <p className="muted small-note">Right now there: {formatTimestamp(now, tz || browserTimeZone())}</p>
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

// Reset deletes all financial data after the admin's password and a typed
// DELETE. The server backs up the database first.
function Reset({ onChanged }) {
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState(null)
  const [result, setResult] = useState(null)
  const [busy, setBusy] = useState(false)

  const submit = (e) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    post('/api/clear-all', { current_password: password, confirm })
      .then((r) => {
        setResult(r)
        setPassword('')
        setConfirm('')
        onChanged()
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card danger-zone" onSubmit={submit}>
      <h2>Reset</h2>
      <p>
        Permanently deletes <strong>all financial data</strong>: every account, transaction, category, tag,
        reconciliation and import. Use it to start over, for example before importing from Quicken again.
      </p>
      <p className="muted">
        Users, their passwords and settings, and the audit log are kept. A backup of the database is made first, so an
        administrator can restore it from <a href="#/settings/backups">Settings → Backups</a>.
      </p>
      <fieldset disabled={busy}>
        <div className="row">
          <label className="grow">
            Your password
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="current-password"
              required
            />
          </label>
          <label className="grow">
            Type DELETE to confirm
            <input value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" required />
          </label>
        </div>
      </fieldset>
      {error && <p className="error">{error}</p>}
      {result && (
        <p className="notice">
          Reset complete: all financial data was deleted. Backup: <code>{result.backup}</code>
        </p>
      )}
      <div className="actions">
        <button type="submit" className="danger" disabled={busy || confirm !== 'DELETE' || !password}>
          {busy ? 'Resetting…' : 'Delete all financial data'}
        </button>
      </div>
    </form>
  )
}


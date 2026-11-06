// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { post } from '../api.js'

// The signed-in user's own settings: username and password.
export default function Account({ user, onUserChanged, embedded }) {
  return (
    <section>
      {!embedded && <h1>Your account</h1>}
      <ChangeUsername user={user} onUserChanged={onUserChanged} />
      <ChangePassword />
    </section>
  )
}

function ChangeUsername({ user, onUserChanged }) {
  const [username, setUsername] = useState(user.username)
  const [current, setCurrent] = useState('')
  const [error, setError] = useState(null)
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)

  const submit = (e) => {
    e.preventDefault()
    setBusy(true)
    setDone(false)
    post('/api/me/username', { username, current_password: current })
      .then((s) => {
        setError(null)
        setDone(true)
        setCurrent('')
        onUserChanged(s.user)
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>Username</h2>
      <fieldset disabled={busy}>
        <div className="row">
          <label className="grow">
            New username
            <input
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              autoComplete="username"
              maxLength={64}
              required
            />
          </label>
          <label className="grow">
            Current password
            <input
              type="password"
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
              autoComplete="current-password"
              required
            />
          </label>
        </div>
        <p className="muted small-print">
          Letters, digits, ".", "_" or "-". You'll log in with the new name; you stay logged in now.
        </p>
      </fieldset>
      {error && <p className="error">{error}</p>}
      {done && <p className="notice">Username changed to {user.username}.</p>}
      <div className="actions">
        <button type="submit" disabled={busy || username.trim() === user.username}>
          Change username
        </button>
      </div>
    </form>
  )
}

function ChangePassword() {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState(null)
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)

  const submit = (e) => {
    e.preventDefault()
    if (next !== confirm) {
      setError("New passwords don't match")
      return
    }
    setBusy(true)
    post('/api/me/password', { current_password: current, new_password: next })
      .then(() => {
        setDone(true)
        setError(null)
        setCurrent('')
        setNext('')
        setConfirm('')
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>Password</h2>
      <fieldset disabled={busy}>
        <div className="row">
          <label className="grow">
            Current password
            <input
              type="password"
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
              autoComplete="current-password"
              required
            />
          </label>
          <label className="grow">
            New password (at least 12 characters)
            <input
              type="password"
              value={next}
              onChange={(e) => setNext(e.target.value)}
              autoComplete="new-password"
              minLength={12}
              required
            />
          </label>
          <label className="grow">
            New password again
            <input
              type="password"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
              autoComplete="new-password"
              required
            />
          </label>
        </div>
      </fieldset>
      {error && <p className="error">{error}</p>}
      {done && <p className="notice">Password changed. Other devices have been logged out.</p>}
      <div className="actions">
        <button type="submit" disabled={busy}>
          Change password
        </button>
      </div>
    </form>
  )
}

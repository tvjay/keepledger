// SPDX-License-Identifier: AGPL-3.0-or-later
//
// DangerConfirm is the form for an action that can't easily be undone
// (Reset, Restore): the admin's password plus a typed confirmation word,
// and a red button enabled only when both are filled in.
import { useState } from 'react'

// onConfirm(password, word) returns a promise; when it rejects, its message
// is shown. children explains what will happen; notice shows below the
// fields (e.g. a result); onCancel, when given, adds a Cancel button.
export function DangerConfirm({ title, word, action, busyAction, onConfirm, onCancel, notice, children }) {
  const [password, setPassword] = useState('')
  const [typed, setTyped] = useState('')
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const submit = (e) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    onConfirm(password, typed)
      .then(() => {
        setPassword('')
        setTyped('')
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <form className="card danger-zone" onSubmit={submit}>
      <h2>{title}</h2>
      {children}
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
            Type {word} to confirm
            <input value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" required />
          </label>
        </div>
      </fieldset>
      {error && <p className="error">{error}</p>}
      {notice}
      <div className="actions">
        {onCancel && (
          <button type="button" className="secondary" onClick={onCancel} disabled={busy}>
            Cancel
          </button>
        )}
        <button type="submit" className="danger" disabled={busy || typed !== word || !password}>
          {busy ? busyAction : action}
        </button>
      </div>
    </form>
  )
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { useCallback, useEffect, useState } from 'react'
import { del, get, post, put } from '../api.js'
import { formatTimestamp } from '../time.js'

export default function Users({ me, embedded }) {
  const [users, setUsers] = useState([])
  const [error, setError] = useState(null)
  const [notice, setNotice] = useState(null)
  const [form, setForm] = useState({ username: '', password: '', role: 'viewer' })
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    get('/api/users')
      .then(setUsers)
      .catch((err) => setError(err.message))
  }, [])
  useEffect(load, [load])

  const run = (promise, message) => {
    setBusy(true)
    promise
      .then(() => {
        setError(null)
        setNotice(message)
        load()
      })
      .catch((err) => {
        setNotice(null)
        setError(err.message)
      })
      .finally(() => setBusy(false))
  }

  const add = (e) => {
    e.preventDefault()
    run(post('/api/users', form), `Added ${form.username}.`)
    setForm({ username: '', password: '', role: 'viewer' })
  }

  const resetPassword = (u) => {
    const pw = window.prompt(`New password for ${u.username} (at least 12 characters):`)
    if (pw) run(put(`/api/users/${u.id}/password`, { password: pw }), `Password changed for ${u.username}.`)
  }

  const rename = (u) => {
    const name = window.prompt(`New username for ${u.username}:`, u.username)
    if (name && name.trim() !== u.username) {
      run(put(`/api/users/${u.id}/username`, { username: name.trim() }), `Renamed ${u.username} to ${name.trim()}.`)
    }
  }

  const remove = (u) => {
    if (window.confirm(`Delete user ${u.username}?`)) run(del(`/api/users/${u.id}`), `Deleted ${u.username}.`)
  }

  return (
    <section>
      {!embedded && <h1>Users</h1>}
      <p className="muted">Admins can change everything. Read-only users can view and download, but not change anything.</p>
      {error && <p className="error">{error}</p>}
      {notice && <p className="notice">{notice}</p>}
      <table>
        <thead>
          <tr>
            <th>Username</th>
            <th>Role</th>
            <th>Created</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {users.map((u) => (
            <tr key={u.id}>
              <td>
                {u.username} {u.id === me.id && <span className="badge">you</span>}
              </td>
              <td>{u.role === 'admin' ? 'Admin' : 'Read-only'}</td>
              <td>{formatTimestamp(u.created_at)}</td>
              <td className="actions-cell">
                <button className="link" onClick={() => resetPassword(u)} disabled={busy}>
                  Set password
                </button>
                {u.id !== me.id && (
                  <button className="link" onClick={() => rename(u)} disabled={busy}>
                    Rename
                  </button>
                )}
                {u.id !== me.id && (
                  <button className="link danger" onClick={() => remove(u)} disabled={busy}>
                    Delete
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      <form className="card" onSubmit={add}>
        <h2>Add a user</h2>
        <fieldset disabled={busy}>
          <div className="row">
            <label>
              Username
              <input
                value={form.username}
                onChange={(e) => setForm({ ...form, username: e.target.value })}
                autoComplete="off"
                required
              />
            </label>
            <label>
              Password (at least 12 characters)
              <input
                type="password"
                value={form.password}
                onChange={(e) => setForm({ ...form, password: e.target.value })}
                autoComplete="new-password"
                minLength={12}
                required
              />
            </label>
            <label>
              Role
              <select value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value })}>
                <option value="viewer">Read-only</option>
                <option value="admin">Admin</option>
              </select>
            </label>
          </div>
          <div className="actions">
            <button type="submit">Add user</button>
          </div>
        </fieldset>
      </form>
    </section>
  )
}

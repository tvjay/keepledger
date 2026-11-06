// SPDX-License-Identifier: AGPL-3.0-or-later
import { Fragment, useEffect, useState } from 'react'
import { get } from '../api.js'
import { displayTimeZone, formatTimestamp } from '../time.js'

const PAGE = 100

export default function AuditLog({ embedded }) {
  const [entries, setEntries] = useState([])
  const [more, setMore] = useState(true)
  const [open, setOpen] = useState(null)
  const [error, setError] = useState(null)

  const load = (before) => {
    get(`/api/audit?limit=${PAGE}${before ? `&before=${before}` : ''}`)
      .then((page) => {
        setEntries((prev) => (before ? [...prev, ...page] : page))
        setMore(page.length === PAGE)
      })
      .catch((err) => setError(err.message))
  }
  useEffect(() => load(0), [])

  return (
    <section>
      {!embedded && <h1>Audit log</h1>}
      <p className="muted">
        Every change, who made it and when. Entries can't be edited or deleted. Times are in {displayTimeZone()} (change it
        under <a href="#/settings/preferences">Preferences</a>).
      </p>
      {error && <p className="error">{error}</p>}
      <table>
        <thead>
          <tr>
            <th>When</th>
            <th>User</th>
            <th>Action</th>
            <th>What</th>
          </tr>
        </thead>
        <tbody>
          {entries.map((e) => (
            <Fragment key={e.id}>
              <tr className="clickable" onClick={() => setOpen(open === e.id ? null : e.id)}>
                <td className="nowrap">{formatTimestamp(e.at)}</td>
                <td>{e.username}</td>
                <td>{e.action.replaceAll('_', ' ')}</td>
                <td>
                  {e.entity} {e.entity_id ?? ''}
                </td>
              </tr>
              {open === e.id && (
                <tr className="detail">
                  <td colSpan={4}>
                    <div className="diff">
                      <div>
                        <h4>Before</h4>
                        <pre>{e.before ? JSON.stringify(e.before, null, 2) : '—'}</pre>
                      </div>
                      <div>
                        <h4>After</h4>
                        <pre>{e.after ? JSON.stringify(e.after, null, 2) : '—'}</pre>
                      </div>
                    </div>
                  </td>
                </tr>
              )}
            </Fragment>
          ))}
        </tbody>
      </table>
      {more && entries.length > 0 && (
        <p>
          <button className="secondary" onClick={() => load(entries[entries.length - 1].id)}>
            Load older
          </button>
        </p>
      )}
    </section>
  )
}

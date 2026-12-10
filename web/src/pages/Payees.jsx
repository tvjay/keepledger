// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Payee report: who the money went to and came from over a period.
import { useMemo, useState } from 'react'
import { useGet } from '../api.js'
import { formatCents, isoDate, today } from '../money.js'
import { PrintButton } from '../print.jsx'

const PERIODS = [
  ['This year', () => [`${new Date().getFullYear()}-01-01`, today()]],
  ['Last year', () => {
    const y = new Date().getFullYear() - 1
    return [`${y}-01-01`, `${y}-12-31`]
  }],
  ['Last 12 months', () => {
    const n = new Date()
    return [isoDate(new Date(n.getFullYear() - 1, n.getMonth(), n.getDate() + 1)), today()]
  }],
  ['Last 90 days', () => {
    const n = new Date()
    return [isoDate(new Date(n.getFullYear(), n.getMonth(), n.getDate() - 89)), today()]
  }],
]

export default function Payees() {
  const [from, setFrom] = useState(PERIODS[0][1]()[0])
  const [to, setTo] = useState(today())
  const [search, setSearch] = useState('')
  const [sort, setSort] = useState('spent')
  const query = `from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`
  const { data, error } = useGet(from && to && `/api/reports/payees?${query}`)

  const rows = useMemo(() => {
    const q = search.trim().toLowerCase()
    const list = (data?.rows ?? []).filter((r) => r.payee.toLowerCase().includes(q))
    const by = {
      spent: (a, b) => b.spent - a.spent,
      received: (a, b) => b.received - a.received,
      count: (a, b) => b.count - a.count,
      payee: (a, b) => a.payee.localeCompare(b.payee, undefined, { sensitivity: 'base' }),
    }[sort]
    return list.sort(by)
  }, [data, search, sort])
  const spent = rows.reduce((s, r) => s + r.spent, 0)
  const received = rows.reduce((s, r) => s + r.received, 0)
  const th = (key, label, cls = '') => (
    <th className={cls}>
      <button type="button" className="link" onClick={() => setSort(key)} aria-pressed={sort === key}>
        {label}
        {sort === key ? ' ▾' : ''}
      </button>
    </th>
  )

  return (
    <div className="card">
      <div className="card-head">
        <h2>Payees</h2>
        <span className="no-print">
          <a className="button secondary" href={`/api/reports/payees.csv?${query}`} download>
            Download CSV
          </a>{' '}
          <PrintButton report="Payees" />
        </span>
      </div>
      <div className="periods">
        {PERIODS.map(([label, range]) => {
          const [f, t] = range()
          return (
            <button
              key={label}
              type="button"
              className={f === from && t === to ? '' : 'secondary'}
              onClick={() => {
                setFrom(f)
                setTo(t)
              }}
            >
              {label}
            </button>
          )
        })}
      </div>
      <div className="row">
        <label className="inline">
          From <input type="date" value={from} onChange={(e) => setFrom(e.target.value)} />
        </label>
        <label className="inline">
          To <input type="date" value={to} onChange={(e) => setTo(e.target.value)} />
        </label>
        <label className="inline no-print">
          <input type="search" placeholder="Find a payee" value={search} onChange={(e) => setSearch(e.target.value)} />
        </label>
      </div>
      {error && <p className="error">{error}</p>}
      <table>
        <thead>
          <tr>
            {th('payee', 'Payee')}
            {th('count', 'Transactions', 'num')}
            {th('spent', 'Spent', 'num')}
            {th('received', 'Received', 'num')}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.payee.toLowerCase()}>
              <td>{r.payee || <span className="muted">(no payee)</span>}</td>
              <td className="num">{r.count.toLocaleString()}</td>
              <td className="num">{r.spent !== 0 ? formatCents(r.spent) : ''}</td>
              <td className="num">{r.received !== 0 ? formatCents(r.received) : ''}</td>
            </tr>
          ))}
          {data && rows.length === 0 && (
            <tr>
              <td colSpan={4} className="muted">
                None
              </td>
            </tr>
          )}
        </tbody>
        <tfoot>
          <tr>
            <th>{search ? 'Shown' : 'Total'}</th>
            <th />
            <th className="num">{formatCents(spent)}</th>
            <th className="num">{formatCents(received)}</th>
          </tr>
        </tfoot>
      </table>
      <p className="muted">
        Transfers between accounts, opening balances and transactions hidden from reports aren't counted. A transaction split
        across categories counts once, with each part under Spent or Received.
      </p>
    </div>
  )
}

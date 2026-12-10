// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Reports: one tab per kind of report, Settings-style (#/reports/<tab>).
import { useState } from 'react'
import { useGet } from '../api.js'
import { accountTypeLabel, formatCents, isoDate, today } from '../money.js'
import Trends from './Trends.jsx'
import SpendingChart from './SpendingChart.jsx'
import TaxDeductions from './TaxDeductions.jsx'
import Payees from './Payees.jsx'
import Export from './Export.jsx'
import { PrintButton } from '../print.jsx'

const TABS = [
  ['trends', 'Trends'],
  ['spending', 'Spending'],
  ['payees', 'Payees'],
  ['taxes', 'Taxes'],
  ['export', 'Export'],
]

export default function Reports({ tab }) {
  const current = TABS.some(([t]) => t === tab) ? tab : 'trends'

  let body
  if (current === 'spending') body = <IncomeExpense showSpending printable />
  else if (current === 'payees') body = <Payees />
  else if (current === 'export') body = <Export />
  else if (current === 'taxes') body = <TaxDeductions />
  else
    body = (
      <>
        <Trends />
        <Balances />
      </>
    )

  const label = TABS.find(([t]) => t === current)[1]

  // Each report card has a "Print or save as PDF" button; a printout
  // starts with this title instead of the page heading and tabs.
  return (
    <section>
      <h1 className="no-print">Reports</h1>
      <h1 className="print-only print-title">{label} report</h1>
      <p className="print-only muted">Printed from keepledger on {new Date().toLocaleDateString()}</p>
      <nav className="tabs">
        {TABS.map(([t, label]) => (
          <a key={t} href={`#/reports/${t}`} className={t === current ? 'active' : ''}>
            {label}
          </a>
        ))}
      </nav>
      {body}
    </section>
  )
}

function Balances() {
  const [date, setDate] = useState(today())
  const { data, error } = useGet(date && `/api/reports/balances?date=${encodeURIComponent(date)}`)

  const rows = data?.rows.filter((r) => !r.closed || r.balance !== 0) ?? []
  const total = rows.reduce((s, r) => s + r.balance, 0)

  return (
    <div className="card">
      <h2>Balances</h2>
      <label className="inline">
        As of <input type="date" value={date} onChange={(e) => setDate(e.target.value)} />
      </label>
      {error && <p className="error">{error}</p>}
      <table>
        <thead>
          <tr>
            <th>Account</th>
            <th>Type</th>
            <th className="num">Balance</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.account_id}>
              <td>
                <a href={`#/account/${r.account_id}`}>{r.name}</a>
              </td>
              <td>{accountTypeLabel(r.type)}</td>
              <td className={`num ${r.balance < 0 ? 'negative' : ''}`}>{formatCents(r.balance)}</td>
            </tr>
          ))}
        </tbody>
        <tfoot>
          <tr>
            <th colSpan={2}>Net worth</th>
            <th className={`num ${total < 0 ? 'negative' : ''}`}>{formatCents(total)}</th>
          </tr>
        </tfoot>
      </table>
    </div>
  )
}

// Quick date ranges: [label, () => [from, to]].
const PERIODS = [
  ['This month', () => {
    const n = new Date()
    return [isoDate(new Date(n.getFullYear(), n.getMonth(), 1)), today()]
  }],
  ['Last month', () => {
    const n = new Date()
    return [isoDate(new Date(n.getFullYear(), n.getMonth() - 1, 1)), isoDate(new Date(n.getFullYear(), n.getMonth(), 0))]
  }],
  // 90 days including today.
  ['Last 90 days', () => {
    const n = new Date()
    return [isoDate(new Date(n.getFullYear(), n.getMonth(), n.getDate() - 89)), today()]
  }],
  ['This year', () => [`${new Date().getFullYear()}-01-01`, today()]],
  ['Last year', () => {
    const y = new Date().getFullYear() - 1
    return [`${y}-01-01`, `${y}-12-31`]
  }],
]

// categoryTree turns category totals ("Auto:Fuel") into indented lines,
// Categories-page style: each parent shows the total of itself and
// everything under it, with its subcategories indented below. Money booked
// to a parent directly appears as "<name> (other)" so the lines add up.
function categoryTree(rows) {
  const root = { children: new Map() }
  for (const r of rows) {
    let node = root
    for (const part of r.name.split(':')) {
      if (!node.children.has(part)) node.children.set(part, { name: part, own: 0, total: 0, children: new Map() })
      node = node.children.get(part)
    }
    node.own += r.amount
  }
  const totals = (node) => {
    node.total = node.own
    for (const c of node.children.values()) node.total += totals(c)
    return node.total
  }
  totals(root)

  const lines = []
  const walk = (node, depth, path) => {
    for (const c of node.children.values()) {
      const key = `${path}:${c.name}`
      const parent = c.children.size > 0
      lines.push({ key, name: c.name, amount: c.total, depth, parent })
      if (parent && c.own !== 0) {
        lines.push({ key: `${key}:(other)`, name: `${c.name} (other)`, amount: c.own, depth: depth + 1 })
      }
      walk(c, depth + 1, key)
    }
  }
  walk(root, 0, '')
  return lines
}

// IncomeExpense is the income vs expense sheet, used on Reports and as the
// home page. title overrides the heading; initialPeriod names one of the
// PERIODS buttons to start on; showSpending adds the spending donut;
// printable adds the print button (on Reports, not the Overview).
export function IncomeExpense({
  title = 'Income and expenses',
  initialPeriod = 'This year',
  showSpending = false,
  printable = false,
}) {
  const [initialFrom, initialTo] = (PERIODS.find(([label]) => label === initialPeriod) ?? PERIODS[0])[1]()
  const [from, setFrom] = useState(initialFrom)
  const [to, setTo] = useState(initialTo)
  const { data, error } = useGet(
    from && to && `/api/reports/categories?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
  )

  const rows = data?.rows ?? []
  const income = rows.filter((r) => r.kind === 'income')
  const expense = rows.filter((r) => r.kind !== 'income')
  const sum = (list) => list.reduce((s, r) => s + r.amount, 0)
  const net = sum(income) - sum(expense)

  const group = (label, list) => (
    <>
      <tr className="group">
        <th colSpan={2}>{label}</th>
      </tr>
      {categoryTree(list).map((line) => (
        <tr key={line.key} className={line.depth === 0 && line.parent ? 'tree-parent' : ''}>
          <td className="indent" style={{ paddingLeft: `${1.75 + line.depth * 1.5}rem` }}>
            {line.name}
          </td>
          <td className="num">{formatCents(line.amount)}</td>
        </tr>
      ))}
      {list.length === 0 && (
        <tr>
          <td className="indent muted" colSpan={2}>
            None
          </td>
        </tr>
      )}
      <tr className="subtotal">
        <th>Total {label.toLowerCase()}</th>
        <th className="num">{formatCents(sum(list))}</th>
      </tr>
    </>
  )

  return (
    <div className="card">
      <div className="card-head">
        <h2>{title}</h2>
        {printable && <PrintButton report="Spending" />}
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
      </div>
      {error && <p className="error">{error}</p>}
      <dl className="totals">
        <div>
          <dt>Income</dt>
          <dd>{formatCents(sum(income))}</dd>
        </div>
        <div>
          <dt>Expenses</dt>
          <dd>{formatCents(sum(expense))}</dd>
        </div>
        <div>
          <dt>Net</dt>
          <dd className={net < 0 ? 'negative' : net > 0 ? 'positive' : ''}>{formatCents(net)}</dd>
        </div>
      </dl>
      {showSpending && data && <SpendingChart rows={expense} />}
      <table>
        <tbody>
          {group('Income', income)}
          {group('Expenses', expense)}
        </tbody>
        <tfoot>
          <tr>
            <th>Net</th>
            <th className={`num ${net < 0 ? 'negative' : ''}`}>{formatCents(net)}</th>
          </tr>
        </tfoot>
      </table>
      <p className="muted">Transfers between accounts, opening balances and transactions hidden from reports aren't counted.</p>
    </div>
  )
}

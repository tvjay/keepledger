// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Reports > Taxes: a year's tax-deductible transactions grouped by
// category, with category totals and a grand total. A transaction counts
// when it is marked tax deductible (new ones in a tax-deductible category
// are marked automatically). Like the other reports, transactions hidden
// from reports and opening balances are left out.
import { useState } from 'react'
import { useGet } from '../api.js'
import { formatCents } from '../money.js'
import { PrintButton } from '../print.jsx'

export default function TaxDeductions() {
  const [year, setYear] = useState('') // '' = the latest year with deductions
  const { data, error } = useGet(`/api/reports/tax-deductions${year ? `?year=${year}` : ''}`)

  return (
    <div className="card">
      <div className="card-head">
        <h2>Tax deductions</h2>
        <PrintButton report="Taxes" />
      </div>
      {data && (
        <label className="inline">
          Year{' '}
          <select value={data.year} onChange={(e) => setYear(e.target.value)}>
            {data.years.map((y) => (
              <option key={y} value={y}>
                {y}
              </option>
            ))}
          </select>
        </label>
      )}
      {error && <p className="error">{error}</p>}
      {data && data.groups.length === 0 && (
        <p className="muted">
          No tax-deductible transactions in {data.year}. Tick <strong>Tax deductible</strong> in a transaction, or mark a
          category tax deductible so new transactions in it are.
        </p>
      )}
      {data && data.groups.length > 0 && (
        <div className="table-wrap">
          <table className="tax-report">
            <thead>
              <tr>
                <th>Date</th>
                <th>Payee</th>
                <th>Account</th>
                <th>Memo</th>
                <th className="num">Amount</th>
              </tr>
            </thead>
            <tbody>
              {data.groups.map((g) => (
                <Group key={g.category_id ?? 'none'} group={g} />
              ))}
            </tbody>
            <tfoot>
              <tr>
                <th colSpan={4}>Total deductions for {data.year}</th>
                <th className={`num ${data.total < 0 ? 'negative' : ''}`}>{formatCents(data.total)}</th>
              </tr>
            </tfoot>
          </table>
        </div>
      )}
      <p className="muted">
        Transactions marked tax deductible, by category; a split appears under each of its categories. Transactions hidden
        from reports aren't included.
      </p>
    </div>
  )
}

function Group({ group }) {
  const n = group.items.length
  return (
    <>
      <tr className="group">
        <th colSpan={5}>
          {group.category}{' '}
          <span className="muted">
            ({n} {n === 1 ? 'transaction' : 'transactions'})
          </span>
        </th>
      </tr>
      {group.items.map((d, i) => (
        <tr key={`${d.transaction_id}-${i}`}>
          <td className="nowrap">{d.date}</td>
          <td>{d.payee}</td>
          <td>{d.accounts}</td>
          <td className="muted">{d.memo}</td>
          <td className={`num ${d.amount < 0 ? 'negative' : ''}`}>{formatCents(d.amount)}</td>
        </tr>
      ))}
      <tr className="subtotal">
        <th colSpan={4}>Total {group.category}</th>
        <th className="num">{formatCents(group.total)}</th>
      </tr>
    </>
  )
}

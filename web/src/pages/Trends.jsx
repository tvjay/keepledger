// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Monthly trends on the Reports page: income vs. expenses by month (paired
// columns) and month-end net worth (a line). Plain SVG, no chart library.
// Every value shown on hover is also in the table view below the charts.
import { useLayoutEffect, useRef, useState } from 'react'
import { useGet } from '../api.js'
import { formatCents } from '../money.js'
import { PrintButton } from '../print.jsx'

const RANGES = [6, 12, 24]
const HEIGHT = 240
const MARGIN = { top: 12, right: 16, bottom: 28, left: 60 }
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

// Series colors live in App.css (--series-1 / --series-2), validated for
// both themes.
const COLUMNS = [
  { key: 'income', label: 'Income', color: 'var(--series-1)' },
  { key: 'expenses', label: 'Expenses', color: 'var(--series-2)' },
]

const monthLabel = (ym) => MONTHS[Number(ym.slice(5, 7)) - 1]
const monthLong = (ym) => `${monthLabel(ym)} ${ym.slice(0, 4)}`

// compactMoney(123456) -> "$1.2K" for axis ticks.
function compactMoney(cents) {
  const v = cents / 100
  const abs = Math.abs(v)
  const sign = v < 0 ? '-' : ''
  if (abs >= 1e6) return `${sign}$${+(abs / 1e6).toFixed(1)}M`
  if (abs >= 1e3) return `${sign}$${+(abs / 1e3).toFixed(1)}K`
  return `${sign}$${Math.round(abs)}`
}

// niceTicks returns round tick values covering [min, max].
function niceTicks(min, max, count = 5) {
  if (min === max) {
    max = min + 100
    min = Math.min(0, min)
  }
  const raw = (max - min) / count
  const mag = 10 ** Math.floor(Math.log10(raw))
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw)
  const lo = Math.floor(min / step) * step
  const hi = Math.ceil(max / step) * step
  const ticks = []
  for (let v = lo; v <= hi + step / 2; v += step) ticks.push(Math.round(v))
  return ticks
}

function useWidth() {
  const ref = useRef(null)
  const [width, setWidth] = useState(640)
  useLayoutEffect(() => {
    if (!ref.current) return undefined
    const ro = new ResizeObserver(([entry]) => setWidth(Math.max(280, entry.contentRect.width)))
    ro.observe(ref.current)
    return () => ro.disconnect()
  }, [])
  return [ref, width]
}

// Only label every k-th month when they would crowd.
const labelEvery = (n, plotW) => Math.max(1, Math.ceil(n / Math.max(1, Math.floor(plotW / 44))))

function Axis({ ticks, y, plotW }) {
  return (
    <g>
      {ticks.map((t) => (
        <g key={t}>
          <line
            x1={MARGIN.left}
            x2={MARGIN.left + plotW}
            y1={y(t)}
            y2={y(t)}
            className={t === 0 ? 'chart-baseline' : 'chart-grid'}
          />
          <text x={MARGIN.left - 8} y={y(t)} dy="0.32em" textAnchor="end" className="chart-tick">
            {compactMoney(t)}
          </text>
        </g>
      ))}
    </g>
  )
}

function Tooltip({ x, plotW, title, rows }) {
  // Keep the box inside the chart: flip to the left half past the middle.
  const left = x > MARGIN.left + plotW / 2
  return (
    <div className="chart-tooltip" style={left ? { right: `calc(100% - ${x - 12}px)` } : { left: x + 12 }}>
      <div className="chart-tooltip-title">{title}</div>
      {rows.map((r) => (
        <div key={r.label} className="chart-tooltip-row">
          {r.color ? <span className="line-key" style={{ background: r.color }} /> : <span className="line-key blank" />}
          <strong>{formatCents(r.value)}</strong>
          <span>{r.label}</span>
        </div>
      ))}
    </div>
  )
}

// Rounded-top column (rounded bottom when negative), square at the baseline.
function columnPath(x, w, y0, y1) {
  const h = Math.abs(y1 - y0)
  const r = Math.min(4, w / 2, h)
  if (y1 <= y0) {
    return `M${x},${y0} V${y1 + r} Q${x},${y1} ${x + r},${y1} H${x + w - r} Q${x + w},${y1} ${x + w},${y1 + r} V${y0} Z`
  }
  return `M${x},${y0} V${y1 - r} Q${x},${y1} ${x + r},${y1} H${x + w - r} Q${x + w},${y1} ${x + w},${y1 - r} V${y0} Z`
}

function IncomeExpenseChart({ points }) {
  const [ref, width] = useWidth()
  const [hover, setHover] = useState(null)
  const plotW = width - MARGIN.left - MARGIN.right
  const plotH = HEIGHT - MARGIN.top - MARGIN.bottom
  const values = points.flatMap((p) => [p.income, p.expenses])
  const ticks = niceTicks(Math.min(0, ...values), Math.max(0, ...values))
  const [lo, hi] = [ticks[0], ticks[ticks.length - 1]]
  const y = (v) => MARGIN.top + plotH - ((v - lo) / (hi - lo)) * plotH
  const band = plotW / points.length
  const barW = Math.max(3, Math.min(24, (band * 0.7 - 2) / 2))
  const every = labelEvery(points.length, plotW)

  return (
    <div className="chart" ref={ref}>
      <svg width={width} height={HEIGHT} viewBox={`0 0 ${width} ${HEIGHT}`} role="img" aria-label="Income and expenses by month">
        <Axis ticks={ticks} y={y} plotW={plotW} />
        {points.map((p, i) => {
          const cx = MARGIN.left + band * (i + 0.5)
          return (
            <g key={p.month}>
              {hover === i && (
                <rect x={cx - band / 2} y={MARGIN.top} width={band} height={plotH} className="chart-hover-band" />
              )}
              {COLUMNS.map((s, j) => {
                const x = cx - barW - 1 + j * (barW + 2)
                return p[s.key] === 0 ? null : (
                  <path key={s.key} d={columnPath(x, barW, y(0), y(p[s.key]))} fill={s.color} />
                )
              })}
              {i % every === 0 && (
                <text x={cx} y={HEIGHT - 8} textAnchor="middle" className="chart-tick">
                  {monthLabel(p.month)}
                  {(i === 0 || p.month.endsWith('-01')) && ` ${p.month.slice(2, 4)}`}
                </text>
              )}
              <rect
                x={cx - band / 2}
                y={MARGIN.top}
                width={band}
                height={plotH}
                fill="transparent"
                tabIndex={0}
                aria-label={`${monthLong(p.month)}: income ${formatCents(p.income)}, expenses ${formatCents(p.expenses)}`}
                onPointerEnter={() => setHover(i)}
                onPointerLeave={() => setHover(null)}
                onFocus={() => setHover(i)}
                onBlur={() => setHover(null)}
              />
            </g>
          )
        })}
      </svg>
      {hover !== null && (
        <Tooltip
          x={MARGIN.left + band * (hover + 0.5)}
          plotW={plotW}
          title={monthLong(points[hover].month)}
          rows={[
            { label: 'Income', value: points[hover].income, color: COLUMNS[0].color },
            { label: 'Expenses', value: points[hover].expenses, color: COLUMNS[1].color },
            { label: 'Net', value: points[hover].income - points[hover].expenses },
          ]}
        />
      )}
    </div>
  )
}

function NetWorthChart({ points }) {
  const [ref, width] = useWidth()
  const [hover, setHover] = useState(null)
  const plotW = width - MARGIN.left - MARGIN.right
  const plotH = HEIGHT - MARGIN.top - MARGIN.bottom
  const values = points.map((p) => p.net_worth)
  const ticks = niceTicks(Math.min(...values), Math.max(...values))
  const [lo, hi] = [ticks[0], ticks[ticks.length - 1]]
  const y = (v) => MARGIN.top + plotH - ((v - lo) / (hi - lo)) * plotH
  const step = points.length > 1 ? plotW / (points.length - 1) : 0
  const x = (i) => MARGIN.left + (points.length > 1 ? step * i : plotW / 2)
  const line = points.map((p, i) => `${i ? 'L' : 'M'}${x(i)},${y(p.net_worth)}`).join(' ')
  const base = y(Math.max(lo, Math.min(0, hi)))
  const area = `${line} L${x(points.length - 1)},${base} L${x(0)},${base} Z`
  const every = labelEvery(points.length, plotW)
  const lastI = points.length - 1

  const onMove = (e) => {
    const box = e.currentTarget.getBoundingClientRect()
    const px = e.clientX - box.left - MARGIN.left
    setHover(Math.max(0, Math.min(lastI, Math.round(step ? px / step : 0))))
  }

  return (
    <div className="chart" ref={ref}>
      <svg
        width={width}
        height={HEIGHT}
        viewBox={`0 0 ${width} ${HEIGHT}`}
        role="img"
        aria-label="Net worth at the end of each month"
        onPointerMove={onMove}
        onPointerLeave={() => setHover(null)}
      >
        <Axis ticks={ticks} y={y} plotW={plotW} />
        <path d={area} className="chart-area" />
        <path d={line} className="chart-line" />
        {points.map(
          (p, i) =>
            i % every === 0 && (
              <text key={p.month} x={x(i)} y={HEIGHT - 8} textAnchor="middle" className="chart-tick">
                {monthLabel(p.month)}
                {(i === 0 || p.month.endsWith('-01')) && ` ${p.month.slice(2, 4)}`}
              </text>
            ),
        )}
        {hover !== null && (
          <line x1={x(hover)} x2={x(hover)} y1={MARGIN.top} y2={MARGIN.top + plotH} className="chart-crosshair" />
        )}
        <circle
          cx={x(hover ?? lastI)}
          cy={y(points[hover ?? lastI].net_worth)}
          r={4}
          className="chart-dot"
        />
        <rect x={0} y={0} width={width} height={HEIGHT} fill="transparent" />
      </svg>
      {hover !== null && (
        <Tooltip
          x={x(hover)}
          plotW={plotW}
          title={`End of ${monthLong(points[hover].month)}`}
          rows={[{ label: 'Net worth', value: points[hover].net_worth, color: 'var(--series-1)' }]}
        />
      )}
    </div>
  )
}

export default function Trends() {
  const [months, setMonths] = useState(12)
  const { data: points, error } = useGet(`/api/reports/trends?months=${months}`)

  return (
    <div className="card trends">
      <div className="card-head">
        <h2>Trends</h2>
        <PrintButton report="Trends" />
      </div>
      <div className="periods">
        {RANGES.map((n) => (
          <button key={n} type="button" className={n === months ? '' : 'secondary'} onClick={() => setMonths(n)}>
            {n} months
          </button>
        ))}
      </div>
      {error && <p className="error">{error}</p>}
      {points && (
        <div className={error ? 'stale' : ''}>
          <div className="chart-head">
            <h3>Income and expenses by month</h3>
            <ul className="chart-legend">
              {COLUMNS.map((s) => (
                <li key={s.key}>
                  <span className="swatch" style={{ background: s.color }} />
                  {s.label}
                </li>
              ))}
            </ul>
          </div>
          <IncomeExpenseChart points={points} />

          <div className="chart-head">
            <h3>Net worth at month end</h3>
          </div>
          <NetWorthChart points={points} />

          <details className="chart-table">
            <summary>Show as a table</summary>
            <table>
              <thead>
                <tr>
                  <th>Month</th>
                  <th className="num">Income</th>
                  <th className="num">Expenses</th>
                  <th className="num">Net</th>
                  <th className="num">Net worth</th>
                </tr>
              </thead>
              <tbody>
                {points.map((p) => (
                  <tr key={p.month}>
                    <td>{monthLong(p.month)}</td>
                    <td className="num">{formatCents(p.income)}</td>
                    <td className="num">{formatCents(p.expenses)}</td>
                    <td className={`num ${p.income - p.expenses < 0 ? 'negative' : ''}`}>
                      {formatCents(p.income - p.expenses)}
                    </td>
                    <td className={`num ${p.net_worth < 0 ? 'negative' : ''}`}>{formatCents(p.net_worth)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </details>
          <p className="muted small-note">
            Transfers, opening balances and transactions hidden from reports aren't counted as income or expenses; net
            worth includes everything.
          </p>
        </div>
      )}
    </div>
  )
}

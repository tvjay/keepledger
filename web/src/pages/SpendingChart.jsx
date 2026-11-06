// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Spending by category as a donut, on the Overview. Plain SVG.
//
// The period's five biggest top-level expense categories get their own
// slices, largest first, in the chart colors --cat-1..5 (validated in this
// ring order for both themes); the rest share a gray "Other". Colors go by
// rank within the period, so they can change between periods: the legend
// beside the ring names every slice with its amount and share, so nothing
// is read from color alone.
import { useMemo, useState } from 'react'
import { formatCents } from '../money.js'

const SLOTS = 5
const SIZE = 200
const R_OUTER = 96
const R_INNER = 60
const OTHER = 'Other'

// topLevel totals expense rows ("Auto:Fuel" counts toward "Auto").
function topLevel(rows) {
  const totals = new Map()
  for (const r of rows) {
    if (r.kind === 'income') continue
    const name = r.name.split(':')[0]
    totals.set(name, (totals.get(name) ?? 0) + r.amount)
  }
  return totals
}

// arc is the SVG path of a donut segment between two angles (radians,
// clockwise from 12 o'clock).
function arc(a0, a1) {
  const pt = (r, a) => [SIZE / 2 + r * Math.sin(a), SIZE / 2 - r * Math.cos(a)]
  const large = a1 - a0 > Math.PI ? 1 : 0
  const [x0, y0] = pt(R_OUTER, a0)
  const [x1, y1] = pt(R_OUTER, a1)
  const [x2, y2] = pt(R_INNER, a1)
  const [x3, y3] = pt(R_INNER, a0)
  return `M${x0},${y0} A${R_OUTER},${R_OUTER} 0 ${large} 1 ${x1},${y1} L${x2},${y2} A${R_INNER},${R_INNER} 0 ${large} 0 ${x3},${y3} Z`
}

const percent = (part, whole) => `${Math.round((part / whole) * 100)}%`

export default function SpendingChart({ rows }) {
  const [active, setActive] = useState(null)

  // The five biggest, largest first, then the rest as Other (or by name in
  // gray when only one is left over).
  const slices = useMemo(() => {
    const ranked = [...topLevel(rows)]
      .filter(([, amount]) => amount > 0) // refunds outweighed spending: nothing to draw
      .sort((a, b) => b[1] - a[1])
    const out = ranked.slice(0, SLOTS).map(([name, amount], i) => ({ name, amount, slot: i + 1 }))
    const rest = ranked.slice(SLOTS)
    if (rest.length === 1) {
      out.push({ name: rest[0][0], amount: rest[0][1], slot: 0 })
    } else if (rest.length > 1) {
      out.push({ name: OTHER, amount: rest.reduce((s, [, a]) => s + a, 0), slot: 0, count: rest.length })
    }
    return out
  }, [rows])

  const total = slices.reduce((s, x) => s + x.amount, 0)
  if (total <= 0) {
    return <p className="muted spending-empty">No spending in this period.</p>
  }

  let angle = 0
  const segments = slices.map((s) => {
    const a0 = angle
    angle += (s.amount / total) * 2 * Math.PI
    return { ...s, a0, a1: angle }
  })
  const shown = segments.find((s) => s.name === active)
  const color = (s) => (s.slot ? `var(--cat-${s.slot})` : 'var(--cat-other)')
  const otherLabel = (s) => (s.count === 1 ? '1 other category' : `${s.count} other categories`)

  return (
    <div className="spending">
      <div className="spending-chart">
        <svg
          viewBox={`0 0 ${SIZE} ${SIZE}`}
          role="img"
          aria-label={`Spending by category: ${slices.map((s) => `${s.name} ${percent(s.amount, total)}`).join(', ')}`}
        >
          {segments.length === 1 ? (
            <circle
              cx={SIZE / 2}
              cy={SIZE / 2}
              r={(R_OUTER + R_INNER) / 2}
              fill="none"
              stroke={color(segments[0])}
              strokeWidth={R_OUTER - R_INNER}
              onMouseEnter={() => setActive(segments[0].name)}
              onMouseLeave={() => setActive(null)}
            />
          ) : (
            segments.map((s) => (
              <path
                key={s.name}
                d={arc(s.a0, s.a1)}
                fill={color(s)}
                className={active && active !== s.name ? 'dim' : ''}
                onMouseEnter={() => setActive(s.name)}
                onMouseLeave={() => setActive(null)}
              />
            ))
          )}
        </svg>
        {/* The hole shows the total, or the hovered slice. */}
        <div className="spending-center" aria-hidden="true">
          <span className="spending-center-label">{shown ? shown.name : 'Spent'}</span>
          <span className="spending-center-value">{formatCents(shown ? shown.amount : total)}</span>
          {shown && <span className="spending-center-share">{percent(shown.amount, total)}</span>}
        </div>
      </div>
      <ul className="spending-legend">
        {segments.map((s) => (
          <li
            key={s.name}
            tabIndex={0}
            className={active === s.name ? 'active' : ''}
            onMouseEnter={() => setActive(s.name)}
            onMouseLeave={() => setActive(null)}
            onFocus={() => setActive(s.name)}
            onBlur={() => setActive(null)}
          >
            <span className="swatch" style={{ background: color(s) }} aria-hidden="true" />
            <span className="spending-name">
              {s.name}
              {s.count > 0 && <span className="muted"> ({otherLabel(s)})</span>}
            </span>
            <span className="num">{formatCents(s.amount)}</span>
            <span className="num muted spending-share">{percent(s.amount, total)}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}

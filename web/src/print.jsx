// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Printing a report: the browser's print dialog prints, or saves as PDF.
// The print styles in App.css show only the report.
import { today } from './money.js'

// PrintButton opens the print dialog for the report named report (e.g.
// "Taxes"), which also names the saved PDF.
export function PrintButton({ report }) {
  const print = () => {
    const title = document.title
    document.title = `keepledger ${report} report ${today()}`
    const restore = () => {
      document.title = title
      window.removeEventListener('afterprint', restore)
    }
    window.addEventListener('afterprint', restore)
    window.print()
  }
  return (
    <button type="button" className="secondary" onClick={print}>
      Print or save as PDF
    </button>
  )
}

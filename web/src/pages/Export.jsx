// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Download the books as files other programs can read.
export default function Export() {
  return (
    <div className="card">
      <h2>Export everything</h2>
      <p className="muted">
        All accounts, categories and transactions, with account and category names rather than numbers, so the files can
        be read without keepledger. Invoices, attachments and settings aren't included: use a backup for a full copy.
      </p>
      <p>
        <a className="button" href="/api/export?format=csv" download>
          Download CSV
        </a>{' '}
        <span className="muted">One line per part of each transaction, for a spreadsheet.</span>
      </p>
      <p>
        <a className="button secondary" href="/api/export?format=json" download>
          Download JSON
        </a>{' '}
        <span className="muted">Accounts, categories and transactions with their parts together.</span>
      </p>
      <p className="muted">
        To get one account's register, open it and choose Download CSV.
      </p>
    </div>
  )
}

// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Import a Quicken QIF export: choose a file (or one per account), review a preview (a full
// import that the server rolls back), then import it for real. Past
// imports can be undone.
import { useCallback, useEffect, useState } from 'react'
import { get, post } from '../api.js'
import { accountTypeLabel, formatCents } from '../money.js'
import { formatTimestamp } from '../time.js'

function toBase64(buffer) {
  const bytes = new Uint8Array(buffer)
  let binary = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return window.btoa(binary)
}

function checkLabel(a) {
  if (a.investment) return ['muted', 'Investments: not checked yet']
  if (a.placeholder) return ['muted', 'Not in file (named by transfers)']
  if (a.not_exported) return ['bad', 'Not exported: only transfers']
  if (a.verified) return ['ok', '✓ Matches file']
  return ['bad', 'Differs from file']
}

// listNames(["A", "B", "C"]) -> "A, B and C".
function listNames(names) {
  return names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`
}

function Result({ res }) {
  const skipped = [
    [res.investment_records_skipped, 'investment transactions (until investments are supported)'],
    [res.securities_skipped, 'securities'],
    [res.prices_skipped, 'security prices'],
    [res.memorized_skipped, 'memorized payees'],
    [res.unused_categories_skipped, 'unused categories'],
  ].filter(([n]) => n > 0)
  const notExported = res.accounts.filter((a) => a.not_exported).map((a) => a.name)

  return (
    <>
      {notExported.length > 0 && (
        <div className="error">
          <p>
            <strong>
              There are no transactions for {listNames(notExported)}. Their balances below come only from transfers with
              other accounts, so they are wrong.
            </strong>{' '}
            Quicken exported one account instead of all of them.
          </p>
          <p>
            In Quicken, choose <strong>File → Export → QIF File</strong> and set <strong>Quicken Account to Export From</strong>{' '}
            to <strong>&lt;All Accounts&gt;</strong>. If that choice isn't there, export each account to its own file, and
            select all the files together here. Cover your whole history and include the account list and category list.
            (Use Settings → Preferences → Reset first if you already imported these transactions.)
          </p>
        </div>
      )}
      <dl className="totals plain">
        <div>
          <dt>Transactions</dt>
          <dd>{res.transactions.toLocaleString()}</dd>
        </div>
        <div>
          <dt>Accounts</dt>
          <dd>{res.accounts.length}</dd>
        </div>
        <div>
          <dt>New categories</dt>
          <dd>{res.categories_created.length}</dd>
        </div>
      </dl>
      <p className="muted">
        {res.transfers_merged.toLocaleString()} transfers appear in both accounts in Quicken and{' '}
        {res.transfers_merged === 1 ? 'was' : 'were'} merged into single transfers. {res.opening_balances} opening{' '}
        {res.opening_balances === 1 ? 'balance' : 'balances'}.
      </p>

      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Account</th>
              <th>Type</th>
              <th className="num">In file</th>
              <th className="num">Imported</th>
              <th className="num">Balance after</th>
              <th>Check</th>
            </tr>
          </thead>
          <tbody>
            {res.accounts.map((a) => {
              const [cls, label] = checkLabel(a)
              return (
                <tr key={a.name}>
                  <td>
                    {a.name}
                    {!a.new && <span className="badge">existing</span>}
                  </td>
                  <td>{accountTypeLabel(a.type)}</td>
                  <td className="num">{a.placeholder ? '—' : formatCents(a.qif_total)}</td>
                  <td className="num">{formatCents(a.imported)}</td>
                  <td className={`num ${a.balance < 0 ? 'negative' : ''}`}>{formatCents(a.balance)}</td>
                  <td className={`check-${cls}`}>{label}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>

      {skipped.length > 0 && (
        <p className="hint">
          Not imported: {skipped.map(([n, what]) => `${n.toLocaleString()} ${what}`).join(', ')}.
        </p>
      )}
      {res.categories_created.length > 0 && (
        <details className="chart-table">
          <summary>New categories ({res.categories_created.length})</summary>
          <p className="muted">{res.categories_created.join(', ')}</p>
        </details>
      )}
      {res.warnings.length > 0 && (
        <details className="chart-table" open={res.warnings.length <= 5}>
          <summary>Warnings ({res.warnings.length})</summary>
          <ul className="warnings">
            {res.warnings.map((w, i) => (
              <li key={i}>{w}</li>
            ))}
          </ul>
        </details>
      )}
    </>
  )
}

export default function Import({ onChanged, embedded }) {
  const [files, setFiles] = useState(null) // [{ name, base64 }], imported together
  const [skipUnused, setSkipUnused] = useState(false)
  const [preview, setPreview] = useState(null)
  const [done, setDone] = useState(null)
  const [batches, setBatches] = useState([])
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)

  const loadBatches = useCallback(() => {
    get('/api/imports')
      .then(setBatches)
      .catch((err) => setError(err.message))
  }, [])
  useEffect(loadBatches, [loadBatches])

  const send = (fs, dryRun, skip = skipUnused) =>
    post('/api/import/qif', {
      files: fs.map((f) => ({ filename: f.name, content_base64: f.base64 })),
      dry_run: dryRun,
      skip_unused_categories: skip,
    })

  const showPreview = async (fs, skip) => {
    setPreview(null)
    setDone(null)
    setError(null)
    setBusy(true)
    try {
      setPreview(await send(fs, true, skip))
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  // Several files are imported together (Quicken editions that export one
  // account per file), so a transfer between them is recognized once.
  const choose = async (e) => {
    const picked = [...(e.target.files ?? [])]
    e.target.value = ''
    if (picked.length === 0) return
    const fs = await Promise.all(picked.map(async (p) => ({ name: p.name, base64: toBase64(await p.arrayBuffer()) })))
    setFiles(fs)
    showPreview(fs, skipUnused)
  }

  // Changing the option redoes the preview, so it always matches.
  const toggleSkip = (e) => {
    setSkipUnused(e.target.checked)
    if (files) showPreview(files, e.target.checked)
  }

  const doImport = async () => {
    setBusy(true)
    setError(null)
    try {
      setDone(await send(files, false))
      setPreview(null)
      setFiles(null)
      loadBatches()
      onChanged()
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  const undo = (b) => {
    if (
      !window.confirm(
        `Undo import ${b.id} (${b.filename})? This deletes every transaction it created, including any you edited since, and its accounts and categories if nothing else uses them.`,
      )
    ) {
      return
    }
    setBusy(true)
    post(`/api/imports/${b.id}/undo`)
      .then(() => {
        setDone(null)
        loadBatches()
        onChanged()
      })
      .catch((err) => setError(err.message))
      .finally(() => setBusy(false))
  }

  return (
    <section>
      {!embedded && <h1>Import</h1>}

      <div className="card">
        <h2>Quicken (QIF)</h2>
        <p className="muted">
          In Quicken for Windows: <strong>File → Export → QIF File</strong>, choose <strong>&lt;All Accounts&gt;</strong>,
          cover your whole history, and include the account list and the category list. If your Quicken only offers one
          account at a time, export each account to its own file and <strong>select all the files together</strong>{' '}
          below. You'll see a preview before anything changes, and an import can be undone.
        </p>
        <label className="check">
          <input type="checkbox" checked={skipUnused} onChange={toggleSkip} disabled={busy} />
          Skip categories that no transaction uses
        </label>
        <p className="muted small-note">
          Quicken exports its whole category list, including old categories you no longer use. With this on, only the
          categories your transactions use are created (with their parent categories).
        </p>
        <label className="file-pick">
          <input type="file" accept=".qif,.QIF,text/plain" multiple onChange={choose} disabled={busy} />
        </label>
        {busy && <p className="muted">Working…</p>}
        {error && <p className="error">{error}</p>}
      </div>

      {preview && (
        <div className="card">
          <h2>Preview: {files && listNames(files.map((f) => f.name))}</h2>
          <p className="hint">Nothing has been imported yet. Check the accounts below, then import.</p>
          <Result res={preview} />
          <div className="actions">
            <button onClick={doImport} disabled={busy}>
              Import {preview.transactions.toLocaleString()} transactions
            </button>
            <button
              className="secondary"
              onClick={() => {
                setPreview(null)
                setFiles(null)
              }}
              disabled={busy}
            >
              Cancel
            </button>
          </div>
        </div>
      )}

      {done && (
        <div className="card">
          <h2>Imported {done.filename}</h2>
          <Result res={done} />
        </div>
      )}

      <h2>Past imports</h2>
      {batches.length === 0 ? (
        <p className="muted">None yet.</p>
      ) : (
        <table>
          <thead>
            <tr>
              <th>#</th>
              <th>When</th>
              <th>By</th>
              <th>File</th>
              <th className="num">Transactions</th>
              <th>Status</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {batches.map((b) => (
              <tr key={b.id}>
                <td>{b.id}</td>
                <td className="nowrap">{formatTimestamp(b.at)}</td>
                <td>{b.username}</td>
                <td>{b.filename}</td>
                <td className="num">{(b.summary?.transactions ?? 0).toLocaleString()}</td>
                <td>{b.undone_at ? <span className="muted">undone</span> : 'active'}</td>
                <td className="actions-cell">
                  {!b.undone_at && (
                    <button className="link danger" onClick={() => undo(b)} disabled={busy}>
                      Undo
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  )
}

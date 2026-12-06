// SPDX-License-Identifier: AGPL-3.0-or-later
import { useCallback, useEffect, useState } from 'react'
import { get, post, UNAUTHORIZED_EVENT, useGet } from './api.js'
import { ACCOUNT_GROUPS, formatCents } from './money.js'
import { navigate } from './nav.js'
import { formatTimestamp, setDisplayTimeZone } from './time.js'
import { Login, Setup } from './pages/Login.jsx'
import Bank from './pages/Bank.jsx'
import Register from './pages/Register.jsx'
import Reconcile from './pages/Reconcile.jsx'
import AccountForm from './pages/AccountForm.jsx'
import Invoices, { OpenInvoicesNote } from './pages/Invoices.jsx'
import Reports, { IncomeExpense } from './pages/Reports.jsx'
import Settings from './pages/Settings.jsx'
import './App.css'

// Routes live in the URL hash: #/account/3, #/invoices, ...
function useHashRoute() {
  const read = () => window.location.hash.replace(/^#\/?/, '').split('/').filter(Boolean)
  const [route, setRoute] = useState(read)
  useEffect(() => {
    const onChange = () => setRoute(read())
    window.addEventListener('hashchange', onChange)
    return () => window.removeEventListener('hashchange', onChange)
  }, [])
  return route
}

export default function App() {
  const [session, setSession] = useState(undefined) // undefined while loading
  const [error, setError] = useState(null)

  const loadSession = useCallback(() => {
    get('/api/session')
      .then((s) => {
        setSession(s)
        setError(null)
      })
      .catch((err) => setError(err.message))
  }, [])

  useEffect(() => {
    loadSession()
    const onUnauthorized = () => setSession((s) => (s ? { ...s, user: null } : s))
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
  }, [loadSession])

  let body
  if (error) body = <p className="error center">Server unavailable: {error}</p>
  else if (session === undefined) body = <p className="muted center">Loading…</p>
  else if (session.setup_required) body = <Setup onDone={setSession} />
  else if (!session.user) body = <Login onLogin={setSession} />
  else
    body = (
      <Shell
        user={session.user}
        onUserChanged={(user) => setSession({ ...session, user })}
        onLogout={() => setSession({ ...session, user: null })}
      />
    )

  // The source code offer the AGPL requires (section 13) is the version
  // link at the foot of the sidebar.
  return <div className="app">{body}</div>
}

function Shell({ user, onUserChanged, onLogout }) {
  const route = useHashRoute()
  const isAdmin = user.role === 'admin'
  setDisplayTimeZone(user.time_zone)
  const [accounts, setAccounts] = useState([])
  const [categories, setCategories] = useState([])
  const [loadError, setLoadError] = useState(null)

  const reload = useCallback(() => {
    Promise.all([get('/api/accounts'), get('/api/categories')])
      .then(([a, c]) => {
        setAccounts(a)
        setCategories(c)
        setLoadError(null)
      })
      .catch((err) => setLoadError(err.message))
  }, [])
  useEffect(reload, [reload])

  const logout = () => post('/api/logout').finally(onLogout)

  const [page, arg, sub] = route
  let main
  if (page === 'account' && arg === 'new' && isAdmin) {
    main = (
      <AccountForm
        onSaved={(a) => {
          reload()
          navigate(`account/${a.id}`)
        }}
        onCancel={() => window.history.back()}
      />
    )
  } else if (page === 'account' && arg && sub === 'reconcile') {
    main = <Reconcile key={arg} accountId={Number(arg)} isAdmin={isAdmin} onChanged={reload} />
  } else if (page === 'account' && arg) {
    main = (
      <Register
        key={arg}
        accountId={Number(arg)}
        accounts={accounts}
        categories={categories}
        isAdmin={isAdmin}
        onChanged={reload}
      />
    )
  } else if (page === 'bank') {
    main = <Bank accounts={accounts} categories={categories} isAdmin={isAdmin} onChanged={reload} />
  } else if (page === 'invoices' && !user.hide_invoices) {
    main = <Invoices accounts={accounts} categories={categories} isAdmin={isAdmin} onChanged={reload} />
  } else if (page === 'reports') {
    main = <Reports tab={arg} />
  } else if (['settings', 'users', 'account', 'password', 'audit', 'import', 'categories'].includes(page)) {
    // Old addresses (#/users, #/account, #/audit, #/import, #/categories) open the matching Settings tab.
    const tab = page === 'settings' ? arg : page === 'password' ? 'account' : page
    main = (
      <Settings tab={tab} user={user} accounts={accounts} categories={categories} onUserChanged={onUserChanged} onChanged={reload} />
    )
  } else {
    main = <Overview accounts={accounts} isAdmin={isAdmin} showInvoices={!user.hide_invoices} />
  }

  return (
    <div className="shell">
      <header>
        <a className="brand" href="#/">
          <span className="brand-mark" aria-hidden="true">
            $
          </span>
          keepledger
        </a>
        <nav>
          {[
            ['', 'Overview'],
            ['bank', 'Bank'],
            ['invoices', 'Invoices'],
            ['reports', 'Reports'],
            ['settings', 'Settings'],
          ]
            .filter(([path]) => path !== 'invoices' || !user.hide_invoices)
            .map(([path, label]) => (
            <a key={path} href={`#/${path}`} className={(page ?? '') === path ? 'active' : ''}>
              {label}
            </a>
          ))}
        </nav>
        <div className="who">
          <a className="user-chip" href="#/settings/account" title="Your account: username and password">
            <span className="avatar" aria-hidden="true">
              {user.username.slice(0, 1).toUpperCase()}
            </span>
            {user.username}
          </a>
          {!isAdmin && <span className="badge">read-only</span>}
          <button className="ghost" onClick={logout}>
            Log out
          </button>
        </div>
      </header>
      <div className="body">
        <Sidebar accounts={accounts} current={page === 'account' ? Number(arg) : null} isAdmin={isAdmin} />
        <main>
          {loadError && <p className="error">{loadError}</p>}
          {main}
        </main>
      </div>
    </div>
  )
}

function Sidebar({ accounts, current, isAdmin }) {
  const [showClosed, setShowClosed] = useState(false)
  const open = accounts.filter((a) => !a.closed)
  const closed = accounts.filter((a) => a.closed)
  const netWorth = accounts.reduce((sum, a) => sum + a.balance, 0)

  const item = (a) => (
    <li key={a.id} className={a.id === current ? 'current' : ''}>
      <a href={`#/account/${a.id}`}>
        <span>{a.name}</span>
        <span className={a.balance < 0 ? 'amount negative' : 'amount'}>{formatCents(a.balance)}</span>
      </a>
    </li>
  )

  return (
    <aside>
      {ACCOUNT_GROUPS.map(([label, types]) => {
        const list = open.filter((a) => types.includes(a.type))
        if (list.length === 0) return null
        return (
          <section key={label}>
            <h3>{label}</h3>
            <ul>{list.map(item)}</ul>
          </section>
        )
      })}
      {accounts.length === 0 && <p className="muted">No accounts yet.</p>}
      <p className="networth">
        <span>Net worth</span>
        <span className={netWorth < 0 ? 'amount negative' : 'amount'}>{formatCents(netWorth)}</span>
      </p>
      {closed.length > 0 && (
        <section>
          <button className="link" onClick={() => setShowClosed(!showClosed)}>
            {showClosed ? 'Hide' : 'Show'} closed accounts ({closed.length})
          </button>
          {showClosed && <ul className="closed">{closed.map(item)}</ul>}
        </section>
      )}
      {isAdmin && (
        <p>
          <a className="button" href="#/account/new">
            Add account
          </a>
        </p>
      )}
      <Version />
    </aside>
  )
}

// Version is the running version, linking to its source code: the offer
// the AGPL requires for software used over a network.
function Version() {
  const { data: info } = useGet('/api/version')
  if (!info) return null
  const built = info.build_time ? `Built ${formatTimestamp(info.build_time)}. ` : ''
  return (
    <p className="version">
      <a href={info.source} title={`${built}${info.license}. Opens the source code of this version.`}>
        keepledger {info.version}
      </a>
    </p>
  )
}

// The home page: income vs. expenses, with a pointer for a new install.
function Overview({ accounts, isAdmin, showInvoices }) {
  return (
    <section>
      {accounts.length === 0 && (
        <p className="hint">
          {isAdmin ? (
            <>
              No accounts yet. <a href="#/account/new">Add an account</a> and set up your{' '}
              <a href="#/settings/categories">categories</a> to get started.
            </>
          ) : (
            'No accounts have been set up yet.'
          )}
        </p>
      )}
      {showInvoices && <OpenInvoicesNote />}
      <IncomeExpense title="Income vs. expenses" initialPeriod="This month" showSpending />
    </section>
  )
}

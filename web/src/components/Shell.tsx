import { useEffect, useState, useCallback, Suspense } from 'react'
import { Outlet, NavLink, useNavigate, useLocation } from 'react-router-dom'
import ErrorBoundary from './ErrorBoundary'
import { RowsSkeleton } from './Skeleton'
import { labelFor } from '../lib/navLabels'
import { IS_LOCAL_RUNTIME, checkAdminAccess } from '../api'
import { useConnectAccess, useLiveConnections } from '../hooks/useConnectAccess'
import { clearThread } from '../lib/threadStore'

const MODE = window.__SANDBOXD__?.mode ?? 'user'
const IS_ADMIN = MODE === 'admin'

function getInitialTheme(): boolean {
  try {
    return localStorage.getItem('sandboxd-theme') !== 'light'
  } catch {
    return true
  }
}

export default function Shell() {
  const [dark, setDark] = useState(getInitialTheme)
  const [mobileNav, setMobileNav] = useState(false)
  const [topSlot, setTopSlot] = useState<HTMLDivElement | null>(null)
  const navigate = useNavigate()
  const loc = useLocation()
  // The console is served in user mode; an operator key still gets the admin pages.
  const [operator, setOperator] = useState(false)
  useEffect(() => {
    if (IS_ADMIN) return
    let alive = true
    void checkAdminAccess().then(r => { if (alive) setOperator(r === 'ok') })
    return () => { alive = false }
  }, [])

  useEffect(() => {
    document.body.classList.toggle('dark', dark)
    try { localStorage.setItem('sandboxd-theme', dark ? 'dark' : 'light') } catch {}
  }, [dark])

  const toggleTheme = useCallback(() => setDark(d => !d), [])

  return (
    <div className={`app${mobileNav ? ' nav-open' : ''}`}>
      {mobileNav && <div className="side-backdrop" onClick={() => setMobileNav(false)} />}
      <aside
        className={`side${mobileNav ? ' open' : ''}`}
        onClick={e => { if ((e.target as HTMLElement).closest('a')) setMobileNav(false) }}
      >
        <div className="ws">
          <div className="mark" />
          <div className="nm">
            {IS_ADMIN ? 'pilldrops admin' : 'pilldrops'}
            <span className="beta">Beta</span>
            <small>{IS_ADMIN ? 'control plane · cluster' : 'self-hosted sandboxes'}</small>
          </div>
        </div>

        <button
          className="btn primary side-new"
          onClick={() => { clearThread(); navigate(IS_ADMIN ? '/add-node' : '/deploy') }}
        >
          {IS_ADMIN ? '＋ Add node' : '＋ New sandbox'}
        </button>

        {IS_ADMIN ? <AdminNav /> : (
          <>
            <UserNav />
            {operator && <AdminNav />}
          </>
        )}

        <div className="foot">
          <div className="rt" title="Where your sandboxes run">
            <span className="d" />
            runtime · {window.__SANDBOXD__?.runtime ?? 'process'} · v1.0
          </div>
          <div className="side-acct">
            <button type="button" onClick={toggleTheme} title="Toggle theme" aria-label="Toggle dark mode">
              ◐ Theme
            </button>
            <form method="post" action="/dashboard/logout">
              <button type="submit">Sign out</button>
            </form>
          </div>
        </div>
      </aside>

      <main className="main">
        <div className="top">
          <div className="top-left">
            <button className="hamburger" onClick={() => setMobileNav(true)} aria-label="Open navigation menu">
              <svg viewBox="0 0 24 24"><path d="M4 7h16M4 12h16M4 17h16" /></svg>
            </button>
            <Breadcrumb />
          </div>
          <div className="top-slot" ref={setTopSlot} />
        </div>
        <ErrorBoundary resetKey={loc.pathname}>
          <Suspense fallback={<div className="wrap"><RowsSkeleton rows={6} /></div>}>
            <Outlet context={topSlot} />
          </Suspense>
        </ErrorBoundary>
      </main>
    </div>
  )
}

function UserNav() {
  const connect = useConnectAccess()
  const live = useLiveConnections(connect)
  return (
    <>
      <nav className="nav">
        <NavLink to="/sandboxes" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="3" width="7" height="7" rx="1.5" />
            <rect x="3" y="14" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
          </svg>
          Sandboxes
        </NavLink>
        <NavLink to="/vault" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <rect x="4" y="10" width="16" height="10" rx="2" />
            <path d="M8 10V7a4 4 0 0 1 8 0v3M12 14v3" />
          </svg>
          Vault
        </NavLink>
        <NavLink to="/volumes" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <ellipse cx="12" cy="6" rx="8" ry="3" />
            <path d="M4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3" />
          </svg>
          Volumes
        </NavLink>
        {!IS_LOCAL_RUNTIME && (
          <NavLink to="/domains" className={({ isActive }) => isActive ? 'on' : ''}>
            <svg viewBox="0 0 24 24">
              <circle cx="12" cy="12" r="9" />
              <path d="M3 12h18M12 3c3 3.5 3 14 0 18M12 3c-3 3.5-3 14 0 18" />
            </svg>
            Domains
          </NavLink>
        )}
        {!IS_LOCAL_RUNTIME && (connect?.privateAccess || connect?.shareLinks) && (
          <NavLink to="/connectors" className={({ isActive }) => isActive ? 'on' : ''}>
            <svg viewBox="0 0 24 24">
              <path d="M9 3v5M15 3v5M6 8h12v3a6 6 0 0 1-12 0V8zM12 17v4" />
            </svg>
            Connectors
            {live > 0 && <span className="pill run nav-live" aria-label={`${live} connected`}><span className="pd" />{live}</span>}
          </NavLink>
        )}
        <NavLink to="/webhooks" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <circle cx="6" cy="17" r="2.5" />
            <circle cx="18" cy="17" r="2.5" />
            <circle cx="12" cy="6" r="2.5" />
            <path d="M10.7 8.2 7.2 14.8M13.3 8.2l3.5 6.6M8.5 17h7" />
          </svg>
          Webhooks
        </NavLink>
        <NavLink to="/usage" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M4 19V9M10 19V4M16 19v-7M22 19H2" />
          </svg>
          Usage
        </NavLink>
      </nav>

      <div className="sect">Account</div>

      <nav className="nav">
        <NavLink to="/templates" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <rect x="3" y="4" width="18" height="16" rx="2" />
            <path d="M3 9h18M8 9v11" />
          </svg>
          Templates
        </NavLink>
        <NavLink to="/keys" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <circle cx="8" cy="9" r="4" />
            <path d="M12 12l8 8m-3 0h3v-3" />
          </svg>
          API Keys
        </NavLink>
        <NavLink to="/docs" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M4 5h16v14H4zM8 9h8M8 13h5" />
          </svg>
          Docs
        </NavLink>
      </nav>
    </>
  )
}

function AdminNav() {
  return (
    <>
      <div className="sect">Analytics</div>
      <nav className="nav">
        <NavLink to="/overview" end className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M4 19V9M10 19V4M16 19v-7M22 19H2" />
          </svg>
          Overview
        </NavLink>
        <NavLink to="/sessions" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M12 8v5l3 2M3 12a9 9 0 1 0 3-6.7L3 8" />
          </svg>
          Sessions
        </NavLink>
        <NavLink to="/errors" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M12 3l10 18H2L12 3z" />
            <path d="M12 10v4M12 18h.01" />
          </svg>
          Errors
        </NavLink>
        <NavLink to="/feedback" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
          </svg>
          Feedback
        </NavLink>
        <NavLink to="/waitlist" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M4 4h16v16H4z" />
            <path d="M4 6l8 7 8-7" />
          </svg>
          Waitlist
        </NavLink>
        <NavLink to="/users" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <circle cx="9" cy="8" r="3.5" />
            <path d="M2 20c0-4 3.1-7 7-7h4c3.9 0 7 3 7 7" />
            <path d="M17 6v6M14 9h6" />
          </svg>
          Users
        </NavLink>
      </nav>

      <div className="sect">Fleet</div>
      <nav className="nav">
        <NavLink to="/fleet" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <rect x="3" y="4" width="18" height="5" rx="1.5" />
            <rect x="3" y="11" width="18" height="5" rx="1.5" />
            <circle cx="7" cy="6.5" r="1" />
            <circle cx="7" cy="13.5" r="1" />
          </svg>
          Fleet
        </NavLink>
        <NavLink to="/cluster-sandboxes" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="3" width="7" height="7" rx="1.5" />
            <rect x="3" y="14" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
          </svg>
          Cluster Sandboxes
        </NavLink>
        <NavLink to="/images" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <rect x="3" y="4" width="18" height="16" rx="2" />
            <circle cx="8.5" cy="9" r="1.8" />
            <path d="M21 16l-5-5-9 9" />
          </svg>
          Images
        </NavLink>
      </nav>

      <div className="sect">System</div>
      <nav className="nav">
        <NavLink to="/add-node" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <rect x="3" y="4" width="18" height="5" rx="1.5" />
            <path d="M12 13v6M9 16h6" />
          </svg>
          Add Node
        </NavLink>
        <NavLink to="/system" className={({ isActive }) => isActive ? 'on' : ''}>
          <svg viewBox="0 0 24 24">
            <path d="M4 19V9M10 19V4M16 19v-7M22 19H2" />
          </svg>
          System / Scale
        </NavLink>
      </nav>
    </>
  )
}

function Breadcrumb() {
  const location = useLocation()
  const parts = location.pathname.replace(/^\//, '').split('/')
  const first = parts[0] ?? ''

  // sandboxes/:id is the admin sandbox page, not the customer list.
  const label = labelFor(first, IS_ADMIN || (first === 'sandboxes' && !!parts[1]))
  const sub = ['sandbox', 'fn', 't', 'sandboxes', 'users'].includes(first) && parts[1] ? parts[1] : null

  return (
    <div className="bc">
      {IS_ADMIN ? 'pilldrops admin' : 'pilldrops'} <span className="sep">/</span> <b>{label}</b>
      {sub && (
        <>
          <span className="sep">/</span>
          <span className="bc-sub" title={sub}>{sub}</span>
        </>
      )}
    </div>
  )
}

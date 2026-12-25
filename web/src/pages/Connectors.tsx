import { useCallback, useEffect, useRef, useState } from 'react'
import {
  listConnectors, createConnector, revokeConnector, listConnectorKeys, createConnectorKey,
  revokeConnectorKey, listConnectorConnections, listTagGrants, grantTag, revokeTagGrant,
  listShares, stopShare, setShareExpiry,
} from '../api'
import type { Connector, ConnectorKey, GrantKind, PrivateConnection, ShareLink, TagGrant } from '../types'
import { useToast } from '../components/Toast'
import { useConfirm } from '../components/ConfirmModal'
import { errText } from '../lib/errText'
import { timeAgo } from '../lib/launchMemory'
import { formatCountdown } from '../lib/lifetime'
import { useOrgRole } from '../hooks/useOrgRole'
import { useConnectAccess } from '../hooks/useConnectAccess'
import { visibleInterval } from '../lib/visibleInterval'

const NAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

const tagReaches = (g: TagGrant) => {
  if (g.kind === 'target') return `${g.value}.private`
  return g.kind === 'dns' ? `*.${g.value}` : g.value
}

const targetText = (t: { name: string; port: number; host?: string }) =>
  t.host ? `${t.name}:${t.port} (${t.host})` : `${t.name}:${t.port}`

const bytes = (n: number) => {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(1)} MB`
}

const ago = (unixSecs: number) => timeAgo(unixSecs * 1000)

const EXPIRY_CHOICES = [
  { ttl: 0, label: 'Never expire' },
  { ttl: 3600, label: '1 hour from now' },
  { ttl: 8 * 3600, label: '8 hours from now' },
  { ttl: 24 * 3600, label: '1 day from now' },
  { ttl: 7 * 24 * 3600, label: '7 days from now' },
]

function useCopy() {
  const toast = useToast()
  return (text: string) => navigator.clipboard.writeText(text).then(() => toast.success('Copied'), () => toast.error('Copy failed'))
}

export default function Connectors() {
  const toast = useToast()
  const confirm = useConfirm()
  const copy = useCopy()
  const role = useOrgRole()
  const canChange = role === 'owner' || role === 'admin'
  const access = useConnectAccess()
  const [rows, setRows] = useState<Connector[]>([])
  const [shares, setShares] = useState<ShareLink[]>([])
  const [loading, setLoading] = useState(true)
  const [loadErr, setLoadErr] = useState('')
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [open, setOpen] = useState<{ id: string; tab: 'keys' | 'log' } | null>(null)

  const refresh = useCallback(async () => {
    if (!access) return
    try {
      const [c, s] = await Promise.all([
        access.privateAccess ? listConnectors() : [],
        access.shareLinks ? listShares() : [],
      ])
      setRows(c); setShares(s); setLoadErr('')
    } catch (e) { setLoadErr(errText(e)) } finally { setLoading(false) }
  }, [access])
  useEffect(() => {
    if (!access) return
    void refresh()
    return visibleInterval(refresh, 15000)
  }, [refresh, access])

  const create = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!NAME.test(name)) { toast.error('Use lowercase letters, digits and dashes.'); return }
    setBusy(true)
    try { await createConnector(name); setName(''); await refresh() } catch (err) { toast.error(errText(err)) } finally { setBusy(false) }
  }

  const remove = async (c: Connector) => {
    if (!await confirm({ title: `Remove ${c.name}?`, body: 'Its instances disconnect, open connections close, and every grant and key for it is removed.', danger: true })) return
    try { await revokeConnector(c.id); setOpen(o => (o?.id === c.id ? null : o)); toast.success(`${c.name} removed`); await refresh() } catch (err) { toast.error(errText(err)) }
  }

  const changeExpiry = async (s: ShareLink, ttl: number) => {
    try {
      await setShareExpiry(s.id, ttl)
      toast.success(ttl === 0 ? 'This link now never expires' : 'Expiry changed')
      await refresh()
    } catch (err) { toast.error(errText(err)) }
  }

  const stop = async (s: ShareLink) => {
    if (!await confirm({ title: 'Stop this share link?', body: `${s.url} stops answering and the CLI serving it exits. A new link gets a new name.`, danger: true })) return
    try { await stopShare(s.id); toast.success('Share link stopped'); await refresh() } catch (err) { toast.error(errText(err)) }
  }

  if (access && !access.privateAccess && !access.shareLinks) {
    return <div className="wrap"><h1 className="h1">Tunnels</h1><p className="vault-empty">This server offers neither share links nor private access. An operator turns them on with SHARE_DOMAIN and PRIVATE_INGRESS.</p></div>
  }

  const openShares = shares.filter(s => s.state === 'open')
  const liveShares = openShares.filter(s => s.connected).length
  const online = rows.filter(c => c.online).length
  const live = liveShares + online
  const waiting = openShares.length - liveShares + rows.length - online
  const openTraffic = openShares.reduce((n, s) => n + s.bytes_in + s.bytes_out, 0)
  const now = Math.floor(Date.now() / 1000)

  return (
    <div className="wrap">
      <div className="h1row">
        <div>
          <h1 className="h1">Tunnels</h1>
          {!loading && (
            <p>
              {live === 0 && waiting === 0 && 'Nothing connected yet.'}
              {live > 0 && <b>{live} connected</b>}
              {live > 0 && waiting > 0 && ' · '}
              {waiting > 0 && <em>{waiting} not connected</em>}
            </p>
          )}
        </div>
      </div>

      {access && (
        <div className="metrics units-3">
          {access.shareLinks && <div className="metric"><div className="l">Share links live</div><div className="v">{liveShares}<u> / {openShares.length} open</u></div></div>}
          {access.privateAccess && <div className="metric"><div className="l">Connectors online</div><div className="v">{online}<u> / {rows.length}</u></div></div>}
          {access.shareLinks && <div className="metric"><div className="l">Open link traffic</div><div className="v">{bytes(openTraffic)}</div></div>}
        </div>
      )}

      {loadErr && <p className="lm-error">{loadErr}</p>}

      {access?.shareLinks && (
        <section className="panel" aria-label="Share links">
          <div className="ph">
            <div>
              <h2>Share links</h2>
              <div className="hint ph-sub">A public link to an app on your computer. Live while <span className="port">pilldrops share</span> runs.</div>
            </div>
            <div className="rgt">
              <span className="chip">pilldrops share 3000</span>
              <button type="button" className="btn ghost" onClick={() => copy('pilldrops share 3000')}>Copy</button>
            </div>
          </div>
          {loading && <div className="panel-pad"><p className="vault-empty">Loading…</p></div>}
          {!loading && shares.length === 0 && <div className="panel-pad"><p className="vault-empty">No share links yet. Run the command above on your computer to share a local port.</p></div>}
          {shares.length > 0 && (
            <div className="tbl-scroll">
              <table className="tbl">
                <thead><tr><th>Link</th><th>Status</th><th>Started</th><th>Expires</th><th>In / out</th><th /></tr></thead>
                <tbody>
                  {shares.map(s => {
                    const isOpen = s.state === 'open'
                    return (
                      <tr key={s.id} className={isOpen ? undefined : 'ended'}>
                        <td>{isOpen ? <a className="share-link" href={s.url} target="_blank" rel="noreferrer">{s.url.replace(/^https?:\/\//, '')}</a> : <span className="port">{s.url.replace(/^https?:\/\//, '')}</span>}</td>
                        <td>
                          {isOpen && s.connected && <><span className="pill run"><span className="pd" />Live</span><div className="hint">seen {ago(s.last_seen_at)}</div></>}
                          {isOpen && !s.connected && <><span className="pill pau"><span className="pd" />Not connected</span><div className="hint">{s.last_seen_at ? `last seen ${ago(s.last_seen_at)}` : 'never connected'}</div></>}
                          {!isOpen && <span className="chip">{s.state[0].toUpperCase() + s.state.slice(1)}</span>}
                        </td>
                        <td>{ago(s.created_at)}</td>
                        <td>{isOpen ? (
                          <select className="sel share-expiry" aria-label={`Expiry for ${s.name}`} value=""
                            onChange={e => void changeExpiry(s, Number(e.target.value))}>
                            <option value="" disabled>{s.expires_at ? `in ${formatCountdown(s.expires_at, now)}` : 'Never'}</option>
                            {EXPIRY_CHOICES.map(c => <option key={c.ttl} value={c.ttl}>{c.label}</option>)}
                          </select>
                        ) : '—'}</td>
                        <td className="port">{bytes(s.bytes_in)} / {bytes(s.bytes_out)}</td>
                        <td>{isOpen && (
                          <div className="row-act">
                            <button type="button" className="btn ghost" aria-label={`Copy ${s.name}`} onClick={() => copy(s.url)}>Copy link</button>
                            <button type="button" className="btn ghost" aria-label={`Stop ${s.name}`} onClick={() => stop(s)}>Stop</button>
                          </div>
                        )}</td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}

      {access?.privateAccess && (
        <section className="panel" aria-label="Private connectors">
          <div className="ph">
            <div>
              <h2>Private connectors</h2>
              <div className="hint ph-sub">Runs inside your network so the sandboxes you choose can reach its targets as <span className="port">name.private</span>.</div>
            </div>
            {canChange && (
              <form className="rgt" onSubmit={create}>
                <input className="inp mono" aria-label="Connector name" value={name} onChange={e => setName(e.target.value.toLowerCase())} placeholder="connector name" />
                <button className="btn primary" type="submit" disabled={busy || !name}>Create</button>
              </form>
            )}
          </div>
          {loading && <div className="panel-pad"><p className="vault-empty">Loading…</p></div>}
          {!loading && rows.length === 0 && <div className="panel-pad"><p className="vault-empty">No connectors yet.</p></div>}
          {rows.length > 0 && (
            <div className="tbl-scroll">
              <table className="tbl">
                <thead><tr><th>Name</th><th>Status</th><th>Reaches</th><th>Last seen</th><th /></tr></thead>
                <tbody>
                  {rows.map(c => (
                    <ConnectorRow key={c.id} c={c} canChange={canChange} onCopy={copy}
                      onOpen={tab => setOpen({ id: c.id, tab })} onRemove={() => remove(c)} />
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {open?.tab === 'keys' && <KeysPanel key={open.id} id={open.id} onDone={() => setOpen(null)} />}
          {open?.tab === 'log' && <LogPanel key={open.id} id={open.id} onDone={() => setOpen(null)} />}
        </section>
      )}

      {access?.privateAccess && rows.length > 0 && <TagGrantsPanel connectors={rows} canChange={canChange} />}
    </div>
  )
}

function ConnectorRow({ c, canChange, onCopy, onOpen, onRemove }: {
  c: Connector; canChange: boolean; onCopy: (text: string) => void; onOpen: (tab: 'keys' | 'log') => void; onRemove: () => void
}) {
  const reaches = c.targets.length + (c.subnets?.length ?? 0) + (c.dns?.suffixes.length ?? 0)
  const run = `pilldrops connector run ${c.name} db=HOST:PORT`
  return (
    <>
      <tr>
        <td><b>{c.name}</b></td>
        <td>{c.online
          ? <span className="pill run"><span className="pd" />Online · {c.instances} instance{c.instances === 1 ? '' : 's'}</span>
          : <span className="pill pau"><span className="pd" />Not connected</span>}</td>
        <td>{reaches === 0 ? '—' : <>
          {c.targets.map(t => <div key={t.name}>{targetText(t)}</div>)}
          {(c.subnets ?? []).map(s => <div key={s}>{s}</div>)}
          {(c.dns?.suffixes ?? []).map(d => <div key={d}>*.{d}</div>)}
        </>}</td>
        <td>{c.last_seen_at ? ago(c.last_seen_at) : 'never'}</td>
        <td>
          <div className="row-act">
            <button className="btn ghost" aria-label={`Log for ${c.name}`} onClick={() => onOpen('log')}>Log</button>
            {canChange && <button className="btn ghost" aria-label={`Keys for ${c.name}`} onClick={() => onOpen('keys')}>Keys</button>}
            {canChange && <button className="btn ghost" aria-label={`Remove ${c.name}`} onClick={onRemove}>Remove</button>}
          </div>
        </td>
      </tr>
      {!c.online && (
        <tr>
          <td colSpan={5} style={{ padding: 0 }}>
            <div className="cmd-row">
              <span className="hint">To connect it, run this on a machine inside your network:</span>
              <span className="chip">{run}</span>
              <button type="button" className="btn ghost" aria-label={`Copy run command for ${c.name}`} onClick={() => onCopy(run)}>Copy</button>
            </div>
          </td>
        </tr>
      )}
    </>
  )
}

const EMPTY_TAG_PICK = { tag: '', connector: '', kind: 'target' as GrantKind, value: '' }

function TagGrantsPanel({ connectors, canChange }: { connectors: Connector[]; canChange: boolean }) {
  const toast = useToast()
  const toastRef = useRef(toast)
  toastRef.current = toast
  const confirm = useConfirm()
  const [grants, setGrants] = useState<TagGrant[]>([])
  const [loadErr, setLoadErr] = useState('')
  const [pick, setPick] = useState(EMPTY_TAG_PICK)
  const [busy, setBusy] = useState(false)
  const load = useCallback(() => { listTagGrants().then(g => { setGrants(g); setLoadErr('') }).catch(e => setLoadErr(errText(e))) }, [])
  useEffect(load, [load])
  const conn = connectors.find(c => c.name === pick.connector)
  return (
    <section className="panel" aria-label="Tag grants">
      <div className="ph"><h2>Tag grants</h2><span className="meta">every sandbox in the tag, including ones that join later</span></div>
      <div className="panel-pad">
      {loadErr && <p className="lm-error">{loadErr}</p>}
      {!loadErr && grants.length === 0 && <p className="vault-empty">No tag grants.</p>}
      {!loadErr && grants.length > 0 && (
        <table className="tbl"><thead><tr><th>Tag</th><th>Connector</th><th>Reaches</th><th /></tr></thead>
          <tbody>{grants.map(g => (
            <tr key={g.id}>
              <td>{g.tag}</td>
              <td>{g.connector}</td>
              <td><code>{tagReaches(g)}</code>
                {g.shadowed && g.shadowed.length > 0 && <div className="hint">Not routed (reserved): {g.shadowed.join(', ')}</div>}</td>
              <td>{canChange && <button className="btn ghost" aria-label={`Remove ${g.value} from ${g.tag} via ${g.connector}`} onClick={async () => {
                if (!await confirm({ title: `Remove ${g.value} from tag ${g.tag}?`, body: 'Sandboxes in the tag lose it, and open connections through it close.', danger: true })) return
                try { await revokeTagGrant(g.id); load() } catch (e) { toast.error(errText(e)) }
              }}>Remove</button>}</td>
            </tr>))}</tbody></table>
      )}
      {canChange && (
        <form className="vault-add" onSubmit={async e => {
          e.preventDefault()
          setBusy(true)
          try {
            const r = await grantTag(pick.tag.trim(), pick.connector, pick.kind, pick.value.trim())
            toast.success(r.unsupported.length === 0 ? `Granted to ${r.sandboxes} sandbox${r.sandboxes === 1 ? '' : 'es'}`
              : `Granted; ${r.unsupported.length} of ${r.sandboxes} run on a node that cannot use it yet`)
            setPick(EMPTY_TAG_PICK)
            load()
          } catch (err) { toast.error(errText(err)) } finally { setBusy(false) }
        }}>
          <label className="vault-auto">Tag<input className="inp mono vault-add-name" aria-label="Tag" value={pick.tag} placeholder="backend" onChange={e => setPick({ ...pick, tag: e.target.value.toLowerCase() })} /></label>
          <select className="sel" aria-label="Tag connector" value={pick.connector} onChange={e => setPick({ ...pick, connector: e.target.value, value: '' })}>
            <option value="">Connector…</option>
            {connectors.map(c => <option key={c.id} value={c.name}>{c.name}</option>)}
          </select>
          <select className="sel" aria-label="Tag kind" value={pick.kind} onChange={e => setPick({ ...pick, kind: e.target.value as GrantKind, value: '' })}>
            <option value="target">Target</option><option value="subnet">Subnet</option><option value="dns">DNS</option>
          </select>
          {pick.kind === 'target' ? (
            <select className="sel" aria-label="Tag target" value={pick.value} disabled={!pick.connector} onChange={e => setPick({ ...pick, value: e.target.value })}>
              <option value="">Target…</option>
              {(conn?.targets ?? []).map(t => <option key={t.name} value={t.name}>{t.name}:{t.port}</option>)}
            </select>
          ) : (
            <input className="inp mono vault-input" aria-label="Tag value" value={pick.value} disabled={!pick.connector}
              placeholder={pick.kind === 'subnet' ? conn?.subnets?.[0] ?? '10.0.0.0/24' : conn?.dns?.suffixes[0] ?? 'corp.internal'}
              onChange={e => setPick({ ...pick, value: e.target.value })} />
          )}
          <button className="btn" type="submit" disabled={busy || !pick.tag || !pick.connector || !pick.value}>Grant</button>
        </form>
      )}
      </div>
    </section>
  )
}

function KeysPanel({ id, onDone }: { id: string; onDone: () => void }) {
  const toast = useToast()
  const toastRef = useRef(toast)
  toastRef.current = toast
  const confirm = useConfirm()
  const [keys, setKeys] = useState<ConnectorKey[]>([])
  const [fresh, setFresh] = useState('')
  const load = useCallback(() => { listConnectorKeys(id).then(setKeys).catch(e => toastRef.current.error(errText(e))) }, [id])
  useEffect(load, [load])
  return (
    <div className="conn-panel">
      <div className="ph-row"><h3>Keys</h3><button className="btn ghost" onClick={onDone}>Done</button></div>
      <p className="hint">A key lets a server run this connector without your login: <span className="port">PILLDROPS_CONNECTOR_KEY=… pilldrops connector run …</span></p>
      <button className="btn" onClick={async () => { try { const k = await createConnectorKey(id); setFresh(k.key); load() } catch (e) { toast.error(errText(e)) } }}>Create key</button>
      {fresh && <div className="cmd-row"><span className="chip">{fresh}</span><span className="hint">This key is shown once. Store it now.</span></div>}
      {keys.length === 0 ? <p className="vault-empty">No keys.</p> : (
        <table className="tbl"><tbody>{keys.map(k => (
          <tr key={k.id}><td>{k.id}</td><td>{k.last_used_at ? `used ${new Date(k.last_used_at * 1000).toLocaleString()}` : 'never used'}</td>
            <td><button className="btn ghost" onClick={async () => {
              if (!await confirm({ title: `Revoke ${k.id}?`, body: 'Instances using it are disconnected and cannot reconnect.', danger: true })) return
              try { await revokeConnectorKey(id, k.id); load() } catch (e) { toast.error(errText(e)) }
            }}>Revoke</button></td></tr>))}</tbody></table>
      )}
    </div>
  )
}

function LogPanel({ id, onDone }: { id: string; onDone: () => void }) {
  const toast = useToast()
  const toastRef = useRef(toast)
  toastRef.current = toast
  const [rows, setRows] = useState<PrivateConnection[] | null>(null)
  useEffect(() => { listConnectorConnections(id).then(setRows).catch(e => { toastRef.current.error(errText(e)); setRows([]) }) }, [id])
  if (rows === null) return <p className="vault-empty">Loading…</p>
  return (
    <div className="conn-panel">
      <div className="ph-row"><h3>Connections</h3><button className="btn ghost" onClick={onDone}>Done</button></div>
      {rows.length === 0 ? <p className="vault-empty">No connections yet.</p> : (
        <table className="tbl"><thead><tr><th>Sandbox</th><th>Target</th><th>Started</th><th>Duration</th><th>Bytes</th><th>Result</th></tr></thead>
          <tbody>{rows.map(r => (
            <tr key={r.id}><td>{r.sandbox_id}</td><td>{r.target}{r.dest ? ` → ${r.dest}` : ''}</td><td>{new Date(r.started_at * 1000).toLocaleString()}</td>
              <td>{r.ended_at ? `${r.ended_at - r.started_at}s` : 'open'}</td><td>{r.bytes_in} in / {r.bytes_out} out</td><td>{r.result.replace('_', ' ')}</td></tr>
          ))}</tbody></table>
      )}
    </div>
  )
}

import { useEffect, useState } from 'react'
import { getCapabilities, listConnectors, listShares } from '../api'
import { visibleInterval } from '../lib/visibleInterval'

export interface ConnectAccess { privateAccess: boolean; shareLinks: boolean }

// What the Tunnels tab can show on this server; null until known, both off when the answer cannot be read.
export function useConnectAccess(): ConnectAccess | null {
  const [access, setAccess] = useState<ConnectAccess | null>(null)
  useEffect(() => {
    let live = true
    getCapabilities()
      .then(c => { if (live) setAccess({ privateAccess: !!c.private_access, shareLinks: !!c.share_links }) })
      .catch(() => { if (live) setAccess({ privateAccess: false, shareLinks: false }) })
    return () => { live = false }
  }, [])
  return access
}

// How many share links and connectors are connected right now, for the sidebar.
export function useLiveConnections(access: ConnectAccess | null): number {
  const [count, setCount] = useState(0)
  useEffect(() => {
    if (!access || (!access.privateAccess && !access.shareLinks)) return
    let live = true
    const load = async () => {
      const [shares, connectors] = await Promise.all([
        access.shareLinks ? listShares().catch(() => []) : [],
        access.privateAccess ? listConnectors().catch(() => []) : [],
      ])
      if (live) setCount(shares.filter(s => s.connected).length + connectors.filter(c => c.online).length)
    }
    void load()
    const stop = visibleInterval(load, 30000)
    return () => { live = false; stop() }
  }, [access])
  return count
}

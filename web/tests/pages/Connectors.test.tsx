import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../src/api'
import Connectors from '../../src/pages/Connectors'
import { ToastProvider } from '../../src/components/Toast'
import { ConfirmProvider } from '../../src/components/ConfirmModal'
import type { Connector, ShareLink } from '../../src/types'

vi.mock('../../src/api', () => ({
  listConnectors: vi.fn(), createConnector: vi.fn(), revokeConnector: vi.fn(),
  listConnectorKeys: vi.fn(), createConnectorKey: vi.fn(), revokeConnectorKey: vi.fn(),
  listConnectorConnections: vi.fn(), getCapabilities: vi.fn(),
  listTagGrants: vi.fn(), grantTag: vi.fn(), revokeTagGrant: vi.fn(),
  listShares: vi.fn(), stopShare: vi.fn(), setShareExpiry: vi.fn(),
}))
vi.mock('../../src/hooks/useOrgRole', () => ({ useOrgRole: vi.fn(() => 'owner') }))
import { useOrgRole } from '../../src/hooks/useOrgRole'

const conn = (over: Partial<Connector> = {}): Connector => ({
  id: 'cn_1', name: 'prod', created_at: 1, last_seen_at: 2, instances: 1, online: true,
  targets: [{ name: 'db', port: 5432 }, { name: 'api', port: 443, host: 'internal.corp' }],
  subnets: ['10.0.0.0/16'], dns: { suffixes: ['corp.internal'] }, ...over,
})
const share = (over: Partial<ShareLink> = {}): ShareLink => {
  const now = Math.floor(Date.now() / 1000)
  return {
    id: 'sh_1', name: 'calm-otter-abc12345', url: 'https://share-calm-otter-abc12345.pilldrops.app', state: 'open', connected: true,
    created_at: now - 600, expires_at: now + 3600, last_seen_at: now - 5, closed_at: 0, bytes_in: 2048, bytes_out: 4096, ...over,
  }
}
const renderPage = () => render(<ToastProvider><ConfirmProvider><Connectors /></ConfirmProvider></ToastProvider>)

beforeEach(() => {
  vi.mocked(api.listConnectors).mockReset().mockResolvedValue([])
  vi.mocked(api.createConnector).mockReset().mockResolvedValue(conn({ online: false, instances: 0, targets: [] }))
  vi.mocked(api.revokeConnector).mockReset().mockResolvedValue(undefined as never)
  vi.mocked(api.listConnectorKeys).mockReset().mockResolvedValue([])
  vi.mocked(api.createConnectorKey).mockReset().mockResolvedValue({ id: 'ck_1', key: `pd_conn_${  'a'.repeat(48)}`, created_at: 1, last_used_at: 0 })
  vi.mocked(api.listConnectorConnections).mockReset().mockResolvedValue([])
  vi.mocked(api.getCapabilities).mockReset().mockResolvedValue({ private_access: true } as never)
  vi.mocked(api.listTagGrants).mockReset().mockResolvedValue([])
  vi.mocked(api.grantTag).mockReset().mockResolvedValue({ id: 'pg_9', tag: 'backend', connector: 'prod', kind: 'subnet', value: '10.0.5.0/24', created_at: 1, online: true, sandboxes: 2, unsupported: [] })
  vi.mocked(api.revokeTagGrant).mockReset().mockResolvedValue(undefined as never)
  vi.mocked(api.listShares).mockReset().mockResolvedValue([])
  vi.mocked(api.stopShare).mockReset().mockResolvedValue(undefined as never)
  vi.mocked(api.setShareExpiry).mockReset().mockResolvedValue({ id: 'sh_1', expires_at: 0 })
  vi.mocked(useOrgRole).mockReturnValue('owner')
})

describe('Connectors', () => {
  it('shows the empty state', async () => {
    renderPage()
    expect(await screen.findByText('No connectors yet.')).toBeInTheDocument()
  })

  it('lists targets and online state', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    const row = (await screen.findByRole('cell', { name: 'prod' })).closest('tr')!
    expect(within(row).getByText('Online · 1 instance')).toBeInTheDocument()
    expect(within(row).getByText('db:5432')).toBeInTheDocument()
    expect(within(row).getByText('api:443 (internal.corp)')).toBeInTheDocument()
  })

  it('creates a connector and shows the run command', async () => {
    vi.mocked(api.createConnector).mockImplementation(async () => {
      vi.mocked(api.listConnectors).mockResolvedValue([conn({ online: false, instances: 0, last_seen_at: 0, targets: [], subnets: [], dns: { suffixes: [] } })])
      return conn()
    })
    renderPage()
    await userEvent.type(await screen.findByLabelText('Connector name'), 'prod')
    await userEvent.click(screen.getByRole('button', { name: 'Create' }))
    expect(api.createConnector).toHaveBeenCalledWith('prod')
    expect(await screen.findByText(/pilldrops connector run prod db=HOST:PORT/)).toBeInTheDocument()
  })

  it('shows a new key once', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Keys for prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Create key' }))
    expect(await screen.findByText(`pd_conn_${  'a'.repeat(48)}`)).toBeInTheDocument()
    expect(screen.getByText(/shown once/)).toBeInTheDocument()
  })

  it('hides changes from a member', async () => {
    vi.mocked(useOrgRole).mockReturnValue('member')
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await screen.findByText('prod')
    expect(screen.queryByLabelText('Connector name')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remove prod' })).not.toBeInTheDocument()
  })

  it('says when the server offers neither feature, and does not poll', async () => {
    vi.mocked(api.getCapabilities).mockResolvedValue({ private_access: false, share_links: false } as never)
    renderPage()
    expect(await screen.findByText(/offers neither share links nor private access/)).toBeInTheDocument()
    expect(api.listConnectors).not.toHaveBeenCalled()
    expect(api.listShares).not.toHaveBeenCalled()
  })

  it('does not claim nothing is connected before the lists load', async () => {
    vi.mocked(api.listConnectors).mockReturnValue(new Promise(() => {}))
    renderPage()
    expect(await screen.findByText('Loading…')).toBeInTheDocument()
    expect(screen.queryByText('Nothing connected yet.')).not.toBeInTheDocument()
  })

  it('shows share links alone when private access is off', async () => {
    vi.mocked(api.getCapabilities).mockResolvedValue({ private_access: false, share_links: true } as never)
    vi.mocked(api.listShares).mockResolvedValue([share()])
    renderPage()
    expect(await screen.findByText('share-calm-otter-abc12345.pilldrops.app')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Private connectors' })).not.toBeInTheDocument()
    expect(api.listConnectors).not.toHaveBeenCalled()
  })

  it('tells a live share link from one whose CLI is gone', async () => {
    vi.mocked(api.getCapabilities).mockResolvedValue({ private_access: true, share_links: true } as never)
    vi.mocked(api.listShares).mockResolvedValue([
      share(),
      share({ id: 'sh_2', name: 'idle', url: 'https://share-idle.pilldrops.app', connected: false, last_seen_at: 0 }),
      share({ id: 'sh_3', name: 'old', url: 'https://share-old.pilldrops.app', state: 'closed', connected: false }),
    ])
    renderPage()
    const live = (await screen.findByText('share-calm-otter-abc12345.pilldrops.app')).closest('tr')!
    expect(within(live).getByText('Live')).toBeInTheDocument()
    const idle = screen.getByText('share-idle.pilldrops.app').closest('tr')!
    expect(within(idle).getByText('Not connected')).toBeInTheDocument()
    expect(within(idle).getByText('never connected')).toBeInTheDocument()
    const old = screen.getByText('share-old.pilldrops.app').closest('tr')!
    expect(within(old).getByText('Closed')).toBeInTheDocument()
    expect(within(old).queryByRole('button', { name: 'Stop old' })).not.toBeInTheDocument()
    expect(screen.getByText('1 connected')).toBeInTheDocument()
  })

  it('shows Never for a link with no expiry', async () => {
    vi.mocked(api.getCapabilities).mockResolvedValue({ private_access: false, share_links: true } as never)
    vi.mocked(api.listShares).mockResolvedValue([share({ expires_at: 0 })])
    renderPage()
    const pick = await screen.findByLabelText('Expiry for calm-otter-abc12345')
    expect(within(pick).getByRole('option', { name: 'Never' })).toBeInTheDocument()
  })

  it('lets a user remove or set a link expiry', async () => {
    vi.mocked(api.getCapabilities).mockResolvedValue({ private_access: false, share_links: true } as never)
    vi.mocked(api.listShares).mockResolvedValue([share()])
    renderPage()
    const pick = await screen.findByLabelText('Expiry for calm-otter-abc12345')
    expect(within(pick).getByRole('option', { name: /^in / })).toBeInTheDocument()
    await userEvent.selectOptions(pick, 'Never expire')
    await waitFor(() => expect(api.setShareExpiry).toHaveBeenCalledWith('sh_1', 0))
    await userEvent.selectOptions(pick, '7 days from now')
    await waitFor(() => expect(api.setShareExpiry).toHaveBeenCalledWith('sh_1', 604800))
  })

  it('asks before stopping a share link', async () => {
    vi.mocked(api.getCapabilities).mockResolvedValue({ private_access: false, share_links: true } as never)
    vi.mocked(api.listShares).mockResolvedValue([share()])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Stop calm-otter-abc12345' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(api.stopShare).toHaveBeenCalledWith('sh_1'))
  })

  it('shows a load error', async () => {
    vi.mocked(api.listConnectors).mockRejectedValue(new Error('boom'))
    renderPage()
    expect(await screen.findByText(/boom/)).toBeInTheDocument()
  })

  it('does not leak a new key into another connector', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn(), conn({ id: 'cn_2', name: 'stage' })])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Keys for prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Create key' }))
    const key = `pd_conn_${'a'.repeat(48)}`
    expect(await screen.findByText(key)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Keys for stage' }))
    expect(screen.queryByText(key)).not.toBeInTheDocument()
  })

  it('Done hides the key and closes the panel', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Keys for prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Create key' }))
    await screen.findByText(/shown once/)
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    expect(screen.queryByText(/shown once/)).not.toBeInTheDocument()
  })

  it('asks before removing a connector', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Remove prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Cancel' }))
    expect(api.revokeConnector).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Remove prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(api.revokeConnector).toHaveBeenCalledWith('cn_1'))
  })

  it('closes the open panel when its connector is removed', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Keys for prod' }))
    expect(await screen.findByRole('button', { name: 'Create key' })).toBeInTheDocument()
    vi.mocked(api.listConnectors).mockResolvedValue([])
    await userEvent.click(screen.getByRole('button', { name: 'Remove prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Create key' })).not.toBeInTheDocument())
    expect(await screen.findByText('No connectors yet.')).toBeInTheDocument()
  })

  it('asks before revoking a key', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    vi.mocked(api.listConnectorKeys).mockResolvedValue([{ id: 'ck_9', created_at: 1, last_used_at: 0 }])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Keys for prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Revoke' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Cancel' }))
    expect(api.revokeConnectorKey).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Revoke' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(api.revokeConnectorKey).toHaveBeenCalledWith('cn_1', 'ck_9'))
  })

  it('hides Keys from a member', async () => {
    vi.mocked(useOrgRole).mockReturnValue('member')
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await screen.findByText('prod')
    expect(screen.queryByRole('button', { name: 'Keys for prod' })).not.toBeInTheDocument()
  })

  it('shows the connection log and its empty state', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Log for prod' }))
    expect(await screen.findByText('No connections yet.')).toBeInTheDocument()
    vi.mocked(api.listConnectorConnections).mockResolvedValue([
      { id: 'c1', sandbox_id: 'sb9', target: 'db', started_at: 10, ended_at: 15, bytes_in: 3, bytes_out: 4, result: 'dial_failed' },
    ])
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    await userEvent.click(screen.getByRole('button', { name: 'Log for prod' }))
    expect(await screen.findByText('sb9')).toBeInTheDocument()
    expect(screen.getByText('dial failed')).toBeInTheDocument()
    expect(screen.getByText('5s')).toBeInTheDocument()
  })

  it('lists subnets and dns suffixes beside targets', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    const row = (await screen.findByRole('cell', { name: 'prod' })).closest('tr')!
    expect(within(row).getByText('10.0.0.0/16')).toBeInTheDocument()
    expect(within(row).getByText('*.corp.internal')).toBeInTheDocument()
  })

  it('grants a subnet to a tag', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    renderPage()
    await userEvent.type(await screen.findByRole('textbox', { name: 'Tag' }), 'backend')
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Tag connector' }), 'prod')
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Tag kind' }), 'subnet')
    await userEvent.type(screen.getByRole('textbox', { name: 'Tag value' }), '10.0.5.0/24')
    await userEvent.click(screen.getByRole('button', { name: 'Grant' }))
    await waitFor(() => expect(api.grantTag).toHaveBeenCalledWith('backend', 'prod', 'subnet', '10.0.5.0/24'))
  })

  it('removes a tag grant after confirming', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    vi.mocked(api.listTagGrants).mockResolvedValue([{ id: 'pg_9', tag: 'backend', connector: 'prod', kind: 'dns', value: 'corp.internal', created_at: 1, online: true }])
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Remove corp.internal from backend via prod' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(api.revokeTagGrant).toHaveBeenCalledWith('pg_9'))
  })

  it('shows a tag grant load error instead of the empty state', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    vi.mocked(api.listTagGrants).mockRejectedValue(new Error('grants boom'))
    renderPage()
    expect(await screen.findByText(/grants boom/)).toBeInTheDocument()
    expect(screen.queryByText('No tag grants.')).not.toBeInTheDocument()
  })

  it('labels each tag grant Remove with its connector and shows a DNS grant as a wildcard', async () => {
    vi.mocked(api.listConnectors).mockResolvedValue([conn(), conn({ id: 'cn_2', name: 'stage' })])
    vi.mocked(api.listTagGrants).mockResolvedValue([
      { id: 'pg_1', tag: 'backend', connector: 'prod', kind: 'dns', value: 'corp.internal', created_at: 1, online: true },
      { id: 'pg_2', tag: 'backend', connector: 'stage', kind: 'dns', value: 'corp.internal', created_at: 1, online: true },
    ])
    renderPage()
    expect(await screen.findByRole('button', { name: 'Remove corp.internal from backend via prod' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove corp.internal from backend via stage' })).toBeInTheDocument()
    expect(screen.getAllByText('*.corp.internal')).toHaveLength(2 + 2)
    expect(screen.getByLabelText('Tag', { selector: 'input' })).toBeInTheDocument()
  })

  it('shows tag grants to a member without the form', async () => {
    vi.mocked(useOrgRole).mockReturnValue('member')
    vi.mocked(api.listConnectors).mockResolvedValue([conn()])
    vi.mocked(api.listTagGrants).mockResolvedValue([{ id: 'pg_9', tag: 'backend', connector: 'prod', kind: 'dns', value: 'corp.internal', created_at: 1, online: true }])
    renderPage()
    expect(await screen.findByText('backend')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Grant' })).not.toBeInTheDocument()
  })
})

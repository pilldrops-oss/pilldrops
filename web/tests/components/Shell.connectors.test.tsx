import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter, Routes, Route } from 'react-router-dom'
import Shell from '../../src/components/Shell'
import { checkAdminAccess, getCapabilities, listConnectors, listShares } from '../../src/api'
import type { ShareLink } from '../../src/types'

vi.mock('../../src/api', async importOriginal => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  checkAdminAccess: vi.fn(),
  getCapabilities: vi.fn(),
  listShares: vi.fn(async () => []),
  listConnectors: vi.fn(async () => []),
}))

function renderShell() {
  vi.mocked(checkAdminAccess).mockResolvedValue('forbidden')
  return render(
    <MemoryRouter initialEntries={['/sandboxes']}>
      <Routes>
        <Route element={<Shell />}>
          <Route path="*" element={null} />
        </Route>
      </Routes>
    </MemoryRouter>,
  )
}

describe('Shell connectors nav', () => {
  it('shows Connectors when the server offers private access', async () => {
    vi.mocked(getCapabilities).mockResolvedValue({ custom_domains: false, private_access: true })
    renderShell()
    expect(await screen.findByRole('link', { name: /Connectors/ })).toBeInTheDocument()
  })

  it('hides it otherwise', async () => {
    vi.mocked(getCapabilities).mockResolvedValue({ custom_domains: false, private_access: false })
    renderShell()
    await screen.findByRole('link', { name: /Vault/ })
    await Promise.resolve()
    expect(screen.queryByRole('link', { name: /Connectors/ })).toBeNull()
  })

  it('shows Connectors when the server offers share links only', async () => {
    vi.mocked(getCapabilities).mockResolvedValue({ custom_domains: false, private_access: false, share_links: true })
    renderShell()
    expect(await screen.findByRole('link', { name: /Connectors/ })).toBeInTheDocument()
  })

  it('counts what is connected right now', async () => {
    vi.mocked(getCapabilities).mockResolvedValue({ custom_domains: false, private_access: true, share_links: true })
    vi.mocked(listShares).mockResolvedValue([{ connected: true }, { connected: false }] as ShareLink[])
    vi.mocked(listConnectors).mockResolvedValue([{ online: true }] as never)
    renderShell()
    expect(await screen.findByLabelText('2 connected')).toBeInTheDocument()
  })
})

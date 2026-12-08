import { describe, it, expect, vi } from 'vitest'
import { renderHook, act } from '@testing-library/react'
import { useLaunchConfig } from '../../src/components/launch/useLaunchConfig'
import type { Template } from '../../src/types'

vi.mock('../../src/api', async importOriginal => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  getLimits: vi.fn().mockResolvedValue({}),
}))

const tpl = (over: Partial<Template>): Template => ({
  id: 'docker', name: 'docker', description: '', cpu: 1, memory_mb: 512, visibility: 'public', ...over,
})

describe('repo-declared env (pilldrops.json)', () => {
  it('shows declared extras in the editor list and emits typed values', () => {
    const { result } = renderHook(() => useLaunchConfig())
    act(() => result.current.selectTemplate(tpl({})))
    act(() => result.current.setDeclaredExtra([{ name: 'ANTHROPIC_API_KEY', required: true, secret: true }]))
    expect(result.current.declared.map(e => e.name)).toContain('ANTHROPIC_API_KEY')

    act(() => result.current.setDeclaredEnvVar('ANTHROPIC_API_KEY', 'sk-ant-xyz'))
    expect(result.current.envList).toContain('ANTHROPIC_API_KEY=sk-ant-xyz')
  })

  it('does not duplicate a name the template already declares', () => {
    const { result } = renderHook(() => useLaunchConfig())
    act(() => result.current.selectTemplate(tpl({ env: [{ name: 'SHARED' }] })))
    act(() => result.current.setDeclaredExtra([{ name: 'SHARED', required: true }]))
    expect(result.current.declared.filter(e => e.name === 'SHARED')).toHaveLength(1)
  })
})

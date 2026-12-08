import { useState, useMemo, useEffect } from 'react'

import type { Template, TemplateEnv, Plan, LimitsInfo } from '../../types'
import { absolutePreviewUrl, getLimits } from '../../api'

import { type LifetimeKey } from '../../lib/lifetime'

import { type CustomEnv, type Kind, buildEnvList, kindOf } from '../../lib/launchKinds'
import { starterFiles, starterStart } from '../../lib/launchStarters'
import { genSecret } from '../../lib/launchBody'

export interface LaunchConfig {
  tpl: Template | null
  selectTemplate: (t: Template) => void
  clearTemplate: () => void

  cpu: number
  setCpu: (n: number) => void
  mem: number
  setMem: (n: number) => void
  storage: number
  setStorage: (n: number) => void

  start: string
  setStart: (v: string) => void
  port: string
  setPort: (v: string) => void
  timeout: string
  setTimeout: (v: string) => void
  idle: string
  setIdle: (v: string) => void
  lifetime: LifetimeKey
  setLifetime: (v: LifetimeKey) => void
  setup: string
  setSetup: (v: string) => void

  declaredEnv: Record<string, string>
  setDeclaredEnvVar: (name: string, value: string) => void
  /** Template env plus any a cloned repo declares (pilldrops.json); what the env editor prompts for. */
  declared: TemplateEnv[]
  setDeclaredExtra: (env: TemplateEnv[]) => void
  customEnv: CustomEnv[]
  setCustomEnv: (rows: CustomEnv[]) => void
  secretRefs: string[]
  setSecretRefs: (names: string[]) => void

  kind: Kind
  testCmd: string
  setTestCmd: (v: string) => void
  serveReport: boolean
  setServeReport: (v: boolean) => void

  primaryValue: string
  setPrimaryValue: (v: string) => void

  envList: string[]
  previewPort: number
  previewUrl: string
  setupCmds: string[]

  plan: Plan | null
}

export function useLaunchConfig(): LaunchConfig {
  const [tpl, setTpl] = useState<Template | null>(null)
  const [cpu, setCpu] = useState(1)
  const [mem, setMem] = useState(512)
  const [storage, setStorage] = useState(1024)
  const [start, setStart] = useState('')
  const [port, setPort] = useState('')
  const [timeout, setTimeout] = useState('')
  const [idle, setIdle] = useState('')
  const [lifetime, setLifetime] = useState<LifetimeKey>('idle')
  const [setup, setSetup] = useState('')
  const [declaredEnv, setDeclaredEnv] = useState<Record<string, string>>({})
  const [declaredExtra, setDeclaredExtra] = useState<TemplateEnv[]>([])
  const [customEnv, setCustomEnv] = useState<CustomEnv[]>([])
  const [secretRefs, setSecretRefs] = useState<string[]>([])

  const [billing, setBilling] = useState<LimitsInfo | null>(null)
  useEffect(() => {
    let alive = true
    getLimits()
      .then(b => {
        if (alive) setBilling(b)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [])

  const [testCmd, setTestCmd] = useState('')
  const [serveReport, setServeReport] = useState(true)
  const [primaryValue, setPrimaryValue] = useState('')

  function selectTemplate(t: Template) {
    setTpl(t)
    setCpu(t.cpu || 1)
    setMem(t.memory_mb || 512)
    setStorage(t.storage_mb || 1024)
    const dp = t.default_port ?? t.port
    setPort(dp ? String(dp) : '')
    const canSeedStart = !t.has_server && starterFiles(t).length > 0
    setStart(canSeedStart ? (starterStart(t) ?? t.start_suggestion ?? '') : '')
    setSetup((t.setup_suggestion ?? []).join('\n'))
    const seeded: Record<string, string> = {}
    for (const e of t.env ?? []) {
      seeded[e.name] = e.value ?? (e.required && e.secret ? genSecret() : '')
    }
    setDeclaredEnv(seeded)
    setCustomEnv([])
    setSecretRefs([])

    setTestCmd(kindOf(t) === 'test' ? (t.start_suggestion ?? 'npx playwright test') : '')
    setServeReport(true)
    setPrimaryValue('')
  }

  function clearTemplate() {
    setTpl(null)
  }

  const declared = useMemo<TemplateEnv[]>(() => {
    const names = new Set((tpl?.env ?? []).map(e => e.name))
    return [...(tpl?.env ?? []), ...declaredExtra.filter(e => !names.has(e.name))]
  }, [tpl, declaredExtra])

  const envList = useMemo<string[]>(
    () => buildEnvList(declared, declaredEnv, customEnv),
    [declared, declaredEnv, customEnv],
  )

  const kind: Kind = tpl ? kindOf(tpl) : 'web'

  const previewPort = port ? parseInt(port, 10) : tpl?.default_port ?? tpl?.port ?? 8000
  const previewUrl = absolutePreviewUrl('<id>', previewPort)

  const setupCmds = useMemo(
    () =>
      setup
        .split('\n')
        .map(s => s.trim())
        .filter(Boolean),
    [setup],
  )

  return {
    tpl,
    selectTemplate,
    clearTemplate,
    cpu,
    setCpu,
    mem,
    setMem,
    storage,
    setStorage,
    start,
    setStart,
    port,
    setPort,
    timeout,
    setTimeout,
    idle,
    setIdle,
    lifetime,
    setLifetime,
    setup,
    setSetup,
    declaredEnv,
    setDeclaredEnvVar: (name, value) => setDeclaredEnv(prev => ({ ...prev, [name]: value })),
    declared,
    setDeclaredExtra,
    customEnv,
    setCustomEnv,
    secretRefs,
    setSecretRefs,
    kind,
    testCmd,
    setTestCmd,
    serveReport,
    setServeReport,
    primaryValue,
    setPrimaryValue,
    envList,
    previewPort,
    previewUrl,
    setupCmds,
    plan: billing?.plan ?? null,
  }
}

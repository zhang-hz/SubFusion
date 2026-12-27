import { fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

// jsdom 不支持 CodeMirror 的坐标测量；这里用受控 textarea 替身验证 Raw 同步与只读状态。
vi.mock('../components/CodeEditor', () => ({
  CodeEditor: ({
    value,
    onChange,
    ariaLabel,
    readOnly,
  }: {
    value: string
    onChange?: (value: string) => void
    ariaLabel?: string
    readOnly?: boolean
  }) => (
    <textarea
      aria-label={ariaLabel}
      readOnly={readOnly}
      value={value}
      onChange={(event) => {
        onChange?.(event.target.value)
      }}
    />
  ),
}))

import { ProfileEditorPage } from '../pages/ProfileEditorPage'
import { installApiMock, type ApiMockRoute } from './apiMock'
import { renderRoute } from './render'

const GEOX_DEFAULTS = {
  geoip: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat',
  geosite: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat',
  mmdb: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.metadb',
  asn: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb',
}

const DNS_DEFAULTS = {
  enable: true,
  listen: '',
  ipv6: false,
  'enhanced-mode': 'fake-ip' as const,
  'fake-ip-range': '198.18.0.1/16',
  'fake-ip-filter': ['+.lan', '*.local'],
  'use-hosts': true,
  'respect-rules': false,
  'default-nameserver': ['223.5.5.5', '119.29.29.29'],
  nameserver: ['https://dns.alidns.com/dns-query', 'https://doh.pub/dns-query'],
  fallback: [] as string[],
  'fallback-filter': { geoip: true, 'geoip-code': 'CN', ipcidr: [] as string[], domain: [] as string[] },
  'nameserver-policy': {} as Record<string, string[]>,
}

const GEOIP_DEFAULTS = {
  'geodata-mode': false,
  'geodata-loader': 'memconservative',
  'geo-auto-update': false,
  'geo-update-interval': 24,
  'geox-url': GEOX_DEFAULTS,
}

interface BaseViewOverrides {
  base?: string
  dnsOverrides?: Record<string, unknown>
  geoOverrides?: Record<string, unknown>
  ignoredManaged?: string[]
}

function baseView(overrides: BaseViewOverrides = {}) {
  const dnsOverrides = overrides.dnsOverrides ?? {}
  const geoOverrides = overrides.geoOverrides ?? {}
  return {
    profile_id: 'router',
    base: overrides.base ?? 'mixed-port: 7891\nalpha-section:\n  keep: true\n',
    dns: {
      effective: { ...DNS_DEFAULTS, ...dnsOverrides },
      overrides: dnsOverrides,
      defaults: DNS_DEFAULTS,
    },
    geoip: {
      effective: { ...GEOIP_DEFAULTS, ...geoOverrides },
      overrides: geoOverrides,
      defaults: GEOIP_DEFAULTS,
    },
    managed_dns: {
      keys: ['dns.proxy-server-nameserver', 'dns.proxy-server-nameserver-policy'],
      ignored: overrides.ignoredManaged ?? [],
    },
  }
}

function profile(base: string) {
  return {
    id: 'router',
    name: 'Router',
    enabled: true,
    source_ids: ['vpn1'],
    routing_id: 'rt',
    base,
    output: { mode: 'inline' },
    subscription_url: 'https://sub.example.test/sub/router.yaml',
    current: {
      generation: 'g-current',
      status: 'published',
      stale: false,
      updated_at: '2026-01-02T03:04:05Z',
    },
  }
}

function mockRoutes(view: ReturnType<typeof baseView>, extra: ApiMockRoute[] = []) {
  return installApiMock([
    { match: '/api/profiles/router', body: profile(view.base) },
    { match: '/api/profiles/router/base', body: view },
    { match: '/api/sources', body: [] },
    { match: '/api/routings', body: [] },
    { match: '/api/rulesets/pending', body: { items: [] } },
    ...extra,
  ])
}

async function openBase(user: ReturnType<typeof userEvent.setup>) {
  renderRoute(<ProfileEditorPage />, { path: '/profiles/:id', route: '/profiles/router' })
  await screen.findByRole('heading', { name: 'Router' })
  await user.click(screen.getByRole('tab', { name: 'Base' }))
  await screen.findByText(
    'proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成',
  )
}

describe('Profile Base 结构化 DNS/GeoIP', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('DNS 页面展示有效值、managed Alert，保存后 Raw 同步', async () => {
    const user = userEvent.setup()
    const initial = baseView({
      dnsOverrides: {
        'nameserver-policy': { 'base.example.test': ['https://doh.base.example.test/dns-query'] },
      },
    })
    initial.dns.effective['nameserver-policy'] = {
      'base.example.test': ['https://doh.base.example.test/dns-query'],
    }
    const updatedBase = `mixed-port: 7891
alpha-section:
  keep: true
dns:
  listen: 0.0.0.0:7874
  respect-rules: true
  nameserver:
    - https://dns.alidns.com/dns-query
    - https://doh.pub/dns-query
    - https://doh.custom.example.test/dns-query
  nameserver-policy:
    base.example.test:
      - https://doh.base.example.test/dns-query
    added.example.test:
      - https://doh.added.example.test/dns-query
`
    const updated = baseView({
      base: updatedBase,
      dnsOverrides: {
        listen: '0.0.0.0:7874',
        'respect-rules': true,
        nameserver: [
          'https://dns.alidns.com/dns-query',
          'https://doh.pub/dns-query',
          'https://doh.custom.example.test/dns-query',
        ],
        'nameserver-policy': {
          'base.example.test': ['https://doh.base.example.test/dns-query'],
          'added.example.test': ['https://doh.added.example.test/dns-query'],
        },
      },
    })
    const { requests } = mockRoutes(initial, [
      { match: '/api/profiles/router/base', method: 'PATCH', body: updated },
    ])

    await openBase(user)

    // 顶部 Alert 明确系统生成字段不可编辑。
    expect(
      screen.getByText(/Raw 也不能覆盖它们，保存包含它们的 Base 会返回 422 BASE_MANAGED_DNS/),
    ).toBeInTheDocument()
    // 有效值来自 Base + 模板。
    expect(await screen.findByText('https://dns.alidns.com/dns-query')).toBeInTheDocument()
    expect(screen.getByText('https://doh.base.example.test/dns-query')).toBeInTheDocument()

    // fallback-filter 可展开编辑。
    await user.click(screen.getByText('fallback-filter（展开编辑）'))
    expect(await screen.findByLabelText('geoip-code')).toHaveValue('CN')

    // 编辑 listen、respect-rules、nameserver tags 与 nameserver-policy 行。
    const listen = screen.getByLabelText('listen')
    await user.clear(listen)
    await user.type(listen, '0.0.0.0:7874')
    await user.click(screen.getByRole('switch', { name: 'respect-rules' }))

    const nameserverSelect = screen.getByLabelText('nameserver')
    await user.click(nameserverSelect)
    await user.keyboard('https://doh.custom.example.test/dns-query{enter}')

    await user.click(screen.getByRole('button', { name: /添加域名策略/ }))
    const domainInputs = screen.getAllByLabelText('nameserver-policy 域名')
    await user.type(domainInputs[domainInputs.length - 1], 'added.example.test')
    const serverSelects = screen.getAllByLabelText('nameserver-policy 服务器')
    await user.click(serverSelects[serverSelects.length - 1])
    await user.keyboard('https://doh.added.example.test/dns-query{enter}')

    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    const body = JSON.parse(patch?.body ?? '{}')
    expect(body).toMatchObject({
      dns: {
        listen: '0.0.0.0:7874',
        'respect-rules': true,
        nameserver: [
          'https://dns.alidns.com/dns-query',
          'https://doh.pub/dns-query',
          'https://doh.custom.example.test/dns-query',
        ],
        'nameserver-policy': {
          'base.example.test': ['https://doh.base.example.test/dns-query'],
          'added.example.test': ['https://doh.added.example.test/dns-query'],
        },
      },
    })
    expect(body.dns).not.toHaveProperty('proxy-server-nameserver')
    expect(body.dns).not.toHaveProperty('proxy-server-nameserver-policy')

    // 保存成功后切到 Raw：显示后端返回的新 YAML。
    expect(await screen.findByText('DNS 已保存，Raw YAML 已同步')).toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const editor = await screen.findByLabelText('Profile base YAML')
    expect(editor).toHaveValue(updatedBase)
  })

  it('GeoIP 页面 placeholder 展示内核默认，保存后 Raw 同步', async () => {
    const user = userEvent.setup()
    const initial = baseView()
    const updatedBase = `mixed-port: 7891
alpha-section:
  keep: true
geo-auto-update: true
geox-url:
  geoip: https://geo.example.test/geoip.dat
`
    const updated = baseView({
      base: updatedBase,
      geoOverrides: {
        'geo-auto-update': true,
        'geox-url': { geoip: 'https://geo.example.test/geoip.dat' },
      },
    })
    const { requests } = mockRoutes(initial, [
      { match: '/api/profiles/router/base', method: 'PATCH', body: updated },
    ])

    await openBase(user)
    await user.click(screen.getByRole('tab', { name: 'GeoIP' }))

    // placeholder 展示 mihomo 默认。
    const geoipInput = await screen.findByLabelText('geox-url.geoip')
    expect(geoipInput).toHaveAttribute('placeholder', GEOX_DEFAULTS.geoip)
    expect(await screen.findByText('内核默认（memconservative）')).toBeInTheDocument()

    await user.type(geoipInput, 'https://geo.example.test/geoip.dat')
    const autoUpdate = screen.getByLabelText('geo-auto-update')
    await user.click(autoUpdate)
    await user.click(await screen.findByTitle('开启（true）'))

    await user.click(screen.getByRole('button', { name: /保存 GeoIP/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    expect(JSON.parse(patch?.body ?? '{}')).toEqual({
      geoip: {
        'geo-auto-update': true,
        'geox-url': { geoip: 'https://geo.example.test/geoip.dat' },
      },
    })
    expect(await screen.findByText('GeoIP 已保存，Raw YAML 已同步')).toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    expect(await screen.findByLabelText('Profile base YAML')).toHaveValue(updatedBase)
  })

  it('未展开 fallback-filter 时只提交实际修改的 DNS 字段', async () => {
    const user = userEvent.setup()
    const initial = baseView()
    const updatedBase = 'dns:\n  listen: 0.0.0.0:7874\n'
    const updated = baseView({
      base: updatedBase,
      dnsOverrides: { listen: '0.0.0.0:7874' },
    })
    const { requests } = mockRoutes(initial, [
      { match: '/api/profiles/router/base', method: 'PATCH', body: updated },
    ])

    await openBase(user)
    const listen = screen.getByLabelText('listen')
    await user.clear(listen)
    await user.type(listen, '0.0.0.0:7874')
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    // 折叠的 fallback-filter 不应被当成空值提交。
    expect(JSON.parse(patch?.body ?? '{}')).toEqual({ dns: { listen: '0.0.0.0:7874' } })
  })

  it('GeoIP 恢复内核默认发送 null 删除覆盖，并同步 Raw', async () => {
    const user = userEvent.setup()
    const base = 'geo-auto-update: true\ngeox-url:\n  geoip: https://geo.example.test/geoip.dat\n'
    const initial = baseView({
      base,
      geoOverrides: {
        'geo-auto-update': true,
        'geox-url': { geoip: 'https://geo.example.test/geoip.dat' },
      },
    })
    initial.geoip.effective['geo-auto-update'] = true
    initial.geoip.effective['geox-url'] = {
      ...GEOX_DEFAULTS,
      geoip: 'https://geo.example.test/geoip.dat',
    }
    const updated = baseView({ base: '' })
    const { requests } = mockRoutes(initial, [
      { match: '/api/profiles/router/base', method: 'PATCH', body: updated },
    ])

    await openBase(user)
    await user.click(screen.getByRole('tab', { name: 'GeoIP' }))
    const autoUpdate = await screen.findByLabelText('geo-auto-update')
    expect(autoUpdate).toBeInTheDocument()
    expect(screen.getByLabelText('geox-url.geoip')).toHaveValue('https://geo.example.test/geoip.dat')

    await user.click(screen.getByRole('button', { name: /恢复内核默认/ }))
    await user.click(screen.getByRole('button', { name: /保存 GeoIP/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    expect(JSON.parse(patch?.body ?? '{}')).toEqual({
      geoip: {
        'geo-auto-update': null,
        'geox-url': { geoip: null },
      },
    })
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    expect(await screen.findByLabelText('Profile base YAML')).toHaveValue('')
  })

  it('Raw 保存含受管 DNS 时展示 422 错误且保留文本', async () => {
    const user = userEvent.setup()
    const initial = baseView()
    const managedRaw = 'dns:\n  proxy-server-nameserver: [1.1.1.1]\n'
    const errorBody = {
      error: {
        code: 'BASE_MANAGED_DNS',
        message: 'base must not configure system-generated DNS fields: dns.proxy-server-nameserver',
        details: [
          {
            severity: 'error',
            code: 'BASE_MANAGED_DNS',
            scope: 'profile',
            location: { field: 'dns.proxy-server-nameserver' },
            message:
              'dns.proxy-server-nameserver is generated from sources automatically and cannot be configured in the profile base',
            hint: 'remove dns.proxy-server-nameserver from the profile base; the generated value always wins',
          },
        ],
      },
    }
    mockRoutes(initial, [
      {
        match: '/api/profiles/router',
        method: 'PATCH',
        status: 422,
        body: errorBody,
      },
    ])

    await openBase(user)
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const editor = await screen.findByLabelText('Profile base YAML')
    fireEvent.change(editor, { target: { value: managedRaw } })
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    expect((await screen.findAllByText(/BASE_MANAGED_DNS/)).length).toBeGreaterThan(0)
    expect(
      screen.getAllByText(/generated from sources automatically and cannot be configured/).length,
    ).toBeGreaterThan(0)
    // 不静默丢弃：Raw 文本仍是用户输入。
    expect(editor).toHaveValue(managedRaw)
  })

  it('DNS 有未保存修改时 Raw 只读并提示', async () => {
    const user = userEvent.setup()
    mockRoutes(baseView())

    await openBase(user)
    // DNS 修改后切 Raw：Raw 只读并提示。
    const listen = screen.getByLabelText('listen')
    await user.type(listen, '0.0.0.0:7874')
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    expect(await screen.findByText('DNS / GeoIP 有未保存修改')).toBeInTheDocument()
    expect(screen.getByLabelText('Profile base YAML')).toHaveAttribute('readonly')
  })

  it('Raw 有未保存修改时 DNS 子页只读并可放弃', async () => {
    const user = userEvent.setup()
    mockRoutes(baseView())

    await openBase(user)
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const editor = await screen.findByLabelText('Profile base YAML')
    fireEvent.change(editor, { target: { value: '# raw note\n' } })
    await user.click(screen.getByRole('tab', { name: 'DNS' }))
    expect((await screen.findAllByText('Raw 有未保存修改')).length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: /保存 DNS/ })).toBeDisabled()
    // 放弃 Raw 修改后恢复可编辑。
    const discardButtons = screen.getAllByRole('button', { name: '放弃 Raw 修改' })
    await user.click(discardButtons[discardButtons.length - 1])
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /保存 DNS/ })).toBeEnabled()
    })
  })

  it('Raw 保存后重新拉取 Base 视图，DNS 页同步新值', async () => {
    const user = userEvent.setup()
    const oldNameserver = 'https://old.example.test/dns-query'
    const newNameserver = 'https://new.example.test/dns-query'
    const oldPolicyServer = 'https://old-policy.example.test/dns-query'
    const initialBase =
      `dns:\n  nameserver:\n    - ${oldNameserver}\n  nameserver-policy:\n    old-policy.test:\n      - ${oldPolicyServer}\n`
    const savedBase = `dns:\n  nameserver:\n    - ${newNameserver}\n`
    const initial = baseView({
      base: initialBase,
      dnsOverrides: {
        nameserver: [oldNameserver],
        'nameserver-policy': { 'old-policy.test': [oldPolicyServer] },
      },
    })
    initial.dns.effective.nameserver = [oldNameserver]
    initial.dns.effective['nameserver-policy'] = { 'old-policy.test': [oldPolicyServer] }
    const refreshed = baseView({
      base: savedBase,
      dnsOverrides: { nameserver: [newNameserver] },
    })
    refreshed.dns.effective.nameserver = [newNameserver]

    let saved = false
    const calls: { method: string; url: string; body: string | null }[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const request = new Request(new URL(String(input), 'http://localhost'), init)
        const path = new URL(request.url).pathname
        const method = request.method.toUpperCase()
        const body = typeof init?.body === 'string' ? init.body : null
        calls.push({ method, url: path, body })
        const respond = (status: number, payload: unknown) =>
          new Response(JSON.stringify(payload), {
            status,
            headers: { 'Content-Type': 'application/json' },
          })
        if (method === 'GET' && path === '/api/profiles/router') {
          return respond(200, profile(saved ? savedBase : initialBase))
        }
        if (method === 'GET' && path === '/api/profiles/router/base') {
          return respond(200, saved ? refreshed : initial)
        }
        if (method === 'GET' && path === '/api/sources') {
          return respond(200, [])
        }
        if (method === 'GET' && path === '/api/routings') {
          return respond(200, [])
        }
        if (method === 'GET' && path === '/api/rulesets/pending') {
          return respond(200, { items: [] })
        }
        if (method === 'GET' && path === '/api/profiles') {
          return respond(200, [])
        }
        if (method === 'PATCH' && path === '/api/profiles/router') {
          saved = true
          return respond(200, profile(savedBase))
        }
        return respond(404, { error: { code: 'TEST_NOT_MOCKED', message: `${method} ${path}` } })
      }),
    )

    await openBase(user)
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const editor = await screen.findByLabelText('Profile base YAML')
    fireEvent.change(editor, { target: { value: savedBase } })
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))
    await waitFor(() => {
      expect(calls.some((call) => call.method === 'PATCH' && call.url === '/api/profiles/router')).toBe(
        true,
      )
    })
    // Raw 保存后 invalidate Base 查询并重新拉取。
    await waitFor(() => {
      expect(
        calls.filter((call) => call.method === 'GET' && call.url === '/api/profiles/router/base')
          .length,
      ).toBeGreaterThan(1)
    })
    await user.click(screen.getByRole('tab', { name: 'DNS' }))
    expect(await screen.findByText(newNameserver)).toBeInTheDocument()
    expect(screen.queryByText(oldNameserver)).not.toBeInTheDocument()
    expect(screen.queryByDisplayValue('old-policy.test')).not.toBeInTheDocument()
    expect(screen.queryByText(oldPolicyServer)).not.toBeInTheDocument()
  })
})

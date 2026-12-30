import { fireEvent, screen, waitFor, within } from '@testing-library/react'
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

import { appRoutes } from '../router'
import { useAppStore } from '../store/app'
import { ProfileEditorPage } from '../pages/ProfileEditorPage'
import {
  GEOX_DEFAULTS,
  baseView,
  mockRoutes,
  profile,
  profileSummary,
} from './profileBaseFixtures'
import { installApiMock } from './apiMock'
import { renderApp, renderRoute } from './render'

/** 取 Alert 的 AntD 关闭按钮；仅 info/warning 提示带该按钮。 */
function alertCloseButton(alert: HTMLElement): HTMLElement {
  const button = alert.querySelector<HTMLElement>('.ant-alert-close-icon')
  if (!button) {
    throw new Error('Alert 缺少关闭按钮')
  }
  return button
}

async function openBase(user: ReturnType<typeof userEvent.setup>) {
  renderRoute(<ProfileEditorPage />, { path: '/profiles/:id', route: '/profiles/router' })
  await screen.findByRole('heading', { name: 'Router' })
  await user.click(screen.getByRole('tab', { name: 'Base' }))
  await screen.findByRole('tab', { name: 'Raw' })
}

beforeEach(() => {
  useAppStore.setState({ currentProfileId: 'router' })
})

describe('Profile Base：GeoIP 与 Raw', () => {
  it('Base 不再提供旧 DNS 表单与固定 DNS 提示，仅保留 GeoIP 与 Raw 子页', async () => {
    const user = userEvent.setup()
    installApiMock([
      {
        match: '/api/auth/me',
        body: { authenticated: true, csrf_token: 'csrf-test', expires_at: '2099-01-01T00:00:00Z' },
      },
      { match: '/api/profiles', body: [profileSummary('router', 'Router')] },
      { match: '/api/profiles/router', body: profile('mixed-port: 7891\n', { id: 'router', name: 'Router' }) },
      { match: '/api/profiles/router/base', body: baseView({}, 'router') },
      { match: '/api/sources', body: [] },
      { match: '/api/routings', body: [] },
    ])
    renderApp(appRoutes, { route: '/profiles/router' })
    await screen.findByRole('heading', { name: 'Router' })
    await user.click(screen.getByRole('tab', { name: 'Base' }))

    expect(await screen.findByRole('tab', { name: 'GeoIP' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Raw' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'DNS' })).not.toBeInTheDocument()
    expect(screen.queryByText('DNS 由 DNS 配置页管理')).not.toBeInTheDocument()
    expect(
      screen.queryByText(
        'proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成',
      ),
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '前往 DNS 配置' })).not.toBeInTheDocument()
    // 旧 DNS 表单字段不再出现在 Base 中。
    expect(screen.queryByLabelText('nameserver')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('nameserver-policy 域名')).not.toBeInTheDocument()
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

  it('Raw 保存含受管 DNS 时展示 422 BASE_MANAGED_DNS 且保留文本', async () => {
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

  it('模型存在时 Raw 写 nameserver 展示 422 BASE_DNS_MODEL_MANAGED 且保留文本', async () => {
    const user = userEvent.setup()
    const initial = baseView()
    const modelOwnedRaw = 'dns:\n  nameserver:\n    - 1.1.1.1\n'
    const errorBody = {
      error: {
        code: 'BASE_DNS_MODEL_MANAGED',
        message: 'profile has a DNS model; base must not configure model-owned DNS fields: dns.nameserver',
        details: [
          {
            severity: 'error',
            code: 'BASE_DNS_MODEL_MANAGED',
            scope: 'profile',
            location: { field: 'dns.nameserver' },
            message:
              'profile has a DNS model; base must not configure model-owned DNS field dns.nameserver',
            hint: 'edit DNS through the DNS configuration page (PUT /api/profiles/:id/dns)',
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
    fireEvent.change(editor, { target: { value: modelOwnedRaw } })
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    expect((await screen.findAllByText(/BASE_DNS_MODEL_MANAGED/)).length).toBeGreaterThan(0)
    expect(
      screen.getAllByText(/base must not configure model-owned DNS field dns\.nameserver/).length,
    ).toBeGreaterThan(0)
    expect(screen.getAllByText(/PUT \/api\/profiles\/:id\/dns/).length).toBeGreaterThan(0)
    expect(editor).toHaveValue(modelOwnedRaw)
  })

  it('GeoIP 有未保存修改时 Raw 只读并提示，顶部保存被阻断', async () => {
    const user = userEvent.setup()
    mockRoutes(baseView())

    await openBase(user)
    await user.click(screen.getByRole('tab', { name: 'GeoIP' }))
    const geoipInput = await screen.findByLabelText('geox-url.geoip')
    await user.type(geoipInput, 'https://draft.example.test/geoip.dat')
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const rawPane = document.querySelector<HTMLElement>('.ant-tabs-content-active')
    if (!rawPane) {
      throw new Error('未找到 Raw 子页')
    }
    // 页面里还有未保存 Tag；按 Alert 容器定位警告本身。
    const geoipDirtyAlert = (await within(rawPane).findAllByText('GeoIP 有未保存修改'))
      .map((element) => element.closest<HTMLElement>('.ant-alert'))
      .find((element): element is HTMLElement => element !== null)
    if (!geoipDirtyAlert) {
      throw new Error('未找到 GeoIP 未保存修改警告')
    }
    expect(screen.getByLabelText('Profile base YAML')).toHaveAttribute('readonly')
    // 警告可关闭；关闭提示不解除真正阻断保存的只读状态。
    await user.click(alertCloseButton(geoipDirtyAlert))
    await waitFor(() => {
      expect(geoipDirtyAlert).toHaveAttribute('data-show', 'false')
    })
    expect(screen.getByLabelText('Profile base YAML')).toHaveAttribute('readonly')

    await user.click(screen.getByRole('button', { name: /保\s*存/ }))
    expect(
      await screen.findByText('Base 的 GeoIP 有未保存修改，请先在 GeoIP 子页保存'),
    ).toBeInTheDocument()
  })

  it('Raw 有未保存修改时 GeoIP 子页只读并可放弃 Raw 修改', async () => {
    const user = userEvent.setup()
    mockRoutes(baseView())

    await openBase(user)
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const editor = await screen.findByLabelText('Profile base YAML')
    fireEvent.change(editor, { target: { value: '# raw note\n' } })
    await user.click(screen.getByRole('tab', { name: 'GeoIP' }))
    expect((await screen.findAllByText('Raw 有未保存修改')).length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: /保存 GeoIP/ })).toBeDisabled()
    // 放弃 Raw 修改后恢复可编辑。
    const discardButtons = screen.getAllByRole('button', { name: '放弃 Raw 修改' })
    await user.click(discardButtons[discardButtons.length - 1] as HTMLElement)
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /保存 GeoIP/ })).toBeEnabled()
    })
  })

  it('Raw 保存后重新拉取 Base 视图，GeoIP 页同步新值', async () => {
    const user = userEvent.setup()
    const oldUrl = 'https://old-geo.example.test/geoip.dat'
    const newUrl = 'https://new-geo.example.test/geoip.dat'
    const initialBase = `geox-url:\n  geoip: ${oldUrl}\n`
    const savedBase = `geox-url:\n  geoip: ${newUrl}\n`
    const initial = baseView({
      base: initialBase,
      geoOverrides: { 'geox-url': { geoip: oldUrl } },
    })
    const refreshed = baseView({
      base: savedBase,
      geoOverrides: { 'geox-url': { geoip: newUrl } },
    })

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
      expect(
        calls.some((call) => call.method === 'PATCH' && call.url === '/api/profiles/router'),
      ).toBe(true)
    })
    // Raw 保存后 invalidate Base 查询并重新拉取。
    await waitFor(() => {
      expect(
        calls.filter((call) => call.method === 'GET' && call.url === '/api/profiles/router/base')
          .length,
      ).toBeGreaterThan(1)
    })
    await user.click(screen.getByRole('tab', { name: 'GeoIP' }))
    await waitFor(() => {
      expect(screen.getByLabelText('geox-url.geoip')).toHaveValue(newUrl)
    })
    expect(screen.queryByDisplayValue(oldUrl)).not.toBeInTheDocument()
  })
})

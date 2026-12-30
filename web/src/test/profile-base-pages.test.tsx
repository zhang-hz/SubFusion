import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

// jsdom 不支持 CodeMirror 的坐标测量；这里用受控 textarea 替身验证 Raw 保存与 422 展示。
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

import { GeoIPConfigPage } from '../pages/ProfileBaseConfigPage'
import { appRoutes } from '../router'
import { useAppStore } from '../store/app'
import { installApiMock, type ApiMockRoute } from './apiMock'
import { dnsView } from './dnsFixtures'
import {
  GEOX_DEFAULTS,
  baseView,
  profile,
  profileSummary,
} from './profileBaseFixtures'
import { renderApp, renderRoute } from './render'

const SESSION = {
  authenticated: true,
  csrf_token: 'csrf-test',
  expires_at: '2099-01-01T00:00:00Z',
}

const ROUTER_GEOIP = 'https://geo.router.example.test/geoip.dat'
const BACKUP_GEOIP = 'https://geo.backup.example.test/geoip.dat'
const ROUTER_BASE = `mixed-port: 7891\nalpha-section:\n  keep: true\ngeox-url:\n  geoip: ${ROUTER_GEOIP}\n`
const BACKUP_BASE = `mixed-port: 7892\ngeox-url:\n  geoip: ${BACKUP_GEOIP}\n`

const routerView = baseView(
  { base: ROUTER_BASE, geoOverrides: { 'geox-url': { geoip: ROUTER_GEOIP } } },
  'router',
)
const backupView = baseView(
  { base: BACKUP_BASE, geoOverrides: { 'geox-url': { geoip: BACKUP_GEOIP } } },
  'backup',
)

function appMocks({
  profiles,
  details,
  bases,
  extra = [],
}: {
  profiles: unknown[]
  details: Record<string, unknown>
  bases: Record<string, unknown>
  extra?: ApiMockRoute[]
}) {
  return installApiMock([
    { match: '/api/auth/me', body: SESSION },
    { match: '/api/profiles', body: profiles },
    ...Object.entries(details).map(([id, body]) => ({
      match: `/api/profiles/${id}`,
      body,
    })),
    ...Object.entries(bases).map(([id, body]) => ({
      match: `/api/profiles/${id}/base`,
      body,
    })),
    ...extra,
  ])
}

function twoProfileMocks(extra: ApiMockRoute[] = []) {
  return appMocks({
    profiles: [profileSummary('router', 'Router'), profileSummary('backup', 'Backup')],
    details: {
      router: profile(ROUTER_BASE, { id: 'router', name: 'Router' }),
      backup: profile(BACKUP_BASE, { id: 'backup', name: 'Backup' }),
    },
    bases: { router: routerView, backup: backupView },
    extra,
  })
}

/**
 * AntD 确认弹窗在 jsdom 中不会播放完退场动画，取消后旧弹窗仍留在 DOM 中；
 * 因此按弹窗数量递增定位当前活动弹窗，再用 within 限定操作范围。
 */
async function activeDialog(expectedCount: number): Promise<HTMLElement> {
  await waitFor(() => {
    expect(screen.queryAllByRole('dialog')).toHaveLength(expectedCount)
  })
  return screen.queryAllByRole('dialog')[expectedCount - 1] as HTMLElement
}

beforeEach(() => {
  useAppStore.setState({ currentProfileId: 'router' })
})

/** 取 Alert 的 AntD 关闭按钮；仅 info/warning 提示带该按钮。 */
function alertCloseButton(alert: HTMLElement): HTMLElement {
  const button = alert.querySelector<HTMLElement>('.ant-alert-close-icon')
  if (!button) {
    throw new Error('Alert 缺少关闭按钮')
  }
  return button
}

describe('顶层 GeoIP 配置页', () => {
  it('侧栏入口进入 GeoIP 页面，默认 GeoIP 子 Tab，顶部提供 DNS 配置入口与 Raw', async () => {
    const user = userEvent.setup()
    appMocks({
      profiles: [profileSummary('router', 'Router')],
      details: { router: profile(ROUTER_BASE, { id: 'router', name: 'Router' }) },
      bases: { router: routerView },
      extra: [{ match: '/api/profiles/router/dns', body: dnsView() }],
    })
    const { router } = renderApp(appRoutes, { route: '/geoip' })

    expect(await screen.findByRole('heading', { name: 'GeoIP 配置' })).toBeInTheDocument()
    expect(await screen.findByText('当前 Profile：Router')).toBeInTheDocument()
    // 页面级归属/管理提示已移除，进入 DNS 页的便利由顶部按钮提供。
    expect(screen.queryByText('这些配置归属于当前 Profile')).not.toBeInTheDocument()
    expect(screen.queryByText(/归属 Profile：Router。/)).not.toBeInTheDocument()
    expect(screen.queryByText('DNS 由 DNS 配置页管理')).not.toBeInTheDocument()
    expect(
      screen.queryByText(
        'proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成',
      ),
    ).not.toBeInTheDocument()
    expect(await screen.findByRole('tab', { name: 'GeoIP', selected: true })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Raw' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'DNS' })).not.toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: /GeoIP 配置/ })).toHaveClass(
      'ant-menu-item-selected',
    )
    expect(screen.getByRole('menuitem', { name: /DNS 配置/ })).toBeInTheDocument()
    const dnsButton = screen.getByRole('button', { name: 'DNS 配置' })
    expect(dnsButton).toBeInTheDocument()
    expect(document.querySelector('.ant-breadcrumb')).toHaveTextContent('GeoIP 配置')
    expect(await screen.findByLabelText('geox-url.geoip')).toHaveValue(ROUTER_GEOIP)
    expect(screen.getByLabelText('geox-url.geoip')).toHaveAttribute(
      'placeholder',
      GEOX_DEFAULTS.geoip,
    )
    expect(screen.getByRole('button', { name: /返回 Profile 编辑/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /打开预览/ })).toBeInTheDocument()

    await user.click(dnsButton)
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/dns')
    })
    expect(await screen.findByRole('heading', { name: 'DNS 配置' })).toBeInTheDocument()
  })

  it('旧 Base 受管 DNS 字段警告可关闭', async () => {
    const user = userEvent.setup()
    appMocks({
      profiles: [profileSummary('router', 'Router')],
      details: { router: profile(ROUTER_BASE, { id: 'router', name: 'Router' }) },
      bases: {
        router: baseView(
          {
            base: ROUTER_BASE,
            geoOverrides: { 'geox-url': { geoip: ROUTER_GEOIP } },
            ignoredManaged: ['dns.proxy-server-nameserver'],
          },
          'router',
        ),
      },
    })
    renderApp(appRoutes, { route: '/geoip' })

    const alert = (await screen.findByText('旧 Base 包含系统自动生成的 DNS 字段')).closest<HTMLElement>(
      '.ant-alert',
    )
    if (!alert) {
      throw new Error('未找到受管 DNS 字段警告')
    }
    await user.click(alertCloseButton(alert))
    await waitFor(() => {
      expect(alert).toHaveAttribute('data-show', 'false')
    })
  })

  it('无 Profile 时显示空态与去 Profiles，且不请求 Base', async () => {
    const user = userEvent.setup()
    useAppStore.setState({ currentProfileId: null })
    const { requests } = appMocks({ profiles: [], details: {}, bases: {} })
    const { router } = renderApp(appRoutes, { route: '/geoip' })

    expect(
      await screen.findByText(
        '尚未创建 Profile；GeoIP 配置归属于 Profile，请先创建 Profile。',
      ),
    ).toBeInTheDocument()
    expect(requests.some((request) => request.url.endsWith('/base'))).toBe(false)
    await user.click(screen.getByRole('button', { name: /去 Profiles/ }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/profiles')
    })
  })

  it('Profile 存在但未选择或已删除时显示空态', async () => {
    appMocks({
      profiles: [profileSummary('router', 'Router')],
      details: { router: profile(ROUTER_BASE) },
      bases: { router: routerView },
    })
    useAppStore.setState({ currentProfileId: null })
    const first = renderRoute(<GeoIPConfigPage />, { path: '/geoip', route: '/geoip' })
    expect(
      await screen.findByText(
        '尚未选择 Profile；请在顶部 Profile Select 选择，或到 Profiles 创建。',
      ),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /去 Profiles/ })).toBeInTheDocument()
    first.unmount()

    useAppStore.setState({ currentProfileId: 'gone' })
    renderRoute(<GeoIPConfigPage />, { path: '/geoip', route: '/geoip' })
    expect(
      await screen.findByText(/当前选中的 Profile（gone）不存在或已被删除/),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /去 Profiles/ })).toBeInTheDocument()
  })

  it('GeoIP 顶层页默认打开 GeoIP 子 Tab 并保存，Raw 同步', async () => {
    const user = userEvent.setup()
    const updatedBase = `mixed-port: 7891\nalpha-section:\n  keep: true\ngeo-auto-update: true\ngeox-url:\n  geoip: https://geo.example.test/geoip.dat\n`
    const updated = baseView(
      {
        base: updatedBase,
        geoOverrides: {
          'geo-auto-update': true,
          'geox-url': { geoip: 'https://geo.example.test/geoip.dat' },
        },
      },
      'router',
    )
    const { requests } = appMocks({
      profiles: [profileSummary('router', 'Router')],
      details: { router: profile(ROUTER_BASE) },
      bases: { router: baseView({ base: ROUTER_BASE }, 'router') },
      extra: [{ match: '/api/profiles/router/base', method: 'PATCH', body: updated }],
    })
    renderApp(appRoutes, { route: '/geoip' })

    expect(await screen.findByRole('tab', { name: 'GeoIP', selected: true })).toBeInTheDocument()
    const geoipInput = await screen.findByLabelText('geox-url.geoip')
    expect(geoipInput).toHaveAttribute('placeholder', GEOX_DEFAULTS.geoip)
    await user.clear(geoipInput)
    await user.type(geoipInput, 'https://geo.example.test/geoip.dat')
    await user.click(screen.getByLabelText('geo-auto-update'))
    await user.click(await screen.findByTitle('开启（true）'))
    await user.click(screen.getByRole('button', { name: /保存 GeoIP/ }))

    await waitFor(() => {
      expect(
        requests.some(
          (request) =>
            request.method === 'PATCH' && request.url === '/api/profiles/router/base',
        ),
      ).toBe(true)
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

  it('GeoIP 恢复内核默认：发送 null 删除覆盖并同步 Raw', async () => {
    const user = userEvent.setup()
    const base = `geo-auto-update: true\ngeox-url:\n  geoip: ${ROUTER_GEOIP}\n`
    const initial = baseView(
      {
        base,
        geoOverrides: { 'geo-auto-update': true, 'geox-url': { geoip: ROUTER_GEOIP } },
      },
      'router',
    )
    const updated = baseView({ base: '' }, 'router')
    const { requests } = appMocks({
      profiles: [profileSummary('router', 'Router')],
      details: { router: profile(base) },
      bases: { router: initial },
      extra: [{ match: '/api/profiles/router/base', method: 'PATCH', body: updated }],
    })
    renderApp(appRoutes, { route: '/geoip' })

    expect(await screen.findByLabelText('geox-url.geoip')).toHaveValue(ROUTER_GEOIP)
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

  it('Raw 保存含受管 DNS 时展示 422 错误并保留文本', async () => {
    const user = userEvent.setup()
    const managedRaw = 'dns:\n  proxy-server-nameserver: [1.1.1.1]\n'
    const errorBody = {
      error: {
        code: 'BASE_MANAGED_DNS',
        message:
          'base must not configure system-generated DNS fields: dns.proxy-server-nameserver',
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
    const { requests } = appMocks({
      profiles: [profileSummary('router', 'Router')],
      details: { router: profile(ROUTER_BASE) },
      bases: { router: routerView },
      extra: [
        {
          match: '/api/profiles/router',
          method: 'PATCH',
          status: 422,
          body: errorBody,
        },
      ],
    })
    renderApp(appRoutes, { route: '/geoip' })

    await screen.findByRole('tab', { name: 'GeoIP', selected: true })
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const editor = await screen.findByLabelText('Profile base YAML')
    fireEvent.change(editor, { target: { value: managedRaw } })
    const saveRaw = screen.getByRole('button', { name: /保存 Raw/ })
    await waitFor(() => {
      expect(saveRaw).toBeEnabled()
    })
    await user.click(saveRaw)

    await waitFor(() => {
      expect(
        requests.some(
          (request) => request.method === 'PATCH' && request.url === '/api/profiles/router',
        ),
      ).toBe(true)
    })
    const patch = requests.find(
      (request) => request.method === 'PATCH' && request.url === '/api/profiles/router',
    )
    expect(JSON.parse(patch?.body ?? '{}')).toMatchObject({
      base: managedRaw,
      name: 'Router',
      routing_id: 'rt',
      source_ids: ['vpn1'],
    })
    expect((await screen.findAllByText(/BASE_MANAGED_DNS/)).length).toBeGreaterThan(0)
    expect(
      screen.getAllByText(/generated from sources automatically and cannot be configured/).length,
    ).toBeGreaterThan(0)
    // 不静默丢弃：Raw 文本仍是用户输入。
    expect(editor).toHaveValue(managedRaw)
  })

  it('切换 Profile 重新加载对应 Base，未保存修改先确认不静默丢失', async () => {
    const user = userEvent.setup()
    twoProfileMocks()
    renderApp(appRoutes, { route: '/geoip' })

    expect(await screen.findByText('当前 Profile：Router')).toBeInTheDocument()
    expect(await screen.findByLabelText('geox-url.geoip')).toHaveValue(ROUTER_GEOIP)

    await user.click(screen.getByRole('combobox', { name: '当前 Profile' }))
    await user.click(await screen.findByText('Backup'))
    expect(await screen.findByText('当前 Profile：Backup')).toBeInTheDocument()
    expect(await screen.findByLabelText('geox-url.geoip')).toHaveValue(BACKUP_GEOIP)

    const geoipInput = screen.getByLabelText('geox-url.geoip')
    await user.clear(geoipInput)
    await user.type(geoipInput, 'https://geo.backup.example.test/edited.dat')
    expect(screen.getByText('有未保存修改')).toBeInTheDocument()

    await user.click(screen.getByRole('combobox', { name: '当前 Profile' }))
    await user.click(await screen.findByText('Router'))
    const firstDialog = await activeDialog(1)
    expect(within(firstDialog).getAllByText('切换 Profile？').length).toBeGreaterThan(0)
    await user.click(within(firstDialog).getByRole('button', { name: /留在当前 Profile/ }))
    expect(screen.getByText('当前 Profile：Backup')).toBeInTheDocument()
    expect(screen.getByLabelText('geox-url.geoip')).toHaveValue(
      'https://geo.backup.example.test/edited.dat',
    )

    await user.click(screen.getByRole('combobox', { name: '当前 Profile' }))
    await user.click(await screen.findByText('Router'))
    const secondDialog = await activeDialog(2)
    await user.click(within(secondDialog).getByRole('button', { name: /放弃修改并切换/ }))
    expect(await screen.findByText('当前 Profile：Router')).toBeInTheDocument()
    expect(await screen.findByLabelText('geox-url.geoip')).toHaveValue(ROUTER_GEOIP)
  })

  it('有未保存修改时从侧栏离开会确认，取消保留草稿，确认后进入目标页', async () => {
    const user = userEvent.setup()
    appMocks({
      profiles: [profileSummary('router', 'Router')],
      details: { router: profile(ROUTER_BASE, { id: 'router', name: 'Router' }) },
      bases: { router: routerView },
      extra: [{ match: '/api/profiles/router/dns', body: dnsView() }],
    })
    const { router } = renderApp(appRoutes, { route: '/geoip' })

    expect(await screen.findByText('当前 Profile：Router')).toBeInTheDocument()
    const geoipInput = await screen.findByLabelText('geox-url.geoip')
    await user.clear(geoipInput)
    await user.type(geoipInput, 'https://geo.draft.example.test/geoip.dat')

    await user.click(screen.getByRole('menuitem', { name: /DNS 配置/ }))
    const firstDialog = await activeDialog(1)
    expect(within(firstDialog).getAllByText('离开当前页面？').length).toBeGreaterThan(0)
    await user.click(within(firstDialog).getByRole('button', { name: /留在本页/ }))
    expect(router.state.location.pathname).toBe('/geoip')
    expect(screen.getByLabelText('geox-url.geoip')).toHaveValue(
      'https://geo.draft.example.test/geoip.dat',
    )

    await user.click(screen.getByRole('menuitem', { name: /DNS 配置/ }))
    const secondDialog = await activeDialog(2)
    await user.click(within(secondDialog).getByRole('button', { name: /放弃修改并离开/ }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/dns')
    })
    expect(await screen.findByRole('heading', { name: 'DNS 配置' })).toBeInTheDocument()
    expect(await screen.findByRole('tab', { name: 'DNS 源', selected: true })).toBeInTheDocument()
  })
})

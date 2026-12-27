import { expect, test, type Page } from '@playwright/test'

/**
 * 顶层 DNS / GeoIP 配置页的真实浏览器链路（mock 管理 API）：侧栏入口、默认子 Tab、
 * DNS/GeoIP 保存、Raw 受管 DNS 422、切换 Profile 刷新与未保存确认、空态与窄屏隐藏编辑器。
 * 真实 Go 后端与生成链路由 scripts/e2e-smoke.sh 与 Go 集成测试覆盖。
 */
const session = {
  authenticated: true,
  csrf_token: 'e2e-csrf',
  expires_at: '2099-01-01T00:00:00Z',
}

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
  'enhanced-mode': 'fake-ip',
  'fake-ip-range': '198.18.0.1/16',
  'fake-ip-filter': ['+.lan', '*.local'],
  'use-hosts': true,
  'respect-rules': false,
  'default-nameserver': ['223.5.5.5', '119.29.29.29'],
  nameserver: ['https://dns.alidns.com/dns-query', 'https://doh.pub/dns-query'],
  fallback: [],
  'fallback-filter': { geoip: true, 'geoip-code': 'CN', ipcidr: [], domain: [] },
  'nameserver-policy': {},
}

const GEOIP_DEFAULTS = {
  'geodata-mode': false,
  'geodata-loader': 'memconservative',
  'geo-auto-update': false,
  'geo-update-interval': 24,
  'geox-url': GEOX_DEFAULTS,
}

const MANAGED_DNS_ERROR = {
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

interface ProfileState {
  id: string
  name: string
  mixedPort: number
  raw: string
  dnsOverrides: Record<string, unknown>
  geoOverrides: Record<string, unknown>
}

function makeState(id: string, name: string, mixedPort: number, listen: string): ProfileState {
  return {
    id,
    name,
    mixedPort,
    raw: `mixed-port: ${mixedPort}\ndns:\n  listen: ${listen}\n`,
    dnsOverrides: { listen },
    geoOverrides: {},
  }
}

/** 结构化保存后按覆盖重建最小 Raw，让 Raw 页与 Profile 详情保持一致。 */
function syncRaw(state: ProfileState): void {
  const geoip = (state.geoOverrides['geox-url'] as Record<string, string> | undefined)?.geoip
  let raw = `mixed-port: ${state.mixedPort}\n`
  if (state.geoOverrides['geo-auto-update'] !== undefined) {
    raw += `geo-auto-update: ${String(state.geoOverrides['geo-auto-update'])}\n`
  }
  if (geoip) {
    raw += `geox-url:\n  geoip: ${geoip}\n`
  }
  if (typeof state.dnsOverrides.listen === 'string') {
    raw += `dns:\n  listen: ${state.dnsOverrides.listen}\n`
  }
  state.raw = raw
}

function summary(state: ProfileState) {
  return {
    id: state.id,
    name: state.name,
    enabled: true,
    source_count: 1,
    routing_id: 'rt',
  }
}

function profileDetail(state: ProfileState) {
  return {
    ...summary(state),
    source_ids: ['vpn1'],
    base: state.raw,
    output: { mode: 'inline' },
    subscription_url: `https://sub.example.test/sub/${state.id}.yaml`,
  }
}

function baseView(state: ProfileState) {
  const fallbackFilter = {
    ...DNS_DEFAULTS['fallback-filter'],
    ...((state.dnsOverrides['fallback-filter'] as Record<string, unknown> | undefined) ?? {}),
  }
  return {
    profile_id: state.id,
    base: state.raw,
    dns: {
      effective: { ...DNS_DEFAULTS, ...state.dnsOverrides, 'fallback-filter': fallbackFilter },
      overrides: state.dnsOverrides,
      defaults: DNS_DEFAULTS,
    },
    geoip: {
      effective: { ...GEOIP_DEFAULTS, ...state.geoOverrides },
      overrides: state.geoOverrides,
      defaults: GEOIP_DEFAULTS,
    },
    managed_dns: {
      keys: ['dns.proxy-server-nameserver', 'dns.proxy-server-nameserver-policy'],
      ignored: [],
    },
  }
}

async function mockApi(page: Page, states: ProfileState[]): Promise<void> {
  const byId = new Map(states.map((state) => [state.id, state]))
  await page.route(
    (url) => url.pathname.startsWith('/api/'),
    async (route) => {
      const request = route.request()
      const path = new URL(request.url()).pathname
      const method = request.method()
      const json = (body: unknown, status = 200) =>
        route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })

      if (method === 'GET' && path === '/api/auth/me') {
        return json(session)
      }
      if (method === 'GET' && path === '/api/profiles') {
        return json(states.map(summary))
      }
      if (method === 'GET' && path === '/api/sources') {
        return json([])
      }
      if (method === 'GET' && path === '/api/routings') {
        return json([])
      }
      if (method === 'GET' && path === '/api/rulesets/pending') {
        return json({ items: [] })
      }
      if (method === 'GET' && path === '/api/settings') {
        return json({ public_base_url: 'https://sub.example.test' })
      }

      const profileMatch = /^\/api\/profiles\/([^/]+)(\/base)?$/.exec(path)
      if (profileMatch) {
        const state = byId.get(decodeURIComponent(profileMatch[1] ?? ''))
        if (!state) {
          return json({ error: { code: 'NOT_FOUND', message: 'Profile 不存在' } }, 404)
        }
        if (method === 'GET' && profileMatch[2] === '/base') {
          return json(baseView(state))
        }
        if (method === 'GET') {
          return json(profileDetail(state))
        }
        if (method === 'PATCH' && profileMatch[2] === '/base') {
          const body = request.postDataJSON() as {
            dns?: Record<string, unknown>
            geoip?: Record<string, unknown>
          }
          if (body.dns) {
            Object.assign(state.dnsOverrides, body.dns)
          }
          if (body.geoip) {
            Object.assign(state.geoOverrides, body.geoip)
          }
          syncRaw(state)
          return json(baseView(state))
        }
        if (method === 'PATCH') {
          const body = request.postDataJSON() as { base?: string }
          const raw = body.base ?? ''
          if (raw.includes('proxy-server-nameserver')) {
            return json(MANAGED_DNS_ERROR, 422)
          }
          state.raw = raw
          return json(profileDetail(state))
        }
      }
      return json({ error: { code: 'E2E_NOT_MOCKED', message: `${method} ${path}` } }, 404)
    },
  )
}

async function pasteIntoBaseEditor(page: Page, content: string): Promise<void> {
  const editor = page.locator('.cm-content[aria-label="Profile base YAML"]')
  await editor.click()
  await page.keyboard.press('Control+A')
  await page.evaluate((text) => {
    const active = document.activeElement as HTMLElement | null
    const target =
      (active?.closest('.cm-editor')?.querySelector('.cm-content') as HTMLElement | null) ??
      (document.querySelector('.cm-content[aria-label="Profile base YAML"]') as HTMLElement | null)
    if (!target) {
      throw new Error('base editor not found')
    }
    target.focus()
    const data = new DataTransfer()
    data.setData('text/plain', text)
    target.dispatchEvent(
      new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }),
    )
  }, content)
}

async function chooseProfile(page: Page, name: string): Promise<void> {
  await page.getByRole('combobox', { name: '当前 Profile' }).click()
  await page.getByText(name, { exact: true }).click()
}

test('侧栏进入 DNS/GeoIP 顶层页，保存与 Raw 受管 DNS 422 行为正确', async ({ page }) => {
  const router = makeState('router', 'Router', 7891, '0.0.0.0:7874')
  await mockApi(page, [router])

  // 从概览通过侧栏进入顶层 DNS 页。
  await page.goto('/')
  await expect(page.getByRole('heading', { name: '概览' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /DNS 配置/ })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /GeoIP 配置/ })).toBeVisible()
  await page.getByRole('menuitem', { name: /DNS 配置/ }).click()
  await expect(page).toHaveURL(/\/dns$/)
  await expect(page.getByRole('heading', { name: 'DNS 配置' })).toBeVisible()
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByText('这些配置归属于当前 Profile', { exact: true })).toBeVisible()
  await expect(page.getByText(/归属 Profile：Router。/)).toBeVisible()
  await expect(page.getByRole('tab', { name: 'DNS', selected: true })).toBeVisible()
  await expect(page.getByLabel('listen')).toHaveValue('0.0.0.0:7874')

  // 保存 DNS。
  await page.getByLabel('listen').fill('0.0.0.0:7876')
  const dnsPatch = page.waitForRequest(
    (request) =>
      request.method() === 'PATCH' &&
      new URL(request.url()).pathname === '/api/profiles/router/base',
  )
  await page.getByRole('button', { name: /保存 DNS/ }).click()
  expect((await dnsPatch).postDataJSON()).toEqual({ dns: { listen: '0.0.0.0:7876' } })
  await expect(page.getByText('DNS 已保存，Raw YAML 已同步')).toBeVisible()

  // Raw 保存含受管 DNS：展示 422，保留文本，不静默丢弃。
  await page.getByRole('tab', { name: 'Raw' }).click()
  const managedRaw = 'dns:\n  proxy-server-nameserver: [1.1.1.1]\n'
  await pasteIntoBaseEditor(page, managedRaw)
  await page.getByRole('button', { name: '保存 Raw' }).click()
  await expect(page.getByText(/BASE_MANAGED_DNS/).first()).toBeVisible()
  await expect(
    page.getByText(/generated from sources automatically and cannot be configured/).first(),
  ).toBeVisible()
  const baseEditor = page.locator('.cm-content[aria-label="Profile base YAML"]')
  await expect(baseEditor).toContainText('proxy-server-nameserver: [1.1.1.1]')

  // 放弃 Raw 草稿后切换 Profile 不应再触发离开确认。
  await page.getByRole('button', { name: '放弃 Raw 修改' }).click()
  await expect(page.getByRole('button', { name: '放弃 Raw 修改' })).toHaveCount(0)

  // 进入顶层 GeoIP 页：默认 GeoIP 子 Tab，保存覆盖值。
  await page.getByRole('menuitem', { name: /GeoIP 配置/ }).click()
  await expect(page).toHaveURL(/\/geoip$/)
  await expect(page.getByRole('heading', { name: 'GeoIP 配置' })).toBeVisible()
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByRole('tab', { name: 'GeoIP', selected: true })).toBeVisible()
  await expect(page.getByLabel('geox-url.geoip')).toHaveAttribute('placeholder', GEOX_DEFAULTS.geoip)
  await page.getByLabel('geox-url.geoip').fill('https://geo.example.test/geoip.dat')
  await page.getByLabel('geo-auto-update').click()
  await page.getByTitle('开启（true）').click()
  const geoPatch = page.waitForRequest(
    (request) =>
      request.method() === 'PATCH' &&
      new URL(request.url()).pathname === '/api/profiles/router/base',
  )
  await page.getByRole('button', { name: /保存 GeoIP/ }).click()
  expect((await geoPatch).postDataJSON()).toEqual({
    geoip: { 'geo-auto-update': true, 'geox-url': { geoip: 'https://geo.example.test/geoip.dat' } },
  })
  await expect(page.getByText('GeoIP 已保存，Raw YAML 已同步')).toBeVisible()
})

test('切换 Profile 重新加载 Base，未保存修改先确认不静默丢失', async ({ page }) => {
  const router = makeState('router', 'Router', 7891, '0.0.0.0:7874')
  const backup = makeState('backup', 'Backup', 7892, '0.0.0.0:7875')
  await mockApi(page, [router, backup])

  await page.goto('/dns')
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByLabel('listen')).toHaveValue('0.0.0.0:7874')

  // 无未保存修改时直接切换，加载对应 Profile 的 Base。
  await chooseProfile(page, 'Backup')
  await expect(page.getByText('当前 Profile：Backup')).toBeVisible()
  await expect(page.getByLabel('listen')).toHaveValue('0.0.0.0:7875')
  await expect(page.getByLabel('listen')).not.toHaveValue('0.0.0.0:7874')

  // 修改 Backup 的 DNS 后再切换：先确认，取消则保留草稿。
  await page.getByLabel('listen').fill('0.0.0.0:7879')
  await expect(page.getByText('有未保存修改', { exact: true })).toBeVisible()
  await page.getByRole('combobox', { name: '当前 Profile' }).click()
  await page.getByText('Router', { exact: true }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expect(dialog.getByText('切换 Profile？').filter({ visible: true })).toBeVisible()
  await dialog.getByRole('button', { name: '留在当前 Profile' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText('当前 Profile：Backup')).toBeVisible()
  await expect(page.getByLabel('listen')).toHaveValue('0.0.0.0:7879')

  // 确认放弃后加载 Router 的 Base，不残留 Backup 草稿。
  await page.getByRole('combobox', { name: '当前 Profile' }).click()
  await page.getByText('Router', { exact: true }).click()
  const confirmDialog = page.getByRole('dialog')
  await expect(confirmDialog).toBeVisible()
  await confirmDialog.getByRole('button', { name: '放弃修改并切换' }).click()
  await expect(confirmDialog).toBeHidden()
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByLabel('listen')).toHaveValue('0.0.0.0:7874')
  await expect(page.getByLabel('listen')).not.toHaveValue('0.0.0.0:7879')
})

test('无 Profile 时顶层页面展示空态并可去 Profiles', async ({ page }) => {
  await mockApi(page, [])
  await page.goto('/geoip')
  await expect(page.getByRole('heading', { name: 'GeoIP 配置' })).toBeVisible()
  await expect(
    page.getByText('尚未创建 Profile；DNS 与 GeoIP 配置归属于 Profile，请先创建 Profile。'),
  ).toBeVisible()
  await page.getByRole('button', { name: /去 Profiles/ }).click()
  await expect(page).toHaveURL(/\/profiles$/)
  await expect(page.getByRole('heading', { name: 'Profiles' })).toBeVisible()
})

test('窄屏访问顶层页面隐藏编辑器并保留导航与 Profile 归属', async ({ page }) => {
  await page.setViewportSize({ width: 640, height: 900 })
  const router = makeState('router', 'Router', 7891, '0.0.0.0:7874')
  await mockApi(page, [router])

  let baseRequested = false
  page.on('request', (request) => {
    if (new URL(request.url()).pathname.endsWith('/base')) {
      baseRequested = true
    }
  })

  await page.goto('/dns')
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByText('这些配置归属于当前 Profile', { exact: true })).toBeVisible()
  await expect(page.getByText(/归属 Profile：Router。/)).toBeVisible()
  await expect(page.getByText('窄屏隐藏 DNS/GeoIP 编辑器')).toBeVisible()
  await expect(page.getByRole('tab', { name: 'DNS' })).toHaveCount(0)
  await expect(page.getByLabel('listen')).toHaveCount(0)
  // 窄屏仍保留导航入口与选中态。
  await expect(page.getByRole('menuitem', { name: /DNS 配置/ })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /GeoIP 配置/ })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /DNS 配置/ })).toHaveClass(
    /ant-menu-item-selected/,
  )
  await expect(page.getByRole('button', { name: /返回 Profile 编辑/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /打开预览/ })).toBeVisible()
  expect(baseRequested).toBe(false)
})

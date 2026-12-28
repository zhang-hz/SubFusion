import { expect, test, type Page } from '@playwright/test'

/**
 * Profile 编辑器的 Base 真实浏览器链路（mock 管理 API）：GeoIP 保存、
 * CodeMirror Raw 同步、受管 DNS 422 与模型-owned DNS 422 展示。
 * Base 不再包含旧 DNS 表单，DNS 由顶层 DNS 配置页通过模型管理。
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

const MODEL_OWNED_DNS_ERROR = {
  error: {
    code: 'BASE_DNS_MODEL_MANAGED',
    message: 'profile has a DNS model; base must not configure model-owned DNS fields: dns.nameserver',
    details: [
      {
        severity: 'error',
        code: 'BASE_DNS_MODEL_MANAGED',
        scope: 'profile',
        location: { field: 'dns.nameserver' },
        message: 'profile has a DNS model; base must not configure model-owned DNS field dns.nameserver',
        hint: 'edit DNS through the DNS configuration page (PUT /api/profiles/:id/dns)',
      },
    ],
  },
}

interface ProfileState {
  raw: string
  geoOverrides: Record<string, unknown>
}

function syncRaw(state: ProfileState): void {
  const geoip = (state.geoOverrides['geox-url'] as Record<string, string> | undefined)?.geoip
  let raw = 'mixed-port: 7891\n'
  if (state.geoOverrides['geo-auto-update'] !== undefined) {
    raw += `geo-auto-update: ${String(state.geoOverrides['geo-auto-update'])}\n`
  }
  if (geoip) {
    raw += `geox-url:\n  geoip: ${geoip}\n`
  }
  state.raw = raw
}

function baseView(state: ProfileState) {
  return {
    profile_id: 'router',
    base: state.raw,
    dns: {
      effective: {},
      overrides: {},
      defaults: {},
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

function profile(state: ProfileState) {
  return {
    id: 'router',
    name: 'Router',
    enabled: true,
    source_ids: ['vpn1'],
    routing_id: 'rt',
    base: state.raw,
    output: { mode: 'inline' },
    subscription_url: 'https://sub.example.test/sub/router.yaml',
  }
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

test('Profile Base：DNS 入口、GeoIP 保存、Raw 同步与 DNS 模型约束 422', async ({ page }) => {
  const state: ProfileState = {
    raw: 'mixed-port: 7891\nalpha-section:\n  keep: true\n',
    geoOverrides: {},
  }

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
        return json([profile(state)])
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
      if (method === 'GET' && path === '/api/profiles/router') {
        return json(profile(state))
      }
      if (method === 'GET' && path === '/api/profiles/router/base') {
        return json(baseView(state))
      }
      if (method === 'PATCH' && path === '/api/profiles/router/base') {
        const body = request.postDataJSON() as { geoip?: Record<string, unknown> }
        for (const [key, value] of Object.entries(body.geoip ?? {})) {
          if (value === null) {
            delete state.geoOverrides[key]
          } else {
            state.geoOverrides[key] = value
          }
        }
        syncRaw(state)
        return json(baseView(state))
      }
      if (method === 'PATCH' && path === '/api/profiles/router') {
        const body = request.postDataJSON() as { base?: string }
        const raw = body.base ?? ''
        if (raw.includes('proxy-server-nameserver')) {
          return json(MANAGED_DNS_ERROR, 422)
        }
        if (raw.includes('nameserver')) {
          return json(MODEL_OWNED_DNS_ERROR, 422)
        }
        state.raw = raw
        return json(profile(state))
      }
      return json({ error: { code: 'E2E_NOT_MOCKED', message: `${method} ${path}` } }, 404)
    },
  )

  await page.goto('/profiles/router')
  await expect(page.getByRole('heading', { name: 'Router' })).toBeVisible()
  await page.getByRole('tab', { name: 'Base', exact: true }).click()

  // Base 仅保留 GeoIP / Raw，DNS 通过入口前往 DNS 配置页。
  await expect(page.getByText('DNS 由 DNS 配置页管理')).toBeVisible()
  await expect(page.getByRole('tab', { name: 'GeoIP', exact: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'Raw', exact: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'DNS', exact: true })).toHaveCount(0)
  await expect(
    page.getByText('proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成'),
  ).toBeVisible()

  // GeoIP 保存：只提交 geoip 覆盖，Raw 同步为新 Base。
  await page.getByLabel('geox-url.geoip').fill('https://geo.example.test/geoip.dat')
  await page.getByLabel('geo-auto-update').click()
  await page.getByTitle('开启（true）').click()
  const geoPatch = page.waitForRequest(
    (request) =>
      request.method() === 'PATCH' &&
      new URL(request.url()).pathname === '/api/profiles/router/base',
  )
  await page.getByRole('button', { name: /保存 GeoIP/ }).click()
  const geoPayload = (await geoPatch).postDataJSON() as {
    geoip?: { 'geox-url'?: Record<string, string>; 'geo-auto-update'?: boolean }
  }
  expect(geoPayload.geoip?.['geox-url']?.geoip).toBe('https://geo.example.test/geoip.dat')
  expect(geoPayload.geoip?.['geo-auto-update']).toBe(true)
  await expect(page.getByText('GeoIP 已保存，Raw YAML 已同步')).toBeVisible()

  await page.getByRole('tab', { name: 'Raw', exact: true }).click()
  const baseEditor = page.locator('.cm-content[aria-label="Profile base YAML"]')
  await expect(baseEditor).toContainText('geox-url:')
  await expect(baseEditor).toContainText('https://geo.example.test/geoip.dat')

  // Raw 保存含受管 DNS：展示 422 BASE_MANAGED_DNS，保留文本。
  const managedRaw = 'dns:\n  proxy-server-nameserver: [1.1.1.1]\n'
  await pasteIntoBaseEditor(page, managedRaw)
  await page.getByRole('button', { name: /保\s*存$/ }).click()
  await expect(page.getByText(/BASE_MANAGED_DNS/).first()).toBeVisible()
  await expect(
    page.getByText(/generated from sources automatically and cannot be configured/).first(),
  ).toBeVisible()
  await expect(baseEditor).toContainText('proxy-server-nameserver: [1.1.1.1]')

  // 模型存在时 Raw 写 nameserver：展示 422 BASE_DNS_MODEL_MANAGED，保留文本。
  const modelOwnedRaw = 'dns:\n  nameserver:\n    - 1.1.1.1\n'
  await pasteIntoBaseEditor(page, modelOwnedRaw)
  await page.getByRole('button', { name: /保\s*存$/ }).click()
  await expect(page.getByText(/BASE_DNS_MODEL_MANAGED/).first()).toBeVisible()
  await expect(
    page
      .getByText(/base must not configure model-owned DNS field dns\.nameserver/)
      .first(),
  ).toBeVisible()
  await expect(baseEditor).toContainText('nameserver:')
  await expect(baseEditor).toContainText('1.1.1.1')
})

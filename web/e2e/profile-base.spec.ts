import { expect, test, type Page } from '@playwright/test'

/**
 * Profile Base 的真实浏览器链路（mock 管理 API）：DNS/GeoIP 结构化保存、
 * Raw CodeMirror 同步、受管 DNS 422 展示。真实 Go 后端链路由
 * scripts/e2e-smoke.sh 与本地 Base HTTP e2e 覆盖。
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

interface BaseState {
  raw: string
  dnsOverrides: Record<string, unknown>
  geoOverrides: Record<string, unknown>
}

function baseView(state: BaseState) {
  const fallbackFilter = {
    ...DNS_DEFAULTS['fallback-filter'],
    ...((state.dnsOverrides['fallback-filter'] as Record<string, unknown> | undefined) ?? {}),
  }
  return {
    profile_id: 'router',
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

function profile(state: BaseState) {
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

test('Profile Base：DNS/GeoIP 保存、Raw 同步与受管 DNS 422 展示', async ({ page }) => {
  const state: BaseState = {
    raw: 'mixed-port: 7891\nalpha-section:\n  keep: true\n',
    dnsOverrides: {},
    geoOverrides: {},
  }
  let baseGets = 0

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
      if (method === 'GET' && path === '/api/profiles/router') {
        return json(profile(state))
      }
      if (method === 'GET' && path === '/api/profiles/router/base') {
        baseGets += 1
        return json(baseView(state))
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
      if (method === 'PATCH' && path === '/api/profiles/router/base') {
        const body = request.postDataJSON() as {
          dns?: Record<string, unknown>
          geoip?: Record<string, unknown>
        }
        if (body.dns) {
          Object.assign(state.dnsOverrides, body.dns)
          state.raw =
            'mixed-port: 7891\nalpha-section:\n  keep: true\n' +
            `dns:\n  listen: ${String(body.dns.listen ?? '')}\n  respect-rules: ${String(body.dns['respect-rules'] ?? false)}\n`
        }
        if (body.geoip) {
          Object.assign(state.geoOverrides, body.geoip)
          const geox = (body.geoip['geox-url'] ?? {}) as Record<string, string>
          state.raw +=
            `geo-auto-update: ${String(body.geoip['geo-auto-update'] ?? false)}\n` +
            `geox-url:\n  geoip: ${geox.geoip ?? ''}\n`
        }
        return json(baseView(state))
      }
      if (method === 'PATCH' && path === '/api/profiles/router') {
        const body = request.postDataJSON() as { base?: string }
        const raw = body.base ?? ''
        if (raw.includes('proxy-server-nameserver')) {
          return json(
            {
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
            },
            422,
          )
        }
        state.raw = raw
        return json(profile(state))
      }
      return json({ error: { code: 'E2E_NOT_MOCKED', message: `${method} ${path}` } }, 404)
    },
  )

  await page.goto('/profiles/router')
  await expect(page.getByRole('heading', { name: 'Router' })).toBeVisible()
  await page.getByRole('tab', { name: 'Base' }).click()
  await expect(
    page.getByText('proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成'),
  ).toBeVisible()

  // DNS 保存：listen + respect-rules。
  await page.getByLabel('listen').fill('0.0.0.0:7874')
  await page.getByRole('switch', { name: 'respect-rules' }).click()
  const dnsPatch = page.waitForRequest(
    (request) =>
      request.method() === 'PATCH' &&
      new URL(request.url()).pathname === '/api/profiles/router/base',
  )
  await page.getByRole('button', { name: /保存 DNS/ }).click()
  const dnsPayload = (await dnsPatch).postDataJSON() as { dns?: Record<string, unknown> }
  expect(dnsPayload.dns).toMatchObject({ listen: '0.0.0.0:7874', 'respect-rules': true })
  await expect(page.getByText('DNS 已保存，Raw YAML 已同步')).toBeVisible()

  // Raw 同步 DNS 保存结果。
  await page.getByRole('tab', { name: 'Raw' }).click()
  const baseEditor = page.locator('.cm-content[aria-label="Profile base YAML"]')
  await expect(baseEditor).toContainText('listen: 0.0.0.0:7874')
  await expect(baseEditor).toContainText('respect-rules: true')

  // GeoIP 页面 placeholder 与保存。
  await page.getByRole('tab', { name: 'GeoIP' }).click()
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
  const geoPayload = (await geoPatch).postDataJSON() as {
    geoip?: { 'geox-url'?: Record<string, string>; 'geo-auto-update'?: boolean }
  }
  expect(geoPayload.geoip?.['geox-url']?.geoip).toBe('https://geo.example.test/geoip.dat')
  expect(geoPayload.geoip?.['geo-auto-update']).toBe(true)
  await expect(page.getByText('GeoIP 已保存，Raw YAML 已同步')).toBeVisible()

  await page.getByRole('tab', { name: 'Raw' }).click()
  await expect(baseEditor).toContainText('geox-url:')
  await expect(baseEditor).toContainText('https://geo.example.test/geoip.dat')

  // Raw 保存含受管 DNS：后端 422 展示，文本保留，不静默丢弃。
  const managedRaw = 'dns:\n  proxy-server-nameserver: [1.1.1.1]\n'
  await pasteIntoBaseEditor(page, managedRaw)
  await page.getByRole('button', { name: /保存$/ }).click()
  await expect(page.getByText(/BASE_MANAGED_DNS/).first()).toBeVisible()
  await expect(
    page.getByText(/generated from sources automatically and cannot be configured/).first(),
  ).toBeVisible()
  await expect(baseEditor).toContainText('proxy-server-nameserver: [1.1.1.1]')
  expect(baseGets).toBeGreaterThanOrEqual(2)
})

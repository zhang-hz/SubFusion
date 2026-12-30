import { expect, test, type Locator, type Page } from '@playwright/test'

/**
 * 顶层 DNS / GeoIP 配置页的真实浏览器链路（mock 管理 API）：
 * DNS 页四子页与源/分组/策略新增、完整 PUT 保存、固定提示移除、保留 warning 关闭、
 * fallback-filter 栅格对齐与 422 诊断；GeoIP 页保存、Raw 同步与受管 DNS 422；
 * 切换 Profile 确认、空态与窄屏隐藏编辑器。
 * 真实 Go 后端与生成链路由 scripts/e2e-smoke.sh 与 Go 集成测试覆盖。
 */
const SESSION = {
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

const ADVANCED_DEFAULTS = {
  enable: true,
  'prefer-h3': false,
  ipv6: false,
  'ipv6-timeout': 100,
  'use-hosts': true,
  'use-system-hosts': true,
  'respect-rules': false,
  'fallback-filter': {
    geoip: true,
    'geoip-code': 'CN',
    geosite: [],
    ipcidr: [],
    domain: [],
  },
  'fallback-lazy-query': false,
  listen: '',
  'listen-routing-mark': 0,
  'enhanced-mode': 'fake-ip',
  'fake-ip-range': '198.18.0.1/16',
  'fake-ip-range6': '',
  'fake-ip-filter': ['+.lan', '*.local'],
  'fake-ip-filter-mode': 'blacklist',
  'fake-ip-ttl': 1,
  'cache-algorithm': '',
  'cache-max-size': 4096,
  'direct-nameserver-follow-policy': false,
}

const DNS_MODEL_ERROR = {
  error: {
    code: 'DNS_MODEL_INVALID',
    message: 'profile DNS model is invalid',
    details: [
      {
        severity: 'error',
        code: 'DNS_MODEL_INVALID',
        scope: 'dns',
        location: { field: 'model.policy.rules[0].value' },
        message: 'DNS rule value "bad" is not a valid domain (use the bare domain, for example example.com)',
        hint: 'use a bare domain without scheme, path or wildcard',
      },
    ],
  },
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

interface DnsRule {
  kind: 'domain' | 'suffix_plus' | 'suffix_dot' | 'geosite' | 'rule_set'
  value: string
  group: string
}

interface DnsModel {
  version: 1
  sources: { id: string; name: string; server: string }[]
  groups: { id: string; name: string; sources: string[] }[]
  policy: {
    nameserver_group: string
    fallback_group: string
    default_nameserver_group: string
    direct_nameserver_group: string
    rules: DnsRule[]
  }
}

interface DnsView {
  profile_id: string
  source: 'model' | 'legacy'
  model: DnsModel
  derived: boolean
  advanced: Record<string, unknown>
  managed: { keys: string[]; ignored: string[] }
  warnings: unknown[]
}

interface ProfileState {
  id: string
  name: string
  mixedPort: number
  raw: string
  geoOverrides: Record<string, unknown>
  dns: DnsView
  dnsPutFailure: { status: number; body: unknown } | null
}

function defaultModel(): DnsModel {
  return {
    version: 1,
    sources: [
      { id: 's1', name: 'AliDNS', server: 'https://dns.alidns.com/dns-query#h3=true' },
      { id: 's2', name: 'Pure IP', server: '223.5.5.5' },
    ],
    groups: [
      { id: 'default', name: 'Default', sources: ['s1'] },
      { id: 'pure', name: 'Pure IP', sources: ['s2'] },
    ],
    policy: {
      nameserver_group: 'default',
      fallback_group: '',
      default_nameserver_group: 'pure',
      direct_nameserver_group: '',
      rules: [{ kind: 'domain', value: 'example.test', group: 'default' }],
    },
  }
}

function advancedDefaults(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    ...ADVANCED_DEFAULTS,
    'fallback-filter': { ...ADVANCED_DEFAULTS['fallback-filter'] },
    ...overrides,
  }
}

function makeView(id: string, overrides: Partial<DnsView> = {}): DnsView {
  return {
    profile_id: id,
    source: 'model',
    derived: false,
    model: defaultModel(),
    advanced: advancedDefaults(),
    managed: {
      keys: ['dns.proxy-server-nameserver', 'dns.proxy-server-nameserver-policy'],
      ignored: [],
    },
    warnings: [],
    ...overrides,
  }
}

function legacyView(id: string): DnsView {
  return makeView(id, {
    source: 'legacy',
    derived: true,
    warnings: [
      {
        severity: 'warning',
        code: 'DNS_MODEL_POLICY_KEY_SKIPPED',
        scope: 'dns',
        message:
          'legacy nameserver-policy key "*.wild.test" cannot be represented by the DNS model and was skipped',
        hint:
          'only exact domains, +.suffix, .suffix, geosite: and rule-set: keys can be represented by the DNS model; edit the derived model to replace this key',
      },
    ],
  })
}

function makeState(
  id: string,
  name: string,
  mixedPort: number,
  dns: DnsView = makeView(id),
): ProfileState {
  return {
    id,
    name,
    mixedPort,
    raw: `mixed-port: ${mixedPort}\n`,
    geoOverrides: {},
    dns,
    dnsPutFailure: null,
  }
}

function syncRaw(state: ProfileState): void {
  const geoip = (state.geoOverrides['geox-url'] as Record<string, string> | undefined)?.geoip
  let raw = `mixed-port: ${state.mixedPort}\n`
  if (state.geoOverrides['geo-auto-update'] !== undefined) {
    raw += `geo-auto-update: ${String(state.geoOverrides['geo-auto-update'])}\n`
  }
  if (geoip) {
    raw += `geox-url:\n  geoip: ${geoip}\n`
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
  return {
    profile_id: state.id,
    base: state.raw,
    dns: { effective: {}, overrides: {}, defaults: {} },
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
        return json(SESSION)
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

      const dnsMatch = /^\/api\/profiles\/([^/]+)\/dns$/.exec(path)
      if (dnsMatch) {
        const state = byId.get(decodeURIComponent(dnsMatch[1] ?? ''))
        if (!state) {
          return json({ error: { code: 'NOT_FOUND', message: 'Profile 不存在' } }, 404)
        }
        if (method === 'GET') {
          return json({ ...state.dns, profile_id: state.id })
        }
        if (method === 'PUT') {
          if (state.dnsPutFailure) {
            const failure = state.dnsPutFailure
            state.dnsPutFailure = null
            return json(failure.body, failure.status)
          }
          const body = request.postDataJSON() as {
            model: DnsModel
            advanced?: Record<string, unknown>
          }
          const next = makeView(state.id, {
            model: body.model,
            advanced: advancedDefaults(body.advanced ?? {}),
          })
          state.dns = next
          // 保存模型时后端会把模型-owned DNS 字段从 Base 移除。
          state.raw = `mixed-port: ${state.mixedPort}\n`
          return json(next)
        }
      }

      const baseMatch = /^\/api\/profiles\/([^/]+)\/base$/.exec(path)
      if (baseMatch) {
        const state = byId.get(decodeURIComponent(baseMatch[1] ?? ''))
        if (!state) {
          return json({ error: { code: 'NOT_FOUND', message: 'Profile 不存在' } }, 404)
        }
        if (method === 'GET') {
          return json(baseView(state))
        }
        if (method === 'PATCH') {
          const body = request.postDataJSON() as { geoip?: Record<string, unknown> }
          const geoip = body.geoip ?? {}
          for (const [key, value] of Object.entries(geoip)) {
            if (key === 'geox-url' && value && typeof value === 'object') {
              const current = (state.geoOverrides['geox-url'] as Record<string, unknown>) ?? {}
              const next: Record<string, unknown> = { ...current }
              for (const [urlKey, urlValue] of Object.entries(value as Record<string, unknown>)) {
                if (urlValue === null) {
                  delete next[urlKey]
                } else {
                  next[urlKey] = urlValue
                }
              }
              state.geoOverrides['geox-url'] = next
              continue
            }
            if (value === null) {
              delete state.geoOverrides[key]
            } else {
              state.geoOverrides[key] = value
            }
          }
          syncRaw(state)
          return json(baseView(state))
        }
      }

      const profileMatch = /^\/api\/profiles\/([^/]+)$/.exec(path)
      if (profileMatch) {
        const state = byId.get(decodeURIComponent(profileMatch[1] ?? ''))
        if (!state) {
          return json({ error: { code: 'NOT_FOUND', message: 'Profile 不存在' } }, 404)
        }
        if (method === 'GET') {
          return json(profileDetail(state))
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

async function chooseOption(page: Page, trigger: Locator, optionText: string): Promise<void> {
  await trigger.click()
  const dropdown = page.locator('.ant-select-dropdown:not(.ant-select-dropdown-hidden)').last()
  await dropdown.locator('.ant-select-item-option').filter({ hasText: optionText }).first().click()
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

test('DNS 顶层页：侧栏入口、源/分组/策略新增与完整保存，GeoIP 页保存与 Raw 422', async ({ page }) => {
  const router = makeState('router', 'Router', 7891)
  await mockApi(page, [router])

  // 从概览通过侧栏进入顶层 DNS 页。
  await page.goto('/')
  await expect(page.getByRole('heading', { name: '概览' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /DNS 配置/ })).toBeVisible()
  await page.getByRole('menuitem', { name: /DNS 配置/ }).click()
  await expect(page).toHaveURL(/\/dns$/)
  await expect(page.getByRole('heading', { name: 'DNS 配置' })).toBeVisible()
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByText('来源：DNS 模型')).toBeVisible()
  // 固定页面提示已移除：归属、proxy-server 自动生成、保存不自动刷新与旧 Base 派生 Alert。
  await expect(page.getByText('这些配置归属于当前 Profile', { exact: true })).toHaveCount(0)
  await expect(
    page.getByText('proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成'),
  ).toHaveCount(0)
  await expect(page.getByText('保存不会自动刷新当前已发布配置')).toHaveCount(0)
  await expect(page.getByText('当前由 Base DNS 派生；保存后切换到 DNS 模型')).toHaveCount(0)
  await expect(page.getByRole('tab', { name: 'DNS 源', selected: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'DNS 分组' })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'DNS 策略' })).toBeVisible()
  await expect(page.getByRole('tab', { name: '高级' })).toBeVisible()

  // 新增 DNS 源：结构化协议构建 + 参数预览。
  await page.getByRole('button', { name: /添加 DNS 源/ }).click()
  const sourceDialog = page.getByRole('dialog')
  await expect(sourceDialog).toBeVisible()
  await sourceDialog.getByLabel('源名称').fill('Custom DoH')
  await sourceDialog.getByLabel('主机 / 地址').fill('dns.custom.test')
  await sourceDialog.getByLabel('端口').fill('8443')
  await chooseOption(page, sourceDialog.getByLabel('h3'), 'true（启用）')
  await sourceDialog.getByLabel('ecs').fill('1.2.3.4')
  await sourceDialog.getByLabel('proxy').fill('Proxy')
  await expect(sourceDialog.getByTestId('dns-server-preview')).toHaveText(
    'https://dns.custom.test:8443/dns-query#h3=true&ecs=1.2.3.4&Proxy',
  )
  await sourceDialog.getByRole('button', { name: '保存源' }).click()
  await expect(sourceDialog).toBeHidden()
  await expect(page.getByText('Custom DoH')).toBeVisible()

  // 新增 DNS 分组：有序成员 + 上移。
  await page.getByRole('tab', { name: 'DNS 分组' }).click()
  await page.getByRole('button', { name: /添加 DNS 分组/ }).click()
  const groupDialog = page.getByRole('dialog')
  await groupDialog.getByLabel('分组名称').fill('E2E Group')
  await chooseOption(page, groupDialog.getByLabel('添加源到分组'), 'AliDNS（s1）')
  await chooseOption(page, groupDialog.getByLabel('添加源到分组'), 'Pure IP（s2）')
  await groupDialog.getByRole('button', { name: '上移 Pure IP' }).click()
  const groupRows = groupDialog.locator('tr.ant-table-row')
  await expect(groupRows.nth(0)).toContainText('Pure IP')
  await expect(groupRows.nth(1)).toContainText('AliDNS')
  await groupDialog.getByRole('button', { name: '保存分组' }).click()
  await expect(groupDialog).toBeHidden()
  await expect(page.getByRole('tabpanel').getByText('E2E Group').first()).toBeVisible()

  // 新增 DNS 策略规则：suffix_plus 编译预览。
  await page.getByRole('tab', { name: 'DNS 策略' }).click()
  // 顶部 GeoIP 大提示与未选 fallback 组提示已移除；卡片说明与栅格保留。
  await expect(page.getByText('GeoIP 不是 mihomo nameserver-policy 的合法 key')).toHaveCount(0)
  await expect(page.getByText('尚未选择 fallback 组')).toHaveCount(0)
  // 外层“当前 Profile”卡片也包含该文案；取最近的 fallback-filter 卡片。
  const fallbackCard = page
    .locator('.ant-card')
    .filter({ has: page.getByText('fallback-filter（GeoIP / GeoSite 分流）', { exact: true }) })
    .last()
  await expect(
    fallbackCard.getByText(/未选择 fallback 组时该配置不生效/),
  ).toBeVisible()
  // Form.Item 内部也用 .ant-row/.ant-col 排 label 与控件；只取卡片的两行栅格。
  const fallbackRows = fallbackCard.locator('.ant-row').filter({
    has: page.locator('.ant-col-xs-24'),
  })
  await expect(fallbackRows).toHaveCount(2)
  const geoipControl = fallbackCard.getByRole('switch', { name: 'fallback-filter geoip' })
  const geoipCodeControl = fallbackCard.getByLabel('fallback-filter geoip-code')
  const geositeControl = fallbackCard.getByLabel('fallback-filter geosite')
  const ipcidrControl = fallbackCard.getByLabel('fallback-filter ipcidr')
  const domainControl = fallbackCard.getByLabel('fallback-filter domain')
  await expect(geoipControl).toBeVisible()
  await expect(geoipCodeControl).toBeVisible()
  await expect(geositeControl).toBeVisible()
  await expect(ipcidrControl).toBeVisible()
  await expect(domainControl).toBeVisible()
  // 第一行 geoip(4)+geoip-code(8)+geosite(12)，第二行 ipcidr/domain 各 12；两行半宽边界对齐。
  const geoipCol = fallbackRows.first().locator('.ant-col-xs-24').nth(0)
  const geoipCodeCol = fallbackRows.first().locator('.ant-col-xs-24').nth(1)
  const geositeCol = fallbackRows.first().locator('.ant-col-xs-24').nth(2)
  const secondRow = fallbackRows.last()
  const ipcidrCol = secondRow.locator('.ant-col-xs-24').nth(0)
  const domainCol = secondRow.locator('.ant-col-xs-24').nth(1)
  await expect(geoipCol).toHaveClass(/ant-col-md-4/)
  await expect(geoipCodeCol).toHaveClass(/ant-col-md-8/)
  await expect(geositeCol).toHaveClass(/ant-col-md-12/)
  await expect(ipcidrCol).toHaveClass(/ant-col-md-12/)
  await expect(domainCol).toHaveClass(/ant-col-md-12/)
  const [geoipBox, codeBox, geositeBox, ipcidrBox, domainBox] = await Promise.all([
    geoipCol.boundingBox(),
    geoipCodeCol.boundingBox(),
    geositeCol.boundingBox(),
    ipcidrCol.boundingBox(),
    domainCol.boundingBox(),
  ])
  for (const box of [geoipBox, codeBox, geositeBox, ipcidrBox, domainBox]) {
    expect(box).not.toBeNull()
  }
  const geoipSpan = geoipBox!
  const codeSpan = codeBox!
  const geositeSpan = geositeBox!
  const ipcidrSpan = ipcidrBox!
  const domainSpan = domainBox!
  // 两行的前半宽右边界、后半宽左边界分别对齐。
  expect(Math.abs(codeSpan.x + codeSpan.width - (ipcidrSpan.x + ipcidrSpan.width))).toBeLessThan(2)
  expect(Math.abs(geositeSpan.x - domainSpan.x)).toBeLessThan(2)
  expect(Math.abs(geoipSpan.x - ipcidrSpan.x)).toBeLessThan(2)
  // geoip 开关与 geoip-code 输入框垂直居中对齐（不符合基线错位）。
  const [switchBox, codeInputBox] = await Promise.all([
    geoipControl.boundingBox(),
    geoipCodeControl.boundingBox(),
  ])
  const switchCenter = (switchBox?.y ?? 0) + (switchBox?.height ?? 0) / 2
  const codeInputCenter = (codeInputBox?.y ?? 0) + (codeInputBox?.height ?? 0) / 2
  expect(Math.abs(switchCenter - codeInputCenter)).toBeLessThan(2)
  expect(geoipSpan.x + geoipSpan.width).toBeLessThan(geositeSpan.x)
  await page.getByRole('button', { name: /添加规则/ }).click()
  const ruleDialog = page.getByRole('dialog')
  await chooseOption(page, ruleDialog.getByLabel('匹配类型'), 'suffix_plus（子域名，+.value）')
  await ruleDialog.getByLabel('规则值').fill('example.org')
  await chooseOption(page, ruleDialog.getByLabel('目标组'), 'E2E Group（2 个源）')
  await expect(ruleDialog.getByTestId('dns-rule-key-preview')).toHaveText('+.example.org')
  await ruleDialog.getByRole('button', { name: '保存规则' }).click()
  await expect(ruleDialog).toBeHidden()
  await expect(page.getByRole('tabpanel').getByText('+.example.org').first()).toBeVisible()
  await expect(page.getByRole('tab', { name: '高级' })).toBeVisible()

  // 保存 DNS：PUT 完整 {model, advanced}。
  const dnsPut = page.waitForRequest(
    (request) =>
      request.method() === 'PUT' && new URL(request.url()).pathname === '/api/profiles/router/dns',
  )
  await page.getByRole('button', { name: /保存 DNS/ }).click()
  const payload = (await dnsPut).postDataJSON() as {
    model: DnsModel
    advanced: Record<string, unknown>
  }
  expect(payload.model.sources).toEqual(
    expect.arrayContaining([
      { id: 's3', name: 'Custom DoH', server: 'https://dns.custom.test:8443/dns-query#h3=true&ecs=1.2.3.4&Proxy' },
    ]),
  )
  expect(payload.model.groups).toEqual(
    expect.arrayContaining([{ id: 'g1', name: 'E2E Group', sources: ['s2', 's1'] }]),
  )
  expect(payload.model.policy.rules).toEqual(
    expect.arrayContaining([{ kind: 'suffix_plus', value: 'example.org', group: 'g1' }]),
  )
  expect(Object.keys(payload.advanced)).toHaveLength(20)
  expect(payload.advanced['fallback-filter']).toMatchObject({ geoip: true, 'geoip-code': 'CN' })
  await expect(page.getByText(/DNS 已保存；Raw Base 与 Profile 已同步/)).toBeVisible()

  // 进入 GeoIP 顶层页：保存覆盖值并同步 Raw。
  await page.getByRole('menuitem', { name: /GeoIP 配置/ }).click()
  await expect(page).toHaveURL(/\/geoip$/)
  await expect(page.getByRole('heading', { name: 'GeoIP 配置' })).toBeVisible()
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  // GeoIP 页同样不再展示固定归属/管理/受管 DNS 提示；顶部按钮保留进入 DNS 页的便利。
  await expect(page.getByText('这些配置归属于当前 Profile', { exact: true })).toHaveCount(0)
  await expect(page.getByText('DNS 由 DNS 配置页管理')).toHaveCount(0)
  await expect(
    page.getByText('proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成'),
  ).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'DNS 配置' })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'GeoIP', selected: true })).toBeVisible()
  await page.getByLabel('geox-url.geoip', { exact: true }).fill('https://geo.example.test/geoip.dat')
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

  await page.getByRole('tab', { name: 'Raw' }).click()
  const baseEditor = page.locator('.cm-content[aria-label="Profile base YAML"]')
  await expect(baseEditor).toContainText('https://geo.example.test/geoip.dat')

  // Raw 保存含受管 DNS：展示 422 并保留文本。
  const managedRaw = 'dns:\n  proxy-server-nameserver: [1.1.1.1]\n'
  await pasteIntoBaseEditor(page, managedRaw)
  await page.getByRole('button', { name: '保存 Raw' }).click()
  await expect(page.getByText(/BASE_MANAGED_DNS/).first()).toBeVisible()
  await expect(
    page.getByText(/generated from sources automatically and cannot be configured/).first(),
  ).toBeVisible()
  await expect(baseEditor).toContainText('proxy-server-nameserver: [1.1.1.1]')
})

test('旧 Profile 派生来源标记、warning 关闭、422 诊断与保存后切换到 DNS 模型', async ({ page }) => {
  const router = makeState('router', 'Router', 7891, legacyView('router'))
  router.dnsPutFailure = { status: 422, body: DNS_MODEL_ERROR }
  await mockApi(page, [router])

  await page.goto('/dns')
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByText('来源：Base DNS 派生')).toBeVisible()
  // 派生 Alert 与 DNS_MODEL_DERIVED 已移除；来源 Tag 与真实派生 warning 保留。
  await expect(page.getByText('当前由 Base DNS 派生；保存后切换到 DNS 模型')).toHaveCount(0)
  await expect(page.getByText(/DNS_MODEL_DERIVED/)).toHaveCount(0)
  await expect(page.getByText('服务端提示（1）')).toBeVisible()
  await expect(page.getByText(/DNS_MODEL_POLICY_KEY_SKIPPED/)).toBeVisible()
  // 服务端 warning 可关闭；关闭后本页不再显示。
  const warningAlert = page.locator('.ant-alert').filter({ hasText: '服务端提示（1）' })
  await warningAlert.locator('.ant-alert-close-icon').click()
  await expect(page.getByText('服务端提示（1）')).not.toBeVisible()

  // 修改高级字段后保存：首次返回 422 DNS_MODEL_INVALID。
  await page.getByRole('tab', { name: '高级' }).click()
  await page.getByLabel('listen', { exact: true }).fill('0.0.0.0:7874')
  await expect(page.getByText('有未保存修改', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: /保存 DNS/ }).click()

  await expect(page.getByText('保存 DNS 失败')).toBeVisible()
  await expect(page.getByText(/DNS_MODEL_INVALID/).first()).toBeVisible()
  await expect(page.getByText(/DNS rule value "bad" is not a valid domain/).first()).toBeVisible()
  await expect(
    page.getByText(/use a bare domain without scheme, path or wildcard/).first(),
  ).toBeVisible()
  // 按诊断字段自动切到 DNS 策略子页，草稿保留。
  await expect(page.getByRole('tab', { name: 'DNS 策略', selected: true })).toBeVisible()
  await page.getByRole('tab', { name: '高级' }).click()
  await expect(page.getByLabel('listen', { exact: true })).toHaveValue('0.0.0.0:7874')

  // 再次保存成功：切换到模型模式，来源 Tag 改为“DNS 模型”。
  const retryPut = page.waitForRequest(
    (request) =>
      request.method() === 'PUT' && new URL(request.url()).pathname === '/api/profiles/router/dns',
  )
  await page.getByRole('button', { name: /保存 DNS/ }).click()
  const payload = (await retryPut).postDataJSON() as {
    model: DnsModel
    advanced: Record<string, unknown>
  }
  expect(payload.model).toEqual(router.dns.model)
  expect(payload.advanced.listen).toBe('0.0.0.0:7874')
  await expect(page.getByText(/DNS 已保存；Raw Base 与 Profile 已同步/)).toBeVisible()
  await expect(page.getByText(/当前配置未自动刷新/)).toBeVisible()
  await expect(page.getByText('来源：DNS 模型')).toBeVisible()
  await expect(page.getByText('当前由 Base DNS 派生；保存后切换到 DNS 模型')).toHaveCount(0)
  await expect(page.getByText('有未保存修改', { exact: true })).toHaveCount(0)
})

test('切换 Profile 重新加载 DNS 草稿，未保存修改先确认不静默丢失', async ({ page }) => {
  const router = makeState('router', 'Router', 7891)
  const backup = makeState(
    'backup',
    'Backup',
    7892,
    makeView('backup', {
      model: {
        version: 1,
        sources: [{ id: 's1', name: 'Backup DoH', server: 'https://dns.backup.test/dns-query' }],
        groups: [{ id: 'default', name: 'Backup Default', sources: ['s1'] }],
        policy: {
          nameserver_group: 'default',
          fallback_group: '',
          default_nameserver_group: '',
          direct_nameserver_group: '',
          rules: [],
        },
      },
      advanced: advancedDefaults({ listen: '0.0.0.0:7875' }),
    }),
  )
  await mockApi(page, [router, backup])

  await page.goto('/dns')
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await page.getByRole('tab', { name: '高级' }).click()
  await expect(page.getByLabel('listen', { exact: true })).toHaveValue('')

  // 无修改时直接切换，加载 Backup 的 DNS 草稿。
  await chooseProfile(page, 'Backup')
  await expect(page.getByText('当前 Profile：Backup')).toBeVisible()
  await expect(page.getByText('Backup DoH')).toBeVisible()
  await page.getByRole('tab', { name: '高级' }).click()
  await expect(page.getByLabel('listen', { exact: true })).toHaveValue('0.0.0.0:7875')

  // 修改 Backup 的 DNS 草稿后再切回 Router：先确认，取消保留草稿。
  await page.getByLabel('listen', { exact: true }).fill('0.0.0.0:7879')
  await expect(page.getByText('有未保存修改', { exact: true })).toBeVisible()
  await chooseProfile(page, 'Router')
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expect(dialog.getByText('切换 Profile？').filter({ visible: true })).toBeVisible()
  await dialog.getByRole('button', { name: '留在当前 Profile' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText('当前 Profile：Backup')).toBeVisible()
  await expect(page.getByLabel('listen', { exact: true })).toHaveValue('0.0.0.0:7879')

  // 确认放弃后加载 Router 草稿，不残留 Backup 修改。
  await chooseProfile(page, 'Router')
  const confirmDialog = page.getByRole('dialog')
  await expect(confirmDialog).toBeVisible()
  await confirmDialog.getByRole('button', { name: '放弃修改并切换' }).click()
  await expect(confirmDialog).toBeHidden()
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await page.getByRole('tab', { name: '高级' }).click()
  await expect(page.getByLabel('listen', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('listen', { exact: true })).not.toHaveValue('0.0.0.0:7879')
})

test('无 Profile 时顶层 DNS/GeoIP 页面展示空态并可去 Profiles', async ({ page }) => {
  await mockApi(page, [])

  await page.goto('/dns')
  await expect(page.getByRole('heading', { name: 'DNS 配置' })).toBeVisible()
  await expect(
    page.getByText('尚未创建 Profile；DNS 配置归属于 Profile，请先创建 Profile。'),
  ).toBeVisible()
  await page.goto('/geoip')
  await expect(page.getByRole('heading', { name: 'GeoIP 配置' })).toBeVisible()
  await expect(
    page.getByText('尚未创建 Profile；GeoIP 配置归属于 Profile，请先创建 Profile。'),
  ).toBeVisible()
  await page.getByRole('button', { name: /去 Profiles/ }).click()
  await expect(page).toHaveURL(/\/profiles$/)
  await expect(page.getByRole('heading', { name: 'Profiles' })).toBeVisible()
})

test('窄屏访问顶层 DNS/GeoIP 页面隐藏编辑器、保留导航入口与可关闭提示', async ({ page }) => {
  await page.setViewportSize({ width: 640, height: 900 })
  const router = makeState('router', 'Router', 7891)
  await mockApi(page, [router])

  const configRequests: string[] = []
  page.on('request', (request) => {
    const pathname = new URL(request.url()).pathname
    if (!pathname.startsWith('/api/')) {
      return
    }
    if (pathname.endsWith('/base') || pathname.endsWith('/dns')) {
      configRequests.push(pathname)
    }
  })

  await page.goto('/dns')
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  // 归属 Alert 已移除；窄屏隐藏编辑器提示保留但可关闭。
  await expect(page.getByText('这些配置归属于当前 Profile', { exact: true })).toHaveCount(0)
  await expect(page.getByText(/归属 Profile：Router。/)).toHaveCount(0)
  const mobileAlert = page.locator('.ant-alert').filter({ hasText: '窄屏隐藏 DNS 编辑器' })
  await expect(mobileAlert).toBeVisible()
  await mobileAlert.locator('.ant-alert-close-icon').click()
  await expect(page.getByText('窄屏隐藏 DNS 编辑器')).not.toBeVisible()
  await expect(page.getByRole('tab', { name: 'DNS 源' })).toHaveCount(0)
  await expect(page.getByLabel('listen', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('menuitem', { name: /DNS 配置/ })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /DNS 配置/ })).toHaveClass(
    /ant-menu-item-selected/,
  )
  await expect(page.getByRole('button', { name: /返回 Profile 编辑/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /打开预览/ })).toBeVisible()

  await page.getByRole('menuitem', { name: /GeoIP 配置/ }).click()
  await expect(page).toHaveURL(/\/geoip$/)
  await expect(page.getByText('当前 Profile：Router')).toBeVisible()
  await expect(page.getByText('窄屏隐藏 GeoIP 编辑器')).toBeVisible()
  await expect(page.getByRole('tab', { name: 'GeoIP' })).toHaveCount(0)
  expect(configRequests).toEqual([])
})

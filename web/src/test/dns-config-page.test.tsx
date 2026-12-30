import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

// jsdom 不支持 CodeMirror 坐标测量；同步 Raw/Profile 状态的用例用受控 textarea 替身。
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

import { queryKeys } from '../api/keys'
import type { DNSView } from '../api/types'
import { appRoutes } from '../router'
import { useAppStore } from '../store/app'
import { installApiMock, type ApiMockRoute } from './apiMock'
import { dnsModel, dnsView, legacyDnsView } from './dnsFixtures'
import { baseView, profile, profileSummary } from './profileBaseFixtures'
import { renderApp } from './render'

const SESSION = {
  authenticated: true,
  csrf_token: 'csrf-test',
  expires_at: '2099-01-01T00:00:00Z',
}

const ROUTER_BASE = 'mixed-port: 7891\n'

/** 交互较多的编辑用例在慢速 CI 上会超过默认 5s；显式设置有限上限，避免环境抖动误判。 */
const LONG_TEST_TIMEOUT = 15_000

interface DnsMockOptions {
  profiles?: unknown[]
  details?: Record<string, unknown>
  bases?: Record<string, unknown>
  extra?: ApiMockRoute[]
}

function mockDnsPage(view: DNSView, options: DnsMockOptions = {}) {
  const id = view.profile_id
  const name = id === 'backup' ? 'Backup' : 'Router'
  const details = options.details ?? { [id]: profile(ROUTER_BASE, { id, name }) }
  const bases = options.bases ?? { [id]: baseView({}, id) }
  return installApiMock([
    { match: '/api/auth/me', body: SESSION },
    { match: '/api/profiles', body: options.profiles ?? [profileSummary(id, name)] },
    ...Object.entries(details).map(([profileId, body]) => ({
      match: `/api/profiles/${profileId}`,
      body,
    })),
    ...Object.entries(bases).map(([profileId, body]) => ({
      match: `/api/profiles/${profileId}/base`,
      body,
    })),
    ...(options.extra ?? []),
    { match: `/api/profiles/${id}/dns`, body: view },
  ])
}

function activePane(): HTMLElement {
  const pane = document.querySelector<HTMLElement>('.ant-tabs-content-active')
  if (!pane) {
    throw new Error('未找到当前激活的 Tab 面板')
  }
  return pane
}

/** 读取当前激活 Tab 的表格数据行（跳过表头与空测宽行）。 */
function tableRows(container: HTMLElement = activePane()): string[][] {
  return within(container)
    .getAllByRole('row')
    .map((row) =>
      within(row)
        .queryAllByRole('cell')
        .map((cell) => (cell.textContent ?? '').trim()),
    )
    .filter((cells) => cells.length > 0)
}

/**
 * 等待第 expectedCount 个弹窗出现并返回最新弹窗。AntD 确认弹窗在 jsdom 中不会
 * 播放完退场动画，关闭后仍留在 DOM；因此按数量递增定位当前活动弹窗。
 */
async function activeDialog(expectedCount: number): Promise<HTMLElement> {
  await waitFor(() => {
    expect(screen.queryAllByRole('dialog')).toHaveLength(expectedCount)
  })
  const dialog = screen.queryAllByRole('dialog')[expectedCount - 1]
  if (!dialog) {
    throw new Error(`未找到第 ${expectedCount} 个弹窗`)
  }
  return dialog
}

/** 手动放行的响应闸门：release 前 mock 请求保持 pending，不依赖固定延迟。 */
function createGate(): { promise: Promise<void>; release: () => void } {
  let release = () => {}
  const promise = new Promise<void>((resolve) => {
    release = () => {
      resolve()
    }
  })
  return { promise, release }
}

/** 取 Alert 的 AntD 关闭按钮；仅 info/warning 提示带该按钮，错误汇总不带。 */
function alertCloseButton(alert: HTMLElement): HTMLElement {
  const button = alert.querySelector<HTMLElement>('.ant-alert-close-icon')
  if (!button) {
    throw new Error('Alert 缺少关闭按钮')
  }
  return button
}

/** 按可见文案定位所在 Alert 容器。 */
function alertFor(container: HTMLElement, text: string): HTMLElement {
  const alert = within(container).getByText(text).closest<HTMLElement>('.ant-alert')
  if (!alert) {
    throw new Error(`未找到 Alert：${text}`)
  }
  return alert
}

async function openTab(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(screen.getByRole('tab', { name }))
}

/** 按卡片标题定位 AntD Card，避免与页面其他同名文案冲突。 */
function cardByTitle(container: HTMLElement, title: string): HTMLElement {
  const heading = Array.from(container.querySelectorAll<HTMLElement>('.ant-card-head-title')).find(
    (node) => (node.textContent ?? '').trim() === title,
  )
  const card = heading?.closest<HTMLElement>('.ant-card')
  if (!card) {
    throw new Error(`未找到卡片：${title}`)
  }
  return card
}

/** 只取卡片里由 Row/Col 构成的字段栅格，排除 Form.Item 内部布局行。 */
function gridRows(card: HTMLElement): HTMLElement[] {
  return Array.from(card.querySelectorAll<HTMLElement>('.ant-row')).filter((row) =>
    Array.from(row.children).some((child) => child.classList.contains('ant-col-xs-24')),
  )
}

function rowColumns(row: HTMLElement): HTMLElement[] {
  return Array.from(row.children).filter(
    (child): child is HTMLElement => child instanceof HTMLElement,
  )
}

/** 打开 AntD Select 并点击可见下拉项；忽略已关闭下拉残留的隐藏 DOM。 */
async function chooseOption(
  user: ReturnType<typeof userEvent.setup>,
  trigger: HTMLElement,
  optionText: string,
) {
  await user.click(trigger)
  const matches = await screen.findAllByText(optionText)
  const visible = matches.filter((element) => {
    const dropdown = element.closest('.ant-select-dropdown')
    return dropdown !== null && !dropdown.classList.contains('ant-select-dropdown-hidden')
  })
  const target = visible[visible.length - 1] ?? matches[matches.length - 1]
  if (!target) {
    throw new Error(`未找到下拉选项：${optionText}`)
  }
  await user.click(target)
}

async function openDnsPage(view: DNSView, options: DnsMockOptions = {}) {
  const mocks = mockDnsPage(view, options)
  const rendered = renderApp(appRoutes, { route: '/dns' })
  await screen.findByRole('heading', { name: 'DNS 配置' })
  await screen.findByText(`当前 Profile：${view.profile_id === 'backup' ? 'Backup' : 'Router'}`)
  await screen.findByRole('tab', { name: 'DNS 源' })
  return { ...mocks, ...rendered }
}

beforeEach(() => {
  useAppStore.setState({ currentProfileId: 'router' })
})

describe('顶层 DNS 配置页：结构与四个子页', () => {
  it('展示模型来源与源/分组/策略/高级内容，不再展示固定页面提示', async () => {
    const user = userEvent.setup()
    const { requests } = await openDnsPage(dnsView())

    expect(screen.getByText('来源：DNS 模型')).toBeInTheDocument()
    // 归属、proxy-server 自动生成与“保存不自动刷新”的固定提示已移除；
    // 保存成功消息仍保留“当前配置未自动刷新”说明。
    expect(screen.queryByText('这些配置归属于当前 Profile')).not.toBeInTheDocument()
    expect(
      screen.queryByText(
        'proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成',
      ),
    ).not.toBeInTheDocument()
    expect(screen.queryByText('保存不会自动刷新当前已发布配置')).not.toBeInTheDocument()
    expect(screen.queryByText('当前由 Base DNS 派生；保存后切换到 DNS 模型')).not.toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'DNS 源', selected: true })).toBeInTheDocument()

    // DNS 源：名称、协议、地址、参数摘要与被分组引用。
    expect(within(activePane()).getByText('AliDNS')).toBeInTheDocument()
    expect(within(activePane()).getAllByText('https（DoH）').length).toBe(2)
    expect(within(activePane()).getByText('dns.alidns.com/dns-query')).toBeInTheDocument()
    expect(within(activePane()).getByText('Extra DoH')).toBeInTheDocument()
    expect(within(activePane()).getByText('RULES')).toBeInTheDocument()
    expect(within(activePane()).getByText('foo=bar')).toBeInTheDocument()
    expect(requests.some((request) => request.url === '/api/profiles/router/dns')).toBe(true)

    // DNS 分组：成员数、成员顺序标签与角色引用。
    await openTab(user, 'DNS 分组')
    expect(within(activePane()).getByText('共 2 个源')).toBeInTheDocument()
    expect(within(activePane()).getByText('1. AliDNS')).toBeInTheDocument()
    expect(within(activePane()).getByText('2. Extra DoH')).toBeInTheDocument()
    expect(within(activePane()).getByText('nameserver')).toBeInTheDocument()
    expect(within(activePane()).getByText('default-nameserver')).toBeInTheDocument()
    expect(within(activePane()).getByText('规则目标 × 2')).toBeInTheDocument()
    expect(within(activePane()).getByText('未引用')).toBeInTheDocument()

    // DNS 策略：角色必填/可空语义、规则编译结果与 fallback-filter 语义化 2×2 栅格。
    await openTab(user, 'DNS 策略')
    expect(
      within(activePane()).queryByText('GeoIP 不是 mihomo nameserver-policy 的合法 key'),
    ).not.toBeInTheDocument()
    expect(within(activePane()).getAllByText('不设置（省略该字段）').length).toBeGreaterThan(0)
    expect(within(activePane()).getAllByText('example.test').length).toBeGreaterThan(0)
    expect(within(activePane()).getByText('geosite:cn')).toBeInTheDocument()
    const fallbackCard = cardByTitle(activePane(), 'fallback-filter（GeoIP / GeoSite 分流）')
    expect(
      within(fallbackCard).getByText(
        '仅在选中 fallback 组时生效：解析结果 IP 不属于 geoip-code 地区或命中 IP 段时改用 fallback 组；域名 / GeoSite 命中时只查 fallback 组。',
      ),
    ).toBeInTheDocument()
    expect(fallbackCard.querySelector('.ant-alert')).toBeNull()
    // 2×2 栅格：GeoIP 结果判断 + IP 段命中；GeoSite 命中 + 域名命中，四项均 12/12。
    const fallbackRows = gridRows(fallbackCard)
    expect(fallbackRows).toHaveLength(2)
    for (const row of fallbackRows) {
      expect(row).toHaveClass('ant-row-top')
      const cols = rowColumns(row)
      expect(cols).toHaveLength(2)
      for (const col of cols) {
        expect(col).toHaveClass('ant-col-xs-24')
        expect(col).toHaveClass('ant-col-md-12')
      }
    }
    const geoipControl = within(fallbackCard).getByRole('switch', {
      name: 'fallback-filter geoip',
    })
    const geoipCodeControl = within(fallbackCard).getByLabelText('fallback-filter geoip-code')
    const ipcidrControl = within(fallbackCard).getByLabelText('fallback-filter ipcidr')
    const geositeControl = within(fallbackCard).getByLabelText('fallback-filter geosite')
    const domainControl = within(fallbackCard).getByLabelText('fallback-filter domain')
    for (const [left, right] of [
      [geoipControl, geoipCodeControl],
      [geoipCodeControl, ipcidrControl],
      [ipcidrControl, geositeControl],
      [geositeControl, domainControl],
    ] as const) {
      expect(left.compareDocumentPosition(right) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    }
    // GeoIP 组合控件：Switch + “不在 [geoip-code] 地区时改用 fallback”。
    expect(within(fallbackCard).getByText('GeoIP 结果判断')).toBeInTheDocument()
    expect(within(fallbackCard).getByText('IP 段命中（改用 fallback）')).toBeInTheDocument()
    expect(within(fallbackCard).getByText('GeoSite 命中（只查 fallback）')).toBeInTheDocument()
    expect(within(fallbackCard).getByText('域名命中（只查 fallback）')).toBeInTheDocument()
    expect(within(fallbackCard).getByText('不在')).toBeInTheDocument()
    expect(within(fallbackCard).getByText('地区时改用 fallback')).toBeInTheDocument()

    // 高级：三张卡片与统一栅格；长提示迁入 tooltip，固定说明提示已移除。
    await openTab(user, '高级')
    expect(within(activePane()).queryByText('监听、解析与 fake-ip')).not.toBeInTheDocument()
    const listenCard = cardByTitle(activePane(), '监听与解析')
    const fakeIpCard = cardByTitle(activePane(), 'fake-ip')
    const cacheCard = cardByTitle(activePane(), '缓存')
    const listenRows = gridRows(listenCard)
    expect(listenRows).toHaveLength(1)
    expect(listenRows[0]).toHaveClass('ant-row-top')
    const listenCols = rowColumns(listenRows[0]!)
    expect(listenCols).toHaveLength(3)
    for (const col of listenCols) {
      expect(col).toHaveClass('ant-col-xs-24')
      expect(col).toHaveClass('ant-col-md-8')
    }
    const fakeIpRows = gridRows(fakeIpCard)
    expect(fakeIpRows).toHaveLength(3)
    const fakeIpFieldOrder = [
      ['enhanced-mode', 'fake-ip-range'],
      ['fake-ip-range6', 'fake-ip-ttl'],
      ['fake-ip-filter', 'fake-ip-filter-mode'],
    ] as const
    fakeIpRows.forEach((row, rowIndex) => {
      expect(row).toHaveClass('ant-row-top')
      const cols = rowColumns(row)
      expect(cols).toHaveLength(2)
      cols.forEach((col, colIndex) => {
        expect(col).toHaveClass('ant-col-xs-24')
        expect(col).toHaveClass('ant-col-md-12')
        const field = fakeIpFieldOrder[rowIndex]?.[colIndex]
        expect(field).toBeDefined()
        expect(within(col).getByLabelText(field!)).toBeInTheDocument()
      })
    })
    const cacheRows = gridRows(cacheCard)
    expect(cacheRows).toHaveLength(1)
    expect(cacheRows[0]).toHaveClass('ant-row-top')
    const cacheCols = rowColumns(cacheRows[0]!)
    expect(cacheCols).toHaveLength(2)
    for (const col of cacheCols) {
      expect(col).toHaveClass('ant-col-xs-24')
      expect(col).toHaveClass('ant-col-md-12')
    }
    expect(screen.getByLabelText('listen')).toHaveValue('')
    expect(screen.getByLabelText('listen')).toHaveAttribute(
      'placeholder',
      '留空不监听，例如 0.0.0.0:7874',
    )
    expect(screen.getByLabelText('fake-ip-range')).toHaveValue('198.18.0.1/16')
    expect(screen.getByLabelText('fake-ip-range')).toHaveAttribute('placeholder', '198.18.0.1/16')
    expect(screen.getByLabelText('cache-max-size')).toHaveValue('4096')
    expect(screen.getByRole('switch', { name: 'enable' })).toBeChecked()
    // 长 extra 文案已迁入 tooltip，不再占据字段下方高度。
    expect(within(activePane()).queryByText(/留空不监听；格式 host:port/)).not.toBeInTheDocument()
    expect(within(activePane()).queryByText(/每项回车添加/)).not.toBeInTheDocument()
    expect(screen.queryByText('fallback-filter 在「DNS 策略」页编辑')).not.toBeInTheDocument()
    expect(screen.queryByText('保存会提交全部高级字段')).not.toBeInTheDocument()
  }, LONG_TEST_TIMEOUT)
})

describe('DNS 源子页', () => {
  it('协议构建新增源、重名校验与完整 PUT 保存', async () => {
    const user = userEvent.setup()
    const savedView = dnsView({
      model: {
        ...dnsModel(),
        sources: [
          ...dnsModel().sources,
          {
            id: 's4',
            name: 'Custom DoH',
            server:
              'https://dns.custom.test:8443/dns-query#h3=true&ecs=1.2.3.4/24&Proxy',
          },
          {
            id: 's5',
            name: 'Custom DoT',
            server: 'tls://dot.custom.test:853#skip-cert-verify=true',
          },
        ],
      },
    })
    const { requests } = await openDnsPage(dnsView(), {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', body: savedView }],
    })

    // 添加第一个源：https 协议字段构建。
    await user.click(screen.getByRole('button', { name: /添加 DNS 源/ }))
    let dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()
    expect(within(dialog).getByText('新建 DNS 源')).toBeInTheDocument()

    // 重名拦截。
    await user.type(within(dialog).getByLabelText('源名称'), 'AliDNS')
    await user.type(within(dialog).getByLabelText('主机 / 地址'), 'dns.dup.test')
    await user.click(within(dialog).getByRole('button', { name: '保存源' }))
    expect(
      await within(dialog).findByText('已存在同名 DNS 源「AliDNS」，请换一个名称'),
    ).toBeInTheDocument()

    await user.clear(within(dialog).getByLabelText('源名称'))
    await user.type(within(dialog).getByLabelText('源名称'), 'Custom DoH')
    await user.clear(within(dialog).getByLabelText('主机 / 地址'))
    await user.type(within(dialog).getByLabelText('主机 / 地址'), 'dns.custom.test')
    await user.type(within(dialog).getByLabelText('端口'), '8443')
    await chooseOption(user, within(dialog).getByLabelText('h3'), 'true（启用）')
    await user.type(within(dialog).getByLabelText('ecs'), '1.2.3.4/24')
    await user.type(within(dialog).getByLabelText('proxy'), 'Proxy')
    expect(within(dialog).getByTestId('dns-server-preview')).toHaveTextContent(
      'https://dns.custom.test:8443/dns-query#h3=true&ecs=1.2.3.4/24&Proxy',
    )
    await user.click(within(dialog).getByRole('button', { name: '保存源' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    expect(within(activePane()).getByText('Custom DoH')).toBeInTheDocument()

    // 添加第二个源：切换 tls 协议，端口与 skip-cert-verify。
    await user.click(screen.getByRole('button', { name: /添加 DNS 源/ }))
    dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('源名称'), 'Custom DoT')
    await chooseOption(user, within(dialog).getByLabelText('协议'), 'tls（DoT）')
    expect(within(dialog).queryByLabelText('DoH 路径')).not.toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('主机 / 地址'), 'dot.custom.test')
    await user.type(within(dialog).getByLabelText('端口'), '853')
    await chooseOption(user, within(dialog).getByLabelText('skip-cert-verify'), 'true（跳过校验）')
    expect(within(dialog).getByTestId('dns-server-preview')).toHaveTextContent(
      'tls://dot.custom.test:853#skip-cert-verify=true',
    )
    await user.click(within(dialog).getByRole('button', { name: '保存源' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    expect(within(activePane()).getByText('Custom DoT')).toBeInTheDocument()

    // 保存：PUT 完整 {model, advanced}。
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    expect(put?.url).toBe('/api/profiles/router/dns')
    const payload = JSON.parse(put?.body ?? '{}') as {
      model: { version: number; sources: Array<{ id: string; name: string; server: string }> }
      advanced: Record<string, unknown>
    }
    expect(payload.model.version).toBe(1)
    expect(payload.model.sources).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          id: 's4',
          name: 'Custom DoH',
          server: 'https://dns.custom.test:8443/dns-query#h3=true&ecs=1.2.3.4/24&Proxy',
        }),
        expect.objectContaining({
          id: 's5',
          name: 'Custom DoT',
          server: 'tls://dot.custom.test:853#skip-cert-verify=true',
        }),
      ]),
    )
    expect(payload.model.sources).toHaveLength(5)
    // 完整 advanced：全部 20 个已知字段都提交。
    expect(Object.keys(payload.advanced).sort()).toEqual(
      [
        'enable',
        'prefer-h3',
        'ipv6',
        'ipv6-timeout',
        'use-hosts',
        'use-system-hosts',
        'respect-rules',
        'fallback-filter',
        'fallback-lazy-query',
        'listen',
        'listen-routing-mark',
        'enhanced-mode',
        'fake-ip-range',
        'fake-ip-range6',
        'fake-ip-filter',
        'fake-ip-filter-mode',
        'fake-ip-ttl',
        'cache-algorithm',
        'cache-max-size',
        'direct-nameserver-follow-policy',
      ].sort(),
    )
    expect(payload.advanced['fake-ip-filter']).toEqual(['+.lan', '*.local'])
    expect(payload.advanced['fallback-filter']).toEqual({
      geoip: true,
      'geoip-code': 'CN',
      geosite: [],
      ipcidr: [],
      domain: [],
    })
    expect(await screen.findByText(/DNS 已保存；Raw Base 与 Profile 已同步/)).toBeInTheDocument()
    expect(screen.queryByText('有未保存修改')).not.toBeInTheDocument()
  }, LONG_TEST_TIMEOUT)

  it('编辑保留未知参数、未知协议 raw 兜底、删除引用保护与保存', async () => {
    const user = userEvent.setup()
    const baseModel = dnsModel()
    const initialView = dnsView({
      model: {
        ...baseModel,
        sources: [
          ...baseModel.sources,
          { id: 's9', name: 'FTP DNS', server: 'ftp://1.1.1.1/custom#x=1&y' },
        ],
      },
    })
    const savedModel = {
      ...baseModel,
      sources: [
        baseModel.sources[0]!,
        baseModel.sources[1]!,
        {
          id: 's3',
          name: 'Extra DoH',
          server: 'https://dns.edited.test/dns-query#RULES&foo=bar',
        },
      ],
    }
    const savedView = dnsView({ model: savedModel })
    const { requests } = await openDnsPage(initialView, {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', body: savedView }],
    })

    // 编辑 Extra DoH：未知参数 foo=bar 保留，RULES 映射为 proxy 裸片段。
    await user.click(screen.getByRole('button', { name: '编辑源 Extra DoH' }))
    let dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('proxy')).toHaveValue('RULES')
    expect(within(dialog).getByText('已保留的片段（1）')).toBeInTheDocument()
    expect(within(dialog).getByText('foo=bar')).toBeInTheDocument()
    // 保留的 info 提示可关闭，关闭后本弹窗内不再显示。
    const preservedAlert = alertFor(dialog, '已保留的片段（1）')
    await user.click(alertCloseButton(preservedAlert))
    await waitFor(() => {
      expect(preservedAlert).toHaveAttribute('data-show', 'false')
    })
    expect(within(dialog).getByTestId('dns-server-preview')).toHaveTextContent(
      'https://dns.extra.test/dns-query#RULES&foo=bar',
    )
    await user.clear(within(dialog).getByLabelText('主机 / 地址'))
    await user.type(within(dialog).getByLabelText('主机 / 地址'), 'dns.edited.test')
    expect(within(dialog).getByTestId('dns-server-preview')).toHaveTextContent(
      'https://dns.edited.test/dns-query#RULES&foo=bar',
    )
    await user.click(within(dialog).getByRole('button', { name: '保存源' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    expect(within(activePane()).getByText('dns.edited.test/dns-query')).toBeInTheDocument()
    expect(within(activePane()).getByText('foo=bar')).toBeInTheDocument()

    // 未知协议：自动进入原始 server 字符串模式，保留原字符串并可修改。
    await user.click(screen.getByRole('button', { name: '编辑源 FTP DNS' }))
    dialog = await screen.findByRole('dialog')
    const rawNoteAlert = alertFor(dialog, '无法用结构化字段表示')
    expect(rawNoteAlert).toBeInTheDocument()
    await user.click(alertCloseButton(rawNoteAlert))
    await waitFor(() => {
      expect(rawNoteAlert).toHaveAttribute('data-show', 'false')
    })
    expect(within(dialog).getByRole('textbox', { name: '原始 server 字符串' })).toHaveValue(
      'ftp://1.1.1.1/custom#x=1&y',
    )
    await user.clear(within(dialog).getByRole('textbox', { name: '原始 server 字符串' }))
    await user.type(within(dialog).getByRole('textbox', { name: '原始 server 字符串' }), 'ftp://2.2.2.2/custom#z=2')
    expect(within(dialog).getByText('server 字符串语法校验通过')).toBeInTheDocument()
    expect(within(dialog).getAllByText(/未内置协议 ftp/).length).toBeGreaterThan(0)
    const syntaxOkAlert = alertFor(dialog, 'server 字符串语法校验通过')
    await user.click(alertCloseButton(syntaxOkAlert))
    await waitFor(() => {
      expect(syntaxOkAlert).toHaveAttribute('data-show', 'false')
    })
    await user.click(within(dialog).getByRole('button', { name: '保存源' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    const ftpRow = tableRows().find((cells) => cells[0]?.startsWith('FTP DNS'))
    expect(ftpRow?.[1]).toContain('ftp')
    expect(ftpRow?.[2]).toBe('2.2.2.2/custom')
    expect(ftpRow?.[3]).toContain('z=2')

    // 删除未被引用的 FTP DNS。
    await user.click(screen.getByRole('button', { name: '删除源 FTP DNS' }))
    const confirm = await activeDialog(1)
    await user.click(within(confirm).getByRole('button', { name: /删\s*除/ }))
    await waitFor(() => {
      expect(within(activePane()).queryByText('FTP DNS')).not.toBeInTheDocument()
    })

    // 被分组引用的源禁止删除，提示引用分组。
    await user.click(screen.getByRole('button', { name: '删除源 AliDNS' }))
    expect(await screen.findByText(/无法删除：该源正被分组/)).toBeInTheDocument()
    expect(screen.getByText(/「Default」/)).toBeInTheDocument()
    expect(within(activePane()).getByText('AliDNS')).toBeInTheDocument()

    // 保存：编辑后的 server 保留未知参数，被删除的源不再出现。
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    const payload = JSON.parse(put?.body ?? '{}') as {
      model: { sources: Array<{ id: string; server: string }> }
    }
    expect(payload.model.sources).toEqual([
      { id: 's1', name: 'AliDNS', server: 'https://dns.alidns.com/dns-query#h3=true' },
      { id: 's2', name: 'Pure IP', server: '223.5.5.5' },
      { id: 's3', name: 'Extra DoH', server: 'https://dns.edited.test/dns-query#RULES&foo=bar' },
    ])
  }, LONG_TEST_TIMEOUT)

  it('切换协议时隐藏参数原样保留，system 不展示主机与参数', async () => {
    const user = userEvent.setup()
    await openDnsPage(dnsView())
    await user.click(screen.getByRole('button', { name: /添加 DNS 源/ }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('源名称'), 'Mixed')
    await user.type(within(dialog).getByLabelText('主机 / 地址'), 'dns.mixed.test')
    await chooseOption(user, within(dialog).getByLabelText('h3'), 'true（启用）')
    await chooseOption(user, within(dialog).getByLabelText('协议'), 'system（系统 DNS）')
    expect(within(dialog).queryByLabelText('主机 / 地址')).not.toBeInTheDocument()
    expect(within(dialog).getByText('system 使用系统 DNS')).toBeInTheDocument()
    // 原 https 的 h3 参数在切换到 system 后作为未展示参数保留。
    expect(within(dialog).getByText('已保留的片段（1）')).toBeInTheDocument()
    expect(within(dialog).getByText('#h3=true')).toBeInTheDocument()
    expect(within(dialog).getByTestId('dns-server-preview')).toHaveTextContent('system#h3=true')
  })
})

describe('DNS 分组子页', () => {
  it('成员有序添加、上移/移除、角色引用保护、删除与保存', async () => {
    const user = userEvent.setup()
    const baseModel = dnsModel()
    const savedModel = {
      ...baseModel,
      groups: [
        baseModel.groups[0]!,
        baseModel.groups[1]!,
        { id: 'g1', name: 'New Group', sources: ['s2'] },
      ],
    }
    const savedView = dnsView({ model: savedModel })
    const { requests } = await openDnsPage(dnsView(), {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', body: savedView }],
    })
    await openTab(user, 'DNS 分组')

    // 角色引用在分组列表展示。
    expect(within(activePane()).getByText('nameserver')).toBeInTheDocument()
    expect(within(activePane()).getByText('default-nameserver')).toBeInTheDocument()
    expect(within(activePane()).getByText('规则目标 × 2')).toBeInTheDocument()

    // 编辑被引用分组：展示引用位置与成员顺序。
    await user.click(screen.getByRole('button', { name: '编辑分组 Default' }))
    let dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('该分组当前被策略引用')).toBeInTheDocument()
    expect(within(dialog).getByText(/nameserver 角色、2 条策略规则/)).toBeInTheDocument()
    expect(tableRows(dialog).map((cells) => cells[1])).toEqual(['AliDNS', 'Extra DoH'])
    await user.click(within(dialog).getByRole('button', { name: /取\s*消/ }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })

    // 被引用的分组禁止删除。
    await user.click(screen.getByRole('button', { name: '删除分组 Default' }))
    expect(await screen.findByText(/无法删除：该分组正被策略引用/)).toBeInTheDocument()
    expect(within(activePane()).getByText('Default')).toBeInTheDocument()

    // 新建分组：空成员校验、添加、上移、移除。
    await user.click(screen.getByRole('button', { name: /添加 DNS 分组/ }))
    dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('分组名称'), 'New Group')
    await user.click(within(dialog).getByRole('button', { name: '保存分组' }))
    expect(
      await within(dialog).findByText('至少选择一个源作为分组有序成员'),
    ).toBeInTheDocument()

    await chooseOption(user, within(dialog).getByLabelText('添加源到分组'), 'AliDNS（s1）')
    await chooseOption(user, within(dialog).getByLabelText('添加源到分组'), 'Pure IP（s2）')
    expect(tableRows(dialog).map((cells) => cells[1])).toEqual(['AliDNS', 'Pure IP'])

    await user.click(within(dialog).getByRole('button', { name: '上移 Pure IP' }))
    expect(tableRows(dialog).map((cells) => cells[1])).toEqual(['Pure IP', 'AliDNS'])
    await user.click(within(dialog).getByRole('button', { name: '移除 AliDNS' }))
    expect(tableRows(dialog).map((cells) => cells[1])).toEqual(['Pure IP'])

    await user.click(within(dialog).getByRole('button', { name: '保存分组' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    expect(within(activePane()).getByText('New Group')).toBeInTheDocument()
    expect(within(activePane()).getAllByText('1. Pure IP').length).toBe(2)

    // 重名校验。
    await user.click(screen.getByRole('button', { name: /添加 DNS 分组/ }))
    dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('分组名称'), 'Default')
    await chooseOption(user, within(dialog).getByLabelText('添加源到分组'), 'AliDNS（s1）')
    await user.click(within(dialog).getByRole('button', { name: '保存分组' }))
    expect(
      await within(dialog).findByText('已存在同名 DNS 分组「Default」，请换一个名称'),
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: /取\s*消/ }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })

    // 删除未被引用的分组。
    await user.click(screen.getByRole('button', { name: '删除分组 Unused' }))
    const confirm = await activeDialog(1)
    await user.click(within(confirm).getByRole('button', { name: /删\s*除/ }))
    await waitFor(() => {
      expect(within(activePane()).queryByText('Unused')).not.toBeInTheDocument()
    })

    // 保存：新分组按顺序写入模型。
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    const payload = JSON.parse(put?.body ?? '{}') as {
      model: { groups: Array<{ id: string; name: string; sources: string[] }> }
    }
    expect(payload.model.groups).toEqual([
      { id: 'default', name: 'Default', sources: ['s1', 's3'] },
      { id: 'pure', name: 'Pure IP', sources: ['s2'] },
      { id: 'g1', name: 'New Group', sources: ['s2'] },
    ])
  }, LONG_TEST_TIMEOUT)
})

describe('DNS 策略子页', () => {
  it('角色选择、default-nameserver 校验、规则增改序/重复/GeoIP 提示与保存', async () => {
    const user = userEvent.setup()
    const updatedPolicy = {
      nameserver_group: 'default',
      fallback_group: 'default',
      default_nameserver_group: 'pure',
      direct_nameserver_group: '',
      rules: [
        { kind: 'domain' as const, value: 'example.test', group: 'default' },
        { kind: 'suffix_plus' as const, value: 'Example.org', group: 'default' },
        { kind: 'geosite' as const, value: 'gfw', group: 'default' },
      ],
    }
    const updatedAdvanced = {
      ...dnsView().advanced,
      'fallback-filter': {
        geoip: true,
        'geoip-code': 'CN',
        geosite: ['gfw'],
        ipcidr: ['240.0.0.0/4'],
        domain: ['+.example.com'],
      },
    }
    const savedView = dnsView({ model: { ...dnsModel(), policy: updatedPolicy }, advanced: updatedAdvanced })
    const { requests } = await openDnsPage(dnsView(), {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', body: savedView }],
    })
    await openTab(user, 'DNS 策略')

    // 顶部 GeoIP 大提示已移除；角色语义与 fallback-filter 卡片说明保留。
    expect(
      within(activePane()).queryByText('GeoIP 不是 mihomo nameserver-policy 的合法 key'),
    ).not.toBeInTheDocument()
    expect(
      within(activePane()).getByText(/仅在选中 fallback 组时生效/),
    ).toBeInTheDocument()
    expect(within(activePane()).getByText(/不选则省略 dns\.fallback/)).toBeInTheDocument()
    expect(
      within(activePane()).getByText(/组内源必须是纯 IP（可带协议\/端口）或 system/),
    ).toBeInTheDocument()

    // default-nameserver 选择含主机名的源 → 提示不可用；改回纯 IP 组。
    await chooseOption(
      user,
      within(activePane()).getByLabelText('default-nameserver 组'),
      'Default（2 个源）',
    )
    // 重复的专项 Alert 已移除；校验错误汇总仍展示同一问题。
    expect(
      await within(activePane()).findByText(
        /default-nameserver 组「Default」包含不能用作默认解析器的源/,
      ),
    ).toBeInTheDocument()
    expect(
      within(activePane()).queryByText('default-nameserver 组包含不能用作默认解析器的源'),
    ).not.toBeInTheDocument()
    await chooseOption(
      user,
      within(activePane()).getByLabelText('default-nameserver 组'),
      'Pure IP（1 个源）',
    )
    await waitFor(() => {
      expect(
        within(activePane()).queryByText(/default-nameserver 组「Default」包含不能用作默认解析器的源/),
      ).not.toBeInTheDocument()
    })

    // 未选择 fallback 组时不再弹出固定 Alert。
    expect(within(activePane()).queryByText('尚未选择 fallback 组')).not.toBeInTheDocument()
    await chooseOption(user, within(activePane()).getByLabelText('fallback 组'), 'Default（2 个源）')
    expect(within(activePane()).queryByText('尚未选择 fallback 组')).not.toBeInTheDocument()

    // 添加规则：必填校验 → 非法域名 → GeoIP 非法 key 提示 → 合法 suffix_plus。
    await user.click(within(activePane()).getByRole('button', { name: /添加规则/ }))
    let dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: '保存规则' }))
    expect(await within(dialog).findByText('请输入规则值')).toBeInTheDocument()
    expect(await within(dialog).findByText('请选择目标分组')).toBeInTheDocument()

    const valueInput = within(dialog).getByLabelText('规则值')
    await user.type(valueInput, 'bad domain')
    await user.click(within(dialog).getByRole('button', { name: '保存规则' }))
    expect(await within(dialog).findByText(/域名格式不合法/)).toBeInTheDocument()
    expect(within(dialog).getByTestId('dns-rule-key-preview')).toHaveTextContent('—')

    await user.clear(valueInput)
    await user.type(valueInput, 'geoip:cn')
    await user.click(within(dialog).getByRole('button', { name: '保存规则' }))
    expect(
      await within(dialog).findByText(/GeoIP 不是 mihomo nameserver-policy 的合法 key；请改用/),
    ).toBeInTheDocument()
    const geoipContextAlert = alertFor(dialog, 'GeoIP 不是 nameserver-policy 的合法 key')
    // GeoIP 上下文警告可关闭；字段错误（阻断保存）在关闭后仍显示。
    await user.click(alertCloseButton(geoipContextAlert))
    await waitFor(() => {
      expect(geoipContextAlert).toHaveAttribute('data-show', 'false')
    })
    expect(
      within(dialog).getByText(/GeoIP 不是 mihomo nameserver-policy 的合法 key；请改用/),
    ).toBeInTheDocument()

    await chooseOption(user, within(dialog).getByLabelText('匹配类型'), 'suffix_plus（子域名，+.value）')
    await user.clear(valueInput)
    await user.type(valueInput, 'Example.org')
    expect(within(dialog).getByTestId('dns-rule-key-preview')).toHaveTextContent('+.Example.org')
    await chooseOption(user, within(dialog).getByLabelText('目标组'), 'Default（2 个源）')
    await user.click(within(dialog).getByRole('button', { name: '保存规则' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    expect(tableRows().map((cells) => cells[2])).toContain('Example.org')

    // 重复 key：suffix_plus example.org. 与已有 Example.org 去重后相同。
    await user.click(within(activePane()).getByRole('button', { name: /添加规则/ }))
    dialog = await screen.findByRole('dialog')
    await chooseOption(user, within(dialog).getByLabelText('匹配类型'), 'suffix_plus（子域名，+.value）')
    await user.type(within(dialog).getByLabelText('规则值'), 'example.org.')
    await chooseOption(user, within(dialog).getByLabelText('目标组'), 'Default（2 个源）')
    await user.click(within(dialog).getByRole('button', { name: '保存规则' }))
    expect(
      await within(dialog).findByText(/与第 3 条规则重复：策略 key「\+\.example\.org\.」已存在/),
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: /取\s*消/ }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })

    // 添加 geosite 规则并调整顺序（上移、删除）。
    await user.click(within(activePane()).getByRole('button', { name: /添加规则/ }))
    dialog = await screen.findByRole('dialog')
    await chooseOption(user, within(dialog).getByLabelText('匹配类型'), 'geosite（GeoSite 分类）')
    await user.type(within(dialog).getByLabelText('规则值'), 'gfw')
    await chooseOption(user, within(dialog).getByLabelText('目标组'), 'Default（2 个源）')
    await user.click(within(dialog).getByRole('button', { name: '保存规则' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    expect(tableRows().map((cells) => cells[2])).toEqual([
      'example.test',
      'cn',
      'Example.org',
      'gfw',
    ])
    await user.click(screen.getByRole('button', { name: '上移规则 3' }))
    expect(tableRows().map((cells) => cells[2])).toEqual([
      'example.test',
      'Example.org',
      'cn',
      'gfw',
    ])
    await user.click(screen.getByRole('button', { name: '删除规则 3' }))
    expect(tableRows().map((cells) => cells[2])).toEqual(['example.test', 'Example.org', 'gfw'])

    // fallback-filter 编辑：geosite/ipcidr/domain 与 geoip-code 校验。
    const geositeSelect = screen.getByLabelText('fallback-filter geosite')
    await user.click(geositeSelect)
    await user.keyboard('gfw{enter}')
    await user.click(screen.getByLabelText('fallback-filter ipcidr'))
    await user.keyboard('240.0.0.0/4{enter}')
    await user.click(screen.getByLabelText('fallback-filter domain'))
    await user.keyboard('+.example.com{enter}')
    const geoipCode = screen.getByLabelText('fallback-filter geoip-code')
    await user.clear(geoipCode)
    await waitFor(() => {
      expect(screen.getAllByText(/geoip-code 不能为空/).length).toBeGreaterThan(0)
    })
    await user.type(geoipCode, 'CN')
    await waitFor(() => {
      expect(screen.queryAllByText(/geoip-code 不能为空/)).toHaveLength(0)
    })

    // 保存并断言策略与 fallback-filter。
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    const payload = JSON.parse(put?.body ?? '{}') as {
      model: { policy: typeof updatedPolicy }
      advanced: { 'fallback-filter': Record<string, unknown> }
    }
    expect(payload.model.policy).toEqual(updatedPolicy)
    expect(payload.advanced['fallback-filter']).toEqual({
      geoip: true,
      'geoip-code': 'CN',
      geosite: ['gfw'],
      ipcidr: ['240.0.0.0/4'],
      domain: ['+.example.com'],
    })
  }, LONG_TEST_TIMEOUT)

  it('GeoIP 结果判断组合控件：关闭禁用 code、required 随开关、开启为空报错、关闭后允许空值保存', async () => {
    const user = userEvent.setup()
    const savedView = dnsView({
      advanced: {
        'fallback-filter': { geoip: false, 'geoip-code': '', geosite: [], ipcidr: [], domain: [] },
      },
    })
    const { requests } = await openDnsPage(dnsView(), {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', body: savedView }],
    })
    await openTab(user, 'DNS 策略')
    const card = cardByTitle(activePane(), 'fallback-filter（GeoIP / GeoSite 分流）')
    const geoipSwitch = within(card).getByRole('switch', { name: 'fallback-filter geoip' })
    const geoipCode = within(card).getByLabelText('fallback-filter geoip-code')
    const geoipLabel = within(card).getByText('GeoIP 结果判断').closest('label')
    if (!geoipLabel) {
      throw new Error('未找到 GeoIP 结果判断标签')
    }
    expect(geoipSwitch).toBeChecked()
    expect(geoipCode).toBeEnabled()
    expect(geoipLabel).toHaveClass('ant-form-item-required')
    expect(within(card).queryByText('geoip-code 不能为空（例如 CN）')).not.toBeInTheDocument()

    // 开启且为空：就地显示字段错误（本地校验同步要求非空）。
    await user.clear(geoipCode)
    expect(await within(card).findByText('geoip-code 不能为空（例如 CN）')).toBeInTheDocument()
    // 保存被本地校验阻断，且问题归属 DNS 策略子页（不跳到高级页）。
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    expect(await screen.findByText(/请先修复 1 个校验问题（DNS 策略）/)).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'DNS 策略', selected: true })).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'PUT')).toBe(false)

    // 关闭：code 禁用、required 与字段错误随开关消失，空值允许保存。
    await user.click(geoipSwitch)
    await waitFor(() => {
      expect(geoipSwitch).not.toBeChecked()
    })
    expect(geoipCode).toBeDisabled()
    expect(geoipLabel).not.toHaveClass('ant-form-item-required')
    await waitFor(() => {
      expect(within(card).queryByText('geoip-code 不能为空（例如 CN）')).not.toBeInTheDocument()
    })
    expect(within(card).queryByText('尚未选择 fallback 组')).not.toBeInTheDocument()

    // 重新开启：空值再次呈现错误；关闭后错误消失（required 与错误只随开关）。
    await user.click(geoipSwitch)
    await waitFor(() => {
      expect(geoipSwitch).toBeChecked()
    })
    expect(geoipCode).toBeEnabled()
    expect(geoipLabel).toHaveClass('ant-form-item-required')
    expect(await within(card).findByText('geoip-code 不能为空（例如 CN）')).toBeInTheDocument()
    await user.click(geoipSwitch)
    await waitFor(() => {
      expect(geoipCode).toBeDisabled()
    })
    await waitFor(() => {
      expect(within(card).queryByText('geoip-code 不能为空（例如 CN）')).not.toBeInTheDocument()
    })

    // 未选择 fallback 组也可编辑；保存提交完整 fallback-filter，geoip-code 保留空值。
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    const payload = JSON.parse(put?.body ?? '{}') as {
      advanced: { 'fallback-filter': Record<string, unknown> }
    }
    expect(payload.advanced['fallback-filter']).toEqual({
      geoip: false,
      'geoip-code': '',
      geosite: [],
      ipcidr: [],
      domain: [],
    })
  }, LONG_TEST_TIMEOUT)
})

describe('高级子页与保存前校验', () => {
  it('非法高级字段阻断保存并提示；修复后提交完整高级字段，未知字段不发送', async () => {
    const user = userEvent.setup()
    const initial = dnsView()
    initial.advanced['custom-dns-field'] = { a: 1 }
    const savedAdvanced = {
      ...initial.advanced,
      'prefer-h3': true,
      listen: '0.0.0.0:7874',
      'listen-routing-mark': 5,
      'fake-ip-filter': ['+.lan', '*.local', '+.custom.test'],
      'cache-algorithm': 'arc' as const,
    }
    const savedView = dnsView({ advanced: savedAdvanced })
    const { requests } = await openDnsPage(initial, {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', body: savedView }],
    })
    await openTab(user, '高级')

    expect(
      within(activePane()).getByText('Base 中保留了表单未展示的未知 DNS 字段'),
    ).toBeInTheDocument()
    expect(within(activePane()).getByText('custom-dns-field')).toBeInTheDocument()
    const unknownAlert = alertFor(activePane(), 'Base 中保留了表单未展示的未知 DNS 字段')
    await user.click(alertCloseButton(unknownAlert))
    await waitFor(() => {
      expect(unknownAlert).not.toBeVisible()
    })

    // 打开 prefer-h3、填 listen、清空 listen-routing-mark。
    await user.click(screen.getByRole('switch', { name: 'prefer-h3' }))
    await user.type(screen.getByLabelText('listen'), '0.0.0.0:7874')
    const routingMark = screen.getByLabelText('listen-routing-mark')
    await user.clear(routingMark)
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    expect(await screen.findByText('listen-routing-mark 必须是非负整数')).toBeInTheDocument()
    expect(await screen.findByText(/请先修复 1 个校验问题（高级）/)).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'PUT')).toBe(false)

    // 修复 listen-routing-mark，制造 fake-ip-range 错误。
    await user.type(routingMark, '5')
    const fakeIpRange = screen.getByLabelText('fake-ip-range')
    await user.clear(fakeIpRange)
    await user.type(fakeIpRange, 'bad')
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    expect(await screen.findByText(/fake-ip-range 必须是 IPv4 CIDR/)).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'PUT')).toBe(false)

    // 修复并修改 fake-ip-filter 与 cache-algorithm。
    await user.clear(fakeIpRange)
    await user.type(fakeIpRange, '198.18.0.1/16')
    await user.click(screen.getByLabelText('fake-ip-filter'))
    await user.keyboard('+.custom.test{enter}')
    await chooseOption(user, screen.getByLabelText('cache-algorithm'), 'arc')
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    const payload = JSON.parse(put?.body ?? '{}') as { advanced: Record<string, unknown> }
    expect(payload.advanced).toMatchObject({
      'prefer-h3': true,
      listen: '0.0.0.0:7874',
      'listen-routing-mark': 5,
      'fake-ip-range': '198.18.0.1/16',
      'fake-ip-filter': ['+.lan', '*.local', '+.custom.test'],
      'cache-algorithm': 'arc',
    })
    expect(payload.advanced).not.toHaveProperty('custom-dns-field')
    expect(await screen.findByText(/DNS 已保存；Raw Base 与 Profile 已同步/)).toBeInTheDocument()
  }, LONG_TEST_TIMEOUT)
})

describe('旧 Profile 派生与保存', () => {
  it('legacy 派生来源标记、真实 warning 可关闭与保存后切换为 DNS 模型', async () => {
    const user = userEvent.setup()
    const legacy = legacyDnsView()
    const savedView = dnsView({ model: legacy.model })
    const { requests } = await openDnsPage(legacy, {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', body: savedView }],
    })

    expect(screen.getByText('来源：Base DNS 派生')).toBeInTheDocument()
    // 派生方式由来源 Tag 表达，不再展示固定 Alert 与无信息量的 DNS_MODEL_DERIVED warning。
    expect(screen.queryByText('当前由 Base DNS 派生；保存后切换到 DNS 模型')).not.toBeInTheDocument()
    expect(screen.queryByText(/DNS_MODEL_DERIVED/)).not.toBeInTheDocument()
    // 真实的派生 warning 仍展示，且可关闭。
    expect(screen.getByText('服务端提示（1）')).toBeInTheDocument()
    expect(screen.getByText(/DNS_MODEL_POLICY_KEY_SKIPPED/)).toBeInTheDocument()
    const warningAlert = screen.getByText('服务端提示（1）').closest<HTMLElement>('.ant-alert')
    if (!warningAlert) {
      throw new Error('未找到服务端提示 Alert')
    }
    await user.click(alertCloseButton(warningAlert))
    await waitFor(() => {
      expect(warningAlert).not.toBeVisible()
    })
    expect(screen.getByText(/DNS_MODEL_POLICY_KEY_SKIPPED/)).not.toBeVisible()
    expect(screen.queryByText('有未保存修改')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    const payload = JSON.parse(put?.body ?? '{}') as { model: unknown }
    expect(payload.model).toEqual(legacy.model)

    expect(await screen.findByText('来源：DNS 模型')).toBeInTheDocument()
    await waitFor(() => {
      expect(
        screen.queryByText('当前由 Base DNS 派生；保存后切换到 DNS 模型'),
      ).not.toBeInTheDocument()
    })
    expect(await screen.findByText(/DNS 已保存；Raw Base 与 Profile 已同步/)).toBeInTheDocument()
    expect(await screen.findByText(/当前配置未自动刷新/)).toBeInTheDocument()
  })
})

describe('保存错误与诊断', () => {
  it('422 DNS_MODEL_INVALID 展示真实诊断、切到出错子页并保留草稿', async () => {
    const user = userEvent.setup()
    const errorBody = {
      error: {
        code: 'DNS_MODEL_INVALID',
        message: 'profile DNS model is invalid',
        details: [
          {
            severity: 'error',
            code: 'DNS_MODEL_INVALID',
            scope: 'dns',
            location: { field: 'model.policy.rules[1].value' },
            message: 'DNS rule value "bad" is not a valid domain (use the bare domain, for example example.com)',
            hint: 'use a bare domain without scheme, path or wildcard',
          },
        ],
      },
    }
    await openDnsPage(dnsView(), {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', status: 422, body: errorBody }],
    })
    await openTab(user, '高级')
    await user.click(screen.getByRole('switch', { name: 'prefer-h3' }))
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))

    expect(await screen.findByText('保存 DNS 失败')).toBeInTheDocument()
    expect(screen.getAllByText(/DNS_MODEL_INVALID/).length).toBeGreaterThan(0)
    expect(
      screen.getAllByText(/DNS rule value "bad" is not a valid domain/).length,
    ).toBeGreaterThan(0)
    expect(screen.getAllByText(/use a bare domain without scheme/).length).toBeGreaterThan(0)
    // 保存失败后切到出错字段所在的策略页，草稿不丢。
    expect(await screen.findByRole('tab', { name: 'DNS 策略', selected: true })).toBeInTheDocument()
    expect(screen.getByText('有未保存修改')).toBeInTheDocument()
    await openTab(user, '高级')
    expect(screen.getByRole('switch', { name: 'prefer-h3' })).toBeChecked()
  })

  it('422 BASE_MANAGED_DNS 展示真实错误与诊断并保留草稿', async () => {
    const user = userEvent.setup()
    const errorBody = {
      error: {
        code: 'BASE_MANAGED_DNS',
        message: 'profile base must not configure system-generated DNS fields: dns.proxy-server-nameserver',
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
    await openDnsPage(dnsView(), {
      extra: [{ match: '/api/profiles/router/dns', method: 'PUT', status: 422, body: errorBody }],
    })
    await openTab(user, '高级')
    await user.type(screen.getByLabelText('listen'), '0.0.0.0:7874')
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))

    expect(await screen.findByText('保存 DNS 失败')).toBeInTheDocument()
    expect(screen.getAllByText(/BASE_MANAGED_DNS/).length).toBeGreaterThan(0)
    expect(
      screen.getAllByText(/generated from sources automatically and cannot be configured/).length,
    ).toBeGreaterThan(0)
    expect(screen.getByText('有未保存修改')).toBeInTheDocument()
    expect(screen.getByLabelText('listen')).toHaveValue('0.0.0.0:7874')
  })

  it('GET 422 诊断展示并可重试', async () => {
    const user = userEvent.setup()
    const errorBody = {
      error: {
        code: 'DNS_MODEL_INVALID',
        message: 'profile DNS model is invalid',
        details: [
          {
            severity: 'error',
            code: 'DNS_MODEL_INVALID',
            scope: 'dns',
            location: { field: 'model.sources[0].server' },
            message: 'DNS source server "bad" is not a valid DNS server',
            hint: 'use scheme://host[:port][/path]',
          },
        ],
      },
    }
    const { requests } = mockDnsPage(dnsView(), {
      extra: [{ match: '/api/profiles/router/dns', status: 422, body: errorBody }],
    })
    renderApp(appRoutes, { route: '/dns' })

    expect(await screen.findByText('DNS 配置加载失败')).toBeInTheDocument()
    expect(screen.getByText(/DNS_MODEL_INVALID: DNS source server "bad"/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /重\s*试/ }))
    await waitFor(() => {
      const gets = requests.filter(
        (request) => request.method === 'GET' && request.url === '/api/profiles/router/dns',
      )
      expect(gets.length).toBeGreaterThanOrEqual(2)
    })
  })
})

describe('Profile 切换、未保存守卫与保存中禁用', () => {
  it('未保存修改切换 Profile 先确认；离开页面确认；确认后加载新 Profile', async () => {
    const user = userEvent.setup()
    const routerView = dnsView({ advanced: { listen: '0.0.0.0:7874' } })
    const backupView = dnsView({
      profileId: 'backup',
      advanced: { listen: '0.0.0.0:7875' },
      model: {
        ...dnsModel(),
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
    })
    mockDnsPage(routerView, {
      profiles: [profileSummary('router', 'Router'), profileSummary('backup', 'Backup')],
      details: {
        router: profile(ROUTER_BASE, { id: 'router', name: 'Router' }),
        backup: profile(ROUTER_BASE, { id: 'backup', name: 'Backup' }),
      },
      bases: { router: baseView({}, 'router'), backup: baseView({}, 'backup') },
      extra: [{ match: '/api/profiles/backup/dns', body: backupView }],
    })
    // extra 的 /api/auth/me 不会被命中（前面已有），保留路由顺序清晰即可。
    renderApp(appRoutes, { route: '/dns' })
    await screen.findByText('当前 Profile：Router')
    await screen.findByRole('tab', { name: 'DNS 源' })
    await openTab(user, '高级')
    expect(screen.getByLabelText('listen')).toHaveValue('0.0.0.0:7874')

    await user.type(screen.getByLabelText('listen'), '9')
    expect(screen.getByText('有未保存修改')).toBeInTheDocument()

    // 切换 Profile：取消则保留草稿。
    await user.click(screen.getByRole('combobox', { name: '当前 Profile' }))
    await user.click(await screen.findByText('Backup'))
    let dialog = await activeDialog(1)
    expect(within(dialog).getAllByText('切换 Profile？').length).toBeGreaterThan(0)
    await user.click(within(dialog).getByRole('button', { name: /留在当前 Profile/ }))
    expect(screen.getByText('当前 Profile：Router')).toBeInTheDocument()
    expect(screen.getByLabelText('listen')).toHaveValue('0.0.0.0:78749')

    // 确认放弃后加载 Backup 的 DNS 草稿。
    await user.click(screen.getByRole('combobox', { name: '当前 Profile' }))
    await user.click(await screen.findByText('Backup'))
    dialog = await activeDialog(2)
    await user.click(within(dialog).getByRole('button', { name: /放弃修改并切换/ }))
    expect(await screen.findByText('当前 Profile：Backup')).toBeInTheDocument()
    expect(await within(activePane()).findByText('Backup DoH')).toBeInTheDocument()
    await openTab(user, '高级')
    expect(screen.getByLabelText('listen')).toHaveValue('0.0.0.0:7875')

    // 未保存时离开页面：先确认，取消留在本页。
    await user.type(screen.getByLabelText('listen'), '1')
    await user.click(screen.getByRole('menuitem', { name: /GeoIP 配置/ }))
    const leaveDialog = await activeDialog(3)
    expect(within(leaveDialog).getAllByText('离开当前页面？').length).toBeGreaterThan(0)
    await user.click(within(leaveDialog).getByRole('button', { name: /留在本页/ }))
    expect(screen.getByRole('heading', { name: 'DNS 配置' })).toBeInTheDocument()
    expect(screen.getByLabelText('listen')).toHaveValue('0.0.0.0:78751')

    await user.click(screen.getByRole('menuitem', { name: /GeoIP 配置/ }))
    const secondLeave = await activeDialog(4)
    await user.click(within(secondLeave).getByRole('button', { name: /放弃修改并离开/ }))
    expect(await screen.findByRole('heading', { name: 'GeoIP 配置' })).toBeInTheDocument()
  }, LONG_TEST_TIMEOUT)

  it('保存进行中切换 Profile 先提示保存中；取消后等待保存完成', async () => {
    const user = userEvent.setup()
    const saveGate = createGate()
    const routerView = dnsView({ advanced: { ...dnsView().advanced, listen: '0.0.0.0:7874' } })
    const backupView = dnsView({
      profileId: 'backup',
      model: {
        ...dnsModel(),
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
    })
    mockDnsPage(routerView, {
      profiles: [profileSummary('router', 'Router'), profileSummary('backup', 'Backup')],
      details: {
        router: profile(ROUTER_BASE, { id: 'router', name: 'Router' }),
        backup: profile(ROUTER_BASE, { id: 'backup', name: 'Backup' }),
      },
      bases: { router: baseView({}, 'router'), backup: baseView({}, 'backup') },
      extra: [
        {
          match: '/api/profiles/router/dns',
          method: 'PUT',
          body: routerView,
          gate: saveGate.promise,
        },
        { match: '/api/profiles/backup/dns', body: backupView },
      ],
    })
    renderApp(appRoutes, { route: '/dns' })
    await screen.findByText('当前 Profile：Router')
    await screen.findByRole('tab', { name: 'DNS 源' })

    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /保存 DNS/ })).toBeDisabled()
    })
    await user.click(screen.getByRole('combobox', { name: '当前 Profile' }))
    await user.click(await screen.findByText('Backup'))
    const dialog = await activeDialog(1)
    expect(within(dialog).getAllByText('保存中切换 Profile？').length).toBeGreaterThan(0)
    await user.click(within(dialog).getByRole('button', { name: /留在当前 Profile/ }))
    expect(screen.getByText('当前 Profile：Router')).toBeInTheDocument()

    // 放行挂起的 PUT：取消切换不影响原 Profile 的保存结果。
    saveGate.release()
    expect(await screen.findByText(/DNS 已保存；Raw Base 与 Profile 已同步/)).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /保存 DNS/ })).toBeEnabled()
    })
    // 保存完成且无未保存修改后，切换 Profile 不再弹确认。
    await user.click(screen.getByRole('combobox', { name: '当前 Profile' }))
    await user.click(await screen.findByText('Backup'))
    expect(await screen.findByText('当前 Profile：Backup')).toBeInTheDocument()
    expect(await within(activePane()).findByText('Backup DoH')).toBeInTheDocument()
  }, LONG_TEST_TIMEOUT)

  it('保存中禁用保存与编辑入口，完成后恢复', async () => {
    const user = userEvent.setup()
    const view = dnsView()
    const saveGate = createGate()
    const { requests } = await openDnsPage(view, {
      extra: [
        {
          match: '/api/profiles/router/dns',
          method: 'PUT',
          body: view,
          gate: saveGate.promise,
        },
      ],
    })
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /保存 DNS/ })).toBeDisabled()
    })
    expect(screen.getByRole('button', { name: /添加 DNS 源/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: '编辑源 AliDNS' })).toBeDisabled()
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    saveGate.release()
    expect(await screen.findByText(/DNS 已保存；Raw Base 与 Profile 已同步/)).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /保存 DNS/ })).toBeEnabled()
    })
    expect(screen.getByRole('button', { name: /添加 DNS 源/ })).toBeEnabled()
  })

  it('无 Profile 时展示空态、不请求 DNS，并可去 Profiles', async () => {
    const user = userEvent.setup()
    useAppStore.setState({ currentProfileId: null })
    const { requests } = installApiMock([
      { match: '/api/auth/me', body: SESSION },
      { match: '/api/profiles', body: [] },
    ])
    const { router } = renderApp(appRoutes, { route: '/dns' })

    expect(
      await screen.findByText('尚未创建 Profile；DNS 配置归属于 Profile，请先创建 Profile。'),
    ).toBeInTheDocument()
    expect(requests.some((request) => request.url.endsWith('/dns'))).toBe(false)
    await user.click(screen.getByRole('button', { name: /去 Profiles/ }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/profiles')
    })
  })
})

describe('保存后同步 Raw Base 与 Profile 状态', () => {
  it('保存 DNS 后丢弃旧 Profile/Base 缓存，进入 Profile 编辑器 Raw 显示新 Base', async () => {
    const user = userEvent.setup()
    const initialBase =
      'mixed-port: 7891\ndns:\n  listen: 0.0.0.0:7874\n  nameserver:\n    - https://old.example.test/dns-query\n'
    const savedBase =
      'mixed-port: 7891\nalpha-section:\n  keep: true\ndns:\n  listen: 0.0.0.0:7879\n'
    const updatedView = dnsView({
      advanced: { ...dnsView().advanced, listen: '0.0.0.0:7879' },
    })
    let saved = false
    const { requests } = mockDnsPage(updatedView, {
      profiles: [profileSummary('router', 'Router')],
      details: {
        router: () => profile(saved ? savedBase : initialBase, { id: 'router', name: 'Router' }),
      },
      bases: {
        router: () =>
          baseView(
            {
              base: saved ? savedBase : initialBase,
              dnsOverrides: { listen: '0.0.0.0:7874' },
            },
            'router',
          ),
      },
      extra: [
        {
          match: '/api/profiles/router/dns',
          method: 'PUT',
          body: () => {
            saved = true
            return updatedView
          },
        },
        { match: '/api/sources', body: [] },
        { match: '/api/routings', body: [] },
        { match: '/api/rulesets/pending', body: { items: [] } },
      ],
    })
    const { queryClient } = renderApp(appRoutes, { route: '/dns' })
    await screen.findByText('当前 Profile：Router')
    await screen.findByRole('tab', { name: 'DNS 源' })
    // 预置旧缓存，模拟此前访问过 Profile 编辑器（staleTime 内）。
    queryClient.setQueryData(queryKeys.profile('router'), profile(initialBase, { id: 'router', name: 'Router' }))
    queryClient.setQueryData(
      queryKeys.profileBase('router'),
      baseView({ base: initialBase, dnsOverrides: { listen: '0.0.0.0:7874' } }, 'router'),
    )
    await openTab(user, '高级')
    const listen = screen.getByLabelText('listen')
    await user.clear(listen)
    await user.type(listen, '0.0.0.0:7879')
    await user.click(screen.getByRole('button', { name: /保存 DNS/ }))
    await screen.findByText(/DNS 已保存；Raw Base 与 Profile 已同步/)

    // 旧缓存被丢弃，避免 Profile 编辑器挂载时读到旧 Base。
    expect(queryClient.getQueryData(queryKeys.profile('router'))).toBeUndefined()
    expect(queryClient.getQueryData(queryKeys.profileBase('router'))).toBeUndefined()

    // 进入 Profile 编辑器 Base → Raw：读回后端移除模型-owned 字段后的新 Base。
    await user.click(screen.getByRole('button', { name: /返回 Profile 编辑/ }))
    expect(await screen.findByRole('heading', { name: 'Router' })).toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Base' }))
    expect(await screen.findByRole('tab', { name: 'Raw' })).toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Raw' }))
    const editor = await screen.findByLabelText('Profile base YAML')
    await waitFor(() => {
      expect(editor).toHaveValue(savedBase)
    })
    const patchIndex = requests.findIndex((request) => request.method === 'PUT')
    expect(patchIndex).toBeGreaterThanOrEqual(0)
    expect(
      requests
        .slice(patchIndex + 1)
        .some((request) => request.method === 'GET' && request.url === '/api/profiles/router'),
    ).toBe(true)
    expect(
      requests
        .slice(patchIndex + 1)
        .some((request) => request.method === 'GET' && request.url === '/api/profiles/router/base'),
    ).toBe(true)
  }, LONG_TEST_TIMEOUT)
})

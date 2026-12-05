import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

vi.mock('../components/CodeEditor', () => ({
  CodeEditor: ({ value }: { value: string }) => <pre data-testid="code-editor">{value}</pre>,
}))

import { RoutingEditorPage } from '../pages/RoutingEditorPage'

const routing = {
  id: 'acl4ssr',
  name: 'ACL4SSR DIY',
  model: 'version: 1\ngroups: []\n',
  counts: { groups: 2, rulesets: 2, rules: 2 },
  groups: [
    {
      name: '🚀 SubProxy',
      type: 'select',
      members: [
        { kind: 'all', value: 'true' },
        { kind: 'ref', value: 'DIRECT' },
      ],
    },
    {
      name: '🇺🇸 美国节点',
      type: 'url-test',
      members: [{ kind: 'match', value: '(美国|US)' }],
      url: 'https://cp.example.test/generate_204',
      interval: 300,
      tolerance: 50,
    },
  ],
  rulesets: [
    {
      group: '🚀 SubProxy',
      kind: 'url',
      url: 'https://raw.githubusercontent.com/zhang-hz/ACL4SSR/master/Clash/Siliconeer.list',
      format: 'auto',
    },
    { group: '🚀 SubProxy', kind: 'geosite', geosite: 'cn' },
  ],
  rules: ['DOMAIN-SUFFIX,siliconeer.tech,🚀 SubProxy', 'MATCH,🚀 SubProxy'],
  compile_options: { enable_rules: true, overwrite_base_rules: true },
}

const profiles = [
  {
    id: 'router',
    name: 'AirportA 路由器',
    enabled: true,
    source_count: 1,
    routing_id: 'acl4ssr',
  },
]

const matchResult = {
  group: '🇺🇸 美国节点',
  total: 2,
  nodes: ['[AirportA] 🇺🇸 美国 01', '[AirportA] 🇺🇸 美国 02'],
  members: [
    {
      kind: 'match',
      value: '(美国|US)',
      count: 2,
      sample: ['[AirportA] 🇺🇸 美国 01'],
    },
  ],
}

function renderEditor() {
  return renderRoute(<RoutingEditorPage />, { path: '/routing/:id', route: '/routing/acl4ssr' })
}

describe('路由编辑器结构化策略组/规则集/规则', () => {
  it('策略组展示成员与参数，并按所选 Profile 打开居中匹配 Modal', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings/acl4ssr', body: routing },
      { match: '/api/profiles', body: profiles },
      { match: '/api/routings/acl4ssr/test-group', method: 'POST', body: matchResult },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: 'ACL4SSR DIY' })
    expect(await screen.findByText('🚀 SubProxy')).toBeInTheDocument()
    expect(screen.getByText('🇺🇸 美国节点')).toBeInTheDocument()
    expect(screen.getByText('全部节点：true')).toBeInTheDocument()
    expect(screen.getByText('匹配：(美国|US)')).toBeInTheDocument()
    expect(screen.getByText('自动测速')).toBeInTheDocument()
    expect(screen.getByText('interval 300s')).toBeInTheDocument()
    expect(screen.getByText(/cp\.example\.test\/generate_204/)).toBeInTheDocument()

    // 未选择 Profile 时按钮可用但点击无效，必须给出提示。
    expect(screen.getByText('选择 Profile 后可查看每组的实际匹配节点')).toBeInTheDocument()

    await user.click(screen.getByRole('combobox'))
    await user.click(await screen.findByText('AirportA 路由器'))
    await user.click(screen.getByRole('button', { name: '查看 🇺🇸 美国节点 的匹配节点' }))

    const dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()
    expect(within(dialog).getByText('组匹配：🇺🇸 美国节点')).toBeInTheDocument()
    expect(within(dialog).getByText('匹配节点数')).toBeInTheDocument()
    expect(within(dialog).getByText('匹配节点（2）')).toBeInTheDocument()
    expect((await within(dialog).findAllByText('[AirportA] 🇺🇸 美国 01')).length).toBeGreaterThan(0)
    expect(within(dialog).getByText('[AirportA] 🇺🇸 美国 02')).toBeInTheDocument()

    await waitFor(() => {
      const call = requests.find(
        (request) => request.method === 'POST' && request.url === '/api/routings/acl4ssr/test-group',
      )
      expect(JSON.parse(call?.body ?? '{}')).toEqual({ profile_id: 'router', group: '🇺🇸 美国节点' })
    })

    expect(within(dialog).getByRole('button', { name: '关 闭' })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: '关 闭' }))
  })

  it('没有 Profile 时给出明确空态并禁用匹配入口', async () => {
    installApiMock([
      { match: '/api/routings/acl4ssr', body: routing },
      { match: '/api/profiles', body: [] },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])
    renderEditor()

    expect(await screen.findByText('还没有 Profile，无法预演组匹配')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /去创建 Profile/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '查看 🇺🇸 美国节点 的匹配节点' })).toBeDisabled()
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  })

  it('组匹配失败时在 Modal 中展示真实错误', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings/acl4ssr', body: routing },
      { match: '/api/profiles', body: profiles },
      { match: '/api/rulesets/pending', body: { items: [] } },
      {
        match: '/api/routings/acl4ssr/test-group',
        method: 'POST',
        status: 422,
        body: { error: { code: 'GROUP_TEST_FAILED', message: '节点池解析失败' } },
      },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: 'ACL4SSR DIY' })
    await user.click(screen.getByRole('combobox'))
    await user.click(await screen.findByText('AirportA 路由器'))
    await user.click(screen.getByRole('button', { name: '查看 🇺🇸 美国节点 的匹配节点' }))

    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText(/节点池解析失败/)).toBeInTheDocument()
  })

  it('规则集 Tab 展示目标组、类型与 Siliconeer URL，并说明内联展开', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings/acl4ssr', body: routing },
      { match: '/api/profiles', body: profiles },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: 'ACL4SSR DIY' })
    await user.click(screen.getByRole('tab', { name: '规则集' }))

    expect(
      await screen.findByText('规则集在生成最终配置时展开为内联 rules'),
    ).toBeInTheDocument()
    expect(screen.getByText(/不生成 rule-providers/)).toBeInTheDocument()
    expect(await screen.findByText(/Siliconeer\.list/)).toBeInTheDocument()
    expect(screen.getByText('URL 规则集')).toBeInTheDocument()
    expect(screen.getByText('GEOSITE')).toBeInTheDocument()
    expect(screen.getAllByText('🚀 SubProxy').length).toBeGreaterThan(0)
    expect(await screen.findByText('没有待确认的规则集')).toBeInTheDocument()
  })

  it('规则 Tab 展示序号/类型/目标并说明 MATCH 唯一最后', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings/acl4ssr', body: routing },
      { match: '/api/profiles', body: profiles },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: 'ACL4SSR DIY' })
    await user.click(screen.getByRole('tab', { name: '规则' }))

    expect(
      await screen.findByText('显式规则按顺序输出，MATCH 唯一且最后'),
    ).toBeInTheDocument()
    expect(await screen.findByText('DOMAIN-SUFFIX,siliconeer.tech,🚀 SubProxy')).toBeInTheDocument()
    expect(screen.getAllByText('MATCH').length).toBeGreaterThan(0)
    expect(screen.getByText('enable_rules')).toBeInTheDocument()
    expect(screen.getByText('覆盖 base 规则')).toBeInTheDocument()
  })
})

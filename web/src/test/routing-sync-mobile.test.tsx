import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import type { ImportPreview, Routing } from '../api/types'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

vi.mock('../hooks/useIsMobile', () => ({
  useIsMobile: () => true,
}))

vi.mock('../components/CodeEditor', () => ({
  CodeEditor: ({ value }: { value: string }) => <pre data-testid="code-editor">{value}</pre>,
}))

import { RoutingEditorPage } from '../pages/RoutingEditorPage'

const routing: Routing = {
  id: 'rt-sync',
  name: '同步路由',
  model: 'version: 1\ngroups:\n  - name: OldGroup\n',
  counts: { groups: 2, rulesets: 1, rules: 2 },
  refreshable: true,
  import_source: {
    refreshable: true,
    // 原始响应即使带账号/查询参数，窄屏也只展示安全路径与 ?<redacted>。
    entry:
      'https://ini-user:ini-pass@raw.githubusercontent.com/o/r/main/main.ini?token=entry-secret#entry-frag',
    urls: ['https://raw.githubusercontent.com/o/r/main/overrides/extra.ini'],
    layers: [],
  },
  groups: [{ name: 'OldGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] }],
  rulesets: [],
  rules: ['MATCH,OldGroup'],
  compile_options: { enable_rules: true, overwrite_base_rules: true },
}

const changedPreview: ImportPreview = {
  import_id: 'imp-mobile',
  routing: {
    model: 'version: 1\ngroups:\n  - name: NewGroup\n',
    counts: { groups: 3, rulesets: 0, rules: 1 },
    groups: [{ name: 'NewGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] }],
    rulesets: [],
    rules: [{ rule: 'MATCH,NewGroup', type: 'MATCH' }],
  },
  tree: {
    ref: 'https://raw.githubusercontent.com/o/r/main/main.ini',
    kind: 'entry',
    source: 'url',
    hash: 'abc',
    items: 4,
    children: [
      {
        ref: 'https://raw.githubusercontent.com/o/r/main/child.ini',
        kind: 'document',
        source: 'url',
        hash: 'doc',
        items: 2,
      },
      {
        ref: 'https://raw.githubusercontent.com/o/r/main/layers/base.ini',
        kind: 'layer',
        source: 'url',
        hash: 'layer',
        items: 1,
      },
      {
        ref: 'https://raw.githubusercontent.com/o/r/main/fragments/groups.txt',
        kind: 'fragment',
        source: 'url',
        hash: 'fragment',
        items: 2,
      },
    ],
  },
  report: {
    tree: {
      ref: 'https://raw.githubusercontent.com/o/r/main/main.ini',
      kind: 'entry',
      source: 'url',
      hash: 'abc',
      items: 4,
    },
    groups: 3,
    rulesets: 0,
    rules: 1,
    unsupported: [],
    diagnostics: [],
  },
  diff: {
    target_routing_id: 'rt-sync',
    changed: true,
    summary: {
      groups: { added: 1, removed: 1, modified: 0, reordered: false },
      rulesets: { added: 0, removed: 0, modified: 0, reordered: false },
      rules: { added: 1, removed: 1, modified: 0, reordered: false },
      compile_options: { added: 0, removed: 0, modified: 0, reordered: false },
      node_ops: { added: 0, removed: 0, modified: 0, reordered: false },
      total: { added: 2, removed: 2, modified: 0, reordered: false },
    },
    changes: [
      { kind: 'groups', op: 'add', name: 'NewGroup' },
      { kind: 'groups', op: 'remove', name: 'OldGroup' },
      { kind: 'rules', op: 'add', name: 'DOMAIN,new.example.test,NewGroup' },
    ],
  },
  diagnostics: [],
}

const defaultSettings = {
  public_base_url: 'https://sub.example.com',
  github_mirror_prefix: '',
  github_mirror_targets: [],
}

const unchangedPreview: ImportPreview = {
  ...changedPreview,
  import_id: 'imp-mobile-same',
  diff: {
    target_routing_id: 'rt-sync',
    changed: false,
    summary: {
      groups: { added: 0, removed: 0, modified: 0, reordered: false },
      rulesets: { added: 0, removed: 0, modified: 0, reordered: false },
      rules: { added: 0, removed: 0, modified: 0, reordered: false },
      compile_options: { added: 0, removed: 0, modified: 0, reordered: false },
      node_ops: { added: 0, removed: 0, modified: 0, reordered: false },
      total: { added: 0, removed: 0, modified: 0, reordered: false },
    },
    changes: [],
  },
  diagnostics: [],
}

describe('窄屏 Routing 同步 INI', () => {
  it('居中 Modal 展示差异摘要并隐藏完整 diff 表，仍可确认整体替换', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings/rt-sync', body: routing },
      { match: '/api/profiles', body: [] },
      { match: '/api/rulesets/pending', body: { items: [] } },
      { match: '/api/settings', body: defaultSettings },
      { match: '/api/routings/rt-sync/refresh', method: 'POST', body: changedPreview },
      { match: '/api/routings', method: 'POST', body: { ...routing, model: changedPreview.routing?.model } },
    ])
    renderRoute(<RoutingEditorPage />, { path: '/routing/:id', route: '/routing/rt-sync' })

    await screen.findByRole('heading', { name: '同步路由' })
    expect(screen.getByText('此路由可从保存的 INI URL 来源同步')).toBeInTheDocument()
    const syncButton = screen.getByRole('button', { name: /同步 INI/ })
    expect(syncButton).toBeEnabled()
    await user.click(syncButton)

    const dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()
    // 窄屏仍显示来源完整路径、层数量与脱敏说明，但隐藏导入树明细与统计。
    expect(within(dialog).getByText('来源入口')).toBeInTheDocument()
    expect(
      within(dialog).getByText('https://raw.githubusercontent.com/o/r/main/main.ini?<redacted>'),
    ).toBeInTheDocument()
    expect(within(dialog).getByText('URL 层数量')).toBeInTheDocument()
    expect(within(dialog).getByText('1 层')).toBeInTheDocument()
    expect(within(dialog).getByText('URL 层')).toBeInTheDocument()
    expect(
      within(dialog).getByText('https://raw.githubusercontent.com/o/r/main/overrides/extra.ini'),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText('同步来源取自 INI 导入时提交的 URL/层；要更换来源请重新用 INI URL 导入。'),
    ).toBeInTheDocument()
    expect(within(dialog).getByText('URL 的账号/查询参数已隐藏。')).toBeInTheDocument()
    expect(
      within(dialog).getByText(
        '点击同步 INI 会从该来源重新遍历导入树并展示 diff；Profile 刷新/订阅不会自动回拉 INI。',
      ),
    ).toBeInTheDocument()
    for (const secret of ['ini-user', 'ini-pass', 'entry-secret', 'entry-frag', '?token=']) {
      expect(within(dialog).queryByText(secret, { exact: false })).not.toBeInTheDocument()
    }
    expect(await within(dialog).findByText('窄屏不展示完整差异表', { exact: false })).toBeInTheDocument()
    expect(within(dialog).getByText(/差异摘要：新增 2，删除 2/)).toBeInTheDocument()
    expect(within(dialog).getByText(/本次重新遍历 4 个导入节点（入口 1、层 1、片段 1、文档 1）/)).toBeInTheDocument()
    expect(within(dialog).getByText(/手工修改（含未保存编辑）都会被上游解析结果替换/)).toBeInTheDocument()
    // 完整 diff 表在窄屏隐藏。
    expect(within(dialog).queryByText('DOMAIN,new.example.test,NewGroup')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('变更前')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('变更后')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('本次重新遍历的导入树')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('节点总数 4')).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/查看导入层级/)).not.toBeInTheDocument()
    expect(within(dialog).getByText('替换后不会自动刷新 Profile 当前配置')).toBeInTheDocument()

    await user.click(within(dialog).getByRole('button', { name: '确认整体替换' }))
    await waitFor(() => {
      const commit = requests.find(
        (request) => request.method === 'POST' && request.url === '/api/routings',
      )
      expect(JSON.parse(commit?.body ?? '{}')).toEqual({
        import_id: 'imp-mobile',
        routing_id: 'rt-sync',
      })
    })
    expect(await screen.findByText('已从 INI 来源同步并整体替换 routing')).toBeInTheDocument()
  })

  it('无变化时窄屏明确显示遍历节点数，仍隐藏导入树明细且不提供替换', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings/rt-sync', body: routing },
      { match: '/api/profiles', body: [] },
      { match: '/api/rulesets/pending', body: { items: [] } },
      { match: '/api/settings', body: defaultSettings },
      { match: '/api/routings/rt-sync/refresh', method: 'POST', body: unchangedPreview },
    ])
    renderRoute(<RoutingEditorPage />, { path: '/routing/:id', route: '/routing/rt-sync' })

    await screen.findByRole('heading', { name: '同步路由' })
    await user.click(screen.getByRole('button', { name: /同步 INI/ }))
    const dialog = await screen.findByRole('dialog')

    expect(
      await within(dialog).findByText('已重新遍历 4 个导入节点，上游内容与当前 routing 一致'),
    ).toBeInTheDocument()
    expect(within(dialog).getByText(/无需替换；当前 routing 保持不变/)).toBeInTheDocument()
    expect(within(dialog).queryByText('本次重新遍历的导入树')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('节点总数 4')).not.toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: '确认整体替换' })).not.toBeInTheDocument()
    expect(requests.some((request) => request.method === 'POST' && request.url === '/api/routings')).toBe(false)
  })
})

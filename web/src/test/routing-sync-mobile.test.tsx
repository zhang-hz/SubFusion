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
    entry: 'raw.githubusercontent.com',
    urls: [],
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
  tree: { ref: 'https://raw.githubusercontent.com/o/r/main/main.ini', kind: 'entry', source: 'url', hash: 'abc', items: 2 },
  report: {
    tree: { ref: 'https://raw.githubusercontent.com/o/r/main/main.ini', kind: 'entry', source: 'url', hash: 'abc', items: 2 },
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

describe('窄屏 Routing 同步 INI', () => {
  it('居中 Modal 展示差异摘要并隐藏完整 diff 表，仍可确认整体替换', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings/rt-sync', body: routing },
      { match: '/api/profiles', body: [] },
      { match: '/api/rulesets/pending', body: { items: [] } },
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
    expect(await within(dialog).findByText('窄屏不展示完整差异表', { exact: false })).toBeInTheDocument()
    expect(within(dialog).getByText(/差异摘要：新增 2，删除 2/)).toBeInTheDocument()
    expect(within(dialog).getByText(/手工修改（含未保存编辑）都会被上游解析结果替换/)).toBeInTheDocument()
    // 完整 diff 表在窄屏隐藏。
    expect(within(dialog).queryByText('DOMAIN,new.example.test,NewGroup')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('变更前')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('变更后')).not.toBeInTheDocument()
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
})

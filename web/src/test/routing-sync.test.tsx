import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import type { ImportPreview, Routing } from '../api/types'
import { appRoutes } from '../router'
import { installApiMock } from './apiMock'
import { renderApp, renderRoute } from './render'

vi.mock('../components/CodeEditor', () => ({
  CodeEditor: ({ value }: { value: string }) => <pre data-testid="code-editor">{value}</pre>,
}))

import { RoutingEditorPage } from '../pages/RoutingEditorPage'

const session = {
  authenticated: true,
  csrf_token: 'csrf-test',
  expires_at: '2099-01-01T00:00:00Z',
}

const profiles = [
  {
    id: 'router',
    name: 'Router',
    enabled: true,
    source_count: 1,
    routing_id: 'rt-sync',
  },
]

const sourceSummary = {
  refreshable: true,
  entry: 'raw.githubusercontent.com',
  urls: ['gist.githubusercontent.com'],
  layers: [],
}

const baseRouting: Routing = {
  id: 'rt-sync',
  name: '同步路由',
  model: 'version: 1\ngroups:\n  - name: OldGroup\n',
  counts: { groups: 2, rulesets: 1, rules: 2 },
  refreshable: true,
  import_source: sourceSummary,
  groups: [
    { name: '🚀 节点选择', type: 'select', members: [{ kind: 'all', value: 'true' }] },
    { name: 'OldGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] },
  ],
  rulesets: [
    { group: '🚀 节点选择', kind: 'url', url: 'https://cfg.example.test/rules.list', format: 'auto' },
  ],
  rules: ['DOMAIN,old.example.test,🚀 节点选择', 'MATCH,🚀 节点选择'],
  compile_options: { enable_rules: true, overwrite_base_rules: true },
}

const updatedModel = 'version: 1\ngroups:\n  - name: NewGroup\nrules:\n  - "MATCH,🚀 节点选择"\n'

const changedPreview: ImportPreview = {
  import_id: 'imp-sync',
  routing: {
    model: updatedModel,
    counts: { groups: 4, rulesets: 1, rules: 1 },
    groups: [
      { name: '🚀 节点选择', type: 'select', members: [{ kind: 'all', value: 'true' }] },
      { name: 'NewGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] },
    ],
    rulesets: [
      { group: '🚀 节点选择', kind: 'url', url: 'https://cfg.example.test/rules.list', format: 'auto', items: 0 },
    ],
    rules: [{ rule: 'MATCH,🚀 节点选择', type: 'MATCH' }],
  },
  tree: { ref: 'https://raw.githubusercontent.com/o/r/main/main.ini', kind: 'entry', source: 'url', hash: 'abc', items: 4 },
  report: {
    tree: { ref: 'https://raw.githubusercontent.com/o/r/main/main.ini', kind: 'entry', source: 'url', hash: 'abc', items: 4 },
    groups: 4,
    rulesets: 1,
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
      { kind: 'rules', op: 'add', name: 'MATCH,🚀 节点选择' },
    ],
  },
  diagnostics: [
    {
      severity: 'warning',
      code: 'INI015',
      scope: 'routing',
      message: 'historical group typo ".[]DIRECT" normalized to "[]DIRECT"',
      location: { url: 'https://raw.githubusercontent.com/o/r/main/main.ini', line: 3 },
    },
  ],
}

const replacedRouting: Routing = {
  ...baseRouting,
  model: updatedModel,
  counts: { groups: 4, rulesets: 1, rules: 1 },
  groups: [
    { name: '🚀 节点选择', type: 'select', members: [{ kind: 'all', value: 'true' }] },
    { name: 'NewGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] },
  ],
  rules: ['MATCH,🚀 节点选择'],
}

function renderEditor() {
  return renderRoute(<RoutingEditorPage />, { path: '/routing/:id', route: '/routing/rt-sync' })
}

function editorMocks(extra: Parameters<typeof installApiMock>[0] = []) {
  return installApiMock([
    { match: '/api/routings/rt-sync', body: baseRouting },
    { match: '/api/profiles', body: profiles },
    { match: '/api/rulesets/pending', body: { items: [] } },
    ...extra,
  ])
}

describe('Routing 同步 INI 来源', () => {
  it('可同步路由点击后展示 loading、diff 与手工修改警告，确认后整体替换并更新详情', async () => {
    const user = userEvent.setup()
    // 模拟有状态后端：替换成功后详情 GET 返回新模型。
    let currentDetail: Routing = baseRouting
    const { requests } = installApiMock([
      { match: '/api/routings/rt-sync', body: () => currentDetail },
      { match: '/api/profiles', body: profiles },
      { match: '/api/rulesets/pending', body: { items: [] } },
      { match: '/api/routings/rt-sync/refresh', method: 'POST', body: changedPreview, delayMs: 200 },
      {
        match: '/api/routings',
        method: 'POST',
        body: () => {
          currentDetail = replacedRouting
          return replacedRouting
        },
      },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: '同步路由' })
    expect(screen.getByText('此路由可从保存的 INI URL 来源同步')).toBeInTheDocument()
    expect(screen.getByText(/入口 raw\.githubusercontent\.com；URL 层 gist\.githubusercontent\.com/)).toBeInTheDocument()
    const syncButton = screen.getByRole('button', { name: /同步 INI/ })
    expect(syncButton).toBeEnabled()

    await user.click(syncButton)
    const dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()
    expect(within(dialog).getByText('同步 INI 来源')).toBeInTheDocument()
    expect(await within(dialog).findByText('正在从保存的 INI 来源拉取并解析')).toBeInTheDocument()

    expect(await within(dialog).findByText('重新导入会整体替换现有 routing')).toBeInTheDocument()
    expect(within(dialog).getByText(/所有手工修改都会被导入结果替换/)).toBeInTheDocument()
    expect(within(dialog).getByText('替换后不会自动刷新 Profile 当前配置')).toBeInTheDocument()
    expect(within(dialog).getByText('NewGroup')).toBeInTheDocument()
    expect(within(dialog).getByText('OldGroup')).toBeInTheDocument()
    expect(within(dialog).getByText('INI015')).toBeInTheDocument()
    // 同步只生成预览：确认前不写 routing。
    expect(requests.some((request) => request.method === 'POST' && request.url === '/api/routings')).toBe(false)
    expect(
      requests.some(
        (request) => request.method === 'POST' && request.url === '/api/routings/rt-sync/refresh',
      ),
    ).toBe(true)

    await user.click(within(dialog).getByRole('button', { name: '确认整体替换' }))

    await waitFor(() => {
      const commit = requests.find(
        (request) => request.method === 'POST' && request.url === '/api/routings',
      )
      expect(JSON.parse(commit?.body ?? '{}')).toEqual({
        import_id: 'imp-sync',
        routing_id: 'rt-sync',
      })
    })
    expect(await screen.findByText('已从 INI 来源同步并整体替换 routing')).toBeInTheDocument()
    // 详情缓存已更新：头部计数切到替换后的模型。
    expect(await screen.findByText('组 4')).toBeInTheDocument()
  })

  it('上游内容无变化时显示“已是最新”，不提供整体替换', async () => {
    const user = userEvent.setup()
    const unchanged: ImportPreview = {
      import_id: 'imp-same',
      routing: changedPreview.routing,
      tree: changedPreview.tree,
      report: changedPreview.report,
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
      diagnostics: changedPreview.diagnostics,
    }
    const { requests } = editorMocks([
      { match: '/api/routings/rt-sync/refresh', method: 'POST', body: unchanged },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: '同步路由' })
    await user.click(screen.getByRole('button', { name: /同步 INI/ }))
    const dialog = await screen.findByRole('dialog')

    expect(await within(dialog).findByText('已是最新')).toBeInTheDocument()
    expect(within(dialog).getByText(/无需替换；当前 routing 保持不变/)).toBeInTheDocument()
    // 无变化时仍展示兼容告警（.[]DIRECT → INI015）。
    expect(within(dialog).getByText('INI015')).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: '确认整体替换' })).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: '关 闭' }))
    expect(requests.some((request) => request.method === 'POST' && request.url === '/api/routings')).toBe(false)
  })

  it('上游/解析失败时展示真实诊断且不产生替换', async () => {
    const user = userEvent.setup()
    const failedPreview: ImportPreview = {
      import_id: null,
      diagnostics: [
        {
          severity: 'error',
          code: 'INI009',
          scope: 'routing',
          message:
            'fetch http://raw.githubusercontent.com/o/r/main/main.ini: fetch import URL: unexpected status 500 Internal Server Error',
          hint: 'check the import URL; private network targets require allow_private_sources',
        },
      ],
    }
    const { requests } = editorMocks([
      { match: '/api/routings/rt-sync/refresh', method: 'POST', body: failedPreview },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: '同步路由' })
    await user.click(screen.getByRole('button', { name: /同步 INI/ }))
    const dialog = await screen.findByRole('dialog')

    expect(await within(dialog).findByText('同步失败：未生成可提交的 routing')).toBeInTheDocument()
    expect(within(dialog).getByText('INI009')).toBeInTheDocument()
    expect(within(dialog).getByText(/unexpected status 500 Internal Server Error/)).toBeInTheDocument()
    expect(within(dialog).getByText(/private network targets require allow_private_sources/)).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: '确认整体替换' })).not.toBeInTheDocument()
    expect(requests.some((request) => request.method === 'POST' && request.url === '/api/routings')).toBe(false)
  })

  it('刷新请求返回错误 envelope 时展示真实错误并可重试', async () => {
    const user = userEvent.setup()
    const { requests } = editorMocks([
      {
        match: '/api/routings/rt-sync/refresh',
        method: 'POST',
        status: 409,
        body: {
          error: {
            code: 'ROUTING_NOT_REFRESHABLE',
            message: 'routing cannot be refreshed: saved import entry is not a URL; only URL imports can be refreshed',
          },
        },
      },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: '同步路由' })
    await user.click(screen.getByRole('button', { name: /同步 INI/ }))
    const dialog = await screen.findByRole('dialog')

    expect(await within(dialog).findByText('同步失败')).toBeInTheDocument()
    expect(within(dialog).getByText(/ROUTING_NOT_REFRESHABLE/)).toBeInTheDocument()
    expect(within(dialog).getByText(/saved import entry is not a URL/)).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: '确认整体替换' })).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: /重\s*试/ }))
    await waitFor(() => {
      expect(
        requests.filter(
          (request) => request.method === 'POST' && request.url === '/api/routings/rt-sync/refresh',
        ),
      ).toHaveLength(2)
    })
  })

  it('确认替换失败时保留弹窗并展示真实错误，当前 routing 不变', async () => {
    const user = userEvent.setup()
    const { requests } = editorMocks([
      { match: '/api/routings/rt-sync/refresh', method: 'POST', body: changedPreview },
      {
        match: '/api/routings',
        method: 'POST',
        status: 500,
        body: { error: { code: 'INTERNAL', message: '替代失败：存储不可用' } },
      },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: '同步路由' })
    await user.click(screen.getByRole('button', { name: /同步 INI/ }))
    const dialog = await screen.findByRole('dialog')
    await within(dialog).findByText('重新导入会整体替换现有 routing')
    await user.click(within(dialog).getByRole('button', { name: '确认整体替换' }))

    expect(await within(dialog).findByText('确认替换失败，当前 routing 未修改')).toBeInTheDocument()
    expect(within(dialog).getByText(/替代失败：存储不可用/)).toBeInTheDocument()
    expect(within(dialog).getByText(/请关闭弹窗后重新点击“同步 INI”再试/)).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: '确认整体替换' })).not.toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    // 未刷新详情：头部计数仍是旧模型。
    expect(screen.getByText('组 2')).toBeInTheDocument()
    expect(screen.queryByText('组 4')).not.toBeInTheDocument()
    expect(
      requests.filter((request) => request.method === 'POST' && request.url === '/api/routings'),
    ).toHaveLength(1)
  })

  it('原生路由与不可刷新的快照都禁用同步入口并显示原因', async () => {
    installApiMock([
      {
        match: '/api/routings/rt-sync',
        body: { ...baseRouting, refreshable: false, import_source: undefined },
      },
      { match: '/api/profiles', body: profiles },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])
    const { unmount } = renderEditor()

    await screen.findByRole('heading', { name: '同步路由' })
    expect(screen.getByRole('button', { name: /同步 INI/ })).toBeDisabled()
    expect(screen.getByText('原生 routing，没有 INI 同步来源')).toBeInTheDocument()
    expect(screen.getByText(/不是从 INI 导入的，没有保存的可拉取来源/)).toBeInTheDocument()
    unmount()

    const snapshotReason =
      'import includes uploaded files (2); only a URL entry with URL layers can be refreshed'
    installApiMock([
      {
        match: '/api/routings/rt-sync',
        body: {
          ...baseRouting,
          refreshable: false,
          import_source: {
            refreshable: false,
            entry: 'main.ini',
            urls: [],
            layers: ['base.ini'],
            reason: snapshotReason,
          },
        },
      },
      { match: '/api/profiles', body: profiles },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])
    renderEditor()

    await screen.findByRole('heading', { name: '同步路由' })
    expect(screen.getByRole('button', { name: /同步 INI/ })).toBeDisabled()
    expect(screen.getByText('此路由不可同步 INI')).toBeInTheDocument()
    expect(screen.getByText((content) => content.includes(snapshotReason))).toBeInTheDocument()
  })

  it('列表的同步入口仅对可同步路由可用，并自动打开编辑器中的同步预览', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/auth/me', body: session },
      { match: '/api/profiles', body: profiles },
      { match: '/api/rulesets/pending', body: { items: [] } },
      {
        match: '/api/routings',
        body: [
          { id: 'rt-sync', name: '同步路由', counts: { groups: 2, rulesets: 1, rules: 2 }, refreshable: true },
          { id: 'rt-native', name: '原生路由', counts: { groups: 1, rulesets: 0, rules: 1 }, refreshable: false },
        ],
      },
      { match: '/api/routings/rt-sync', body: baseRouting },
      { match: '/api/routings/rt-sync/refresh', method: 'POST', body: changedPreview },
    ])
    const { router } = renderApp(appRoutes, { route: '/routing' })

    await screen.findByRole('heading', { name: '路由' })
    expect(await screen.findByText('可同步')).toBeInTheDocument()
    expect(screen.getByText('不可同步')).toBeInTheDocument()
    const syncRow = screen.getByText('同步路由').closest('tr')
    const nativeRow = screen.getByText('原生路由').closest('tr')
    expect(syncRow).not.toBeNull()
    expect(nativeRow).not.toBeNull()
    const syncButton = within(syncRow as HTMLElement).getByRole('button', { name: /同步 INI/ })
    expect(syncButton).toBeEnabled()
    expect(within(nativeRow as HTMLElement).getByRole('button', { name: /同步 INI/ })).toBeDisabled()

    await user.click(syncButton)

    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText('重新导入会整体替换现有 routing')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/routing/rt-sync')
    expect(router.state.location.search).toBe('?sync=1')
    expect(
      requests.some(
        (request) => request.method === 'POST' && request.url === '/api/routings/rt-sync/refresh',
      ),
    ).toBe(true)

    await user.click(within(dialog).getByRole('button', { name: /取\s*消/ }))
    await waitFor(() => {
      expect(router.state.location.search).toBe('')
    })
  })
})

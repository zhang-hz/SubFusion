import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import type { ImportPreview } from '../api/types'
import { installApiMock } from './apiMock'
import { renderApp } from './render'

vi.mock('../components/CodeEditor', () => ({
  CodeEditor: ({ value }: { value: string }) => <pre data-testid="code-editor">{value}</pre>,
}))

import { RoutingImportPage } from '../pages/RoutingImportPage'

const routingSummary = {
  id: 'rt-old',
  name: '旧路由',
  counts: { groups: 2, rulesets: 1, rules: 3 },
}

const importTree = {
  ref: 'https://raw.example.test/main.ini',
  kind: 'entry' as const,
  source: 'url' as const,
  hash: '1d40561edbaca3d15515fd885a40122987e9e9afd3576371b9000f4768e11497',
  items: 106,
}

const importDiagnostics = [
  {
    severity: 'warning' as const,
    code: 'INI013',
    scope: 'routing',
    message: 'unsupported key "clash_use_new_field_name" in [node_pref]',
    location: { line: 2, section: 'node_pref' },
  },
]

const newPreview: ImportPreview = {
  import_id: 'imp-1',
  routing: {
    model: 'version: 1\ngroups: []\n',
    counts: { groups: 2, rulesets: 1, rules: 1 },
    groups: [
      {
        name: '🚀 SubProxy',
        type: 'select',
        members: [{ kind: 'all', value: 'true' }],
      },
      {
        name: '🎯 Direct',
        type: 'select',
        members: [{ kind: 'ref', value: 'DIRECT' }],
      },
    ],
    rulesets: [
      {
        group: '🚀 SubProxy',
        kind: 'url',
        url: 'https://raw.example.test/Siliconeer.list',
        format: 'auto',
        items: 0,
      },
    ],
    rules: [{ rule: 'MATCH,🚀 SubProxy', type: 'MATCH' }],
  },
  tree: importTree,
  report: {
    tree: importTree,
    groups: 2,
    rulesets: 1,
    rules: 1,
    unsupported: importDiagnostics,
    diagnostics: importDiagnostics,
  },
  diagnostics: importDiagnostics,
}

const replacePreview: ImportPreview = {
  ...newPreview,
  diff: {
    target_routing_id: 'rt-old',
    changed: true,
    summary: {
      groups: { added: 0, removed: 1, modified: 0, reordered: false },
      rulesets: { added: 0, removed: 0, modified: 1, reordered: false },
      rules: { added: 1, removed: 1, modified: 0, reordered: false },
      compile_options: { added: 0, removed: 0, modified: 0, reordered: false },
      node_ops: { added: 0, removed: 0, modified: 0, reordered: false },
      total: { added: 1, removed: 2, modified: 1, reordered: false },
    },
    changes: [
      { kind: 'groups', op: 'remove', name: '旧组' },
      {
        kind: 'rulesets',
        op: 'modify',
        name: 'Proxy -> https://example.test/a.list',
        before: '{"format":"auto"}',
        after: '{"format":"classical"}',
      },
      { kind: 'rules', op: 'add', name: 'DOMAIN,new.example.test,Proxy' },
    ],
  },
}

const replacedRouting = {
  id: 'rt-old',
  name: '旧路由',
  model: 'version: 1\n',
  counts: { groups: 2, rulesets: 1, rules: 3 },
}

// importRouteTree 把向导挂到完整路由表，提交成功后导航到编辑器占位页。
function importRouteTree() {
  return [
    { path: '/routing/import', element: <RoutingImportPage /> },
    { path: '/routing/:id', element: <div>路由编辑器</div> },
    { path: '/profiles', element: <div>Profiles 页面</div> },
  ]
}

// submitNewRouting 走完新建导入流程并把名称填好。
async function submitNewRouting(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: '解析并预览' }))
  await screen.findByText('INI 解析成功')
  await user.click(screen.getByRole('button', { name: '下一步' }))
  await user.click(screen.getByRole('button', { name: '下一步' }))
  await user.type(screen.getByLabelText('路由名称'), '新路由')
  await user.click(screen.getByRole('button', { name: '确认提交并创建' }))
}

// openReplaceConfirmation 走完重新导入流程直到打开整体替换确认框。
async function openReplaceConfirmation(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByLabelText('目标 routing'))
  await user.click(await screen.findByText('旧路由（rt-old）'))
  await user.click(screen.getByRole('button', { name: '解析并预览' }))
  await screen.findByText('INI 解析成功')
  await user.click(screen.getByRole('button', { name: '下一步' }))
  await user.click(screen.getByRole('button', { name: '下一步' }))
  await user.click(screen.getByRole('button', { name: '确认整体替换' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('整体替换会丢失手工修改')).toBeInTheDocument()
  return dialog
}

describe('INI 导入向导', () => {
  it('新建模式仍可直接提交创建路由', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings', body: [] },
      { match: '/api/routings/import/preview', method: 'POST', body: newPreview },
      {
        match: '/api/routings',
        method: 'POST',
        body: { id: 'rt-new', name: '新路由', model: 'version: 1\n', counts: { groups: 1 } },
      },
    ])
    const { router } = renderApp(importRouteTree(), { route: '/routing/import' })

    await submitNewRouting(user)

    await waitFor(() => {
      expect(
        requests.some((request) => request.method === 'POST' && request.url === '/api/routings'),
      ).toBe(true)
    })
    const previewRequest = requests.find((request) => request.url === '/api/routings/import/preview')
    expect(JSON.parse(previewRequest?.body ?? '{}')).not.toHaveProperty('target_routing_id')
    const commitRequest = requests.find(
      (request) => request.method === 'POST' && request.url === '/api/routings',
    )
    expect(JSON.parse(commitRequest?.body ?? '{}')).toMatchObject({
      import_id: 'imp-1',
      name: '新路由',
    })
    expect(JSON.parse(commitRequest?.body ?? '{}')).not.toHaveProperty('routing_id')
    expect(await screen.findByText('路由编辑器')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/routing/rt-new')
  })

  it('解析结果以导入树、计数与诊断结构化展示，不展示原始 JSON', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings', body: [] },
      { match: '/api/routings/import/preview', method: 'POST', body: newPreview },
    ])
    renderApp(importRouteTree(), { route: '/routing/import' })

    await user.click(screen.getByRole('button', { name: '解析并预览' }))
    await screen.findByText('INI 解析成功')

    expect(screen.getByText('导入树')).toBeInTheDocument()
    expect(screen.getAllByText(importTree.ref).length).toBeGreaterThan(0)
    expect(screen.getByText('策略组')).toBeInTheDocument()
    expect(screen.getByText('规则集')).toBeInTheDocument()
    expect(screen.getByText('显式规则')).toBeInTheDocument()
    expect(screen.getByText('1 项 INI 语法未被支持，已忽略')).toBeInTheDocument()
    expect(screen.getByText('INI013')).toBeInTheDocument()
    // 解析结果不再把 tree/report 原始 JSON 丢给 CodeMirror。
    expect(screen.queryByTestId('code-editor')).not.toBeInTheDocument()
    expect(screen.queryByText(/"tree":/)).not.toBeInTheDocument()
  })

  it('配置预览展示组、规则集与规则，并说明规则集在最终配置中展开', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings', body: [] },
      { match: '/api/routings/import/preview', method: 'POST', body: newPreview },
    ])
    renderApp(importRouteTree(), { route: '/routing/import' })

    await user.click(screen.getByRole('button', { name: '解析并预览' }))
    await screen.findByText('INI 解析成功')
    await user.click(screen.getByRole('button', { name: '下一步' }))

    expect(
      await screen.findByText('规则集在最终配置生成时展开为内联 rules'),
    ).toBeInTheDocument()
    expect(screen.getByText(/最终 rules 请以 Profile 预览结果为准/)).toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: '策略组（2）' }))
    expect(await screen.findByText('🚀 SubProxy')).toBeInTheDocument()
    expect(screen.getByText('全部节点：true')).toBeInTheDocument()
    expect(screen.getByText('引用：DIRECT')).toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: '规则集（1）' }))
    expect(await screen.findByText('https://raw.example.test/Siliconeer.list')).toBeInTheDocument()
    expect(screen.getByText('URL 规则集')).toBeInTheDocument()
    expect(screen.getByText('自动识别')).toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: '显式规则（1）' }))
    expect(await screen.findByText('MATCH,🚀 SubProxy')).toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: '诊断' }))
    expect(await screen.findByText(/unsupported key/)).toBeInTheDocument()
  })

  it('提交成功后提供去 Profiles 预览最终配置的下一步入口', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings', body: [] },
      { match: '/api/routings/import/preview', method: 'POST', body: newPreview },
      {
        match: '/api/routings',
        method: 'POST',
        body: { id: 'rt-new', name: '新路由', model: 'version: 1\n', counts: { groups: 1 } },
      },
    ])
    const { router } = renderApp(importRouteTree(), { route: '/routing/import' })

    await submitNewRouting(user)
    expect(await screen.findByText('路由编辑器')).toBeInTheDocument()

    const nextStep = await screen.findByRole('button', { name: '去 Profiles 预览最终配置' })
    expect(
      screen.getByText(/刷新预览即可查看规则集展开后的内联 rules/),
    ).toBeInTheDocument()
    expect(screen.getByText(/不生成 rule-providers/)).toBeInTheDocument()
    await user.click(nextStep)
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/profiles')
    })
    expect(await screen.findByText('Profiles 页面')).toBeInTheDocument()
  })

  it('选择现有 routing 后展示 diff，并在整体替换前确认手工修改丢失', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings', body: [routingSummary] },
      { match: '/api/routings/import/preview', method: 'POST', body: replacePreview },
      { match: '/api/routings', method: 'POST', body: replacedRouting },
    ])
    const { router } = renderApp(importRouteTree(), { route: '/routing/import' })

    await user.click(screen.getByLabelText('目标 routing'))
    await user.click(await screen.findByText('旧路由（rt-old）'))
    await user.click(screen.getByRole('button', { name: '解析并预览' }))
    await screen.findByText('INI 解析成功')

    const previewRequest = requests.find((request) => request.url === '/api/routings/import/preview')
    expect(JSON.parse(previewRequest?.body ?? '{}')).toMatchObject({ target_routing_id: 'rt-old' })

    await user.click(screen.getByRole('button', { name: '下一步' }))
    expect(await screen.findByText('重新导入会整体替换现有 routing')).toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: '与现有 routing 的差异' }))
    expect(await screen.findByText('旧组')).toBeInTheDocument()
    expect(screen.getByText('DOMAIN,new.example.test,Proxy')).toBeInTheDocument()
    expect(screen.getByText('删除')).toBeInTheDocument()
    expect(screen.getByText('新增')).toBeInTheDocument()
    expect(screen.getByText('修改')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: '下一步' }))
    await user.click(screen.getByRole('button', { name: '确认整体替换' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('整体替换会丢失手工修改')).toBeInTheDocument()
    expect(within(dialog).getByText('新增 1，删除 2，修改 1')).toBeInTheDocument()

    await user.click(within(dialog).getByRole('button', { name: '确认整体替换' }))

    await waitFor(() => {
      const commitRequest = requests.find(
        (request) => request.method === 'POST' && request.url === '/api/routings',
      )
      expect(JSON.parse(commitRequest?.body ?? '{}')).toMatchObject({
        import_id: 'imp-1',
        routing_id: 'rt-old',
      })
      expect(JSON.parse(commitRequest?.body ?? '{}')).not.toHaveProperty('name')
    })
    expect(await screen.findByText('路由编辑器')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/routing/rt-old')
  })

  it('整体替换失败时展示真实错误且不跳转', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings', body: [routingSummary] },
      { match: '/api/routings/import/preview', method: 'POST', body: replacePreview },
      {
        match: '/api/routings',
        method: 'POST',
        status: 500,
        body: { error: { code: 'INTERNAL', message: '替换失败' } },
      },
    ])
    const { router } = renderApp(importRouteTree(), { route: '/routing/import' })

    const dialog = await openReplaceConfirmation(user)
    await user.click(within(dialog).getByRole('button', { name: '确认整体替换' }))

    expect(await screen.findByText(/提交导入失败：替换失败/)).toBeInTheDocument()
    expect(screen.queryByText('路由编辑器')).not.toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/routing/import')
  })

  it('目标 routing 不存在时展示服务端 404 而不是伪造成功', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings', body: [routingSummary] },
      {
        match: '/api/routings/import/preview',
        method: 'POST',
        status: 404,
        body: { error: { code: 'ROUTING_NOT_FOUND', message: '目标 routing 不存在' } },
      },
    ])
    renderApp(importRouteTree(), { route: '/routing/import' })

    await user.click(screen.getByLabelText('目标 routing'))
    await user.click(await screen.findByText('旧路由（rt-old）'))
    await user.click(screen.getByRole('button', { name: '解析并预览' }))

    expect(await screen.findByText(/目标 routing 不存在/)).toBeInTheDocument()
    expect(screen.queryByText('INI 解析成功')).not.toBeInTheDocument()
  })

  it('只填 URL 时第一个 URL 作为入口，其余作为层且不重复提交', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings', body: [] },
      { match: '/api/routings/import/preview', method: 'POST', body: newPreview },
    ])
    renderApp(importRouteTree(), { route: '/routing/import' })

    const entryURL = 'https://raw.example.test/main.ini'
    const layerURL = 'https://raw.example.test/override.ini'
    const urlInput = screen.getByLabelText('导入 URL')
    // tags 模式在输入框失焦时把当前输入提交为标签。
    await user.click(urlInput)
    await user.type(urlInput, entryURL)
    await user.keyboard('{Tab}')
    await user.click(urlInput)
    await user.type(urlInput, layerURL)
    await user.click(screen.getByRole('button', { name: '解析并预览' }))
    await screen.findByText('INI 解析成功')

    const previewRequest = requests.find((request) => request.url === '/api/routings/import/preview')
    expect(JSON.parse(previewRequest?.body ?? '{}')).toMatchObject({
      entry: entryURL,
      urls: [layerURL],
    })

    await user.click(screen.getByRole('button', { name: '下一步' }))
    await user.click(screen.getByRole('button', { name: '下一步' }))
    // 提交确认页展示实际生效的入口，而不是只显示空表单占位。
    expect(await screen.findByText(entryURL)).toBeInTheDocument()
  })
})

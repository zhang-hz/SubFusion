import { expect, test, type Locator, type Page } from '@playwright/test'

/**
 * 冒烟：用 page.route 提供管理 API 响应，不依赖 Go 后端。
 * 运行前需要 pnpm exec playwright install chromium。
 */
const session = {
  authenticated: true,
  csrf_token: 'e2e-csrf',
  expires_at: '2099-01-01T00:00:00Z',
}

type ApiResult = { status?: number; body: unknown | (() => unknown) }

const defaultApi: Record<string, ApiResult> = {
  '/api/auth/me': { body: session },
  '/api/profiles': { body: [] },
  '/api/sources': { body: [] },
  '/api/routings': { body: [] },
  '/api/rulesets/pending': { body: { items: [] } },
  '/api/settings': { body: { public_base_url: 'https://sub.example.com' } },
}

async function mockApi(page: Page, routes: Record<string, ApiResult>): Promise<void> {
  // 只拦截管理 API：Vite dev server 下的 /src/api/* 模块请求不能被拦截。
  // 路由键可以是 pathname（方法无关），也可以是 "METHOD /path"（同路径多方法）。
  await page.route(
    (url) => url.pathname.startsWith('/api/'),
    async (route) => {
      const request = route.request()
      const url = new URL(request.url())
      const result = routes[`${request.method()} ${url.pathname}`] ?? routes[url.pathname]
      if (!result) {
        await route.fulfill({
          status: 404,
          contentType: 'application/json',
          body: JSON.stringify({
            error: {
              code: 'E2E_NOT_MOCKED',
              message: `未 mock：${request.method()} ${url.pathname}`,
            },
          }),
        })
        return
      }
      const resolvedBody =
        typeof result.body === 'function' ? (result.body as () => unknown)() : result.body
      await route.fulfill({
        status: result.status ?? 200,
        contentType: 'application/json',
        body: JSON.stringify(resolvedBody),
      })
    },
  )
}

async function expectHorizontallyCentered(page: Page, locator: Locator): Promise<void> {
  // Modal 有入场缩放动画；测量前等尺寸稳定，否则读到的是动画中间帧。
  let previousWidth = -1
  await expect
    .poll(
      async () => {
        const current = await locator.boundingBox()
        if (!current) {
          return false
        }
        const width = Math.round(current.width)
        const stable = previousWidth === width
        previousWidth = width
        return stable
      },
      { timeout: 5000, intervals: [100] },
    )
    .toBe(true)
  const box = await locator.boundingBox()
  const viewport = page.viewportSize()
  if (!box || !viewport) {
    throw new Error('无法读取弹窗或视口尺寸')
  }
  expect(Math.abs(box.x + box.width / 2 - viewport.width / 2)).toBeLessThan(24)
}

test('未登录访问管理页时进入登录页', async ({ page }) => {
  await mockApi(page, {
    '/api/auth/me': {
      status: 401,
      body: { error: { code: 'AUTH_REQUIRED', message: '未登录' } },
    },
  })
  await page.goto('/')
  await expect(page).toHaveURL(/\/login$/)
  await expect(page.getByRole('heading', { name: '管理员登录' })).toBeVisible()
})

test('已登录时渲染 AntD 壳、一级导航与源空态', async ({ page }) => {
  await mockApi(page, defaultApi)
  await page.goto('/')
  await expect(page.getByRole('heading', { name: '概览' })).toBeVisible()
  for (const label of [
    '概览',
    '源管理',
    '路由',
    'Profiles',
    'DNS 配置',
    'GeoIP 配置',
    '订阅',
    '设置',
  ]) {
    await expect(page.getByRole('menuitem', { name: new RegExp(label) })).toBeVisible()
  }
  await page.getByRole('menuitem', { name: /源管理/ }).click()
  await expect(page).toHaveURL(/\/sources$/)
  await expect(page.getByText('尚无源，先新建一个源')).toBeVisible()
})

test('后端失败时展示真实错误而不是伪造成功', async ({ page }) => {
  await mockApi(page, {
    '/api/auth/me': { status: 200, body: session },
    '/api/profiles': {
      status: 500,
      body: { error: { code: 'INTERNAL', message: 'Profile 状态读取失败' } },
    },
  })
  await page.goto('/')
  await expect(page.getByText(/Profile 状态读取失败/)).toBeVisible()
})

test('重新导入展示 diff 并在整体替换前确认手工修改丢失', async ({ page }) => {
  await mockApi(page, {
    ...defaultApi,
    '/api/routings': {
      body: [{ id: 'rt-old', name: '旧路由', counts: { groups: 1, rulesets: 0, rules: 2 } }],
    },
    'POST /api/routings/import/preview': {
      body: {
        import_id: 'imp-e2e',
        routing: {
          model: 'version: 1\n',
          counts: { groups: 1, rulesets: 1, rules: 1 },
          groups: [{ name: '新组', type: 'select', members: [{ kind: 'all', value: 'true' }] }],
          rulesets: [
            {
              group: '新组',
              kind: 'url',
              url: 'https://example.test/rules.list',
              format: 'auto',
              items: 0,
            },
          ],
          rules: [{ rule: 'MATCH,新组', type: 'MATCH' }],
        },
        tree: { ref: 'main.ini', kind: 'entry', source: 'file', hash: 'abc123', items: 3 },
        report: { groups: 1, rulesets: 1, rules: 1, unsupported: [], diagnostics: [] },
        diff: {
          target_routing_id: 'rt-old',
          changed: true,
          summary: {
            groups: { added: 1, removed: 0, modified: 0, reordered: false },
            rulesets: { added: 0, removed: 0, modified: 0, reordered: false },
            rules: { added: 1, removed: 0, modified: 0, reordered: false },
            compile_options: { added: 0, removed: 0, modified: 0, reordered: false },
            node_ops: { added: 0, removed: 0, modified: 0, reordered: false },
            total: { added: 2, removed: 0, modified: 0, reordered: false },
          },
          changes: [
            { kind: 'groups', op: 'add', name: '新组' },
            { kind: 'rules', op: 'add', name: 'DOMAIN,new.example.test,Proxy' },
          ],
        },
        diagnostics: [],
      },
    },
    'POST /api/routings': {
      body: { id: 'rt-old', name: '旧路由', model: 'version: 1\n', counts: { groups: 1 } },
    },
  })

  await page.goto('/routing/import')
  await expect(page.getByRole('heading', { name: 'INI 导入' })).toBeVisible()

  await page.getByLabel('目标 routing').click()
  await page.getByText('旧路由（rt-old）').click()
  await page.getByRole('button', { name: '解析并预览' }).click()
  await expect(page.getByText('INI 解析成功')).toBeVisible()

  // 解析结果以导入树 + 计数 + 诊断结构化展示，不再倾倒 tree/report JSON。
  await expect(page.getByText('导入树')).toBeVisible()
  await expect(page.getByText('main.ini').first()).toBeVisible()
  await expect(page.getByText('策略组', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: '下一步' }).click()
  await expect(page.getByText('规则集在最终配置生成时展开为内联 rules')).toBeVisible()
  await page.getByRole('tab', { name: /规则集（/ }).click()
  await expect(page.getByText('https://example.test/rules.list')).toBeVisible()
  await page.getByRole('tab', { name: '与现有 routing 的差异' }).click()
  await expect(page.getByText('重新导入会整体替换现有 routing')).toBeVisible()
  await expect(page.getByText('新组').first()).toBeVisible()
  await expect(page.getByText('DOMAIN,new.example.test,Proxy')).toBeVisible()

  await page.getByRole('button', { name: '下一步' }).click()
  await page.getByRole('button', { name: '确认整体替换' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('整体替换会丢失手工修改')).toBeVisible()
  await dialog.getByRole('button', { name: '确认整体替换' }).click()
  await expect(page).toHaveURL(/\/routing\/rt-old$/)
})

test('新建路由在居中 Modal 提交最小模板并进入编辑器', async ({ page }) => {
  const model =
    'version: 1\ngroups:\n  - name: Proxy\n    type: select\n    members:\n      - all: true\nrules:\n  - "MATCH,Proxy"\n'
  const created = {
    id: 'rt-new',
    name: '新路由',
    counts: { groups: 1, rulesets: 0, rules: 1 },
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    model,
  }
  let postedModel = ''
  page.on('request', (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/routings') {
      const body = request.postDataJSON() as { model?: string }
      postedModel = body.model ?? ''
    }
  })
  await mockApi(page, {
    ...defaultApi,
    '/api/routings': { body: [] },
    'POST /api/routings': { status: 201, body: created },
    'GET /api/routings/rt-new': { body: created },
  })

  await page.goto('/routing')
  await page.getByRole('button', { name: '新建路由' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expectHorizontallyCentered(page, dialog)

  await dialog.getByLabel('路由名称').fill('新路由')
  await dialog.getByRole('button', { name: /创\s*建/ }).click()

  await expect(page).toHaveURL(/\/routing\/rt-new$/)
  await expect(page.getByRole('heading', { name: '新路由' })).toBeVisible()
  expect(postedModel).toContain('version: 1')
  expect(postedModel).toContain('type: select')
  expect(postedModel).toContain('MATCH,Proxy')
})

test('新建源 Modal 居中并在取消后关闭', async ({ page }) => {
  await mockApi(page, defaultApi)
  await page.goto('/sources')
  await page.getByRole('button', { name: '新建源' }).click()

  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expectHorizontallyCentered(page, dialog)

  await dialog.getByRole('button', { name: /取\s*消/ }).click()
  await expect(dialog).toBeHidden()
})

test('路由列表同步 INI：自动打开居中 Modal、展示 diff 并确认整体替换', async ({ page }) => {
  const routingDetail = {
    id: 'rt-sync',
    name: '同步路由',
    model: 'version: 1\ngroups:\n  - name: OldGroup\n    type: select\n    members:\n      - ref: DIRECT\n',
    counts: { groups: 2, rulesets: 1, rules: 2 },
    refreshable: true,
    import_source: {
      refreshable: true,
      // 原始响应即使带账号/查询参数，页面也只展示安全路径与 ?<redacted>。
      entry:
        'https://ini-user:ini-pass@raw.githubusercontent.com/o/r/main/main.ini?token=entry-secret#entry-frag',
      urls: ['https://raw.githubusercontent.com/o/r/main/overrides/extra.ini?token=layer-secret'],
      layers: [],
    },
    groups: [
      { name: '🚀 节点选择', type: 'select', members: [{ kind: 'all', value: 'true' }] },
      { name: 'OldGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] },
    ],
    rulesets: [],
    rules: ['MATCH,🚀 节点选择'],
    compile_options: { enable_rules: true, overwrite_base_rules: true },
  }
  const replacedDetail = {
    ...routingDetail,
    model: 'version: 1\ngroups:\n  - name: NewGroup\n    type: select\n    members:\n      - ref: DIRECT\n',
    counts: { groups: 4, rulesets: 1, rules: 1 },
    groups: [
      { name: '🚀 节点选择', type: 'select', members: [{ kind: 'all', value: 'true' }] },
      { name: 'NewGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] },
    ],
    rules: ['MATCH,🚀 节点选择'],
  }
  const preview = {
    import_id: 'imp-e2e-sync',
    routing: {
      model: replacedDetail.model,
      counts: replacedDetail.counts,
      groups: replacedDetail.groups,
      rulesets: [],
      rules: [{ rule: 'MATCH,🚀 节点选择', type: 'MATCH' }],
    },
    tree: {
      ref: 'https://raw.githubusercontent.com/o/r/main/main.ini',
      kind: 'entry',
      source: 'url',
      hash: 'abc123',
      items: 4,
      children: [
        {
          ref: 'https://raw.githubusercontent.com/o/r/main/child.ini',
          kind: 'document',
          source: 'url',
          hash: 'doc123',
          items: 2,
        },
        {
          ref: 'https://raw.githubusercontent.com/o/r/main/layers/base.ini',
          kind: 'layer',
          source: 'url',
          hash: 'layer123',
          items: 1,
        },
        {
          ref: 'https://raw.githubusercontent.com/o/r/main/fragments/groups.txt',
          kind: 'fragment',
          source: 'url',
          hash: 'fragment123',
          items: 2,
        },
        {
          ref: 'https://raw.githubusercontent.com/o/r/main/native.yaml',
          kind: 'document',
          source: 'url',
          hash: 'yaml123',
          items: 1,
        },
      ],
    },
    report: { groups: 4, rulesets: 1, rules: 1, unsupported: [], diagnostics: [] },
    diff: {
      target_routing_id: 'rt-sync',
      changed: true,
      summary: {
        groups: { added: 1, removed: 1, modified: 0, reordered: false },
        rulesets: { added: 0, removed: 0, modified: 0, reordered: false },
        rules: { added: 0, removed: 0, modified: 0, reordered: false },
        compile_options: { added: 0, removed: 0, modified: 0, reordered: false },
        node_ops: { added: 0, removed: 0, modified: 0, reordered: false },
        total: { added: 1, removed: 1, modified: 0, reordered: false },
      },
      changes: [
        { kind: 'groups', op: 'add', name: 'NewGroup' },
        { kind: 'groups', op: 'remove', name: 'OldGroup' },
      ],
    },
    diagnostics: [
      {
        severity: 'warning',
        code: 'INI015',
        scope: 'routing',
        message: 'historical group typo ".[]DIRECT" normalized to "[]DIRECT"',
      },
    ],
  }
  let currentDetail = routingDetail
  await mockApi(page, {
    ...defaultApi,
    'GET /api/routings': {
      body: [
        { id: 'rt-sync', name: '同步路由', counts: { groups: 2, rulesets: 1, rules: 2 }, refreshable: true },
        { id: 'rt-native', name: '原生路由', counts: { groups: 1, rulesets: 0, rules: 1 }, refreshable: false },
      ],
    },
    '/api/routings/rt-sync': { body: () => currentDetail },
    'POST /api/routings/rt-sync/refresh': { body: preview },
    'POST /api/routings': {
      body: () => {
        currentDetail = replacedDetail
        return replacedDetail
      },
    },
    '/api/rulesets/pending': { body: { items: [] } },
  })

  await page.goto('/routing')
  await expect(page.getByRole('heading', { name: '路由' })).toBeVisible()
  await expect(page.getByText('可同步', { exact: true })).toBeVisible()
  await expect(page.getByText('不可同步', { exact: true })).toBeVisible()
  const syncRow = page.getByRole('row', { name: /同步路由/ })
  await expect(syncRow.getByRole('button', { name: /同步 INI/ })).toBeEnabled()
  const nativeRow = page.getByRole('row', { name: /原生路由/ })
  await expect(nativeRow.getByRole('button', { name: /同步 INI/ })).toBeDisabled()

  await syncRow.getByRole('button', { name: /同步 INI/ }).click()
  await expect(page).toHaveURL(/\/routing\/rt-sync\?sync=1$/)

  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expectHorizontallyCentered(page, dialog)
  await expect(dialog.getByText('重新导入会整体替换现有 routing')).toBeVisible()
  await expect(dialog.getByText(/所有手工修改都会被导入结果替换/)).toBeVisible()
  await expect(dialog.getByText('替换后不会自动刷新 Profile 当前配置')).toBeVisible()
  await expect(dialog.getByText('来源入口')).toBeVisible()
  await expect(
    dialog.getByText('https://raw.githubusercontent.com/o/r/main/main.ini?<redacted>', {
      exact: true,
    }),
  ).toBeVisible()
  await expect(dialog.getByText('URL 层数量')).toBeVisible()
  await expect(dialog.getByText('1 层')).toBeVisible()
  await expect(dialog.getByText('URL 层', { exact: true })).toBeVisible()
  await expect(
    dialog.getByText('https://raw.githubusercontent.com/o/r/main/overrides/extra.ini?<redacted>', {
      exact: true,
    }),
  ).toBeVisible()
  await expect(
    dialog.getByText('同步来源取自 INI 导入时提交的 URL/层；要更换来源请重新用 INI URL 导入。'),
  ).toBeVisible()
  await expect(dialog.getByText('URL 的账号/查询参数已隐藏。')).toBeVisible()
  await expect(
    dialog.getByText(
      '点击同步 INI 会从该来源重新遍历导入树并展示 diff；Profile 刷新/订阅不会自动回拉 INI。',
    ),
  ).toBeVisible()
  await expect(dialog.getByText(/ini-pass|entry-secret|layer-secret|token=/)).toHaveCount(0)
  await expect(dialog.getByText('本次重新遍历的导入树')).toBeVisible()
  await expect(dialog.getByText('节点总数 5')).toBeVisible()
  await expect(dialog.getByText('入口 1')).toBeVisible()
  await expect(dialog.getByText('层 1')).toBeVisible()
  await expect(dialog.getByText('片段 1')).toBeVisible()
  await expect(dialog.getByText('文档 2')).toBeVisible()
  await expect(dialog.getByText('URL 拉取 5')).toBeVisible()
  await expect(dialog.getByText('查看导入层级（5 个节点）')).toBeVisible()
  await expect(dialog.getByText('NewGroup')).toBeVisible()
  await expect(dialog.getByText('INI015')).toBeVisible()

  const commitRequest = page.waitForRequest(
    (request) =>
      new URL(request.url()).pathname === '/api/routings' && request.method() === 'POST',
  )
  await dialog.getByRole('button', { name: '确认整体替换' }).click()
  const request = await commitRequest
  expect(request.postDataJSON()).toEqual({ import_id: 'imp-e2e-sync', routing_id: 'rt-sync' })

  await expect(page.getByText('已从 INI 来源同步并整体替换 routing')).toBeVisible()
  await expect(dialog).toBeHidden()
  await expect(page.getByText('组 4')).toBeVisible()
})

/** syncTraversalRouting 返回可同步路由详情与带子节点的导入树夹具。 */
function syncTraversalFixture() {
  const routing = {
    id: 'rt-sync',
    name: '同步路由',
    model: 'version: 1\ngroups:\n  - name: OldGroup\n    type: select\n    members:\n      - ref: DIRECT\n',
    counts: { groups: 2, rulesets: 1, rules: 2 },
    refreshable: true,
    import_source: {
      refreshable: true,
      entry: 'https://raw.githubusercontent.com/o/r/main/main.ini?<redacted>',
      urls: ['https://raw.githubusercontent.com/o/r/main/overrides/extra.ini'],
      layers: [],
    },
    groups: [
      { name: '🚀 节点选择', type: 'select', members: [{ kind: 'all', value: 'true' }] },
      { name: 'OldGroup', type: 'select', members: [{ kind: 'ref', value: 'DIRECT' }] },
    ],
    rulesets: [],
    rules: ['MATCH,🚀 节点选择'],
    compile_options: { enable_rules: true, overwrite_base_rules: true },
  }
  const tree = {
    ref: 'https://raw.githubusercontent.com/o/r/main/main.ini',
    kind: 'entry',
    source: 'url',
    hash: 'root-hash',
    items: 6,
    children: [
      {
        ref: 'https://raw.githubusercontent.com/o/r/main/child.ini',
        kind: 'document',
        source: 'url',
        hash: 'doc-hash',
        items: 2,
      },
      {
        ref: 'https://raw.githubusercontent.com/o/r/main/layers/base.ini',
        kind: 'layer',
        source: 'url',
        hash: 'layer-hash',
        items: 1,
      },
      {
        ref: 'https://raw.githubusercontent.com/o/r/main/fragments/groups.txt',
        kind: 'fragment',
        source: 'url',
        hash: 'fragment-hash',
        items: 2,
      },
      {
        ref: 'https://raw.githubusercontent.com/o/r/main/native.yaml',
        kind: 'document',
        source: 'url',
        hash: 'yaml-hash',
        items: 1,
      },
    ],
  }
  const routingBlock = {
    model: routing.model,
    counts: routing.counts,
    groups: routing.groups,
    rulesets: [],
    rules: [{ rule: 'MATCH,🚀 节点选择', type: 'MATCH' }],
  }
  return { routing, tree, routingBlock }
}

test('路由同步无变化：显示遍历节点数、镜像缓存提示与可展开导入树', async ({ page }) => {
  const { routing, tree, routingBlock } = syncTraversalFixture()
  const zero = { added: 0, removed: 0, modified: 0, reordered: false }
  await mockApi(page, {
    ...defaultApi,
    '/api/routings/rt-sync': { body: routing },
    'POST /api/routings/rt-sync/refresh': {
      body: {
        import_id: 'imp-e2e-same',
        routing: routingBlock,
        tree,
        report: { tree, groups: 2, rulesets: 1, rules: 1, unsupported: [], diagnostics: [] },
        diff: {
          target_routing_id: 'rt-sync',
          changed: false,
          summary: {
            groups: zero,
            rulesets: zero,
            rules: zero,
            compile_options: zero,
            node_ops: zero,
            total: zero,
          },
          changes: [],
        },
        diagnostics: [],
      },
    },
    '/api/settings': {
      body: {
        public_base_url: 'https://sub.example.com',
        github_mirror_prefix: 'https://ghproxy.example/',
        github_mirror_targets: ['raw.githubusercontent.com'],
      },
    },
  })

  await page.goto('/routing/rt-sync?sync=1')
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expectHorizontallyCentered(page, dialog)
  await expect(
    dialog.getByText('已重新遍历 5 个导入节点，上游内容与当前 routing 一致'),
  ).toBeVisible()
  await expect(dialog.getByText('已启用 GitHub 镜像，镜像缓存可能延迟上游更新')).toBeVisible()
  await expect(dialog.getByText(/Cache-Control: no-cache/)).toBeVisible()
  await expect(dialog.getByText('来源入口')).toBeVisible()
  await expect(
    dialog.getByText('https://raw.githubusercontent.com/o/r/main/main.ini?<redacted>', {
      exact: true,
    }),
  ).toBeVisible()
  await expect(dialog.getByText('1 层')).toBeVisible()
  await expect(
    dialog.getByText('https://raw.githubusercontent.com/o/r/main/overrides/extra.ini', {
      exact: true,
    }),
  ).toBeVisible()
  await expect(dialog.getByText('本次重新遍历的导入树')).toBeVisible()
  await expect(dialog.getByText('节点总数 5')).toBeVisible()
  await expect(dialog.getByText('入口 1')).toBeVisible()
  await expect(dialog.getByText('层 1')).toBeVisible()
  await expect(dialog.getByText('片段 1')).toBeVisible()
  await expect(dialog.getByText('文档 2')).toBeVisible()
  await expect(dialog.getByText('URL 拉取 5')).toBeVisible()
  await expect(dialog.getByRole('button', { name: '确认整体替换' })).toHaveCount(0)

  await dialog.getByText('查看导入层级（5 个节点）').click()
  await expect(
    dialog.getByText('https://raw.githubusercontent.com/o/r/main/child.ini'),
  ).toBeVisible()
})

test('窄屏路由同步：保留差异摘要与遍历节点数，隐藏导入树明细与完整 diff', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const { routing, tree, routingBlock } = syncTraversalFixture()
  await mockApi(page, {
    ...defaultApi,
    '/api/routings/rt-sync': { body: routing },
    'POST /api/routings/rt-sync/refresh': {
      body: {
        import_id: 'imp-e2e-mobile',
        routing: { ...routingBlock, counts: { groups: 4, rulesets: 1, rules: 1 } },
        tree,
        report: { tree, groups: 4, rulesets: 1, rules: 1, unsupported: [], diagnostics: [] },
        diff: {
          target_routing_id: 'rt-sync',
          changed: true,
          summary: {
            groups: { added: 2, removed: 2, modified: 0, reordered: false },
            rulesets: { added: 0, removed: 0, modified: 0, reordered: false },
            rules: { added: 0, removed: 0, modified: 0, reordered: false },
            compile_options: { added: 0, removed: 0, modified: 0, reordered: false },
            node_ops: { added: 0, removed: 0, modified: 0, reordered: false },
            total: { added: 2, removed: 2, modified: 0, reordered: false },
          },
          changes: [
            { kind: 'groups', op: 'add', name: 'NewGroup' },
            { kind: 'groups', op: 'remove', name: 'OldGroup' },
          ],
        },
        diagnostics: [],
      },
    },
  })

  await page.goto('/routing/rt-sync?sync=1')
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expect(dialog.getByText('窄屏不展示完整差异表', { exact: false })).toBeVisible()
  await expect(dialog.getByText(/差异摘要：新增 2，删除 2/)).toBeVisible()
  await expect(
    dialog.getByText(/本次重新遍历 5 个导入节点（入口 1、层 1、片段 1、文档 2）/),
  ).toBeVisible()
  await expect(dialog.getByText('来源入口')).toBeVisible()
  await expect(dialog.getByText('1 层')).toBeVisible()
  await expect(
    dialog.getByText('https://raw.githubusercontent.com/o/r/main/overrides/extra.ini', {
      exact: true,
    }),
  ).toBeVisible()
  await expect(dialog.getByText('本次重新遍历的导入树')).toHaveCount(0)
  await expect(dialog.getByText('节点总数 5')).toHaveCount(0)
  await expect(dialog.getByText(/查看导入层级/)).toHaveCount(0)
  await expect(dialog.getByText('变更前')).toHaveCount(0)
  await expect(dialog.getByRole('button', { name: '确认整体替换' })).toBeVisible()
})

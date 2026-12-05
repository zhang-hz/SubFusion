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

type ApiResult = { status?: number; body: unknown }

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
      await route.fulfill({
        status: result.status ?? 200,
        contentType: 'application/json',
        body: JSON.stringify(result.body),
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
  for (const label of ['概览', '源管理', '路由', 'Profiles', '订阅', '设置']) {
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

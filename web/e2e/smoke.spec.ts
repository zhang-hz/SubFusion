import { expect, test, type Page } from '@playwright/test'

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
  await page.route(
    (url) => url.pathname.startsWith('/api/'),
    async (route) => {
      const request = route.request()
      const url = new URL(request.url())
      const result = routes[url.pathname]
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

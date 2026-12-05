/// <reference lib="dom" />
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { expect, test, type Locator, type Page, type Request } from '@playwright/test'

/**
 * 固定内容源的真实后端流程：不 mock /api，直接驱动本地 subfusion serve。
 * 默认跳过；验证时设置：
 *   E2E_REAL_BASE_URL=http://127.0.0.1:PORT
 *   E2E_REAL_ADMIN_PASSWORD=...
 * 数据目录是临时 server 的，用例结束会删除自己创建的源。
 */
const baseURL = process.env.E2E_REAL_BASE_URL
const adminPassword = process.env.E2E_REAL_ADMIN_PASSWORD
const fixturePath = fileURLToPath(
  new URL('../../testdata/fixtures/vpn1.yaml', import.meta.url),
)

function uniqueName(prefix: string): string {
  const suffix = Math.random().toString(36).slice(2, 8)
  return `${prefix} ${Date.now().toString(36)}${suffix}`
}

/** 按名称单元格精确匹配行，避免“固定内容 E2E”匹配到“大固定内容 E2E”。 */
function rowByName(page: Page, name: string): ReturnType<Page['getByRole']> {
  return page.getByRole('row', {
    name: new RegExp(`^${name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`),
  })
}

async function login(page: Page): Promise<void> {
  await page.goto(`${baseURL}/login`)
  await page.getByLabel('密码').fill(adminPassword ?? '')
  await page.getByRole('button', { name: /登\s*录/ }).click()
  await expect(page).not.toHaveURL(/\/login$/)
}

async function pasteIntoEditor(page: Page, dialog: Locator, content: string): Promise<void> {
  const editor = dialog.locator('.cm-content')
  await editor.click()
  // 模拟真实粘贴：keyboard.insertText 逐字符注入 300KB 太慢，直接派发带
  // clipboardData 的 paste 事件，CodeMirror 走与用户粘贴一致的路径。
  await page.evaluate((text) => {
    const active = document.activeElement as HTMLElement | null
    const target =
      (active?.closest('.cm-editor')?.querySelector('.cm-content') as HTMLElement | null) ??
      (document.querySelector('.ant-modal .cm-content') as HTMLElement | null)
    if (!target) {
      throw new Error('source content editor not found')
    }
    target.focus()
    const data = new DataTransfer()
    data.setData('text/plain', text)
    target.dispatchEvent(
      new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }),
    )
  }, content)
}

async function createContentSource(
  page: Page,
  name: string,
  content: string,
): Promise<void> {
  await page.goto(`${baseURL}/sources`)
  await page.getByRole('button', { name: '新建源' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await dialog.getByLabel('名称').fill(name)
  await dialog.getByText('固定内容').click()
  await expect(dialog.getByLabel('订阅 URL')).toHaveCount(0)
  await pasteIntoEditor(page, dialog, content)

  const postRequest = page.waitForRequest(
    (request: Request) =>
      new URL(request.url()).pathname === '/api/sources' && request.method() === 'POST',
  )
  await dialog.getByRole('button', { name: /创建并编辑/ }).click()
  const request = await postRequest
  const payload = request.postDataJSON() as { name?: string; content?: string; url?: string }
  expect(payload.name).toBe(name)
  expect(payload.content).toBe(content)
  expect(payload.url).toBeUndefined()

  await expect(page).toHaveURL(/\/sources\/[A-Za-z0-9-]+$/, { timeout: 60_000 })
  await expect(page.getByRole('heading', { name })).toBeVisible({ timeout: 60_000 })
}

async function deleteSourceByName(page: Page, name: string): Promise<void> {
  await page.goto(`${baseURL}/sources`)
  await rowByName(page, name).getByRole('button', { name: /删\s*除/ }).click()
  await page.locator('.ant-popconfirm').getByRole('button', { name: /删\s*除/ }).click()
  await expect(rowByName(page, name)).toHaveCount(0)
}

test.describe('固定内容源（真实后端）', () => {
  test.skip(!baseURL || !adminPassword, '需要 E2E_REAL_BASE_URL 与 E2E_REAL_ADMIN_PASSWORD')

  test('创建/列表/详情/测试/删除全链路，无 INTERNAL、无刷新入口', async ({ page }) => {
    test.setTimeout(120_000)
    const pageErrors: string[] = []
    page.on('pageerror', (error) => {
      pageErrors.push(error.message)
    })
    const fixture = readFileSync(fixturePath, 'utf8')
    const name = uniqueName('固定内容 E2E')

    await login(page)
    await createContentSource(page, name, fixture)

    // 固定内容源不显示刷新入口与 URL/请求头/超时字段。
    await expect(page.getByRole('button', { name: /刷新缓存/ })).toHaveCount(0)
    await expect(page.getByLabel('订阅 URL')).toHaveCount(0)
    await expect(page.getByText('无需刷新').first()).toBeVisible()

    // 测试草稿：直接解析保存内容，不访问网络。
    await page.getByRole('button', { name: /测试当前草稿/ }).click()
    await expect(
      page.getByText('固定内容解析成功（无网络请求，无需刷新）'),
    ).toBeVisible()
    await expect(page.getByText('无需刷新').first()).toBeVisible()

    // 返回列表：类型/位置/无需刷新正确，且列表响应只含元数据。
    const listResponse = page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === '/api/sources' &&
        response.request().method() === 'GET',
    )
    await page.goto(`${baseURL}/sources`)
    const listBody = await (await listResponse).text()
    expect(listBody).not.toContain('INTERNAL')
    expect(listBody).not.toContain('"content":')
    expect(listBody).toContain('"content_bytes"')
    expect(listBody).toContain('"kind":"content"')

    const row = rowByName(page, name)
    await expect(row).toContainText('固定内容')
    await expect(row).toContainText('无需刷新')
    await expect(row.getByRole('button', { name: /拉\s*取/ })).toHaveCount(0)

    await deleteSourceByName(page, name)
    expect(pageErrors).toEqual([])
  })

  test('300KB 级固定内容可粘贴、保存并解析', async ({ page }) => {
    test.setTimeout(180_000)
    const name = uniqueName('大固定内容 E2E')
    // 300KB 级有效 mihomo YAML：大段注释 + 完整 vpn1 fixture（含真实 proxies）。
    const bigContent = `${'# filler line for large fixed content\n'.repeat(7000)}${readFileSync(fixturePath, 'utf8')}`

    await login(page)
    const started = Date.now()
    await createContentSource(page, name, bigContent)
    expect(Date.now() - started).toBeLessThan(60_000)

    await page.getByRole('button', { name: /测试当前草稿/ }).click()
    await expect(
      page.getByText('固定内容解析成功（无网络请求，无需刷新）'),
    ).toBeVisible({ timeout: 60_000 })

    await deleteSourceByName(page, name)
  })
})

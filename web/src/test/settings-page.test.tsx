import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { SettingsPage } from '../pages/SettingsPage'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

const defaultTargets = [
  'raw.githubusercontent.com',
  'gist.githubusercontent.com',
  'objects.githubusercontent.com',
  'codeload.github.com',
  'media.githubusercontent.com',
  'github.com',
]

const settings = {
  public_base_url: 'https://sub.example.test',
  default_user_agent: 'clash-verge/v2.6.0',
  default_headers: {},
  fetch_timeout_ms: 20000,
  fetch_max_body_bytes: 10485760,
  fetch_concurrency: 4,
  allow_private_sources: false,
  github_mirror_prefix: '',
  github_mirror_targets: defaultTargets,
  mihomo_binary: '/app/mihomo',
  mihomo_timeout_ms: 10000,
  geodata_dir: '/app/geodata',
  session_ttl_seconds: 86400,
  subscription_token: 'test-token',
}

function renderSettingsPage() {
  return renderRoute(<SettingsPage />, { path: '/settings', route: '/settings' })
}

/** 选中标签的移除按钮：AntD tags 模式下每个标签带一个 close 图标。 */
async function removeTarget(user: ReturnType<typeof userEvent.setup>, title: string) {
  const tag = screen.getByTitle(title)
  const remove = tag.closest('.ant-select-selection-item')?.querySelector('.ant-select-selection-item-remove')
  if (!(remove instanceof HTMLElement)) {
    throw new Error(`tag ${title} has no remove control`)
  }
  await user.click(remove)
}

/** 镜像替换范围输入框：AntD tags 模式下的 combobox。 */
async function targetsInput(): Promise<HTMLElement> {
  const input = await screen.findByLabelText('镜像替换范围')
  return input
}

describe('设置页 GitHub 镜像前缀', () => {
  it('说明镜像语义，并在保存时提交输入的前缀', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/settings', body: settings },
      {
        method: 'PUT',
        match: '/api/settings',
        body: { ...settings, github_mirror_prefix: 'https://ghproxy.example/' },
      },
    ])
    renderSettingsPage()

    expect(await screen.findByText('GitHub 镜像前缀')).toBeInTheDocument()
    expect(screen.getByText(/实际请求为「前缀 \+ 原始地址」/)).toBeInTheDocument()
    expect(screen.getByText(/保存时自动补全结尾 \//)).toBeInTheDocument()

    const input = await screen.findByPlaceholderText('https://ghproxy.example/')
    await user.type(input, 'https://ghproxy.example')
    await user.click(screen.getByRole('button', { name: /保存设置/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    expect(JSON.parse(put?.body ?? '{}')).toMatchObject({
      github_mirror_prefix: 'https://ghproxy.example',
    })
  })

  it('拒绝带 query 或 fragment 的镜像前缀，不发出保存请求', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([{ match: '/api/settings', body: settings }])
    renderSettingsPage()

    const input = await screen.findByPlaceholderText('https://ghproxy.example/')
    await user.type(input, 'https://ghproxy.example/?token=1')
    await user.click(screen.getByRole('button', { name: /保存设置/ }))

    expect(await screen.findByText('镜像前缀不能包含 query 或 fragment')).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'PUT')).toBe(false)
  })
})

describe('设置页镜像替换范围', () => {
  it('预填内置默认 host，支持删除与新增并随保存提交', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/settings', body: settings },
      { method: 'PUT', match: '/api/settings', body: settings },
    ])
    renderSettingsPage()

    expect(await screen.findByText('镜像替换范围')).toBeInTheDocument()
    const scopeDescription = screen.getByText(/列表为空表示全部不做替换/)
    expect(scopeDescription).toBeInTheDocument()
    for (const host of defaultTargets) {
      expect(await screen.findByTitle(host)).toBeInTheDocument()
    }

    // 删除 github.com，再新增一个自定义 host（回车确认）。
    await removeTarget(user, 'github.com')
    expect(screen.queryByTitle('github.com')).toBeNull()

    const input = await targetsInput()
    await user.type(input, 'files.gh.example{Enter}')
    expect(await screen.findByTitle('files.gh.example')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /保存设置/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    expect(JSON.parse(put?.body ?? '{}').github_mirror_targets).toEqual([
      'raw.githubusercontent.com',
      'gist.githubusercontent.com',
      'objects.githubusercontent.com',
      'codeload.github.com',
      'media.githubusercontent.com',
      'files.gh.example',
    ])
  })

  it('“恢复内置默认”恢复全部默认 host 并保存', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/settings', body: settings },
      { method: 'PUT', match: '/api/settings', body: settings },
    ])
    renderSettingsPage()

    await screen.findByTitle('github.com')
    await removeTarget(user, 'github.com')
    await removeTarget(user, 'raw.githubusercontent.com')
    expect(screen.queryByTitle('github.com')).toBeNull()

    await user.click(screen.getByRole('button', { name: /恢复内置默认/ }))
    for (const host of defaultTargets) {
      expect(await screen.findByTitle(host)).toBeInTheDocument()
    }

    await user.click(screen.getByRole('button', { name: /保存设置/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    expect(JSON.parse(put?.body ?? '{}').github_mirror_targets).toEqual(defaultTargets)
  })

  it('删除全部 host 后保存显式空数组（全部不替换）', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/settings', body: settings },
      { method: 'PUT', match: '/api/settings', body: settings },
    ])
    renderSettingsPage()

    await screen.findByTitle('github.com')
    for (const host of defaultTargets) {
      await removeTarget(user, host)
    }

    await user.click(screen.getByRole('button', { name: /保存设置/ }))
    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    })
    const put = requests.find((request) => request.method === 'PUT')
    expect(JSON.parse(put?.body ?? '{}').github_mirror_targets).toEqual([])
  })

  it('拒绝携带 scheme 或端口的 host，不发出保存请求', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([{ match: '/api/settings', body: settings }])
    renderSettingsPage()

    const input = await targetsInput()
    await user.type(input, 'https://files.gh.example{Enter}')
    await user.type(input, 'github.com:443{Enter}')

    await user.click(screen.getByRole('button', { name: /保存设置/ }))
    expect(await screen.findByText(/镜像 host 不合法/)).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'PUT')).toBe(false)
  })
})

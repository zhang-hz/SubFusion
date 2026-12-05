import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { SettingsPage } from '../pages/SettingsPage'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

const settings = {
  public_base_url: 'https://sub.example.test',
  default_user_agent: 'clash-verge/v2.6.0',
  default_headers: {},
  fetch_timeout_ms: 20000,
  fetch_max_body_bytes: 10485760,
  fetch_concurrency: 4,
  allow_private_sources: false,
  github_mirror_prefix: '',
  mihomo_binary: '/app/mihomo',
  mihomo_timeout_ms: 10000,
  geodata_dir: '/app/geodata',
  session_ttl_seconds: 86400,
  subscription_token: 'test-token',
}

function renderSettingsPage() {
  return renderRoute(<SettingsPage />, { path: '/settings', route: '/settings' })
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
    expect(put?.body).toBeTruthy()
    expect(JSON.parse(put?.body ?? '{}')).toMatchObject({ github_mirror_prefix: 'https://ghproxy.example' })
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

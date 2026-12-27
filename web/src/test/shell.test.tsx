import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { appRoutes } from '../router'
import { useAppStore } from '../store/app'
import { installApiMock } from './apiMock'
import { renderApp } from './render'

const session = {
  authenticated: true,
  csrf_token: 'csrf-test',
  expires_at: '2099-01-01T00:00:00Z',
}

const profileSummary = {
  id: 'router',
  name: '路由器',
  enabled: true,
  source_count: 1,
  routing_id: 'acl4ssr',
  current: {
    generation: 'gen-1',
    status: 'published',
    stale: false,
    updated_at: '2026-01-01T00:00:00Z',
  },
}

const profileDetail = {
  ...profileSummary,
  source_ids: ['vpn1'],
  subscription_url: 'https://sub.example.com/sub/router.yaml?token=test',
  current: { ...profileSummary.current, diagnostics: [] },
}

function installShellMocks() {
  return installApiMock([
    { match: '/api/auth/me', body: session },
    { match: '/api/profiles', body: [profileSummary] },
    { match: '/api/profiles/router', body: profileDetail },
    { match: '/api/sources', body: [] },
    { match: '/api/rulesets/pending', body: { items: [] } },
    { match: '/api/settings', body: { public_base_url: 'https://sub.example.com' } },
  ])
}

describe('管理台外壳', () => {
  it('渲染一级导航、Profile Select、主题开关与管理入口', async () => {
    installShellMocks()
    renderApp(appRoutes, { route: '/' })

    expect(await screen.findByRole('heading', { name: '概览' })).toBeInTheDocument()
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
      expect(screen.getByRole('menuitem', { name: new RegExp(label) })).toBeInTheDocument()
    }
    expect(screen.getByText('SubFusion')).toBeInTheDocument()
    expect(screen.getByRole('combobox')).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: '深色模式' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /管理员/ })).toBeInTheDocument()
  })

  it('点击菜单导航到源管理并保留外壳', async () => {
    const user = userEvent.setup()
    installShellMocks()
    const { router } = renderApp(appRoutes, { route: '/' })

    await screen.findByRole('heading', { name: '概览' })
    await user.click(screen.getByRole('menuitem', { name: /源管理/ }))

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/sources')
    })
    expect(await screen.findByRole('heading', { name: '源管理' })).toBeInTheDocument()
    expect(screen.getByText('尚无源，先新建一个源')).toBeInTheDocument()
  })

  it('主题开关切换 darkAlgorithm 对应的全局主题状态', async () => {
    const user = userEvent.setup()
    installShellMocks()
    renderApp(appRoutes, { route: '/' })

    const themeSwitch = await screen.findByRole('switch', { name: '深色模式' })
    expect(useAppStore.getState().theme).toBe('light')
    await user.click(themeSwitch)
    expect(useAppStore.getState().theme).toBe('dark')
  })
})

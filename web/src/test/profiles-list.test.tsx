import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { ProfilesPage } from '../pages/ProfilesPage'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

describe('Profile 列表新建', () => {
  it('新建 Profile 使用居中 Modal，必填校验阻止空提交', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/profiles', body: [] },
      { match: '/api/sources', body: [] },
      { match: '/api/routings', body: [] },
    ])

    renderRoute(<ProfilesPage />, { path: '/profiles', route: '/profiles' })

    await user.click(await screen.findByRole('button', { name: /新建 Profile/ }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()
    expect(within(dialog).getByLabelText('名称')).toBeInTheDocument()

    await user.click(within(dialog).getByRole('button', { name: /创建并编辑/ }))
    expect(await screen.findByText('请输入 Profile 名称')).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'POST')).toBe(false)
    expect(within(dialog).getByRole('button', { name: /取\s*消/ })).toBeInTheDocument()
  })
})

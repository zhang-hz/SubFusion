import { useEffect, useState } from 'react'
import { Outlet, useLocation, useNavigate } from 'react-router'
import {
  App as AntdApp,
  Breadcrumb,
  Button,
  Card,
  Dropdown,
  Flex,
  Layout,
  Menu,
  Select,
  Space,
  Switch,
  Tag,
  type MenuProps,
} from 'antd'
import {
  LockOutlined,
  LogoutOutlined,
  MoonOutlined,
  SunOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { useLogout } from '../api/auth'
import { useProfiles } from '../api/profiles'
import { useAppStore } from '../store/app'
import { useIsMobile } from '../hooks/useIsMobile'
import { confirmProfileSwitch } from '../hooks/useProfileSwitchGuard'
import { errorMessage } from '../utils/errors'
import { PasswordModal } from './PasswordModal'
import { breadcrumbItems, menuItems, selectedNavKey } from './navigation'

const { Header, Sider, Content } = Layout

function ProfileSelect() {
  const profiles = useProfiles()
  const currentProfileId = useAppStore((state) => state.currentProfileId)
  const setCurrentProfileId = useAppStore((state) => state.setCurrentProfileId)

  const options = (profiles.data ?? [])
    .filter((profile) => Boolean(profile.id))
    .map((profile) => ({
      value: profile.id as string,
      label: profile.name ?? profile.id ?? '',
    }))

  useEffect(() => {
    if (currentProfileId || !options.length) {
      return
    }
    setCurrentProfileId(options[0]?.value ?? null)
  }, [currentProfileId, options, setCurrentProfileId])

  return (
    <Select
      aria-label="当前 Profile"
      placeholder="选择 Profile"
      loading={profiles.isPending}
      value={currentProfileId ?? undefined}
      options={options}
      onChange={(value: string) => {
        void (async () => {
          if (!(await confirmProfileSwitch(value))) {
            return
          }
          setCurrentProfileId(value)
        })()
      }}
      notFoundContent={
        profiles.isError
          ? errorMessage(profiles.error)
          : profiles.isPending
            ? '加载中'
            : '没有 Profile，请先创建'
      }
    />
  )
}

const adminMenuItems: MenuProps['items'] = [
  { key: 'password', icon: <LockOutlined />, label: '修改密码' },
  { type: 'divider' },
  { key: 'logout', icon: <LogoutOutlined />, label: '退出登录' },
]

/** 管理台外壳：Sider 一级导航 + Header（Profile Select/主题/管理员）+ Content 面包屑与页面。 */
export function AppLayout() {
  const location = useLocation()
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const theme = useAppStore((state) => state.theme)
  const toggleTheme = useAppStore((state) => state.toggleTheme)
  const logout = useLogout()
  const isMobile = useIsMobile()
  const [passwordOpen, setPasswordOpen] = useState(false)

  const handleAdminClick: MenuProps['onClick'] = ({ key }) => {
    if (key === 'password') {
      setPasswordOpen(true)
      return
    }
    if (key === 'logout') {
      void (async () => {
        try {
          await logout.mutateAsync()
        } catch (error) {
          message.error(`退出登录失败：${errorMessage(error)}`)
        } finally {
          navigate('/login', { replace: true })
        }
      })()
    }
  }

  return (
    <Layout hasSider>
      <Sider theme="light" breakpoint="lg" collapsedWidth={64} collapsible>
        <Menu
          mode="inline"
          selectedKeys={[selectedNavKey(location.pathname)]}
          items={menuItems}
          onClick={({ key }) => {
            navigate(key)
          }}
        />
      </Sider>
      <Layout>
        <Header>
          <Flex align="center" justify="space-between">
            <Space size="middle" align="center">
              <Tag color="blue">SubFusion</Tag>
              <ProfileSelect />
            </Space>
            <Space size="middle" align="center">
              <Switch
                aria-label="深色模式"
                checked={theme === 'dark'}
                checkedChildren={<MoonOutlined />}
                unCheckedChildren={<SunOutlined />}
                onChange={() => {
                  toggleTheme()
                }}
              />
              <Dropdown menu={{ items: adminMenuItems, onClick: handleAdminClick }}>
                <Button icon={<UserOutlined />}>{isMobile ? null : '管理员'}</Button>
              </Dropdown>
            </Space>
          </Flex>
        </Header>
        <Content>
          <Card variant="borderless">
            <Flex vertical gap="middle">
              <Breadcrumb items={breadcrumbItems(location.pathname)} />
              <Outlet />
            </Flex>
          </Card>
        </Content>
      </Layout>
      <PasswordModal
        open={passwordOpen}
        onClose={() => {
          setPasswordOpen(false)
        }}
      />
    </Layout>
  )
}

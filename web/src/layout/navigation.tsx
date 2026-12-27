import type { ReactNode } from 'react'
import { Link } from 'react-router'
import type { BreadcrumbProps, MenuProps } from 'antd'
import {
  CloudServerOutlined,
  DashboardOutlined,
  EnvironmentOutlined,
  GlobalOutlined,
  LinkOutlined,
  NodeIndexOutlined,
  ProfileOutlined,
  SettingOutlined,
} from '@ant-design/icons'
import { profileBasePageMeta } from '../utils/profileBasePages'

interface PrimaryNavItem {
  key: string
  label: string
  icon: ReactNode
}

/** 一级导航固定；key 即页面路由。 */
export const primaryNav: PrimaryNavItem[] = [
  { key: '/', label: '概览', icon: <DashboardOutlined /> },
  { key: '/sources', label: '源管理', icon: <CloudServerOutlined /> },
  { key: '/routing', label: '路由', icon: <NodeIndexOutlined /> },
  { key: '/profiles', label: 'Profiles', icon: <ProfileOutlined /> },
  { key: '/dns', label: profileBasePageMeta.dns.title, icon: <GlobalOutlined /> },
  { key: '/geoip', label: profileBasePageMeta.geoip.title, icon: <EnvironmentOutlined /> },
  { key: '/subscriptions', label: '订阅', icon: <LinkOutlined /> },
  { key: '/settings', label: '设置', icon: <SettingOutlined /> },
]

export const menuItems: MenuProps['items'] = primaryNav.map((item) => ({
  key: item.key,
  icon: item.icon,
  label: item.label,
}))

export function selectedNavKey(pathname: string): string {
  if (pathname === '/') {
    return '/'
  }
  const match = primaryNav.find(
    (item) => item.key !== '/' && (pathname === item.key || pathname.startsWith(`${item.key}/`)),
  )
  return match?.key ?? '/'
}

type CrumbItem = NonNullable<BreadcrumbProps['items']>[number]

const overviewCrumb: CrumbItem = {
  title: <Link to="/">概览</Link>,
}

function linkedCrumb(label: string, to: string): CrumbItem {
  return { title: <Link to={to}>{label}</Link> }
}

/** 面包屑按 URL 生成；动态段只展示序号标识，不额外请求详情。 */
export function breadcrumbItems(pathname: string): BreadcrumbProps['items'] {
  if (pathname === '/') {
    return [{ title: '概览' }]
  }
  if (pathname === '/sources') {
    return [overviewCrumb, { title: '源管理' }]
  }
  if (pathname.startsWith('/sources/')) {
    return [overviewCrumb, linkedCrumb('源管理', '/sources'), { title: '源详情与编辑' }]
  }
  if (pathname === '/routing') {
    return [overviewCrumb, { title: '路由' }]
  }
  if (pathname === '/routing/import') {
    return [overviewCrumb, linkedCrumb('路由', '/routing'), { title: 'INI 导入' }]
  }
  if (pathname.startsWith('/routing/')) {
    return [overviewCrumb, linkedCrumb('路由', '/routing'), { title: '路由编辑器' }]
  }
  if (pathname === '/profiles') {
    return [overviewCrumb, { title: 'Profiles' }]
  }
  if (/^\/profiles\/[^/]+\/preview$/.test(pathname)) {
    const profileId = pathname.split('/')[2] ?? ''
    return [
      overviewCrumb,
      linkedCrumb('Profiles', '/profiles'),
      linkedCrumb(profileId, `/profiles/${profileId}`),
      { title: '合并预览' },
    ]
  }
  if (/^\/profiles\/[^/]+\/validate$/.test(pathname)) {
    const profileId = pathname.split('/')[2] ?? ''
    return [
      overviewCrumb,
      linkedCrumb('Profiles', '/profiles'),
      linkedCrumb(profileId, `/profiles/${profileId}`),
      { title: '配置验证' },
    ]
  }
  if (pathname.startsWith('/profiles/')) {
    return [overviewCrumb, linkedCrumb('Profiles', '/profiles'), { title: 'Profile 编辑器' }]
  }
  if (pathname === '/dns') {
    return [overviewCrumb, { title: profileBasePageMeta.dns.title }]
  }
  if (pathname === '/geoip') {
    return [overviewCrumb, { title: profileBasePageMeta.geoip.title }]
  }
  if (pathname === '/subscriptions') {
    return [overviewCrumb, { title: '订阅' }]
  }
  if (pathname === '/settings') {
    return [overviewCrumb, { title: '设置' }]
  }
  return [overviewCrumb, { title: '未找到页面' }]
}

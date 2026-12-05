import type { ReactElement } from 'react'
import { render } from '@testing-library/react'
import { App as AntdApp, ConfigProvider } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider, createMemoryRouter, type RouteObject } from 'react-router'
import { createQueryClient } from '../app/queryClient'

function TestProviders({
  queryClient,
  children,
}: {
  queryClient: QueryClient
  children: ReactElement
}) {
  return (
    <QueryClientProvider client={queryClient}>
      <ConfigProvider locale={zhCN} componentSize="middle">
        <AntdApp>{children}</AntdApp>
      </ConfigProvider>
    </QueryClientProvider>
  )
}

/** 单页测试：把页面挂到指定路径下，提供 data router（useBlocker 需要）。 */
export function renderRoute(
  element: ReactElement,
  options: { path: string; route: string },
) {
  const queryClient = createQueryClient()
  queryClient.setDefaultOptions({ queries: { retry: false, refetchOnWindowFocus: false } })
  const router = createMemoryRouter([{ path: options.path, element }], {
    initialEntries: [options.route],
  })
  const view = render(
    <TestProviders queryClient={queryClient}>
      <RouterProvider router={router} />
    </TestProviders>,
  )
  return { ...view, router, queryClient }
}

/** 整壳测试：用真实路由表渲染，验证导航与登录重定向。 */
export function renderApp(routes: RouteObject[], options: { route: string }) {
  const queryClient = createQueryClient()
  queryClient.setDefaultOptions({ queries: { retry: false, refetchOnWindowFocus: false } })
  const router = createMemoryRouter(routes, { initialEntries: [options.route] })
  const view = render(
    <TestProviders queryClient={queryClient}>
      <RouterProvider router={router} />
    </TestProviders>,
  )
  return { ...view, router, queryClient }
}

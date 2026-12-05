import { useEffect, type ReactNode } from 'react'
import { App as AntdApp, ConfigProvider, theme } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import { QueryClientProvider, type QueryClient } from '@tanstack/react-query'
import { setUnauthorizedHandler } from '../api/client'
import { queryKeys } from '../api/keys'
import { useAppStore } from '../store/app'

interface ProvidersProps {
  queryClient: QueryClient
  children: ReactNode
}

/** 全局 Provider：TanStack Query、AntD ConfigProvider（zhCN/middle/浅色默认）与 App 上下文。 */
export function Providers({ queryClient, children }: ProvidersProps) {
  const themeMode = useAppStore((state) => state.theme)

  useEffect(() => {
    setUnauthorizedHandler(() => {
      queryClient.setQueryData(queryKeys.session, null)
    })
    return () => {
      setUnauthorizedHandler(null)
    }
  }, [queryClient])

  return (
    <QueryClientProvider client={queryClient}>
      <ConfigProvider
        locale={zhCN}
        componentSize="middle"
        theme={{
          algorithm: themeMode === 'dark' ? theme.darkAlgorithm : theme.defaultAlgorithm,
        }}
      >
        <AntdApp>{children}</AntdApp>
      </ConfigProvider>
    </QueryClientProvider>
  )
}

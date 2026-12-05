import { QueryClient } from '@tanstack/react-query'

/** 全局 QueryClient 配置：服务端状态归 TanStack Query，不做全局主动刷新。 */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: 1,
        refetchOnWindowFocus: false,
        staleTime: 15_000,
      },
    },
  })
}

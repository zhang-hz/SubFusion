import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError, apiRequest, setCsrfToken } from './client'
import { queryKeys } from './keys'
import type { AuthSession, LoginRequest, PasswordChange } from './types'

/** 当前会话；未登录（401）解析为 null，HTTP 429 等其它错误照常抛出。 */
export function useSession() {
  return useQuery({
    queryKey: queryKeys.session,
    queryFn: async (): Promise<AuthSession | null> => {
      try {
        const session = await apiRequest<AuthSession>('/auth/me')
        setCsrfToken(session.csrf_token)
        return session
      } catch (error) {
        if (error instanceof ApiError && error.status === 401) {
          return null
        }
        throw error
      }
    },
    retry: false,
  })
}

export function useLogin() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (values: LoginRequest) =>
      apiRequest<AuthSession>('/auth/login', { method: 'POST', json: values }),
    onSuccess: (session) => {
      setCsrfToken(session.csrf_token)
      queryClient.setQueryData(queryKeys.session, session)
    },
  })
}

export function useLogout() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => apiRequest<void>('/auth/logout', { method: 'POST' }),
    onSettled: () => {
      setCsrfToken(null)
      queryClient.setQueryData(queryKeys.session, null)
      queryClient.removeQueries({ queryKey: queryKeys.sources })
      queryClient.removeQueries({ queryKey: queryKeys.routings })
      queryClient.removeQueries({ queryKey: queryKeys.profiles })
      queryClient.removeQueries({ queryKey: queryKeys.rulesetsPending })
      queryClient.removeQueries({ queryKey: queryKeys.settings })
    },
  })
}

export function usePasswordChange() {
  return useMutation({
    mutationFn: (values: PasswordChange) =>
      apiRequest<void>('/auth/password', { method: 'POST', json: values }),
  })
}

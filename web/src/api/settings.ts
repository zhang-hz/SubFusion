import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from './client'
import { queryKeys } from './keys'
import type { Settings, SettingsPatch, TokenRotation } from './types'

export function useSettings(options?: { enabled?: boolean }) {
  return useQuery({
    queryKey: queryKeys.settings,
    queryFn: () => apiRequest<Settings>('/settings'),
    enabled: options?.enabled ?? true,
  })
}

export function useUpdateSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (patch: SettingsPatch) =>
      apiRequest<Settings>('/settings', { method: 'PUT', json: patch }),
    onSuccess: (settings) => {
      queryClient.setQueryData(queryKeys.settings, settings)
    },
  })
}

/** 轮换全局订阅 token；旧订阅/provider URL 立即失效。 */
export function useRotateSubscriptionToken() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      apiRequest<TokenRotation>('/subscription-token/rotate', { method: 'POST' }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.settings })
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })
}

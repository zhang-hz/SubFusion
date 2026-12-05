import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from './client'
import { queryKeys } from './keys'
import type {
  PreviewRequest,
  PreviewResult,
  Profile,
  ProfileInput,
  ProfileSummary,
  RefreshResult,
} from './types'

export function useProfiles() {
  return useQuery({
    queryKey: queryKeys.profiles,
    queryFn: () => apiRequest<ProfileSummary[]>('/profiles'),
  })
}

export function useProfile(id: string | undefined) {
  return useQuery({
    queryKey: queryKeys.profile(id ?? ''),
    queryFn: () => apiRequest<Profile>(`/profiles/${encodeURIComponent(id ?? '')}`),
    enabled: Boolean(id),
  })
}

export function useCreateProfile() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: ProfileInput) =>
      apiRequest<Profile>('/profiles', { method: 'POST', json: input }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })
}

export function useUpdateProfile(id: string | undefined) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: ProfileInput) =>
      apiRequest<Profile>(`/profiles/${encodeURIComponent(id ?? '')}`, {
        method: 'PATCH',
        json: input,
      }),
    onSuccess: (profile) => {
      queryClient.setQueryData(queryKeys.profile(id ?? ''), profile)
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })
}

export function useDeleteProfile() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<void>(`/profiles/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })
}

/** 生成预览不发布；可携带页面草稿 profile，省略 body 时使用已保存实体。 */
export function usePreviewProfile(id: string | undefined) {
  return useMutation({
    mutationFn: (request: PreviewRequest) =>
      apiRequest<PreviewResult>(`/profiles/${encodeURIComponent(id ?? '')}/preview`, {
        method: 'POST',
        json: request,
      }),
  })
}

/** 生成、校验、发布当前配置；失败仍返回 200 + diagnostics。 */
export function refreshProfileRequest(id: string): Promise<RefreshResult> {
  return apiRequest<RefreshResult>(`/profiles/${encodeURIComponent(id)}/refresh`, {
    method: 'POST',
  })
}

export function useRefreshProfile(id: string | undefined) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => refreshProfileRequest(id ?? ''),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.profile(id ?? '') })
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })
}

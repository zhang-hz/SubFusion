import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from './client'
import { queryKeys } from './keys'
import type {
  ProfileBasePatch,
  ProfileBaseView,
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
      // Raw 保存后同步 Base 视图缓存的 raw 值，并重新计算有效 DNS/GeoIP。
      queryClient.setQueryData<ProfileBaseView>(
        queryKeys.profileBase(id ?? ''),
        (previous) => (previous ? { ...previous, base: profile.base ?? '' } : previous),
      )
      void queryClient.invalidateQueries({ queryKey: queryKeys.profileBase(id ?? '') })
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

/** 读取 Profile Base：原始 YAML 覆盖 + 有效 DNS/GeoIP 配置 + 模板/内核默认。 */
export function useProfileBase(id: string | undefined) {
  return useQuery({
    queryKey: queryKeys.profileBase(id ?? ''),
    queryFn: () => apiRequest<ProfileBaseView>(`/profiles/${encodeURIComponent(id ?? '')}/base`),
    enabled: Boolean(id),
  })
}

/** 结构化保存 DNS/GeoIP；成功后同步 Base 与 Profile 缓存，Raw 页随之更新。 */
export function useUpdateProfileBase(id: string | undefined) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (patch: ProfileBasePatch) =>
      apiRequest<ProfileBaseView>(`/profiles/${encodeURIComponent(id ?? '')}/base`, {
        method: 'PATCH',
        json: patch,
      }),
    onSuccess: (view) => {
      queryClient.setQueryData(queryKeys.profileBase(id ?? ''), view)
      queryClient.setQueryData<Profile>(
        queryKeys.profile(id ?? ''),
        (previous) => (previous ? { ...previous, base: view.base } : previous),
      )
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })
}

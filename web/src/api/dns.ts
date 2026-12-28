import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from './client'
import { queryKeys } from './keys'
import type { DNSView, ProfileDNSUpdate } from './types'

/** 读取当前 Profile 的 DNS 模型、高级 DNS 有效值与派生/告警信息。 */
export function useProfileDns(id: string | undefined) {
  return useQuery({
    queryKey: queryKeys.profileDns(id ?? ''),
    queryFn: () => apiRequest<DNSView>(`/profiles/${encodeURIComponent(id ?? '')}/dns`),
    enabled: Boolean(id),
  })
}

/**
 * 保存完整 DNS 模型与高级 DNS 字段；成功后更新 DNS 视图缓存，并丢弃旧的
 * Profile/Base 缓存。后端保存模型时会把模型-owned 字段从 Base 移除，丢弃缓存
 * 可确保 Profile 编辑器、Raw Base 与 GeoIP 页下次读取时拿到新 Base，而不是
 * 15s staleTime 内的旧 Base。
 */
export function useUpdateProfileDns(id: string | undefined) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (update: ProfileDNSUpdate) =>
      apiRequest<DNSView>(`/profiles/${encodeURIComponent(id ?? '')}/dns`, {
        method: 'PUT',
        json: update,
      }),
    onSuccess: (view) => {
      queryClient.setQueryData(queryKeys.profileDns(id ?? ''), view)
      queryClient.removeQueries({ queryKey: queryKeys.profileBase(id ?? ''), exact: true })
      queryClient.removeQueries({ queryKey: queryKeys.profile(id ?? ''), exact: true })
    },
  })
}

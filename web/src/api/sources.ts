import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from './client'
import { queryKeys } from './keys'
import type { Source, SourceInput, SourceSummary, SourceTest } from './types'

export function useSources() {
  return useQuery({
    queryKey: queryKeys.sources,
    queryFn: () => apiRequest<SourceSummary[]>('/sources'),
  })
}

export function useSource(id: string | undefined) {
  return useQuery({
    queryKey: queryKeys.source(id ?? ''),
    queryFn: () => apiRequest<Source>(`/sources/${encodeURIComponent(id ?? '')}`),
    enabled: Boolean(id),
  })
}

export function useCreateSource() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: SourceInput) =>
      apiRequest<Source>('/sources', { method: 'POST', json: input }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.sources })
    },
  })
}

export function updateSourceRequest(id: string, input: SourceInput): Promise<Source> {
  return apiRequest<Source>(`/sources/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    json: input,
  })
}

export function useUpdateSource(id: string | undefined) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: SourceInput) => updateSourceRequest(id ?? '', input),
    onSuccess: (source) => {
      queryClient.setQueryData(queryKeys.source(id ?? ''), source)
      void queryClient.invalidateQueries({ queryKey: queryKeys.sources })
    },
  })
}

export function useDeleteSource() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<void>(`/sources/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.sources })
    },
  })
}

/** 用当前表单草稿测试拉取/解析，不落库；未保存状态也可执行。 */
export function useTestSource() {
  return useMutation({
    mutationFn: (input: SourceInput) =>
      apiRequest<SourceTest>('/sources/test', { method: 'POST', json: input }),
  })
}

/** 刷新已保存源的缓存并返回解析摘要。 */
export function useFetchSource() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<SourceTest>(`/sources/${encodeURIComponent(id)}/fetch`, { method: 'POST' }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.sources })
    },
  })
}

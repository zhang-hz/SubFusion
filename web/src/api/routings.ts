import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from './client'
import { queryKeys } from './keys'
import type {
  GroupTestRequest,
  GroupTestResult,
  ImportPreview,
  ImportPreviewRequest,
  Routing,
  RoutingCreate,
  RoutingPatch,
  RoutingSummary,
} from './types'

export function useRoutings() {
  return useQuery({
    queryKey: queryKeys.routings,
    queryFn: () => apiRequest<RoutingSummary[]>('/routings'),
  })
}

export function useRouting(id: string | undefined) {
  return useQuery({
    queryKey: queryKeys.routing(id ?? ''),
    queryFn: () => apiRequest<Routing>(`/routings/${encodeURIComponent(id ?? '')}`),
    enabled: Boolean(id),
  })
}

export function useCreateRouting() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: RoutingCreate) =>
      apiRequest<Routing>('/routings', { method: 'POST', json: input }),
    onSuccess: (routing, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.routings })
      if (input.routing_id) {
        queryClient.setQueryData(queryKeys.routing(input.routing_id), routing)
      }
    },
  })
}

export function useUpdateRouting(id: string | undefined) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (patch: RoutingPatch) =>
      apiRequest<Routing>(`/routings/${encodeURIComponent(id ?? '')}`, {
        method: 'PATCH',
        json: patch,
      }),
    onSuccess: (routing) => {
      queryClient.setQueryData(queryKeys.routing(id ?? ''), routing)
      void queryClient.invalidateQueries({ queryKey: queryKeys.routings })
    },
  })
}

export function useDeleteRouting() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<void>(`/routings/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.routings })
    },
  })
}

/** INI 导入预览：文本/JSON 走 application/json，zip/文件上传走 multipart。 */
export function useImportPreview() {
  return useMutation({
    mutationFn: (input: { json?: ImportPreviewRequest; formData?: FormData }) =>
      apiRequest<ImportPreview>('/routings/import/preview', {
        method: 'POST',
        json: input.json,
        formData: input.formData,
      }),
  })
}

/**
 * 从保存的 INI 来源重新拉取并生成 diff 预览；不修改 routing，确认仍走
 * POST /routings 的 {import_id, routing_id} 整体替换。
 */
export function useRefreshRouting(id: string | undefined) {
  return useMutation({
    mutationFn: () =>
      apiRequest<ImportPreview>(`/routings/${encodeURIComponent(id ?? '')}/refresh`, {
        method: 'POST',
      }),
  })
}

export function useTestGroup(id: string | undefined) {
  return useMutation({
    mutationFn: (request: GroupTestRequest) =>
      apiRequest<GroupTestResult>(`/routings/${encodeURIComponent(id ?? '')}/test-group`, {
        method: 'POST',
        json: request,
      }),
  })
}

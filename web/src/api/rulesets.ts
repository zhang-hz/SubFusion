import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from './client'
import { queryKeys } from './keys'
import type { RulesetDiff, RulesetPendingList } from './types'

export function usePendingRulesets() {
  return useQuery({
    queryKey: queryKeys.rulesetsPending,
    queryFn: () => apiRequest<RulesetPendingList>('/rulesets/pending'),
  })
}

export function useRulesetDiff(rulesetId: string | undefined) {
  return useQuery({
    queryKey: queryKeys.rulesetDiff(rulesetId ?? ''),
    queryFn: () =>
      apiRequest<RulesetDiff>(`/rulesets/${encodeURIComponent(rulesetId ?? '')}/diff`),
    enabled: Boolean(rulesetId),
  })
}

export function useApproveRuleset() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (rulesetId: string) =>
      apiRequest<void>(`/rulesets/${encodeURIComponent(rulesetId)}/approve`, { method: 'POST' }),
    onSuccess: (_result, rulesetId) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.rulesetsPending })
      void queryClient.invalidateQueries({ queryKey: queryKeys.rulesetDiff(rulesetId) })
    },
  })
}

export function useRejectRuleset() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (rulesetId: string) =>
      apiRequest<void>(`/rulesets/${encodeURIComponent(rulesetId)}/reject`, { method: 'POST' }),
    onSuccess: (_result, rulesetId) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.rulesetsPending })
      void queryClient.invalidateQueries({ queryKey: queryKeys.rulesetDiff(rulesetId) })
    },
  })
}

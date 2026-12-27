import type { Profile, ProfileInput } from '../api/types'

/** Profile 编辑器的本地草稿；Profile 编辑器与顶层 Base 配置页共用转换逻辑。 */
export interface ProfileDraft {
  name: string
  enabled: boolean
  sourceIds: string[]
  routingId: string | null
  outputMode: 'inline' | 'providers'
  providerInterval?: number
  providerHealthCheck: boolean
  base: string
}

/** 把服务端 Profile 映射为可编辑草稿。 */
export function profileToDraft(profile: Profile): ProfileDraft {
  const output = profile.output as
    | { mode?: string; provider?: { interval?: number; health_check?: boolean } }
    | undefined
  return {
    name: profile.name ?? '',
    enabled: profile.enabled ?? true,
    sourceIds: profile.source_ids ?? [],
    routingId: profile.routing_id ?? null,
    outputMode: output?.mode === 'providers' ? 'providers' : 'inline',
    providerInterval: output?.provider?.interval,
    providerHealthCheck: output?.provider?.health_check ?? false,
    base: profile.base ?? '',
  }
}

/** 把编辑器草稿转回 Profile 更新请求。 */
export function profileDraftToInput(draft: ProfileDraft): ProfileInput {
  const input: ProfileInput = {
    name: draft.name,
    source_ids: draft.sourceIds,
    routing_id: draft.routingId ?? '',
    base: draft.base,
    enabled: draft.enabled,
    output: { mode: draft.outputMode },
  }
  if (draft.outputMode === 'providers') {
    input.output = {
      mode: 'providers',
      provider: {
        interval: draft.providerInterval,
        health_check: draft.providerHealthCheck,
      },
    }
  }
  return input
}

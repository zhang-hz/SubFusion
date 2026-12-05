import type { BadgeProps, TagProps } from 'antd'

type BadgeStatus = NonNullable<BadgeProps['status']>

interface StatusMeta {
  status: BadgeStatus
  text: string
}

/** 源拉取状态（OpenAPI last_status）：ok/stale/error/never。 */
export function sourceStatusMeta(lastStatus: string | undefined): StatusMeta {
  switch (lastStatus) {
    case 'ok':
      return { status: 'success', text: '正常' }
    case 'stale':
      return { status: 'warning', text: '过期' }
    case 'error':
      return { status: 'error', text: '失败' }
    default:
      return { status: 'default', text: '未拉取' }
  }
}

export type SourceLocationKind = 'url' | 'content'

interface SourceKindMeta {
  kind: SourceLocationKind
  text: string
  color: TagProps['color']
}

/** 源位置类型：优先使用 API kind；旧响应按 url 是否为空回退到 content。 */
export function sourceKindMeta(kind: string | undefined, url?: string): SourceKindMeta {
  const resolved: SourceLocationKind =
    kind === 'url' || kind === 'content' ? kind : url ? 'url' : 'content'
  return resolved === 'url'
    ? { kind: 'url', text: '订阅链接', color: 'blue' }
    : { kind: 'content', text: '固定内容', color: 'green' }
}

/** 列表拉取状态：固定内容源没有刷新概念，显示“无需刷新”而不是 never。 */
export function sourceFetchStateMeta(
  kind: SourceLocationKind,
  lastStatus: string | undefined,
): StatusMeta {
  if (kind === 'content') {
    return { status: 'default', text: '无需刷新' }
  }
  return sourceStatusMeta(lastStatus)
}

/** profile 当前生成状态：published/failed/stale，或从未生成。 */
export function profileStatusMeta(status: string | undefined, stale: boolean): StatusMeta {
  if (stale) {
    return { status: 'warning', text: '已过期' }
  }
  switch (status) {
    case 'published':
      return { status: 'success', text: '已发布' }
    case 'failed':
      return { status: 'error', text: '生成失败' }
    case 'stale':
      return { status: 'warning', text: '已过期' }
    default:
      return { status: 'default', text: '未生成' }
  }
}

export function enabledMeta(enabled: boolean | undefined): StatusMeta {
  return enabled
    ? { status: 'success', text: '已启用' }
    : { status: 'default', text: '已停用' }
}

export function sourceFormatLabel(format: string | undefined): string {
  switch (format) {
    case 'yaml':
      return 'mihomo YAML'
    case 'links':
      return '分享链接'
    case 'auto':
      return '自动识别'
    default:
      return format ?? '未设置'
  }
}

export function outputModeLabel(mode: string | undefined): string {
  switch (mode) {
    case 'inline':
      return '内联'
    case 'providers':
      return 'Provider'
    default:
      return mode ?? '未设置'
  }
}

export const severityTagColor: Record<string, TagProps['color']> = {
  error: 'red',
  warning: 'gold',
}

export const deploymentRuleTags: string[] = ['GEOSITE', 'GEOIP', 'MATCH', 'FINAL']

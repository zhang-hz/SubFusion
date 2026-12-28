import type { ImportTree, Routing, Settings } from '../api/types'

/** redactedQueryMarker 与后端安全展示一致：查询参数已隐藏，只标记存在。 */
const redactedQueryMarker = '?<redacted>'

const httpSourcePattern = /^(https?):\/\/([^/?#]+)((?:\/[^?#]*)?)/i
const hostPortPattern = /^(?:\[[^\]]+\]|[^\s:/?#]+)(?::\d*)?$/i

/**
 * displayImportSourceReference 渲染一条 import_source 引用的安全展示：
 * HTTP(S) URL 只保留 scheme://host/path，隐藏账号、查询参数与 fragment，存在
 * 查询参数时以 ?<redacted> 标记；非 URL 引用（文件名、粘贴层标签）原样展示。
 * 后端已输出安全展示；前端再兜底一次，避免旧响应或回归把凭据带进页面。
 */
export function displayImportSourceReference(reference: string | undefined): string {
  const trimmed = (reference ?? '').trim()
  if (!trimmed) {
    return ''
  }
  const match = httpSourcePattern.exec(trimmed)
  if (!match) {
    // 形如 HTTP(S) 但无法解析的引用不展示，避免把可能含账号的文本当作文件名。
    return /^https?:\/\//i.test(trimmed) ? '' : trimmed
  }
  const scheme = match[1].toLowerCase()
  const authority = match[2]
  const path = match[3] ?? ''
  const host = authority.slice(authority.lastIndexOf('@') + 1)
  if (!host || !hostPortPattern.test(host)) {
    return ''
  }
  const rest = trimmed.slice(match[0].length)
  const query = rest.startsWith('?') ? rest.slice(1).split('#', 1)[0] : ''
  return `${scheme}://${host.toLowerCase()}${path}${query ? redactedQueryMarker : ''}`
}

/** ImportTreeStats 是一次同步重新遍历的导入树统计。 */
export interface ImportTreeStats {
  /** 整棵树（含根 entry）的节点总数。 */
  total: number
  entry: number
  layer: number
  fragment: number
  document: number
  /** source 为 url、需要从上游重新拉取的引用节点数。 */
  fetched: number
}

const emptyImportTreeStats: ImportTreeStats = {
  total: 0,
  entry: 0,
  layer: 0,
  fragment: 0,
  document: 0,
  fetched: 0,
}

/** summarizeImportTree 递归统计 ImportTree 的节点类型与远程拉取引用数。 */
export function summarizeImportTree(tree: ImportTree | undefined): ImportTreeStats {
  const stats: ImportTreeStats = { ...emptyImportTreeStats }
  if (!tree) {
    return stats
  }
  const visit = (node: ImportTree) => {
    stats.total += 1
    switch (node.kind) {
      case 'entry':
        stats.entry += 1
        break
      case 'layer':
        stats.layer += 1
        break
      case 'fragment':
        stats.fragment += 1
        break
      case 'document':
      default:
        stats.document += 1
        break
    }
    if (node.source === 'url') {
      stats.fetched += 1
    }
    for (const child of node.children ?? []) {
      visit(child)
    }
  }
  visit(tree)
  return stats
}

/** treeTraversalHeadline 生成本次同步无变化时的明确遍历说明。 */
export function treeTraversalHeadline(stats: ImportTreeStats): string {
  if (stats.total <= 0) {
    return '已重新遍历导入树，上游内容与当前 routing 一致'
  }
  return `已重新遍历 ${stats.total} 个导入节点，上游内容与当前 routing 一致`
}

/**
 * mirrorMayCacheUpdates 判断当前设置是否启用了 GitHub 镜像。前缀为空时功能
 * 关闭；范围缺失按内置默认启用，显式空数组表示全部不替换。
 */
export function mirrorMayCacheUpdates(settings: Settings | undefined): boolean {
  if (!settings?.github_mirror_prefix) {
    return false
  }
  const targets = settings.github_mirror_targets
  return targets === undefined || targets.length > 0
}

/** syncUnavailableReason 返回同步入口不可用或可用时的中文说明。 */
export function syncUnavailableReason(routing: Routing): string {
  const source = routing.import_source
  if (!source) {
    return '原生 routing 没有 INI 同步来源'
  }
  if (!source.refreshable) {
    return source.reason ? `不可同步：${source.reason}` : '保存的导入来源不可刷新'
  }
  return '重新拉取保存的 INI 来源并查看 diff'
}

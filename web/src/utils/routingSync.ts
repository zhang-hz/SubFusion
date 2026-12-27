import type { Routing } from '../api/types'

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

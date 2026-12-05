import type { ImportDiff } from '../api/types'

export const diffKinds = [
  { key: 'groups', label: '组' },
  { key: 'rulesets', label: '规则集' },
  { key: 'rules', label: '规则' },
  { key: 'compile_options', label: '编译选项' },
  { key: 'node_ops', label: '节点操作' },
] as const

export const diffKindLabels: Record<string, string> = Object.fromEntries(
  diffKinds.map((item) => [item.key, item.label]),
)

export const diffOpLabels: Record<string, { label: string; color: string }> = {
  add: { label: '新增', color: 'green' },
  remove: { label: '删除', color: 'red' },
  modify: { label: '修改', color: 'gold' },
}

/** summarizeDiff 把差异汇总成一行中文，供提交确认展示。 */
export function summarizeDiff(diff: ImportDiff): string {
  const total = diff.summary.total
  if (!total) {
    return diff.changed ? '有差异' : '无差异'
  }
  const parts: string[] = []
  if (total.added) {
    parts.push(`新增 ${total.added}`)
  }
  if (total.removed) {
    parts.push(`删除 ${total.removed}`)
  }
  if (total.modified) {
    parts.push(`修改 ${total.modified}`)
  }
  if (total.reordered) {
    parts.push('顺序变化')
  }
  return parts.length ? parts.join('，') : '无差异'
}

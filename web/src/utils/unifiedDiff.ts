interface ParsedUnifiedDiff {
  original: string
  modified: string
}

/**
 * 管理 API 只返回 unified_diff；MergeView 需要两份文档，因此按 hunk 行前缀
 * 还原 approved 与 pending 文本。没有 hunk/变更行时返回 null，调用方回退为只读 diff。
 */
export function parseUnifiedDiff(diff: string): ParsedUnifiedDiff | null {
  const original: string[] = []
  const modified: string[] = []
  let sawChange = false
  for (const line of diff.split('\n')) {
    if (line.startsWith('@@')) {
      sawChange = true
      continue
    }
    if (line.startsWith('---') || line.startsWith('+++')) {
      continue
    }
    if (line.startsWith('+')) {
      modified.push(line.slice(1))
      sawChange = true
      continue
    }
    if (line.startsWith('-')) {
      original.push(line.slice(1))
      sawChange = true
      continue
    }
    if (line.startsWith(' ') || line === '') {
      const content = line.startsWith(' ') ? line.slice(1) : line
      original.push(content)
      modified.push(content)
    }
  }
  if (!sawChange) {
    return null
  }
  return { original: original.join('\n'), modified: modified.join('\n') }
}

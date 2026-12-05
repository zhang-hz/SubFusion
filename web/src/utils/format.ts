const dateTimeFormatter = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
})

/** API 时间戳为 ISO 字符串；缺失或非法时返回占位符，不猜测时间。 */
export function formatDateTime(value: string | undefined | null): string {
  if (!value) {
    return '—'
  }
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) {
    return value
  }
  return dateTimeFormatter.format(date)
}

export function formatBytes(value: number | undefined | null): string {
  if (value === undefined || value === null) {
    return '—'
  }
  if (value < 1024) {
    return `${value} B`
  }
  const units = ['KB', 'MB', 'GB']
  let size = value / 1024
  let unitIndex = 0
  while (size >= 1024 && unitIndex < units.length - 1) {
    size /= 1024
    unitIndex += 1
  }
  return `${size.toFixed(1)} ${units[unitIndex]}`
}

/** 源摘要只返回 url；列表用 host 做位置标识，本地内容单独标注。 */
export function hostOfUrl(url: string | undefined): string {
  if (!url) {
    return '本地内容'
  }
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

/** 只允许 http/https 的展示链接；其它协议不生成可点击链接。 */
export function isHttpUrl(value: string | undefined): boolean {
  if (!value) {
    return false
  }
  try {
    const parsed = new URL(value)
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
  } catch {
    return false
  }
}

/** 关闭浏览器标签/刷新时的未保存提示依赖 beforeunload，只能返回固定文案。 */
export function beforeUnloadMessage(): string {
  return '有未保存的修改，确定离开？'
}

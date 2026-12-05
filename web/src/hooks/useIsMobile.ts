import { Grid } from 'antd'

/**
 * 桌面优先：只有断点明确报告未达到 md 时才视为窄屏。
 * 断点尚未测量（例如非浏览器环境）时返回 false，避免首帧闪烁并隐藏编辑器。
 */
export function useIsMobile(): boolean {
  const screens = Grid.useBreakpoint()
  return screens.md === false
}

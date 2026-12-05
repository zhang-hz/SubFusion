import { useState } from 'react'
import { CodeEditor } from './CodeEditor'

interface SourceContentEditorProps {
  /** 已保存或已输入正文；状态只在挂载时读取，父组件用 key 控制重置。 */
  initialValue: string
  ariaLabel?: string
  height?: string
  onChange?: (value: string) => void
  onDirty?: () => void
}

/**
 * 固定内容正文编辑器：CodeMirror 自管输入状态，只把最新值交给父组件 ref，
 * 不把每次按键写进 AntD Form 或页面 state（那会触发整页重渲染）。
 */
export function SourceContentEditor({
  initialValue,
  ariaLabel,
  height,
  onChange,
  onDirty,
}: SourceContentEditorProps) {
  const [value, setValue] = useState(initialValue)

  const handleChange = (next: string) => {
    setValue(next)
    onChange?.(next)
    onDirty?.()
  }

  return (
    <CodeEditor
      value={value}
      language="yaml"
      onChange={handleChange}
      ariaLabel={ariaLabel ?? '源内容'}
      height={height ?? '22rem'}
    />
  )
}

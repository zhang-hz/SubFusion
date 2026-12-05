import { useEffect, useRef } from 'react'
import { basicSetup } from 'codemirror'
import { EditorState, type Extension } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import { yaml } from '@codemirror/lang-yaml'
import { json } from '@codemirror/lang-json'
import { oneDark } from '@codemirror/theme-one-dark'
import { useAppStore } from '../store/app'

export type CodeLanguage = 'yaml' | 'json'

interface CodeEditorProps {
  value: string
  language?: CodeLanguage
  readOnly?: boolean
  onChange?: (value: string) => void
  ariaLabel?: string
}

/** CodeMirror 仅用于 YAML/JSON 编辑与只读查看；主题使用官方默认与 oneDark。 */
export function CodeEditor({
  value,
  language = 'yaml',
  readOnly = false,
  onChange,
  ariaLabel,
}: CodeEditorProps) {
  const containerRef = useRef<HTMLDivElement>(null)
  const viewRef = useRef<EditorView | null>(null)
  const onChangeRef = useRef(onChange)
  const valueRef = useRef(value)
  const dark = useAppStore((state) => state.theme === 'dark')

  useEffect(() => {
    onChangeRef.current = onChange
  }, [onChange])

  // 先同步最新值，再在下方重建视图时读到它；视图存在时用事务更新文档，避免重建丢失光标。
  useEffect(() => {
    valueRef.current = value
    const view = viewRef.current
    if (!view) {
      return
    }
    const current = view.state.doc.toString()
    if (current !== value) {
      view.dispatch({ changes: { from: 0, to: current.length, insert: value } })
    }
  }, [value])

  useEffect(() => {
    const parent = containerRef.current
    if (!parent) {
      return
    }
    const extensions: Extension[] = [
      basicSetup,
      language === 'yaml' ? yaml() : json(),
      EditorView.lineWrapping,
      EditorState.readOnly.of(readOnly),
      EditorView.editable.of(!readOnly),
      EditorView.updateListener.of((update) => {
        if (update.docChanged) {
          onChangeRef.current?.(update.state.doc.toString())
        }
      }),
    ]
    if (dark) {
      extensions.push(oneDark)
    }
    if (ariaLabel) {
      extensions.push(EditorView.contentAttributes.of({ 'aria-label': ariaLabel }))
    }
    const view = new EditorView({
      state: EditorState.create({ doc: valueRef.current, extensions }),
      parent,
    })
    viewRef.current = view
    return () => {
      view.destroy()
      viewRef.current = null
    }
  }, [language, readOnly, dark, ariaLabel])

  return <div ref={containerRef} />
}

import { useEffect, useMemo, useRef } from 'react'
import { basicSetup } from 'codemirror'
import { EditorState, type Extension } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import { MergeView } from '@codemirror/merge'
import { yaml } from '@codemirror/lang-yaml'
import { json } from '@codemirror/lang-json'
import { oneDark } from '@codemirror/theme-one-dark'
import { useAppStore } from '../store/app'
import { parseUnifiedDiff } from '../utils/unifiedDiff'
import { CodeEditor, type CodeLanguage } from './CodeEditor'


function buildExtensions(language: CodeLanguage, dark: boolean): Extension[] {
  const extensions: Extension[] = [
    basicSetup,
    language === 'yaml' ? yaml() : json(),
    EditorState.readOnly.of(true),
    EditorView.editable.of(false),
    EditorView.lineWrapping,
  ]
  if (dark) {
    extensions.push(oneDark)
  }
  return extensions
}

interface MergeEditorProps {
  original: string
  modified: string
  language: CodeLanguage
}

function MergeEditor({ original, modified, language }: MergeEditorProps) {
  const containerRef = useRef<HTMLDivElement>(null)
  const dark = useAppStore((state) => state.theme === 'dark')

  useEffect(() => {
    const parent = containerRef.current
    if (!parent) {
      return
    }
    const extensions = buildExtensions(language, dark)
    const view = new MergeView({
      a: { doc: original, extensions },
      b: { doc: modified, extensions },
      parent,
      highlightChanges: true,
      gutter: true,
      collapseUnchanged: { margin: 2, minSize: 4 },
    })
    return () => {
      view.destroy()
    }
  }, [original, modified, language, dark])

  return <div ref={containerRef} role="group" aria-label="规则集差异" />
}

interface CodeDiffProps {
  diff: string
  language?: CodeLanguage
}

/** 规则集 approved/pending diff：能解析为两份文档时用官方 MergeView，否则只读展示。 */
export function CodeDiff({ diff, language = 'yaml' }: CodeDiffProps) {
  const parsed = useMemo(() => parseUnifiedDiff(diff), [diff])
  if (!parsed) {
    return <CodeEditor value={diff} language={language} readOnly ariaLabel="差异文本" />
  }
  return <MergeEditor {...parsed} language={language} />
}

import { useEffect } from 'react'
import { App as AntdApp } from 'antd'
import { useBlocker } from 'react-router'
import { beforeUnloadMessage } from '../utils/format'

/**
 * 编辑页的本地草稿保护：页面内导航由 data router blocker 拦截并弹确认，
 * 关闭/刷新标签页由 beforeunload 兜底。只在 dirty 时生效。
 */
export function useUnsavedGuard(dirty: boolean): void {
  const blocker = useBlocker(dirty)
  const { modal } = AntdApp.useApp()

  useEffect(() => {
    if (!dirty) {
      return
    }
    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = beforeUnloadMessage()
    }
    window.addEventListener('beforeunload', handleBeforeUnload)
    return () => {
      window.removeEventListener('beforeunload', handleBeforeUnload)
    }
  }, [dirty])

  useEffect(() => {
    if (blocker.state !== 'blocked') {
      return
    }
    modal.confirm({
      title: '离开当前页面？',
      content: '当前页面有未保存的修改，离开后将丢失。',
      okText: '放弃修改并离开',
      cancelText: '留在本页',
      onOk: () => {
        blocker.proceed()
      },
      onCancel: () => {
        blocker.reset()
      },
    })
  }, [blocker, modal])
}

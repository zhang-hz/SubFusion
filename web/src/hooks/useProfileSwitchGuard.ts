import { useEffect } from 'react'
import { App as AntdApp } from 'antd'

/** 当前页面注册的 Profile 切换守卫；返回 false 表示取消切换。 */
type ProfileSwitchGuard = (nextProfileId: string) => Promise<boolean>

let activeGuard: ProfileSwitchGuard | null = null

/** 顶部 Profile Select 在写入新 Profile 前调用；无守卫或未拦截时允许切换。 */
export async function confirmProfileSwitch(nextProfileId: string): Promise<boolean> {
  if (!activeGuard) {
    return true
  }
  return activeGuard(nextProfileId)
}

/**
 * 依赖全局当前 Profile 的编辑页在存在未保存修改（或正在保存）时调用：顶部
 * Profile Select 切换前弹确认，取消则保持当前 Profile，避免静默丢弃草稿或
 * 让保存结果落到错误的上下文。
 */
export function useProfileSwitchGuard(dirty: boolean, pending = false): void {
  const { modal } = AntdApp.useApp()

  useEffect(() => {
    if (!dirty && !pending) {
      return
    }
    const guard: ProfileSwitchGuard = () =>
      new Promise((resolve) => {
        modal.confirm({
          title: pending && !dirty ? '保存中切换 Profile？' : '切换 Profile？',
          content:
            pending && !dirty
              ? '当前页面的保存仍在进行；切换后保存结果不会显示在新 Profile 页面，但已提交的修改仍会写入原 Profile。'
              : '当前页面有未保存的修改，切换 Profile 后将丢失。',
          okText: pending && !dirty ? '仍然切换' : '放弃修改并切换',
          cancelText: '留在当前 Profile',
          onOk: () => resolve(true),
          onCancel: () => resolve(false),
        })
      })
    activeGuard = guard
    return () => {
      if (activeGuard === guard) {
        activeGuard = null
      }
    }
  }, [dirty, pending, modal])
}

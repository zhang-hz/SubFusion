import { create } from 'zustand'
import { persist } from 'zustand/middleware'

export type ThemeMode = 'light' | 'dark'

interface AppState {
  theme: ThemeMode
  /** 顶部 Profile Select 的全局上下文；空串表示未选择。 */
  currentProfileId: string | null
  setTheme: (theme: ThemeMode) => void
  toggleTheme: () => void
  setCurrentProfileId: (id: string | null) => void
}

/** 全局 UI 状态只包含主题与当前 profile，服务端状态全部由 TanStack Query 管理。 */
export const useAppStore = create<AppState>()(
  persist(
    (set) => ({
      theme: 'light',
      currentProfileId: null,
      setTheme: (theme) => set({ theme }),
      toggleTheme: () => set((state) => ({ theme: state.theme === 'light' ? 'dark' : 'light' })),
      setCurrentProfileId: (id) => set({ currentProfileId: id }),
    }),
    {
      name: 'subfusion-ui',
      partialize: (state) => ({ theme: state.theme, currentProfileId: state.currentProfileId }),
    },
  ),
)

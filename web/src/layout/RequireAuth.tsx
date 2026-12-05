import { Navigate, Outlet, useLocation } from 'react-router'
import { useSession } from '../api/auth'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'

/** 所有管理页面都要求已登录会话；401 交给登录页，网络错误按真实错误展示。 */
export function RequireAuth() {
  const location = useLocation()
  const session = useSession()

  if (session.isPending) {
    return <LoadingBlock tip="正在确认登录状态" />
  }
  if (session.isError) {
    return (
      <ErrorAlert
        error={session.error}
        title="会话状态查询失败"
        onRetry={() => {
          void session.refetch()
        }}
      />
    )
  }
  if (!session.data) {
    return (
      <Navigate
        to="/login"
        replace
        state={{ from: `${location.pathname}${location.search}` }}
      />
    )
  }
  return <Outlet />
}

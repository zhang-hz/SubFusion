import { createBrowserRouter, type RouteObject } from 'react-router'
import { AppLayout } from './layout/AppLayout'
import { RequireAuth } from './layout/RequireAuth'
import { LoginPage } from './pages/LoginPage'
import { NotFoundPage } from './pages/NotFoundPage'
import { OverviewPage } from './pages/OverviewPage'
import { DnsConfigPage } from './pages/DnsConfigPage'
import { GeoIPConfigPage } from './pages/ProfileBaseConfigPage'
import { ProfileEditorPage } from './pages/ProfileEditorPage'
import { ProfilePreviewPage } from './pages/ProfilePreviewPage'
import { ProfileValidatePage } from './pages/ProfileValidatePage'
import { ProfilesPage } from './pages/ProfilesPage'
import { RoutingEditorPage } from './pages/RoutingEditorPage'
import { RoutingImportPage } from './pages/RoutingImportPage'
import { RoutingListPage } from './pages/RoutingListPage'
import { SettingsPage } from './pages/SettingsPage'
import { SourceDetailPage } from './pages/SourceDetailPage'
import { SourcesPage } from './pages/SourcesPage'
import { SubscriptionsPage } from './pages/SubscriptionsPage'

/** 页面路由即 URL；登录页独立，其余页面在 RequireAuth + AppLayout 之下。 */
export const appRoutes: RouteObject[] = [
  { path: '/login', element: <LoginPage /> },
  {
    element: <RequireAuth />,
    children: [
      {
        element: <AppLayout />,
        children: [
          { index: true, element: <OverviewPage /> },
          { path: 'sources', element: <SourcesPage /> },
          { path: 'sources/:id', element: <SourceDetailPage /> },
          { path: 'routing', element: <RoutingListPage /> },
          { path: 'routing/import', element: <RoutingImportPage /> },
          { path: 'routing/:id', element: <RoutingEditorPage /> },
          { path: 'profiles', element: <ProfilesPage /> },
          { path: 'profiles/:id', element: <ProfileEditorPage /> },
          { path: 'profiles/:id/preview', element: <ProfilePreviewPage /> },
          { path: 'profiles/:id/validate', element: <ProfileValidatePage /> },
          { path: 'dns', element: <DnsConfigPage /> },
          { path: 'geoip', element: <GeoIPConfigPage /> },
          { path: 'subscriptions', element: <SubscriptionsPage /> },
          { path: 'settings', element: <SettingsPage /> },
          { path: '*', element: <NotFoundPage /> },
        ],
      },
    ],
  },
]

export function createAppRouter() {
  return createBrowserRouter(appRoutes)
}

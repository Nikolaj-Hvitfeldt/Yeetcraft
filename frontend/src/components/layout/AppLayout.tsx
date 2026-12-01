import { Outlet, useLocation } from 'react-router-dom'
import { cn } from '../../utils/cn'
import { ConnectionStatusBanner } from '../ConnectionStatusBanner'
import { ConnectionStatusProvider } from '../ConnectionStatusProvider'
import { ErrorBoundary } from '../ErrorBoundary'

const APP_LAYOUT_CONTENT_CLASS = 'mx-auto flex w-full max-w-[1280px] flex-col px-2xl py-2xl'

export function AppLayout() {
  const location = useLocation()
  const { pathname } = location
  const isHome = /^\/[^/]+$/.test(pathname)

  return (
    <ConnectionStatusProvider>
      <div className={cn('app-page-backdrop min-h-screen bg-background-app')}>
        <ConnectionStatusBanner />
        <main className={cn(APP_LAYOUT_CONTENT_CLASS, isHome && 'min-h-screen')}>
          {/* Route errors (e.g. a missing lazy chunk) stay inside the content area
              and clear on the next navigation. */}
          <ErrorBoundary resetKey={location.key} variant="content">
            <Outlet />
          </ErrorBoundary>
        </main>
      </div>
    </ConnectionStatusProvider>
  )
}

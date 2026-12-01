import { Suspense } from 'react'
import { Routes, Route } from 'react-router-dom'
import { ThemeProvider } from './hooks'
import { ErrorBoundary } from './components/ErrorBoundary'
import { LoadingSpinner } from './components/LoadingSpinner'
import { AppLayout } from './components/layout/AppLayout'
import { HomePage } from './components/home'
import { RootRedirect } from './components/routing/RootRedirect'
import { lazyWithReload } from './components/routing/lazy-with-reload'
import { ScrollToTop } from './components/routing/ScrollToTop'
import { AppUpdatePrompt } from './components/AppUpdatePrompt'
import { REVIEW_PATH } from './utils/routes'

const PlayerProfile = lazyWithReload(() =>
  import('./components/profile').then((module) => ({ default: module.PlayerProfile })),
)
const ReviewPage = lazyWithReload(() =>
  import('./components/review').then((module) => ({ default: module.ReviewPage })),
)
const DungeonDetail = lazyWithReload(() =>
  import('./components/dungeon').then((module) => ({ default: module.DungeonDetail })),
)
const ActivityPage = lazyWithReload(() =>
  import('./components/activity').then((module) => ({ default: module.ActivityPage })),
)

function RouteFallback() {
  return <LoadingSpinner />
}

/**
 * Main application component with routing, error boundary, and theme.
 */
export function App() {
  return (
    <ThemeProvider>
      <ErrorBoundary>
        <ScrollToTop />
        <AppUpdatePrompt />
        <Routes>
          <Route element={<AppLayout />}>
            <Route path="/" element={<RootRedirect />} />
            <Route
              path={REVIEW_PATH}
              element={
                <Suspense fallback={<RouteFallback />}>
                  <ReviewPage />
                </Suspense>
              }
            />
            <Route
              path="/:seasonSlug/player/:playerSlug"
              element={
                <Suspense fallback={<RouteFallback />}>
                  <PlayerProfile />
                </Suspense>
              }
            />
            <Route
              path="/:seasonSlug/dungeon/:dungeonSlug"
              element={
                <Suspense fallback={<RouteFallback />}>
                  <DungeonDetail />
                </Suspense>
              }
            />
            <Route
              path="/:seasonSlug/deaths"
              element={
                <Suspense fallback={<RouteFallback />}>
                  <ActivityPage view="deaths" />
                </Suspense>
              }
            />
            <Route
              path="/:seasonSlug/runs"
              element={
                <Suspense fallback={<RouteFallback />}>
                  <ActivityPage view="runs" />
                </Suspense>
              }
            />
            <Route path="/:seasonSlug" element={<HomePage />} />
          </Route>
        </Routes>
      </ErrorBoundary>
    </ThemeProvider>
  )
}

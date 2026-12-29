import { lazy, Suspense } from 'react'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { ErrorBoundary } from './components/ErrorBoundary'
import { RequireAuth } from './components/RequireAuth'
import { AppShell } from './layout/AppShell'

// Eager — small pages, needed on first load
import { HomePage } from './pages/HomePage'
import { LoginPage } from './pages/LoginPage'
import { SignupPage } from './pages/SignupPage'
import { OnboardingPage } from './pages/OnboardingPage'
import { DashboardPage } from './pages/DashboardPage'
import { NotificationInboxPage } from './pages/NotificationInboxPage'

// Lazy — loaded when first visited
const ReportsPage = lazy(() => import('./pages/ReportsPage').then((m) => ({ default: m.ReportsPage })))
const ReportDetailPage = lazy(() => import('./pages/ReportDetailPage').then((m) => ({ default: m.ReportDetailPage })))
const HealthTimelinePage = lazy(() => import('./pages/HealthTimelinePage').then((m) => ({ default: m.HealthTimelinePage })))
const FamilyPage = lazy(() => import('./pages/FamilyPage').then((m) => ({ default: m.FamilyPage })))

const SettingsPage = lazy(() => import('./pages/SettingsPage').then((m) => ({ default: m.SettingsPage })))
const NotificationSettingsPage = lazy(() => import('./pages/NotificationSettingsPage').then((m) => ({ default: m.NotificationSettingsPage })))
const PrivacyPage = lazy(() => import('./pages/PrivacyPage').then((m) => ({ default: m.PrivacyPage })))
const SubscriptionPage = lazy(() => import('./pages/SubscriptionPage').then((m) => ({ default: m.SubscriptionPage })))
const BiomarkerLibraryPage = lazy(() => import('./pages/BiomarkerLibraryPage').then((m) => ({ default: m.BiomarkerLibraryPage })))
const InsightsPage = lazy(() => import('./pages/InsightsPage').then((m) => ({ default: m.InsightsPage })))

// Dev-only — lazy so it never lands in the production bundle
const DevLogsPage = import.meta.env.DEV
  ? lazy(() => import('./pages/DevLogsPage'))
  : null

function PageSkeleton() {
  return (
    <div className="flex-1 h-screen overflow-y-auto px-6 py-8 space-y-4 animate-pulse">
      <div className="h-12 bg-surface-container rounded-xl w-64" />
      <div className="h-4 bg-surface-container rounded w-48" />
      <div className="grid grid-cols-4 gap-4 mt-8">
        {Array.from({ length: 4 }).map((_, i) => (
          <div key={i} className="h-32 bg-surface-container rounded-xl" />
        ))}
      </div>
    </div>
  )
}

export default function App() {
  return (
    <ErrorBoundary>
      <BrowserRouter>
        <Routes>
          {/* Public */}
          <Route path="/" element={<HomePage />} />
          <Route path="/login" element={<LoginPage />} />
          <Route path="/signup" element={<SignupPage />} />
          <Route path="/onboarding" element={<OnboardingPage />} />

          {/* Protected — AppShell layout */}
          <Route element={<RequireAuth><AppShell /></RequireAuth>}>
            <Route path="/dashboard" element={<DashboardPage />} />
            <Route path="/reports" element={
              <Suspense fallback={<PageSkeleton />}><ReportsPage /></Suspense>
            } />
            <Route path="/reports/:id" element={
              <Suspense fallback={<PageSkeleton />}><ReportDetailPage /></Suspense>
            } />
            <Route path="/timeline" element={
              <Suspense fallback={<PageSkeleton />}><HealthTimelinePage /></Suspense>
            } />
            <Route path="/family" element={
              <Suspense fallback={<PageSkeleton />}><FamilyPage /></Suspense>
            } />
            <Route path="/biomarkers" element={
              <Suspense fallback={<PageSkeleton />}><BiomarkerLibraryPage /></Suspense>
            } />
            <Route path="/insights" element={
              <Suspense fallback={<PageSkeleton />}><InsightsPage /></Suspense>
            } />
            <Route path="/notifications" element={<NotificationInboxPage />} />
            <Route path="/settings" element={
              <Suspense fallback={<PageSkeleton />}><SettingsPage /></Suspense>
            } />
            <Route path="/settings/notifications" element={
              <Suspense fallback={<PageSkeleton />}><NotificationSettingsPage /></Suspense>
            } />
            <Route path="/settings/privacy" element={
              <Suspense fallback={<PageSkeleton />}><PrivacyPage /></Suspense>
            } />
            <Route path="/settings/subscription" element={
              <Suspense fallback={<PageSkeleton />}><SubscriptionPage /></Suspense>
            } />
            {import.meta.env.DEV && DevLogsPage && (
              <Route path="/dev/logs" element={
                <Suspense fallback={<PageSkeleton />}><DevLogsPage /></Suspense>
              } />
            )}
          </Route>

          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </BrowserRouter>
    </ErrorBoundary>
  )
}

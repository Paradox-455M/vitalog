import { Link, useLocation } from 'react-router-dom'

const SETTINGS_NAV = [
  { path: '/settings', label: 'Profile', icon: 'account_circle' },
  { path: '/settings/notifications', label: 'Notifications', icon: 'notifications' },
  { path: '/settings/privacy', label: 'Privacy', icon: 'lock' },
  { path: '/settings/subscription', label: 'Subscription', icon: 'payments' },
]

interface SettingsLayoutProps {
  title: string
  children: React.ReactNode
}

export function SettingsLayout({ title, children }: SettingsLayoutProps) {
  const location = useLocation()

  return (
    <div className="min-h-screen bg-surface">
      {/* Sticky header; left padding on small screens clears the menu button */}
      <header className="bg-surface/70 backdrop-blur-md sticky top-0 z-40 flex items-center pl-16 pr-4 lg:px-8 h-16 w-full border-b border-outline-variant/20">
        <span className="font-serif text-xl font-bold text-primary truncate">{title}</span>
      </header>

      {/* Page body with sidebar */}
      <div className="max-w-6xl mx-auto px-4 py-6 lg:px-8 lg:py-10">
        <div className="flex flex-col lg:flex-row gap-6 lg:gap-8 lg:items-start">
          {/* Sidebar sub-nav — sticky so Back to Dashboard stays visible while main scrolls */}
          <aside className="w-full lg:w-56 shrink-0 lg:sticky lg:top-24 lg:z-30 lg:self-start">
            <nav className="flex gap-1 overflow-x-auto lg:block lg:space-y-1">
              {SETTINGS_NAV.map((item) => {
                const isActive = location.pathname === item.path
                return (
                  <Link
                    key={item.path}
                    to={item.path}
                    className={`flex shrink-0 items-center gap-3 px-4 py-3 rounded-lg text-sm font-medium transition-colors ${
                      isActive
                        ? 'bg-primary text-white'
                        : 'text-on-surface-variant hover:bg-surface-container hover:text-on-surface'
                    }`}
                  >
                    <span className="material-symbols-outlined text-xl">{item.icon}</span>
                    {item.label}
                  </Link>
                )
              })}
            </nav>

            {/* Back to app link */}
            <div className="mt-3 lg:mt-8 lg:pt-8 lg:border-t border-outline-variant/20">
              <Link
                to="/dashboard"
                className="flex items-center gap-2 text-sm text-on-surface-variant hover:text-primary transition-colors"
              >
                <span className="material-symbols-outlined text-lg">arrow_back</span>
                Back to Dashboard
              </Link>
            </div>
          </aside>

          {/* Main content */}
          <div className="w-full lg:flex-1 min-w-0">
            {children}
          </div>
        </div>
      </div>
    </div>
  )
}

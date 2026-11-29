import ReactDOM from 'react-dom/client'
import { QueryClientProvider } from '@tanstack/react-query'
import { ReactQueryDevtools } from '@tanstack/react-query-devtools'
import App from './App'
import { queryClient } from './lib/query-client'
import { installModifierHints } from './lib/modifier-hints'
import { installSpinnerPhaseSync } from './lib/spinner-phase-sync'
import { isRemoteOnlyShell } from './lib/environment'
import { bootstrapMobileRemotes } from './lib/mobile-bootstrap'
import { selectLocalConnectionForNativeClient } from './lib/remote-connections'

function boot(): void {
  selectLocalConnectionForNativeClient(
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    typeof (window as any).__TAURI_INTERNALS__?.invoke === 'function' &&
      !isRemoteOnlyShell()
  )

  installModifierHints()
  installSpinnerPhaseSync()

  ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
    <QueryClientProvider client={queryClient}>
      <App />
      {import.meta.env.DEV && <ReactQueryDevtools initialIsOpen={false} />}
    </QueryClientProvider>
  )
}

if (isRemoteOnlyShell()) {
  void bootstrapMobileRemotes().finally(boot)
} else {
  boot()
}

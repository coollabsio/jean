import ReactDOM from 'react-dom/client'
import { PersistQueryClientProvider } from '@tanstack/react-query-persist-client'
import { ReactQueryDevtools } from '@tanstack/react-query-devtools'
import App from './App'
import { queryClient } from './lib/query-client'
import { queryPersistOptions } from './lib/query-persistence'
import { installModifierHints } from './lib/modifier-hints'
import { installSpinnerPhaseSync } from './lib/spinner-phase-sync'
import { selectLocalConnectionForNativeClient } from './lib/remote-connections'
import { hasNativeBridge } from './lib/native-bridge'

selectLocalConnectionForNativeClient(hasNativeBridge())

installModifierHints()
installSpinnerPhaseSync()

ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
  <PersistQueryClientProvider
    client={queryClient}
    persistOptions={queryPersistOptions()}
  >
    <App />
    {import.meta.env.DEV && <ReactQueryDevtools initialIsOpen={false} />}
  </PersistQueryClientProvider>
)

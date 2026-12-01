import { useState, type ReactNode } from 'react'
import { PersistQueryClientProvider } from '@tanstack/react-query-persist-client'
import type { QueryClient } from '@tanstack/react-query'
import { queryPersistOptions } from '../lib/query-persistence'
import { QueryRestoreContext } from '../hooks/query-restore-context'
import { OnlineStatusProvider } from './OnlineStatusProvider'
import { WriteOutboxSyncListener } from './WriteOutboxSyncListener'

type QueryAppProvidersProps = {
  client: QueryClient
  children: ReactNode
}

export function QueryAppProviders({ client, children }: QueryAppProvidersProps) {
  const [isRestoring, setIsRestoring] = useState(true)

  return (
    <QueryRestoreContext.Provider value={isRestoring}>
      <OnlineStatusProvider>
        <PersistQueryClientProvider
          client={client}
          persistOptions={queryPersistOptions}
          onSuccess={() => setIsRestoring(false)}
          onError={() => {
            if (import.meta.env.DEV) {
              console.warn('[YeetCraft] Failed to restore persisted query cache.')
            }
            setIsRestoring(false)
          }}
        >
          <WriteOutboxSyncListener />
          {children}
        </PersistQueryClientProvider>
      </OnlineStatusProvider>
    </QueryRestoreContext.Provider>
  )
}

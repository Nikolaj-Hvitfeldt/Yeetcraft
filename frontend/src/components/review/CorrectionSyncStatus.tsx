import type { ReactNode } from 'react'
import type { CorrectDeathEventWrite } from '../../lib/write-outbox/types'
import { PendingSyncStatus } from '../PendingSyncStatus'

const CORRECTION_COPY = {
  pending: 'Saved locally — waiting to sync',
  syncing: 'Syncing…',
  failed: "Couldn't sync this change",
  conflict: 'Someone else changed this death first',
} as const

/** Sync state of one queued reclassification, with retry / re-apply / discard. */
export function CorrectionSyncStatus({
  write,
  isResolving,
  onRetry,
  onReapply,
  onDiscard,
  children,
}: CorrectionSyncStatusProps) {
  return (
    <PendingSyncStatus
      status={write.status}
      lastError={write.lastError}
      copy={CORRECTION_COPY}
      isResolving={isResolving}
      onRetry={onRetry}
      onReapply={onReapply}
      onDiscard={onDiscard}
      reapplyLabel="Re-apply my change"
      discardLabel="Discard my change"
    >
      {children}
    </PendingSyncStatus>
  )
}

interface CorrectionSyncStatusProps {
  write: CorrectDeathEventWrite
  isResolving: boolean
  onRetry: () => void
  onReapply: () => void
  onDiscard: () => void
  children?: ReactNode
}

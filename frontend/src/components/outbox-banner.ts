import { matchPath } from 'react-router-dom'
import type { PendingWrite } from '../lib/write-outbox/types'
import { REVIEW_PATH } from '../utils/routes'

/** True on the Review page, including a trailing slash (`/review/`) that React Router also matches. */
export function isReviewPathname(pathname: string): boolean {
  return matchPath({ path: REVIEW_PATH, end: true }, pathname) !== null
}

/**
 * Banner text for conflicted outbox writes. Names every page that needs a
 * visit, so a review conflict is not hidden behind a stats conflict.
 */
export function getOutboxConflictMessage(conflicts: readonly PendingWrite[]): string | null {
  const hasStatsConflict = conflicts.some((write) => write.type === 'set-player-stats')
  const hasReviewConflict = conflicts.some((write) => write.type === 'correct-death-event')

  if (hasStatsConflict && hasReviewConflict) {
    return 'Saved changes conflict with newer data. Review them on the player’s profile and on the Review page.'
  }
  if (hasStatsConflict) {
    return 'A saved edit conflicts with newer stats. Open that player’s profile to review it.'
  }
  if (hasReviewConflict) {
    return 'A saved reclassification conflicts with a newer change. Open the Review page to resolve it.'
  }
  return null
}

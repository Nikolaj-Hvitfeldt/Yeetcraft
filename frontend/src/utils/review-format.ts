import type {
  DeathEvent,
  EventCategory,
  EventCause,
  ReprocessResponse,
  ReviewQueue,
  ReviewReasonCode,
} from '../api/types'
import type { CorrectDeathEventWrite } from '../lib/write-outbox/types'

/** Total open review items across all reason codes. */
export function countOpenItems(openCounts: ReviewQueue['openCounts']): number {
  return Object.values(openCounts).reduce((sum, count) => sum + count, 0)
}

export const EVENT_CATEGORIES: readonly EventCategory[] = ['death', 'yeet', 'ignored']

export const CATEGORY_LABELS: Record<EventCategory, string> = {
  death: 'Death',
  yeet: 'Yeet',
  ignored: 'Ignored',
}

export const REASON_LABELS: Record<ReviewReasonCode, string> = {
  unknown_character: 'Unknown character',
  unmapped_challenge_map: 'Unknown dungeon',
  season_needs_review: 'No matching season',
}

export const REASON_HELP: Record<ReviewReasonCode, string> = {
  unknown_character:
    'The companion saw an in-game character that is not linked to any player. Link it to one of the characters below, and every held death from it is accepted.',
  unmapped_challenge_map:
    'The run was on a challenge map that no dungeon is linked to. Link it to the right dungeon, and every held death from that map is re-checked.',
  season_needs_review:
    'No season with start and end dates covers this run, or the dungeon is not in that season. Season dates are set in the database by the owner; re-check after they are fixed.',
}

const SOURCE_LABELS: Record<string, string> = {
  spell: 'Spell',
  range: 'Ranged',
  melee: 'Melee',
  environmental: 'Environment',
}

const numberFormat = new Intl.NumberFormat('en-US')

function formatAmount(amount: number): string {
  return numberFormat.format(amount)
}

/** Short human text for the rank-1 cause; ids only, names are not stored. */
export function describeCause(cause: EventCause | null): string {
  if (!cause) return 'Cause unknown'
  const source = SOURCE_LABELS[cause.sourceType] ?? cause.sourceType
  let subject = ''
  if (cause.spellId !== null) subject = `spell ${cause.spellId}`
  else if (cause.environmentalType) subject = cause.environmentalType.toLowerCase()
  else if (cause.creatureId !== null) subject = `NPC ${cause.creatureId}`
  const hit = `${formatAmount(cause.amount)} damage${cause.overkill > 0 ? ` (${formatAmount(cause.overkill)} overkill)` : ''}`
  return subject ? `${source}: ${subject}, ${hit}` : `${source}, ${hit}`
}

/** Wowhead link for a spell id, or null when the cause has no spell. */
export function spellLink(cause: EventCause | null): string | null {
  return cause?.spellId != null ? `https://www.wowhead.com/spell=${cause.spellId}` : null
}

export function describeEncounter(encounterId: number | null): string {
  return encounterId === null ? 'Trash' : `Boss encounter ${encounterId}`
}

const dateTimeFormat = new Intl.DateTimeFormat('en-GB', {
  day: 'numeric',
  month: 'short',
  year: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
})

export function formatDateTime(iso: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? iso : dateTimeFormat.format(date)
}

export type ReprocessSummary = {
  accepted: number
  stillHeld: number
  failed: number
}

export function summarizeReprocess(response: ReprocessResponse): ReprocessSummary {
  const summary: ReprocessSummary = { accepted: 0, stillHeld: 0, failed: 0 }
  for (const result of response.results) {
    if (result.outcome === 'accepted' || result.outcome === 'duplicate') summary.accepted++
    else if (result.outcome === 'needs_review') summary.stillHeld++
    else summary.failed++
  }
  return summary
}

export function describeReprocess(summary: ReprocessSummary): string {
  const total = summary.accepted + summary.stillHeld + summary.failed
  if (total === 0) return 'Nothing was waiting for this fix.'
  const parts = [`${summary.accepted} accepted`]
  if (summary.stillHeld > 0) parts.push(`${summary.stillHeld} still held`)
  if (summary.failed > 0) parts.push(`${summary.failed} could not be checked`)
  return `${parts.join(', ')}.`
}

/**
 * Category shown to the editor: a queued change is shown optimistically,
 * except in `conflict`, where the server value is shown next to the
 * editor's choice.
 */
export function displayedCategory(
  event: Pick<DeathEvent, 'category'>,
  write: Pick<CorrectDeathEventWrite, 'status' | 'payload'> | undefined,
): EventCategory {
  if (write && write.status !== 'conflict') return write.payload.toCategory
  return event.category
}

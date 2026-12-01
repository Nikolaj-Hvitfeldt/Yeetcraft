import type {
  DungeonSummary,
  PlayerSummary,
  PublicCause,
  PublicDeath,
  SeasonSummary,
} from '../api/types'
import { dungeonSlug, playerSlug, seasonSlug } from './slug'
import { REVIEW_PATH } from './routes'

/** Public event views (Phase 7): `/:seasonSlug/deaths` and `/:seasonSlug/runs`. */
export type ActivityView = 'deaths' | 'runs'

export const ACTIVITY_VIEWS: readonly ActivityView[] = ['deaths', 'runs']

export const ACTIVITY_VIEW_TITLES: Record<ActivityView, string> = {
  deaths: 'Recent deaths',
  runs: 'Run history',
}

/** URL search params of the activity views (slugs, so links stay readable). */
export const ACTIVITY_PARAMS = { player: 'player', dungeon: 'dungeon', run: 'run' } as const

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

export function isUuid(value: string | null | undefined): value is string {
  return typeof value === 'string' && UUID_PATTERN.test(value)
}

export type ActivityPathFilters = {
  player?: Pick<PlayerSummary, 'displayName'>
  dungeon?: Pick<DungeonSummary, 'name'>
  /** Deaths view only. */
  runId?: string
}

export function buildActivityPath(
  season: Pick<SeasonSummary, 'name'>,
  view: ActivityView,
  filters: ActivityPathFilters = {},
): string {
  const params = new URLSearchParams()
  if (filters.player) params.set(ACTIVITY_PARAMS.player, playerSlug(filters.player))
  if (filters.dungeon) params.set(ACTIVITY_PARAMS.dungeon, dungeonSlug(filters.dungeon))
  if (view === 'deaths' && filters.runId) params.set(ACTIVITY_PARAMS.run, filters.runId)
  const query = params.toString()
  return `/${seasonSlug(season)}/${view}${query ? `?${query}` : ''}`
}

/** Review page filters carried in its URL (editor-only links from public views). */
export type ReviewLinkFilters = {
  seasonId?: string
  playerId?: string
  dungeonId?: string
}

export function buildReviewPath(filters: ReviewLinkFilters): string {
  const params = new URLSearchParams()
  if (filters.seasonId) params.set('seasonId', filters.seasonId)
  if (filters.playerId) params.set('playerId', filters.playerId)
  if (filters.dungeonId) params.set('dungeonId', filters.dungeonId)
  const query = params.toString()
  return `${REVIEW_PATH}${query ? `?${query}` : ''}`
}

/** Reads Review filters from a URL; anything that is not a UUID is dropped. */
export function readReviewFilters(searchParams: URLSearchParams): ReviewLinkFilters {
  const filters: ReviewLinkFilters = {}
  for (const key of ['seasonId', 'playerId', 'dungeonId'] as const) {
    const value = searchParams.get(key)
    if (isUuid(value)) filters[key] = value.toLowerCase()
  }
  // The Review page only offers a dungeon filter inside a season.
  if (!filters.seasonId) delete filters.dungeonId
  return filters
}

function capitalize(value: string): string {
  const lower = value.toLowerCase()
  return lower.charAt(0).toUpperCase() + lower.slice(1)
}

export type CauseDescription = {
  /** What hit: the ability, "Melee", or the environment. */
  ability: string
  /** Who hit: the source NPC, or null when unknown. */
  source: string | null
}

/**
 * Rank-1 cause in words. Names come from the server catalogs; an id without a
 * name falls back to "Spell 1234" / "NPC 5678" rather than being dropped.
 */
export function describePublicCause(cause: PublicCause | null): CauseDescription | null {
  if (!cause) return null
  const source =
    cause.creatureName ?? (cause.creatureId !== null ? `NPC ${cause.creatureId}` : null)
  if (cause.sourceType === 'environmental') {
    return { ability: capitalize(cause.environmentalType ?? 'Environment'), source: null }
  }
  if (cause.sourceType === 'melee') {
    return { ability: 'Melee', source }
  }
  const ability =
    cause.spellName ?? (cause.spellId !== null ? `Spell ${cause.spellId}` : 'Unknown ability')
  return { ability, source }
}

export function describePublicCauseText(cause: PublicCause | null): string {
  const description = describePublicCause(cause)
  if (!description) return 'Cause unknown'
  return description.source
    ? `${description.ability} from ${description.source}`
    : description.ability
}

/** "Trash", the boss name, or "Unnamed boss" when the catalog has no name. */
export function describePublicEncounter(encounter: PublicDeath['encounter']): string {
  if (!encounter) return 'Trash'
  return encounter.name ?? 'Unnamed boss'
}

export function pluralize(count: number, singular: string, plural = `${singular}s`): string {
  return `${count} ${count === 1 ? singular : plural}`
}

/** Wowhead page for a cause's spell (it shows the spell name), or null. */
export function publicSpellLink(cause: PublicCause | null): string | null {
  return cause?.spellId != null ? `https://www.wowhead.com/spell=${cause.spellId}` : null
}

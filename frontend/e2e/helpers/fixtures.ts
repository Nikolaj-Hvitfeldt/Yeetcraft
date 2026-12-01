const SEASON_SLUG = 'e2e-test-season'
export const SEASON_HOME_PATH = `/${SEASON_SLUG}`

export const SEASON_ID = 'eeee0001-0000-4000-8000-000000000001'

export const PLAYER_SEB = {
  id: 'eeee0002-0000-4000-8000-000000000001',
  name: 'Seb',
  slug: 'seb',
} as const

export const DUNGEON_ALPHA = {
  id: 'eeee0003-0000-4000-8000-000000000001',
  name: 'Test Dungeon Alpha',
  slug: 'test-dungeon-alpha',
  baselineDeaths: 3,
  baselineYeets: 1,
} as const

export const INVALID_WRITE_TOKEN = 'e2e-invalid-write-token'

export const REVIEW_PATH = '/review'

/**
 * Copy shown when the stored editor key is rejected by the API. Mirrors
 * `INVALID_EDITOR_LINK_MESSAGE` in src/utils/api-error.ts (e2e stays black-box
 * and does not import app source), so update both together.
 */
export const INVALID_EDITOR_LINK_MESSAGE = 'This editor link is no longer valid. Ask for a new one.'

export function playerProfilePath(playerSlug: string): string {
  return `${SEASON_HOME_PATH}/player/${playerSlug}`
}

export function dungeonDetailPath(dungeonSlug: string): string {
  return `${SEASON_HOME_PATH}/dungeon/${dungeonSlug}`
}

/** Editor unlock link: the key rides in the fragment, which never reaches the server. */
export function buildTokenUnlockPath(path: string, token: string): string {
  return `${path}#token=${encodeURIComponent(token)}`
}

/** Pre-fragment `?token=` link, still accepted during the transition. */
export function buildLegacyTokenUnlockPath(path: string, token: string): string {
  const separator = path.includes('?') ? '&' : '?'
  return `${path}${separator}token=${encodeURIComponent(token)}`
}

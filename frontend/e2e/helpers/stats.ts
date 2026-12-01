import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test'

import { E2E_API_BASE_URL } from './constants'
import { requireE2EEnvironment } from './env'
import { DUNGEON_ALPHA, PLAYER_SEB, SEASON_ID } from './fixtures'

export type DungeonCell = { deaths: number; yeets: number; revision: number }

/** Seb's Test Dungeon Alpha cell, read straight from the API. */
export async function getSebAlpha(request: APIRequestContext): Promise<DungeonCell> {
  const response = await request.get(
    `${E2E_API_BASE_URL}/api/players/by-slug/${PLAYER_SEB.slug}/stats?seasonId=${SEASON_ID}`,
  )
  expect(response.ok()).toBeTruthy()

  const body = await response.json()
  const row = body.dungeons.find(
    (entry: { dungeon: { id: string } }) => entry.dungeon.id === DUNGEON_ALPHA.id,
  )
  return { deaths: row.deaths, yeets: row.yeets, revision: row.revision }
}

/**
 * Write Seb's Alpha cell as "another editor" (last-writer-wins, no
 * `expectedRevision`), which bumps the cell revision on the server.
 */
export async function patchSebAlphaAsAnotherEditor(
  request: APIRequestContext,
  stats: { deaths: number; yeets: number },
): Promise<void> {
  const { writeToken } = requireE2EEnvironment()
  const response = await request.patch(`${E2E_API_BASE_URL}/api/stats/batch`, {
    headers: { 'Content-Type': 'application/json', 'X-API-Key': writeToken },
    data: {
      playerId: PLAYER_SEB.id,
      seasonId: SEASON_ID,
      stats: [{ dungeonId: DUNGEON_ALPHA.id, ...stats }],
    },
  })
  expect(response.status()).toBe(200)
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

/** The profile's "Dungeon breakdown" row link for a dungeon (browse mode). */
export function dungeonBreakdownLink(page: Page, dungeonName: string): Locator {
  return page.getByRole('link', { name: new RegExp(`^${escapeRegExp(dungeonName)} `) })
}

import { randomUUID } from 'node:crypto'
import { expect, test } from '@playwright/test'

import { resetAndVerifyBaseline, tryResetAndVerifyBaseline } from '../../helpers/baseline'
import { SEB_GUID, UNKNOWN_GUID, uploadDeaths } from '../../helpers/companion'
import { E2E_API_BASE_URL } from '../../helpers/constants'
import { requireE2EEnvironment } from '../../helpers/env'
import {
  DUNGEON_ALPHA,
  PLAYER_SEB,
  SEASON_HOME_PATH,
  SEASON_ID,
  buildTokenUnlockPath,
  dungeonDetailPath,
  playerProfilePath,
} from '../../helpers/fixtures'

// Phase 7 public event views. Deaths are seeded through the real companion
// ingest route; one is then ignored through the real corrections route, and one
// stays held (unknown GUID). Synthetic catalog rows come from seed.sql:
// encounter 90011 "Test Boss Alpha One", spell 1234 "Test Searing Bolt",
// creature 165251 "Test Gargoyle".

const BOSS_ENCOUNTER_ID = 90011
const BOSS_NAME = 'Test Boss Alpha One'
const SPELL_NAME = 'Test Searing Bolt'
const CREATURE_ID = 165251
const CREATURE_NAME = 'Test Gargoyle'

test.describe.configure({ mode: 'serial' })

test.describe('public event views', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  let ignoredEventId = ''

  test.beforeEach(async ({ page, request }) => {
    resetAndVerifyBaseline()
    await page.goto('/')
    await page.evaluate(() => localStorage.removeItem('yeetcraft_token'))

    const results = await uploadDeaths(request, [
      {
        guid: SEB_GUID,
        deathInstant: '2025-03-01T20:10:00.000000000Z',
        encounterId: BOSS_ENCOUNTER_ID,
        creatureId: CREATURE_ID,
      },
      { guid: SEB_GUID, deathInstant: '2025-03-01T20:20:00.000000000Z' },
      { guid: SEB_GUID, deathInstant: '2025-03-01T20:30:00.000000000Z' },
      { guid: UNKNOWN_GUID, deathInstant: '2025-03-01T20:40:00.000000000Z' },
    ])
    expect(results.map((result) => result.outcome)).toEqual([
      'accepted',
      'accepted',
      'accepted',
      'needs_review',
    ])

    // Ignore the 20:30 death through the editor corrections route.
    ignoredEventId = results[2].serverEventId ?? ''
    const { writeToken } = requireE2EEnvironment()
    const correction = await request.post(
      `${E2E_API_BASE_URL}/api/death-events/${ignoredEventId}/corrections`,
      {
        headers: { 'Content-Type': 'application/json', 'X-API-Key': writeToken },
        data: {
          idempotencyKey: randomUUID(),
          actor: 'e2e',
          expectedEventRevision: 1,
          toCategory: 'ignored',
        },
      },
    )
    expect(correction.status()).toBe(200)
  })

  test.afterEach(() => {
    tryResetAndVerifyBaseline()
  })

  test('public API hides GUIDs, ignored deaths, and held uploads', async ({ request }) => {
    for (const path of [
      `/api/deaths?seasonId=${SEASON_ID}`,
      `/api/runs?seasonId=${SEASON_ID}`,
      `/api/players/${PLAYER_SEB.id}/nemesis-boss?seasonId=${SEASON_ID}`,
    ]) {
      const response = await request.get(`${E2E_API_BASE_URL}${path}`)
      expect(response.status(), path).toBe(200)
      const body = await response.text()
      for (const forbidden of ['Player-9999', 'sha256:', 'uid"', 'realm', ignoredEventId]) {
        expect(body.includes(forbidden), `${path} must not contain ${forbidden}`).toBe(false)
      }
    }

    const deaths = await (await request.get(`${E2E_API_BASE_URL}/api/deaths`)).json()
    expect(deaths.deaths).toHaveLength(2)
  })

  test('recent deaths, run history, and Nemesis Boss render from uploads', async ({
    page,
  }, testInfo) => {
    await page.goto(`${SEASON_HOME_PATH}/deaths`)
    await expect(page.getByRole('heading', { name: 'Recent deaths', level: 1 })).toBeVisible()
    const deaths = page.getByRole('list', { name: 'Recent deaths' }).getByRole('article')
    await expect(deaths).toHaveCount(2)

    const bossDeath = page.getByRole('article', { name: /Seb, death in Test Dungeon Alpha/ }).last()
    await expect(bossDeath).toContainText(`Boss: ${BOSS_NAME}`)
    await expect(bossDeath).toContainText(SPELL_NAME)
    await expect(bossDeath).toContainText(CREATURE_NAME)
    await expect(deaths.first()).toContainText('Trash')
    await expect(page.getByText('Player-9999')).toHaveCount(0)
    await page.screenshot({ path: testInfo.outputPath('public-recent-deaths.png'), fullPage: true })

    await page.goto(playerProfilePath(PLAYER_SEB.slug))
    const nemesisBoss = page.getByRole('article', { name: BOSS_NAME })
    await expect(nemesisBoss).toContainText('Nemesis Boss')
    await expect(nemesisBoss).toContainText('100% of their 1 boss death')
    // Without the editor link there is no Review shortcut.
    await expect(page.getByRole('link', { name: 'Review deaths' })).toHaveCount(0)
    await nemesisBoss.screenshot({ path: testInfo.outputPath('public-nemesis-boss.png') })

    await page
      .getByRole('navigation', { name: `${PLAYER_SEB.name}'s events` })
      .getByRole('link', { name: 'Run history' })
      .click()
    await expect(page).toHaveURL(/\/runs\?player=seb$/)
    const run = page.getByRole('article', { name: /Test Dungeon Alpha \+12/ })
    await expect(run).toContainText('2 deaths')
    await expect(run).toContainText('0 yeets')
    await page.screenshot({ path: testInfo.outputPath('public-run-history.png'), fullPage: true })

    await run.getByRole('link', { name: 'See the deaths in this run' }).click()
    await expect(page).toHaveURL(/\/deaths\?run=/)
    await expect(
      page.getByRole('list', { name: 'Recent deaths' }).getByRole('article'),
    ).toHaveCount(2)

    await page.goto(dungeonDetailPath(DUNGEON_ALPHA.slug))
    await page
      .getByRole('navigation', { name: `${DUNGEON_ALPHA.name} events` })
      .getByRole('link', { name: 'Recent deaths' })
      .click()
    await expect(page).toHaveURL(/\/deaths\?dungeon=test-dungeon-alpha$/)
    await expect(
      page.getByRole('link', { name: `Remove filter ${DUNGEON_ALPHA.name}` }),
    ).toBeVisible()
  })

  test('editors get review links that open the Review page filtered', async ({ page }) => {
    const { writeToken } = requireE2EEnvironment()
    await page.goto(buildTokenUnlockPath(playerProfilePath(PLAYER_SEB.slug), writeToken))
    await expect(page).not.toHaveURL(/token=/)

    await page.getByRole('link', { name: 'Review deaths' }).click()
    await expect(page).toHaveURL(
      new RegExp(`/review\\?seasonId=${SEASON_ID}&playerId=${PLAYER_SEB.id}`),
    )
    // The editor feed shows the ignored death too; the public views never do.
    const cards = page.getByRole('article', { name: /Seb/ })
    await expect(cards).toHaveCount(3)
    await expect(page.getByLabel('Player')).toHaveValue(PLAYER_SEB.id)
  })
})

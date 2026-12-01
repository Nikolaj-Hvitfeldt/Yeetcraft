import { expect, test, type APIRequestContext, type Page } from '@playwright/test'

import { resetAndVerifyBaseline, tryResetAndVerifyBaseline } from '../../helpers/baseline'
import { SEB_GUID, UNKNOWN_GUID, uploadDeaths } from '../../helpers/companion'
import { E2E_API_BASE_URL } from '../../helpers/constants'
import { requireE2EEnvironment } from '../../helpers/env'
import { DUNGEON_ALPHA, PLAYER_SEB, SEASON_ID, buildTokenUnlockPath } from '../../helpers/fixtures'

test.describe.configure({ mode: 'serial' })

const REVIEW_PATH = '/review'

async function sebAlpha(request: APIRequestContext): Promise<{ deaths: number; yeets: number }> {
  const response = await request.get(
    `${E2E_API_BASE_URL}/api/players/by-slug/${PLAYER_SEB.slug}/stats?seasonId=${SEASON_ID}`,
  )
  expect(response.ok()).toBeTruthy()
  const body = await response.json()
  const row = body.dungeons.find(
    (entry: { dungeon: { id: string } }) => entry.dungeon.id === DUNGEON_ALPHA.id,
  )
  return { deaths: row.deaths, yeets: row.yeets }
}

async function reclassify(page: Page, category: 'Death' | 'Yeet' | 'Ignored') {
  const card = page.getByRole('article', { name: /Seb/ })
  const response = page.waitForResponse(
    (candidate) =>
      candidate.request().method() === 'POST' && /\/corrections$/.test(candidate.url()),
  )
  await card.getByRole('button', { name: category, exact: true }).click()
  expect((await response).status()).toBe(200)
  await expect(card.getByRole('button', { name: category, exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
  await expect(card.getByRole('status')).toHaveCount(0)
}

test.describe('review page', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test.beforeEach(async ({ page }) => {
    resetAndVerifyBaseline()
    await page.goto('/')
    await page.evaluate(() => localStorage.removeItem('yeetcraft_token'))
  })

  test.afterEach(() => {
    tryResetAndVerifyBaseline()
  })

  test('is locked without the editor link, and its API needs the key', async ({
    page,
    request,
  }) => {
    await page.goto(REVIEW_PATH)
    await expect(page.getByRole('alert')).toContainText('for editors')

    for (const path of ['/api/death-events', '/api/review-items']) {
      const response = await request.get(`${E2E_API_BASE_URL}${path}`)
      expect(response.status()).toBe(401)
    }
  })

  test('reclassifies an uploaded death and keeps totals consistent', async ({
    page,
    request,
  }, testInfo) => {
    const { writeToken } = requireE2EEnvironment()
    const results = await uploadDeaths(request, [
      { guid: SEB_GUID, deathInstant: '2025-03-01T20:10:00.000000000Z' },
    ])
    expect(results[0].outcome).toBe('accepted')

    const start = await sebAlpha(request)
    expect(start).toEqual({
      deaths: DUNGEON_ALPHA.baselineDeaths + 1,
      yeets: DUNGEON_ALPHA.baselineYeets,
    })

    await page.goto(buildTokenUnlockPath(REVIEW_PATH, writeToken))
    await expect(page).not.toHaveURL(/[?&]token=/)
    const card = page.getByRole('article', { name: /Seb/ })
    await expect(card).toBeVisible()
    await expect(card.getByRole('button', { name: 'Death', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true',
    )
    await page.screenshot({ path: testInfo.outputPath('review-recent-deaths.png'), fullPage: true })

    await reclassify(page, 'Yeet')
    expect(await sebAlpha(request)).toEqual({ deaths: start.deaths - 1, yeets: start.yeets + 1 })

    await reclassify(page, 'Death')
    expect(await sebAlpha(request)).toEqual(start)

    await reclassify(page, 'Ignored')
    expect(await sebAlpha(request)).toEqual({ deaths: start.deaths - 1, yeets: start.yeets })
    await expect(card).toContainText('Changed from death')
  })

  test('keeps an unresolved held upload in the queue', async ({ page, request }, testInfo) => {
    const { writeToken } = requireE2EEnvironment()
    const results = await uploadDeaths(request, [
      { guid: UNKNOWN_GUID, deathInstant: '2025-03-01T20:20:00.000000000Z' },
    ])
    expect(results[0]).toMatchObject({ outcome: 'needs_review', code: 'unknown_character' })

    await page.goto(buildTokenUnlockPath(`${REVIEW_PATH}?tab=held`, writeToken))
    await expect(page.getByLabel('1 held')).toBeVisible()
    const item = page.getByRole('article', { name: /Unknown character/ })
    await expect(item).toContainText(UNKNOWN_GUID)
    await page.screenshot({ path: testInfo.outputPath('review-held-uploads.png'), fullPage: true })

    await item.getByRole('button', { name: 'Re-check this upload' }).click()
    await expect(page.getByText('0 accepted, 1 still held.')).toBeVisible()
    await expect(page.getByRole('article', { name: /Unknown character/ })).toBeVisible()
  })
})

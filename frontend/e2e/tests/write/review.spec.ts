import { expect, test, type APIRequestContext, type Page } from '@playwright/test'

import { resetAndVerifyBaseline, tryResetAndVerifyBaseline } from '../../helpers/baseline'
import { SEB_GUID, UNKNOWN_GUID, uploadDeaths } from '../../helpers/companion'
import { E2E_API_BASE_URL } from '../../helpers/constants'
import { requireE2EEnvironment } from '../../helpers/env'
import { DUNGEON_ALPHA, buildTokenUnlockPath } from '../../helpers/fixtures'
import { getSebAlpha } from '../../helpers/stats'

async function sebAlpha(request: APIRequestContext): Promise<{ deaths: number; yeets: number }> {
  const { deaths, yeets } = await getSebAlpha(request)
  return { deaths, yeets }
}

test.describe.configure({ mode: 'serial' })

const REVIEW_PATH = '/review'
// `UNKNOWN_GUID` as the Review page shows it until "Show full ID" is pressed.
const MASKED_UNKNOWN_GUID = 'Player-9999-…FFFF'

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

  test('keeps an unresolved held upload in the queue', async ({ page, request }) => {
    const { writeToken } = requireE2EEnvironment()
    const results = await uploadDeaths(request, [
      { guid: UNKNOWN_GUID, deathInstant: '2025-03-01T20:20:00.000000000Z' },
    ])
    expect(results[0]).toMatchObject({ outcome: 'needs_review', code: 'unknown_character' })

    await page.goto(buildTokenUnlockPath(`${REVIEW_PATH}?tab=held`, writeToken))
    await expect(page.getByLabel('1 held')).toBeVisible()
    const item = page.getByRole('article', { name: /Unknown character/ })
    // The GUID is masked by default, and this tab is never screenshotted, so
    // no character GUID ends up in test artifacts.
    await expect(item).toContainText(MASKED_UNKNOWN_GUID)
    await expect(item).not.toContainText(UNKNOWN_GUID)

    await item.getByRole('button', { name: 'Re-check this upload' }).click()
    await expect(page.getByText('0 accepted, 1 still held.')).toBeVisible()
    await expect(page.getByRole('article', { name: /Unknown character/ })).toBeVisible()
  })
})

import { expect, test, type Page } from '@playwright/test'

import { requireE2EEnvironment } from '../../helpers/env'
import {
  PLAYER_SEB,
  REVIEW_PATH,
  SEASON_HOME_PATH,
  buildTokenUnlockPath,
  playerProfilePath,
} from '../../helpers/fixtures'

// Runs only in the phone project (see playwright.config.ts). Read-only: the
// editor link is unlocked, but nothing is saved.

async function expectNoHorizontalScroll(page: Page): Promise<void> {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
}

test.describe('phone layout', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test('home and profile fit the phone width', async ({ page }) => {
    await page.goto(SEASON_HOME_PATH)
    await expect(page.getByRole('heading', { name: 'Rankings', level: 2 })).toBeVisible()
    await expectNoHorizontalScroll(page)

    await page.goto(playerProfilePath(PLAYER_SEB.slug))
    await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()
    await expectNoHorizontalScroll(page)
  })

  test('the public event views fit the phone width', async ({ page }) => {
    for (const view of ['deaths', 'runs'] as const) {
      await page.goto(`${SEASON_HOME_PATH}/${view}?player=${PLAYER_SEB.slug}`)
      await expect(
        page.getByRole('heading', {
          name: view === 'deaths' ? 'Recent deaths' : 'Run history',
          level: 1,
        }),
      ).toBeVisible()
      await expectNoHorizontalScroll(page)
    }
  })

  test('the Review page and its tabs fit the phone width', async ({ page }) => {
    const { writeToken } = requireE2EEnvironment()

    await page.goto(buildTokenUnlockPath(REVIEW_PATH, writeToken))
    await expect(page).not.toHaveURL(/token=/)
    const deathsTab = page.getByRole('tab', { name: 'Recent deaths' })
    const heldTab = page.getByRole('tab', { name: /Held uploads/ })
    await expect(deathsTab).toHaveAttribute('aria-selected', 'true')
    await expect(heldTab).toBeInViewport()
    await expectNoHorizontalScroll(page)

    await heldTab.click()
    await expect(heldTab).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByRole('tabpanel')).toBeVisible()
    await expectNoHorizontalScroll(page)
  })
})

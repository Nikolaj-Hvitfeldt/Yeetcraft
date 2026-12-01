import { expect, test, type Page } from '@playwright/test'

import { requireE2EEnvironment } from '../../helpers/env'
import {
  INVALID_WRITE_TOKEN,
  PLAYER_SEB,
  SEASON_HOME_PATH,
  buildLegacyTokenUnlockPath,
  buildTokenUnlockPath,
  playerProfilePath,
} from '../../helpers/fixtures'

test.describe.configure({ mode: 'serial' })

const INVALID_LINK_MESSAGE = 'This editor link is no longer valid. Ask for a new one.'

/** Records every request URL the page makes, so a test can prove the key never left the browser. */
function recordRequestUrls(page: Page): string[] {
  const urls: string[] = []
  page.on('request', (request) => urls.push(request.url()))
  return urls
}

test.describe('editor link', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test.beforeEach(async ({ page }) => {
    await page.goto('/')
    await page.evaluate(() => {
      localStorage.removeItem('yeetcraft_token')
      localStorage.removeItem('yeetcraft_token_rejected')
    })
  })

  test('#token= unlocks editing without the key reaching the server, history or referrer', async ({
    page,
  }) => {
    const { writeToken } = requireE2EEnvironment()
    const requestUrls = recordRequestUrls(page)

    await page.goto(buildTokenUnlockPath(playerProfilePath(PLAYER_SEB.slug), writeToken))

    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeVisible()
    expect(page.url()).not.toContain('token')
    expect(page.url()).not.toContain(writeToken)

    // Full navigation from the unlocked page: the referrer it sends must not carry the key.
    await page.evaluate((path) => {
      window.location.assign(path)
    }, SEASON_HOME_PATH)
    await expect(page.getByRole('heading', { name: 'Rankings', level: 2 })).toBeVisible()
    const referrer = await page.evaluate(() => document.referrer)
    expect(referrer).not.toContain('token')
    expect(referrer).not.toContain(writeToken)

    // The history entry the browser goes back to is the stripped URL.
    await page.goBack()
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeVisible()
    expect(page.url()).not.toContain('token')

    expect(requestUrls.filter((url) => url.includes(writeToken))).toEqual([])
    expect(requestUrls.filter((url) => /[?&#]token=/.test(url))).toEqual([])
  })

  test('a #token= pasted into an already open page is captured and stripped', async ({ page }) => {
    const { writeToken } = requireE2EEnvironment()
    const profilePath = playerProfilePath(PLAYER_SEB.slug)

    await page.goto(profilePath)
    await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toHaveCount(0)

    await page.goto(buildTokenUnlockPath(profilePath, writeToken))

    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeVisible()
    expect(page.url()).not.toContain('token')
  })

  test('legacy ?token= links still unlock and are stripped', async ({ page }) => {
    const { writeToken } = requireE2EEnvironment()

    await page.goto(buildLegacyTokenUnlockPath(playerProfilePath(PLAYER_SEB.slug), writeToken))

    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeVisible()
    expect(page.url()).not.toContain('token')
  })

  test('a link with a different key asks before replacing the saved one', async ({ page }) => {
    const { writeToken } = requireE2EEnvironment()

    await page.goto(buildTokenUnlockPath(SEASON_HOME_PATH, writeToken))
    await expect(page.getByRole('heading', { name: 'Rankings', level: 2 })).toBeVisible()

    await page.goto(buildTokenUnlockPath(playerProfilePath(PLAYER_SEB.slug), INVALID_WRITE_TOKEN))

    const prompt = page.getByRole('alertdialog', { name: 'Use this editor link?' })
    await expect(prompt).toBeVisible()
    expect(page.url()).not.toContain('token')
    expect(await page.evaluate(() => localStorage.getItem('yeetcraft_token'))).toBe(writeToken)

    await prompt.getByRole('button', { name: 'Keep current' }).click()

    await expect(prompt).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeVisible()
    expect(await page.evaluate(() => localStorage.getItem('yeetcraft_token'))).toBe(writeToken)

    await page.goto(buildTokenUnlockPath(SEASON_HOME_PATH, INVALID_WRITE_TOKEN))
    await page
      .getByRole('alertdialog', { name: 'Use this editor link?' })
      .getByRole('button', { name: 'Use new link' })
      .click()

    expect(await page.evaluate(() => localStorage.getItem('yeetcraft_token'))).toBe(
      INVALID_WRITE_TOKEN,
    )
  })

  test('a rejected link explains itself on the Review page and profile', async ({ page }) => {
    await page.goto(buildTokenUnlockPath('/review', INVALID_WRITE_TOKEN))

    await expect(page.getByRole('alert')).toHaveText(INVALID_LINK_MESSAGE)
    expect(await page.evaluate(() => localStorage.getItem('yeetcraft_token'))).toBeNull()

    await page.goto(playerProfilePath(PLAYER_SEB.slug))
    await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()
    await expect(page.getByRole('status').filter({ hasText: INVALID_LINK_MESSAGE })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toHaveCount(0)
  })

  test('write access follows another tab', async ({ page, context }) => {
    const { writeToken } = requireE2EEnvironment()

    await page.goto(playerProfilePath(PLAYER_SEB.slug))
    await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toHaveCount(0)

    const otherTab = await context.newPage()
    await otherTab.goto(buildTokenUnlockPath(SEASON_HOME_PATH, writeToken))
    await expect(otherTab.getByRole('heading', { name: 'Rankings', level: 2 })).toBeVisible()

    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeVisible()

    await otherTab.evaluate(() => localStorage.removeItem('yeetcraft_token'))
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toHaveCount(0)
    await otherTab.close()
  })
})

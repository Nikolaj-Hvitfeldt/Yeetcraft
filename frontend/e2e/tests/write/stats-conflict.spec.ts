import { expect, test, type APIRequestContext, type Page } from '@playwright/test'

import { resetAndVerifyBaseline, tryResetAndVerifyBaseline } from '../../helpers/baseline'
import { requireE2EEnvironment } from '../../helpers/env'
import {
  DUNGEON_ALPHA,
  PLAYER_SEB,
  buildTokenUnlockPath,
  playerProfilePath,
} from '../../helpers/fixtures'
import { isStatsBatchPatch, waitForStatsBatchPatchResponse } from '../../helpers/network'
import {
  dungeonBreakdownLink,
  getSebAlpha,
  patchSebAlphaAsAnotherEditor,
} from '../../helpers/stats'

test.describe.configure({ mode: 'serial' })

// Another editor's total, written between "Edit Stats" and "Done".
const OTHER_EDITOR_DEATHS = 10
const CONFLICT_TEXT = 'conflicts with newer stats'

/**
 * Start an edit (+1 death on Alpha), let another editor write the same cell,
 * then save. The server answers 409 `stale_revision` and the edit is parked
 * as a conflict on the profile.
 */
async function saveEditAgainstNewerStats(page: Page, request: APIRequestContext) {
  const { writeToken } = requireE2EEnvironment()

  await page.goto(buildTokenUnlockPath(playerProfilePath(PLAYER_SEB.slug), writeToken))
  await expect(page).not.toHaveURL(/[?&]token=/)
  await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()

  await page.getByRole('button', { name: 'Edit Stats' }).click()
  await page.getByRole('button', { name: `Increase deaths for ${DUNGEON_ALPHA.name}` }).click()

  const before = await getSebAlpha(request)
  await patchSebAlphaAsAnotherEditor(request, {
    deaths: OTHER_EDITOR_DEATHS,
    yeets: DUNGEON_ALPHA.baselineYeets,
  })
  expect((await getSebAlpha(request)).revision).toBeGreaterThan(before.revision)

  const conflictResponse = waitForStatsBatchPatchResponse(page)
  await page.getByRole('button', { name: 'Done' }).click()
  const response = await conflictResponse
  expect(response.status()).toBe(409)
  expect((await response.json()).error).toBe('stale_revision')

  const status = page.getByRole('status').filter({ hasText: CONFLICT_TEXT })
  await expect(status).toBeVisible()
  await expect(status.getByRole('list', { name: 'Your saved edit' })).toContainText(
    `${DUNGEON_ALPHA.baselineDeaths + 1} deaths`,
  )
  return status
}

test.describe('stats edit conflict', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test.beforeEach(() => {
    resetAndVerifyBaseline()
  })

  test.afterEach(() => {
    tryResetAndVerifyBaseline()
  })

  test('Re-apply sends the edit again on top of the newer revision', async ({ page, request }) => {
    const status = await saveEditAgainstNewerStats(page, request)

    const reapplyResponse = waitForStatsBatchPatchResponse(page)
    await status.getByRole('button', { name: 'Re-apply my edit' }).click()
    expect((await reapplyResponse).status()).toBe(200)

    await expect(page.getByRole('status').filter({ hasText: CONFLICT_TEXT })).toHaveCount(0)
    expect((await getSebAlpha(request)).deaths).toBe(DUNGEON_ALPHA.baselineDeaths + 1)
  })

  test('Discard drops the edit and keeps the newer server stats', async ({ page, request }) => {
    const status = await saveEditAgainstNewerStats(page, request)
    let patchesAfterDiscard = 0
    page.on('request', (candidate) => {
      if (isStatsBatchPatch(candidate)) patchesAfterDiscard += 1
    })

    await status.getByRole('button', { name: 'Discard my edit' }).click()

    await expect(page.getByRole('status').filter({ hasText: CONFLICT_TEXT })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeVisible()
    await expect(dungeonBreakdownLink(page, DUNGEON_ALPHA.name)).toContainText(
      String(OTHER_EDITOR_DEATHS),
    )
    expect(patchesAfterDiscard).toBe(0)
    expect((await getSebAlpha(request)).deaths).toBe(OTHER_EDITOR_DEATHS)
  })
})

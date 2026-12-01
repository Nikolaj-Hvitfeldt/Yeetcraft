import { expect, test } from '@playwright/test'

import { resetAndVerifyBaseline, tryResetAndVerifyBaseline } from '../../helpers/baseline'
import { requireE2EEnvironment } from '../../helpers/env'
import {
  DUNGEON_ALPHA,
  PLAYER_SEB,
  buildTokenUnlockPath,
  playerProfilePath,
} from '../../helpers/fixtures'
import {
  assertPatchUsesHeaderAuth,
  isStatsBatchPatch,
  waitForStatsBatchPatch,
  waitForStatsBatchPatchResponse,
} from '../../helpers/network'
import { dungeonBreakdownLink, getSebAlpha } from '../../helpers/stats'

test.describe.configure({ mode: 'serial' })

test.describe('offline outbox', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test.beforeEach(() => {
    resetAndVerifyBaseline()
  })

  test.afterEach(async ({ context }) => {
    await context.setOffline(false)
    tryResetAndVerifyBaseline()
  })

  test('an edit saved offline is not sent until the connection returns, then syncs', async ({
    page,
    context,
    request,
  }) => {
    const { writeToken } = requireE2EEnvironment()
    let patchesSent = 0
    page.on('request', (candidate) => {
      if (isStatsBatchPatch(candidate)) patchesSent += 1
    })

    await page.goto(buildTokenUnlockPath(playerProfilePath(PLAYER_SEB.slug), writeToken))
    await expect(page).not.toHaveURL(/[?&]token=/)
    await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()

    await context.setOffline(true)

    await page.getByRole('button', { name: 'Edit Stats' }).click()
    await page.getByRole('button', { name: `Increase deaths for ${DUNGEON_ALPHA.name}` }).click()
    await page.getByRole('button', { name: 'Done' }).click()

    // Offline: the edit shows optimistically and nothing reaches the server.
    // (Today the save mutation is paused by TanStack Query's default
    // `networkMode: 'online'` rather than handed to the outbox, so no
    // "Saved locally" status is asserted here; see the PR notes.)
    const alphaRow = dungeonBreakdownLink(page, DUNGEON_ALPHA.name)
    await expect(page.getByText('EDITING', { exact: true })).toHaveCount(0)
    await expect(alphaRow).toContainText(String(DUNGEON_ALPHA.baselineDeaths + 1))
    expect((await getSebAlpha(request)).deaths).toBe(DUNGEON_ALPHA.baselineDeaths)
    expect(patchesSent).toBe(0)

    const patchRequestPromise = waitForStatsBatchPatch(page)
    const patchResponsePromise = waitForStatsBatchPatchResponse(page)
    await context.setOffline(false)

    assertPatchUsesHeaderAuth(await patchRequestPromise)
    expect((await patchResponsePromise).status()).toBe(200)

    await expect(page.getByRole('status').filter({ hasText: /saved locally|sync/i })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeEnabled()
    expect((await getSebAlpha(request)).deaths).toBe(DUNGEON_ALPHA.baselineDeaths + 1)
    expect(patchesSent).toBe(1)
  })
})

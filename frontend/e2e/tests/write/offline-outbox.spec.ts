import { expect, test, type BrowserContext, type Page } from '@playwright/test'

import { resetAndVerifyBaseline, tryResetAndVerifyBaseline } from '../../helpers/baseline'
import { E2E_WEB_BASE_URL } from '../../helpers/constants'
import { requireE2EEnvironment } from '../../helpers/env'
import {
  DUNGEON_ALPHA,
  PLAYER_SEB,
  buildTokenUnlockPath,
  playerProfilePath,
} from '../../helpers/fixtures'
import { assertPatchUsesHeaderAuth, isStatsBatchPatchResponse } from '../../helpers/network'
import { dungeonBreakdownLink, getSebAlpha } from '../../helpers/stats'

// The app shell (HTML/JS/CSS/images), not the API.
const APP_SHELL_ROUTE = `${E2E_WEB_BASE_URL}/**`

/**
 * True once the persisted read cache (IndexedDB, written with a 1 s throttle)
 * holds a query under `root`. Going offline before that would leave nothing
 * to show after an offline reload.
 */
function persistedQueryCacheHas(page: Page, root: string): Promise<boolean> {
  return page.evaluate(async (queryRoot) => {
    // idb-keyval's database and store; the key is QUERY_CACHE_STORAGE_KEY.
    const db = await new Promise<IDBDatabase | null>((resolve, reject) => {
      const open = indexedDB.open('keyval-store')
      // Not created by the app yet: abort rather than create an empty
      // database without idb-keyval's store, which would break the app.
      open.onupgradeneeded = () => open.transaction?.abort()
      open.onsuccess = () => resolve(open.result)
      open.onerror = () => (open.error?.name === 'AbortError' ? resolve(null) : reject(open.error))
    })
    if (!db) return false
    try {
      if (!db.objectStoreNames.contains('keyval')) return false
      const raw = await new Promise<unknown>((resolve, reject) => {
        const get = db.transaction('keyval').objectStore('keyval').get('yeetcraft-query-cache-v1')
        get.onsuccess = () => resolve(get.result)
        get.onerror = () => reject(get.error)
      })
      if (typeof raw !== 'string') return false
      const cache = JSON.parse(raw) as { clientState: { queries: { queryKey: unknown[] }[] } }
      return cache.clientState.queries.some((query) => query.queryKey[0] === queryRoot)
    } finally {
      db.close()
    }
  }, root)
}

/** Counts PATCH responses that came back from the server (failed requests have none). */
function countAppliedPatches(page: Page): () => number {
  let applied = 0
  page.on('response', (response) => {
    if (isStatsBatchPatchResponse(response)) applied += 1
  })
  return () => applied
}

/**
 * Open Seb's profile with the editor link, go offline, and add one Alpha
 * death. The save must reach the outbox (not wait as a paused mutation): it
 * shows "Saved locally", editing is possible again, and the server is
 * unchanged.
 */
async function saveOneDeathOffline(page: Page, context: BrowserContext): Promise<void> {
  const { writeToken } = requireE2EEnvironment()
  await page.goto(buildTokenUnlockPath(playerProfilePath(PLAYER_SEB.slug), writeToken))
  await expect(page).not.toHaveURL(/token=/)
  await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()
  await expect.poll(() => persistedQueryCacheHas(page, 'player-stats-by-slug')).toBe(true)

  await context.setOffline(true)

  await page.getByRole('button', { name: 'Edit Stats' }).click()
  await page.getByRole('button', { name: `Increase deaths for ${DUNGEON_ALPHA.name}` }).click()
  await page.getByRole('button', { name: 'Done' }).click()

  await expect(savedLocallyStatus(page)).toBeVisible()
  await expect(page.getByText('EDITING', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeEnabled()
  await expect(dungeonBreakdownLink(page, DUNGEON_ALPHA.name)).toContainText(
    String(DUNGEON_ALPHA.baselineDeaths + 1),
  )
}

function savedLocallyStatus(page: Page) {
  return page.getByRole('status').filter({ hasText: /saved locally/i })
}

async function expectSyncedOnce(
  page: Page,
  request: Parameters<typeof getSebAlpha>[0],
  appliedPatches: () => number,
): Promise<void> {
  await expect(page.getByRole('status').filter({ hasText: /saved locally|sync/i })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Edit Stats' })).toBeEnabled()
  await expect(dungeonBreakdownLink(page, DUNGEON_ALPHA.name)).toContainText(
    String(DUNGEON_ALPHA.baselineDeaths + 1),
  )
  expect((await getSebAlpha(request)).deaths).toBe(DUNGEON_ALPHA.baselineDeaths + 1)
  expect(appliedPatches()).toBe(1)
}

test.describe.configure({ mode: 'serial' })

test.describe('offline outbox', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test.beforeEach(() => {
    resetAndVerifyBaseline()
  })

  test.afterEach(async ({ context }) => {
    await context.unrouteAll({ behavior: 'ignoreErrors' })
    await context.setOffline(false)
    tryResetAndVerifyBaseline()
  })

  test('an edit saved offline is queued, then syncs in the same page when the connection returns', async ({
    page,
    context,
    request,
  }) => {
    const appliedPatches = countAppliedPatches(page)
    await saveOneDeathOffline(page, context)
    expect((await getSebAlpha(request)).deaths).toBe(DUNGEON_ALPHA.baselineDeaths)
    expect(appliedPatches()).toBe(0)

    // The first attempt can race the browser's network coming back and fail;
    // the outbox then retries after its backoff (at most 30 s).
    const patchResponsePromise = page.waitForResponse(isStatsBatchPatchResponse, {
      timeout: 40_000,
    })
    await context.setOffline(false)

    const patchResponse = await patchResponsePromise
    assertPatchUsesHeaderAuth(patchResponse.request())
    expect(patchResponse.status()).toBe(200)
    await expectSyncedOnce(page, request, appliedPatches)
  })

  test('an edit saved offline survives a reload while offline, then syncs once online', async ({
    page,
    context,
    request,
  }) => {
    const appliedPatches = countAppliedPatches(page)
    await saveOneDeathOffline(page, context)

    // Reload while still offline. Playwright blocks service workers, so the
    // test serves the app shell the way the precache would (route.fetch()
    // uses Playwright's own network, which offline emulation does not cut).
    // The API stays unreachable. The queued edit must come back from
    // IndexedDB, not from memory.
    await context.route(APP_SHELL_ROUTE, async (route) => {
      await route.fulfill({ response: await route.fetch() })
    })
    await page.reload()
    await expect(page.getByRole('heading', { name: PLAYER_SEB.name, level: 1 })).toBeVisible()
    await expect(savedLocallyStatus(page)).toBeVisible()
    await expect(dungeonBreakdownLink(page, DUNGEON_ALPHA.name)).toContainText(
      String(DUNGEON_ALPHA.baselineDeaths + 1),
    )
    expect((await getSebAlpha(request)).deaths).toBe(DUNGEON_ALPHA.baselineDeaths)
    expect(appliedPatches()).toBe(0)

    // Online again. A shell served by route.fulfill() has no network address,
    // so Chromium's local-network-access check blocks its calls to the
    // loopback API; open the app normally, which syncs the outbox on start.
    // The write may still be in its backoff from the offline attempts, so
    // allow for the retry timer (at most 30 s).
    await context.unroute(APP_SHELL_ROUTE)
    await context.setOffline(false)
    const patchResponsePromise = page.waitForResponse(isStatsBatchPatchResponse, {
      timeout: 40_000,
    })
    await page.reload()

    const patchResponse = await patchResponsePromise
    assertPatchUsesHeaderAuth(patchResponse.request())
    expect(patchResponse.status()).toBe(200)
    await expectSyncedOnce(page, request, appliedPatches)
  })
})

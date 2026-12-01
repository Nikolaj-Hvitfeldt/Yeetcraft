import { lazy, type ComponentType, type LazyExoticComponent } from 'react'

/** sessionStorage key set while a reload for a missing route chunk is in progress. */
export const CHUNK_RELOAD_FLAG = 'yeetcraft:chunk-reload'

// Messages browsers use when a dynamic `import()` cannot load its chunk, e.g.
// an old hashed file that is gone after a deploy (or HTML served in its place).
const CHUNK_LOAD_ERROR_PATTERNS = [
  /Failed to fetch dynamically imported module/i, // Chromium
  /error loading dynamically imported module/i, // Firefox
  /Importing a module script failed/i, // Safari
  /is not a valid JavaScript MIME type/i,
  /Unable to preload CSS/i, // Vite preload helper
]

export function isChunkLoadError(error: unknown): boolean {
  if (!(error instanceof Error)) return false
  return CHUNK_LOAD_ERROR_PATTERNS.some((pattern) => pattern.test(error.message))
}

/**
 * Sets the reload flag. Returns false when it was already set (we reloaded
 * once and the chunk is still missing) or storage is unavailable (no way to
 * guard against a reload loop), so the caller must not reload again.
 */
function claimReload(): boolean {
  try {
    if (window.sessionStorage.getItem(CHUNK_RELOAD_FLAG) !== null) return false
    window.sessionStorage.setItem(CHUNK_RELOAD_FLAG, String(Date.now()))
    return true
  } catch {
    return false
  }
}

function clearReloadFlag(): void {
  try {
    window.sessionStorage.removeItem(CHUNK_RELOAD_FLAG)
  } catch {
    // Storage unavailable: nothing was stored.
  }
}

/**
 * Runs a route-chunk import. If the chunk is missing (stale tab after a
 * deploy), reloads the page once to pick up the new build; a second failure
 * in the same session is rethrown to the route error boundary.
 */
export async function importWithReload<T>(
  importer: () => Promise<T>,
  reload: () => void = () => window.location.reload(),
): Promise<T> {
  try {
    const module = await importer()
    clearReloadFlag()
    return module
  } catch (error) {
    if (!isChunkLoadError(error) || !claimReload()) throw error
    reload()
    // The page is reloading; never settle so nothing renders an error first.
    return new Promise<T>(() => {})
  }
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any -- matches React.lazy's own signature
export function lazyWithReload<T extends ComponentType<any>>(
  importer: () => Promise<{ default: T }>,
): LazyExoticComponent<T> {
  return lazy(() => importWithReload(importer))
}

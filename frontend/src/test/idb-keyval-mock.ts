/**
 * In-memory stand-in for idb-keyval, installed for every test in setup.ts.
 * Values are structured-cloned like IndexedDB does, and `set` stores before it
 * returns its promise. The map lives on globalThis so module instances loaded
 * after `vi.resetModules()` (a simulated second tab) share one "database".
 */
const globalStore = globalThis as typeof globalThis & { __idbKeyvalMock?: Map<string, unknown> }

export const idbStorage: Map<string, unknown> = (globalStore.__idbKeyvalMock ??= new Map())

let nextGetError: Error | null = null

/** Make the next `get` reject, like an IndexedDB open/read failure. */
export function failNextIdbGet(error = new Error('IndexedDB read failed')): void {
  nextGetError = error
}

export function resetIdbMock(): void {
  idbStorage.clear()
  nextGetError = null
}

export async function get<T>(key: string): Promise<T | undefined> {
  if (nextGetError) {
    const error = nextGetError
    nextGetError = null
    throw error
  }
  const value = idbStorage.get(key)
  return value === undefined ? undefined : (structuredClone(value) as T)
}

export function set(key: string, value: unknown): Promise<void> {
  idbStorage.set(key, structuredClone(value))
  return Promise.resolve()
}

export async function del(key: string): Promise<void> {
  idbStorage.delete(key)
}

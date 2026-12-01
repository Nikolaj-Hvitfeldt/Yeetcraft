/**
 * Exclusive, FIFO navigator.locks stand-in: one holder per lock name, shared by
 * every module instance in the test (like tabs of one origin).
 */
export function createLockManagerMock(): Pick<LockManager, 'request'> {
  const tails = new Map<string, Promise<unknown>>()
  return {
    request: ((name: string, callback: () => Promise<unknown>) => {
      const previous = tails.get(name) ?? Promise.resolve()
      const run = previous.then(() => callback())
      tails.set(
        name,
        run.catch(() => undefined),
      )
      return run
    }) as LockManager['request'],
  }
}

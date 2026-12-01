import { E2E_API_BASE_URL, E2E_COMPANION_API_KEY } from './constants'

export type E2EEnvironment = {
  testMode: string
  testDatabaseURL: string
  apiKey: string
  writeToken: string
}

export function requireE2EEnvironment(): E2EEnvironment {
  const testMode = process.env.YEETCRAFT_TEST_MODE?.trim()
  if (testMode !== '1') {
    throw new Error('YEETCRAFT_TEST_MODE must be set to 1 for Playwright E2E runs')
  }

  const testDatabaseURL = process.env.TEST_DATABASE_URL?.trim()
  if (!testDatabaseURL) {
    throw new Error('TEST_DATABASE_URL must be set for Playwright E2E runs')
  }

  if (!testDatabaseURLHasTestSuffix(testDatabaseURL)) {
    throw new Error('TEST_DATABASE_URL must be a postgres:// URI whose database name ends in _test')
  }

  const apiKey = process.env.API_KEY?.trim() ?? ''
  const writeToken = process.env.E2E_WRITE_TOKEN?.trim() ?? ''

  if (!apiKey) {
    throw new Error('API_KEY must be set for Playwright E2E runs')
  }

  if (!writeToken) {
    throw new Error('E2E_WRITE_TOKEN must be set for Playwright E2E runs')
  }

  if (apiKey !== writeToken) {
    throw new Error('API_KEY and E2E_WRITE_TOKEN must match for Playwright E2E runs')
  }

  return {
    testMode,
    testDatabaseURL,
    apiKey,
    writeToken,
  }
}

const TEST_DATABASE_NAME_TAIL = '_test'

/**
 * Same rule as the backend guard (`testdb.RequireTestDatabaseName`): the
 * database name must end in `_test` and have something before it, so
 * `prod_testimonials` or `staging_test_copy` are refused. A URL that cannot
 * be parsed is refused too.
 */
export function testDatabaseURLHasTestSuffix(databaseURL: string): boolean {
  let databaseName: string
  try {
    const parsed = new URL(databaseURL)
    databaseName = decodeURIComponent(parsed.pathname.replace(/^\//, ''))
  } catch {
    return false
  }
  return (
    databaseName.length > TEST_DATABASE_NAME_TAIL.length &&
    databaseName.endsWith(TEST_DATABASE_NAME_TAIL)
  )
}

export function buildWebServerEnvironment(environment: E2EEnvironment): Record<string, string> {
  return {
    ...process.env,
    YEETCRAFT_TEST_MODE: '1',
    TEST_DATABASE_URL: environment.testDatabaseURL,
    DATABASE_URL: environment.testDatabaseURL,
    API_KEY: environment.writeToken,
    COMPANION_API_KEY: E2E_COMPANION_API_KEY,
    SERVER_HOST: '127.0.0.1',
    SERVER_PORT: String(18080),
    VITE_API_BASE_URL: E2E_API_BASE_URL,
  } as Record<string, string>
}

export function redactSecrets(text: string, secrets: string[]): string {
  let redacted = text
  for (const secret of secrets) {
    if (!secret) continue
    redacted = redacted.split(secret).join('[REDACTED]')
  }
  return redacted
}

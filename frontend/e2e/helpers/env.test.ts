import { describe, expect, it } from 'vitest'
import { testDatabaseURLHasTestSuffix } from './env'

describe('testDatabaseURLHasTestSuffix', () => {
  it.each([
    'postgres://postgres@127.0.0.1:55432/yeetcraft_test?sslmode=disable',
    'postgresql://user:pw@localhost/yeetcraft_fix_j_test',
    'postgres://localhost/a_test',
  ])('accepts %s', (url) => {
    expect(testDatabaseURLHasTestSuffix(url)).toBe(true)
  })

  it.each([
    // Contains "_test" but does not end in it (refused by the backend guard too).
    'postgres://localhost/prod_testimonials',
    'postgres://localhost/staging_test_copy',
    // Nothing before the suffix.
    'postgres://localhost/_test',
    // No database name, or "_test" only outside the database name.
    'postgres://localhost/',
    'postgres://my_test@localhost/yeetcraft',
    'postgres://localhost/yeetcraft?application_name=x_test',
    // Not a URL: refused instead of searched for "_test".
    'host=localhost dbname=yeetcraft_test',
  ])('refuses %s', (url) => {
    expect(testDatabaseURLHasTestSuffix(url)).toBe(false)
  })
})

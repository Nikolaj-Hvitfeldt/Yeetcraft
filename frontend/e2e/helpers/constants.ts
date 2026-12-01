export const E2E_API_PORT = 18080
export const E2E_WEB_PORT = 14173
export const E2E_API_BASE_URL = `http://127.0.0.1:${E2E_API_PORT}`
export const E2E_WEB_BASE_URL = `http://127.0.0.1:${E2E_WEB_PORT}`
export const E2E_API_HEALTH_URL = `${E2E_API_BASE_URL}/api/health`

/**
 * Synthetic companion ingest key for the E2E API only (not a secret; >= 32
 * characters so ingest is enabled). Review specs upload deaths with it.
 */
export const E2E_COMPANION_API_KEY = 'e2e-companion-key-not-a-secret-0000000000000000'

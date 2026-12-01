import { createHash, randomUUID } from 'node:crypto'
import { expect, type APIRequestContext } from '@playwright/test'

import { E2E_API_BASE_URL, E2E_COMPANION_API_KEY } from './constants'

/** Synthetic seeded GUIDs and map ids (backend/db/testdata/seed.sql). */
export const SEB_GUID = 'Player-9999-00000001'
export const UNKNOWN_GUID = 'Player-9999-0000FFFF'
const ALPHA_MAP_ID = 9001

/** Contract v1 length-prefixed SHA-256 (CONTRACT.md "Deterministic identifiers"). */
function lengthPrefixedDigest(...fields: string[]): string {
  const hash = createHash('sha256')
  for (const field of fields) {
    const bytes = Buffer.from(field, 'utf8')
    const length = Buffer.alloc(4)
    length.writeUInt32BE(bytes.length)
    hash.update(length)
    hash.update(bytes)
  }
  return `sha256:${hash.digest('hex')}`
}

export type SyntheticDeath = {
  guid: string
  deathInstant: string
  runStart?: string
  mapId?: number
  spellId?: number
  /** Journal encounter id active at death; omitted = trash. */
  encounterId?: number
  /** Source NPC of the rank-1 cause. */
  creatureId?: number
}

function buildEvent(death: SyntheticDeath) {
  const runStart = death.runStart ?? '2025-03-01T20:00:00.000000000Z'
  const mapId = death.mapId ?? ALPHA_MAP_ID
  const keystoneLevel = 12
  const clientRunId = lengthPrefixedDigest(
    'yeetcraft-run-v1',
    runStart,
    String(mapId),
    String(keystoneLevel),
  )
  const clientEventId = lengthPrefixedDigest(
    'yeetcraft-death-v1',
    clientRunId,
    death.guid,
    death.deathInstant,
    '0',
  )
  return {
    clientEventId,
    characterGuid: death.guid,
    deathInstant: death.deathInstant,
    ordinal: 0,
    run: {
      clientRunId,
      challengeModeStartInstant: runStart,
      challengeMapId: mapId,
      keystoneLevel,
    },
    encounter: death.encounterId === undefined ? null : { encounterId: death.encounterId },
    causes: [
      {
        rank: 1,
        sourceType: 'spell',
        spellId: death.spellId ?? 1234,
        ...(death.creatureId === undefined ? {} : { creatureId: death.creatureId }),
        amount: 120000,
        overkill: 5000,
        confidence: 'medium',
      },
    ],
  }
}

/** Uploads deaths through the real companion ingest route; returns per-event outcomes. */
export async function uploadDeaths(request: APIRequestContext, deaths: SyntheticDeath[]) {
  const response = await request.post(`${E2E_API_BASE_URL}/api/companion/v1/deaths/batch`, {
    headers: { 'X-API-Key': E2E_COMPANION_API_KEY, 'Content-Type': 'application/json' },
    data: { schemaVersion: 1, batchId: randomUUID(), events: deaths.map(buildEvent) },
  })
  expect(response.status()).toBe(200)
  const body = (await response.json()) as {
    results: { outcome: string; code: string; serverEventId?: string }[]
  }
  return body.results
}

# Offline architecture

Yeetcraft is built to remain usable when the network is slow or unavailable: a PWA shell, persisted read cache, and a write outbox for edits.

## Layers

### 1. Service worker (vite-plugin-pwa / Workbox)

Configured in `frontend/vite.config.ts`:

| Concern | Strategy |
| ------- | -------- |
| App shell (JS/CSS/HTML/fonts) | Precache (WebP excluded from precache) |
| Local images (WebP/PNG/SVG) | Runtime **CacheFirst** (~30 days) |
| Fonts | Runtime **CacheFirst** (~1 year) |
| `/api/*` | **NetworkOnly** |
| SPA navigation | Fallback to `/index.html`; `/api` denylisted |

Updates use a prompt (`registerType: 'prompt'`) so a refresh does not interrupt mid-edit. See `AppUpdatePrompt.tsx`.

Vercel cache headers (`frontend/vercel.json`): long-cache hashed `/assets/*`; `must-revalidate` for `sw.js`, workbox, and the web manifest.

### 2. TanStack Query persistence

- Storage: IndexedDB via `idb-keyval` (`yeetcraft-query-cache-v1`)
- Max age: **7 days**
- Buster: a hash of `src/api/schemas.ts` and `src/lib/query-keys.ts`, injected
  at build time (`__QUERY_CACHE_SCHEMA_HASH__` in `vite.config.ts`). Restored
  queries skip Zod, so a cache written by a bundle with other schemas or query
  keys is discarded on restore. Deploys that change neither keep the cache.
- Persisted roots: seasons, leaders, dungeons, player roster (`players` /
  `player-roster`), player stats, dungeon leaderboard, and the Phase 7 public
  event views (`public-deaths`, `public-runs`, `nemesis-boss`; GUID-free, so
  safe to store). Adding them changed `query-keys.ts`, so the first deploy with
  Phase 7 discards each browser's saved cache once (the buster above).
- `networkMode: 'offlineFirst'`
- Stale time ~5 minutes; GC ~24 hours

### 3. Connection UX

`OnlineStatusProvider` + connection state machine drive banners such as “Offline — showing saved data.” States cover restoring cache, first load, slow cold start, reconnecting, cached refresh, offline-with-cache, and offline-without-cache.

### 4. Write outbox

Pending `PATCH /api/stats/batch` payloads are queued locally and flushed when online. UI surfaces pending/failed/conflict sync via `PendingSyncStatus` and `WriteOutboxSyncListener`.

- **Offline saves.** The stats save mutation (`hooks/useSetPlayerStats.ts`)
  uses `networkMode: 'always'`, so it runs while the browser is offline
  instead of being paused by TanStack Query. The request fails with a network
  error and the edit is queued in the outbox at once: the profile shows "Saved
  locally — waiting to sync", the editor can edit again, and the edit survives
  closing or reloading the tab. Death reclassifications on the Review page are
  queued in the outbox directly and never go through a paused mutation.

- **Auth scope.** Each write stores `authScope`, a SHA-256 fingerprint
  (`sha256:<hex>`) of the write key it was queued under, never the key itself.
  A write is sent only while the stored key has the same fingerprint. Raw keys
  stored by older builds are replaced by their fingerprint on load.
- **Shared by all tabs.** IndexedDB (`yeetcraft-write-outbox-v1`) is the source
  of truth. Every change re-reads the stored outbox and writes it back inside
  one critical section (`navigator.locks` lock `yeetcraft-outbox-store`, plus an
  in-tab queue), so one tab never saves a stale copy over another tab's edit.
  After a change a tab posts on the `yeetcraft-outbox` BroadcastChannel; other
  tabs re-read, overlay queued edits on their caches, and refetch what a synced
  write touched. Only one tab sends at a time (lock `yeetcraft-outbox-sync`),
  and each write is re-read and claimed just before it is sent. After a failed
  send, re-reading the write and recording the failure (backoff, `failed` or
  `conflict`) happen in one critical section, so an edit another tab makes
  after the failure is never given the old send's status.
- **Syncing lease.** A `syncing` write carries a lease (owner tab, expiry). A
  newly opened tab no longer resets it to `pending`. A tab that holds the sync
  lock releases `syncing` writes left behind by a closed tab; without
  `navigator.locks`, only an expired lease (2 minutes) is released.
- **Backoff.** A retryable failure (network, timeout, 5xx) keeps the write
  `pending` and sets `nextAttemptAt` (2 s × 2^attempts, at most 30 s). The loop
  never sleeps: it skips writes that are not due, sends the rest, and then sets
  a timer for the earliest `nextAttemptAt`. Sync also runs on reconnect, on a
  new edit, on window focus, and when the tab becomes visible. After 5 attempts
  the write is `failed`.
- **Validation.** Stored entries are checked with a Zod schema on every read.
  Malformed entries move to `yeetcraft-write-outbox-v1-quarantine` instead of
  breaking the outbox. A failed first read is retried on the next call instead
  of failing until reload.
- **Applied but unreadable.** A 2xx write response that is JSON but fails the
  response schema means the server applied the write. The write is settled as
  applied and the affected queries are refetched; it is never resent. A 2xx
  body that is not JSON at all (for example an SPA rewrite serving
  `index.html`) is an unreadable response (`validation`), not an auth error.

Write statuses (`frontend/src/lib/write-outbox/types.ts`):

| Status | Meaning | Sent automatically? |
| ------ | ------- | ------------------- |
| `pending` / `syncing` | Queued; shown optimistically on cached reads | Yes, with backoff (`nextAttemptAt`) |
| `failed` | Permanent error or retries exhausted | No. "Retry now" resends the same payload |
| `conflict` | Server answered `stale_revision` (ADR 002) | **No.** Not by the sync loop, not by "Retry now", not by the global retry |

#### Revision-protected edits (ADR 002, frontend side)

[ADR 002](./adr/002-revision-protected-adjustment-ledger.md) makes stats edits
compare-and-set. Both sides are implemented (backend in Phase 3, frontend in
Phase 4). Every field below is still **optional** in the schemas, so the client
also works against a backend without revision support: no revision on reads
means no `expectedRevision` on writes.

- **Editor reads.** Each `dungeons[]` row of the player stats responses may
  carry `revision` (a non-negative integer for the player × season × dungeon
  cell). `PlayerDungeonStatsSchema` in `frontend/src/api/schemas.ts` parses it.
- **PATCH.** Each stat row sends `expectedRevision`: the revision cloned into
  the edit draft when editing started, i.e. what the user saw. A refetch
  during editing does not move it forward. Response rows may return the new
  `revision`, which the client writes into cached stats so a quick second edit
  does not conflict with itself.
- **Queued merges.** While a queued write is `pending`/`syncing` (and so shown
  optimistically), a newer edit for the same dungeon keeps the queued row's
  `expectedRevision`, because the newer edit was made on top of the queued
  values. A write in `conflict` stays in `conflict` when more edits merge into
  it.
- **Stale detection.** Only a 409 whose body has the stable code
  `stale_revision` is stale. The backend sends
  `{ "error": "stale_revision", "message": "…", "conflicts": [...] }`. The
  client reads the code from `error` (string), `code`, or `error.code`, and
  ignores `conflicts`. Any other 409, including one with no recognizable code
  (for example a proxy page), is a non-retryable `failed` write. It is not a
  conflict, so it can't loop through re-apply. The server's revision check
  still blocks a stale overwrite if it is retried manually.
- **On stale** (background sync or an online save):
  1. The payload is kept in the outbox with status `conflict` and is never
     dropped or resent blindly.
  2. Optimistic values are rolled back, and player stats, leaders and dungeon
     queries are invalidated, so the user sees the newer server totals.
  3. The profile's `PendingSyncStatus` lists the queued totals with two
     actions:
     - **Re-apply my edit.** Fetch fresh player stats (network, not cache),
       keep the user's absolute totals, replace each row's `expectedRevision`
       with the fresh revision, and queue the write again. If the server moved
       on again, it returns to `conflict`. If the fetch fails, the write stays
       in `conflict` with the reason shown.
     - **Discard my edit.** Remove the write and refetch server totals.
  4. On other pages, the global connection banner says a saved edit needs
     review. It offers no retry.
- **Direct saves.** An online edit is sent directly only when no `pending` or
  `syncing` write exists for that player × season (in any tab). Otherwise it
  joins the outbox, so it cannot race the queued send with the same baseline
  revision. A successful direct save removes only the dungeons it covered from
  a queued write, so queued edits for other dungeons, including ones in
  conflict, are not dropped.
- **Seasons.** Optimistic overlays and returned revisions apply only to cached
  responses for the edited player **and** season. Dungeons are shared across
  seasons, so a by-slug entry is matched on its resolved `season.id`.
- **Edits during a sync.** Each write has a `version` counter. Every payload
  or user-driven status change increments it; sync bookkeeping does not.
  A sync detects that a write changed while its request was in flight by
  comparing the write id and `version`, not `updatedAt`, so an edit in the
  same millisecond is still seen. Rows the server accepted are dropped, newer
  rows stay queued, and a `conflict` is never lifted. A `stale_revision` 409
  marks only the write that was sent as `conflict`; a write created under the
  same key while the request was in flight is left queued. Each write is re-read
  just before sending, so an edit made while earlier writes were syncing is
  not sent stale. Writes persisted before `version` existed count as
  version 0.

#### Death reclassification (Phase 5)

The Review page queues `correct-death-event` writes (one per event, dedupe key
`correct-death-event:{eventId}`) for `POST /api/death-events/{eventId}/corrections`.

- **Payload.** `expectedEventRevision` is the event revision the editor saw.
  `idempotencyKey` is a fresh UUID for every new body, so automatic retries of
  the same body are idempotent on the server and a changed body never reuses a
  key. `actor` is `website-editor` (one shared `API_KEY` principal).
- **Optimistic display.** A `pending`, `syncing`, or `failed` write shows its
  target category on the card. Choosing the server category again cancels the
  queued change. Choosing another one replaces the target but keeps the base
  revision, so a change someone else made in between still conflicts.
- **Stale.** A 409 `stale_event_revision` parks the write in `conflict`, like
  `stale_revision`. It is never resent by the sync loop, "Retry now", or the
  global retry. The card shows the server category, the editor's choice, and:
  - **Re-apply my change.** Fetch the event fresh. If it already has the chosen
    category the write is dropped; otherwise it is queued again on the current
    revision with a new key.
  - **Discard my change.**
- **Edited mid-flight.** If the server applied the sent change while the editor
  picked another one, the write is re-based on the returned
  `eventRevisionAfter` (or dropped if it now matches).
- A 422 (`transition_not_allowed`) is a permanent failure and is not retried.
- Queued changes for deaths hidden by the current filters are listed above the
  feed. On other pages the banner points to the Review page.
- Review queries (`death-events`, `death-event`, `review-items`) are never
  persisted to IndexedDB (the queue carries GUIDs). Offline without data, the
  page says so. Mapping fixes (link character or dungeon, re-check) need a
  connection and are not queued.

Code: `lib/write-outbox/sync.ts` (stale to `conflict`),
`lib/write-outbox/resolve-conflict.ts` (re-apply / discard),
`lib/write-outbox/store.ts`, `hooks/useSetPlayerStats.ts`,
`hooks/usePlayerProfileEdit.ts`.

## Cold starts

API fetches use a **45s** timeout to tolerate Render Free cold starts (`fetch-with-timeout.ts`). The connection banner can show a slow-first-load message after a short delay.

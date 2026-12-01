# Characters and Boss Nemesis

How WoW characters are modelled in Yeetcraft today, and the proposed semantics
for a future **Nemesis Boss** insight.

| Field | Value |
| --- | --- |
| Status | Characters: implemented (migration `003_characters.sql`, public roster, profile tags). Nemesis Boss: proposed, not implemented |
| Primary repository | `Yeetcraft` |
| Related repository | `yeetcraft-companion` (separate product and Git history) |

This document started as the hand-off brief for the character slice. That
slice has shipped; the sections below describe what exists. The Nemesis Boss
part is still a proposal. Re-read the source before relying on any detail here.

---

## Character model (implemented)

### Database and API

- `characters` (`backend/db/schema.sql`, migration `003_characters.sql`):
  `player_id`, `name`, nullable `realm` / `region` / `class_key`, nullable
  unique `guid`, `active`, `display_order`; unique `(player_id, name)`.
- A **player** is the real person and the statistics owner. One player may own
  several characters. Displayed statistics stay player × season × dungeon;
  there are no per-character totals.
- Real GUIDs are never committed. They are set through private operations or,
  since Phase 5, from a held companion upload on the Review page
  (`POST /api/review-items/{itemId}/assign-character`, which only attaches a
  GUID to an existing character without one).
- Public `GET /api/players` returns players with ordered characters and
  **never** includes `guid` ([API.md](./API.md#player-roster)).
- No route creates characters or edits their metadata (the only write is the
  GUID assignment above); rows come from migrations and database operations.
  Players and characters are never created from companion data.

### Frontend

- Profile character tags load from `GET /api/players` (`usePlayerRoster`).
  `classKey` maps to the existing `wowClass`. Roster queries persist under the
  `players` / `player-roster` roots ([OFFLINE.md](./OFFLINE.md)).
- Roles and avatar keys remain in `frontend/src/data/player-characters.ts`
  (`PLAYERS_BY_KEY`). Leaderboard rows show roles only, no character tags.
- The hardcoded character lists are a **temporary fallback** when the roster
  has no persisted cache (offline first visit or a failed fetch).
  Unknown/guest players keep a synthetic `{ name: displayName }` tag.
- Character tags are cosmetic.

### Companion identity

Companion uploads identify a character only by `characterGuid`. Ingest maps it
to `characters.guid`; an unknown GUID is held for review
(`unknown_character`), never turned into a new character
([API.md](./API.md#companion-ingest)).

---

## Nemesis Boss (proposed, not implemented)

### Existing terminology

`frontend/src/components/profile/NemesisCard.tsx` presents **Nemesis
Dungeon**, computed client-side from dungeon aggregate mistakes. Do not rename
or overload it. Boss UI should use a distinct component and API field, such as
`NemesisBossCard` and `nemesisBoss`.

### Proposed definition

> A player's Nemesis Boss is the boss encounter during which that player has
> accumulated the most accepted deaths across all owned characters.

Proposed rules:

- aggregate by player across alts by default;
- count accepted death events with a non-null encounter;
- exclude trash deaths (`encounter_id` is null);
- keep the boss encounter separate from the literal killing source;
- a death to an add during an active boss encounter counts toward that boss;
- do not infer it from dungeon aggregates;
- tie behavior: **open question**, to settle when the read is designed.

### What exists and what is missing

| Requirement | State |
| --- | --- |
| Canonical death events with player, character, run, and nullable encounter | Exists: `death_events` (`encounter_id` = raw journal encounter ID, `null` = trash), `companion_runs` |
| Website classification (`death` / `yeet` / `ignored`) | Exists: corrections ([ADR 001](./adr/001-post-ingest-classification-and-corrections.md)) |
| Versioned, idempotent companion ingest | Exists: `POST /api/companion/v1/deaths/batch` |
| Reconciliation with manual aggregates | Exists: adjustment ledger ([ADR 002](./adr/002-revision-protected-adjustment-ledger.md)) |
| Encounter catalog (dungeon, journal encounter ID, name, order) | Missing: there is no `encounters` table |
| Nemesis Boss read and UI | Missing |

Do not add a placeholder card with fabricated or empty data. Deaths recorded
only as manual or legacy totals have no encounter and can never count toward a
Nemesis Boss.

---

## Code map

- Backend: `backend/db/migrations/003_characters.sql`,
  `backend/internal/repository/players.go`, `backend/internal/handler/players.go`
- Frontend: `frontend/src/hooks/usePlayerRoster.ts`,
  `frontend/src/data/player-characters.ts`,
  `frontend/src/utils/player-characters.ts`,
  `frontend/src/components/ui/CharacterTag.tsx`,
  `frontend/src/components/profile/`
- Tests: `backend/internal/handler/players_test.go`,
  `backend/internal/repository/players_integration_test.go`,
  `frontend/src/hooks/usePlayerRoster.test.tsx`

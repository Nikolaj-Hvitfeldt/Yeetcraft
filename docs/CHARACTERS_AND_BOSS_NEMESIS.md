# Characters and Boss Nemesis

How WoW characters are modelled in Yeetcraft, and the semantics of the
**Nemesis Boss** insight.

| Field | Value |
| --- | --- |
| Status | Characters: implemented (migration `003_characters.sql`, public roster, profile tags). Nemesis Boss: implemented (Phase 7, migration `008_encounter_and_cause_name_catalogs.sql`) |
| Primary repository | `Yeetcraft` |
| Related repository | `yeetcraft-companion` (separate product and Git history) |

This document started as the hand-off brief for the character slice. That
slice has shipped, and so has Nemesis Boss (Phase 7); the sections below
describe what exists. Re-read the source before relying on any detail here.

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

## Nemesis Boss (implemented, Phase 7)

### Terminology

`frontend/src/components/profile/NemesisCard.tsx` presents **Nemesis
Dungeon**, computed client-side from dungeon aggregate mistakes. It is
unchanged. Nemesis Boss is a separate component and API field:
`NemesisBossCard` and `nemesisBoss`
(`GET /api/players/{playerId}/nemesis-boss`, [API.md](./API.md#nemesis-boss)).

### Definition

> A player's Nemesis Boss is the boss encounter during which that player,
> across all their characters, has the most accepted deaths in the season.
> It is shown only when the encounter catalog can name it.

- **Across alts:** counted by `death_events.player_id`, so every character of
  the player counts.
- **Accepted deaths:** canonical `death_events` with category `death` or
  `yeet` (a yeet is still a death at that boss, and Nemesis Dungeon also counts
  both). `ignored` events never count. Held companion uploads live in
  `companion_review_items` and are never read.
- **Boss, not killer:** the encounter is the one active at death
  (`death_events.encounter_id`), whatever the killing source was, so a death to
  an add during a boss counts for that boss.
- **Ranked over every boss, named from the catalog:** trash (`encounter_id`
  null) never counts. Every boss encounter is ranked, whether or not it has an
  `encounters` row for the event's dungeon (`dungeon_id` +
  `journal_encounter_id`). If the top-ranked one has no row (unknown boss, or
  an id reported in the wrong dungeon), the result is `null` and the card is
  hidden: naming the runner-up would name the wrong boss while the catalog is
  only partly filled. Add the catalog row and the card appears on the next
  read. The boss share (`bossMistakes`) counts every boss death, catalogued or
  not.
- **Season:** the selected season (empty = current), like every profile stat.
- Deaths recorded only as manual or legacy totals have no encounter and can
  never count.

### Tie rule (decided in Phase 7)

When two bosses have the same number of accepted deaths, the one where the
player **died most recently** wins: it is the boss that is beating them now.
If those are equal too, the order is dungeon name, then the encounter's
`display_order`, then the journal encounter id, so the result is always
deterministic.

### No placeholder

`nemesisBoss` is `null` when there is no accepted boss death, or the top-ranked
boss is not in the catalog, and the profile then renders no card at all (also while loading or on error). The
card never shows zeros or invented data.

### Encounter catalog

`encounters` (`backend/db/schema.sql`, migration 008): primary key
(`dungeon_id`, `journal_encounter_id`), `name`, `display_order`. Owner-maintained
with SQL like `challenge_map_id`; no route writes it. Committed seed data is
synthetic only (`backend/db/testdata/seed.sql`: ids 90011, 90012, 90021). For
the hosted database, insert real rows by hand, for example:

```sql
insert into encounters (dungeon_id, journal_encounter_id, name, display_order)
values ('<dungeon uuid>', <journal encounter id>, '<boss name>', 1)
on conflict (dungeon_id, journal_encounter_id) do update
set name = excluded.name, display_order = excluded.display_order;
```

`spell_names` and `creature_names` (same migration) name the rank-1 cause on
the public deaths view the same way.

---

## Code map

- Backend: `backend/db/migrations/003_characters.sql`,
  `backend/db/migrations/008_encounter_and_cause_name_catalogs.sql`,
  `backend/internal/repository/players.go`,
  `backend/internal/repository/public_events.go` (`GetNemesisBoss`),
  `backend/internal/handler/players.go`, `backend/internal/handler/public_events.go`
- Frontend: `frontend/src/hooks/usePlayerRoster.ts`,
  `frontend/src/hooks/usePublicEvents.ts` (`useNemesisBoss`),
  `frontend/src/data/player-characters.ts`,
  `frontend/src/utils/player-characters.ts`,
  `frontend/src/components/ui/CharacterTag.tsx`,
  `frontend/src/components/profile/` (`NemesisBossCard.tsx`)
- Tests: `backend/internal/handler/players_test.go`,
  `backend/internal/handler/public_events_test.go`,
  `backend/internal/repository/players_integration_test.go`,
  `backend/internal/repository/public_events_integration_test.go`
  (`TestNemesisBossCountsAcrossAltsAndBreaksTies`),
  `frontend/src/hooks/usePlayerRoster.test.tsx`,
  `frontend/src/components/profile/NemesisBossCard.test.tsx`

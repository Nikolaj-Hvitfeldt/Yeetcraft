# Architecture decision records

> **Status: both ADRs accepted and implemented** (backend in Phase 3, frontend
> `expectedRevision` in Phase 4, website review and corrections UI in Phase 5).
> The ADR texts are kept as reviewed; implementation choices they left open are
> recorded in [Phase 3 decisions](../../contracts/companion/v1/IMPLEMENTATION_MAP.md#phase-3-decisions-implementation-not-wire-changes)
> and [Phase 5 decisions](../../contracts/companion/v1/IMPLEMENTATION_MAP.md#phase-5-website-review).

Yeetcraft ADRs record server behavior specified during Phase 1 contract work,
before it was implemented. Each ADR has two parts:

- **Verified current behavior** — the repository as it was when the ADR was
  written (before Phase 3). It no longer describes the code.
- **Decision** — the behavior Phases 3–5 implemented, except where an ADR's
  status banner says otherwise (for example, `expectedRevision` is still
  optional). Implemented behavior is documented in [`../API.md`](../API.md)
  and [`../OFFLINE.md`](../OFFLINE.md).

Companion v1 remains **ingest-only**. Classification, corrections, and
aggregate reconciliation are Yeetcraft-internal concerns documented here, not
part of the companion wire contract.

| ADR | Topic | Companion wire impact |
| --- | ----- | --------------------- |
| [001](./001-post-ingest-classification-and-corrections.md) | Website-owned `death` / `yeet` / `ignored` classification and correction transitions | None — ingest assigns default `category = death` only |
| [002](./002-revision-protected-adjustment-ledger.md) | Derived `player_dungeon_stats`, legacy baseline, manual adjustments, `expectedRevision` on `PATCH /api/stats/batch` | None — companion does not call aggregate PATCH |

## Related documentation

| Document | Role |
| -------- | ---- |
| [`../ARCHITECTURE.md`](../ARCHITECTURE.md) | Verified system context |
| [`../API.md`](../API.md) | Verified implemented routes |
| [`../OFFLINE.md`](../OFFLINE.md) | Browser outbox for aggregate PATCH |
| [`../CHARACTERS_AND_BOSS_NEMESIS.md`](../CHARACTERS_AND_BOSS_NEMESIS.md) | Character model and Nemesis Boss brief |
| [`../../contracts/companion/v1/CONTRACT.md`](../../contracts/companion/v1/CONTRACT.md) | Canonical companion ingest contract (WP1–WP3) |
| [`../../contracts/companion/v1/IMPLEMENTATION_MAP.md`](../../contracts/companion/v1/IMPLEMENTATION_MAP.md) | WP5 Yeetcraft Phase 3 and Phase 5 file map |

Companion Phase 2 is mapped in the sibling repository at `yeetcraft-companion/docs/PHASE_2_FILE_MAP.md`.

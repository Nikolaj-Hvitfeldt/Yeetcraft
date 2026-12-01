-- Phase 7: reference catalogs for the public event views and Nemesis Boss.
-- Additive and idempotent: three new tables, nothing existing is altered, so
-- the backend currently deployed keeps working before and after this runs.
-- Apply before deploying the backend that serves /api/deaths, /api/runs and
-- /api/players/{playerId}/nemesis-boss (those reads join these tables).
-- Keep aligned with backend/db/schema.sql.
--
-- The companion v1 wire carries only numeric ids (contract: "Encounter names,
-- boss display strings, and NPC GUIDs are not on the wire"), so names come
-- from these owner-maintained catalogs. Rows are added with SQL by the owner;
-- no route writes them. An id without a catalog row is shown without a name.
--
-- Apply with:
--   psql -1 -v ON_ERROR_STOP=1 -f 008_encounter_and_cause_name_catalogs.sql

begin;

set local lock_timeout = '5s';

-- Boss encounters per dungeon, keyed by the journal encounter id the companion
-- sends as death_events.encounter_id. display_order is the in-dungeon order.
create table if not exists encounters (
  dungeon_id uuid not null references dungeons(id) on delete cascade,
  journal_encounter_id int not null,
  name text not null,
  display_order int not null default 0,
  created_at timestamptz not null default now(),

  primary key (dungeon_id, journal_encounter_id),
  constraint encounters_journal_encounter_id_chk check (journal_encounter_id between 1 and 999999),
  constraint encounters_name_chk check (char_length(name) between 1 and 128),
  constraint encounters_display_order_chk check (display_order >= 0)
);

-- Display names for rank-1 cause ids (spell = ability, creature = source NPC).
create table if not exists spell_names (
  spell_id int primary key,
  name text not null,

  constraint spell_names_spell_id_chk check (spell_id between 1 and 999999),
  constraint spell_names_name_chk check (char_length(name) between 1 and 128)
);

create table if not exists creature_names (
  creature_id int primary key,
  name text not null,

  constraint creature_names_creature_id_chk check (creature_id between 1 and 999999),
  constraint creature_names_name_chk check (char_length(name) between 1 and 128)
);

-- Backend-only access on Supabase (same rule as every other table).
alter table encounters enable row level security;
alter table spell_names enable row level security;
alter table creature_names enable row level security;

commit;

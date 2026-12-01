create extension if not exists pgcrypto;
create extension if not exists btree_gist;

create table seasons (
  id uuid primary key default gen_random_uuid(),
  name text not null unique,
  expansion text,
  -- Website current-season flag only; never ingest authority.
  is_current boolean not null default false,
  starts_at timestamptz,
  ends_at timestamptz,
  created_at timestamptz not null default now(),

  constraint seasons_bounds_both_or_neither_chk check (
    (starts_at is null and ends_at is null)
    or (starts_at is not null and ends_at is not null and starts_at < ends_at)
  ),
  constraint seasons_bounds_non_overlapping exclude using gist (
    tstzrange(starts_at, ends_at, '[)') with &&
  ) where (starts_at is not null and ends_at is not null)
);

create unique index one_current_season
on seasons (is_current)
where is_current = true;

create table players (
  id uuid primary key default gen_random_uuid(),
  display_name text not null unique,
  avatar_url text,
  created_at timestamptz not null default now(),
  -- URL slug, the same rule as backend/internal/slug.ToSlug and the frontend
  -- toSlug. Unique, so two display names can never share one profile URL.
  slug text generated always as (
    trim(both '-' from regexp_replace(lower(display_name), '[^a-z0-9]+', '-', 'g'))
  ) stored
);

create unique index players_slug_key
on players (slug);

create table characters (
  id uuid primary key default gen_random_uuid(),
  player_id uuid not null references players(id) on delete cascade,
  name text not null,
  realm text,
  region text,
  class_key text,
  guid text unique,
  active boolean not null default true,
  display_order int not null default 0,
  created_at timestamptz not null default now(),

  unique (player_id, name)
);

create index characters_player_order_idx
on characters (player_id, display_order, name);

create table dungeons (
  id uuid primary key default gen_random_uuid(),
  name text not null unique,
  short_name text,
  challenge_map_id integer unique,
  created_at timestamptz not null default now()
);

create table season_dungeons (
  season_id uuid not null references seasons(id) on delete cascade,
  dungeon_id uuid not null references dungeons(id) on delete cascade,
  display_order int not null default 0,

  primary key (season_id, dungeon_id)
);

-- Aggregate cell revision per player x season x dungeon (ADR 002). Since Phase 3
-- this table stores no totals: displayed deaths/yeets come only from the
-- player_dungeon_totals view. revision is the compare-and-set token for PATCH
-- expectedRevision; a cell without a row has revision 0.
create table player_dungeon_stats (
  player_id uuid not null references players(id) on delete cascade,
  season_id uuid not null,
  dungeon_id uuid not null,

  updated_at timestamptz not null default now(),
  revision int not null default 0,

  constraint player_dungeon_stats_revision_non_negative_chk check (revision >= 0),

  primary key (player_id, season_id, dungeon_id),
  foreign key (season_id, dungeon_id)
    references season_dungeons(season_id, dungeon_id)
    on delete cascade
);

create index player_dungeon_stats_season_idx
on player_dungeon_stats (season_id);

create index player_dungeon_stats_player_season_idx
on player_dungeon_stats (player_id, season_id);

create index season_dungeons_season_order_idx
on season_dungeons (season_id, display_order);

-- Phase 3 (companion ingest, ADR 001, ADR 002). Keep aligned with
-- migrations/005_companion_ingest_and_adjustment_ledger.sql.

-- Legacy baseline (reason = legacy_import, immutable after import) and one replaceable
-- manual adjustment per player x season x dungeon x category (reason = manual).
-- legacy_import rows are only ever inserted; no application code path updates them.
create table stat_adjustments (
  player_id uuid not null references players(id) on delete cascade,
  season_id uuid not null,
  dungeon_id uuid not null,
  category text not null,
  reason text not null,
  amount int not null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),

  primary key (player_id, season_id, dungeon_id, category, reason),
  foreign key (season_id, dungeon_id)
    references season_dungeons(season_id, dungeon_id)
    on delete cascade,
  constraint stat_adjustments_category_chk check (category in ('death', 'yeet')),
  constraint stat_adjustments_reason_chk check (reason in ('legacy_import', 'manual')),
  constraint stat_adjustments_legacy_non_negative_chk check (reason <> 'legacy_import' or amount >= 0)
);

-- One row per companion batchId: request-body fingerprint and ordered results for replay.
create table companion_ingest_batches (
  batch_id uuid primary key,
  body_sha256 text not null,
  installation_id uuid,
  event_count int not null,
  accepted_count int not null default 0,
  duplicate_count int not null default 0,
  needs_review_count int not null default 0,
  rejected_count int not null default 0,
  results jsonb not null default '[]'::jsonb,
  received_at timestamptz not null default now(),

  constraint companion_ingest_batches_body_sha256_chk check (body_sha256 ~ '^[0-9a-f]{64}$'),
  constraint companion_ingest_batches_event_count_chk check (event_count between 1 and 500),
  constraint companion_ingest_batches_counts_chk check (
    accepted_count >= 0 and duplicate_count >= 0 and needs_review_count >= 0 and rejected_count >= 0
  )
);

-- Immutable Mythic+ run context. A pure function of client_run_id (hash-verified on ingest).
create table companion_runs (
  id uuid primary key default gen_random_uuid(),
  client_run_id text not null unique,
  challenge_mode_start_instant text not null,
  challenge_mode_started_at timestamptz not null,
  challenge_map_id int not null,
  keystone_level int not null,
  created_at timestamptz not null default now(),

  constraint companion_runs_client_run_id_chk check (client_run_id ~ '^sha256:[0-9a-f]{64}$'),
  constraint companion_runs_challenge_map_id_chk check (challenge_map_id between 1 and 999999),
  constraint companion_runs_keystone_level_chk check (keystone_level between 0 and 99)
);

-- Canonical accepted death events. category is website-owned after ingest (ADR 001);
-- revision is the per-event compare-and-set token for corrections.
-- Foreign keys deliberately do not cascade: deleting a player, season, or
-- season_dungeons link that has canonical events (or their correction audit) fails
-- instead of silently erasing ingested history.
create table death_events (
  id uuid primary key default gen_random_uuid(),
  client_event_id text not null unique,
  fingerprint text not null,
  run_id uuid not null references companion_runs(id),
  character_id uuid not null references characters(id),
  player_id uuid not null references players(id),
  season_id uuid not null,
  dungeon_id uuid not null,
  character_guid text not null,
  death_instant text not null,
  died_at timestamptz not null,
  ordinal int not null,
  encounter_id int,
  season_hint_id uuid,
  category text not null default 'death',
  revision int not null default 1,
  first_batch_id uuid not null references companion_ingest_batches(batch_id),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),

  foreign key (season_id, dungeon_id)
    references season_dungeons(season_id, dungeon_id),
  constraint death_events_client_event_id_chk check (client_event_id ~ '^sha256:[0-9a-f]{64}$'),
  constraint death_events_fingerprint_chk check (fingerprint ~ '^[0-9a-f]{64}$'),
  constraint death_events_ordinal_chk check (ordinal >= 0),
  constraint death_events_encounter_id_chk check (encounter_id is null or encounter_id between 1 and 999999),
  constraint death_events_category_chk check (category in ('death', 'yeet', 'ignored')),
  constraint death_events_revision_chk check (revision >= 1)
);

create index death_events_cell_idx
on death_events (player_id, season_id, dungeon_id, category);

create index death_events_run_idx
on death_events (run_id);

create index death_events_character_idx
on death_events (character_id);

-- Keyset paging of the Review page death-event feed: order by (died_at desc, id desc).
create index death_events_died_at_id_idx
on death_events (died_at desc, id desc);

-- Ranked cause evidence (at most three per event). No names, realms, or player GUIDs.
create table death_event_causes (
  death_event_id uuid not null references death_events(id) on delete cascade,
  rank smallint not null,
  source_type text not null,
  spell_id int,
  creature_id int,
  environmental_type text,
  amount bigint not null,
  overkill bigint not null,
  confidence text not null,

  primary key (death_event_id, rank),
  constraint death_event_causes_rank_chk check (rank between 1 and 3),
  constraint death_event_causes_source_type_chk check (source_type in ('spell', 'range', 'melee', 'environmental')),
  constraint death_event_causes_spell_id_chk check (spell_id is null or spell_id between 1 and 999999),
  constraint death_event_causes_creature_id_chk check (creature_id is null or creature_id between 1 and 999999),
  constraint death_event_causes_environmental_type_chk check (
    environmental_type is null or octet_length(environmental_type) between 1 and 64
  ),
  constraint death_event_causes_amount_chk check (amount between 0 and 9999999999),
  constraint death_event_causes_overkill_chk check (overkill between 0 and 9999999999),
  constraint death_event_causes_confidence_chk check (confidence in ('high', 'medium', 'low')),
  constraint death_event_causes_spell_required_chk check (
    source_type not in ('spell', 'range') or spell_id is not null
  ),
  constraint death_event_causes_environmental_required_chk check (
    source_type <> 'environmental' or environmental_type is not null
  )
);

-- Quarantine for needs_review outcomes (unknown GUID, unmapped map, season review).
-- Never aggregated. event_payload is the schema-valid wire event (GUID only, no names).
create table companion_review_items (
  id uuid primary key default gen_random_uuid(),
  client_event_id text not null unique,
  fingerprint text not null,
  run_id uuid not null references companion_runs(id),
  character_guid text not null,
  reason_code text not null,
  status text not null default 'open',
  event_payload jsonb not null,
  first_batch_id uuid not null references companion_ingest_batches(batch_id),
  last_batch_id uuid not null references companion_ingest_batches(batch_id),
  resolved_death_event_id uuid references death_events(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),

  constraint companion_review_items_client_event_id_chk check (client_event_id ~ '^sha256:[0-9a-f]{64}$'),
  constraint companion_review_items_fingerprint_chk check (fingerprint ~ '^[0-9a-f]{64}$'),
  constraint companion_review_items_reason_code_chk check (
    reason_code in ('unknown_character', 'unmapped_challenge_map', 'season_needs_review')
  ),
  constraint companion_review_items_status_chk check (status in ('open', 'resolved'))
);

create index companion_review_items_open_idx
on companion_review_items (reason_code, created_at)
where status = 'open';

-- Append-only website correction audit, also the correction idempotency store (ADR 001).
create table death_event_corrections (
  id uuid primary key default gen_random_uuid(),
  idempotency_key uuid not null unique,
  request_fingerprint text not null,
  death_event_id uuid not null references death_events(id),
  actor text not null,
  from_category text not null,
  to_category text not null,
  event_revision_before int not null,
  event_revision_after int not null,
  applied_at timestamptz not null default now(),

  constraint death_event_corrections_request_fingerprint_chk check (request_fingerprint ~ '^[0-9a-f]{64}$'),
  constraint death_event_corrections_actor_chk check (char_length(actor) between 1 and 128),
  constraint death_event_corrections_from_category_chk check (from_category in ('death', 'yeet', 'ignored')),
  constraint death_event_corrections_to_category_chk check (to_category in ('death', 'yeet', 'ignored')),
  constraint death_event_corrections_transition_chk check (from_category <> to_category),
  constraint death_event_corrections_revision_chk check (
    event_revision_before >= 1 and event_revision_after = event_revision_before + 1
  )
);

create index death_event_corrections_event_idx
on death_event_corrections (death_event_id, applied_at);

-- Phase 7 reference catalogs (migration 008). Owner-maintained with SQL; the
-- companion wire carries only ids. Boss encounters per dungeon, keyed by the
-- journal encounter id stored in death_events.encounter_id.
create table encounters (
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
create table spell_names (
  spell_id int primary key,
  name text not null,

  constraint spell_names_spell_id_chk check (spell_id between 1 and 999999),
  constraint spell_names_name_chk check (char_length(name) between 1 and 128)
);

create table creature_names (
  creature_id int primary key,
  name text not null,

  constraint creature_names_creature_id_chk check (creature_id between 1 and 999999),
  constraint creature_names_name_chk check (char_length(name) between 1 and 128)
);

-- Derived read model (ADR 002): displayed = event-derived + legacy baseline + manual.
-- ignored events count toward neither deaths nor yeets.
create view player_dungeon_totals with (security_invoker = true) as
select
  components.player_id,
  components.season_id,
  components.dungeon_id,
  sum(components.deaths)::int as deaths,
  sum(components.yeets)::int as yeets
from (
  select
    stat_adjustments.player_id,
    stat_adjustments.season_id,
    stat_adjustments.dungeon_id,
    case when stat_adjustments.category = 'death' then stat_adjustments.amount else 0 end as deaths,
    case when stat_adjustments.category = 'yeet' then stat_adjustments.amount else 0 end as yeets
  from stat_adjustments
  union all
  select
    death_events.player_id,
    death_events.season_id,
    death_events.dungeon_id,
    case when death_events.category = 'death' then 1 else 0 end as deaths,
    case when death_events.category = 'yeet' then 1 else 0 end as yeets
  from death_events
) as components
group by components.player_id, components.season_id, components.dungeon_id;

-- Backend-only access on Supabase: RLS on every table with no policies (the API
-- role owns the tables and bypasses RLS). Supabase grants anon/authenticated DML
-- on new public tables by default, so a table without RLS is writable through
-- PostgREST with the public anon key. Pre-Phase-3 tables: migration 006.
alter table seasons enable row level security;
alter table players enable row level security;
alter table dungeons enable row level security;
alter table season_dungeons enable row level security;
alter table player_dungeon_stats enable row level security;
alter table characters enable row level security;
alter table stat_adjustments enable row level security;
alter table companion_ingest_batches enable row level security;
alter table companion_runs enable row level security;
alter table death_events enable row level security;
alter table death_event_causes enable row level security;
alter table companion_review_items enable row level security;
alter table death_event_corrections enable row level security;
alter table encounters enable row level security;
alter table spell_names enable row level security;
alter table creature_names enable row level security;

-- Backstop for ADR 002 displayed totals: at commit, no touched cell may derive a
-- negative deaths or yeets total, whoever wrote the ledger or the events (API,
-- SQL editor, scripts). Deferred so multi-row repository writes are checked once
-- their transaction is complete. New death_events rows only add to totals.
create or replace function enforce_non_negative_cell_totals()
returns trigger
language plpgsql
set search_path = public
as $$
begin
  if tg_op in ('UPDATE', 'DELETE') and exists (
    select 1 from player_dungeon_totals totals
    where totals.player_id = old.player_id
      and totals.season_id = old.season_id
      and totals.dungeon_id = old.dungeon_id
      and (totals.deaths < 0 or totals.yeets < 0)
  ) then
    raise exception 'displayed totals would be negative for player % season % dungeon %',
      old.player_id, old.season_id, old.dungeon_id
      using errcode = '23514';
  end if;

  if tg_op in ('INSERT', 'UPDATE') and exists (
    select 1 from player_dungeon_totals totals
    where totals.player_id = new.player_id
      and totals.season_id = new.season_id
      and totals.dungeon_id = new.dungeon_id
      and (totals.deaths < 0 or totals.yeets < 0)
  ) then
    raise exception 'displayed totals would be negative for player % season % dungeon %',
      new.player_id, new.season_id, new.dungeon_id
      using errcode = '23514';
  end if;

  return null;
end;
$$;

create constraint trigger stat_adjustments_non_negative_totals
after insert or update or delete on stat_adjustments
deferrable initially deferred
for each row execute function enforce_non_negative_cell_totals();

create constraint trigger death_events_non_negative_totals
after update or delete on death_events
deferrable initially deferred
for each row execute function enforce_non_negative_cell_totals();

-- Database helpers and backend-only hardening (migration 002). increment_player_dungeon_stats
-- from 002 is not here: migration 007 drops it with the columns it wrote.
create or replace function set_updated_at()
returns trigger
language plpgsql
set search_path = public
as $$
begin
  new.updated_at = now();
  return new;
end;
$$;

create trigger set_player_dungeon_stats_updated_at
before update on player_dungeon_stats
for each row
execute function set_updated_at();

-- Switching the current season is a DB ops step (no HTTP endpoint).
create or replace function set_current_season(target_season_id uuid)
returns void
language plpgsql
security definer
set search_path = public
as $$
begin
  if not exists (select 1 from seasons where id = target_season_id) then
    raise exception 'Season % does not exist', target_season_id;
  end if;

  update seasons set is_current = false where is_current = true;

  update seasons
  set is_current = true
  where id = target_season_id;
end;
$$;

-- Block anon/authenticated from calling the privileged RPC via PostgREST. The
-- role names exist on Supabase; elsewhere revoking from public is enough.
revoke execute on function set_current_season(uuid) from public;
do $$
begin
  if exists (select 1 from pg_roles where rolname = 'anon') then
    revoke execute on function set_current_season(uuid) from anon;
  end if;
  if exists (select 1 from pg_roles where rolname = 'authenticated') then
    revoke execute on function set_current_season(uuid) from authenticated;
  end if;
end
$$;

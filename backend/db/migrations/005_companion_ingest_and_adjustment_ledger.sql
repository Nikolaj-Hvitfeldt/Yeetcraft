-- Phase 3: companion ingest, canonical death events, website corrections, and the
-- revision-protected adjustment ledger (ADR 001 / ADR 002).
-- Keep aligned with backend/db/schema.sql (fresh-database source of truth).
--
-- Cutover: every existing player_dungeon_stats row becomes an immutable
-- legacy_import baseline (deaths and yeets), so displayed totals are unchanged.
-- No runs, bosses, or death timestamps are fabricated for historic data.
--
-- Additive: the old player_dungeon_stats.deaths/yeets columns and
-- increment_player_dungeon_stats stay, so the backend that still reads them keeps
-- working after this file is applied. A temporary bridge trigger (end of file)
-- copies its writes into the ledger. Migration 007 drops the old columns, the
-- function, and the bridge once the new backend is live. Deploy order:
-- backend/db/migrations/README.md.
--
-- The file is its own transaction (begin/commit) and fails fast on lock waits.
-- Take a backup first, then apply with:
--   psql -1 -v ON_ERROR_STOP=1 -f 005_companion_ingest_and_adjustment_ledger.sql

begin;

set local lock_timeout = '5s';

alter table player_dungeon_stats
  add column revision int not null default 0;

alter table player_dungeon_stats
  add constraint player_dungeon_stats_revision_non_negative_chk check (revision >= 0);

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

-- Backend-only access on Supabase: RLS on with no policies (the API role bypasses RLS).
-- characters is included because it stores GUIDs; enabling RLS again is a no-op.
alter table characters enable row level security;
alter table stat_adjustments enable row level security;
alter table companion_ingest_batches enable row level security;
alter table companion_runs enable row level security;
alter table death_events enable row level security;
alter table death_event_causes enable row level security;
alter table companion_review_items enable row level security;
alter table death_event_corrections enable row level security;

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

-- Legacy baseline import (ADR 002). Only cells with no ledger rows and no events are
-- imported, so it never double counts.
insert into stat_adjustments (player_id, season_id, dungeon_id, category, reason, amount)
select
  pds.player_id,
  pds.season_id,
  pds.dungeon_id,
  categories.category,
  'legacy_import',
  case when categories.category = 'death' then pds.deaths else pds.yeets end
from player_dungeon_stats pds
cross join (values ('death'), ('yeet')) as categories(category)
where not exists (
  select 1 from stat_adjustments existing
  where existing.player_id = pds.player_id
    and existing.season_id = pds.season_id
    and existing.dungeon_id = pds.dungeon_id
)
and not exists (
  select 1 from death_events events
  where events.player_id = pds.player_id
    and events.season_id = pds.season_id
    and events.dungeon_id = pds.dungeon_id
)
on conflict (player_id, season_id, dungeon_id, category, reason) do nothing;

-- Parity guard: refuse to commit unless every cell's derived total equals its old
-- absolute value. If this raises, the whole migration rolls back.
do $$
declare
  mismatched integer;
begin
  select count(*) into mismatched
  from player_dungeon_stats pds
  left join player_dungeon_totals totals
    on totals.player_id = pds.player_id
    and totals.season_id = pds.season_id
    and totals.dungeon_id = pds.dungeon_id
  where coalesce(totals.deaths, 0) <> pds.deaths
    or coalesce(totals.yeets, 0) <> pds.yeets;

  if mismatched > 0 then
    raise exception 'legacy baseline parity failed for % cell(s); not applying migration 005', mismatched;
  end if;
end
$$;

-- Legacy write bridge (temporary; migration 007 drops it). The backend released
-- before 005 still writes absolute values into player_dungeon_stats.deaths/yeets.
-- This trigger turns such a write into the replaceable manual adjustment that the
-- new backend's PATCH would write (target - events - legacy_import), and bumps the
-- cell revision, so the ledger stays the source of truth while both backends can
-- run. The new backend never writes deaths/yeets: its inserts leave them at the
-- default 0 (skipped below) and its updates do not name them, so the trigger never
-- fires for its writes. The target is compared with the current derived total,
-- never with the old columns (stale once the new backend has written): a write
-- that changes the total always bumps the revision, one that does not changes
-- nothing.
create or replace function bridge_legacy_stat_write()
returns trigger
language plpgsql
set search_path from current
as $$
declare
  event_deaths int;
  event_yeets int;
  legacy_deaths int;
  legacy_yeets int;
  manual_deaths int;
  manual_yeets int;
begin
  if tg_op = 'INSERT' then
    if new.deaths = 0 and new.yeets = 0 then
      return new;
    end if;
    -- INSERT ... ON CONFLICT DO UPDATE on an existing cell: the UPDATE trigger
    -- handles it (a revision set on this proposed row would be discarded).
    if exists (
      select 1 from player_dungeon_stats
      where player_id = new.player_id
        and season_id = new.season_id
        and dungeon_id = new.dungeon_id
    ) then
      return new;
    end if;
  end if;

  select
    count(*) filter (where category = 'death')::int,
    count(*) filter (where category = 'yeet')::int
  into event_deaths, event_yeets
  from death_events
  where player_id = new.player_id
    and season_id = new.season_id
    and dungeon_id = new.dungeon_id;

  select
    coalesce(sum(amount) filter (where category = 'death' and reason = 'legacy_import'), 0)::int,
    coalesce(sum(amount) filter (where category = 'yeet' and reason = 'legacy_import'), 0)::int,
    coalesce(sum(amount) filter (where category = 'death' and reason = 'manual'), 0)::int,
    coalesce(sum(amount) filter (where category = 'yeet' and reason = 'manual'), 0)::int
  into legacy_deaths, legacy_yeets, manual_deaths, manual_yeets
  from stat_adjustments
  where player_id = new.player_id
    and season_id = new.season_id
    and dungeon_id = new.dungeon_id;

  if new.deaths = event_deaths + legacy_deaths + manual_deaths
    and new.yeets = event_yeets + legacy_yeets + manual_yeets then
    return new;
  end if;

  insert into stat_adjustments (player_id, season_id, dungeon_id, category, reason, amount)
  values
    (new.player_id, new.season_id, new.dungeon_id, 'death', 'manual', new.deaths - event_deaths - legacy_deaths),
    (new.player_id, new.season_id, new.dungeon_id, 'yeet', 'manual', new.yeets - event_yeets - legacy_yeets)
  on conflict (player_id, season_id, dungeon_id, category, reason)
  do update set amount = excluded.amount, updated_at = now();

  if tg_op = 'UPDATE' then
    new.revision := old.revision + 1;
  else
    new.revision := new.revision + 1;
  end if;

  return new;
end;
$$;

create trigger bridge_legacy_stat_writes
before insert or update of deaths, yeets on player_dungeon_stats
for each row execute function bridge_legacy_stat_write();

commit;

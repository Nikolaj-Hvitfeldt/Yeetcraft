-- Restore mutable stats, the adjustment ledger, and companion ingest state to the
-- seeded baseline. Idempotent; no truncates. Test databases only (guarded tooling).

-- Companion ingest and website corrections are always test-created in testdb.
delete from death_event_corrections;
delete from companion_review_items;
delete from death_events;
delete from companion_runs;
delete from companion_ingest_batches;

-- Replaceable manual adjustments (ADR 002) are test-created.
delete from stat_adjustments
where reason = 'manual';

-- Legacy baseline (reason = legacy_import) for the seeded cells
insert into stat_adjustments (player_id, season_id, dungeon_id, category, reason, amount)
values
  ('eeee0002-0000-4000-8000-000000000001', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'death', 'legacy_import', 3),
  ('eeee0002-0000-4000-8000-000000000001', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'yeet', 'legacy_import', 1),
  ('eeee0002-0000-4000-8000-000000000001', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'death', 'legacy_import', 0),
  ('eeee0002-0000-4000-8000-000000000001', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'yeet', 'legacy_import', 2),
  ('eeee0002-0000-4000-8000-000000000002', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'death', 'legacy_import', 1),
  ('eeee0002-0000-4000-8000-000000000002', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'yeet', 'legacy_import', 0),
  ('eeee0002-0000-4000-8000-000000000002', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'death', 'legacy_import', 2),
  ('eeee0002-0000-4000-8000-000000000002', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'yeet', 'legacy_import', 3),
  ('eeee0002-0000-4000-8000-000000000003', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'death', 'legacy_import', 5),
  ('eeee0002-0000-4000-8000-000000000003', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'yeet', 'legacy_import', 0),
  ('eeee0002-0000-4000-8000-000000000003', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'death', 'legacy_import', 0),
  ('eeee0002-0000-4000-8000-000000000003', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'yeet', 'legacy_import', 1),
  ('eeee0002-0000-4000-8000-000000000004', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'death', 'legacy_import', 0),
  ('eeee0002-0000-4000-8000-000000000004', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 'yeet', 'legacy_import', 0),
  ('eeee0002-0000-4000-8000-000000000004', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'death', 'legacy_import', 1),
  ('eeee0002-0000-4000-8000-000000000004', 'eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 'yeet', 'legacy_import', 1)
on conflict (player_id, season_id, dungeon_id, category, reason) do update set
  amount = excluded.amount,
  updated_at = now();

-- Cells created by test writes (no baseline row left) are removed.
delete from player_dungeon_stats pds
where not exists (
  select 1 from stat_adjustments adjustments
  where adjustments.player_id = pds.player_id
    and adjustments.season_id = pds.season_id
    and adjustments.dungeon_id = pds.dungeon_id
);

-- Re-derive every snapshot from the ledger and reset revisions.
update player_dungeon_stats pds
set
  deaths = coalesce((
    select totals.deaths from player_dungeon_totals totals
    where totals.player_id = pds.player_id
      and totals.season_id = pds.season_id
      and totals.dungeon_id = pds.dungeon_id
  ), 0),
  yeets = coalesce((
    select totals.yeets from player_dungeon_totals totals
    where totals.player_id = pds.player_id
      and totals.season_id = pds.season_id
      and totals.dungeon_id = pds.dungeon_id
  ), 0),
  revision = 0,
  updated_at = now();

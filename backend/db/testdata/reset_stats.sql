-- Restore the adjustment ledger, cell revisions, and companion ingest state to the
-- seeded baseline. Idempotent; no truncates. Test databases only (guarded tooling).

-- Replaceable manual adjustments (ADR 002) are test-created. Delete them before
-- events: a negative manual row that offsets events would otherwise trip the
-- non-negative totals trigger when the events go.
delete from stat_adjustments
where reason = 'manual';

-- Companion ingest and website corrections are always test-created in testdb.
delete from death_event_corrections;
delete from companion_review_items;
delete from death_events;
delete from companion_runs;
delete from companion_ingest_batches;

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

-- Revisions return to 0: player_dungeon_stats only stores revisions, and a cell
-- without a row has revision 0.
delete from player_dungeon_stats;

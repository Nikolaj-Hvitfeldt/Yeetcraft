-- Deterministic Yeetcraft test fixtures. Safe to re-run (upserts only).
-- Synthetic data only: IDs, names, GUIDs, map IDs, and dates are not real.

-- Season: eeee0001-0000-4000-8000-000000000001
-- Bounded [2025-01-01, 2026-01-01) so companion ingest season resolution has a target.
update seasons
set is_current = false
where is_current = true
  and id <> 'eeee0001-0000-4000-8000-000000000001'::uuid;

insert into seasons (id, name, expansion, is_current, starts_at, ends_at)
values (
  'eeee0001-0000-4000-8000-000000000001',
  'E2E Test Season',
  'Test',
  true,
  '2025-01-01T00:00:00Z',
  '2026-01-01T00:00:00Z'
)
on conflict (id) do update set
  name = excluded.name,
  expansion = excluded.expansion,
  is_current = excluded.is_current,
  starts_at = excluded.starts_at,
  ends_at = excluded.ends_at;

-- Players
insert into players (id, display_name, avatar_url)
values
  ('eeee0002-0000-4000-8000-000000000001', 'Seb', null),
  ('eeee0002-0000-4000-8000-000000000002', 'Martin', null),
  ('eeee0002-0000-4000-8000-000000000003', 'Niklas', null),
  ('eeee0002-0000-4000-8000-000000000004', 'Niko', null)
on conflict (id) do update set
  display_name = excluded.display_name;

-- Characters (synthetic IDs, names, and combat-log GUIDs on realm segment 9999)
insert into characters (id, player_id, name, class_key, display_order, active, guid)
values
  ('eeee0004-0000-4000-8000-000000000001', 'eeee0002-0000-4000-8000-000000000001', 'Testchar A1', 'warlock', 0, true, 'Player-9999-00000001'),
  ('eeee0004-0000-4000-8000-000000000002', 'eeee0002-0000-4000-8000-000000000001', 'Testchar A2', 'priest', 1, true, 'Player-9999-00000002'),
  ('eeee0004-0000-4000-8000-000000000003', 'eeee0002-0000-4000-8000-000000000002', 'Testchar B1', 'priest', 0, true, 'Player-9999-00000003'),
  ('eeee0004-0000-4000-8000-000000000004', 'eeee0002-0000-4000-8000-000000000002', 'Testchar B2', 'shaman', 1, true, 'Player-9999-00000004'),
  ('eeee0004-0000-4000-8000-000000000005', 'eeee0002-0000-4000-8000-000000000003', 'Testchar C1', 'hunter', 0, true, 'Player-9999-00000005'),
  ('eeee0004-0000-4000-8000-000000000006', 'eeee0002-0000-4000-8000-000000000004', 'Testchar D1', 'demonhunter', 0, true, 'Player-9999-00000006'),
  ('eeee0004-0000-4000-8000-000000000007', 'eeee0002-0000-4000-8000-000000000004', 'Testchar D2', 'evoker', 1, true, 'Player-9999-00000007')
on conflict (id) do update set
  player_id = excluded.player_id,
  name = excluded.name,
  class_key = excluded.class_key,
  display_order = excluded.display_order,
  active = excluded.active,
  guid = excluded.guid;

-- Dungeons (synthetic challenge_map_id values; not real WoW MapIDs)
insert into dungeons (id, name, short_name, challenge_map_id)
values
  ('eeee0003-0000-4000-8000-000000000001', 'Test Dungeon Alpha', 'Alpha', 9001),
  ('eeee0003-0000-4000-8000-000000000002', 'Test Dungeon Beta', 'Beta', 9002)
on conflict (id) do update set
  name = excluded.name,
  short_name = excluded.short_name,
  challenge_map_id = excluded.challenge_map_id;

-- Season dungeons
insert into season_dungeons (season_id, dungeon_id, display_order)
values
  ('eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000001', 1),
  ('eeee0001-0000-4000-8000-000000000001', 'eeee0003-0000-4000-8000-000000000002', 2)
on conflict (season_id, dungeon_id) do update set
  display_order = excluded.display_order;

-- Legacy baseline (ADR 002, reason = legacy_import) for the seeded cells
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

-- No player_dungeon_stats rows: seeded cells start at revision 0 (no row) and
-- their displayed totals come from the legacy baseline above via player_dungeon_totals.

-- Phase 7 reference catalogs (synthetic ids and names; not real WoW data).
-- Journal encounter ids 90011/90012 belong to Alpha, 90021 to Beta.
insert into encounters (dungeon_id, journal_encounter_id, name, display_order)
values
  ('eeee0003-0000-4000-8000-000000000001', 90011, 'Test Boss Alpha One', 1),
  ('eeee0003-0000-4000-8000-000000000001', 90012, 'Test Boss Alpha Two', 2),
  ('eeee0003-0000-4000-8000-000000000002', 90021, 'Test Boss Beta One', 1)
on conflict (dungeon_id, journal_encounter_id) do update set
  name = excluded.name,
  display_order = excluded.display_order;

insert into spell_names (spell_id, name)
values (1234, 'Test Searing Bolt')
on conflict (spell_id) do update set name = excluded.name;

insert into creature_names (creature_id, name)
values (165251, 'Test Gargoyle')
on conflict (creature_id) do update set name = excluded.name;

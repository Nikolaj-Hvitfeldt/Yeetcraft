-- Destructive follow-up to 005: drop the pre-ledger totals and their writers.
-- Apply only after the backend that reads player_dungeon_totals (005+) is live and
-- no instance of the older backend is serving traffic. After this, a rollback to
-- that older backend is no longer possible. Take a backup first.
-- Keep aligned with backend/db/schema.sql.
--
-- Apply with:
--   psql -1 -v ON_ERROR_STOP=1 -f 007_drop_legacy_stat_columns.sql

begin;

set local lock_timeout = '5s';

do $$
begin
  if not exists (
    select 1 from pg_attribute
    where attrelid = 'player_dungeon_stats'::regclass
      and attname = 'revision'
      and not attisdropped
  ) then
    raise exception 'migration 005 has not been applied; not dropping legacy stat columns';
  end if;
end
$$;

-- The bridge only existed for the older backend's writes (migration 005).
drop trigger if exists bridge_legacy_stat_writes on player_dungeon_stats;
drop function if exists bridge_legacy_stat_write();

-- player_dungeon_stats now stores only the cell revision. Totals live in the ledger
-- and death_events; reads use player_dungeon_totals.
alter table player_dungeon_stats
  drop column if exists deaths,
  drop column if exists yeets;

-- increment_player_dungeon_stats (migration 002) wrote the dropped columns and
-- bypassed the ledger. The API never called it.
drop function if exists increment_player_dungeon_stats(uuid, uuid, uuid, int, int);

commit;

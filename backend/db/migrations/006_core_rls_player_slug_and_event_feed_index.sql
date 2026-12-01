-- RLS on the pre-Phase-3 tables, a stored unique player slug, and the death-event
-- feed index. Additive and idempotent: safe to re-run, and safe for the backend
-- released before 005 (it connects as the table owner, which bypasses RLS, and it
-- never reads players.slug). Apply after 005 and before deploying the backend that
-- looks players up by slug. Keep aligned with backend/db/schema.sql.
--
-- Before applying, check that no two players share a slug (the unique index below
-- fails the whole migration otherwise):
--   select slug_value, array_agg(display_name)
--   from (select display_name,
--           trim(both '-' from regexp_replace(lower(display_name), '[^a-z0-9]+', '-', 'g')) as slug_value
--         from players) as candidates
--   group by slug_value having count(*) > 1;
--
-- Apply with:
--   psql -1 -v ON_ERROR_STOP=1 -f 006_core_rls_player_slug_and_event_feed_index.sql

begin;

set local lock_timeout = '5s';

-- Backend-only access on Supabase: RLS on with no policies (the API role bypasses
-- RLS). Hosted projects may already have this; enabling it again is a no-op.
alter table seasons enable row level security;
alter table players enable row level security;
alter table dungeons enable row level security;
alter table season_dungeons enable row level security;
alter table player_dungeon_stats enable row level security;

-- URL slug, the same rule as backend/internal/slug.ToSlug and the frontend toSlug:
-- lowercase, runs of anything but a-z0-9 become "-", leading/trailing "-" trimmed.
-- Stored and unique, so two display names can never share one profile URL.
alter table players
  add column if not exists slug text
  generated always as (
    trim(both '-' from regexp_replace(lower(display_name), '[^a-z0-9]+', '-', 'g'))
  ) stored;

create unique index if not exists players_slug_key
on players (slug);

-- Keyset paging of the Review page death-event feed: order by (died_at desc, id desc).
create index if not exists death_events_died_at_id_idx
on death_events (died_at desc, id desc);

commit;

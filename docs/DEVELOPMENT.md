# Development

Local setup for the Yeetcraft monorepo. For a shorter path, see the root [README](../README.md#running-locally).

## Prerequisites

- **Go 1.25** (see `backend/go.mod`)
- **Node.js** and npm
- **PostgreSQL** — hosted **Supabase** for the running app (`DATABASE_URL`); **Docker Desktop** for testdb only. Schema: [`backend/db/schema.sql`](../backend/db/schema.sql)

## Backend

```powershell
cd backend
copy .env.example .env
# Edit .env with DATABASE_URL and API_KEY
go run ./cmd/server
```

The API listens on **8080** by default (`SERVER_HOST` / `SERVER_PORT`).

Without `DATABASE_URL` (or `DB_*` fields), the server starts but API requests return database errors.

### Supabase connection

1. Open [Supabase Dashboard](https://supabase.com/dashboard) → your project → **Project Settings** → **Database**.
2. Copy the **Connection string** (URI). Prefer the **Transaction pooler** on port **6543**.
3. Paste it into `backend/.env` as `DATABASE_URL`.

```env
DATABASE_URL=postgresql://postgres.[project-ref]:[password]@aws-0-[region].pooler.supabase.com:6543/postgres
```

RLS is enabled on all tables with **no public policies**, so only the backend (postgres role) can read/write. `schema.sql` enables it on every table, so a new Supabase project built from it is locked down too; on existing databases migration 005 enables it for `characters` and every Phase 3 table and migration 006 for the pre-Phase-3 tables. The `player_dungeon_totals` view is `security_invoker` so it does not bypass RLS. The React app calls the Go API, not Supabase directly.

### Database migrations

Hosted databases are changed with the numbered files in [`backend/db/migrations/`](../backend/db/migrations/), applied with `psql -1 -v ON_ERROR_STOP=1 -f <file>` (or pasted whole into the Supabase SQL editor). Phase 3 needs **005 and 006 before the backend from `dev` is deployed, and 007 after it is live**; the full order, checks, and rollback query are in [`backend/db/migrations/README.md`](../backend/db/migrations/README.md). Never run migrations against hosted databases from tests or tooling.

The Go pool enables simple-protocol mode when a Supabase transaction pooler URL is detected.

### Backend environment variables

| Variable | Purpose |
| -------- | ------- |
| `SERVER_HOST` | Bind address (default: `0.0.0.0`) |
| `SERVER_PORT` | HTTP port (default: `8080`) |
| `DATABASE_URL` | Supabase/Postgres URI (preferred) |
| `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD` | Alternative connection fields |
| `DB_SSL_MODE` | PostgreSQL `sslmode` (default: `require`) |
| `API_KEY` | Required for browser writes (PATCH stats, corrections) and review routes, at least 32 characters (`openssl rand -hex 32`); empty, missing, or shorter fails closed (503) |
| `COMPANION_API_KEY` | Companion ingest key, separate from `API_KEY`, at least 32 characters (`openssl rand -hex 32`). Empty, missing, or shorter fails closed with 503 `companion_api_unconfigured` on `POST /api/companion/v1/deaths/batch` only. Leave unset in production until the frontend sends `expectedRevision` |
| `COMPANION_RATE_LIMIT_PER_MINUTE` | Optional ingest rate per client address (default `30`) |
| `COMPANION_RATE_LIMIT_BURST` | Optional ingest burst (default `10`) |
| `CORS_ALLOWED_ORIGINS` | Optional comma-separated browser origins |

## Frontend

```powershell
cd frontend
npm install
npm run dev
```

Open **http://localhost:3000**. Requests to `/api/*` are proxied to **http://localhost:8080**.

| Variable | Purpose |
| -------- | ------- |
| `VITE_API_BASE_URL` | Optional API origin. Unset → same-origin `/api` (dev proxy) |

Copy `frontend/.env.example` to `.env` if you need to override the API base URL.

### Write unlock (local)

Open any page with `#token=<same value as API_KEY>`, for example `http://localhost:5173/#token=<API_KEY>`. The frontend stores the token and strips it from the URL. The key is in the fragment so it never reaches the server or its logs. Old `?token=` links still work for now, but share `#token=` links. Public browsing needs no token.

If a device already has a different key saved, the page asks before replacing it. When the server rejects a key (for example after `API_KEY` is rotated), the Review page and profiles say the editor link is no longer valid; send editors a new `#token=` link.

## Test database and E2E

Local testdb is Docker Compose Postgres (`yeetcraft_test` on **127.0.0.1:55432**), not the hosted Supabase project.

```powershell
# From repository root
.\scripts\testdb.ps1 up
.\scripts\testdb.ps1 prepare   # empty database only; then use reset/verify
.\scripts\testdb.ps1 integration
```

`make up` / `make prepare` / `make test-integration` are the same commands if you have Make. Do not put `TEST_DATABASE_URL` in `backend/.env`.

See [TESTING.md](./TESTING.md) for env vars, testdb CLI, integration tests, and Playwright ports (**18080** / **14173**).

## Useful commands

```powershell
# Frontend
cd frontend
npm run lint
npm test
npm run build
npm run preview

# Backend
cd backend
go test ./...
go build ./cmd/server

# Testdb (from repository root)
.\scripts\testdb.ps1 up
.\scripts\testdb.ps1 prepare
```

### Regenerating README screenshots

With API on `:8080` and `npm run preview` on `:4173`:

```powershell
cd frontend
node ./scripts/capture-readme-screenshots.mjs
```

Outputs land in `docs/assets/screenshots/`. Edit-mode capture requires `API_KEY` in the environment or `backend/.env`.

## GitHub repository metadata

Suggested values (set via [GitHub CLI](https://cli.github.com/) or the repo Settings UI):

```powershell
gh repo edit Nikolaj-Hvitfeldt/Yeetcraft `
  --description "Season-aware Hall of Shame for tracking WoW dungeon deaths and yeets — Go API, React PWA, offline-first." `
  --add-topic go `
  --add-topic react `
  --add-topic typescript `
  --add-topic vite `
  --add-topic pwa `
  --add-topic postgresql `
  --add-topic warcraft `
  --add-topic portfolio
```

Social preview image source: [`docs/assets/social-preview.png`](../docs/assets/social-preview.png) (Daytime Hall of Shame). Upload under **Settings → General → Social preview**.
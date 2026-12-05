# BikeMap — notes for AI agents

Side project ([bike-map.ch](https://bike-map.ch)): friends share mountain bike
trails as GPX files, rate and comment them, and see them on a vector map.
Keep diffs lean: the change and nothing else, no filler tests, no config that
restates a Go default.

## Layout

- `backend/` — Go, PocketBase as a framework (`main.go` → `services/app.go`
  wires everything). PocketBase stores users, trails (+ GPX file), ratings,
  comments in SQLite under `pb_data/`.
- `mvt-server/initdb/init.sql` — PostGIS schema, the tile index trigger and
  `generate_mvt_tile()`. All tile rendering is SQL.
- `frontend/` — React + TypeScript + Vite, MapLibre GL. Reads trails **only
  from vector tiles**; there is no "list trails" API call.
- `Dockerfile` — the one production image: builds the frontend and the
  backend, which serves the frontend's `dist/` at `/`
  (`apiHandlers/frontend.go`, SPA fallback; no nginx). The runtime stage is
  `FROM scratch`: static binary, `public/`, CA certificates and `/tmp`, no
  shell (for one, run `busybox sh` with `--pid`, `--network` and
  `--volumes-from` set to the container; see the Dockerfile).
- `docker-compose.yml` — production (Traefik, PostGIS, backend).
  BRouter is proxied to brouter.de behind `/api/auth/validate` (ForwardAuth:
  editors and admins only). `docker-compose.dev.yml` — PostGIS for local dev.

## How a trail reaches the map

1. PocketBase record saved → hooks in `services/hook_manager.go`.
2. `services/orchestration.go` reads the GPX (`utils/gpx.go`, first track only),
   upserts the trail in PostGIS, and invalidates + queues its tiles.
3. A PostGIS trigger fills `trail_tiles` (which tiles each trail crosses,
   zoom 6–18). Tiles are rendered from that index.
4. `services/mvt_cache_memory.go` caches tiles; one worker goroutine
   regenerates them (priority queue for HTTP misses, background queue for
   invalidations). An in-memory MBTiles backup is snapshotted to disk.
5. `GET /api/tiles/{z}/{x}/{y}.mvt` serves from the cache. The frontend busts
   its own cache with a `?cache=` version after edits.

The backend refuses to start if PostGIS is unreachable (Docker's restart
policy retries it): running without it would serve an empty map.

PostGIS is derived data: at startup `SyncAllTrails` rebuilds it from
PocketBase, and every production deploy deletes the PostGIS volume and
re-runs `init.sql`. So `init.sql` changes ship by just deploying.

## Domain rules

- Roles: Viewer (default on sign-up), Editor, Admin. Only admins change roles.
- Editors/admins upload trails, in their own name only.
- A trail with `ridden = false` is a proposal: any **editor** may edit or
  delete it (viewers never edit trails). Whoever ticks `ridden` confirms it
  and **becomes its owner** (update hook in `hook_manager.go`). A ridden trail
  is editable by its owner and admins only. Only admins set `owner` directly.
- Ratings/comments: any signed-in user, in their own name only; one rating
  per user per trail. Rating averages are written by the backend.
- Uploaded GPX must contain a usable track, else the upload is refused (400).
- Frontend `canEditTrail` (`frontend/src/services/pocketbase.ts`) must mirror
  the backend trail rules.

Access rules live in code (`services/collection.go`, `trailsRules()` etc.)
and are **re-applied to existing collections at every startup**: change the
code and deploy, never edit rules in the PocketBase dashboard. Only rules are
synced, not fields: a field change on an existing collection needs a
migration.

## Gotchas

- PocketBase returns `"null"` for an empty JSON field (e.g. `tags`). Tile SQL
  must tolerate JSON null, or one trail breaks every tile it crosses.
- `ST_AsMVT` encodes `DECIMAL` as a string: cast numeric columns to `REAL`.
- A trail's tile properties are the frontend contract (`MVTTrailProperties`
  in `frontend/src/types`); renaming a column in `init.sql` breaks the map.
- Several files are not gofmt-clean; don't reformat unrelated code.
- The `scratch` image needs the CA certificates and `/tmp` the Dockerfile
  copies in: without them the Google login fails (`x509: certificate signed
  by unknown authority`) and requests over 16 MB fail (PocketBase buffers
  them to `/tmp`). No test covers either; check by hand if the Dockerfile
  changes.

## Updating dependencies

Renovate (`renovate.json`, GitHub app) does it: PRs against `develop` on
Monday mornings, only for releases at least 3 days old. Minor/patch updates
of stable (≥ 1.0) packages, digests and the weekly npm lockfile refresh
automerge once CI is green; majors and 0.x packages wait for a human.
Vulnerability fixes skip the schedule. The rules below are encoded there
(PocketBase grouped and never automerged, SQLite disabled, TypeScript < 7,
go directive bumped with the golang image); keep the two in sync. Check a
config change with `npx --package renovate renovate-config-validator`.

A vulnerability in what is deployed shows up in the nightly scan of `main`
(`vulnerabilities.yml`). The fix lands on `develop` first (Renovate);
release `develop` to `main`, or cherry-pick the Renovate commit onto `main`
if `develop` holds unreleased work.

- **PocketBase**: read its changelog before every bump (it ships in the
  module: `$(go env GOMODCACHE)/ganigeorgiev.com/pocketbase/pocketbase@vX/CHANGELOG.md`).
  It is pre-1.0 and minor versions regularly break the Go API (look for ⚠️).
  Since v0.41 the module lives at `ganigeorgiev.com/pocketbase/pocketbase`,
  not GitHub: `go list -m -versions github.com/pocketbase/pocketbase` stops
  at v0.40.6 and is not the latest. Bump the JS SDK (`pocketbase` in
  `frontend/package.json`) alongside it.
- **SQLite**: PocketBase pins an exact `modernc.org/sqlite` (and the
  `modernc.org/libc` that sqlite build needs). Our `go.mod` requires sqlite
  directly (MBTiles backup), so keep it at **the version PocketBase's
  `go.mod` requires**, never just "latest"; a mismatched sqlite/libc pair
  can build and still break at runtime. Same for `modernc.org/libc`.
- Bumping Go's `go` directive means bumping `golang:` in the `Dockerfile`.
- **Docker images** are pinned to an exact tag plus the multi-arch index
  digest (`image:tag@sha256:…`, digest from
  `docker buildx imagetools inspect <image:tag>`), in the `Dockerfile`s, both
  compose files and `postgis_integration_test.go`. Never `latest` or a bare
  major. The exception is our own `bike-map-backend:main`, which CI builds.
- **npm**: `npm update` only moves the lockfile and leaves the
  `package.json` ranges behind; bump with `npm install <pkg>@<version>` so
  the ranges say what is actually installed.
- **TypeScript**: stays on 6.x until `typescript-eslint` accepts 7
  (`npm view typescript-eslint peerDependencies`).

## Running locally

```sh
docker compose -f docker-compose.dev.yml up -d   # PostGIS on :5432
cd backend && go run . serve                     # PocketBase on :8090 (defaults match the dev DB)
cd frontend && npm install && npm run dev        # Vite on :3000 (copy .env.example to .env)
```

## Tests

```sh
cd backend && go test -race ./...                    # unit + PocketBase API tests, no Docker (~2 min with -race)
cd backend && go test -race -tags=integration ./...  # + PostGIS via testcontainers (needs Docker)
cd frontend && npm test && npm run lint && npx tsc --noEmit
```

CI (`.github/workflows/test.yml`) runs all of the above on pushes and PRs to
`main` and `develop`. `.github/workflows/vulnerabilities.yml` scans
dependencies (`govulncheck`, `npm audit`) on the same events and every night
on `main`; it fails only when a fix exists (and, for Go, the code reaches the
vulnerable function).

Where things are tested:

- `backend/services/access_test.go` — who may do what, through the real
  PocketBase HTTP API with the app's rules, hooks and fixtures. A rejected
  create answers 400, a rejected update/delete 404.
- `backend/services/orchestration_test.go`, `mvt_cache_memory_test.go` —
  cache invalidation, ghost trails, concurrency (`-race`), with a fake
  generator.
- `backend/services/postgis_integration_test.go` (`//go:build integration`)
  — real PostGIS: tile index, where tiles draw a trail (decoded, < 2 m),
  property contract, deleted/moved trails leave no ghost, full chain from a
  PocketBase change to the served tile.
- `backend/apiHandlers/*_test.go` — HTTP caching and routing: the built
  frontend (deep links, assets, the API not swallowed by the SPA fallback)
  and tiles (empty ones must be browser-cacheable too: MapLibre re-requests
  the z12 tile at every zoom past it).
- `backend/utils/gpx_test.go` — GPX parsing, plus a fuzz test
  (`go test -fuzz=FuzzParseGPXFile ./utils/`).
- `frontend/src/**/*.test.ts` — Vitest: GPX round trip, tile feature
  conversion, geo helpers, `canEditTrail`.

Conventions: for a bug, write the failing test first, watch it fail, then
fix. Every test gets a comment saying what it guarantees. Test what carries
the app's value (access, tiles, GPX); skip trivial code.

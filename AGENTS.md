# BikeMap — notes for AI agents

Side project ([bike-map.ch](https://bike-map.ch)): friends share mountain bike
trails as GPX files, rate and comment them, and see them on a vector map.
Keep diffs lean: the change and nothing else, no filler tests, no config that
restates a Go default.

## Layout

- `backend/` — Go, PocketBase as a framework (`main.go` → `services/app.go`
  wires everything). PocketBase stores users, trails (+ GPX file), ratings,
  comments in SQLite under `pb_data/`.
- `backend/services/mvt_generator_sqlite.go` — the tile index and the tile
  rendering, in Go (`paulmach/orb`) over a SQLite file.
- `backend/pmtiles/` — our own small PMTiles v3 reader/writer: extracts an
  area of a remote planet archive for offline maps (not `go-pmtiles`, which
  pulls in the cloud SDKs).
- `backend/telemetry/` — OpenTelemetry: traces, metrics, logs (slog JSON)
  over OTLP/HTTP, configured by the standard `OTEL_*` variables only; no
  endpoint, no-op. Metrics, dashboards, alert: `docs/observability.md`.
  Attributes stay few-valued (free tier, 10k series): routes by pattern,
  never ids, tile coordinates or raw paths; no personal data in logs.
- `frontend/` — React + TypeScript + Vite, MapLibre GL. Reads trails **only
  from vector tiles**; there is no "list trails" API call.
- `Dockerfile` — the one production image: builds the frontend and the
  backend, which serves the frontend's `dist/` at `/`
  (`apiHandlers/frontend.go`, SPA fallback; no nginx). The runtime stage is
  `FROM scratch`: static binary, `public/`, CA certificates and `/tmp`, no
  shell (for one, run `busybox sh` with `--pid`, `--network` and
  `--volumes-from` set to the container; see the Dockerfile).
- `docker-compose.yml` — production: the backend alone, no reverse proxy.
  `serve <domain>` makes PocketBase listen on 80/443 with a Let's Encrypt
  certificate (cached in `pb_data/`) and redirect HTTP to HTTPS. The admin
  UI is at `/_/`.
- BRouter: the frontend calls the public brouter.de directly
  (`RouteDrawer.tsx`; it allows any origin). Keep the request free of custom
  headers such as `Authorization`: they trigger a CORS preflight, which
  brouter.de answers with a redirect, and routing fails.

## How a trail reaches the map

1. PocketBase record saved → hooks in `services/hook_manager.go`. An
   uploaded GPX first gets its track elevations from Mapterhorn's z12
   terrain (`services/elevation.go`, `dem/`): only the `<ele>` of track
   points change, edited in place, and a comment at the end marks the
   file. If Mapterhorn cannot be reached, the upload is kept as is; at
   every startup a background pass does the stored GPX not marked yet.
2. `services/orchestration.go` reads the GPX (`utils/gpx.go`, first track only),
   upserts the trail in the tile generator, and invalidates + queues its tiles.
3. The generator stores the trail in a SQLite file: its tile properties,
   its line once per simplification tolerance (full detail from z12,
   0.0005° z9–11, 0.001° z7–8, 0.01° z6), and in `trail_tiles` the quadkeys
   of the z12 tiles it crosses. A tile at any zoom is one quadkey range of
   that index; its trails are drawn with the line of the tile's tolerance.
   Tiles stop at z12, the first zoom at full detail: the frontend source has
   `maxzoom: 12` and MapLibre overzooms it. Change both together
   (`TestServedZoomsMatchTheFrontendSource`).
4. `services/mvt_cache_memory.go` caches tiles; one worker goroutine
   regenerates them (priority queue for HTTP misses, background queue for
   invalidations). Once both queues settle (30 s), the trail archive is
   rebuilt if a trail changed (see Offline maps).
5. `GET /api/tiles/{z}/{x}/{y}.mvt` serves from the cache. The frontend busts
   its own cache with a `?cache=` version after edits.

The SQLite file of the generator is derived data, in the temp dir: its
schema is recreated at every startup and `SyncAllTrails` refills it from
PocketBase. So schema or tolerance changes ship by just deploying. The
backend refuses to start if the file cannot be opened: running without it
would serve an empty map.

## Offline maps

Design and decisions: `docs/offline-maps.md`. `GET
/api/offline/{osm|dem}.pmtiles?bbox=…` (signed-in users) extracts the area
from the Protomaps daily build (base map, z0–15) or Mapterhorn's global
`planet.pmtiles` (terrain, z0–12) and **streams** it: nothing is written to
disk. Its size is known before any tile is downloaded (`Content-Length`).
The limits in `services/offline.go` (tiles and bytes per extract, extracts
at once, one per user, hourly quota, timeout) keep users from overloading
the server; they are in memory, reset at restart.

`GET /api/offline/trails.pmtiles` (public) is every trail tile of the world
in one file (`services/trail_archive.go`), rendered from the generator
(not the cache: the background queue drops tiles when full), held in
memory, rebuilt when a trail changed and generation settles; 503 until the
first build after startup. ETag + `no-cache`: a client checks its copy for
free (304).

The frontend side (`frontend/src/offline/`, `src/sw.ts`) is described in the
design note: app shell cached by the service worker, archives in OPFS read
through a MapLibre `offline://` protocol. WebKit in Playwright has OPFS only
in a context with a profile on disk (`e2e/app.ts`). Nothing heavy on the
page's thread: contour lines are traced in `offline/contours.worker.ts`.
No test can catch a stalling map (Playwright's WebGL is software); measure
instead, as in the design note's Smoothness section.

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

- PocketBase returns `"null"` for an empty JSON field (e.g. `tags`). The
  generator must tolerate JSON null, or one trail breaks every tile it crosses.
- A trail's tile properties are the frontend contract (`MVTTrailProperties`
  in `frontend/src/types`); renaming a field of `trailProps` breaks the map.
- Several files are not gofmt-clean; don't reformat unrelated code.
- The `scratch` image needs the CA certificates and `/tmp` the Dockerfile
  copies in: without them the Google login and the Let's Encrypt certificate
  fail (`x509: certificate signed by unknown authority`), requests over 16 MB fail (PocketBase buffers
  them to `/tmp`) and the backend does not start (the tile generator's SQLite
  file is in `/tmp`). No test covers either; check by hand if the Dockerfile
  changes.

## Updating dependencies

Renovate (`renovate.json`, GitHub app) does it: PRs against `main` on
Monday mornings, only for releases at least 3 days old. Minor/patch updates
of stable (≥ 1.0) packages, digests and the weekly npm lockfile refresh
automerge once CI is green; majors and 0.x packages wait for a human.
Vulnerability fixes skip the schedule. The rules below are encoded there
(PocketBase grouped and never automerged, SQLite disabled, TypeScript < 7,
go directive bumped with the golang image); keep the two in sync. Check a
config change with `npx --package renovate renovate-config-validator`.

A Go vulnerability in what is deployed shows up in the nightly scan of `main`
(`vulnerabilities.yml`). Renovate fixes it on `main`; then release.

- **PocketBase**: read its changelog before every bump (it ships in the
  module: `$(go env GOMODCACHE)/ganigeorgiev.com/pocketbase/pocketbase@vX/CHANGELOG.md`).
  It is pre-1.0 and minor versions regularly break the Go API (look for ⚠️).
  Since v0.41 the module lives at `ganigeorgiev.com/pocketbase/pocketbase`,
  not GitHub: `go list -m -versions github.com/pocketbase/pocketbase` stops
  at v0.40.6 and is not the latest. Bump the JS SDK (`pocketbase` in
  `frontend/package.json`) alongside it.
- **SQLite**: PocketBase pins an exact `modernc.org/sqlite` (and the
  `modernc.org/libc` that sqlite build needs). Our `go.mod` requires sqlite
  directly (the tile generator), so keep it at **the version PocketBase's
  `go.mod` requires**, never just "latest"; a mismatched sqlite/libc pair
  can build and still break at runtime. Same for `modernc.org/libc`.
- Bumping Go's `go` directive means bumping `golang:` in the `Dockerfile`.
- **Docker images** are pinned to an exact tag plus the multi-arch index
  digest (`image:tag@sha256:…`, digest from
  `docker buildx imagetools inspect <image:tag>`), in the `Dockerfile`.
  Never `latest` or a bare major. The exceptions are our own
  `bike-map-backend:main` in the compose file, which CI builds, and the
  Playwright image, which only runs tests (see Tests).
- **npm**: `npm update` only moves the lockfile and leaves the
  `package.json` ranges behind; bump with `npm install <pkg>@<version>` so
  the ranges say what is actually installed.
- **TypeScript**: stays on 6.x until `typescript-eslint` accepts 7
  (`npm view typescript-eslint peerDependencies`).

## Releasing

`main` is what can be released, `develop` holds work in progress. Pushing a
version tag builds the image, runs the tests on that commit and deploys it
(`docker.yml`).

- Dependency updates: every night, the *Release* workflow (`release.yml`) tags
  `main` as a patch version if it holds nothing but Renovate commits since the last tag.
- Our own work: merge `develop` into `main` with a pull request, then create
  the release.

Renovate's updates reach `develop` by merging `main` into it.

## Running locally

```sh
cd backend && go run . serve                     # PocketBase on :8090
cd frontend && npm install && npm run dev        # Vite on :3000 (copy .env.example to .env)
```

## Tests

```sh
cd backend && go test -race ./...                    # unit, tile + PocketBase API tests, no Docker (~2 min with -race)
cd frontend && npm test && npm run lint && npx tsc --noEmit && npx tsc -p tsconfig.node.json --noEmit
cd frontend && npm run e2e:docker                    # end-to-end, in the Playwright image (needs Go and Docker)
```

End-to-end tests (`frontend/e2e/*.e2e.ts`, Playwright) run the production
build served by the real backend (`e2e/backend.sh`: fresh database, port
18092, shared by all tests: one that adds trails needs a server of its own,
as `offline-trails.e2e.ts` has) as a desktop, an Android phone (Chromium)
and an iPhone (WebKit, Safari's engine). `npm run e2e:docker` runs them in the same image as CI,
browsers included; `npm run e2e` runs them with locally installed browsers
(`npx playwright install`). The image tag is the version of the
installed `@playwright/test`, so they cannot drift apart. Emulation does not cover the real Safari toolbar,
notches, system bars, installing, or Safari's storage eviction. Before a
release that touches offline maps, on a real iPhone: add the app to the
Home Screen, download an area, switch to airplane mode, relaunch it, and
check the map, the trails and that no control sits under the notch, the
home indicator or Safari's toolbar.

CI (`.github/workflows/test.yml`) runs all of the above, end-to-end included, on pushes and PRs to
`main` and `develop`. `.github/workflows/vulnerabilities.yml` scans the
Go dependencies (`govulncheck`) every night on `main`, never on PRs; it fails
only when a fix exists and the code reaches the vulnerable function. npm is
left to Dependabot alerts.

Where things are tested:

- `backend/services/access_test.go` — who may do what, through the real
  PocketBase HTTP API with the app's rules, hooks and fixtures. A rejected
  create answers 400, a rejected update/delete 404.
- `backend/services/orchestration_test.go`, `mvt_cache_memory_test.go` —
  cache invalidation, ghost trails, concurrency (`-race`), with a fake
  generator.
- `backend/services/mvt_generator_sqlite_test.go` — the real generator on a
  SQLite file, tiles decoded: index = tiles the line crosses, where tiles
  draw a trail (< 2 m), simplification per zoom, lines past tile seams, one
  marker per trail end, property values, ground distance, deleted/moved
  trails leave no ghost, full chain from a PocketBase change to the served
  tile.
- `backend/apiHandlers/*_test.go` — HTTP caching and routing: the built
  frontend (deep links, assets, the API not swallowed by the SPA fallback)
  and tiles (empty ones must be browser-cacheable too: MapLibre re-requests
  the z12 tile at every zoom past it).
- `backend/pmtiles/extract_test.go` — the extract holds exactly the bbox's
  tiles (leaf directories, shared contents), reads archives written by
  go-pmtiles, refuses too large areas before downloading tiles, hosts
  ignoring `Range`, and archives replaced mid-extract.
- `backend/pmtiles/edge_test.go` — what could crash or overload: a real
  Protomaps extract, empty areas, world edges, malformed bboxes, the world
  at z15, broken upstreams, clients leaving mid-download, fuzzing
  (`go test -fuzz=FuzzRead ./pmtiles/`, `-fuzz=FuzzPlan`).
- `backend/apiHandlers/offline_test.go` — who may extract, the status of
  each refusal, the anti-spam limits (also under `-race`), stalled sources,
  the trail archive's ETag/304/Range.
- `backend/services/trail_archive_test.go` — the trail archive is exactly
  the served tiles; a deleted trail leaves no ghost in it.
- `backend/utils/gpx_test.go` — GPX parsing, plus a fuzz test
  (`go test -fuzz=FuzzParseGPXFile ./utils/`).
- `backend/utils/gpx_elevation_test.go` — setting track elevations changes
  nothing else in the file, byte for byte; refuses what it cannot edit
  safely; fuzz test (`go test -fuzz=FuzzSetTrackElevations ./utils/`).
- `backend/dem/dem_test.go` — elevations read from real Mapterhorn tiles,
  interpolation, refusals before any download.
- `backend/services/download_test.go` — GPX downloads come gzipped (the
  elevation profile fetches one per trail opened).
- `backend/services/elevation_test.go` — uploads and the startup pass
  store the DEM elevations, keep the file when Mapterhorn fails, never
  overwrite a file replaced meanwhile.
- `backend/telemetry/*_test.go` — no endpoint means no SDK, shutdown
  flushes every signal, JSON logs with the trace id. Other packages read
  spans and metrics with `telemetry/telemetrytest` (one in-memory SDK per
  test binary: spans reset per test, metrics as deltas).
- `backend/services/*metrics_test.go`, `tracing_test.go`,
  `apiHandlers/observe*_test.go`, `offline_telemetry_test.go` — what each
  metric counts and with which attributes, the spans and their parents.
- `frontend/src/**/*.test.ts` — Vitest: GPX round trip, tile feature
  conversion, geo helpers, `canEditTrail`, a failed contour worker fails
  its tiles instead of leaving MapLibre waiting.
- `frontend/e2e/offline-boot.e2e.ts` — the app opens with no network once
  visited (service worker `src/sw.ts`; the build lists its files in it),
  and keeps the rider signed in; a session the server refuses still ends.
- `frontend/e2e/offline-area.e2e.ts` — a downloaded area draws base map,
  contours and its fonts and sprites (from Protomaps, stored with the area)
  with no network, opened later offline: picker, extract, OPFS, style.
  Removing an area updates the storage figure at once. The Offline base
  map is greyed out until an area is stored, and goes with it. The
  backend extracts from `e2e/upstream.mjs`, which serves small real
  archives (`OFFLINE_OSM_URL`, `OFFLINE_DEM_URL`), never the planet ones.
- `frontend/e2e/offline-trails.e2e.ts` — a trail added after the download
  reaches the phone at its next launch online and draws offline; a launch
  with nothing changed gets a 304. Slow (~1.5 min): it waits for the server
  to rebuild its trail archive (30 s after changes settle), twice.
- `frontend/e2e/offline-refusals.e2e.ts` — the server's refusals (422,
  429, 503, 502) are shown and store nothing, a cancelled download leaves
  no file, signed-out riders are told to sign in. Refusals are faked with
  routes, which Playwright's WebKit does not apply to worker requests: those
  run in Chromium only.
- `frontend/e2e/layout.e2e.ts` — on a small phone and a phone in
  landscape, the map controls, the offline dialog and the area picker are
  on screen and nothing covers them. On desktop, the area picker frames
  and downloads only the map beside the trail panel.
- `frontend/e2e/install.e2e.ts` — the app is installable (manifest, icon,
  both offline); iPhone riders in a Safari tab are told to add it to the
  Home Screen.
- `frontend/e2e/screens.e2e.ts` — the offline dialog and area picker per
  device against reference images (map hidden, storage masked). Made in
  the Playwright image; after a deliberate UI change, refresh them with
  `npm run e2e:docker -- --update-snapshots` and review the images.
- `frontend/src/offline/size.test.ts` — the area picker counts tiles as the
  server does.

Conventions: for a bug, write the failing test first, watch it fail, then
fix. Every test gets a comment saying what it guarantees. Test what carries
the app's value (access, tiles, GPX); skip trivial code.

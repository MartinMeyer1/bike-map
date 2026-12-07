# Offline maps — design note

Riders download an area before a ride and use the map without signal: base
map, terrain and trails, worldwide, at the most detail the sources have.

## Sources

| Layer | Source | Zooms |
|---|---|---|
| Base map | Protomaps daily build (`build.protomaps.com`, newest key of `builds.json`) | z0–15 (its max) |
| Terrain | Mapterhorn `planet.pmtiles` (global only, no regional archives) | z0–12 |
| Trails | our own `/api/offline/trails.pmtiles`: every trail of the world, one file (~10 MB) | z6–12 |

MapLibre overzooms past each max. Both upstreams are clustered PMTiles
archives of 100+ GB.

## Why the server extracts

- Protomaps and Source Cooperative discourage browsers hotlinking their
  archives ("hotlinking to these downloads is discouraged", "we don't
  recommend cross-origin hotlinking directly to source.coop URLs");
  `build.protomaps.com` sends no CORS headers anyway. Their documented use
  is `pmtiles extract` against those URLs, which is what the server does.
- Copying the planet to our own storage (their recommendation) means
  ~120 GB: the server has 40 GB and the project pays for nothing.
- The client asks once per archive and receives one PMTiles file.

## How an extract works

`GET /api/offline/{osm|dem}.pmtiles?bbox=minLon,minLat,maxLon,maxLat`,
signed-in users only.

1. Read the upstream header and root directory (one range request), then
   the leaf directories the bbox needs (merged ranges).
2. List the tiles of the bbox at every zoom; look each up in the directory.
   The output layout (header, directories, metadata, tile offsets) and so
   its exact size are known **before any tile is downloaded**.
3. Refuse if too large; else send headers with `Content-Length` and stream
   the archive: tile data is fetched in merged byte ranges (≤ 5 % overfetch,
   like `go-pmtiles`), a few in parallel, written in order.

Nothing is written to the server's disk: the archive streams from upstream
to the client. Memory is bounded by the in-flight ranges.

Our own small PMTiles v3 reader/writer (`backend/pmtiles`), not
`go-pmtiles`: that module pulls in the AWS, Azure and GCP SDKs (+19 MB
binary, ~400 modules) for one function.

## Limits (abuse and overload)

| Guard | Value | Why |
|---|---|---|
| Disk | 0 bytes | streamed, never staged; well under the 10 GB budget |
| Tiles per extract | capped before listing | a world bbox at z15 is a billion tiles |
| Bytes per extract | capped from the planned size | refused before any tile download |
| Extracts at once, server-wide | small, others get 503 + `Retry-After` | bandwidth and memory of a small server |
| Extracts at once, per user | 1, else 429 | one user cannot take every slot |
| Extracts per user per hour | quota, else 429 | spam |
| Duration | deadline per extract | a stalled upstream must free its slot |
| Upstream without range support | refused | a `200` instead of `206` would be the whole planet |
| Upstream changed mid-extract | aborted (ETag differs from the first read) | mixing two builds corrupts the archive |

## Trails: one world file

Trails are small (500 trails ≈ 1.2 MB) and are what changes, so the client
keeps the whole world's trails rather than an area: one file, no area to
choose, and a cheap freshness check.

- Rendered from the tile generator (the source of truth; the background
  tile queue drops tiles when full, so a copy of the cache could miss
  some), every tile z6–12 that a trail crosses, empty tiles left out.
- Held in memory, never on disk: derived data, rebuilt at startup.
- Rebuilt when a trail, rating or comment changed, once tile generation has
  been idle 30 s (500 trails: 90 ms). Replaces the old MBTiles backup,
  which nothing read.
- Served with an ETag and `Cache-Control: no-cache`: the client revalidates
  (304 when current); `Range` is supported, not used by the client yet.

## Client

- **Opens offline.** A service worker (`src/sw.ts`) keeps the app shell,
  cache first; the build
  writes the file list and a content version into it (`precache` in
  `vite.config.ts`). A deploy installs a new worker; the app updates at the
  next launch.
- **Storage.** The archives are files of the origin private file system
  (OPFS), written by a worker (`offline/download.worker.ts`): Safari writes
  OPFS files only through a sync access handle, which exists in workers
  only. Each download is a new file name, so a map never reads half a file;
  the state (`offline/store.ts`, localStorage) points to the current files
  and leftovers are deleted. `navigator.storage.persist()` before
  downloading.
- **Tiles.** MapLibre reads `offline://<file>/{z}/{x}/{y}` through a
  protocol handler on the page (`offline/tiles.ts`, the `pmtiles` library
  over the OPFS file), not through the service worker: MapLibre fetches
  tiles from its own workers, and whether a service worker sees those
  requests differs between browsers.
- **Fonts and sprites** come from Protomaps
  (`protomaps.github.io/basemaps-assets`, its documented URL, CORS open),
  not this repository: nothing to keep up to date. They are stored with an
  area (Latin ranges, `offline/assets.ts`) in a cache the service worker
  answers from, and any other range the map asks for online is kept too.
  Their URL carries the sprite version (`v4`) of `@protomaps/basemaps`.
- **Style** (`offline/offlineStyle.ts`): Protomaps layers, hillshade, and
  contours traced by `maplibre-contour` from the terrain archive in our own
  worker (`offline/contours.worker.ts`, reading OPFS itself): its own worker
  cannot reach the protocol, and on the page's thread tracing stalled zooms
  on phones (frames of 150 ms at 6× CPU slowdown), `sparse` so tiles at
  the edge of the area still get contours. Attribution "Protomaps ©
  OpenStreetMap, © Mapterhorn".
- **Area.** The view is the area; the picker counts tiles as the server
  does and refuses what it would refuse (`offline/size.ts`). Fonts and
  sprites, base map, then terrain (one extract per rider at a time), then
  the trails.
- **Trails.** The world file; at launch with network it is revalidated
  (304 when unchanged), else re-downloaded whole.
- **Installable**: a web app manifest and a touch icon. Safari on iOS
  deletes the storage of a site unused for 7 days unless it is on the Home
  Screen, so iPhone riders in a tab are told to add it there.
- **The Offline base map**, chosen in the base map picker like the others
  (greyed out until an area is stored; its settings button beside it opens
  the downloads), draws the stored area and trails only. A launch with no
  network opens on it when an area is stored, without changing the saved
  choice; removing the area puts the default map back.

## Not kept from `feature/offline-mode`

The `tile-worker` container, its job queue, the `offline_bundles`
collection, TTL/lease/janitor, the disk budget, size estimates parsed from
logs: all existed only because archives were staged on the server. The
trails archive is kept, but built from the generator, in memory, instead of
converting an MBTiles copy of the cache in a separate container.

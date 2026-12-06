# Offline maps — design note

Riders download an area before a ride and use the map without signal: base
map, terrain and trails, worldwide, at the most detail the sources have.

## Sources

| Layer | Source | Zooms |
|---|---|---|
| Base map | Protomaps daily build (`build.protomaps.com`, newest key of `builds.json`) | z0–15 (its max) |
| Terrain | Mapterhorn `planet.pmtiles` (global only, no regional archives) | z0–12 |
| Trails | our `/api/tiles` | z6–12 |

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
| Upstream changed mid-extract | aborted (`If-Match` on the first ETag) | mixing two builds corrupts the archive |

## Client (to do)

- PWA: the app shell is precached, else nothing opens offline.
- The two archives are stored in OPFS; the service worker answers
  `/_offline/{osm,dem,trails}/{z}/{x}/{y}` by reading them by range
  (reuse of the earlier `feature/offline-mode` stash).
- Trails: tiles z6–12 of the area from `/api/tiles`.
- Offline style: Protomaps layers, hillshade and contours
  (`maplibre-contour`) from the terrain archive; glyphs and sprites served
  by us.
- `navigator.storage.persist()`; attribution "Protomaps © OpenStreetMap",
  "© Mapterhorn".

## Not kept from `feature/offline-mode`

The `tile-worker` container, its job queue, the `offline_bundles`
collection, TTL/lease/janitor, the disk budget, size estimates parsed from
logs, and the PMTiles snapshot of trails: all existed only because archives
were staged on the server.

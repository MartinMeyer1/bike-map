# BikeMap

Mountain bike trails shared between friends: upload a GPX, rate and comment
the rides, and find them all on one map, even with no signal in the
mountains.

**[bike-map.ch](https://bike-map.ch)** · **[Live dashboard](https://nobletrout3482.grafana.net/public-dashboards/95f81c1275294a2fb392d40d0e726686?from=now-7d)**

![BikeMap](docs/screenshots/bikemap.png)

## What it does

- **Trails on a vector map**, coloured by difficulty (S0–S5), with
  elevation gain and loss computed from a terrain model.
- **Ratings and comments**; unridden trails are proposals any editor can
  fix, until someone rides and confirms them.
- **Route drawing** on the map, snapped to paths by
  [BRouter](https://brouter.de).
- **Offline maps**: download an area (base map, terrain and every trail)
  and the installed app works in airplane mode.

## How it is built

- **Backend: Go on [PocketBase](https://pocketbase.io)** for auth, data
  and files. The trail tiles are rendered in Go from a SQLite index, at
  several levels of detail, and cached in memory.
- **Frontend: React, TypeScript and MapLibre GL.** Trails come only from
  vector tiles; offline, the tiles are read from PMTiles files stored in the
  browser (OPFS) and served to the map by a service worker.
- **Offline areas** are cut on the fly from the planet-wide
  [Protomaps](https://protomaps.com) and [Mapterhorn](https://mapterhorn.com)
  archives and streamed, never written to disk
  ([design](docs/offline-maps.md)).
- **One `FROM scratch` Docker image**: the Go binary serves the frontend and
  its own Let's Encrypt HTTPS. GitHub Actions builds and deploys it.

## Observability

Traces, metrics and logs go to Grafana Cloud over OpenTelemetry. An
external check probes the site every minute. The
[public dashboard](https://nobletrout3482.grafana.net/public-dashboards/95f81c1275294a2fb392d40d0e726686?from=now-7d)
is live; how it is wired is in [docs/observability.md](docs/observability.md).

![Public dashboard](docs/screenshots/grafana.png)

## Running locally

```sh
cd backend && go run . serve                     # API on http://localhost:8090
cd frontend && cp .env.example .env && npm install && npm run dev   # http://localhost:3000
```

## Tests

```sh
cd backend && go test -race ./...                    # tiles, access rules, offline extracts, telemetry
cd frontend && npm test && npm run e2e:docker        # unit, then end-to-end on desktop, Android and iPhone
```

CI runs all of it on every push and pull request. [AGENTS.md](AGENTS.md)
explains how the pieces fit together and what each suite covers.

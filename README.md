# BikeMap

A web app for sharing mountain bike trails with friends. Upload GPX files, rate trails, and discover new rides.

[bike-map.ch](https://bike-map.ch)

## Tech Stack

- **Frontend**: React (TypeScript), Vite, MapLibre GL rendering vector tiles
- **Backend**: PocketBase (Go) for auth, data and files; the trail tiles are rendered in Go from a SQLite index
- **Routing**: the public [BRouter](https://brouter.de) instance for drawing routes
- **Deployment**: one Docker image (the Go backend also serves the built frontend), Docker Compose, HTTPS served by PocketBase itself, built and deployed by GitHub Actions

## Observability

Traces, metrics and logs go to Grafana Cloud over OpenTelemetry; see
[docs/observability.md](docs/observability.md).

![Public dashboard](docs/observability/screenshots/public.png)

## Running locally

```sh
cd backend && go run . serve                     # API on http://localhost:8090
cd frontend && cp .env.example .env && npm install && npm run dev   # http://localhost:3000
```

## Tests

```sh
cd backend && go test -race ./...                    # unit, tile and API access tests
cd frontend && npm test
```

The same checks run in CI on every push and pull request. See
[AGENTS.md](AGENTS.md) for how the pieces fit together and what each test
suite covers.

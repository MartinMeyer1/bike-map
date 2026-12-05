# BikeMap

A web app for sharing mountain bike trails with friends. Upload GPX files, rate trails, and discover new rides.

[bike-map.ch](https://bike-map.ch)

## Tech Stack

- **Frontend**: React (TypeScript), Vite, MapLibre GL rendering vector tiles
- **Backend**: PocketBase (Go) for auth, data and files; PostGIS renders the trail tiles
- **Routing**: BRouter for drawing routes, restricted to editors
- **Deployment**: one Docker image (the Go backend also serves the built frontend), Docker Compose behind Traefik, built and deployed by GitHub Actions

## Running locally

```sh
docker compose -f docker-compose.dev.yml up -d   # PostGIS
cd backend && go run . serve                     # API on http://localhost:8090
cd frontend && cp .env.example .env && npm install && npm run dev   # http://localhost:3000
```

## Tests

```sh
cd backend && go test -race ./...                    # unit and API access tests
cd backend && go test -race -tags=integration ./...  # + PostGIS tile tests (needs Docker)
cd frontend && npm test
```

The same checks run in CI on every push and pull request. See
[AGENTS.md](AGENTS.md) for how the pieces fit together and what each test
suite covers.

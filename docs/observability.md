# Observability

The backend exports traces, metrics and logs over OTLP/HTTP, straight to
Grafana Cloud in production (no collector). Code: `backend/telemetry/`
(providers, logs), `apiHandlers/observe.go` (requests), the `metrics.go`
of `services/` and `apiHandlers/` (business metrics).

## Configuration

Only the standard OpenTelemetry variables:

| Variable | Effect |
| --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Base URL of the OTLP/HTTP receiver. Unset: nothing is installed, the OpenTelemetry API stays a no-op (dev, CI, tests). |
| `OTEL_EXPORTER_OTLP_{TRACES,METRICS,LOGS}_ENDPOINT` | Enable one signal alone. |
| `OTEL_EXPORTER_OTLP_HEADERS` | `Authorization=Basic%20<base64 of instance id:token>` for Grafana Cloud. |
| `OTEL_SERVICE_NAME` | Defaults to `bike-map` (the dashboards filter on `job="bike-map"`). |
| `OTEL_RESOURCE_ATTRIBUTES` | e.g. `deployment.environment.name=production`. |
| `OTEL_SDK_DISABLED=true` | Turns everything off. |
| `OTEL_METRIC_EXPORT_INTERVAL`, `OTEL_TRACES_SAMPLER(_ARG)` | Read by the SDK (default 60 s, every trace kept). |

Only OTLP over HTTP (protobuf) is built in, not gRPC: Grafana Cloud's OTLP
gateway is HTTP, and the gRPC exporters would grow the binary.

In production, set the endpoint and headers in the `.env` next to
`docker-compose.yml` (see `.env.example`), from the Grafana Cloud stack's
*OpenTelemetry* page. At shutdown (SIGTERM) PocketBase stops serving, then
the last spans, metrics and logs are flushed (10 s at most).

## Local stack

`docker-compose.observability.yml` runs `grafana/otel-lgtm` (collector,
Prometheus, Loki, Tempo, Grafana in one container):

```sh
docker compose -f docker-compose.observability.yml up -d
cd backend && OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 OTEL_METRIC_EXPORT_INTERVAL=10000 go run . serve
```

Grafana is on <http://localhost:3001> (Vite has 3000), signed in as admin.
For realistic traffic, run the end-to-end tests against it: the backend
they start inherits the variables.

```sh
cd frontend && OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 OTEL_METRIC_EXPORT_INTERVAL=10000 npm run e2e
```

## Signals

**Logs**: slog, one JSON object per line on stdout (also with no
endpoint), `trace_id` and `span_id` added within a span; the standard `log`
package goes through it too. Exported over OTLP with their trace context:
in Grafana, a log line links to its trace. No personal data: no email, IP
or user name is logged (PocketBase's own request log, in its database, is
separate).

**Traces**: one server span per request, named after the route pattern
(`GET /api/tiles/{path...}`), never the raw path. Incoming `traceparent`
headers are ignored (clients are the public) and none is sent to
Mapterhorn or Protomaps (no propagator). Client spans for those requests.
Manual spans: `tile.render` (a tile rendered for a client request),
`gpx.validate`, `elevation.lookup`, `offline.extract`, `trail.sync`,
`trails.sync_all`, `trail_archive.build`. PocketBase's record events carry
no context, so `trail.sync` after an upload is a trace of its own.

**Metrics**, kept low in cardinality for the free tier (10k series): no
ids, tile coordinates or raw paths as attributes; routes by pattern,
methods outside the standard ones as `_OTHER`, a source name not served
as `unknown`. Prometheus names: dots become underscores, counters get
`_total`, units a suffix (`_seconds`, `_bytes`).

| Metric | Type | Attributes |
| --- | --- | --- |
| `http.server.request.duration` | histogram, s | `http.request.method`, `http.route`, `http.response.status_code` |
| `http.client.request.duration` | histogram, s | `server.address`, … (otelhttp) |
| `go.*` | runtime | (contrib `runtime`) |
| `process.cpu.time`, `system.cpu.time`, `system.memory.*`, `system.network.io` | host | `cpu_mode`, `system_memory_state`, `network_io_direction` (contrib `host`, reads `/proc`, no cgo) |
| `process.uptime` | gauge, s | |
| `bikemap.tiles.requests` | counter | `cache` (hit, miss), `zoom` |
| `bikemap.tiles.render.duration` | histogram, s | `zoom` |
| `bikemap.tiles.size` | histogram, By | `zoom` |
| `bikemap.tiles.cached` | gauge | |
| `bikemap.tiles.invalidated` | counter | |
| `bikemap.trails.uploads` | counter | `result` (success, invalid_gpx, refused, error) |
| `bikemap.trails.total` | gauge | |
| `bikemap.trails.updates`, `bikemap.trails.deletes` | counter | |
| `bikemap.ratings.created`, `bikemap.comments.created` | counter | |
| `bikemap.gpx.downloads` | counter | |
| `bikemap.shares.views` | counter | |
| `bikemap.users.total` | gauge | |
| `bikemap.users.signups` | counter | |
| `bikemap.auth.logins` | counter | `provider` (google, password if enabled) |
| `bikemap.dem.request.duration` | histogram, s | `result` (success, error) |
| `bikemap.dem.trails_processed` | counter | |
| `bikemap.offline.extracts` | counter | `source` (osm, dem, unknown), `result` (success, refused, failed, cancelled) |
| `bikemap.offline.extract.refusals` | counter | `reason` (unknown_source, invalid_bbox, quota, busy_user, busy_server, too_large) |
| `bikemap.offline.extract.duration` | histogram, s | `source` |
| `bikemap.offline.extract.size` | histogram, By | `source` |
| `bikemap.offline.trail_archive.downloads` | counter | `status` |
| `bikemap.disk.free`, `bikemap.disk.total` | gauge, By | filesystem of `--dir` |
| `bikemap.db.size` | gauge, By | `db` (pocketbase, tile_index), WAL included |
| `bikemap.storage.size` | gauge, By | stored files (GPX and their metadata) |

Counters count what users do through the API (request hooks): the
startup sync, the elevation pass and test fixtures do not count. Uploads
are counted by a route middleware: PocketBase checks the create rule
before its request hooks, which never see a refused upload.

The host metrics read `/proc`: in a container, `system.*` are the host
VM's (one VM here), `process.*` the backend's.

## Health

`GET /api/health` is PocketBase's, with the backend's checks added: the
database and the tile index. A failing check answers 503 with its name
(`{"data":{"tile_index":"unavailable"}}`), the error itself goes to the
logs; when all pass, PocketBase's answer is kept (its admin UI reads it).

### Seen from outside

Grafana Cloud's Synthetic Monitoring checks it from outside, which also
covers DNS and the Let's Encrypt certificate PocketBase renews itself (the
`scratch` image has no Docker `HEALTHCHECK`; Docker would not restart an
unhealthy container anyway). In Grafana Cloud: *Testing & synthetics →
Synthetics → Add check → HTTP*, URL `https://bike-map.ch/api/health`,
a few European probes, every minute; any job name. Its results land in
the stack's Prometheus (`probe_*`, labels `job` = the check's name,
`instance` = the URL, `probe`), which the public dashboard reads by the
URL's path: its *Availability* row stays empty until the check exists.
Synthetic Monitoring alerts on failed checks itself.

## Dashboards

Two dashboards, in `docs/observability/dashboards/`, made against the local
stack with realistic traffic (every panel checked to show data):

- `public.json`, **BikeMap**: the showcase, fit for Grafana's external
  sharing: no dashboard variables (not supported there), Prometheus and Loki
  only (no Tempo), aggregates only. Reachability from outside, response
  time by probe and certificate expiry (Synthetic Monitoring), traffic, p95 latency, server errors,
  tile cache, trails and riders, uploads, offline maps, CPU, memory, disk,
  database size, uptime, log volume by level.
- `private.json`, **BikeMap — debug**: variables (service, environment,
  routes, log search), latency and errors by route, outgoing requests,
  Go runtime, logs (errors first) and traces (slowest requests, failed
  spans, extracts and tile renders).

![Public dashboard](observability/screenshots/public.png)

![Private dashboard](observability/screenshots/private.png)

To import one: Dashboards → New → Import, upload the file, and pick the
Prometheus, Loki (and Tempo) data sources it asks for (`${DS_*}` inputs:
no data source or dashboard UID is hard-coded). Change a dashboard in
Grafana, then *Export → Export for sharing externally* and replace the file.

A log line links to its trace if the Loki data source has a derived field
on `trace_id` pointing to Tempo (Grafana Cloud sets it up for OTLP logs).

### Disk alert

`alerts/disk.json` is a Grafana-managed alert rule: the disk holding
pb_data over 80 % for 10 minutes. Create it with the provisioning API,
filling in a folder UID and the Prometheus data source UID:

```sh
sed -e 's/${FOLDER_UID}/<folder uid>/' -e 's/${DS_PROMETHEUS}/<prometheus uid>/' docs/observability/alerts/disk.json |
  curl -X POST "$GRAFANA_URL/api/v1/provisioning/alert-rules" \
    -H "Authorization: Bearer $GRAFANA_TOKEN" -H 'Content-Type: application/json' -d @-
```

It notifies the default contact point. The disk panel of both dashboards
turns red past the same threshold.

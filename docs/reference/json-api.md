# JSON API

The JSON API under `/api/` exposes the wizard's operations for scripts. Request
and response bodies are JSON; errors are `{"error": "<message>"}` with a
4xx/5xx status. The API uses the same authentication as the UI
([Security](../operations/security.md)).

## Writing

Every write goes through the same plans as the UI and is recorded as a
[change](../usage/changes.md):

| Parameter | Effect |
| --- | --- |
| `?dry_run=1` | Do not write; answer with the planned change: `kind`, `summary`, `documents` (with `operation`, `before`, `after` and a field-level `diff`), `skipped`, `warnings`, `reconfigure_candidates`. |
| `?reason=…` or header `X-Change-Reason` | Reason stored with the change. |
| `?reconfigure=1` | Reconfigure the affected clients after writing (some endpoints also accept `"reconfigure": true` in the body). |

Answers of a write:

| Status | Body |
| --- | --- |
| 200 | the change record (`id`, `kind`, `summary`, `reason`, `user`, `time`, `status`, `documents`, `skipped`, `reconfigure`) |
| 200 | `{"status": "unchanged", "skipped": {…}}` if nothing had to be written |
| 400 / 404 / 409 | `{"error": …}` if the change could not be planned (invalid input, missing document, conflict); nothing was written |
| 502 | `{"error": …, "change": {…}}` if the change failed while applying, or a reconfigure failed (see `change.reconfigure`) |

## Session

`GET /api/session` → `{"user": "alice"}`: the user the wizard records for
changes ([Security](../operations/security.md#users)). The UI asks it when a
request got no answer, to tell an expired proxy login from an unreachable
wizard.

## Health

`GET /api/health` (no authentication) checks the MetricQ connection
(`get_metrics`), CouchDB (`wizard_changes`) and the RabbitMQ management API:
`{"ok": true, "checks": {"metricq": "ok", "couchdb": "ok", "rabbitmq_api": "ok"}}`,
or status 503 with the error of each failed check.

## Metrics

`GET /api/metrics?q=&source=&limit=` → `[{"name": …, "metadata": {…}}, …]`,
sorted by name. `limit` is 1–1000 (default 100).

- Without `q`: one manager request `get_metrics {format: "object", limit}`,
  filtered by `source` in the wizard.
- With `q`: one request `get_metrics {format: "object", infix: q, limit}`
  over all metrics, filtered by `source` in the wizard. With an older manager
  the wizard retries with `historic: true` (see
  [Metric Library](../usage/metric-library.md#finding-metrics)).

A manager answer `{"error": …}` is reported as status 502.

`GET /api/metrics/<name>` →
`{"name", "metadata", "source", "consumers": [token…], "issues": […]}`

`POST /api/lifecycle` with `{"metrics": ["a.b", …], "action": "archive"}`
writes the metadata of all allowed metrics; refused metrics are listed in the
change's `skipped`. Actions as in [UI routes](ui-routes.md#metric-library).

`GET /api/live?metric=<name>` upgrades to a WebSocket that sends
`{"time": <unix ms>, "value": <float>}` per data point, or `{"error": …}`
before closing. The server pings every 15 s.

## Clients

| Method | Path | Body / response |
| --- | --- | --- |
| GET | `/api/clients` | `[{"id", "type", "active"}]` |
| POST | `/api/clients/discover` | `{"clients": [token…], "count"}` after 3 s |
| GET | `/api/clients/<token>` | configuration |
| PUT | `/api/clients/<token>` | configuration; creates or replaces (change) |
| DELETE | `/api/clients/<token>` | deletes the configuration (change) and forgets the discovery answer |
| POST | `/api/clients/<token>/reconfigure` | sends the configuration (change without documents) |
| GET | `/api/clients/<token>/produced` | metric names |
| GET | `/api/clients/<token>/consumed` | metric names |
| GET | `/api/clients/<token>/backups` | backup ids, newest first |
| GET | `/api/clients/<token>/backups/<id>` | backup content |
| POST | `/api/clients/<token>/backups/<id>` | restore (change) |

## Sources

Same as clients for tokens starting with `source-`, except that
`GET /api/sources` returns `[{"id", "type"}]` without the discovery state;
`GET|PUT /api/sources/<token>` (PUT requires an existing configuration),
`POST /api/sources/<token>/reconfigure`, `/api/sources/<token>/backups[/<id>]`.

## Databases

`GET /api/databases` → `[{"id": "db-…", "metrics": {…}}]`

`POST /api/databases` assigns metrics (change):

```json
{
  "database": "db-hta",
  "metrics": [
    {"name": "a.power", "intervalMin": "40ms", "intervalMax": "40000s", "intervalFactor": 10}
  ],
  "reconfigure": true
}
```

Validation as in the
[Workshop](../usage/metric-workshop.md#persisting-metrics-in-a-database).
Like the Workshop, the API skips metrics that are historic, configured in
another database or without metadata (listed in the change's `skipped`), and
refuses databases whose `metrics` is a list of names.

## Combinators

| Method | Path | Body / response |
| --- | --- | --- |
| GET | `/api/combinators` | `[{"id": "transformer-…combinator…", "metrics": {…}}]` (token contains `combinator`) |
| GET | `/api/combinators/<token>/<metric>` | the metric entry |
| PUT | `/api/combinators/<token>/<metric>` | `{"expression": {…}, "metadata": {"unit": "W"}, "reconfigure": bool}` (change); `metadata` keys are set, empty strings remove keys, other entry fields are kept |
| DELETE | `/api/combinators/<token>/<metric>` | removes the entry (change) |

## Changes

| Method | Path | Response |
| --- | --- | --- |
| GET | `/api/changes?token=&limit=` | change records, newest first; with `token` those that changed or reconfigured that client; `limit` 1–1000 (default 100) |
| GET | `/api/changes/<id>` | one change record |
| POST | `/api/changes/<id>/rollback` | rolls the change back (a new change; `dry_run`, `reason`, `reconfigure` as above) |

## Issues

`GET /api/issues` → all issue documents. `DELETE /api/issues/<id>` dismisses
one (not recorded as a change).

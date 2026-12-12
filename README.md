# metricq-wizard

Operations interface for [MetricQ](https://github.com/metricq/metricq), built as a
single Go binary. The pages are rendered on the server from Go templates and
made interactive with an embedded HTMX frontend; there is no Node/npm build
step. It replaces the legacy wizard (`metricq-wizard-backend` and
`metricq-wizard-frontend`), but is not a 1:1 port; see the
[vision](docs/concept/vision.md). The full documentation is in
[`docs/`](docs/index.md) (MkDocs, published via GitHub Pages).

Bootstrap 5.3, HTMX 2.0.9, idiomorph and uPlot are vendored in `web/vendor/`
together with their licenses and `SHA256SUMS`. Update them with
`scripts/update-vendor.sh`.

## Features

- **Problems:** background health scan of metrics, clients and combinators,
  with history, explanations and dismissing. Also exported for Prometheus.
- **Metrics:** catalog with search, lifecycle and taxonomy facets, paging and a
  selection across pages with bulk actions. The metric page shows metadata,
  source, consumers, storage, a dependency trace and a live graph (WebSocket).
- **Sources:** one workbench per source with its devices, hosts, paths or
  channels and the metrics they offer.
  - Built-in plugins: HTTP (json, openbmc, sidecooler; basic, cookie and
    Redfish logins), BACnet, LMG, SNMP, Modbus and IPMI.
  - Every other source is edited generically.
- **Databases** and **Combined:** store metrics with intervals, define combined
  metrics with checks and a preview of the result, see combinator worker status.
- **Topology:** graph of sources, combinators and databases. Edges are
  measured in metrics or values per second, and the graph can be filtered by
  client.
- **Changes:** every change is shown as a diff before it is applied. It is
  recorded with user, reason and the clients' reconfigure answers, backed up,
  and can be rolled back.
- **Lifecycle:** live-only, archive and hide metrics. Persisted metrics are
  protected from deletion.
- Optional basic auth (bcrypt), or the user name from an authenticating proxy.

## Running

```bash
METRICQ_SERVER=amqp://admin:admin@localhost:5672/ \
COUCHDB_URL=http://admin:admin@localhost:5984 \
RABBITMQ_API_URL=http://admin:admin@localhost:15672/api \
WIZARD_DATA_DIR=./data \
go run .
```

The defaults point to the local development environment of MetricQ
(`../metricq/docker-compose-development.yml`). The most important variables:

| Variable | Default | Purpose |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `METRICQ_SERVER` | `amqp://admin:admin@localhost:5672/` | MetricQ RabbitMQ (AMQP) |
| `METRICQ_TOKEN` | `metricq-wizard` | Agent token |
| `COUCHDB_URL` | `http://admin:admin@localhost:5984` | CouchDB for configurations, metadata, backups and change records |
| `RABBITMQ_API_URL` | `http://admin:admin@localhost:15672/api` | RabbitMQ management API, for bindings and queues |
| `RABBITMQ_DATA_VHOST` | `/` | vhost of the `metricq.data` exchange |
| `WIZARD_DATA_DIR` | empty (`/data` in the image) | Directory of `wizard.db` (SQLite) with health issues, discovery answers and changes waiting for review; empty keeps them in memory |
| `WIZARD_HTPASSWD` | empty | htpasswd file (bcrypt, `htpasswd -B`); enables basic auth |
| `WIZARD_USERS` | empty | `user:bcrypt-hash,…`; enables basic auth |
| `WIZARD_USER_HEADER` | empty | Header with the user name set by an authenticating proxy |
| `WEB_DIR` | empty | Serve the frontend from the file system instead of `go:embed` |

All variables (WebView and codex links, required taxonomy fields, health scan
interval, …): [Configuration](docs/operations/configuration.md). See also
[Deployment](docs/operations/deployment.md) (container image) and
[Security](docs/operations/security.md).

Frontend development:

```bash
WEB_DIR=./web go run .
```

With `WEB_DIR`, static files are served with `Cache-Control: no-store`, so
changes to CSS and JavaScript take effect after a reload. Templates are read
at startup; changes to them and to Go code need a restart.

## Tests

```bash
go test ./... && go vet ./...
node --check web/live.js web/combinator.js web/topology.js web/ui.js web/workspace.js web/workbench.js
node tests/workspace.test.cjs && node tests/combinator.test.cjs
scripts/update-vendor.sh --verify
```

Browser tests (go-rod, against the local MetricQ development environment):

```bash
go test -tags browser -run Browser ./...
```

Details: [Testing](docs/development/testing.md).

Building the documentation locally:

```bash
pip install -r requirements-docs.txt
mkdocs serve
```

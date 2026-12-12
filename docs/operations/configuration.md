# Configuration

All settings are environment variables. Empty or whitespace-only values fall
back to the default.

| Variable | Default | Meaning |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `METRICQ_SERVER` | `amqp://admin:admin@localhost:5672/` | AMQP URL of the MetricQ RabbitMQ |
| `METRICQ_TOKEN` | `metricq-wizard` | Token of the wizard's agent; live sinks use `<token>-live-<id>` |
| `COUCHDB_URL` | `http://admin:admin@localhost:5984` | CouchDB of the manager, with credentials |
| `RABBITMQ_API_URL` | `http://admin:admin@localhost:15672/api` | RabbitMQ management API including `/api`, with credentials |
| `RABBITMQ_DATA_VHOST` | `/` | vhost of the `metricq.data` exchange |
| `WEB_DIR` | empty | Serve `web/` from this directory instead of the embedded copy (development) |
| `WIZARD_DATA_DIR` | empty (`/data` in the container image) | Directory of the wizard's SQLite file `wizard.db` with the open [issues](../architecture/data-model.md#issues), the [discovery answers](../architecture/data-model.md#discovery) and the [changes waiting for review](../architecture/data-model.md#pending-changes); created if missing. Empty keeps them in memory until the next restart |
| `WIZARD_HTPASSWD` | empty | htpasswd file with bcrypt hashes; enables basic auth ([Security](security.md)) |
| `WIZARD_USERS` | empty | `user:bcrypt-hash,…`; enables basic auth, in addition to `WIZARD_HTPASSWD` |
| `WIZARD_WEBVIEW_URL` | empty | Base URL of MetricQ WebView; enables *Open in WebView* (`<url>#.now-1h*now*<metric>*…`) |
| `WIZARD_CODEX_URL` | empty | Base URL of metricq-codex; enables *Open in codex* (`<url>?state=<base64 view>`) |
| `WIZARD_COMBINATOR_STATE` | empty | `token=http://host:port,…`: observation addresses of metricq-gombinator instances for [worker status](../usage/metric-workshop.md#worker-status) |
| `WIZARD_REQUIRED_FIELDS` | empty | Comma-separated taxonomy fields every metric should have, e.g. `site,room`; marked on the [Metadata](../usage/metadata.md) page and reported by the health scan |
| `WIZARD_HEALTH_INTERVAL` | `15m` | Interval of the background [health scan](../usage/cluster-health.md) (Go duration); `0` disables it. On large installations use hours, see [Load of the health scan](deployment.md#load-of-the-health-scan) |
| `WIZARD_RATE_CHECK_PER_SCAN` | `500` | How many stored metrics a full health scan checks for a sampling rate that differs from the metadata. The scan continues round-robin where the previous one stopped, so every metric is measured eventually (50,000 metrics at 500 per scan: all after 100 scans). `0` disables the check in the scan; the metric page and *Check this metric now* always measure |
| `WIZARD_BACKLOG_THRESHOLD` | `10000` | Ready messages in a client's data queues from which a `backlog` issue is reported |
| `WIZARD_USER_HEADER` | empty | Request header with the user name set by an authenticating proxy (OAuth2 proxy, [Shibboleth](security.md#shibboleth-saml-in-apache)), used when the wizard does not authenticate itself; the wizard trusts it, so it must be reachable only through the proxy |

Fixed values (not configurable yet): CouchDB and RPC request timeout 20 s, HTTP
read timeout 15 s, write timeout 60 s, idle timeout 60 s.

## Required permissions

| System | Needs |
| --- | --- |
| RabbitMQ (AMQP) | the permissions of a regular MetricQ client: RPCs to `metricq.management`, publish to `metricq.broadcast` and the default exchange, declare its own queues, bind sink queues to `metricq.data` |
| RabbitMQ management API | read bindings of `metricq.data` and queues in `RABBITMQ_DATA_VHOST` (the `monitoring` tag is sufficient) |
| CouchDB | read and write `config`, `metadata`, `config_backup` and `wizard_changes`; create `config_backup`, `wizard_changes` and its design document once |
| File system | read and write `WIZARD_DATA_DIR` |

At startup the wizard creates `wizard_changes` (change records) with its
design document `changes` and `config_backup` (configuration backups, shared
with the legacy wizard) if they are missing, and exits if it cannot: changes
are not applied without a record and a backup. It also exits if it cannot open or create `WIZARD_DATA_DIR/wizard.db`.

The Metric Library needs a `metricq-manager` that answers `get_metrics` with
`infix` and without `historic`, and `metrics.resolve`/`.search`/`.suggest`
with `states`, `archived`, `hidden`, `names`, `database`, `missing` and
`total`, and `metrics.coverage` for the Metadata page; with an older manager it finds historic metrics
only ([Metric Library](../usage/metric-library.md#finding-metrics)).

## Development frontend

```bash
WEB_DIR=./web go run .
```

Files from `WEB_DIR` are served with `Cache-Control: no-store`, and templates
are parsed from it at startup. Changes to static files take effect on reload;
changes to templates or Go code need a restart.

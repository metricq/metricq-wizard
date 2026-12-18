# Deployment

The wizard is a single static binary that serves its own frontend. It needs
network access to the MetricQ RabbitMQ (AMQP and management API) and to the
manager's CouchDB, and a small writable directory for its SQLite file with the
open health issues and the discovery answers. Run one wizard instance per directory.

## Container

CI publishes the image to `ghcr.io/metricq/metricq-wizard` once the unit and
browser tests pass ([Continuous integration](../development/testing.md#continuous-integration)):

| Tag | Built from |
| --- | --- |
| `latest`, `main` | the newest commit on `main` |
| `1.2.3`, `1.2` | the version tag `v1.2.3` |
| `sha-<commit>` | every published build, to pin a deployment |

An image is only rebuilt by a new commit or tag. Fixes in a Go patch release
reach `main` as a pull request of the weekly Go update
([Vulnerabilities and updates](../development/testing.md#vulnerabilities-and-updates)); after merging it, pull
`latest` again.

The repository is private, so the package is too: pulling needs
`docker login ghcr.io` with a token that has `read:packages`.

To build it yourself, in the repository:

```bash
docker build -t metricq-wizard .
```

```bash
docker run --rm -p 8080:8080 \
  -v metricq-wizard-data:/data \
  -e METRICQ_SERVER=amqp://wizard:secret@rabbitmq:5672/ \
  -e COUCHDB_URL=http://wizard:secret@couchdb:5984 \
  -e RABBITMQ_API_URL=http://wizard:secret@rabbitmq:15672/api \
  metricq-wizard
```

The image is `FROM scratch` and contains only the binary; it listens on port
8080 and runs as root inside the container unless you pass `--user` (then the
volume must be writable for that user). It sets `WIZARD_DATA_DIR=/data` and
declares `/data` as a volume for `wizard.db`. The file holds only the open
issues, the discovery answers and the changes waiting for review, and needs no
backup: without it, the next health scan and discovery recreate them; only the
time since when issues exist, clients that no longer answer and open reviews
are lost.

## Binary

```bash
go build -trimpath -o metricq-wizard .
METRICQ_SERVER=… COUCHDB_URL=… RABBITMQ_API_URL=… WIZARD_DATA_DIR=/var/lib/metricq-wizard ./metricq-wizard
```

All settings are environment variables ([Configuration](configuration.md)).
The process logs to standard error and exits if it cannot connect to RabbitMQ,
prepare its change log in CouchDB or open its SQLite file at startup. Otherwise CouchDB and the
management API are contacted per request; if they are unreachable the affected
pages show an error.

## Health check

`GET /api/health` checks MetricQ, CouchDB and the RabbitMQ management API and
answers 200 or 503 with the result of each check
([JSON API](../reference/json-api.md#health)). It needs no authentication.

## Load of the health scan

Unlike the legacy wizard, which scans only on request, the wizard runs its
[health scan](../usage/cluster-health.md) in the background every
`WIZARD_HEALTH_INTERVAL` (default 15 minutes). Each scan

- broadcasts `discover` to all clients,
- reads every document of `metadata`,
- reads all bindings of `metricq.data` from the RabbitMQ management API
  (hundreds of thousands with many metrics),
- sends one last-value history request per historic metric to the databases
  (8 at a time), plus up to `WIZARD_RATE_CHECK_PER_SCAN` aggregate requests
  for the rate check and one for each metric that looks stale.

With hundreds of thousands of historic metrics a scan can take longer than 15
minutes, and the databases then answer history requests almost all the time.
On a large production installation start with `WIZARD_HEALTH_INTERVAL=6h` (or
`0` and *Scan now* by hand), watch
`metricq_wizard_health_scan_duration_seconds` ([Monitoring](monitoring.md))
and shorten the interval only if the load is acceptable. Discovery alone runs
at startup and on *Refresh discovery* regardless of the interval.

## Replacing the legacy wizard

The new wizard uses the same CouchDB databases and document formats as the
legacy backend for the shared data (`config`, `metadata`, `config_backup`), so
both can run side by side during a migration. Give them different tokens (the
legacy default is `metricq-wizard-backend`, the new one `metricq-wizard`);
with the same token they would take each other's RPC answers. Changes made
with the legacy wizard are not recorded in `wizard_changes`, so edit
configurations with one wizard only. Runtime state is separate: the legacy
wizard keeps health issues and discovery answers in the CouchDB databases
`issues` and `clients`, the new one in its SQLite file, so neither overwrites
the other's. Differences:

- one container instead of backend plus frontend; no `api_url` or
  `metricq_websocket_url` build arguments,
- live data comes from the wizard itself, `metricq-sink-websocket` is not
  needed for it,
- the legacy `metric_scanner_ignore_patterns` and `auth_key` settings have no
  equivalent; instead of `dry_run`, every change is reviewed before it is
  applied, and the JSON API accepts `?dry_run=1`.

Enable basic auth in the wizard or in a reverse proxy; see
[Security](security.md).

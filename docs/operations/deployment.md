# Deployment

The wizard is a single static binary that serves its own frontend. It needs
network access to the MetricQ RabbitMQ (AMQP and management API) and to the
manager's CouchDB, and a small writable directory for its SQLite file with the
open health issues. Run one wizard instance per directory.

## Container

The `Dockerfile` builds from the parent directory, because `go.mod` replaces
`github.com/metricq/metricq-go` with the sibling checkout `../metricq-go`:

```bash
cd ..   # directory containing metricq-wizard/ and metricq-go/
docker build -f metricq-wizard/Dockerfile -t metricq-wizard .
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
issues and needs no backup: without it, the next health scan recreates them
and only the time since when they exist is lost.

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

## Replacing the legacy wizard

The new wizard uses the same CouchDB databases and document formats as the
legacy backend (`config`, `clients`, `metadata`, `config_backup`), so both can
run side by side during a migration. Give them different tokens (the legacy
default is `metricq-wizard-backend`, the new one `metricq-wizard`). Changes
made with the legacy wizard are not recorded in `wizard_changes`, so edit
configurations with one wizard only. The health issues are separate: the
legacy wizard keeps them in the CouchDB database `issues`, the new one in its
SQLite file. Differences:

- one container instead of backend plus frontend; no `api_url` or
  `metricq_websocket_url` build arguments,
- live data comes from the wizard itself, `metricq-sink-websocket` is not
  needed for it,
- the legacy `metric_scanner_ignore_patterns` and `auth_key` settings have no
  equivalent; instead of `dry_run`, every change is reviewed before it is
  applied, and the JSON API accepts `?dry_run=1`.

Enable basic auth in the wizard or in a reverse proxy; see
[Security](security.md).

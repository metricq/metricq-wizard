# Components

The wizard is one process with three external dependencies: the MetricQ
RabbitMQ (AMQP), the CouchDB used by the MetricQ manager, and the RabbitMQ
management HTTP API. Its own runtime data (health issues and discovery
answers) is kept in a local SQLite file `wizard.db` in `WIZARD_DATA_DIR`
([Data model](data-model.md)).

```mermaid
flowchart TB
  subgraph wizard[metricq-wizard]
    ui[UI handler<br/>Go templates + HTMX]
    api[JSON API<br/>/api/...]
    svc[service]
    jobs[background jobs]
    live[live WebSocket]
  end
  ui --> svc
  api --> svc
  ui --> jobs --> svc
  svc -->|metricq.Agent: get_metrics, discover, config RPC| amqp[(RabbitMQ AMQP)]
  svc -->|metricq.HistoryClient: last value, aggregate| amqp
  live -->|metricq.Sink per connection| amqp
  svc -->|HTTP| couch[(CouchDB)]
  svc -->|issues, discovery answers| sqlite[(wizard.db)]
  svc -->|HTTP: bindings of metricq.data| mgmt[RabbitMQ management API]
```

## MetricQ connections

At startup the wizard connects one **agent** with the token `METRICQ_TOKEN`
(default `metricq-wizard`). It is used for

- `get_metrics` on the `metricq.management` exchange (all metric listings),
- `discover` broadcasts on `metricq.broadcast`,
- `config` RPCs to `<token>-rpc` on the default exchange (reconfigure),
- source-specific RPCs (BACnet discovery) to `<token>-rpc`.

A **history client** on the same agent serves the history phase of the
[health scan](../usage/cluster-health.md). If it cannot be created, the wizard
runs without history checks.

Each open live chart creates its own short-lived **sink**
(`<METRICQ_TOKEN>-live-<id>`) that subscribes to exactly one metric and is
closed with the WebSocket.

## CouchDB

The wizard talks to CouchDB directly over HTTP, with the credentials in
`COUCHDB_URL`. It reads and writes the databases described in the
[data model](data-model.md). Requests read only what they need (ids, a
token prefix, selected fields, or pages of 2,000 documents for the health
scan); only small databases are read in full, without design documents
([Code structure](../development/code-structure.md#conventions)).

## RabbitMQ management API

Consumers of metrics are not known to the manager's metadata. The wizard
derives them from the bindings of the `metricq.data` exchange in
`RABBITMQ_DATA_VHOST`, read from
`<RABBITMQ_API_URL>/exchanges/<vhost>/metricq.data/bindings/source`. A
binding's destination queue `<token>[-<suffix>]-data` is mapped to the longest
known client token (from `config` and the wizard's discovery answers).

The topology page also reads the measured message rates, averaged over the
last minute (`msg_rates_age=60`), from `/connections`, `/channels` and
`/queues/<vhost>` (`measured.go`). A client *publishes* what the channels of
its data connection publish — found by the connection name
`data connection <token>` (any case) or `transformer output <token>` — and
*receives* what is published into its data queues, mapped like the bindings.
RabbitMQ counts per channel and queue, not per binding, so there is no
measured rate per edge.

## Web layer

`/` and all page routes are served by the UI handler, which renders templates
from `web/templates`. A request with `HX-Request: true` gets only the page
fragment; any other request gets the fragment wrapped in the `base` layout, so
every URL can be opened directly. Navigation uses `hx-get` with
`hx-push-url`. Static assets (`app.css`, `theme.css`, `vendor/…`, `live.js`,
`combinator.js`, `topology.js`, …) are served from the embedded `web/`
directory, or from `WEB_DIR` during development (`static.go`). Templates
reference them through `{{asset "/app.css"}}`, which appends a hash of the
file's content (`/app.css?v=3f2a…`). A request with the current hash is
cached for a year (`Cache-Control: private, max-age=31536000, immutable`);
a new release changes the hash and so the URL. Requests without it are
revalidated (`no-cache` with an ETag, 304 when unchanged). With `WEB_DIR`
every file is read again on each request and sent with `no-store`.

Because navigation only swaps page fragments, a browser tab opened before an
update keeps the old scripts while it receives HTML of the new version, and
the two need not fit together. Every answer therefore carries the
`X-Wizard-Build` header, a hash over all files in `web/` including the
templates, and every page has the build it was loaded with in
`<meta name="wizard-build">`. When they differ (`ui.js`), a page change
becomes a full page load of the requested URL. Any other answer, such as a
review dialog, is not swapped in; a banner says that the wizard was updated
and offers *Reload*.

Every write is planned, reviewed and applied as a
[change](../usage/changes.md) (`changes.go`, `operations.go`). Long-running
actions (client discovery, health scan) return `202 Accepted` with
a placeholder that polls `/jobs/<id>`; see [Background jobs](jobs.md).

The JSON API under `/api/` exposes the same operations for scripts and uses
the same plans ([JSON API](../reference/json-api.md)). All routes except
`/api/health` and `/prometheus` pass the [authentication](../operations/security.md), which
determines the user recorded with each change.

# metricq-wizard

`metricq-wizard` is the management web interface for a
[MetricQ](https://github.com/metricq/metricq) installation. It shows which
metrics exist, who produces and who consumes them, which database stores them,
and lets operators change client configurations, persist metrics, define
combined metrics and review cluster health — without editing CouchDB documents
by hand.

It replaces the legacy wizard (`metricq-wizard-backend`, Python
and aiohttp, plus `metricq-wizard-frontend`, Nuxt/Vue) as a single Go binary.
It is not a 1:1 port: the [vision](concept/vision.md) describes what it is
meant to become. The pages are rendered on the server with Go templates and made interactive
with [HTMX](https://htmx.org); there is no Node.js build step.

```mermaid
flowchart LR
  browser[Browser] -->|HTML over HTTP, HTMX| wizard[metricq-wizard]
  browser -->|WebSocket /api/live| wizard
  wizard -->|management RPCs, broadcast discover, client config RPC| rmq[(RabbitMQ)]
  wizard -->|config, metadata, config_backup, wizard_changes| couch[(CouchDB)]
  wizard -->|open health issues, discovery answers| sqlite[(SQLite file)]
  wizard -->|bindings of metricq.data| api[RabbitMQ management API]
  rmq --> manager[metricq-manager]
  rmq --> clients[sources, sinks, transformers, databases]
```

Properties that shape its use:

- **One place for typical configuration tasks.** Finding a metric, persisting
  it in a database, archiving it, adding a combined metric or editing a client
  configuration each take a few clicks; see [Typical tasks](usage/tasks.md).
- **Every change is reviewed, recorded and reversible.** Each change is shown
  as a diff before it is applied, recorded with user, reason and the answers
  of the reconfigured clients, and can be rolled back
  ([Changes and rollback](usage/changes.md)).
- **One workbench per source.** Each source shows its devices, hosts, paths or
  channels with their settings and the metrics they offer. Built-in plugins
  for HTTP, BACnet and LMG (successors of the legacy wizard's Python plugins)
  and for SNMP, Modbus and IPMI know these formats; every other source is edited
  generically
  ([Sources](usage/sources.md)).
- **Guarded lifecycle operations.** Persisted (historic) metrics cannot be
  deleted or turned into live-only metrics
  ([Metric lifecycle](architecture/metric-lifecycle.md)).
- **No separate frontend deployment.** Templates, HTMX and scripts are
  embedded in the binary; the container image is built `FROM scratch`.

## Where to start

| You want to | Read |
| --- | --- |
| Get a task done | [Typical tasks](usage/tasks.md) |
| Understand a page | [Metric Library](usage/metric-library.md), [Metric Workshop](usage/metric-workshop.md), [Clients](usage/clients.md), [Sources](usage/sources.md), [Cluster Health](usage/cluster-health.md) |
| Run it | [Deployment](operations/deployment.md), [Configuration](operations/configuration.md), [Security](operations/security.md) |
| Understand what it reads and writes | [Components](architecture/overview.md), [Data model](architecture/data-model.md) |
| Script against it | [JSON API](reference/json-api.md) |
| Change the code | [Code structure](development/code-structure.md), [Testing](development/testing.md) |
| Know where it is heading | [Vision](concept/vision.md), [Open work](roadmap/open-work.md) |
| Compare with the legacy wizard | [Comparison](roadmap/legacy-comparison.md) |

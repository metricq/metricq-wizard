# Code structure

The wizard is a single Go `main` package plus the embedded `web/` directory.

```
main.go              startup, routing of /api/* and static assets
config.go            environment configuration
service.go           MetricQ agent, manager RPCs, discovery, RabbitMQ bindings, consumer mapping
couch.go             minimal CouchDB client (list, get, put, delete)
handlers.go          JSON API: metrics, clients, backups, live WebSocket
admin_handlers.go    JSON API: sources, issues
expression.go        combinator expression validation, evaluation and construction
combinator.go        gombinator worker state, combinator health checks, codex links
workshop.go          JSON API: databases, combinators; interval validation
lifecycle.go         metric-to-database lookup, lifecycle API handler
changes.go           changes: plans, diff, pending plans, apply and record, rollback, wizard_changes
operations.go        plans for every write operation (lifecycle, configurations, items, source helpers, databases, combinators)
api_changes.go       JSON API: applying plans, dry runs, /api/changes
ui_changes.go        UI: review dialog, apply, change list and pages, rollback
auth.go              basic auth, user of a request
catalog.go           Metric Library catalog: metrics.resolve/search/suggest, facets, paging
health.go            health scan (metadata, history, clients), issue store, scheduler, issue filters, /prometheus
rules.go             rules: model, patterns with captures, storage
inbox.go             Inbox proposals from rules and clean-up checks, planning their application
ui_inbox.go          UI: Inbox, rule list and form, rule test
taxonomy.go          metadata quality: coverage, similar values, historical attribution; rejects direct field writes
ui_taxonomy.go       UI: metadata quality and legacy assignment explanation
source_definition.go HTTP metric-to-source mapping, config edit plan and declaration checks
jobs.go              in-memory background jobs
websocket.go         minimal RFC 6455 server (text, ping/pong, close)
http.go              JSON helpers, static file handler, headers
ui.go                HTML UI: router, page handlers, source helpers, health scan, dependency wheel
web/templates/*.html Go templates, one file per page plus fragments
web/*.js             live chart, expression editor, topology filter; ui.js: error toasts and the metric selection
web/htmx.min.js      vendored HTMX 2.0.9 (licence in web/HTMX-LICENSE)
tests/               Node regression tests for the expression editor
docs/                this documentation (MkDocs, published by GitHub Pages)
```

The MetricQ client is [`metricq-go`](https://github.com/metricq/metricq-go),
used through `replace … => ../metricq-go` in `go.mod`; the sibling checkout
must exist to build.

## Request flow

`main.go` registers the JSON API handlers on `/api/…`, the static assets by
exact path, and the `ui` handler for everything else. `ui.ServeHTTP` is a
single `switch` over path and method. Page handlers collect data through
`service` and call `ui.render`, which executes a named template and wraps it
in `base` unless the request comes from HTMX.

Every write is a plan (`operations.go`) that the UI shows for review
(`ui.preview`) and the JSON API applies directly (`service.apiChange`);
`service.applyChange` writes the record, backups and documents and
reconfigures. New write operations add a `plan…` function and must not write to
CouchDB themselves.

## Conventions

- Writes go through `service.applyChange`; plans are built with
  `service.planEdit`/`planConfigEdit`, which work on copies of the current
  documents and keep their revision for the check before applying.
- CouchDB paths encode each document ID once, including IDs with reserved URL characters.
- Arbitrary JSON values use `json.Number` to preserve integer precision.
- `stripCouch` removes `_id`, `_rev` and `x-metricq-id` before showing or
  comparing documents.
- Edits that the user prepared on a loaded page carry `config_hash`
  (`configEntryHash`) to detect concurrent changes.
- Slow operations that are not changes use `startJob`/`startResultJob` and
  `jobAccepted`.
- Frontend code has no build step; scripts are plain ES5/ES2015 and must pass
  `node --check`.

`web/workspace.css` styles the navigation, catalog workspace, inspector, tabs
and inline change feedback. `web/workspace.js` handles those interactions,
keyboard focus, unsaved-edit protection for marked forms and session context.
Both are served as static assets alongside the existing UI scripts.

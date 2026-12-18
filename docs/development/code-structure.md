# Code structure

The wizard is a single Go `main` package plus the embedded `web/` directory.

```
main.go              startup; newHandler: routing of /api/*, static assets, UI, auth (also used by browser_test.go)
config.go            environment configuration
service.go           MetricQ agent, manager RPCs, discovery, RabbitMQ bindings, consumer mapping
couch.go             minimal CouchDB client (ids, revs, listPrefix, listFields, each, list, get, getRaw, put, delete)
handlers.go          JSON API: metrics, clients, backups, live WebSocket
admin_handlers.go    JSON API: sources, issues
expression.go        combinator expression validation, evaluation and construction
plugins.go           source plugin interface, form fields, generic plugin
plugin_http.go       source-http plugin (hosts, paths, discovery)
plugin_http_readers.go  the source's parse plugins json, openbmc, sidecooler
plugin_bacnet.go     source-bacnet plugin (devices, object groups, RPC discovery)
plugin_lmgd.go       source-lmgd plugin (channels, measurement modes)
plugin_snmp.go       source-snmp plugin (hosts and object collections as items)
plugin_ipmi.go       source-ipmi plugin (host groups, sensors, source-side plugin checks)
plugin_nsca.go       sink-nsca plugin (checks as items, ranges, durations, overrides)
issue_db.go          SQLite file (or memory): open health issues, discovery answers and round, pending changes
hostlist.go          host list expansion (node[01-10]) as the HTTP, IPMI and Modbus sources do it
http_fetch.go        HTTP discovery with the source's logins (basic, cookie, Redfish)
plugin_modbus.go     source-modbus plugin (hosts, query groups, registers)
ui_sources.go        UI: source workbench (items, settings, metrics) driven by the plugins
ui_nav.go            UI: start page (counts, attention, latest changes), sidebar links and badges
ui_search.go         UI: search dialog findings (clients and metrics, grouped by kind)
ui_selection.go      UI: selection review page (selected metrics with source, rate, history, database)
database_view.go     readable view of a db-* configuration (settings, stored metrics, intervals)
combined_view.go     Combined page: combinator sections, paged combined metrics with worker state
source_locate.go     ranks source configuration entries by name parts shared with a metric (exact for SNMP, IPMI, BACnet)
jsonorder.go         key order of stored JSON objects: read in order, write without reordering
rate.go              declared and measured sampling rate, rate text
measured.go          measured message rates per client from the RabbitMQ API (topology nodes)
issue_explain.go     plain-text explanation of every health issue type
trace.go             metric dependency trace (graph from combinator configs, bindings, issues)
combinator.go        gombinator worker state, combinator health checks, codex links
workshop.go          JSON API: databases, combinators; interval validation
lifecycle.go         metric-to-database lookup, lifecycle API handler
changes.go           changes: plans, diff, pending plans, apply and record, rollback, wizard_changes
operations.go        plans for write operations (lifecycle, configurations, databases, combinators)
api_changes.go       JSON API: applying plans, dry runs, /api/changes
ui_changes.go        UI: review dialog, apply, change list and pages, rollback
auth.go              basic auth, user of a request
catalog.go           Metric Library catalog: metrics.resolve/search/suggest, facets, paging
health.go            health scan (metadata, history, clients), issue cache, scheduler, issue filters, /prometheus
taxonomy.go          metadata quality: coverage, values, similar values
ui_taxonomy.go       UI: metadata quality pages, Combine dialog
source_definition.go HTTP metric-to-source mapping, config edit plan and declaration checks
jobs.go              in-memory background jobs
websocket.go         minimal RFC 6455 server (text, ping/pong, close)
http.go              JSON helpers, headers
static.go            static assets with content-hash URLs and caching headers
ui.go                HTML UI: router, page handlers, health scan, topology edges and nodes
web/templates/*.html Go templates, one file per page plus fragments
web/*.js             live chart (uPlot), expression editor, topology graph (layered layout, pan/zoom, no library); ui.js: error toasts, the metric selection and the search dialog; workbench.js: list and table filters
web/theme.css        MetricQ theme on top of Bootstrap (variables, sidebar shell, dialog)
web/app.css          page structure and components
web/design.css       visual rules, loaded last (type, colour, surfaces, status dots)
web/vendor/          vendored Bootstrap, HTMX, idiomorph and uPlot with licences, VERSIONS and SHA256SUMS
scripts/             update-vendor.sh: download the VERSIONS, --verify, --record, --latest
tests/               Node regression tests for the expression editor and workspace.js (DOM stubs)
docs/                this documentation (MkDocs, published by GitHub Pages)
```

The MetricQ client is [`metricq-go`](https://github.com/metricq/metricq-go),
an ordinary module dependency pinned in `go.mod` (a pseudo-version of a
commit on its `master`). To update it:
`go get github.com/metricq/metricq-go@master && go mod tidy`. To develop
against a local checkout without committing that, use a `go.work`
(`go work init . ../metricq-go`), which is not checked in.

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
- Production has hundreds of thousands of metrics, hundreds of clients and
  configurations of several MB. A request reads what its page shows, not
  whole databases: `couch.ids` (ids, optionally by prefix), `couch.listPrefix`
  (e.g. only `db-*` or `transformer-*` configurations), `couch.listFields`
  (selected fields, e.g. `type`, via `_find`); background work over a whole
  large database (the health scan over `metadata`) uses `couch.each` (pages
  of 2,000, keep only what is needed); `couch.list` (every document in full)
  only for small databases. Lists on pages are
  paged or folded.
- Shared in-memory copies, each with its rule for staying current:
  `service.openIssues` (issues; dropped after scans, re-checks and dismiss,
  the only writers), `service.rabbitBindings` (bindings of the data exchange,
  30 s), `service.databaseConfigs` (the `db-*` configurations and the index
  metric → database; reloads only documents whose revision changed, checked
  with one `_all_docs` request per call). Their documents are shared: callers
  must not modify them.

## Frontend

The UI is server-rendered HTML enhanced by HTMX, styled with Bootstrap 5.3 and
the MetricQ theme (`web/theme.css`). There is no Node.js or npm step: Bootstrap,
HTMX, the idiomorph extension and uPlot are vendored under `web/vendor/` and updated
with `scripts/update-vendor.sh`: the versions are pinned in
`web/vendor/VERSIONS`, `--verify` checks `web/vendor/SHA256SUMS`, and
`--latest` pins the newest release within each major version (it uses
`npm view`; a weekly workflow opens a pull request with it, see
[Testing](testing.md#continuous-integration)). Major versions are changed by
hand in `VERSIONS`, followed by `--record`. `base.html` loads Bootstrap CSS first, then `theme.css` (variables and
components Bootstrap compiles into literals) and `app.css` (page structure,
panels, dialogs, topology and the few components Bootstrap does not provide).
Class names that collide with Bootstrap were renamed (`.row` → `.fields`, `.lead` → `.subtitle`,
`.card` → `.tile`).

New markup uses Bootstrap components and utilities; the theme overrides
Bootstrap variables and the few components whose colours are compiled into
literals. Dialogs are native `<dialog class="dlg">` elements served into
`#modal`; `workspace.js` opens them with `showModal()` (focus trap, inert
background and Escape come from the browser, Escape is blocked while a change
is being applied). Toasts use Bootstrap's toast component. The catalog and client searches swap
their results with idiomorph (`hx-swap="morph:outerHTML"`), which keeps focus
and scroll position; the live chart of a metric is a uPlot chart fed by the
`/api/live` WebSocket (last 300 points).

`web/design.css` is loaded last and sets the visual rules; follow them in new
markup:

- Hierarchy through type and space, not through boxes: one white surface per
  block of content on a light grey page, hairline borders, no shadows, no
  decorative colour stripes. Facts of one object (overview counts, metric
  tiles) form one strip with dividers.
- Colour means state. Status is a small dot plus a word (every `.badge` is
  rendered that way: success green, warning amber, danger red, info blue,
  others grey); the accent blue is for links and the primary action.
- One primary button per area; header actions are secondary; removing is a
  red text link that opens the review.
- Sentence case; no tracked uppercase labels. Tabular figures for numbers.
- Spacing scale 4, 8, 12, 16, 24, 32, 48 px. Content inside a surface keeps
  its padding (tables 8–10 px × 12 px, lists and panel text 12 × 16 px); no
  text touches the edge of its surface.
- Type scale in px: 12 small print (`small`, `.small`, `code`, badges,
  table heads), 13 secondary text, 14 body text and buttons, 15 section
  titles, 18 dialog titles, 22 page titles, 28 overview figures. Bold is 600.
  `design.css` sets `small` and `code` to absolute sizes, because
  Bootstrap's relative `.875em` gave 11.4–12.25 px depending on the parent.
- Icons are for finding things again, not decoration. The sidebar has one
  line icon per entry, always with its label (Problems: alert circle,
  Metrics: line chart, Sources: broadcast, Combined: Σ, All clients:
  servers, Topology: connected nodes, Metadata quality: tag). Buttons use
  only the fixed set of `icon` in `ui.go` — `plus` (create, add), `trash`
  (delete, remove), `refresh` (reload, rescan, retry) before the text, and
  `external` after the text of links that leave the wizard. Domain actions
  (Trace, Reconfigure, Store, Combine, Review…) stay text only.
- Pages do not jump: every page head is title, one line of `.page-meta` and
  its actions on the right (further actions go there too, e.g. as a
  `details.action-menu` with a dropdown form, never as an extra line), and
  `html` reserves the scrollbar's room (`scrollbar-gutter: stable`), so the
  centred content does not shift between short and long pages.
- List pages filter with the same bar (`form.filter-form` > `.filter-bar`:
  `.filter-search`, `.state-tabs` of `.btn-check` radios with `.sev-count`,
  then `details.filter-more` as the bar's last item, which takes its own line
  only when opened), no labels above the fields and no submit
  button. It is a GET form that morphs `#content` (`hx-swap="morph:innerHTML"`,
  so the search field keeps its focus) and pushes the URL; empty filters are
  left out of it (`ui.js`). A form that refreshes parts itself instead sets
  `data-url-state`. The result count and the active filters that are not in
  the bar (`.filter-chip` with ×) form the `.results-head` below.

One scrollbar only: nothing inside a page scrolls vertically. Lists and
tables grow with the page (long ones are paged on the server instead of
being put into a scroll box), side panels are not sticky with their own
scrolling (the one exception is the metric inspector beside the metric
list, which stays in view while the list scrolls), and text areas grow
with their content (`field-sizing: content`,
with a fallback in `workbench.js`). Only very wide tables may scroll
horizontally (`.table-scroll`), and an open dialog scrolls instead of the
page behind it.

Contrast rules: text reaches at least 4.5:1 against its background and is not
smaller than 12 px; `theme.css` therefore darkens Bootstrap's secondary text,
borders, outline buttons and light badges. Check new pages by scanning the
computed colours of all text nodes in the browser pane.

`web/workspace.js` handles navigation state, tabs, keyboard focus, unsaved-edit
protection for marked forms and session context.

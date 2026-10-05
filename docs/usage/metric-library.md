# Metric Library

The Metric Library (`/metrics`) answers "what is this metric and where does it
come from?". It lists metrics from the MetricQ manager and offers lifecycle
actions for one or many metrics at once.

## Finding metrics

The Library is a catalog of all metrics. Every combination of search and
filters has its own URL (`/metrics?q=…&mode=…&state=…&archived=…&hidden=…&database=…&issue=…&f.<field>=…&offset=…`),
so a view can be bookmarked or shared.

| Control | Effect |
| --- | --- |
| **Search in: Metric name** | The term must match the beginning of a dot-separated name component: `cpu` and `cpu.us` find `localhost.cpu.usage`, `pu` does not (it finds `….publish_in.rate`). Case-sensitive. |
| **Search in: Description and text fields** | All words must occur, in any order and ignoring case, in `description`, `display_name`, `location_code` or `asset_id` (manager RPC `metrics.search`). |
| **state** | *all* (default), *historic*, *not historic*, *live-only* or *undecided* ([Metric lifecycle](../architecture/metric-lifecycle.md)) |
| **archived**, **hidden** | metrics with or without the flag |
| **taxonomy facets** | one selection per [taxonomy field](../concept/vision.md#metadata-taxonomy) that has values (site, room, rack, …, source); *(no value)* selects metrics without the field |
| **database** | metrics listed in a `db-*` configuration |
| **issue** | metrics with an issue of a type from the last [health scan](cluster-health.md), or with *any* issue |

Each facet value shows its number of metrics; choosing a value filters
immediately. The counts of a facet take all other filters into account, but not
the search text and not the facet's own selection, so other values stay
selectable. Without a search term, the filtered metrics are listed
(`metrics.resolve`). Results are shown 100 per page, sorted by name, with the
total number of matches.

The table shows description, source, unit, rate, the taxonomy fields set on
the metric and the lifecycle chips `undecided`, `live-only`, `historic`,
`archived` and `hidden`.

!!! note "Manager version"
    The catalog needs a `metricq-manager` whose `metrics.resolve`,
    `metrics.search` and `metrics.suggest` accept `states`, `archived`,
    `hidden`, `names` and `database` and report `total`, and whose
    `get_metrics` accepts `infix` without `historic`. With an older manager the
    page says so, only historic metrics are found, the database and issue
    facets are missing, and totals are shown as lower bounds (`21+`).

A name search with a filter resolves all metrics of the filter and matches the
names in the wizard. A name search without a filter returns at most 5,000
metrics.

## Selection

Metrics are collected in a **selection** that survives navigation: tick the
checkbox of a row, the header checkbox for the whole page, *Select all … results*
for every match of the current search (at most 20,000), or *In selection* on a
metric page. The selection is stored in the browser (local storage), per
browser and user profile.

While the selection is not empty, a bar below the navigation shows its size and
these actions:

| Action | Effect |
| --- | --- |
| Archive, Unarchive, Hide, Unhide, Mark live-only, Delete | lifecycle action for all selected metrics, see below |
| Set metadata… | set or remove a taxonomy field ([Metadata](metadata.md#setting-fields)) |
| Combine… | creates a combined metric from the selection ([Workshop](metric-workshop.md#creating-from-a-selection)) |
| Store in database… | opens the [Workshop](metric-workshop.md) with the selection loaded |
| Open in WebView | opens all selected metrics in WebView (only with `WIZARD_WEBVIEW_URL`) |
| Open in codex | opens all selected metrics in metricq-codex for the last hour (only with `WIZARD_CODEX_URL`) |
| Show | lists the selection; single metrics can be removed |
| Clear | empties the selection |

The selection is kept after an action, so several actions can follow each
other.

## Lifecycle actions

| Action | Effect on the metadata document |
| --- | --- |
| Mark live-only | sets `historic: false` |
| Archive | sets `archived` to the current time (RFC 3339) unless already set |
| Unarchive | removes `archived` |
| Hide | sets `hidden: true` |
| Unhide | removes `hidden` |
| Delete | deletes the metadata document |

*Mark live-only* and *Delete* refuse metrics that are historic or configured in
any `db-*` configuration. The [review](changes.md) lists refused metrics with
their reasons and shows the metadata changes of the others; *Done* returns to
the page the action was started from. The buttons on a metric page work the
same way for that metric.

## Metric page

`/metrics/<name>` shows the lifecycle buttons, *In selection* and — if
configured — *Open in WebView* and *Open in codex*, and:

- **Details**: the full metadata document and lifecycle chips, with the
  single-metric lifecycle buttons. *Mark live-only* is offered only for
  undecided metrics, *Delete metadata* only for non-historic metrics.
- **Source**: the producing client, linked to its source page.
- **Consumers**: clients whose data queue is bound to the metric (or to `#`)
  on the `metricq.data` exchange, loaded asynchronously from the RabbitMQ
  management API. Queue names are mapped back to client tokens
  (`<token>-<suffix>-data`, longest known token wins).
- **Storage**: the first `db-*` configuration that lists the metric.
- **Live Data Points**: a chart fed through the WebSocket `/api/live`. The
  wizard subscribes a temporary sink (`<METRICQ_TOKEN>-live-<id>`) for the
  metric and forwards each finite data point as `{"time": ms, "value": v}`.
  The browser reconnects automatically.
- **Associated Issues**: issue documents from the last
  [health scan](cluster-health.md) for this metric.

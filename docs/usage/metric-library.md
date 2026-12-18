# Metric Library

The Metric Library (`/metrics`) answers "what is this metric and where does it
come from?". It lists metrics from the MetricQ manager and offers lifecycle
actions for one or many metrics at once.

## Finding metrics

The [search dialog](overview.md#search) (sidebar, `/` or `Ctrl K`) finds
metrics from every page; its last entry opens the catalog with that text.

The Library is a catalog of all metrics. Every combination of search and
filters has its own URL (`/metrics?q=…&mode=…&history=…&archived=…&hidden=…&database=…&issue=…&f.<field>=…&offset=…`),
so a view can be bookmarked or shared.

The table shows name, source, unit and lifecycle state. A red *error* or amber
*problem* marks metrics with an open error or warning from the last
[health scan](cluster-health.md); info issues (such as missing metadata) are
not marked.

| Control | Effect |
| --- | --- |
| **Search** (default: metric name) | The term must match the beginning of a dot-separated name component: `cpu` and `cpu.us` find `localhost.cpu.usage`, `pu` does not (it finds `….publish_in.rate`). Case-sensitive. |
| **in descriptions** (`mode=text`) | All words must occur, in any order and ignoring case, in `description`, `display_name`, `location_code` or `asset_id` (manager RPC `metrics.search`). |
| **History** (tabs) | *All* (default); *Undecided*: neither stored nor live-only, no `historic` field yet; *Stored*: `historic: true`, a database stores it; *Live only*: `historic: false`, deliberately not stored ([Metric lifecycle](../architecture/metric-lifecycle.md)) |
| **archived**, **hidden** | metrics with or without the flag |
| **taxonomy facets** | one value per [taxonomy field](../concept/vision.md#metadata-taxonomy) (site, room, rack, …, source); `__missing__` selects metrics without the field |
| **database** | metrics listed in a `db-*` configuration |
| **issue** | metrics with an issue of a type from the last [health scan](cluster-health.md), or with *any* issue |

Search field, *in descriptions* and the History tabs form one bar above the
results; the search applies while typing (after a short pause), the other
controls immediately. **More filters** expands the less frequent controls in
two groups — *MetricQ* (archived, hidden, source, database, issue: the
metric in MetricQ) and *Data center* (what is measured: location, power,
asset and organisation fields, in that order) — and
loads value suggestions on demand; its text fields apply with *Apply filters*
or Enter. Active filters appear next to the result count and can be removed
individually; when nothing matches, a link resets search and filters.
Suggestion counts account for the search text and the other filters, but not
their own field, so other values stay selectable; they are fetched again when
the search or a filter changes. With search text they count at most the first
5,000 matching metrics (a note says so when there are more). A manager
without the catalog arguments (see the note below) ignores the search
results; the counts then include metrics that do not match, and a note says
so. Results are
sorted by name, 100 per page, with a total count.

Clicking a metric opens details beside the results: description, history, unit,
source and rate, with *Open metric* (the [metric page](#metric-page)) and
*Trace*. In windows at least 1100 px wide the details column is always
there (empty until a metric is clicked), so the list does not move when
details open, and it stays in view while scrolling the list. In narrower
windows the details appear beside the list on demand, below 720 px above it,
and the page scrolls to them.
The editor's return link preserves the catalog query and restores the recorded
scroll position within the browser tab.

!!! note "Manager version"
    The catalog needs a `metricq-manager` whose `metrics.resolve`,
    `metrics.search` and `metrics.suggest` accept `states`, `archived`,
    `hidden`, `names` and `database` and report `total`, and whose
    `get_metrics` accepts `infix` without `historic`. With an older manager the
    page says so, only historic metrics are found, the database and issue
    facets are missing, suggestion counts ignore the search text, and totals
    are shown as lower bounds (`21+`). As of 2026-12 the published
    `ghcr.io/metricq/metricq-manager:edge` is such an older manager.

A name search looks up at most 5,000 matching names; with filters, only those
names are then checked against the filters (instead of transferring every
metric a filter like *Stored* matches). If a name matches more than 5,000
metrics, the total is a lower bound (`5000+`): make the term longer.

## Selection

Metrics are collected in a **selection** that survives navigation: tick the
checkbox of a row (or click anywhere in the row outside its links; this
works in every table with a checkbox column), the header checkbox for the whole page, *Select all …* (next to the result count)
for every match of the current search (at most 20,000), or *In selection* on a
metric page. The selection is stored in session storage for the current browser tab.

While the selection is not empty, a bar at the bottom shows its size, the
link **Review selection** and **Store** and **Combine** as primary actions. On
the metric list it also says how many selected metrics are not among the
visible results (`1 not on this page`); other pages show no such count.

**Review selection** opens `/selection`: the selected metrics as table rows
with description, source, unit, rate, history (stored, live-only, archived,
hidden, open problem) and database. Unticking a row takes the metric out of
the selection at once (the bar follows); names MetricQ does not know are
marked *not declared* and counted above the table. The actions of the bar
work on this page as everywhere. **More** contains the other actions:

| Action | Effect |
| --- | --- |
| Archive, Unarchive, Hide, Unhide, Mark live-only, Delete | lifecycle action for all selected metrics, see below |
| Combine… | creates a combined metric from the selection ([Workshop](metric-workshop.md#creating-from-a-selection)) |
| Store in database… | opens the [Workshop](metric-workshop.md) with the selection loaded |
| Open in WebView | opens all selected metrics in WebView (only with `WIZARD_WEBVIEW_URL`) |
| Open in codex | opens all selected metrics in metricq-codex for the last hour (only with `WIZARD_CODEX_URL`) |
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
their reasons and shows the metadata changes of the others; after applying, the page refreshes and shows an inline result. The buttons on a metric page work the
same way for that metric.

## Metric page

`/metrics/<name>` is organised for checking a metric, top to bottom. The
header has the name, the lifecycle chips, the producing source with its
discovery state (answering or not, linked to its workbench), *find in
configuration* and *in selection*. On the right are *Trace dependencies*
(primary) and *More*: *Edit at source*, *Check this metric now*, — if
configured — *WebView* and *codex*, and the lifecycle actions (archive, hide,
mark live-only, delete metadata).

*find in configuration* ranks the entries of the source's configuration by how
many parts of the metric name their keys and string values share (names are
derived by each source, so this is a hint, not a proof) and links to the item
in the source workbench; the best entry is shown in full, and without any
resembling entry the whole configuration. A BACnet metric is found exactly,
through the `device`, `objectType` and `objectInstance` the source declares
in its metadata: its name passes through mapping and substitutions and may
share nothing with the configuration. For a combined metric it shows the
combinator entry and links to its editor. The result appears below the
header.

Open problems of the metric come next, only when there are any: the issues
of the last [health scan](cluster-health.md), each with finding, meaning and
what to do. *More → Check this metric now* runs the checks for this metric
only ([Checking one metric](cluster-health.md#checking-one-metric)).

Then one strip of facts:

- **Last stored value** (stored metrics): the newest value from the history
  with its age, red if older than the metric's allowed age.
- **Sampling rate** (stored metrics): the declared rate in plain words, e.g.
  *100 Hz (every 10 ms)* or *every 10 s (0.1 Hz)*, taken from `rate` or
  `interval`, and the rate measured from the stored data. A green badge means
  they match, red means they differ by more than a factor of 1.3
  ([how it is measured](cluster-health.md#sampling-rate)).
- **Storage**: the first `db-*` configuration that lists the metric, linked
  to the database page.
- **Consumers**: clients whose data queue is bound to the metric (or to `#`)
  on the `metricq.data` exchange, loaded asynchronously from the RabbitMQ
  management API. Queue names are mapped back to client tokens
  (`<token>-<suffix>-data`, longest known token wins).

Below the facts:

- **Live**: the current value and a chart fed through the WebSocket
  `/api/live`. The wizard subscribes a temporary sink
  (`<METRICQ_TOKEN>-live-<id>`) for the metric and forwards each finite data
  point as `{"time": ms, "value": v}`. The browser reconnects automatically.
- **Metadata**: the declared metadata as a table; internal fields (`_id`,
  `_rev`) are folded. *Mark live-only* is offered only for undecided
  metrics, *Delete metadata* only for non-historic metrics.

## Trace

*Trace dependencies* (metric page and catalog inspector,
`/metrics/<name>/trace`) answers "why does this metric have no data?" by
following the dependency graph in both directions. Building the graph reads
clients, configurations and bindings and can take seconds on a large
cluster, so the page opens at once with a spinner and grey placeholder rows,
and loads the trace in their place (`?part=result`). If the trace cannot be
built, the error appears there with *Try again*. The wizard keeps the
combinator definitions and the consumers between traces and checks the
configurations' revisions each time, so a trace never shows an outdated
expression; consumers follow the bindings within 30 s.

- **This metric**: the metric itself, once: its source or combinator, its
  problems, its configuration and the clients consuming it.
- **Depends on**: for a combined metric, the inputs of its expression in the
  `transformer-*` configurations, recursively; for a plain metric a line
  saying that its values come directly from its source.
- **Used by**: combined metrics whose expressions use the metric, recursively,
  and the clients consuming each of them (RabbitMQ bindings, as in
  *Consumers*). A combinator is shown through the metrics it derives, not as a
  consumer. The error counts next to both headings count only these rows.

Each node can fold out its configuration, loaded when opened:
*combinator entry* for a combined metric (its expression, unit and
description in the `transformer-*` document, with a link to the editor), and
*source configuration* for a plain metric: the entries of the source's
document that share the most name parts with the metric (a hint, as under
*find in configuration* on the metric page) with the best one shown in full,
or the whole document when no entry resembles the name (e.g. sysinfo, whose
metrics come from a prefix).

Each node carries the problems that can explain missing data; a red dot
means at least one is an error, an amber dot a warning:

| Problem | Meaning |
| --- | --- |
| No metadata | Nobody declares the metric and no combinator produces it — typically the missing dependency |
| Configured in a transformer, but not declared | The combinator was not reconfigured or is not running |
| Source or transformer does not answer discovery | The producing client is down or silent; only a warning for a combined metric whose worker reports no error (not every combinator answers discovery) |
| Worker error, worker missing, worker waits for data of … | State of the gombinator worker (needs `WIZARD_COMBINATOR_STATE`) |
| Health issue | Issues of the last [health scan](cluster-health.md) about data: timeouts, no or stale values, clock errors, rate mismatch, workers, clients. Metadata issues (description, taxonomy, name) do not explain missing data and only show on the metric page |

Above the trees, **Likely cause** lists the errors upstream, the deepest
first (where the data stops is usually furthest from the metric); the same
error for many inputs, such as one source being down, is listed once. Without
errors upstream the page says so: old values then point to a database or the
dashboard.

For a stored metric the trace first asks the history for its last value
(5 s at most). If that value is recent for the metric's rate (the same
allowed age as the *stale* check), the verdict is *This metric delivers
data*, and errors upstream are listed as remarks without effect on it now —
a client that does not answer discovery may still send data.

Each node shows its newest stored value with its age as soon as the row
comes into view (the history is asked per visible row, not for the whole
tree); an age beyond the metric's allowed age is red. Metrics that are not
stored have no value. With more than six inputs, a node shows those with
problems and folds the others ("120 more without problems"), so a sum over
hundreds of metrics stays readable. A node already shown earlier or beyond
depth 8 / 150 nodes is not expanded again; click a node's name to trace from
there.

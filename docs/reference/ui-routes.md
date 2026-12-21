# UI routes

`/prometheus` (metrics for Prometheus, [Monitoring](../operations/monitoring.md))
and `/api/health` need no authentication; all other routes do.

Page routes return HTML. With `HX-Request: true` they return the fragment
only; otherwise the fragment is wrapped in the full layout. Write routes take
form-encoded bodies and do not write: they answer with the
[review](../usage/changes.md) of the planned change (`HX-Retarget: #modal`),
which is applied with `POST /changes/pending/<id>`. Discovery and the health
scan answer with `202 Accepted` and a job placeholder.

## Navigation

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/` | start page: [overview](../usage/overview.md) with counts, what needs attention, latest changes |
| GET | `/nav/counts` | out-of-band badge for the sidebar (open errors); polled every 15 s, after every page change and every non-GET request |
| GET | `/search/quick?q=…&scope=…` | findings of the [search dialog](../usage/overview.md#search), grouped by kind; `scope` is `metric`, `source`, `db`, `combined` or `client` |
| GET | `/combined?q=&problems=1` | [combined metrics](../usage/metric-workshop.md#combined-metrics): one filter bar, one section per transformer, each loading its table with the filter |
| GET | `/combined/<token>?q=&problems=1&offset=` | fragment: one page (50) of a transformer's combined metrics with worker state; `problems=1` only those without worker or with a worker error |

## Metric Library

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/metrics?q=&mode=&history=&archived=&hidden=&database=&issue=&f.<field>=&offset=` | Library page; `mode` is `name` (default) or `text`; `history` is `all` (default), `undecided`, `stored` or `live` (live only); `archived`, `hidden` are `yes` or `no`; `issue` is an issue type or `any`; `f.<field>=__missing__` selects metrics without the field |
| GET | `/metrics/names?…` | JSON `{"names": […], "limit": 20000}`: all results of a catalog query, for *Select all* |
| GET | `/metrics/results?…` | results fragment for the same parameters (including offset), sets `HX-Push-Url` |
| POST | `/metrics/lifecycle` | bulk action; form `metric` (repeated), `action`, optional `return` (catalog query string; default: the current page) |
| GET | `/metrics/filters?…` | lazily loaded facet suggestions for the catalog query |
| GET | `/metrics/<name>` | metric page; `panel=1` returns the catalog inspector; `back` carries a catalog URL. A metric without metadata (e.g. linked from a source configuration before the source declared it) gets a *Not declared* page with links to the metrics under its prefix (the name without its last part) and to Sources (status 404 when opened directly, 200 for htmx so it is swapped in) |
| GET, POST | `/metrics/<name>/definition` | source definition editor / review; POST fields `source`, `config_hash`, `description`, `unit`, `back` |
| POST | `/metrics/<name>/lifecycle` | single-metric action; form `action` |
| GET | `/metrics/<name>/consumers` | consumers panel |
| GET | `/metrics/<name>/trace` | dependency trace: the page with a placeholder, answered at once |
| GET | `/metrics/<name>/trace?part=result` | fragment: the trace itself (verdict, *Depends on*, *Used by*), loaded by the placeholder |
| GET | `/metrics/<name>/source-config` | fragment: entries of the source configuration that resemble the metric, the best one in full (the whole document if none resembles it), or the combinator entry of a combined metric; `?client=` names the producing client (the trace passes it, also for metrics without metadata) |
| POST | `/metrics/<name>/scan` | health checks for one metric; answers `204` with `HX-Location` back to the requesting page |
| GET | `/metrics/<name>/rate` | fragment: sampling rate measured from the stored data |
| GET | `/metrics/<name>/lastvalue` | fragment: newest stored value and its age |
| GET | `/metrics/<name>/storage` | storage panel |

`action` is one of `live-only`, `archive`, `unarchive`, `hide`, `unhide`,
`delete`.

## Metric Workshop

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/workshop?selection=1&load=&load_id=` | *Store metrics* page; `selection=1` loads the selection on open |
| POST | `/workshop/selection` | metric table for form `metric` (repeated) |
| GET | `/selection` | selection review; the page posts the selection (kept in the tab's session storage) to the next route |
| POST | `/selection/metrics` | fragment: the selected metrics (form `metric`, repeated) with source, unit, rate, history and database |
| GET | `/workshop/metrics?…` | metric table; `load` is `source`, `database` or `transformer` with `load_id` the token |
| POST | `/workshop/database` | form `database`, `metric` (repeated), `min.<m>`, `max.<m>`, `factor.<m>`, `reconfigure` |
| GET | `/workshop/combine` | dialog *Combine…* |
| POST | `/workshop/combine` | review of a new combined metric; form `transformer`, `operation` (`sum`, `avg`, `min`, `max`, `+`, `-`, `*`, `/`), `name`, `unit`, `description`, `metric` (repeated), `reconfigure` |
| GET | `/workshop/combinators/<token>/<metric>` | expression editor (`_new` for a new metric) |
| DELETE | `/workshop/combinators/<token>/<metric>` | delete; form `config_hash` |
| PUT | `/workshop/combinator` | review of saving; form `combinator`, `metric`, `expression` (JSON), `unit`, `description`, `config_hash`, `reconfigure` |

## Clients

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/clients?q=&show=&kind=` | Client Overview, filtered by token substring and kind (`source`, `db`, `transformer`, `sink`); `show` is `answering`, `silent` (configured, not answering) or `unconfigured`; the tabs count within `q` and `kind` |
| PUT | `/clients` | create empty configuration; form `token` |
| POST | `/clients/discover` | discovery job |
| GET | `/clients/dependencies` | topology graph and dependency table; `client` presets the filter, `flow=chain` shows the whole data flow |
| GET | `/clients/<token>` | client page (also for discovered clients without configuration); for sources and NSCA sinks the workbench, whose fragments and forms stay under `/sources/<token>/…` |
| DELETE | `/clients/<token>` | delete the configuration and forget the discovery answer; form `config_hash` |
| GET | `/clients/<token>/metrics` | fragment: the first 50 declared metrics (with total) and consumed metrics (with count) |
| GET | `/clients/<token>/config?form=source` | fragment: raw configuration editor, loaded when its fold opens; `form=source` saves through `/sources/<token>/config` |
| PUT | `/clients/<token>/config` | save raw configuration; form `config`, `config_hash`, `reconfigure` (preselects reconfiguring) |
| GET | `/clients/<token>/stored?q=&unbound=1&offset=` | fragment: one page (100) of a database's stored metrics; `unbound=1` only those without binding |
| POST | `/clients/<token>/settings` | review of the settings form of a database (all keys except `metrics`); form fields, `config_hash` |
| POST | `/clients/<token>/reconfigure` | reconfigure now, answer with the result (recorded) |
| GET | `/clients/<token>/backups/<id>` | backup comparison |
| POST | `/clients/<token>/backups/<id>` | restore backup |

## Sources

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/sources` | redirect to `/clients?kind=source` |
| GET | `/sources/<token>?item=<id>` | [workbench](../usage/sources.md#workbench); `item` selects an item |
| GET | `/sources/<token>/item?id=<id>` | fragment: settings of an item |
| POST | `/sources/<token>/item?id=<id>` | review of saving an item's settings; without `id` adds one (plugin form fields) |
| GET | `/sources/<token>/item/new` | fragment: form for a new item; query values prefill fields |
| POST | `/sources/<token>/item/delete?id=<id>` | review of removing an item |
| GET | `/sources/<token>/item/metrics?id=<id>` | fragment: metrics the item offers (asks the source or endpoint) |
| POST | `/sources/<token>/item/metrics?id=<id>` | review of the selection; form `metric` (repeated), editable columns as `<column>.<metric id>` |
| POST | `/sources/<token>/global` | review of the global settings; form fields, `config_hash` |
| PUT | `/sources/<token>/config` | save raw configuration; form `config`, `config_hash`, `reconfigure` |
| POST | `/sources/<token>/reconfigure` | reconfigure now, answer with the result (recorded) |
| GET | `/sources/<token>/declared` | fragment: its metrics counted by history, each linking to the filtered catalog |
| GET, POST | `/sources/<token>/backups/<id>` | inspect, restore |

## Metadata

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/metadata?history=` | coverage of the taxonomy fields |
| GET | `/metadata/fields/<field>?history=` | values and similar values of a field |

## Changes

| Method | Path | Purpose |
| --- | --- | --- |
| POST | `/changes/pending/<id>` | apply a reviewed change; form `reason`, `reconfigure_token` (repeated) |
| GET | `/changes?token=&q=&show=` | change list; `q` searches summary, reason, user and document ids, `show=problems` keeps changes that did not end ok (`panel=1`: panel for client pages) |
| GET | `/changes/<id>` | change details |
| POST | `/changes/<id>/rollback` | review of the rollback |

## Problems and jobs

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/problems?q=&severity=&type=&scope=&owner=` (also `/cluster/health`) | issues and scan status; `q` matches metric or client name and source, `scope` is `metric` or `client`, `owner` a client |
| POST | `/cluster/health/scan` | start a scan now (job) |
| DELETE | `/cluster/issues/<id>` | dismiss issue |
| GET | `/jobs/<id>` | job status fragment |

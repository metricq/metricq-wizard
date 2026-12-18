# Comparison with the legacy wizard

The legacy wizard consists of `metricq-wizard-backend` (Python, aiohttp,
aiocouch) and `metricq-wizard-frontend` (Nuxt 2, Vue, Bootstrap-Vue). This page
lists its features and their state in the new wizard.

Parity is **not** a goal: the new wizard follows its own
[vision](../concept/vision.md). This page is a checklist so that nothing useful
is lost by accident.

Legend: ✅ available · 🟡 partly / different · ❌ missing · ⛔ intentionally not
ported

## Metrics

| Legacy feature | State | Notes |
| --- | --- | --- |
| Metric list and search | ✅ | Catalog with name and text search, lifecycle and flag filters, taxonomy, database and issue facets and paging; finds all metrics (legacy: historic only), given an updated manager. No fuzzy search; no unit or rate filters. |
| Metric detail with metadata, source, consumers | ✅ | Catalog inspector plus full details; HTTP description/unit editing at the source for unambiguous single-host definitions. |
| Live chart | ✅ | Served by the wizard itself instead of `metricq-sink-websocket`. |
| Issues on the metric page | ✅ | |
| Archive (bulk) | ✅ | Plus *unarchive*, which the legacy UI did not offer. |
| Hide / unhide | ✅ | |
| Mark live-only (bulk) | ✅ | |
| Delete metadata (bulk) | ✅ | Legacy also deleted the metric's issue reports; the new wizard leaves them until the next scan. |
| *Open in WebView* (single and selection) | ✅ | Needs `WIZARD_WEBVIEW_URL`. |
| "Last metadata update" column | ❌ | |
| Combined/historic/live-only/archived icons in tables | ✅ | as chips |

## Metric Workshop

| Legacy feature | State | Notes |
| --- | --- | --- |
| Workshop as a selection collected across pages (*Load into / unload from Workshop*) | ✅ | Selection in the Metric Library, kept across pages; *Store in database…* opens the Workshop with it. |
| *Load all metrics of a client into the Workshop* | ✅ | *All metrics of a source* in Store & combine, and *Store its metrics…* on the source page. |
| Select page / all filtered / deselect | ✅ | Page, all results, remove single metrics, clear. |
| Database assignment with default intervals | ✅ | Same defaults. Legacy skipped metrics already in the database; the new wizard overwrites entries of non-historic metrics and skips historic metrics and metrics of other databases. |
| Show intervals of persisted metrics | ✅ | |
| *Add sum / min / max metric* from selection | ✅ | *Combine…* in the selection bar, also average and binary operations, with checks and a preview of the result. |
| Combined metric editor | ✅ | Tree editor; also delete. |

## Clients and sources

| Legacy feature | State | Notes |
| --- | --- | --- |
| Client list with discovery data | ✅ | |
| Discover | ✅ | |
| Dependency wheel | ✅ | Replaced by a layered topology graph: edge weight switchable between metrics and values per second, measured messages per second at each client, a click highlights a client's connections and a double click opens it, zoom, search, and a filter by client with its direct connections or the whole data flow; the table works without JavaScript. |
| Create, delete client | ✅ | |
| Raw JSON configuration editor | ✅ | |
| Reconfigure | ✅ | |
| Produced and consumed metrics | ✅ | |
| Backups list and view | ✅ | Plus side-by-side comparison and restore. |
| — | ✅ | New: change records with user, reason and reconfigure results; review before apply; rollback; basic auth. |
| Source plugins (`metricq-wizard-plugin-source-*`): config items, generated forms, metric selection | ✅ | HTTP, BACnet and LMG ported to Go behind one [workbench](../usage/sources.md#workbench), plus new plugins for SNMP (hosts and object collections), Modbus and IPMI, and one for the NSCA sink (checks, ranges, overrides); generic editor for other sources. New: nested JSON values and lists for HTTP, OpenBMC sensors and sidecooler pages, discovery with basic, cookie and Redfish login, editable unit/description, existing metric fields kept, removal of items, review and change record for every save. |
| Per-user plugin editing sessions | ⛔ | Not needed: plugins only change a copy, every save is a reviewed change. |

## Cluster health

| Legacy feature | State | Notes |
| --- | --- | --- |
| Health scan | ✅ | Issues are kept in the wizard's own SQLite file instead of the CouchDB database `issues` (legacy), with the same ids; all legacy checks including `timeout`, `errored`, `serious_clock_error` and confirmed `stale`; runs in the background. New: client checks, `first_seen`/`last_seen`, `invalid_name` active, no false `infinite` for empty aggregates. |
| Paginated, sortable issue list | 🟡 | Grouped by type with one explanation per group, severity tabs, filters and a summary by client; the first 500 matching issues, errors first. |
| Dismiss issue | ✅ | |
| `metric_scanner_ignore_patterns` | ❌ | Ignore rules existed and were removed with all rules; issues are dismissed one by one. |

## Operation

| Legacy feature | State | Notes |
| --- | --- | --- |
| `dry_run` (no reconfigure RPCs) | 🟡 | Every change is reviewed before it is applied and reconfiguring is chosen per change; the JSON API accepts `?dry_run=1`. |
| Session cookie (`auth_key`) | ⛔ | Only used for plugin sessions, never for authentication. |
| CORS for a separate frontend | ⛔ | Not needed. |

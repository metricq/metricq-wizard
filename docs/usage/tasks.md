# Typical tasks

The wizard is organised around the configuration tasks that come up in daily
MetricQ operation. This page lists them with the shortest path through the UI.
Tasks marked *not yet supported* are tracked in [Open work](../roadmap/open-work.md).

## Daily

| Task | How |
| --- | --- |
| See what needs a decision | **Operations → Proposals** |
| Persist new metrics of a kind automatically proposed | **Operations → Proposals** → *Rules* → *New rule* (store in a database) |
| Set site, room, rack, … of metrics | Configure the producing source; the wizard shows which metrics lack them (**Metadata**) |
| Clean up leftovers of removed sources and databases | **Operations → Proposals** → clean-up proposals |

## Metrics

| Task | How |
| --- | --- |
| Edit a metric description or unit | Metrics → metric → *Edit at source* (supported HTTP definitions; other types link to configuration) |
| Find a metric and see its metadata | **Metrics** → search by name or text → click the name |
| Find all metrics of a site, room, rack, … | Metric Library → choose facet values |
| Find metrics nobody has decided about | Metric Library → state *undecided* |
| Find metrics of a database or with problems | Metric Library → facets *database*, *issue* |
| See which metadata fields are missing | **Metrics → Metadata quality** → coverage → *… without value* |
| Set site, room, rack, … for many metrics | Edit the producing source definitions and redeclare |
| Clean up inconsistent spellings | **Metrics → Metadata quality** → field → *Similar values* to inspect; correct producer definitions |
| Work on many metrics at once | Metric Library → select rows or *Select all … results* → selection bar |
| Find out why a metric has no data (missing dependency) | Metric page or inspector → *Trace dependencies* |
| See which metrics and clients build on a metric (recursively) | *Trace dependencies* → *Used by* |
| Jump from a metric to the config entry of its source | Metric page → *Source* → *Find in configuration* |
| See who produces a metric | Metric page → *Source* panel |
| See who consumes a metric | Metric page → *Consumers* panel (from RabbitMQ bindings) |
| See whether and where a metric is stored | Metric page → *Storage* panel |
| Watch live values | Metric page → *Live Data Points* (WebSocket) |
| Archive or unarchive metrics | Metric page → *Archive*, or select several in the Library → *Archive* |
| Hide metrics from metric lists | Metric page or Library selection → *Hide* / *Unhide* |
| Declare metrics as live-only | Library selection → *Mark live-only* |
| Remove metadata of a vanished, non-persisted metric | Library selection → *Delete* |
| Persist metrics in a database | Select them in the Metric Library → *Store in database…* → choose database → *Save database settings* (optionally *Reconfigure afterwards*) |
| Review the intervals of a database | Workshop → *Load by database* |
| Create a sum, average, minimum, … of metrics | Select them in the Metric Library → *Combine…* |
| Create or edit a combined metric | Workshop → *Combined metrics* → *New metric* or click a metric |
| See whether combined metrics are computed | Workshop → *Combined metrics* status (with `WIZARD_COMBINATOR_STATE`) |
| Open metrics in WebView or codex | Selection bar or metric page → *Open in WebView* / *Open in codex* (needs `WIZARD_WEBVIEW_URL` / `WIZARD_CODEX_URL`) |
| Rename a metric | *not yet supported* |

## Clients and sources

| Task | How |
| --- | --- |
| Refresh which clients are running | **Clients** → *Refresh discovery* |
| Find clients that should run but do not answer | Client Overview → *configured, not answering* |
| Find running clients without configuration | Client Overview → *without configuration* |
| See versions and hosts of clients | Client Overview table, or client page → *Discovery data* |
| See data flow between clients | Clients → *Topology* |
| See what a client produces and consumes | Client page → *Produced Metrics* / *Consumed Metrics* |
| Create a configuration for a new client | Client Overview → *Create client* |
| Edit a configuration | Client page → *Configuration*, or source page → *Raw JSON* → edit → *Review changes…* |
| Apply a configuration to a running client | *Reconfigure* (or *Save & reconfigure* on sources) |
| Edit a device, path or channel of a source | **Sources** → source → pick it in the list → settings → *Review changes…* |
| Choose which metrics a device, path or channel delivers | **Sources** → source → item → *Metrics* table (asks the device or endpoint) → *Review selection…* |
| Change a BACnet object's interval | **Sources** → BACnet source → device → interval column |
| Add a device, path or channel | **Sources** → source → *+ Add* (BACnet lists advertised devices) |
| Change global settings of a source | **Sources** → source → *Global settings* |
| See what needs attention right now | **Overview** |
| Undo a change | **Changes** (or the *Changes* panel of a client) → change → *Roll back* |
| Return to an older configuration | Client or source page → *Backups* → *Inspect* → *Restore backup* |
| Delete a client | Client page → *Delete client* (a backup is kept) |
| See who changed what and why | **Changes** |

## Cluster health

| Task | How |
| --- | --- |
| Find stale, dead or broken metrics | **Operations → Health** (scanned in the background; *Scan now* for a fresh result) |
| See which clients cause the most problems | Cluster Health → *By client* |
| Stop reporting expected problems | Rules → *ignore health issues* |
| Alert on MetricQ problems | Prometheus scrapes `/prometheus` ([Monitoring](../operations/monitoring.md)) |
| Find metrics with missing metadata | same scan, issue type `missing_metadata` |
| Check whether a fix helped | Metric page → *Check this metric now*, or *Re-check* in the issue list |
| Understand what an issue means and what to do | Metric page → *Health*, or *What does this mean?* in Cluster Health |
| Dismiss an issue | Cluster Health → *Dismiss* |
| See issues of one metric | Metric page → *Associated Issues* |

# Typical tasks

The shortest path through the UI for the tasks of daily MetricQ operation,
grouped by the five sidebar entries ([Navigation](overview.md)). Tasks marked
*not yet supported* are tracked in [Open work](../roadmap/open-work.md).

## Problems

| Task | How |
| --- | --- |
| See what is broken right now | **Problems** (scanned in the background; *Scan now* for a fresh result) |
| Understand what a problem means and what to do | **Problems** → the group's explanation, or the metric page → *Health* |
| See which clients cause the most problems | **Problems** → *By client* |
| Check whether a fix helped | *Re-check* in Problems, or metric page → *More* → *Check this metric now* |
| Dismiss a problem | **Problems** → *Dismiss* (the next scan recreates it if it persists) |
| Alert on MetricQ problems | Prometheus scrapes `/prometheus` ([Monitoring](../operations/monitoring.md)) |

## Metrics

| Task | How |
| --- | --- |
| Find a metric, source, database or client | *Search* in the sidebar (`/`, `Ctrl K`), or **Metrics** |
| Find out why a metric has no data | Metric page → *Trace dependencies* (sources, combinator inputs, workers, bindings) |
| See which metrics and clients build on a metric | *Trace dependencies* → *Used by* |
| Check its last value, rate, source, consumers, storage | Metric page tiles |
| Jump to the config entry of its source | Metric page → *find in configuration* (next to the source) |
| Decide about new metrics | **Metrics** → *Undecided* → select → *Store in database…* or *More → Mark live-only* |
| Store all metrics of a source | Source page → *Store its metrics…* |
| Archive, hide or delete metadata of metrics | Metric page → *Lifecycle*, or select several → *More* |
| Edit a metric description or unit | Metric page → *More* → *Edit at source* (HTTP definitions; others: the source's workbench) |
| Open metrics in WebView or codex | Metric page or selection bar (needs `WIZARD_WEBVIEW_URL` / `WIZARD_CODEX_URL`) |
| Rename a metric | *not yet supported* |

## Sources

| Task | How |
| --- | --- |
| Edit a device, path or channel | **Sources** → source → pick it → settings → *Review changes…* |
| Choose which metrics it delivers | **Sources** → source → item → metrics table → *Review selection…* |
| Change a BACnet object's interval | **Sources** → BACnet source → device → interval column |
| Add a device, path or channel | **Sources** → source → *+ Add* (BACnet lists advertised devices) |
| Change global settings | **Sources** → source → *Global settings* |
| Apply the configuration to the running source | *Reconfigure* (offered with every save) |

## Databases

| Task | How |
| --- | --- |
| See which metrics a database stores | **Databases** → database |
| Find metrics a database does not receive | **Databases** → database → *only not subscribed* |

## Combined metrics

| Task | How |
| --- | --- |
| Create a sum, average, minimum, … of metrics | Select them under **Metrics** → *Combine…* |
| Create or edit a combined metric | **Combined** → *+ New combined metric*, or click a metric |
| See whether combined metrics are computed | **Combined** → worker state (with `WIZARD_COMBINATOR_STATE`) |

## More

| Task | How |
| --- | --- |
| Undo a change | **More → Changes** → change → *Roll back* |
| Return to an older configuration | Client or source page → *History* → backups → *Restore backup* |
| Refresh which clients are running | **More → All clients** → *Refresh discovery* |
| Create or delete a client | **More → All clients** → *Create client*; client page → *Delete* |
| See data flow between clients | **More → Topology** |
| See which metadata fields are missing or spelled inconsistently | **More → Metadata quality**; correct them at the source |

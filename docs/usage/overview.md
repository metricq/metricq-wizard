# Navigation

The start page **Overview** (`/`) shows the open problems, undecided metrics,
answering clients and all metrics as four tiles, the errors and silent clients
that need attention first, and the latest changes.

Below it, the sidebar has the five things an operator actually does:

| Task | Sidebar entry |
| --- | --- |
| Find out what is broken and why data is missing | **Problems** ([Cluster Health](cluster-health.md)) |
| Find and check a metric; decide about new metrics (store or live-only) | **Metrics** ([Metric Library](metric-library.md)) |
| Set up a source: its devices, paths or channels and their metrics | **Sources** ([Sources](sources.md)) |
| See what a database stores and what it does not receive | **Databases** ([Clients](clients.md#databases)) |
| Define metrics computed from others | **Combined** ([Combined metrics](metric-workshop.md#combined-metrics)) |

Everything else is under **More** (collapsed; it opens by itself when one of
its pages is shown): **Changes** ([Changes and rollback](changes.md)), **All
clients**, **Topology** and **Metadata quality** ([Metadata](metadata.md)).

The search field at the top of the sidebar searches metrics from every page;
`/` focuses it. A red badge at *Problems* counts the open errors; it
refreshes every minute. On narrow screens the sidebar opens with the ☰ button.

While metrics are selected, a dark bar floats at the bottom of the window with
the actions for the selection ([Selection](metric-library.md#selection)):
*Store in database…*, *Combine…* and under *More* mark live-only, archive,
hide or delete metadata.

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

A red badge at *Problems* counts the open errors; it refreshes every 15 seconds, on every page change
and after every action (dismiss, re-check, apply).
On narrow screens the sidebar opens with the ☰ button.

## Search

*Search* at the top of the sidebar, `/` or `Ctrl K` open the search dialog
from every page. Empty, it shows:

- **Recently visited**: the last metric and client pages opened in this browser
- **Recent searches**: searches that led to a page, with their kind; *Clear* forgets them
- **Search for**: Metrics, Sources, Databases, Combined, Other clients

Typing finds clients whose token contains the text and metrics with a name
component starting with it, grouped by kind (sources, databases, combined
metrics, other clients, metrics). A dot on a client shows whether it answers.
Choosing a kind ("Search for", or *n more* next to a group) narrows the
search to it and lists more; for client kinds an empty text lists all of
them. `Backspace` in the empty field searches everything again.

The arrow keys move, `Enter` opens the highlighted finding (the first one by
default), `Esc` closes. The last entry leads to the full list: the
[metric catalog](metric-library.md) with that text, or the client list of the
chosen kind. History stays in the browser (`localStorage`), not on the server.

While metrics are selected, a dark bar floats at the bottom of the window with
the actions for the selection ([Selection](metric-library.md#selection)):
*Store in database…*, *Combine…* and under *More* mark live-only, archive,
hide or delete metadata.

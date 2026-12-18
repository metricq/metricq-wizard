# Clients

The Client Overview (`/clients`) lists every client the wizard knows of: every
document of the CouchDB `config` database (clients with a configuration) and
every client that ever answered one of its discoveries.

## Discovery

A discovery broadcasts the RPC `discover` on the `metricq.broadcast` exchange
and collects answers for 5 seconds (3 seconds through the JSON API). It runs
when the wizard starts, with every health scan, and on *Refresh discovery*.
Each answer is stored with `lastseen` in the wizard's own SQLite file, as is
the discovery round itself — its start time and who answered — so the overview
knows after a restart which clients did not answer
([Data model](../architecture/data-model.md#discovery)). The CouchDB database
`clients` of the legacy wizard is not used.

The table shows hostname, client version, MetricQ library version, when the
client was last seen and its state:

| State | Meaning |
| --- | --- |
| answering | answered the last discovery |
| not answering | answered an earlier discovery, but not the last one |
| never discovered | has a configuration but never answered |
| no configuration | answers discovery but has no configuration document (for example Grafana or the wizard itself) |

Above the table, the last discovery round is summarized, and the list can be
restricted to *configured, not answering* — clients that should run but do
not answer — or to clients *without configuration*.

## Dependency topology

The **Topology** entry under More opens the data flow between clients as a
graph: an edge from a source to a consumer for every metric whose metadata
`source` is the first client and whose routing key is bound to a data queue of
the second client on `metricq.data`. Wildcard bindings (`#`) are not counted
here.

The graph is drawn in three columns from left to right: sources, then clients
that consume and declare metrics themselves (transformers such as
combinators), and on the right databases (`db-…`) and other consumers. All
transformers stand one below another in the middle column, also when one feeds
another, and a transformer fed by others follows them directly, so a chain
reads from top to bottom. Metrics always leave a client on its right and
enter a client on its left; an edge within a column (transformer to
transformer, database to a consumer beside it) is therefore drawn as an S. A column with many clients wraps into sub-columns so the
graph keeps the shape of the page; its edges leave at the right of the whole
column. Clients that are only consumers without a client entry (anonymous
queues) are drawn dashed.

- **Edge weight**: *Metrics* (how many metrics flow along the edge) or
  *Values per second* (the sum of their declared rates: `rate`, or
  `1/interval`). Metrics without a rate count as 0/s; their number is shown
  below the graph and in the table. Each client shows the total it sends (or,
  for consumers, receives) in the chosen measure.
- **Measured messages**: next to that total, each client shows the data
  messages per second RabbitMQ measures right now (average of the last
  minute, read when the page opens) — what a source or transformer publishes,
  what a database or other consumer receives. A message carries one or more
  values of one metric, so compared with the values per second this shows
  how the client chunks its data. RabbitMQ counts per client, not per edge;
  clients whose data connection has no recognizable name show no sent rate.
- **Hover** a client to dim everything not connected to it and see what it
  declares, sends and receives, measured messages included; hovering an edge shows its metrics and values
  per second. A **click** keeps a client's connections highlighted (framed)
  after the pointer leaves, until the client or the background is clicked
  again. A **double click** opens the client's page (Ctrl-click: new tab;
  Enter on a focused client opens it as well).
- **Move** by dragging or scrolling, **zoom** with Ctrl + scroll or the
  buttons; *Fit* shows the whole graph. Names are hidden when zoomed far out.
- **Filter by client** shows only the clients whose token contains all typed
  words (an exact token selects just that client), outlined in orange, with
  either their *direct connections* or *the whole data flow*: everything
  upstream and downstream of them, e.g. source → combinator → database. The
  layout is recomputed for the filtered part. The filter is kept in the URL
  (`?client=…&flow=chain`), so a view can be linked; *Show in topology* on a
  client page or source workbench opens the whole data flow of that client.

*Show dependency table* lists the same edges with both measures, also without
JavaScript.

The edges need the `source` and rate of every metric, so the
[health scan](cluster-health.md), which reads all metadata anyway, computes
them; the page shows the state of the last scan with its time (the first scan
runs a minute after the wizard starts).

## Client page

`/clients/<token>` has no tabs: first the metrics, then a section *Client*
with folds for the rarely needed parts. Sources open their
[workbench](sources.md#workbench) instead, and so do
[NSCA sinks](sources.md#nsca-sinks), with their checks as items.

The header shows whether the client answered the last discovery, its type,
host and version, and the actions: *Show in topology* (its whole data flow),
*Reconfigure*, for transformers *Combined metrics*.

- **Declares**: the metrics whose metadata names the client as `source`
  (catalog query, so the count is exact), the first 50 with a link to all of
  them in [Metrics](metric-library.md) (`/metrics?f.source=<token>`).
- **Consumes**: the metrics its data queue `<token>-data` is bound to (only
  that queue's bindings are read; clients with other queue names, such as
  sinks with a queue per connection, fall back to all bindings of the data
  exchange), the first 50 and the count of the others.
- **Client** folds: *Raw configuration*, *History and backups*, *Discovery
  data* and *Delete this client*. The raw configuration is loaded when its
  fold is opened, since production configurations reach several MB.

### Databases

For `db-*` clients the page is about what the database stores instead of the
declared and consumed lists.

- **Stored metrics** (first): one row per entry of `metrics` with the finest
  and coarsest interval written exactly with days first, e.g. `6m40s` and
  `4d15h6m40s` (the stored nanoseconds as tooltip), the
  factor, the number of aggregation levels (`log(max/min) / log(factor) + 1`)
  and the mode. For `db-hta-s3` entries with an `input`, the row shows the
  metric and *stored as* the key. A metric to which the database's data queue
  is **not bound** is marked *not subscribed*: it is configured but receives
  no data (the database was not reconfigured, does not run, or failed to
  subscribe); *only not subscribed* shows just these. Invalid entries (missing
  values, max < min, min not divisible by the factor) are marked as well. The
  list is paged on the server (100 rows per page), since production databases
  store thousands of metrics; the filter (all words must occur in the name)
  and *only not subscribed* work on the whole list and reload only the table.
  The table is read-only: intervals of stored metrics cannot be changed. A `metrics` list without intervals is shown as
  names only.
- **Settings** (fold under *Client*): every value of the configuration except `metrics`
  as a form — strings, numbers and booleans as inputs (including the storage
  `type`), objects and lists as JSON, passwords empty (an empty password keeps
  the stored one). *Review changes…* opens the [review](changes.md); it is
  rejected if the configuration changed since the page was loaded. New keys
  are added in *Raw configuration*. `db-hta-s3` keeps its settings in a
  file, so the form can be empty.

For every client:

- **Raw configuration** is a JSON editor for the whole document. *Review
  changes…* opens the [review](changes.md); it is rejected if the document
  changed since the fold was opened.
- **Reconfigure** sends the stored configuration to the client: an RPC
  `config` with the document as body to the routing key `<token>-rpc` on the
  default exchange. The client's answer is shown and recorded as a change.
- **Delete this client** deletes the configuration (after a backup) and
  forgets the client's discovery answer.
- **History and backups** lists the recorded changes of this client, with
  links to their details and rollback, and the configuration backups.

A client without configuration has a page too: it shows the discovery data and
offers *Create configuration*.

## Creating a client

*Create empty client configuration* stores `{}` under the given token (after
the review) and opens the client page. Tokens must be non-empty, at most 200 characters and must not
contain `/`, `\`, NUL or line breaks; an existing configuration is never
overwritten.

The overview (and **Sources** / **Databases**, which are the same list for
one kind) uses the common [filter bar](overview.md#filter-bar): the token
filter, the tabs *All / Answering / Not answering / No configuration* with
their counts, and on *All clients* the type under *More filters*.
*Refresh discovery* and **Create client** (a small form that opens below
the button) sit in the page head. Source clients open their
[structured source view](sources.md) through the same client route.

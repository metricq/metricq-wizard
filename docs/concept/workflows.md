# Workflows

What administrators do with the wizard, how each task runs in the UI today,
and what production scale means for it. Production means 100,000 to
1,000,000 metrics, hundreds of clients, database configurations listing tens
of thousands of metrics and source configurations of several MB. The
[vision](vision.md) sets the frame; [Typical tasks](../usage/tasks.md) is the
short how-to.

Each workflow names its entry point, the steps, what must stay fast at scale
and what is still open. Ordered by how often they happen.

## W1 Diagnose a metric without data

*"The dashboard shows nothing for `room.4711.temperature`."* The most common
task.

1. **Search** (`/`, Ctrl+K or the sidebar), type part of the name, Enter.
2. The metric page shows the last value, its age and the open problems of the
   metric.
3. **Trace** shows the verdict first: the deepest troubled metric or client
   upstream (*Likely cause*). Inputs without problems are folded.
4. From the cause's metric page, **Open source configuration** leads to the configuration item that
   produces the metric (BACnet object, HTTP request, …) in the source
   workbench, or to the combined metric's expression.
5. Fix the item, review, apply with *Reconfigure*.

At scale:

- Search asks the manager for at most a few dozen names per keystroke; client
  hits come from configuration ids only, not documents.
- The metric page reads only `db-*` configurations from an in-memory copy kept
  by revision, open issues from a cache and the bindings from a 30 s cache.
- The trace keeps an index of all combinator expressions (`transformer-*`
  configurations, compared by revision, only changed ones read again) and of
  the consumers of every metric (rebuilt when the 30 s bindings cache is
  read again). Bindings are resolved to clients once per queue, not once per
  binding: 300 000 bindings on 300 queues with 400 clients take 5 ms instead
  of 1.8 s (`BenchmarkConsumerIndex`), which also speeds up the topology and
  the consumers of a metric. Values are fetched per visible row, so a
  combined metric with hundreds of inputs costs as many requests as rows are
  opened.
- The trace answers with a `Server-Timing` header (steps `index`,
  `upstream`, `downstream`, `last-value`, in milliseconds; shown by the
  browser's developer tools) and logs traces slower than 2 s with these steps.

- For a stored metric the trace asks for its last value first; if it is
  recent, the verdict says the metric delivers data and upstream errors (such
  as a client silent in discovery) become remarks instead of causes.

## W2 Triage the problem list

*"What is broken right now?"* Morning check or after an alert.

1. **Problems** groups open issues by kind and client; the most serious
   first.
2. Open a group, re-check single metrics, dismiss what is expected, or jump
   to the metric (W1) or client (W10).

At scale:

- Issues come from the in-memory issue cache, not from the issue database per request;
  the sidebar counts poll the same cache.
- Groups are folded and paged; a source with 5,000 stale metrics is one row
  until opened.

Open: no ignoring by pattern (rules were removed on purpose, see the
[vision](vision.md)).

## W3 Decide undecided metrics

*"A new source declared 2,000 metrics; which do we store?"*

1. **Metrics → Undecided** lists metrics without a decision, filterable by
   source and other facets.
2. Select (page, all matching), then *Store in database…* or *Live only*.
3. Storing opens **Store metrics** with intervals per metric; review, apply.

At scale:

- The catalog is paged on the server; *select all matching* works on the
  query, not on rendered rows.
- Store metrics finds which database already stores each metric from the
  in-memory `db-*` index instead of reading all database documents.

- Loading a whole source or database into Store metrics stops at 2,000 rows
  and says how to narrow down.

Open: a bulk path for very large sets (same intervals for all, without one
form row per metric).

## W4 Change a source item and reconfigure

*"The BACnet device 4711 got a new IP"* or *"add an object to this device"*.

1. **Sources → source → workbench**: the item list on the left is filtered on
   the client, the selected item is edited as a form or JSON on the right.
2. *Review changes…* shows the diff of this item only; apply stores and,
   optionally, reconfigures the source.
3. *Raw configuration* (folded) is the escape hatch; it is loaded only when
   opened, so a 5 MB configuration does not travel with every page view.

At scale: the workbench lists items by key and a short preview; the full
configuration is read once per page view on the server, edited items are sent
alone. Optimistic locking (`config_hash`) refuses saving over a concurrent
change.

## W5 Add a device or measurement

Rare. **Sources → source → + Add**, plugin form, review. Plugins exist for
HTTP (with Redfish and cookie logins), BACnet, LMG, SNMP, Modbus and IPMI; other source types are edited
generically or as raw configuration.

## W6 Check a database

*"Is everything we wanted stored actually stored?"*

1. **Databases → database**: stored metrics, paged on the server (100 per
   page), filter and *only not subscribed* on the whole list.
2. *Not subscribed* rows are configured but not bound: reconfigure the
   database.
3. *Settings* (folded) edits everything except `metrics`.

At scale: tens of thousands of entries are filtered and paged in Go; the
browser receives one page. Bindings come from the 30 s cache.

## W7 Combined metrics

*"Define `building.power` as the sum of the floors."*

1. **Combined** lists combined metrics per combinator with worker state;
   *New combined metric* or select inputs in Metrics → *Combine…*.
2. The editor checks inputs and the expression, review, apply.

At scale: each combinator loads its own table, paged (50) and filtered on the
server, with *only with problems*; the worker states are requested in
parallel by these fragments.

## W8 Undo a change

1. **More → Changes** lists recorded changes; the client page has them under
   *History and backups*.
2. *Rollback* or *restore backup* goes through the same review.

At scale: backups are listed by id prefix (`backup-<token>-…`) without reading
their bodies.

## W9 Metadata quality

*"Which metrics have no unit?"* Metadata belongs to the sources; the wizard
reports and links, it never writes ordinary metadata.

1. **More → Metadata quality** shows field coverage per source; a gap links to the
   catalog filtered to the metrics lacking the field.
2. Fix at the source (W4).

Open: coverage of a filtered set is limited to 50,000 metrics.

## W10 Client status

*"Is the new sink running? Which version runs where?"*

1. **More → All clients** lists all clients with answering state, host and
   version; filters by kind and status.
2. The client page shows what it declares (first 50, exact total, link to the
   catalog) and consumes (its own queue's bindings), then folds for raw
   configuration, history, discovery data and deletion.
3. **More → Topology** shows which client feeds which, as of the last health scan.

At scale:

- The list reads configuration ids and the `type` field, not whole documents.
- Declared metrics come from a catalog query with a limit; consumed metrics
  from the bindings of `<token>-data` only.
- The topology needs every metric's source; the health scan, which reads all
  metadata anyway, computes it instead of each page view.

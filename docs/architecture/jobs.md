# Background jobs

Actions that can take longer than an HTTP request should wait run as
background jobs:

| Job | Timeout |
| --- | --- |
| Client discovery | 5 s |
| Health scan (*Scan now*) | 2 h |

Starting a job returns `202 Accepted` and an HTML placeholder that polls
`GET /jobs/<id>` once per second until the job is `done` or `failed`.
Discovering what a source item offers is not a job: the source workbench
loads it as a fragment when an item is opened (source RPCs time out after
12 s, HTTP fetches after 20 s). When a *Health scan* or *Client discovery* finishes while
the page that started it (`HX-Current-URL`) is still open, the answer also
reloads the issue list or the client table with the page's current filters.
Polling is enough here: jobs report only `running`, `done` or `failed`, so a
server-sent event stream would add no information.

Jobs live in memory only. They are lost on restart and never removed while the
process runs; with typical usage this is a few hundred small entries.

The health scan keeps its own state (running, phase, progress, last complete
scan) and runs at most once at a time; besides *Scan now* it is started by a
scheduler every `WIZARD_HEALTH_INTERVAL` ([Cluster Health](../usage/cluster-health.md)).

Reconfiguring is not a job: it runs while a change is applied, in parallel for
all selected clients with a timeout of 20 s each, and its answers are part of
the [change record](../usage/changes.md#change-records).

Planned changes waiting for review are kept for one hour in the wizard's
SQLite file and survive a restart
([Pending changes](data-model.md#pending-changes)).

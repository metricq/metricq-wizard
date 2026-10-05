# Background jobs

Actions that can take longer than an HTTP request should wait run as
background jobs:

| Job | Timeout |
| --- | --- |
| Client discovery | 5 s |
| BACnet discovery | 15 s |
| HTTP metric discovery | 20 s |
| Metadata and history scan | 30 min (metadata phase; the history phase continues independently) |

Starting a job returns `202 Accepted` and an HTML placeholder that polls
`GET /jobs/<id>` once per second until the job is `done` or `failed`. Finished
discovery jobs render their results (device, object or key selection) in place
of the placeholder.

Jobs live in memory only. They are lost on restart and never removed while the
process runs; with typical usage this is a few hundred small entries.

The history phase of the health scan keeps its own state (`running`,
`done/total`, start and end time). Only one history phase runs at a time; a
second scan request runs the metadata phase but does not start another history
phase.

Reconfiguring is not a job: it runs while a change is applied, in parallel for
all selected clients with a timeout of 20 s each, and its answers are part of
the [change record](../usage/changes.md#change-records).

Planned changes waiting for review are kept in memory for one hour; they are
lost on restart.

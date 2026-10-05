# Cluster Health

Cluster Health (`/cluster/health`) lists issue reports stored in the CouchDB
`issues` database and runs the scan that creates them.

## Health scan

*Run health scan* starts a [background job](../architecture/jobs.md) with two
phases.

**Metadata phase** (all documents of `metadata`):

| Issue | Severity | Condition |
| --- | --- | --- |
| `missing_historic` | warning | `historic` is not a boolean (the metric was never declared live-only or persisted) |
| `missing_metadata` | error if `source` is missing, otherwise info | missing positive `rate`, or missing/empty `description`, `unit` or `source`; the missing fields are listed in `missing_metadata` |
| `invalid_name` | info | the name does not match `([a-zA-Z][a-zA-Z0-9_]*\.)+[a-zA-Z][a-zA-Z0-9_]*` |
| `missing_taxonomy` | info | a field of `WIZARD_REQUIRED_FIELDS` has no value; listed in `missing_fields` ([Metadata](metadata.md#coverage)) |

**History phase** (metrics with `historic: true`, 8 in parallel, 30 s per
metric) through the MetricQ history API:

| Issue | Severity | Condition |
| --- | --- | --- |
| `no_value` | warning | the last-value request failed (no data, error or timeout); `error` holds the message |
| `stale` | error | the last value is older than 1 min + 1/rate and the metric is not archived |
| `undead` | warning | the metric is archived but has a value newer than its `archived` time |
| `infinite` | info | minimum or maximum of the last 7 days is not finite |

Each check creates its issue when the condition holds and deletes it when it
no longer holds, so a rerun clears fixed problems. The page shows the progress
of the history phase (refresh to update) and the time of the last completed
scan. If the history client could not be created at startup, the history
phase is skipped and the page says so.

## Issues

Issue documents have the id `<type>-metric-<metric>` and contain `scope_type`
(`metric`), `scope` (the metric), `type`, `severity`, `source` and
type-specific fields such as `last_timestamp`. *Dismiss* deletes the document;
the next scan recreates it if the problem persists. Issues of a metric are
also shown on its [metric page](metric-library.md#metric-page).

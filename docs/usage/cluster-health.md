# Problems

**Problems** (`/problems`; `/cluster/health` still works) shows what
needs attention in metrics and clients. The findings of the **health scan** are stored as issues in
the wizard's own SQLite file ([Data model](../architecture/data-model.md#issues)),
so they survive a restart when `WIZARD_DATA_DIR` is set.

## Health scan

The scan runs in the background every `WIZARD_HEALTH_INTERVAL` (default 15
minutes, the first time one minute after the start; `0` disables it; on large
installations see [Load of the health scan](../operations/deployment.md#load-of-the-health-scan)). *Scan now*
starts it immediately; only one scan runs at a time. The page shows the current
phase and progress, the time and duration of the last complete scan, and
whether the history service was available.

A scan

1. runs a client discovery (5 s),
2. checks the metadata of every metric, reading 2,000 documents per request
   and keeping only names, sources and the fields the history checks need
   (with a million metrics the documents never sit in memory at once); the
   sources give the [dependency topology](clients.md#dependency-topology),
3. removes issues of metrics that no longer have metadata,
4. checks the history of every historic metric (8 in parallel, 30 s per request),
5. checks the clients.

Each check creates its issue when the condition holds and deletes it when it no
longer holds, so fixed problems disappear with the next scan. An issue keeps
`first_seen` from its first occurrence; `last_seen` is updated by every scan
that still finds it.

### Metric metadata

| Issue | Severity | Condition |
| --- | --- | --- |
| `missing_historic` | warning | `historic` is not a boolean (undecided metric) |
| `missing_metadata` | error if `source` is missing, otherwise info | missing positive `rate`, or missing/empty `description`, `unit` or `source`; the fields are listed in `missing_metadata`. Not raised (nor `missing_taxonomy`) for names a `db-*` configuration stores under a name of its own (`"input"` differs from the name): the manager declares those, no source can fix them |
| `invalid_name` | info | the name does not match at least two non-empty dot-separated components (a `-` only inside a component, never at its start or end), the first character a letter, at most 255 bytes (UTF-8; the AMQP routing key limit), and none of `*`, `#`, `/`, `%`, `?`, whitespace or control characters (`*` and `#` are wildcards in RabbitMQ topic bindings). Umlauts, digits, `_` and `-` are fine |
| `missing_taxonomy` | info | a field of `WIZARD_REQUIRED_FIELDS` has no value; listed in `missing_fields` ([Metadata](metadata.md#coverage)) |

### History of historic metrics

| Issue | Severity | Condition |
| --- | --- | --- |
| `timeout` | warning | the last-value request got no answer within 30 s (often broken bindings of the metric) |
| `errored` | error | the database answered with an error, or the request failed; `error` holds the message |
| `no_value` | warning | the database answered without a value |
| `stale` | error | the last value is older than 1 min + one sampling interval (`1/rate`, or `interval`) + the runtime of the request, and the metric is not archived; `stale_confirmed` is true when the previous scan saw the same last value |
| `serious_clock_error` | error | the last value lies more than one minute ahead of the wizard's clock when the answer arrived |
| `undead` | warning | the metric is archived but has a value newer than its `archived` time |
| `rate_mismatch` | warning | the measured sampling rate differs from the declared one (`rate`, or `1/interval`) by more than a factor of 1.3 (see below); only for metrics that deliver data and have at least 5 samples in the window |
| `infinite` | info | minimum or maximum over the whole history is not finite; only checked for metrics that have values (an empty aggregate is not reported) |

#### Sampling rate

The wizard counts the samples stored in a recent window and divides by the time
the data covers (`count / active_time` of one aggregate request). The window
holds about 30 samples at the declared rate, but is between one minute and one
hour long. A metric whose rate is not declared is measured over five minutes for
display only. Deviations of up to a factor of 1.3 in either direction are
ignored: sources jitter and the window has edges. Metrics that are stale or
archived are not measured, and live-only metrics cannot be measured because
the history has no data for them; the wizard never subscribes to metrics to
measure them. With tens of thousands of metrics one history request each per
scan is too much, so a full scan measures only `WIZARD_RATE_CHECK_PER_SCAN`
metrics (default 500), continuing round-robin where the previous scan stopped;
the other metrics keep their last result. *Check this metric now* and the
metric page always measure. The same measurement is shown on the
[metric page](metric-library.md#metric-page).

### Clients

| Issue | Severity | Condition |
| --- | --- | --- |
| `not_answering` | warning | a configured client that answered an earlier discovery did not answer the scan's discovery |
| `never_discovered` | info | a configured client has never answered a discovery |
| `reconfigure_failed` | warning | the last recorded [reconfigure](changes.md) of the client failed; `change` and `error` say which and why |
| `backlog` | warning | the client's data queues (`<token>…-data`) hold at least `WIZARD_BACKLOG_THRESHOLD` (default 10,000) ready messages; `queues` and `messages_ready` give details |

Client issues have `scope_type: "client"` and the token as `scope`.

### Combined metrics

For transformers listed in `WIZARD_COMBINATOR_STATE` ([worker status](metric-workshop.md#worker-status)):

| Issue | Severity | Condition |
| --- | --- | --- |
| `state_unreachable` | warning | the combinator's `/debug/state` cannot be read (client issue) |
| `combinator_no_worker` | warning | a configured combined metric has no worker (configuration not applied) |
| `combinator_error` | error | the worker reports a last error, e.g. a failed publish |
| `combinator_backlog` | warning | the worker has at least `WIZARD_BACKLOG_THRESHOLD` pending events; `waiting_for` lists inputs without data |

These issues are kept for configured metrics that are not declared yet and
removed when the metric is removed from the configuration.

## Issues

The page shows the open issues **grouped by type and
severity**: one row per group with a status dot, its title and count (the
issue type is the row's tooltip); opened, it shows what it means and what
to do — stated once for all affected metrics or clients — and below it the
affected ones, one line each with source and since when, and what the check
found (with the concrete values, e.g. the age of the newest value or the
missing fields). When all issues of a group found the same, the finding is
stated once above the list instead of in every line. Error groups
are expanded. A group shows its first 15 entries; *Show all* filters the page to
that type. Every entry links to the metric or client and, on hover or keyboard
focus, offers *Trace* (metrics), *Re-check* (see below) and *Dismiss*, which
deletes the issue; the next scan recreates it if the problem persists.

Pages read the open issues from memory, refreshed after every scan, re-check
and dismiss; the issue database is not read on every keystroke of a search.

The page has the common [filter bar](overview.md#filter-bar): *Filter
problems…* matches the metric or client name and the source, and the tabs
*All / Error / Warning / Info* filter by severity with the counts within that
text filter. *By client* on the right lists the clients by their errors,
warnings and info issues — the source of a metric, or the client itself — and
filters the page when clicked; clicking the active client again clears it. An
active client, type or scope filter is shown as a chip next to the result
count, × removes it. The URL parameters `type`, `scope` (`metric` or
`client`) and `owner` work for links. The page considers at most 500 issues,
errors first.

The explanations live in `issue_explain.go`; an issue type without an entry
shows its type name and raw details. The metric page shows the same
explanations and keeps the raw issue document under *raw issue*.

### Checking one metric

*Re-check* in the list and *More → Check this metric now* on the metric page run the
metadata, history and combinator checks for that metric only, without a full
scan, and reload the page. This is the quick way to see whether a fix worked.
Issues of a metric whose metadata no longer exists are closed. It is refused
while a full scan runs. Like a scheduled scan, it counts towards confirming a
stale metric when the newest value is unchanged, so a re-check right after a
scan is not independent evidence.

Issues of a metric are also shown on its [metric page](metric-library.md#metric-page),
and the Metric Library can filter by issue type. Issue counts are exported for
alerting ([Monitoring](../operations/monitoring.md)).

# Data model

Everything the wizard shows or changes lives in the CouchDB databases of the
MetricQ manager, plus its own change log `wizard_changes`. In memory it keeps
only background jobs and changes waiting for review.

| Database | Owner | Document id | Wizard reads | Wizard writes |
| --- | --- | --- | --- | --- |
| `config` | manager, wizard | client token | all pages | configuration edits, client create/delete, database assignment, combined metrics |
| `clients` | wizard | client token; `_local/wizard-discovery` | client list, consumer mapping, last discovery round | discovery answers and round, deleted with the client |
| `metadata` | manager | metric name | lifecycle, health scan, topology | lifecycle actions |
| `config_backup` | wizard | `backup-<token>-<time>` | backup lists and views | before every configuration change |
| `issues` | wizard | `<type>-metric-<metric>`, `<type>-client-<token>` | Cluster Health, metric page, catalog, Inbox, `/prometheus` | health scan, dismiss |
| `wizard_rules` | wizard | `rule-<name>-<time>` | Inbox, rules | rule changes |
| `wizard_changes` | wizard | `change-<UTC time>-<random>` | change lists and pages, rollback | every change |

Metric listings and searches do not read `metadata` directly; they go through
the manager's `get_metrics` RPC.

## Client configurations (`config`)

Configurations are free-form JSON objects; the wizard interprets a few
conventions:

| Token prefix | Meaning for the wizard |
| --- | --- |
| `source-` | listed on the Sources page, structured editor |
| `db-` | a database; `metrics` maps metric names to `{mode, interval_min, interval_max, interval_factor}` (nanoseconds) |
| `transformer-` | listed in the Workshop as a combinator; `metrics` maps metric names to `{expression: …}` |

The document `type` field is shown in lists and selects the
[source helpers](../usage/sources.md#source-specific-helpers).

## Discovery documents (`clients`)

The body of the client's answer to `discover` (for example `hostname`,
`version`, `metricqVersion`, `startingTime`, `discoverTime`) plus `lastseen`
(RFC 3339) written by the wizard. The local document `_local/wizard-discovery`
(not replicated, not listed in `_all_docs`) holds the last discovery round:
`{"time": RFC 3339, "answered": [token…]}`.

## Metric metadata (`metadata`)

Written by the manager when sources declare metrics (`source`, `rate`, `unit`,
`description`, `date`, …). Fields relevant to the wizard:

| Field | Set by | Meaning |
| --- | --- | --- |
| `source` | manager | token of the producing client |
| `historic` | manager (`true`, on database subscribe), wizard (`false`) | see [Metric lifecycle](metric-lifecycle.md) |
| `archived` | wizard | RFC 3339 time of archiving |
| `hidden` | wizard | `true` hides the metric from `not_hidden` views |

## Backups (`config_backup`)

The configuration without `_id`/`_rev` plus `x-metricq-id: <token>` and
`x-wizard-change: <change id>`. The id format and `x-metricq-id` are the same
as in the legacy wizard, so backups made by either can be restored by the
other.

## Changes (`wizard_changes`)

One document per [change](../usage/changes.md#change-records). Ids sort by
time, so `_all_docs` in descending order lists the newest first. The design
document `changes` has the view `by_token`, keyed `[token, time]` for every
configuration a change wrote and every client it reconfigured, and
`["metric:<name>", time]` for every metadata document it wrote.

## Rules (`wizard_rules`)

`{name, order, enabled, pattern, source?, unit?, action, database?,
interval_min?, interval_max?, interval_factor?, fields?}`; see
[Inbox and rules](../usage/inbox.md#rules).

## Issues (`issues`)

`{scope_type: "metric" | "client", scope, type, severity, source, first_seen,
last_seen, …}` with type-specific fields; see
[Cluster Health](../usage/cluster-health.md). The legacy wizard wrote the same
ids and fields (without `first_seen`/`last_seen` and client issues).

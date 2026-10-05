# Inbox and rules

The **Inbox** (`/inbox`) collects decisions that are due: new metrics nobody has
decided about, missing metadata fields, and clean-up candidates. **Rules**
prepare these decisions as proposals. Nothing happens until an administrator
reviews and applies a proposal; rules never change anything by themselves.

Set-fields proposals currently write directly to stored metadata. This is a
known ownership error: ordinary metadata must be changed at the producing
source, including fields that are missing. See
[Metadata ownership](../architecture/metadata-ownership.md).

## Rules

Rules (`/rules`) are stored in the CouchDB database `wizard_rules`. Creating,
editing and deleting a rule is a [change](changes.md) like any other, with
review, record and rollback.

| Part | Meaning |
| --- | --- |
| Name, order, enabled | Rules are evaluated by ascending order; disabled rules are skipped. |
| Pattern | Matches the whole metric name. `*` matches anything (including dots), `?` one character, `{name}` one part without dots, which is captured. Empty means every metric. |
| Source, unit | Optional: the metric's `source` or `unit` must be equal. |
| Proposal | *store in a database*, *mark live-only*, *ignore*, *set metadata fields* or *ignore health issues* |

| Proposal | Settings | Applies to |
| --- | --- | --- |
| store in a database | database; intervals automatic from the rate ([as in the Workshop](metric-workshop.md#persisting-metrics-in-a-database)) or fixed | undecided metrics that are in no database configuration; the first matching rule of these three kinds decides |
| mark live-only | — | same |
| ignore | — | same; the metric gets no proposal and is not listed as undecided |
| set metadata fields | `field=value` lines; values may use the pattern's captures, e.g. pattern `elab.{room}.rack{rack}.*` with `room={room}` and `rack={rack}` | every metric that does not have the field yet; every matching rule proposes |
| ignore health issues | issue types, comma-separated; empty means all | no proposal; the [health scan](cluster-health.md#ignoring-issues) does not report these issues for matching metrics and client tokens |

*Test* on the rule form shows how many metrics would get the proposal now and
up to 20 examples with the resulting intervals or field values. A rule is
checked when it is saved: valid pattern, existing captures, assignable fields,
valid intervals.

## Proposals

The Inbox computes its proposals each time it is opened, from the current
metadata, configurations, rules and the last health scan. Proposals are
grouped:

| Group | From | Applying it |
| --- | --- | --- |
| Store in `db-…` | rule | adds the metrics to the database configuration with the rule's intervals; reconfiguring the database is preselected |
| Mark live-only | rule | sets `historic: false` |
| Set `field=value` | rule | sets the field |
| Remove entries without metadata from `db-…` | clean-up | removes database entries whose metric has no metadata document |
| Delete metadata of metrics whose source is gone | clean-up | deletes the metadata of live-only and undecided metrics whose source is neither configured nor answered the last discovery |
| Archive metrics without data for 30 days | clean-up | archives metrics whose `stale` issue of the last [health scan](cluster-health.md) reports a last value older than 30 days |

Each group lists its metrics with checkboxes (all checked); uncheck metrics to
leave them out, then *Review…* opens the usual [review](changes.md). Applied
proposals disappear because the state they were computed from has changed.

Below the proposals the Inbox lists **undecided metrics without rule** (up to
200), with links to decide in the Metric Library or to add a rule, and
**hints** that need manual work, for example combined metrics whose inputs have
no metadata.

!!! note "Manager version"
    The Inbox needs a `metricq-manager` with the lifecycle filters (`states`,
    `missing`) of `metrics.resolve`.

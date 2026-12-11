# Vision

The wizard is the **operations interface for a MetricQ installation**. It
shows what happens in the system and makes changes safe and traceable. It is
not a 1:1 port of the legacy wizard; the legacy feature set is kept only as a
[reference](../roadmap/legacy-comparison.md).

## Decisions

| Topic | Decision |
| --- | --- |
| Users | Administrators only. No roles; everyone who can log in may change everything. |
| Authentication | HTTP basic auth, by the wizard or by the reverse proxy (nginx). The user name is recorded with every change. |
| Manager | May be extended where the wizard needs it. |
| Clients | No protocol changes that every client must implement. Client-specific extensions are decided case by case, weighing the feature against the migration effort. |
| Metadata ownership | Source/transformer owns metric definitions; changes go through the producer. Only the documented administrative fields are managed separately. |
| Source plugins | Ported to Go as built-in plugins (HTTP, BACnet, LMG) behind one workbench; every other source is edited generically. Plugins never write directly: their changes are reviewed and recorded like all others. (Revised 2026-12; previously "not ported".) |
| Automation | The wizard **proposes** changes (rules, clean-up); it applies them only after an administrator confirms. |

## Principles

1. **Objects, not documents.** Pages are organised around metrics, clients,
   databases, derived metrics, issues and changes — not around CouchDB
   documents. Raw JSON stays available as a fallback.
2. **Plan, review, apply, verify.** Every change is shown as a diff before it
   is written, applied as one unit, and its effect (client reconfigured,
   database subscribed, metric historic) is checked afterwards.
3. **Every change is attributable and reversible.** Changes are recorded with
   user, time, reason and the documents they touched, and can be rolled back
   as a unit.
4. **Proposals instead of chores.** Recurring decisions (persist a new metric,
   clean up a dead one) are prepared by rules and presented as proposals.
5. **One implementation per operation.** The UI and the JSON API call the same
   service functions; everything the UI can do, a script can do.

## Areas

| Area | Purpose |
| --- | --- |
| **Catalog** | Search and filter all metrics — historic, live-only and undecided — by name, description and the [metadata taxonomy](#metadata-taxonomy) (site, room, rack, …), plus source, database, state and issues. Facet values with counts come from `metrics.suggest`. A selection survives navigation and feeds bulk actions. |
| **Metadata** | Inspect the taxonomy that sources declare: coverage per field, inconsistent values, metrics without a field. Corrections are made at the producing source ([Metadata ownership](../architecture/metadata-ownership.md)); the wizard does not manage metadata itself. |
| **Metric** | The hub for one metric: data flow (source → transformers → database → consumers), storage and intervals, live values, issues, change history, links to codex/WebView/Grafana. |
| **Inbox** | Proposals waiting for a decision: new metrics to persist or mark live-only, clean-up candidates. Accepting a proposal creates a change. |
| **Clients** | Live state (answers discovery, version, last reconfigure and its result), produced and consumed metrics, configuration editor with backups. |
| **Databases** | Stored metrics with intervals, persistence rules, pending proposals for this database. |
| **Derived metrics** | Combined metrics as catalog objects: create from a selection, validate inputs, preview the result. |
| **Health** | Continuous checks of metrics, clients and databases with history and ignore rules; Prometheus export for alerting. |
| **Changes** | Audit log, pending and applied changes, rollback. |

## Core workflows

### Deciding about new metrics

```mermaid
flowchart LR
  declare[source declares metric] --> undecided[undecided metric]
  undecided --> rules{persistence rules}
  rules -->|match| proposal[proposal in Inbox:<br/>persist in db-x with intervals<br/>or mark live-only]
  rules -->|no match| manual[Inbox: needs a decision]
  proposal -->|admin confirms| change[change: db config + reconfigure]
  manual -->|admin decides| change
  change --> verify[verify: database subscribed,<br/>metric historic]
```

A rule matches metrics by name pattern, source and metadata (unit, rate) and
says *persist in database D with intervals I* or *mark live-only*. Rules never
act on their own.

### Changing configuration

1. The administrator edits (form, item editor, raw JSON, bulk action or
   accepted proposal); edits are collected in a pending change.
2. The wizard shows the diff of every affected document and validates it.
3. *Apply* writes all documents with backups, records the change, and
   reconfigures the affected clients.
4. The change shows the result of each reconfigure and of the verification.
5. *Roll back* restores all documents of the change and reconfigures again.

### Cleaning up

Clean-up checks produce proposals, for example: metric without data for 30
days and not archived → archive; undecided metric whose source no longer
exists → delete metadata; combined metric with a missing input; database entry
for a metric that has no metadata.

### Metadata taxonomy

The manager defines a metadata taxonomy for metrics and offers three RPCs on
it, used by codex, the Grafana data source and gombinator (as Prometheus
labels):

| RPC | Purpose |
| --- | --- |
| `metrics.search` | text search (words, phrase or regex) in `description`, `display_name`, `location_code`, `asset_id`, optionally narrowed by a filter |
| `metrics.resolve` | all metrics matching a filter of field values |
| `metrics.suggest` | the values of one field with counts, under a filter |

Filterable fields: `site`, `room`, `rack`, `feed`, `asset_type`, `asset_id`,
`location_code`, `scope`, `metric_type`, `circuit`, `position`, `phase`,
`source`, `cluster`, `system`, `service`, `team`, `criticality`,
`description`, `display_name`.

Taxonomy fields belong to the producing source, including when the source
has not supplied them yet. The wizard can inspect coverage and inconsistent
vocabulary, but corrections are made at the metric's source-side definition,
followed by reconfiguration/redeclaration and a check of the resulting
metadata. The wizard does not write these fields itself: the source knows most
about its measurement points, and metadata is then maintained in one place
instead of one per source type.

[Metadata ownership](../architecture/metadata-ownership.md) records the
administrative exceptions (`source`, `historic`, `archived`, `hidden`) and
the conditional manager default for `date`, with evidence from the manager
and legacy wizard backend.

With 200,000 synthetic metrics, the indexed RPCs answer selective filters in
5–200 ms instead of about 4 s, value counts without a filter in about 20 ms
instead of 7 s, and text searches in about 1.6 s instead of 6 s. Text search
ignores case in all modes (a regex can opt out with `(?-i:…)`). Building the index for the first time takes about
36 s; the manager starts it in the background at startup.

`declare_metrics` merges the declared fields into the metadata document and
keeps fields the source does not declare, so omitted values can survive in storage. This merge behaviour does not
transfer configuration ownership to the wizard.

## Required manager extensions

| Extension | Needed for |
| --- | --- |
| ~~`get_metrics` with `infix` and without `historic`~~ — implemented (answered from `components/all`) | Catalog search over all metrics |
| ~~Optional `historic` for `metrics.search`, `.resolve`, `.suggest`~~ — implemented: `true` (default, unchanged), `false` (live-only and undecided), `null` (all) | Catalog and curation of undecided and live-only metrics |
| ~~`total` in `metrics.search`/`.resolve`~~ — implemented | Paging in the catalog |
| ~~Numeric and boolean values matchable~~ — implemented: values are compared as normalized strings (`3`, `3.0` and `"3"` match) | Facets on numeric fields |
| ~~Indexed lookups~~ — implemented: design document `taxonomy` with the views `fields` (reduce `_count`) and `text` replaces Mango full scans | Facet counts on large installations |
| ~~`states`, `archived`, `hidden`, `names` and `database` for the three RPCs~~ — implemented | Catalog filters for lifecycle state, flags, issues and databases |
| ~~`missing` filter and `metrics.coverage`~~ — implemented | Metadata coverage and metrics without a field |
| Defined behaviour when a metric is removed from a database configuration (`historic`) | removing and moving persisted metrics |

Renaming a metric with its data needs support in the database (for example
`metricq-db-hta-s3`) and is out of scope until a database offers it.

## Not planned

- Roles or fine-grained permissions.
- Automatic application of rules without confirmation.
- Protocol changes that every client must implement.

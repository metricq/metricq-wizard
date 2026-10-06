# Metadata ownership

Metric definitions belong to the producing source (including transformers
that declare derived metrics). The manager persists their declarations in
CouchDB; persisting a field does not make the manager its configuration owner.
Changes to source-owned fields must be made where the source defines or
generates the metric, followed by reconfiguration/redeclaration and checking
the resulting metadata. A missing field is also a source-side concern.

## Fields written independently of source metadata

The complete set of application fields explicitly generated or changed by
the inspected manager and legacy wizard backend is `source`, `historic`,
`archived`, `hidden`, and the conditional default `date`.

| Field | Writer and trigger | Value and behaviour | Source declaration handling |
| --- | --- | --- | --- |
| `source` | Manager, on every `source.declare_metrics` or `transformer.declare_metrics` | RPC sender's token, replacing a previous producer if necessary. A metric declared by a transformer has that transformer as its source. [M1](#code-evidence) | Reserved: a supplied `source` is discarded and the manager assigns the sender token. |
| `historic` | Manager, when a database subscribes; legacy wizard backend, on the historic update action | Manager sets `true` for the database's **history bindings**, creating documents if needed. Legacy wizard writes the requested boolean for existing documents. Missing means undecided; `false` means live-only. [M2, W3](#code-evidence) | Reserved: a supplied `historic` is discarded. Declaring a metric does not initialise or reset this field. |
| `archived` | Legacy wizard backend, on archive | Local timezone timestamp as `str(Timestamp.now().datetime.astimezone())`; set only if the key is absent, preserving the first timestamp. Only existing documents are changed. The inspected legacy backend has no unarchive action. [W1](#code-evidence) | Not reserved in the manager: preserved if omitted, overwritten if supplied by the source. Administrative ownership is not enforced by this RPC. |
| `hidden` | Legacy wizard backend, on hide/unhide | Hide sets `true`; unhide deletes the key. Only existing documents are changed. [W2](#code-evidence) | Not reserved in the manager: preserved if omitted, overwritten if supplied by the source. Administrative ownership is not enforced by this RPC. |
| `date` | Manager, when a declaration omits the key | UTC ISO timestamp of this declaration. Refreshed on every declaration that omits `date`, including updates of existing metrics; not a stable creation timestamp. [M1](#code-evidence) | Conditional default, not reserved: a source-supplied value is copied as supplied. The test is key presence, so even `null` suppresses the manager default. |

A database subscription does not mean the source sets `historic`. The
manager marks the history names returned by `parse_db_bindings`; with an
alias these can differ from the live input names. Removing a database
binding does not reset `historic` in the inspected manager. A subscription
can create metadata containing `historic: true` before a source has declared
that metric, so `source` and `date` need not yet exist.

## Other metadata and CouchDB fields

All other application fields come from the source declaration, when the
source supplies them. Examples are `unit`, `rate`, `interval`, `description`,
`display_name`, `primary`, and taxonomy fields such as `site`, `room`, `rack`,
`asset_id` and `metric_type`. The manager has no fixed schema for them: it
copies all supplied keys that do not start with `_`, except the two reserved
fields above. Filterable/searchable field lists are query capabilities, not
assignments of ownership or generators of missing values.

Declarations merge fields into existing documents. Omitted keys remain;
therefore removing a key from a source declaration does not by itself remove
an old stored value. Any clearing/removal workflow must account for that
behaviour. Preserving an omitted field is not a metadata override mechanism
and does not authorise the wizard to configure source-owned fields directly.

`_id` (metric name), `_rev` (revision) and deletion tombstones such as
`_deleted` are CouchDB document bookkeeping, not additional configurable
metric metadata. The manager does not copy source-supplied underscore keys.
The legacy wizard's delete-metadata action deletes an entire non-historic
document; it does not introduce another application field. Backup fields
(`x-metricq-id`), discovery timestamps (`lastseen`) and health issues live in
other databases and are outside this inventory.

## Current Go wizard behavior

`operations.go:planLifecycle` writes the same administrative fields
`historic`, `archived` and `hidden`, and additionally supports unarchive.
It does not introduce another administrative field.

The wizard has no code path that writes ordinary metadata fields: bulk
assignment, Unify, rules that set fields and the marks for values set in the
wizard were removed. Technically the wizard could set a key just as the
manager does, but a source that declares the key overwrites the value on its
next `declare_metrics`, so such values would be unreliable. The decision is
that the source maintains its metadata: it is closest to the measurement point,
and metadata would otherwise be maintained in different places depending on the
source type.

The HTTP metric editor in `source_definition.go` edits the producing source's
configuration and checks declared metadata after reconfiguration. See
[Sources](../usage/sources.md#editing-a-metric-definition) for its supported
mapping and limits. No generic metadata-override mechanism is introduced.

## Code evidence

Audit date: 2026-10-06. Scope: the local `metricq-manager` Python runtime and
tools, the local `metricq-wizard-backend` runtime/API and bundled source
plugins, and the current Go wizard's metadata write paths. Views, indexes,
health reads and source-configuration edits were checked separately from
writes to metric metadata. No additional application field assignments were
found in the manager or legacy backend.

Paths below are relative to the parent directory containing these repository
checkouts; line numbers refer to the inspected working tree.

- **M1:** `metricq-manager/metricq_manager/manager.py`,
  `handle_source_declare_metrics` (lines 507–561): reserved fields, default
  date, copying source keys and assigning the sender token. The deprecated
  `source.metrics_list`/`transformer.metrics_list` handler delegates here
  (lines 499–505).
- **M2:** the same file, `_mark_db_metrics` (lines 973–983),
  `parse_db_bindings` (lines 1019–1040), and `db_subscribe` (lines 1042–1057):
  `historic: true` on history bindings.
- **W1:** `metricq-wizard-backend/metricq_wizard_backend/metricq/configurator.py`,
  `archive_metrics` (lines 775–801): `archived` timestamp.
- **W2:** the same file, `hide_metrics` (lines 803–833): setting/removing
  `hidden`.
- **W3:** the same file, `metrics_update_historic` (lines 835–862): writing
  the requested `historic` boolean.
- **W4:** the same file, `delete_metadata` (lines 740–773): deleting whole
  non-historic documents.

The manager checkout is based on commit
`22f14bfc5ca57fd0be494c4cc64881b82575cc68` and contains local modifications,
including `manager.py`. The legacy backend checkout is based on
`8f72946a9258ddaaa4c3deb5308bd2855a248944` and also contains local changes;
`configurator.py` is unchanged. For reproducibility, the inspected file
SHA-256 hashes are:

```text
manager.py:      4b1cda11c9d26b3a559efd88be0743d5ee472c10739863d4bd181e1620d490de
configurator.py: cb2059d66d94fa96a933ea3d3332ecfa46a48309d2778c5b8438a3a389890315
```

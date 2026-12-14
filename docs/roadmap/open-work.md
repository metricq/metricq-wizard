# Open work

The work towards the [vision](../concept/vision.md), in phases. Each phase is
usable on its own. Remove an entry when it is done and document the feature on
its page.

## Phase 1: Foundation — done

Login, change records with review, rollback and reconfigure results, one
implementation for UI and API, health check
([Changes and rollback](../usage/changes.md), [Security](../operations/security.md)).
Left over:

- Discovery answers, health-scan issues and dismissing issues are not
  recorded as changes (runtime data in the wizard's SQLite file, by design); revisit if dismissing issues
  needs an audit trail.

## Phase 2: Catalog — done

Search over all metrics, lifecycle and flag filters, taxonomy, database and
issue facets with counts, paging, a selection across pages with bulk actions,
Workshop loading from the selection, WebView links, and a client overview with
discovery state ([Metric Library](../usage/metric-library.md),
[Clients](../usage/clients.md)). Left over:

- The selection lives in the browser; it is not shared between browsers or
  users.
- Issue facets reflect the last health scan, not the current state
  ([Phase 5](#phase-5-health-done)).

## Phase 3: Metadata quality and editing at the source — source editing started

The wizard inspects metadata (coverage, similar values, required-field health
checks) but does not write it: metadata belongs to the producing source
([Metadata ownership](../architecture/metadata-ownership.md)). A metric can
open its HTTP source definition, edit description/unit, review and
reconfigure, and check the declared result ([Metadata](../usage/metadata.md)).
Left over:

- Extend source-definition mapping beyond single literal HTTP hosts and
  description/unit. Grouped definitions need a review of every affected metric.
- Source-side taxonomy editing depends on each source's actual declaration
  support; missing fields may require source-code changes.
- Coverage of a filtered set is limited to 50,000 metrics (the manager reads
  their documents).
- The HTTP workbench fetches paths from the wizard itself, which fails where
  sources sit behind firewalls the wizard cannot pass. Concept for a
  source-independent replacement:
  [Configuration preview by the source](../concept/source-preview.md).

## Phase 4: Inbox and rules — removed

Rules (store, live-only, ignore, ignore health issues) and the Inbox with its
proposals and clean-up checks existed and were removed in 2026-12 to make the
wizard simpler: undecided metrics are decided under **Metrics → Undecided**,
problems are dismissed one by one. Not replaced:

- Ignoring health issues by pattern.
- Clean-up proposals: deleting metadata of metrics whose source is gone, and
  database entries without metadata.

## Phase 5: Health — done

Background scans with history, the missing checks of the legacy wizard, client
checks (discovery, reconfigure, backlog), issue filters by
client, and a Prometheus endpoint ([Problems](../usage/cluster-health.md),
[Monitoring](../operations/monitoring.md)). Left over:

- Scan state lives in memory; with several wizard instances each scans on its
  own.
- Database health beyond queue backlogs (e.g. disk, ingest rate) needs metrics
  the databases export themselves.

## Phase 6: Derived metrics and links — done

Combined metrics from a selection with checks and a preview of the result,
unit and description in the transformer's configuration, gombinator worker
status and health checks, and links to WebView and codex
([Metric Workshop](../usage/metric-workshop.md#combined-metrics)). Left over:

- Worker status needs the gombinator observation addresses in
  `WIZARD_COMBINATOR_STATE`; the C++ combinator has no status endpoint.
- No Grafana links: they depend on dashboards and data source setup.

## Phase 7: Lifecycle operations

Depend on manager extensions; see the
[vision](../concept/vision.md#required-manager-extensions).

- Remove a metric from a database; move it to another database. Editing the
  database configuration is possible today, but the manager does not act on a
  removal: `db_subscribe` only adds bindings (`# TODO unbind other metrics
  that are no longer relevant`) and `historic` stays `true`. The wizard should
  offer the operation once the manager unbinds removed metrics and defines
  what happens to `historic`; a *move* additionally needs a decision about the
  data stored in the old database, which history requests no longer reach.
- Rename, once a database supports it.

## Undecided

- **More source plugins.** SNMP, Modbus and IPMI exist; the new BACnet
  source keeps the configuration format of the BACnet plugin, and sysinfo,
  watchport and rabbitmq have only a few settings the generic editor covers.
  Open: listing what an IPMI BMC or a Modbus device offers (the wizard
  cannot reach them; a source RPC could).
  Each plugin is a Go type implementing `sourcePlugin`. An optional
  client RPC that describes the configuration would make plugins unnecessary —
  decided per client.
- **Configuration as code**: export and import of all configurations to a Git
  repository.
- **Backup retention** and diff view of backups (may be superseded by change
  records).

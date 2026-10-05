# Open work

The work towards the [vision](../concept/vision.md), in phases. Each phase is
usable on its own. Remove an entry when it is done and document the feature on
its page.

## Phase 1: Foundation — done

Login, change records with review, rollback and reconfigure results, one
implementation for UI and API, health check
([Changes and rollback](../usage/changes.md), [Security](../operations/security.md)).
Left over:

- Discovery documents, health-scan issues and dismissing issues are not
  recorded as changes (runtime data, by design); revisit if dismissing issues
  needs an audit trail.
- Planned changes waiting for review live in memory and are lost on restart.

## Phase 2: Catalog — done

Search over all metrics, lifecycle and flag filters, taxonomy, database and
issue facets with counts, paging, a selection across pages with bulk actions,
Workshop loading from the selection, WebView links, and a client overview with
discovery state ([Metric Library](../usage/metric-library.md),
[Clients](../usage/clients.md)). Left over:

- The selection lives in the browser; it is not shared between browsers or
  users.
- Facet counts ignore the search text.
- Issue facets reflect the last health scan, not the current state
  ([Phase 5](#phase-5-health-done)).

## Phase 3: Metadata curation — source ownership correction pending

Coverage per field, metrics without a field, setting fields for a selection
with suggested values, unifying similar values, required fields in the health
scan, and marks for fields set in the wizard ([Metadata](../usage/metadata.md)).
Left over:

- Replace direct taxonomy writes from bulk assignment, Unify and Inbox
  set-fields proposals with changes to the producer's metric definition.
  Reconfigure/redeclare and check the result. All ordinary metadata belongs
  to the source, including missing fields; see
  [Metadata ownership](../architecture/metadata-ownership.md).
- Coverage of a filtered set is limited to 50,000 metrics (the manager reads
  their documents).

## Phase 4: Inbox and rules — done

Rules for persisting, live-only, ignoring and setting fields (with name
captures), the Inbox with grouped proposals and clean-up checks, and review
before every application ([Inbox and rules](../usage/inbox.md)). Left over:

- Proposals are computed when the Inbox is opened; there is no count in the
  navigation and no notification.
- Store and live-only rules consider undecided metrics only; moving metrics
  between databases is [Phase 7](#phase-7-lifecycle-operations).
- The archive proposal depends on the last health scan; continuous checks are
  [Phase 5](#phase-5-health-done).

## Phase 5: Health — done

Background scans with history, the missing checks of the legacy wizard, client
checks (discovery, reconfigure, backlog), ignore rules, issue filters by
client, and a Prometheus endpoint ([Cluster Health](../usage/cluster-health.md),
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

- Remove a metric from a database; move it to another database.
- Rename, once a database supports it.

## Undecided

- **Source-specific helpers** (BACnet, HTTP, LMGD in `ui.go`). They contradict
  the decision not to port plugins but are useful. Recommendation: add no new
  ones; replace them case by case when a generic mechanism exists (declarative
  per-type configuration schemas shipped as data, or an optional client RPC
  that describes the configuration — decided per client).
- **Configuration as code**: export and import of all configurations to a Git
  repository.
- **Backup retention** and diff view of backups (may be superseded by change
  records).

# UX review and redesign direction

> Implementation update (2026-12): the UI now has five sidebar entries
> (Problems, Metrics, Sources, Databases, Combined) plus More, compact catalog
> search with lazy suggestions, a metric inspector, client and source pages
> without tabs, inline apply results, a source-definition workflow for
> supported HTTP metrics, a layered topology instead of the dependency wheel
> and go-rod browser tests. Rules and the Inbox were removed; direct taxonomy
> writes are disabled. The findings below describe the original audit;
> broader source mappings remain outstanding.

Review date: 2026-10-06. This assessment follows the rendered-template
structure, CSS, client-side behaviour and Go handlers. No browser was
available in the review session, so viewport appearance, actual interaction
latency and keyboard behaviour have not been verified in the running app.
This is a redesign proposal; the application is not changed by this review.

## What makes the current interface difficult

| Priority | Evidence in the current implementation | Effect on the task | Proposed change |
| --- | --- | --- | --- |
| 1 | `web/templates/base.html` has eight equally prominent destinations; Sources also appear in Clients, and Workshop mixes persistence with transformer configuration. | Users have to know the implementation's page structure to choose where to work. The same producer has different detail pages. | Four primary destinations: Metrics, Clients, Operations, Changes. Sources, databases and transformers are client types. Keep useful existing URLs as aliases. |
| 1 | `metrics.html` places search mode, three state/flag selects and up to 20 dynamic facets before results. `catalogFacets` requests every taxonomy facet and per-database/per-issue counts for each search. | Finding one metric starts with a large form; the result waits for ancillary data. The magnitude of runtime latency needs measurement. | Keep search and a few relevant filters visible. Show active filters as removable chips; add the remaining fields on demand. Return results independently of optional facet counts. |
| 1 | `style.css` assigns `.meta td:first-child` a width of 30%; `htmx.css` applies `min-width:90px` to all `.meta input`, including checkboxes. `.meta` is reused for data grids, metadata and diffs. | A checkbox column inherits key/value-table sizing; long metric names compete with excessive empty space. | Separate data tables, key/value lists and diffs. Give selection columns explicit compact widths and text fields their own sizing rules. |
| 1 | `base.html` exposes archive/unarchive, hide/unhide, live-only, delete, metadata assignment, storage, Show and Clear together (plus optional WebView). Selection persists globally in localStorage. | A routine selection creates a wall of competing actions, including mutually exclusive actions. Previously selected, invisible metrics can still be affected. | Scope ordinary selection to the current task. Show total and out-of-filter counts, one task-specific primary action and a More menu. Preserve selection across pagination; require an explicit choice to carry it to another task. |
| 1 | `metric_detail.html` links only to the source landing page; `source_detail.html` displays generic groups and JSON previews. `taxonomy.go` still writes ordinary metadata directly. | The central task, correcting a metric at its source, has no reliable path to the responsible configuration item. | Add producer resolution and a source-specific mapping to the metric definition. Show the producer next to source-owned fields. If mapping/editing is unsupported, open the source and explain the limitation; do not invent a generic metadata write path. |
| 2 | `changes.html` opens a preview modal, then replaces it with a result modal requiring Done. Review leads with document paths and field diffs. | Every action requires repeated context switches; the operational effect is buried in a technical diff. | Use one review step with a plain-language summary, affected metrics/clients, skipped items and activation choice. Expand technical diffs on demand. Refresh the origin view and keep a persistent inline result with audit link. Partial failure stays visible. |
| 2 | `client_detail.html` starts with Delete client and discovery JSON. Source detail shows all groups, backups and a large raw editor; `clients.html` always gives half the view to a dependency wheel and places client creation above the list. | Rare operations and diagnostics dominate normal inspection and editing. | Use one client page with Overview, Metrics, Configuration and History. Put Create behind a clear action, topology in a separate view, raw JSON under Advanced, and destructive actions in a labelled menu. |
| 2 | Navigation has a CSS rule for `aria-current` but no template/JS sets it. The metric backlink discards the previous query. HTMX fragment rendering omits the page title. Client search replaces its own input after 250 ms without an ID for focus preservation. | Orientation and continuity are weak; search/editing can be interrupted and returning to the list loses context. | Update active navigation, document title and page focus; retain query, page, scroll and draft state. Keep search controls outside the replaced results fragment. Add unsaved-change handling. |
| 2 | Dialogs lack a labelled focus destination, focus containment and focus restoration. Escape only closes modals containing a form or selection list. Inputs globally use `outline:none`. | Keyboard operation is unreliable; result dialogs behave differently from edit dialogs. | Adopt one accessible dialog implementation, retain visible focus, handle Escape consistently where dismissal is allowed, and announce inline results. |

The main issue is task structure and continuity. A typography and spacing
pass helps once the primary workflows are coherent; new colours alone will
not resolve the problems above. HTMX and server-rendered Go templates can
support the proposed flows without a framework migration.

## Proposed information architecture

| Primary area | Contains |
| --- | --- |
| Metrics | Search/results, metric inspection, metadata coverage as a view, actions on the current selection |
| Clients | Sources, transformers, databases and sinks; one detail-page structure with type-specific configuration |
| Operations | Health findings and proposals/Inbox; rules as a related configuration view |
| Changes | Audit history, results and rollback |

Persistence is an action on selected metrics or a database's configuration.
A derived metric is created/edited in its transformer's context. Metadata
quality is a way to inspect metrics and navigate to the responsible producer.
The administrative exceptions remain those in
[Metadata ownership](../architecture/metadata-ownership.md).

## First complete workflow to build

1. Search for a metric. Results are the dominant content; ordinary filtering
   does not replace the input being edited.
2. Open its detail panel while preserving the result list, filters and scroll.
   Show name, description, unit, lifecycle, source and relevant issues first.
3. Choose **Edit at source**. Resolve the metric to its actual source-side
   definition and carry the original metric context into the editor. Generated
   values may require changes to source configuration or implementation;
   unsupported fields must not become arbitrary input boxes.
4. Edit supported fields. Review names the affected source and metrics and
   shows what changes. Activation is explicit: save only or save and
   reconfigure, where supported. Keep the existing revision checks and backups.
5. Apply and return to the original context. Distinguish configuration saved,
   reconfigure accepted and metadata redeclared/observed; a successful RPC
   alone does not prove that the new metadata is visible. Show partial failure
   and provide an appropriate retry or history link without losing edits.

A separate in-conversation concept demonstrates this path using synthetic
metrics. Its source editor is an interaction proposal, not evidence of a
working source-to-config mapping or a connection to real data.

## Implementation order and acceptance criteria

**First: layout and navigation repairs.** Fix the table/checkbox rules, active
navigation, search focus, meaningful titles and contextual back links.
Reduce repeated actions and separate raw configuration from normal views.
At 1280×800, a representative populated metric catalog should show results
without scrolling past a wall of filters. Verify 1024px and narrow layouts;
long metric names must not push essential controls out of reach.

**Second: the metric-to-source workflow.** Implement one real source type
end to end, including unambiguous metric/config mapping, ownership, preview,
reconfiguration and observed redeclaration. A user can correct a supported
metric field without manually searching an entire source JSON document and
can return to the same result list. Unsupported mappings are explicit.

**Third: apply the structure throughout.** Unify client/source detail views,
move Workshop actions into their object context, integrate health and Inbox
under Operations, and make selection scope and change outcomes consistent.

Validate with representative large catalogs and source configurations, not
only empty pages. Walk through finding a metric, correcting it at the source,
assigning a set to a database and diagnosing a silent source. Check keyboard
navigation, loading/failure/empty states, stale revisions, partial writes,
and multi-page selections. Measure task completion and interaction latency
before setting numerical performance targets.

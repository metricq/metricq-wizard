# Sources

**Sources** in the sidebar lists the clients whose token starts with `source-`
(`/clients?kind=source`). Opening one shows its **workbench**
(`/sources/<token>`).

## Workbench

The header shows whether the source answers discovery, its type, host and
version, and a link to its metrics in the catalog. *Store its metrics…* opens
[Store & combine](metric-workshop.md) with all its metrics loaded;
*Reconfigure* sends the stored configuration to the running source.

The page is one view without tabs. On the left are the source's items
(devices, paths or channels) with a filter and the number of configured
metrics; on the right the selected item's metrics. The item's own settings
are folded below its metrics (open when the plugin has no metric table), and
*Remove …* is at the end of that form.

Below, under *Source*, folded sections hold what is needed rarely:

| Section | Content |
| --- | --- |
| *Global settings* | the settings of the whole source as a form |
| *Raw configuration* | the configuration as JSON (loaded when opened) |
| *History and backups* | changes of this source (loaded when opened), configuration backups with comparison and restore |
| *Discovery data* | the source's last discovery answer |
| *Delete this source* | deletes configuration and discovery entry after review |

The selected item is part of the URL (`/sources/<token>?item=<id>`), so a
device or path can be linked directly. *+ Add* opens the form for a new item.

Every save opens the [review](changes.md) first: the diff of the configuration,
a reason, and whether to reconfigure the source afterwards. Settings forms
detect if the configuration was changed by someone else since it was loaded.

### Metrics of an item

When an item is selected, the wizard asks it which metrics it offers and shows
them with the configured ones checked. Each row shows the metric name the
source will declare (linked to the metric), plugin-specific columns, and inputs
for editable values such as the BACnet interval or the HTTP unit. Rows that are
configured but no longer offered are marked *not offered*. The filter narrows
the table; the header checkbox selects or deselects all visible rows.
*Review selection…* writes exactly the checked metrics. *Rediscover* asks again.

The wizard only asks a source that answered the last discovery; for a silent
source it shows the configured metrics with a note instead of waiting for a
timeout.

## Plugins

How a configuration maps to items, forms and metrics depends on the source
type. This was the job of the legacy wizard's Python plugins
(`metricq-wizard-plugin-source-*`); the new wizard implements them in Go
(`plugins.go`, `plugin_*.go`), without per-user editing sessions: plugins only
change a copy of the configuration, and every change goes through review,
backup and the change record.

The plugin is chosen by the configuration's `type` (or, without a type, by the
token and the configuration's shape).

| Plugin | Type | Item | Metrics |
| --- | --- | --- | --- |
| HTTP | `source-http` | host and path | The wizard fetches the path (HTTPS, or HTTP for `insecure` hosts; basic auth if configured) and offers every **numeric leaf** of the JSON answer, nested ones as dotted paths (`object_totals.queues`), with its current value. A selected value becomes the metric `<names>.<json path>` (key = JSON path, `plugin: json`, `json_path: $.<json path>`); unit and description are editable. Metrics that stay selected keep their other fields (interval, plugin parameters). Host, prefix and login are shared by all paths of a host. |
| BACnet | `source-bacnet` | device (by IP) | The running source is asked with `source_bacnet.get_object_list_with_info`; names come from the device's metric name template (`$objectName`) and description template. Selected objects are written as `objectGroups`, one per object type and interval, with instance ranges packed (`1-3,7`). *+ Add* lists devices advertised on the network (`source_bacnet.get_advertised_devices`) that are not configured yet. Global settings: reader address and identifier, device name filter, discovered object types, name and description substitutions. |
| LMG | `source-lmgd` | channel | The quantities the configured measurement mode offers (`cycle`: min/max/crest, apparent and reactive power, phi; `gapless`: wide and narrow band). Global settings include the measurement mode, sampling rate and connection; raising the number of channels adds empty channels. |
| SNMP | `source-snmp` (or a configuration with `snmp_object_collections`) | host (by address) | A host declares `<default_prefix>.<infix>.<suffix>` for every object of its **object collections**, so its metric table lists the collections (number of objects, the names they declare) and the selection is the host's `objects` list. A host without its own list reads `default_object_collections`; saving a selection gives it one. Host form: infix, description, community and interval (empty: the defaults). Global settings: prefix, community, interval, default collections, additional metadata attributes, worker processes. The collections themselves (OID → suffix, short description, multiplier, …) are edited in the raw configuration. **Open source configuration** finds the host by the exact name. |
| Modbus | `source-modbus` (or a token with `modbus` and a list of hosts) | host entry (host list, name prefixes, slave ID) | Modbus devices do not describe their registers, so the table lists the **configured registers** per query group with editable address, unit and description; deselected registers are removed, and groups left empty with them (a host keeps at least one register). New registers are added in the host form's query groups (JSON), which are checked as the source's configuration model requires: at least one group, each with registers that have an integer address. A plain number as global interval is stored as a number (strings are durations such as `100ms`). |
| Prometheus | `source-prometheus` (or a token with `prometheus` and an object of hosts) | exporter (by URL) | The wizard reads the exporter's text exposition and offers its **gauge** families (the only type the source reads) with the first series and the number of series. A selected family becomes `<prefix>.<exporter prefix>.<suffix>`; suffix (default: the family name), label selectors (`label=value, …`, the source takes the first matching series), unit and description (default: the HELP text) are editable. Two families of one exporter cannot share a suffix. The exporter URL may contain basic-auth credentials: the form edits URL, user and password separately (an empty password keeps the current one), and lists, item ids and error messages never show the password. Intervals are Go durations (`10s`). |
| generic | anything else | every entry of a top-level list, and of a top-level object whose values are all objects (and always `devices`) | none; an entry is edited as JSON. Global settings are the configuration's top-level strings, numbers and booleans. |

A source type without a dedicated plugin can always be edited generically or
as raw JSON. A new plugin implements the `sourcePlugin` interface
(`plugins.go`): items, item form, saving and removing an item, metric
discovery and selection, global form and saving it.

## Editing a metric definition

**Edit at source** on a metric opens `/metrics/<name>/definition`. The first
supported mapping is `source-http`: a metric named `<host names>.<metric key>`
maps to `hosts[i].metrics[key]`. Both `hosts` and `names` must be single literal
values (or single-element lists), and the metric must map uniquely. Grouped
hosts, expanded names, ambiguous definitions and other source types show an
explanation and a link to the source configuration instead of an editor.

The editor changes only the metric's **description** and **unit** in the
configuration. It shows the host description that the source prepends. Rate
and interval still come from the sampling configuration. Clearing an existing
unit is rejected: this source omits empty units from declarations, and the
manager would retain the previous value.

Review shows the configuration diff. Applying checks the configuration revision
and producing source, backs up the configuration and reconfigures the source
by default. The result distinguishes saved configuration, failed or unrequested
reconfiguration, and matching declared metadata. The check reads metadata once
after a successful RPC; a pending result requires inspecting the metric again.
It does not poll or treat RPC acceptance as proof of a matching declaration.

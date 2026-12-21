# Sources

**Sources** in the sidebar lists the clients whose token starts with `source-`
(`/clients?kind=source`). Opening one shows its **workbench**
(`/sources/<token>`).

## Workbench

The header shows whether the source answers discovery, its type, host and
version. Below it, **Its metrics** counts the metrics naming the source in
their metadata — declared, undecided, stored, live only (loaded after the
page, `/sources/<token>/declared`); each count opens Metrics filtered to
them, where they can be selected and stored, marked live-only or combined.
If some are undecided, a line says how to store them. A metricq-manager
without the catalog reports no totals: then only a link to the list is
shown. *Store its metrics…* opens
[Store & combine](metric-workshop.md) with all its metrics loaded;
*Show in topology* opens the [topology](clients.md#dependency-topology)
filtered to the source and everything downstream of it;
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
source will declare (linked to the metric page only if MetricQ already knows
the metric), plugin-specific columns, and inputs for editable values such as
the BACnet interval or the HTTP unit. Values in these columns (the HTTP
*Value at endpoint*, OpenBMC sensor values) are read by the wizard directly
from the device for the selection; they are not data in MetricQ. Rows that are
configured but no longer offered are marked *not offered*. The filter narrows
the table; the header checkbox selects or deselects all visible rows, and a
click anywhere in a row outside its inputs toggles that row.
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
| HTTP | `source-http` | host and path | The wizard fetches the path from the first host of the entry (HTTPS, or HTTP for `insecure` hosts; any certificate with `verify_ssl: false`) and logs in as the source does: `basic`, `cookie` (POST of `{"data": [user, password]}` to `login_path`, then the session cookie) or `redfish` (session at `/redfish/v1/SessionService/Sessions`, then `X-Auth-Token`; the wizard closes its session again). It offers every **numeric leaf** of the JSON answer, nested ones as dotted paths (`object_totals.queues`) and list elements with their index (`PowerControl[0].PowerConsumedWatts`, as in Redfish answers), with its current value; keys a plain JSON path cannot name (`Members@odata.count`) are left out. A selected value becomes the metric `<names>.<key>` with the JSON path as key, list indices as name parts (`PowerControl.0.PowerConsumedWatts`; `plugin: json`, `json_path: $.<json path>`); unit and description are editable. Metrics that stay selected keep their other fields (interval, plugin parameters). The source's other parse plugins: **openbmc** metrics (one sensor path each, `Value·10^Scale`) of a host form one item, the path `/xyz/openbmc_project/sensors/enumerate`; the wizard lists all sensors from it with their current value and suggests the unit (`degC`, `W`, `rpm`, …); a selected sensor becomes `<names>.<sensor path below /xyz/openbmc_project/sensors/ with dots>` (`power.total_power`). A path that answers with an HTML page of `key=value;` pairs is read with **sidecooler**: every pair is offered with a data type (`number`, `absolute`, `absolute_kilo`, `state` = 1 for `Yes`; `state` is suggested for non-numbers) and becomes `<names>.<key>` with `plugin_params: {key, data_type}`. A path keeps the plugin of its configured metrics; a new one is read with `json` if it answers with JSON. Host, prefix, description, login and TLS settings are shared by all paths of a host; the form checks that a login has user and password (and a cookie login its path) and that host and name lists have the same length. |
| BACnet | `source-bacnet` | device (by IP) | The running source is asked with `source_bacnet.get_object_list_with_info`; names are built as the source builds them: the object's vendor-specific address (property 3000) or name, replaced as a whole by the *name mapping*, then the *name substitutions* one after another in their stored order (also for `$deviceName`, asked with `source_bacnet.get_device_name_from_ip`), filled into the device's metric name template (`$objectName`); descriptions get the *description substitutions* after their template. The settings form shows the substitutions in stored order; saving keeps that order and appends new entries. Selected objects are written as `objectGroups`, one per object type and interval, with instance ranges packed (`1-3,7`). *+ Add* lists devices advertised on the network (`source_bacnet.get_advertised_devices`) that are not configured yet. Global settings: reader address and identifier, device name filter, discovered object types, name mapping, name and description substitutions. |
| LMG | `source-lmgd` | channel | The quantities the configured measurement mode offers (`cycle`: min/max/crest, apparent and reactive power, phi; `gapless`: wide and narrow band). Global settings include the measurement mode, sampling rate and connection; raising the number of channels adds empty channels. |
| SNMP | `source-snmp` (or a configuration with `snmp_object_collections`) | object collection and host (by address), listed in two groups | A host declares `<default_prefix>.<infix>.<suffix>` for every object of its **object collections**, so its metric table lists the collections (number of objects, the names they declare) and the selection is the host's `objects` list. A host without its own list reads `default_object_collections`; saving a selection gives it one. Host form: infix, description, community and interval (empty: the defaults). A **collection**'s table lists its objects by OID with editable suffix, short description, multiplier, interval and the `additional_metric_attributes` (e.g. `unit`). Above it, *Queried by* links the hosts using the collection, since a change applies to all of them. An unticked object is struck through and marked *removed on save*; the last row of the table adds an object (OID and its fields; the filter never hides it), saved with the other changes by *Review changes…*. Next to *Queried by*, *Rename…* renames the collection and every reference to it (hosts, default collections), and *Remove…* removes it. A collection has no settings block and no *Rediscover*: it is configuration only. Its form renames it (hosts and default collections follow) and adds an object (OID, stored with a leading dot as the source matches answers, suffix, short description, multiplier, interval). Suffixes are unique within a collection; a collection in use cannot be removed. *+ Add* creates a host or a collection. Global settings: prefix, community, interval, default collections (must exist), additional metadata attributes, worker processes. **Open source configuration** finds the host by the exact name. |
| IPMI | `source-ipmi` (or a configuration with `ipmi_hosts`) | host group (host list, name prefixes, user, password) | The source runs `ipmi-sensors` itself, so the wizard cannot list what a BMC offers: the table lists the **configured sensors** (metric key → ipmi-sensors record names) with editable records (`a | b` for several), unit, description and offset; deselected sensors are removed. New sensors are added in the host group's sensors (JSON). The form checks what the source checks when it starts: as many names as hosts (host lists like `node[001-200]` are expanded), and per sensor one record name, or as many as its source-side plugin needs (`hyc_tenant`, `power_supply`: 4). An empty password keeps the current one; a host list that only changes its form (list or comma-separated) is kept as it was. Global settings: default interval, status log interval, `ipmi-sensors` command and parameters. **Open source configuration** finds the host group by the expanded name. |
| Modbus | `source-modbus` (or a token with `modbus` and a list of hosts) | host entry (host list, name prefixes, slave ID) | Modbus devices do not describe their registers, so the table lists the **configured registers** per query group with editable address, unit and description; deselected registers are removed, and groups left empty with them (a host keeps at least one register). New registers are added in the host form's query groups (JSON), which are checked as the source's configuration model requires: at least one group, each with registers that have an integer address, and as many names as hosts. A plain number as global interval is stored as a number (strings are durations such as `100ms`). |
| NSCA | a configuration with `checks` and a token containing `nsca` (or `nsca`, `checkmk`, `reporting_host`) | check (by service name) | A sink, not a source: see [NSCA sinks](#nsca-sinks). |
| generic | anything else | every entry of a top-level list, and of a top-level object whose values are all objects (and always `devices`) | none; an entry is edited as JSON. Global settings are the configuration's top-level strings, numbers and booleans. |

A source type without a dedicated plugin can always be edited generically or
as raw JSON. A new plugin implements the `sourcePlugin` interface
(`plugins.go`): items, item form, saving and removing an item, metric
discovery and selection, global form and saving it.

### NSCA sinks

`metricq-sink-nsca` reports passive checks to Centreon/Nagios (via
`send_nsca`) or as Checkmk local checks. Its configuration is edited in the
same workbench, opened from its client page `/clients/<token>` (the sidebar
marks *All clients*, the crumb leads there; *Store its metrics* and *Its
metrics* are left out, since a sink declares nothing).

- **Items** are the checks, by service name, with a summary of their ranges
  and timeout (`warn >48 · crit >64 · timeout 900s`) and the number of metrics.
- **Metrics** are the check's configured metrics: nothing is discovered, so
  there is no *Rediscover*. Unticked metrics are removed from the check; new
  ones are entered by name (one per line) above the table and appended. A
  metric MetricQ has no metadata for is marked *not declared*, with a count
  above the table: the check waits for its values in vain. A column
  *Override* shows which entry of the global `ignored_metrics` silences a
  metric. A check keeps at least one metric.
- **Check form**: service name (renaming moves the check; no spaces or
  semicolons), timeout, warning and critical ranges (checked as the sink
  requires: critical below ≤ warning below < warning above ≤ critical above),
  ignored values, resend interval, debounce window, transition postprocessing
  (`debounce`, `ignore_short_transitions` with a minimum duration,
  `soft_fail` with a maximum fail count) and the check's Python plugins as
  JSON. Durations are checked as metricq parses them (`30s`, `5min`, `1.5 h`;
  a number alone means seconds). Keys the form does not know are kept. A new
  check also takes its first metrics.
- **Global settings**: reporting host, default resend interval, NSCA host,
  port, `send_nsca` executable and configuration file (the `nsca` section is
  written only when one of them is set; production sinks often get the host
  on their command line), Checkmk directory and maximum age, and the
  override `ignored_metrics` (metric names or prefixes ending in `.*`).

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

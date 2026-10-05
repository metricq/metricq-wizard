# Sources

The Sources entry (`/sources`) redirects to `/clients?kind=source`, showing
clients whose token starts with `source-`. A source page offers everything the [client page](clients.md#client-page)
offers, plus a structured editor for the parts of the configuration.

## Generic configuration editor

Source configurations usually consist of a few global settings and one list or
map of entries (hosts, devices, channels, …). Outside the specific metric editor below, the wizard derives its generic
editor from the document:

- every top-level **array** becomes a list of *configuration items*, edited by
  index (`/sources/<token>/items/<group>/<index>`);
- every top-level **object whose values are all objects** (and always the key
  `devices`) becomes a list of *keyed configuration items*
  (`/sources/<token>/map-items/<group>/<key>`). The `metrics` map is excluded.

Each item is shown as a JSON preview with *Edit →*; each group has an *Add
item* form. Global settings are edited in the raw configuration. Every item
change backs up the whole document first.

Every item change, the raw editor and the helpers below open the
[review](changes.md) before anything is written. *Save & reconfigure*
preselects reconfiguring the source. Item editors detect if the item was changed
by someone else since it was loaded.

!!! info "No source plugins"
    The legacy wizard loaded one Python plugin per source type, which generated
    forms and could talk to the source. These plugins are deliberately not
    ported; generic configuration editing remains available alongside the limited
    HTTP metric editor.

## Source-specific helpers

A few helpers for common source types exist in the current code. They work on
the same configuration document and do not need anything installed.

| Source type | Helper |
| --- | --- |
| `source-bacnet` | *Discover advertised devices* calls `source_bacnet.get_advertised_devices` on the running source and suggests a device entry. *Discover objects* for a device IP calls `source_bacnet.get_object_list_with_info`; the selected objects and their intervals are written as `objectGroups` of that device (which must already exist in `devices`). |
| `source-http` | Per host and path, *Discover metrics* fetches the configured URL from the wizard (HTTPS unless the host is `insecure`, optional basic auth) and lists the top-level keys of the JSON response. Selected keys become metrics `<names>.<key>` with the `json` plugin and `json_path: $.<key>`. |
| `source-lmgd` | Per channel, *Metrics →* offers the metrics available in the configured measurement mode (`cycle`, `gapless`, …) and writes the selection to `channels[i].metrics`. |

Whether these helpers stay, become generic, or move elsewhere is an open
question; see [Open work](../roadmap/open-work.md#undecided).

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

Source pages use **Metrics**, **Configuration** and **History** tabs. Raw JSON
and backups are collapsed under their respective tabs.

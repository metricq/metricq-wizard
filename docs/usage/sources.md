# Sources

The Sources page (`/sources`) lists the configurations whose token starts with
`source-`. A source page offers everything the [client page](clients.md#client-page)
offers, plus a structured editor for the parts of the configuration.

## Generic configuration editor

Source configurations usually consist of a few global settings and one list or
map of entries (hosts, devices, channels, …). The wizard does not know the
schema of any source; it derives the editor from the document:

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
    ported; the generic editor is the intended way to configure sources.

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

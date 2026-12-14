# Concept: configuration preview by the source

Status: **concept, not implemented.** Nothing here exists in MetricQ clients
or in the wizard yet; the current behaviour is described in
[Sources](../usage/sources.md).

## Problem

The source workbench shows what a configuration item offers — the JSON
values of an HTTP path, the objects of a BACnet device — so that metrics can
be selected instead of typed. Today this information is obtained in two
different ways:

| Source type | How the workbench learns what is offered |
|---|---|
| HTTP | The **wizard** fetches the path itself, logging in like the source (`fetchHTTP`). |
| BACnet | The **source** answers RPCs of its own (`source_bacnet.get_advertised_devices`, `get_device_name_from_ip`, `get_object_list_with_info`). |
| SNMP, IPMI, Modbus, LMG, … | Nothing: the workbench only edits the configuration. |

The direct fetch does not work in production: sources run in the networks of
the devices they read and pass the firewalls there; the wizard does not, and
should not need to. Source-specific RPCs like BACnet's work, but each source
type would need its own set and the wizard a plugin that speaks it.

## Proposal

One RPC that every source can answer, independent of its type: the wizard
sends a **draft configuration** (or one item of it), the source answers
**which metrics this configuration would produce**, with their metadata and
one current value each — without applying the configuration and without
declaring or sending anything.

```text
wizard  ──RPC config.preview {config, item?}──▶  source (in the device network)
wizard  ◀── {metrics: {name: {metadata…, value, error?}}, offered?, errors} ──
```

- **Request**: `config` — the configuration document as it would be sent with
  `config`, typically the saved one with the edited item; `item` — optionally
  the key of the item to preview, so a source with hundreds of devices only
  reads one.
- **Response**:
    - `metrics`: the metrics the configuration produces, keyed by name, each
      with the metadata the source would declare and the value it reads right
      now (or an `error` for this metric).
    - `offered` (optional): what the item could produce beyond the
      configuration — the candidates the workbench offers for selection (all
      numeric JSON leaves of an HTTP path, all objects of a BACnet device).
      Each entry carries the configuration fragment that would select it.
    - `errors`: problems with the configuration as a whole (unreachable host,
      login failed, invalid field), in the source's words.
- The source uses its own network access, logins and parsing; the preview is
  exactly what it would do with the configuration, so what the workbench
  shows is what will be declared.

### In the client libraries

The handler belongs in the source base classes (metricq-python `Source`,
metricq-cpp), not in each source: the base class answers `config.preview` by
calling one overridable method — "what would this configuration produce" —
and answers *not supported* if a source does not implement it. Sources that
build their metric list from the configuration anyway (most do, in their
`config` handler) can reuse that code without starting their read loops.

This is a client protocol extension, which the [vision](vision.md) allows
only case by case: it is optional for every source and needed by no one but
the wizard; sources without it keep working, the workbench then edits their
configuration without a preview.

### In the wizard

- The workbench asks the running source for `config.preview` and shows its
  answer; the plugins (`plugin_*.go`) keep the source-specific *editing*
  (forms, how a selection is written into the configuration) but no longer
  read devices.
- The direct HTTP fetch and BACnet's own RPCs are replaced by the preview
  once the sources support it.
- The review of a change can show the preview of the new configuration: the
  metrics that will appear, disappear or change, before *Reconfigure*.

## Limits and open questions

- **The source must run.** A source that was never started (a new
  configuration) offers no preview; the workbench says so and allows editing
  without it.
- **Load and time**: a preview of a large item (a BACnet device with
  thousands of objects) takes as long as reading it; the RPC needs a timeout
  and the item parameter, maybe paging of `offered`.
- **Secrets**: the draft configuration contains credentials; it travels the
  same way as the `config` RPC, so no new exposure, but the answer must not
  echo them.
- **Naming**: `config.preview` vs. a name in the style of existing RPCs
  (`config`, `discover`); to be decided with the client libraries.
- **`offered` format**: how a candidate describes the configuration fragment
  that selects it generically enough for HTTP paths, BACnet objects and SNMP
  OIDs.

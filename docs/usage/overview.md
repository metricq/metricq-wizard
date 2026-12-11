# Overview and navigation

## Navigation

The sidebar on the left is the only navigation. It groups the pages by what
they are about:

| Group | Pages |
| --- | --- |
| — | **Overview** (start page) |
| Metrics | **Catalog** ([Metric Library](metric-library.md)), **Metadata quality** ([Metadata](metadata.md)), **Store & combine** ([Metric Workshop](metric-workshop.md)) |
| Clients | **Sources** ([workbench per source](sources.md)), **Databases**, **All clients** ([Clients](clients.md)), **Topology** |
| Operations | **Health** ([Cluster Health](cluster-health.md)), **Proposals** and **Rules** ([Inbox and rules](inbox.md)), **Changes** ([Changes and rollback](changes.md)) |

The search field at the top of the sidebar searches metrics from every page;
`/` focuses it. Red badges show open health errors (*Health*) and configured
clients that do not answer (*All clients*); they refresh every minute. On
narrow screens the sidebar opens with the ☰ button.

While metrics are selected, a dark bar floats at the bottom of the window with
the actions for the selection ([Selection](metric-library.md#selection)).

## Overview

The start page (`/`) answers whether everything is fine and, if not, where to
look:

- **Metrics**: all declared metrics.
- **Undecided**: metrics that are neither stored nor live-only; opens the
  catalog filtered to them.
- **Clients**: answering of all known clients; the number of configured
  clients that did not answer the last discovery.
- **Health**: open errors, warnings and info issues of the last scan.

The coloured edge of a tile is green when nothing needs doing, amber for
undecided metrics or warnings, and red for errors or silent clients.

**Needs attention** lists the configured clients that do not answer and the
error issues of the last health scan, each with its
[explanation](cluster-health.md#issues) and a link to the metric or client;
the first twelve are shown. **Latest changes** lists the last six changes.
*Scan now* starts a health scan.

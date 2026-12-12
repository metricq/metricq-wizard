# Metric lifecycle

A metric's lifecycle state is stored in its `metadata` document. The UI
calls it **History** (badges, tabs, filters; URL parameter `history=`):

| History | `history=` | `historic` field | Meaning |
| --- | --- | --- | --- |
| Undecided | `undecided` | missing | a source declared the metric; nobody decided whether it is stored |
| Live only | `live` | `false` | deliberately not stored in any database |
| Stored | `stored` | `true` | stored by a database; set by the manager when the database subscribes |

The manager calls these states `undecided`, `live` and `historic`; the rest
of this page uses its terms.

Independently of that, a metric can be **archived** (`archived` timestamp:
no new data is expected) and **hidden** (`hidden: true`: excluded from
`not_hidden` listings of the manager).

```mermaid
stateDiagram-v2
  [*] --> undecided: source declares metric
  undecided --> live_only: Mark live-only
  undecided --> historic: added to db-* config,<br/>database subscribes
  live_only --> historic: added to db-* config,<br/>database subscribes
  undecided --> [*]: Delete metadata
  live_only --> [*]: Delete metadata
  historic --> historic: archive / unarchive / hide / unhide
```

## Rules enforced by the wizard

- **Historic metrics stay historic.** They cannot be marked live-only and their
  metadata cannot be deleted. Deleting the metadata of a persisted metric
  would make its stored data unreachable through the manager.
- **Configured metrics are treated as historic.** *Mark live-only* and
  *Delete* also refuse metrics listed in any `db-*` configuration, even if the
  database has not subscribed yet.
- **The workshop does not touch historic metrics.** Their rows are read-only.
- **Archiving keeps the first timestamp.** Archiving an archived metric does
  not change `archived`.

These rules are checked per metric; a bulk action changes the allowed metrics
and reports the others.

## What the wizard does not do

- Remove a metric from a database configuration or move it to another
  database.
- Delete stored data.
- Rename a metric.

Each of these needs coordinated changes in a database and the metadata and is
listed in [Open work](../roadmap/open-work.md).

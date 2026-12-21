# Storing and combined metrics

## Loading metrics

**Store metrics** (`/workshop`) persists metrics in a database. It has no
sidebar entry: it is opened by *Store in database…* in the selection bar (with
the selection loaded) and by *Store its metrics…* on a source page. Storing is
a sequence of three numbered sections on one page. Step 1, *Which metrics?*,
is one line:

| Option | Metrics |
| --- | --- |
| *My selection (n)* | the current [selection](metric-library.md#selection) |
| *or all of a source…* | every metric whose `source` is the chosen source |
| *or a combinator…* | all metrics listed in the chosen `transformer-*` configuration |

The loaded view is part of the URL (`/workshop?load=source|transformer&load_id=…`)
and can be bookmarked.

A source or configuration loads at most 2,000 metrics (the first by name),
since every metric is a form row; the page says so and how to narrow down:
select the others in [Metrics](metric-library.md) (for example under
*Undecided*) and choose *Store in database…*.

## Persisting metrics in a database

Step 2, *Check the intervals*, shows the loaded metrics with how many can
still be stored and how many are already stored. Stored metrics are locked
(a lock instead of a checkbox) and show their database and intervals as
text: the database keeps their data in these intervals, and moving them would
leave their history behind. If every loaded metric is stored, a notice says
so and links the undecided metrics (of the loaded source) in Metrics; the
interval inputs, *hide stored* and the header checkbox are then left out.
The filter narrows
the table, *hide stored* hides the locked rows, and the header checkbox checks
or unchecks all visible rows that can be stored; a click anywhere in a row
outside its inputs toggles that row. Each row shows the metric
with its source below (and, when stored, the database), the declared rate, and
the editable intervals *Finest* (`interval_min`), *Coarsest* (`interval_max`)
and *Factor* (`interval_factor`). Intervals are written exactly and short,
with whole days first: `400ms`, `6m40s`, `4d15h6m40s`. The fields accept the
same form (days, then a Go duration, e.g. `7d`, `1d12h`, `90s`); an invalid
value is marked red while typing and rejected by the review.
Step 3 follows the table: choose the
database, keep *Reconfigure the database afterwards*, and *Review…*.

Default intervals for metrics that are not yet stored follow the legacy wizard:

- `interval_min = 40 s / rate` (at least 1 ms, truncated to ms); `1s` when the
  rate is unknown (then `interval_max` is `1d3h46m40s`),
- `interval_max = interval_min · 10ⁿ`, the first value of at least one day,
- `interval_factor = 10`.

Choose a database, keep the wanted rows checked and press *Save database
settings*. For each checked metric the wizard writes

```json
"<metric>": {"mode": "RW", "interval_min": <ns>, "interval_max": <ns>, "interval_factor": <int>}
```

into the `metrics` map of the database configuration, after
[review and backup](changes.md). The review shows each new entry and every
existing entry that is overwritten. Intervals use Go duration syntax (`100ms`, `40s`,
`24h`). The input is validated: the factor must be an integer greater than 1,
`interval_max ≥ interval_min`, and `interval_min` (in ns) must be divisible by
the factor.

With *Reconfigure afterwards* (preselected in the review), the database
receives its new configuration immediately and its answer is shown; otherwise it is applied the next time the database is
reconfigured or restarted. Once the database subscribes, the manager marks the
metrics `historic: true`.

Historic metrics are shown but their checkbox and inputs are disabled, and the
server enforces this for every route (this page and the JSON API): metrics that are already persisted (historic), configured in another
database, or without metadata are skipped, and the review lists them with the
reason. Moving metrics between databases is a different operation
([Open work](../roadmap/open-work.md#phase-7-lifecycle-operations)). An
existing entry of a not-yet-historic metric in the selected database is
overwritten; the review shows the old and new intervals.

Databases whose `metrics` is a list of names (the manager accepts this form)
carry no intervals; assigning metrics to them is refused, and their
configuration has to be edited directly.

## Combined metrics

Combined (derived) metrics are defined by a transformer such as
`metricq-combinator` or `metricq-gombinator`, which also declares them; their
definition, including unit and description, therefore lives in the
transformer's configuration ([Metadata ownership](../architecture/metadata-ownership.md)).

**Combined** in the sidebar (`/combined`) lists every `transformer-*` configuration with the
metrics in its `metrics` map: name, how it is computed in short (*sum of 2
metrics*, *a − b*), unit, worker state and a link to its
[trace](metric-library.md#trace). *+ New combined metric* in the page head
(with several combinators it first asks in which one) or a click on a
metric opens the editor (`/workshop/combinators/<token>/<metric>`).

Each combinator loads its table separately (`/combined/<token>`), so the
worker states are requested in parallel and an unreachable combinator
(3 s timeout) delays only its own table. A table shows 50 metrics per page,
sorted by name. One [filter bar](overview.md#filter-bar) above all
combinators filters every table: *Filter combined metrics…* (all words must
occur in the name) and the tabs *All / With problems* (no worker or a worker
error, if the worker state is known). The filter is kept in the URL
(`/combined?q=&problems=1`).

### Creating from a selection

Select the inputs in the [Metric Library](metric-library.md#selection) and
choose **Combine…** in the selection bar. Choose the combinator, the operation
and the new metric's name, optionally unit and description:

| Operation | Expression |
| --- | --- |
| sum, minimum, maximum | `{"operation": "sum", "inputs": [...]}` over all selected metrics |
| average | `{"operation": "/", "left": {"operation": "sum", "inputs": [...]}, "right": <count>}` |
| a + b, a − b, a × b, a ÷ b | `{"operation": "-", "left": a, "right": b}` for exactly two metrics (in name order) |

### Editing

The expression is a tree of operations whose leaves are metric names or
numbers, in the format both combinators read:

| Operation | Fields |
| --- | --- |
| `+`, `-`, `*`, `/` | `left`, `right` |
| `sum`, `min`, `max` | `inputs` (at least one) |
| `throttle` | `input`, `cooldown_period` (duration such as `10s`) |

```json
"<metric>": {"expression": {"operation": "sum", "inputs": ["a.power", "b.power"]},
             "metadata": {"unit": "W", "description": "total power"}}
```

*Unit* and *Description* are stored in the entry's `metadata`; an empty field
removes the key. If no unit is given and all inputs have the same unit, the
combinator derives it. Other fields of the entry (`chunk_size`, further
`metadata` keys) are kept.

### Review

Saving checks the expression (operands, inputs, durations, known operations)
and refuses a metric that uses itself as an input or whose name is already
produced by another source. The [review](changes.md) additionally

- warns about inputs without metadata and about inputs with different units,
- notes the unit the combinator will derive,
- previews the result: with the last stored values of all inputs (historic
  inputs only) it shows the value the expression would produce now.

Saving an existing metric requires the hash of the entry as it was loaded
([concurrent edits](changes.md#concurrent-edits)). Reconfiguring the
transformer is preselected.

### Worker status

`metricq-gombinator` runs one worker per combined metric and reports their
state at `/debug/state` of its observation address. With
`WIZARD_COMBINATOR_STATE` (`token=http://host:8080,…`), the panel marks each
metric as *running*, *waiting* (inputs without data) or *error*, and *no
worker* for configured metrics the combinator does not run (not reconfigured
yet). The editor shows last input and output, pending events, the inputs it
waits for and the last error. The [health scan](cluster-health.md#combined-metrics)
reports these problems as issues.

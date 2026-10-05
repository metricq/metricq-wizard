# Metric Workshop

The Metric Workshop (`/workshop`) is where metrics are persisted in databases
and combined into new metrics.

## Loading metrics

Metrics are chosen in the [Metric Library](metric-library.md#selection) and
loaded here:

| Source | Metrics |
| --- | --- |
| *Load selection* | the current selection; *Store in database…* in the selection bar opens the Workshop and loads it directly |
| *Metrics of a database* | all metrics listed in the selected `db-*` configuration |
| *Metrics of a transformer* | all metrics listed in the selected `transformer-*` configuration |

Database and transformer views are part of the URL
(`/workshop?load=database&load_id=…`) and can be bookmarked.

## Persisting metrics in a database

Each row of the metric table shows source, unit, rate, lifecycle and the
database that already stores the metric, plus editable `Interval min`,
`Interval max` and `Factor`.

Default intervals for metrics that are not yet stored follow the legacy wizard:

- `interval_min = 40 s / rate` (at least 1 ms, truncated to ms); `1s` when the
  rate is unknown (then `interval_max` is `27h46m40s`),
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

Historic metrics are shown but their checkbox and inputs are disabled:
the workshop does not move or re-parameterise metrics that are already
persisted. An existing entry of a not-yet-historic metric in the selected
database is overwritten; the review shows the old and new intervals.

## Combined metrics

The *Combined metrics* panel lists every `transformer-*` configuration with the
metrics in its `metrics` map. *New metric* or a click on a metric opens the
expression editor (`/workshop/combinators/<token>/<metric>`).

The expression is a tree of operations (`+`, `-`, `*`, `/`, `sum`, `min`,
`max`, `throttle`) whose leaves are metric names or numbers, stored as

```json
"<metric>": {"expression": {"operation": "sum", "inputs": ["a.power", "b.power"]}}
```

The UI and JSON API validate expressions before planning a change: binary
operations require both operands, `sum`/`min`/`max` require at least one input,
and `throttle` requires an input and a duration such as `10s`. Unknown
operations, empty metric names and invalid expression types are rejected.

Saving an existing metric requires the hash of the entry as it was loaded; if
someone else changed it in the meantime the save is rejected with *metric was
changed by another user* ([concurrent edits](changes.md#concurrent-edits)).
*Reconfigure afterwards* sends the new configuration to the transformer.

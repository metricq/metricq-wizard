# Metadata

The **Metadata** page (`/metadata`) inspects the
[metadata taxonomy](../concept/vision.md#metadata-taxonomy) — `site`, `room`,
`rack`, `asset_type`, … — that codex, the Grafana data source and gombinator use
to find metrics. These fields belong to the source, whether it currently
supplies them or not. Changes must be made to its metric definition and then
redeclared. See [Metadata ownership](../architecture/metadata-ownership.md)
for the administrative exceptions.

The current *Set metadata*, *Unify* and Inbox set-fields workflows described
below still write directly to stored metadata. This is a known implementation
error; they have not yet been changed to edit source definitions. Their
values can be overwritten on redeclaration.

## Coverage

For the chosen state (all, historic, …) the page shows, per taxonomy field,

- how many metrics have a value (absolute, percent and as a bar),
- how many distinct values there are, linked to the [field page](#values-and-similar-values),
- how many metrics have no value, linked to the
  [Metric Library](metric-library.md) filtered for *(no value)*.

Fields listed in `WIZARD_REQUIRED_FIELDS` are marked *required*; the
[health scan](cluster-health.md) reports metrics without them as
`missing_taxonomy`.

## Setting fields

Select metrics in the Metric Library and choose **Set metadata…** in the
selection bar. The dialog offers every taxonomy field except `source` (which
the manager sets); after choosing a field, its existing values are suggested
with their counts, so values are reused instead of retyped. *Remove the field
instead* deletes the field.

The [review](changes.md) shows the change of every metadata document. Metrics
without metadata are skipped.

## Values and similar values

The page of a field (`/metadata/fields/<field>`) lists all values with their
number of metrics, each linked to the filtered Metric Library.

Values that differ only in case, spaces or punctuation (`Room 1`, `room1`,
`ROOM-1`) are grouped under **Similar values**. Choose the value to keep, or
enter another one, and *Unify…*: the change sets that value in every metric
that has one of the other values of the group, in all lifecycle states.

## Values set in the wizard

On a metric page, fields last changed through the wizard are marked
*set in wizard by …*, linked to the change. If a source declared the field
afterwards with another value, the mark reads *overwritten since … set …*:
`declare_metrics` keeps fields a source does not declare, but overwrites the
ones it does.

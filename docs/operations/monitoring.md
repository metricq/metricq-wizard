# Monitoring

## Prometheus

`GET /prometheus` returns metrics in the Prometheus text format. Like
`/api/health` it needs no authentication; it exposes only counts.

| Metric | Labels | Meaning |
| --- | --- | --- |
| `metricq_wizard_issues_up` | | 1 if the issues could be read from the wizard's database |
| `metricq_wizard_issues` | `scope_type`, `type`, `severity` | open issues of the [health scan](../usage/cluster-health.md) |
| `metricq_wizard_client_issues` | `client`, `severity` | open issues per client (source of a metric, or the client itself) |
| `metricq_wizard_health_scan_running` | | 1 while a scan runs |
| `metricq_wizard_health_scan_last_success_timestamp_seconds` | | end of the last complete scan (after the first one) |
| `metricq_wizard_health_scan_duration_seconds` | | duration of the last complete scan |
| `metricq_wizard_health_scan_interval_seconds` | | `WIZARD_HEALTH_INTERVAL`; 0 if scheduled scans are disabled |

Example scrape configuration and alert rules:

```yaml
scrape_configs:
  - job_name: metricq-wizard
    metrics_path: /prometheus
    static_configs:
      - targets: ["wizard.example.org:8080"]
```

```yaml
groups:
  - name: metricq
    rules:
      - alert: MetricQStaleMetrics
        expr: sum by (client) (metricq_wizard_client_issues{severity="error"}) > 0
        for: 30m
      - alert: MetricQWizardScanOverdue
        expr: time() - metricq_wizard_health_scan_last_success_timestamp_seconds > 3 * metricq_wizard_health_scan_interval_seconds
```

The scan state is kept in memory: after a restart, the last-success metric is
missing until the first scan completes.

## Health check

`GET /api/health` checks the connections of the wizard itself
([JSON API](../reference/json-api.md#health)); use it for liveness probes, and
`/prometheus` for the state of MetricQ.

package main

import (
	"math"
	"sort"
	"strings"
	"time"
)

// databaseView prepares a db-* configuration for reading: its settings and
// the stored metrics with readable intervals.

type dbSetting struct{ Key, Value string }

type dbMetricRow struct {
	Name string
	// Input is the metric that is stored under Name (db-hta-s3), "" if the same.
	Input              string
	Mode               string
	Min, Max           string // readable
	MinExact, MaxExact string // Go durations
	Factor             int64
	Levels             int
	Invalid            string
}

type databaseView struct {
	Settings []dbSetting
	Metrics  []dbMetricRow
	// ListOnly: metrics is a list of names without intervals.
	ListOnly bool
	Problems int
}

func readableNS(ns int64) string {
	if ns <= 0 {
		return "—"
	}
	return periodText(float64(ns) / 1e9)
}

func newDatabaseView(cfg map[string]any) *databaseView {
	v := &databaseView{}
	for key, value := range cfg {
		if key == "metrics" || strings.HasPrefix(key, "_") {
			continue
		}
		text := valueText(value)
		if strings.Contains(strings.ToLower(key), "password") || strings.Contains(strings.ToLower(key), "secret") {
			text = "••••••"
		}
		if m, ok := value.(map[string]any); ok {
			text = jsonText(m)
		}
		v.Settings = append(v.Settings, dbSetting{key, text})
	}
	sort.Slice(v.Settings, func(i, j int) bool { return v.Settings[i].Key < v.Settings[j].Key })
	switch metrics := cfg["metrics"].(type) {
	case []any:
		v.ListOnly = true
		for _, name := range metrics {
			v.Metrics = append(v.Metrics, dbMetricRow{Name: valueText(name)})
		}
	case map[string]any:
		for name, raw := range metrics {
			entry, _ := raw.(map[string]any)
			row := dbMetricRow{Name: name, Mode: valueText(entry["mode"]), Factor: numberInt64(entry["interval_factor"])}
			if input := valueText(entry["input"]); input != "" && input != name {
				row.Input = input
			}
			min, max := numberInt64(entry["interval_min"]), numberInt64(entry["interval_max"])
			row.Min, row.Max = readableNS(min), readableNS(max)
			row.MinExact, row.MaxExact = time.Duration(min).String(), time.Duration(max).String()
			switch {
			case min <= 0 || max <= 0 || row.Factor < 2:
				row.Invalid = "interval_min, interval_max and interval_factor (≥ 2) are required"
			case max < min:
				row.Invalid = "interval_max is smaller than interval_min"
			case min%row.Factor != 0:
				row.Invalid = "interval_min is not divisible by the factor"
			default:
				row.Levels = int(math.Round(math.Log(float64(max)/float64(min))/math.Log(float64(row.Factor)))) + 1
			}
			if row.Invalid != "" {
				v.Problems++
			}
			v.Metrics = append(v.Metrics, row)
		}
	}
	sort.Slice(v.Metrics, func(i, j int) bool { return v.Metrics[i].Name < v.Metrics[j].Name })
	return v
}

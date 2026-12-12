package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// databaseView prepares a db-* configuration: its settings as a form and
// the stored metrics with readable intervals.

type dbMetricRow struct {
	Name string
	// Input is the metric that is stored under Name (db-hta-s3), "" if the same.
	Input              string
	Mode               string
	Min, Max           string // readable
	MinExact, MaxExact string // stored values in nanoseconds
	Factor             int64
	Levels             int
	Invalid            string
	// Unbound: configured, but the database's queue is not bound to the
	// metric, so it receives no data for it.
	Unbound bool
}

// dbSettingsFields offers every value of a database configuration except
// its metrics: scalars as inputs, objects and lists as JSON.
func dbSettingsFields(cfg map[string]any) []fieldSpec {
	fields := scalarFields(cfg, "metrics")
	// for databases "type" is a setting (the storage backend), not the client type
	if t, ok := cfg["type"].(string); ok {
		fields = append(fields, fieldSpec{Key: "type", Label: "type", Type: "text", Value: t})
	}
	for key, value := range cfg {
		if key == "metrics" || strings.HasPrefix(key, "_") {
			continue
		}
		switch value.(type) {
		case map[string]any, []any:
			fields = append(fields, fieldSpec{Key: key, Label: key, Type: "json", Value: valueText(value)})
		}
	}
	sort.SliceStable(fields, func(i, j int) bool {
		if (fields[i].Type == "json") != (fields[j].Type == "json") {
			return fields[j].Type == "json"
		}
		return fields[i].Key < fields[j].Key
	})
	return fields
}

type databaseView struct {
	Fields  []fieldSpec
	Metrics []dbMetricRow
	// ListOnly: metrics is a list of names without intervals.
	ListOnly bool
	Problems int
	// Unbound counts metrics without a binding; BindingsKnown is false when
	// the bindings could not be read.
	Unbound       int
	BindingsKnown bool
}

const dbPageSize = 100

// dbStoredPage is one page of a database's stored metrics, filtered by a
// search text and optionally to the metrics without binding.
type dbStoredPage struct {
	Token, Query  string
	OnlyUnbound   bool
	Rows          []dbMetricRow
	Total         int // matching rows
	All           int // rows in the configuration
	Unbound       int
	Problems      int
	BindingsKnown bool
	ListOnly      bool
	Offset        int
	First, Last   int
	PrevOffset    int
	NextOffset    int // -1 if there is no next page
}

func (v *databaseView) page(token, query string, onlyUnbound bool, offset int) dbStoredPage {
	p := dbStoredPage{Token: token, Query: query, OnlyUnbound: onlyUnbound, All: len(v.Metrics), Unbound: v.Unbound,
		Problems: v.Problems, BindingsKnown: v.BindingsKnown, ListOnly: v.ListOnly, NextOffset: -1}
	words := strings.Fields(strings.ToLower(query))
	matching := []dbMetricRow{}
	for _, row := range v.Metrics {
		if onlyUnbound && !row.Unbound {
			continue
		}
		text := strings.ToLower(row.Name + " " + row.Input)
		ok := true
		for _, w := range words {
			if !strings.Contains(text, w) {
				ok = false
				break
			}
		}
		if ok {
			matching = append(matching, row)
		}
	}
	p.Total = len(matching)
	if offset < 0 || offset >= len(matching) {
		offset = 0
	}
	end := min(offset+dbPageSize, len(matching))
	p.Rows, p.Offset = matching[offset:end], offset
	if len(p.Rows) > 0 {
		p.First, p.Last = offset+1, end
	}
	p.PrevOffset = max(offset-dbPageSize, 0)
	if end < len(matching) {
		p.NextOffset = end
	}
	return p
}

// markBindings flags the metrics the database does not consume.
func (v *databaseView) markBindings(consumed []string) {
	bound := map[string]bool{}
	for _, name := range consumed {
		bound[name] = true
	}
	if bound["#"] {
		return
	}
	v.BindingsKnown = true
	for i := range v.Metrics {
		name := v.Metrics[i].Name
		if v.Metrics[i].Input != "" {
			name = v.Metrics[i].Input
		}
		if !bound[name] {
			v.Metrics[i].Unbound = true
			v.Unbound++
		}
	}
}

// readableNS writes a stored interval (nanoseconds), see intervalText.
func readableNS(ns int64) string {
	return intervalText(ns)
}

func newDatabaseView(cfg map[string]any) *databaseView {
	v := &databaseView{Fields: dbSettingsFields(cfg)}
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
			row.MinExact, row.MaxExact = fmt.Sprintf("%d ns", min), fmt.Sprintf("%d ns", max)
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

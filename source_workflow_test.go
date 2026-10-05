package main

import "testing"

func TestLMGDMetricsCycle(t *testing.T) {
	doc := map[string]any{
		"measurement": map[string]any{"mode": "cycle"},
		"channels":    []any{map[string]any{"name": "meter", "metrics": []any{"voltage", "phi"}}},
	}
	metrics, err := lmgdMetricChoices(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 12 {
		t.Fatalf("got %d metrics", len(metrics))
	}
	active := map[string]bool{}
	for _, metric := range metrics {
		active[metric.ID] = metric.Active
	}
	if !active["voltage"] || !active["phi"] || active["current"] {
		t.Fatalf("wrong active set: %#v", active)
	}
}

func TestLMGDMetricsGapless(t *testing.T) {
	doc := map[string]any{
		"measurement": map[string]any{"mode": "gapless"},
		"channels":    []any{map[string]any{"name": "meter", "metrics": []any{}}},
	}
	metrics, err := lmgdMetricChoices(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 6 {
		t.Fatalf("got %d metrics", len(metrics))
	}
	if metrics[3].Name != "meter.voltage.narrow" || metrics[3].Bandwidth != "narrow" {
		t.Fatalf("unexpected narrow metric: %+v", metrics[3])
	}
}

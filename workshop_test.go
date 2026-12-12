package main

import (
	"context"
	"fmt"
	"math"
	"testing"
)

func TestParseDurationNS(t *testing.T) {
	n, err := parseDurationNS("250ms")
	if err != nil || n != 250_000_000 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := parseDurationNS("0s"); err == nil {
		t.Fatal("zero duration accepted")
	}
}

func TestIntervalText(t *testing.T) {
	for ns, want := range map[int64]string{
		400_000_000:         "400ms",
		400_000_000_000:     "6m40s",
		400_000_000_000_000: "4d15h6m40s",
		86_400_000_000_000:  "1d",
		90_000_000_000_000:  "1d1h",
		61_500_000_000:      "1m1.5s",
		0:                   "—",
	} {
		got := intervalText(ns)
		if got != want {
			t.Errorf("intervalText(%d) = %q, want %q", ns, got, want)
		}
		if ns > 0 {
			if back, err := parseDurationNS(got); err != nil || back != ns {
				t.Errorf("parseDurationNS(%q) = %d, %v; want %d", got, back, err, ns)
			}
		}
	}
	for _, bad := range []string{"d", "-1d", "1dx", "1d-5h", "0d", "xd1h"} {
		if _, err := parseDurationNS(bad); err == nil {
			t.Errorf("parseDurationNS(%q) accepted", bad)
		}
	}
}

func TestValidateDatabaseIntervals(t *testing.T) {
	if err := validateDatabaseIntervals(100, 1000, 10); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ min, max, factor int64 }{{100, 99, 10}, {100, 1000, 1}, {101, 1000, 10}} {
		if err := validateDatabaseIntervals(tc.min, tc.max, tc.factor); err == nil {
			t.Fatalf("accepted invalid intervals: %+v", tc)
		}
	}
}

func TestCombinatorRejectsInvalidExpressions(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "transformer-combinator", map[string]any{"metrics": map[string]any{}})
	for _, raw := range []string{`true`, `{"operation":"foo"}`, `{"operation":"+","left":"a"}`, `{"operation":"sum","inputs":[]}`, `{"operation":"throttle","input":"a","cooldown_period":"bad"}`} {
		var expression any
		if err := decodeJSONBytes([]byte(raw), &expression); err != nil {
			t.Fatal(err)
		}
		if _, err := s.planCombinatorMetric(context.Background(), "transformer-combinator", "combined", expression, nil, "", false); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`42`, `"a"`, `{"operation":"+","left":"a","right":2}`, `{"operation":"sum","inputs":["a","b"]}`, `{"operation":"throttle","input":"a","cooldown_period":"10s"}`} {
		var expression any
		if err := decodeJSONBytes([]byte(raw), &expression); err != nil {
			t.Fatal(err)
		}
		if _, err := s.planCombinatorMetric(context.Background(), "transformer-combinator", "combined", expression, nil, "", false); err != nil {
			t.Fatalf("rejected %s: %v", raw, err)
		}
	}
	if fake.count(changesDB) != 0 {
		t.Fatal("planning wrote changes")
	}
}

func TestCombinatorKeepsEntryFieldsAndSetsMetadata(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "transformer-c", map[string]any{"metrics": map[string]any{"sum.power": map[string]any{
		"expression": map[string]any{"operation": "sum", "inputs": []any{"a"}},
		"chunk_size": 10.0,
		"metadata":   map[string]any{"unit": "W", "rack": "12"},
	}}})
	hash := configEntryHash(fake.get("config", "transformer-c")["metrics"].(map[string]any)["sum.power"])
	expression := map[string]any{"operation": "sum", "inputs": []any{"a", "b"}}
	plan, err := s.planCombinatorMetric(context.Background(), "transformer-c", "sum.power", expression, map[string]string{"unit": "", "description": "total"}, hash, true)
	if err != nil {
		t.Fatal(err)
	}
	entry := plan.Docs[0].After["metrics"].(map[string]any)["sum.power"].(map[string]any)
	if fmt.Sprint(entry["chunk_size"]) != "10" {
		t.Fatalf("chunk_size lost: %v", entry)
	}
	if md := entry["metadata"].(map[string]any); md["rack"] != "12" || md["description"] != "total" || md["unit"] != nil {
		t.Fatalf("metadata %v", md)
	}
	if _, err := s.planCombinatorMetric(context.Background(), "transformer-c", "x", map[string]any{"operation": "sum", "inputs": []any{"x"}}, nil, "", false); err == nil {
		t.Fatal("self reference accepted")
	}
	if _, err := s.planCombinatorMetric(context.Background(), "transformer-c", "sum.power", expression, nil, "", true); err == nil {
		t.Fatal("strict save without hash accepted for an existing metric")
	}
}

func TestEvaluateAndCombineExpressions(t *testing.T) {
	values := map[string]float64{"a": 1, "b": 3, "c": math.NaN()}
	for _, tc := range []struct {
		op   string
		want float64
	}{{"sum", 4}, {"min", 1}, {"max", 3}, {"avg", 2}} {
		expression, err := combineExpression(tc.op, []string{"a", "b"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := validateExpression(expression); err != nil {
			t.Fatalf("%s: %v", tc.op, err)
		}
		if got, err := evaluateExpression(expression, values); err != nil || got != tc.want {
			t.Fatalf("%s: %v %v", tc.op, got, err)
		}
	}
	if got, _ := evaluateExpression(map[string]any{"operation": "sum", "inputs": []any{"a", "c"}}, values); got != 1 {
		t.Fatalf("NaN not ignored: %v", got)
	}
	if expression, _ := combineExpression("-", []string{"b", "a"}); expression.(map[string]any)["left"] != "b" {
		t.Fatal("binary operands")
	}
	if _, err := combineExpression("-", []string{"a"}); err == nil {
		t.Fatal("binary operation with one input accepted")
	}
}

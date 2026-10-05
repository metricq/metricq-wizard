package main

import (
	"context"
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
		if _, err := s.planCombinatorMetric(context.Background(), "transformer-combinator", "combined", expression, "", false); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`42`, `"a"`, `{"operation":"+","left":"a","right":2}`, `{"operation":"sum","inputs":["a","b"]}`, `{"operation":"throttle","input":"a","cooldown_period":"10s"}`} {
		var expression any
		if err := decodeJSONBytes([]byte(raw), &expression); err != nil {
			t.Fatal(err)
		}
		if _, err := s.planCombinatorMetric(context.Background(), "transformer-combinator", "combined", expression, "", false); err != nil {
			t.Fatalf("rejected %s: %v", raw, err)
		}
	}
	if fake.count(changesDB) != 0 {
		t.Fatal("planning wrote changes")
	}
}

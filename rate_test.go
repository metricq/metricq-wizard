package main

import (
	"encoding/json"
	"testing"
)

func TestRateText(t *testing.T) {
	for _, c := range []struct {
		hz   float64
		want string
	}{
		{100, "100 Hz (every 10 ms)"},
		{1, "1 Hz (every 1 s)"},
		{2.5, "2.5 Hz (every 400 ms)"},
		{0.1, "every 10 s (0.1 Hz)"},
		{1.0 / 60, "every 1 min (0.0167 Hz)"},
		{1.0 / 3600, "every 1 h (0.0003 Hz)"},
		{1000, "1000 Hz (every 1 ms)"},
		{0.0987, "every 10.1 s (0.0987 Hz)"},
		{99.8, "99.8 Hz (every 10 ms)"},
		{0, ""},
	} {
		if got := rateText(c.hz); got != c.want {
			t.Errorf("rateText(%v) = %q, want %q", c.hz, got, c.want)
		}
	}
}

func TestDeclaredRate(t *testing.T) {
	if hz, ok := declaredRate(map[string]any{"rate": 0.1}); !ok || hz != 0.1 {
		t.Fatalf("rate: %v %v", hz, ok)
	}
	if hz, ok := declaredRate(map[string]any{"rate": json.Number("20")}); !ok || hz != 20 {
		t.Fatalf("json number: %v %v", hz, ok)
	}
	if hz, ok := declaredRate(map[string]any{"interval": "500ms"}); !ok || hz != 2 {
		t.Fatalf("interval string: %v %v", hz, ok)
	}
	if hz, ok := declaredRate(map[string]any{"rate": 0.0, "interval": 10.0}); !ok || hz != 0.1 {
		t.Fatalf("interval seconds when rate is 0: %v %v", hz, ok)
	}
	if _, ok := declaredRate(map[string]any{"unit": "W"}); ok {
		t.Fatal("no rate declared")
	}
}

func TestRateMismatch(t *testing.T) {
	cases := []struct {
		m    rateMeasurement
		want bool
	}{
		{rateMeasurement{Declared: 10, Measured: 9.7, Samples: 290}, false},
		{rateMeasurement{Declared: 10, Measured: 12, Samples: 360}, false},
		{rateMeasurement{Declared: 10, Measured: 5, Samples: 150}, true},
		{rateMeasurement{Declared: 10, Measured: 20, Samples: 600}, true},
		{rateMeasurement{Declared: 10, Measured: 5, Samples: 3}, false},
		{rateMeasurement{Declared: 0, Measured: 5, Samples: 100}, false},
		{rateMeasurement{Declared: 10, Measured: 0, Samples: 100}, false},
	}
	for i, c := range cases {
		if got := c.m.mismatch(); got != c.want {
			t.Errorf("case %d %+v: mismatch = %v, want %v", i, c.m, got, c.want)
		}
	}
}

func TestExplainRateMismatch(t *testing.T) {
	e := explainIssue(map[string]any{"type": "rate_mismatch", "declared_rate": 10.0, "measured_rate": 5.0, "samples": 150.0, "window_seconds": 60.0})
	if e.Finding != "Declared 10 Hz (every 100 ms), measured 5 Hz (every 200 ms); 150 samples in the last 1 min." {
		t.Fatalf("finding = %q", e.Finding)
	}
}

func TestRateCheckSetRoundRobin(t *testing.T) {
	s := &service{cfg: config{RateCheckPerScan: 2}}
	docs := []map[string]any{{"id": "d"}, {"id": "a"}, {"id": "c"}, {"id": "b"}, {"id": "e"}}
	seen := map[string]int{}
	for scan := 0; scan < 5; scan++ {
		set := s.rateCheckSet(docs)
		if len(set) != 2 {
			t.Fatalf("scan %d checked %d metrics, want the budget of 2", scan, len(set))
		}
		for name := range set {
			seen[name]++
		}
	}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		if seen[name] != 2 {
			t.Fatalf("after 5 scans of 2, every metric should be checked twice: %v", seen)
		}
	}
	s.cfg.RateCheckPerScan = 0
	if len(s.rateCheckSet(docs)) != 0 {
		t.Fatal("a budget of 0 disables the check")
	}
	s.cfg.RateCheckPerScan = 100
	if len(s.rateCheckSet(docs)) != 5 {
		t.Fatal("a budget above the number of metrics checks all of them")
	}
}

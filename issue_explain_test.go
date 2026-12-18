package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestExplainIssueCoversAllCheckedTypes(t *testing.T) {
	types := []string{"missing_historic", "missing_metadata", "invalid_name", "missing_taxonomy", "timeout", "errored", "no_value", "stale", "serious_clock_error", "undead", "infinite", "rate_mismatch", "not_answering", "never_discovered", "reconfigure_failed", "backlog", "state_unreachable", "combinator_no_worker", "combinator_error", "combinator_backlog"}
	for _, kind := range types {
		e := explainIssue(map[string]any{"type": kind})
		if e.Title == "" || e.Meaning == "" || e.Action == "" || strings.Contains(e.Title, "_") {
			t.Errorf("%s: incomplete explanation %+v", kind, e)
		}
	}
}

// Issue documents read back from SQLite hold json.Number, not float64.
func TestExplainRateMismatchFromStoredIssue(t *testing.T) {
	doc := map[string]any{"type": "rate_mismatch", "declared_rate": json.Number("0.2"), "measured_rate": json.Number("0.138"), "samples": json.Number("20"), "window_seconds": json.Number("150")}
	finding := explainIssue(doc).Finding
	if !strings.Contains(finding, "Declared every 5 s") || !strings.Contains(finding, "measured every 7.") {
		t.Errorf("finding: %q", finding)
	}
}

func TestExplainStaleAndMissingSource(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	e := explainIssueAt(map[string]any{"type": "stale", "last_timestamp": "2026-10-16T08:40:00Z", "stale_confirmed": true}, now)
	if !strings.Contains(e.Finding, "3 h 20 min ago") || !strings.Contains(e.Finding, "Confirmed") {
		t.Fatalf("finding = %q", e.Finding)
	}
	e = explainIssueAt(map[string]any{"type": "missing_metadata", "missing_metadata": []any{"rate", "source"}}, now)
	if !strings.Contains(e.Meaning, "leftover") {
		t.Fatalf("a metric without source should point to leftovers: %+v", e)
	}
	e = explainIssueAt(map[string]any{"type": "something_new", "x": "y"}, now)
	if e.Title != "something new" {
		t.Fatalf("unknown types fall back to a readable title: %+v", e)
	}
}

func TestGroupIssuesSharedFinding(t *testing.T) {
	missing := func(scope string, fields ...any) map[string]any {
		return map[string]any{"type": "missing_metadata", "severity": "info", "scope": scope, "missing_metadata": fields}
	}
	// The shared finding is computed over all issues, also those beyond the
	// rows shown on the overview.
	docs := []map[string]any{}
	for i := 0; i < issueGroupShown; i++ {
		docs = append(docs, missing("a.b", "unit"))
	}
	if g := groupIssues(docs, false); g[0].Finding != "Missing: unit." {
		t.Fatalf("same findings should be shared: %+v", g[0].Finding)
	}
	docs = append(docs, missing("a.c", "rate"))
	if g := groupIssues(docs, false); g[0].Finding != "" || g[0].More != 1 {
		t.Fatalf("a hidden different finding must disable sharing: %q, more %d", g[0].Finding, g[0].More)
	}
	if g := groupIssues(docs[:1], false); g[0].Finding != "" {
		t.Fatalf("a single issue keeps its finding in the row: %q", g[0].Finding)
	}
}

package main

import (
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

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestDatabaseAssignRefusesListFormConfig(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "db-list", map[string]any{"metrics": []any{"a.one", map[string]any{"name": "a.two", "input": "x"}}})
	fake.put("metadata", "a.new", map[string]any{})
	entry, _ := newDBEntry("a.new", "1s", "24h", "10")
	if _, err := s.planDatabaseAssign(context.Background(), "db-list", []dbEntry{entry}); err == nil || !strings.Contains(err.Error(), "without intervals") {
		t.Fatalf("expected refusal, got %v", err)
	}
	if got := fake.get("config", "db-list")["metrics"]; !reflect.DeepEqual(got, []any{"a.one", map[string]any{"name": "a.two", "input": "x"}}) {
		t.Fatalf("list was changed: %v", got)
	}
}

func TestDatabaseAssignSkipsStoredMetrics(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "db-a", map[string]any{"metrics": map[string]any{}})
	fake.put("config", "db-b", map[string]any{"metrics": map[string]any{"in.b": map[string]any{}}})
	fake.put("metadata", "ok.metric", map[string]any{})
	fake.put("metadata", "hist.metric", map[string]any{"historic": true})
	fake.put("metadata", "in.b", map[string]any{})
	var entries []dbEntry
	for _, name := range []string{"ok.metric", "hist.metric", "in.b", "no.metadata"} {
		e, _ := newDBEntry(name, "1s", "24h", "10")
		entries = append(entries, e)
	}
	plan, err := s.planDatabaseAssign(context.Background(), "db-a", entries)
	if err != nil {
		t.Fatal(err)
	}
	metrics := plan.Docs[0].After["metrics"].(map[string]any)
	if len(metrics) != 1 || metrics["ok.metric"] == nil {
		t.Fatalf("metrics %v", metrics)
	}
	if len(plan.Skipped) != 3 || !strings.Contains(plan.Skipped["in.b"], "db-b") || !strings.Contains(plan.Skipped["hist.metric"], "historic") {
		t.Fatalf("skipped %v", plan.Skipped)
	}
}

func TestSameSiteRejectsCrossSiteWrites(t *testing.T) {
	handler := sameSite(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, tc := range []struct {
		method string
		header map[string]string
		want   int
	}{
		{"POST", nil, 200}, // scripts
		{"POST", map[string]string{"Sec-Fetch-Site": "same-origin"}, 200},
		{"POST", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"POST", map[string]string{"Sec-Fetch-Site": "same-site"}, 403},
		{"POST", map[string]string{"Origin": "https://evil.example"}, 403},
		{"POST", map[string]string{"Origin": "http://wizard.test"}, 200},
		{"PUT", map[string]string{"Origin": "https://wizard.test:8443"}, 200}, // proxy drops the port
		{"DELETE", map[string]string{"Origin": "null"}, 403},
		{"GET", map[string]string{"Sec-Fetch-Site": "cross-site"}, 200},
	} {
		r := httptest.NewRequest(tc.method, "http://wizard.test/api/lifecycle", nil)
		for k, v := range tc.header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %v: status %d, want %d", tc.method, tc.header, w.Code, tc.want)
		}
	}
}

func TestRevertFieldsKeepsConcurrentUpdates(t *testing.T) {
	before := map[string]any{"unit": "W"}
	after := map[string]any{"unit": "W", "archived": "2026-01-01T00:00:00Z"}
	// the manager marked the metric historic and a source re-declared the unit meanwhile
	current := map[string]any{"unit": "kW", "archived": "2026-01-01T00:00:00Z", "historic": true}
	got := revertFields(current, before, after)
	if !reflect.DeepEqual(got, map[string]any{"unit": "kW", "historic": true}) {
		t.Fatalf("got %v", got)
	}
	// a field the change removed is restored
	got = revertFields(map[string]any{"historic": true}, map[string]any{"hidden": true}, map[string]any{})
	if !reflect.DeepEqual(got, map[string]any{"historic": true, "hidden": true}) {
		t.Fatalf("restore: %v", got)
	}
}

func TestRollbackOfMetadataChangeKeepsOtherFields(t *testing.T) {
	s, fake := testService(t)
	fake.put("metadata", "m.a", map[string]any{"unit": "W"})
	plan, err := s.planLifecycle(context.Background(), []string{"m.a"}, "archive")
	if err != nil {
		t.Fatal(err)
	}
	record, err := s.applyChange(context.Background(), plan, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// concurrent update by the manager
	doc := fake.get("metadata", "m.a")
	doc["historic"] = true
	fake.put("metadata", "m.a", doc)
	rollback, err := s.planRollback(context.Background(), record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.applyChange(context.Background(), rollback, "alice", "", nil); err != nil {
		t.Fatal(err)
	}
	got := fake.get("metadata", "m.a")
	if got["historic"] != true || got["archived"] != nil || got["unit"] != "W" {
		t.Fatalf("rollback result %v", got)
	}
}

func TestReturnURLRejectsProtocolRelativePaths(t *testing.T) {
	for current, want := range map[string]string{
		"http://wizard.test/metrics?q=cpu":  "/metrics?q=cpu",
		"http://wizard.test//evil.example/": "/",
		"http://wizard.test/a\\b":           "/",
	} {
		r := httptest.NewRequest("POST", "/x", nil)
		r.Header.Set("HX-Current-URL", current)
		if got := returnURL(r); got != want {
			t.Errorf("%s: got %q, want %q", current, got, want)
		}
	}
}

func TestAuthenticatorSpendsTimeForUnknownUsers(t *testing.T) {
	a, err := newAuthenticator("alice:"+testHash(t), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if a.decoy == nil {
		t.Fatal("no decoy hash configured")
	}
	if a.check("nobody", "x") {
		t.Fatal("unknown user accepted")
	}
}

func TestRestrictNames(t *testing.T) {
	if args := restrictNames(map[string]any{"filter": 1}, nil); args["names"] != nil {
		t.Fatalf("nil names restricted: %v", args)
	}
	if got := restrictNames(map[string]any{}, []string{"a", "b"})["names"]; fmt.Sprint(got) != "[a b]" {
		t.Fatalf("search names not set: %v", got)
	}
	// an issue filter already limits the names: both apply
	if got := restrictNames(map[string]any{"names": []string{"b", "c"}}, []string{"a", "b"})["names"]; fmt.Sprint(got) != "[b]" {
		t.Fatalf("intersection: %v", got)
	}
	// nothing matches the search: an empty list, not "no restriction"
	if got, ok := restrictNames(map[string]any{}, []string{})["names"].([]string); !ok || len(got) != 0 {
		t.Fatalf("empty search result: %#v", got)
	}
}

func TestFacetCache(t *testing.T) {
	var c facetCache
	q := catalogQuery{History: catalogHistoryAll, Filter: map[string]string{"site": "a"}, Query: "cpu", Offset: 200, Mode: catalogModeText}
	same := catalogQuery{History: catalogHistoryAll, Filter: map[string]string{"site": "a"}, Query: "cpu", Mode: catalogModeText}
	if facetKey(q) != facetKey(same) {
		t.Fatal("the page must not change the facet key")
	}
	if facetKey(same) == facetKey(catalogQuery{History: catalogHistoryAll, Filter: map[string]string{"site": "a"}, Query: "mem", Mode: catalogModeText}) {
		t.Fatal("the search text must change the facet key")
	}
	if facetKey(same) == facetKey(catalogQuery{History: catalogHistoryAll, Filter: map[string]string{"site": "a"}, Query: "cpu"}) {
		t.Fatal("the search mode must change the facet key")
	}
	if facetKey(catalogQuery{History: catalogHistoryAll, Mode: catalogModeText}) != facetKey(catalogQuery{History: catalogHistoryAll}) {
		t.Fatal("the mode without search text must not change the facet key")
	}
	if facetKey(same) == facetKey(catalogQuery{History: catalogHistoryStored, Filter: map[string]string{"site": "a"}, Query: "cpu", Mode: catalogModeText}) {
		t.Fatal("history must change the facet key")
	}
	if _, ok := c.get("k"); ok {
		t.Fatal("empty cache hit")
	}
	c.put("k", facetResult{Facets: []catalogFacet{{Field: "f.site"}}, Partial: true})
	if got, ok := c.get("k"); !ok || len(got.Facets) != 1 || !got.Partial {
		t.Fatal("cache miss")
	}
}

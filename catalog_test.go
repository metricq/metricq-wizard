package main

import (
	"net/url"
	"reflect"
	"testing"
)

func TestCatalogQueryRoundTrip(t *testing.T) {
	values := url.Values{"q": {" cpu "}, "mode": {"text"}, "history": {"stored"}, "archived": {"no"}, "hidden": {"yes"}, "database": {"db-a"}, "issue": {"stale"}, "f.site": {"a"}, "f.unknown": {"x"}, "offset": {"200"}}
	q := parseCatalogQuery(values)
	want := catalogQuery{Query: "cpu", Mode: "text", History: "stored", Archived: "no", Hidden: "yes", Database: "db-a", Issue: "stale", Filter: map[string]string{"site": "a"}, Offset: 200}
	if !reflect.DeepEqual(q, want) {
		t.Fatalf("parsed %+v, want %+v", q, want)
	}
	if again := parseCatalogQuery(q.values(q.Offset)); !reflect.DeepEqual(again, want) {
		t.Fatalf("round trip %+v, want %+v", again, want)
	}
}

func TestCatalogQueryDefaults(t *testing.T) {
	q := parseCatalogQuery(url.Values{"mode": {"bogus"}, "history": {"other"}, "archived": {"maybe"}, "database": {"config"}, "offset": {"-5"}})
	if q.Mode != catalogModeName || q.History != catalogHistoryAll || q.Archived != "" || q.Database != "" || q.Offset != 0 {
		t.Fatalf("unexpected defaults %+v", q)
	}
	if encoded := q.values(0).Encode(); encoded != "" {
		t.Fatalf("defaults should not be encoded, got %q", encoded)
	}
}

func TestHistoricArg(t *testing.T) {
	if historicArg(catalogHistoryStored) != true || historicArg(catalogHistoryLive) != false || historicArg(catalogHistoryUndecided) != false || historicArg(catalogHistoryAll) != nil {
		t.Fatal("unexpected historic arguments")
	}
}

func TestFilterArgOmitsField(t *testing.T) {
	got := filterArg(map[string]string{"site": "a", "room": "b"}, "f.room")
	if !reflect.DeepEqual(got, map[string]any{"site": "a"}) {
		t.Fatalf("got %v", got)
	}
}

func TestNameComponentMatch(t *testing.T) {
	cases := map[string]bool{"cpu": true, "cpu.us": true, "localhost": true, "pu": false, "usage.x": false}
	for query, want := range cases {
		if got := nameComponentMatch("localhost.cpu.usage", query); got != want {
			t.Errorf("%q: got %v, want %v", query, got, want)
		}
	}
}

func TestMatchesHistory(t *testing.T) {
	historic, live, declared := map[string]any{"historic": true}, map[string]any{"historic": false}, map[string]any{}
	if !matchesHistory(historic, catalogHistoryStored) || matchesHistory(live, catalogHistoryStored) {
		t.Fatal("stored")
	}
	if matchesHistory(live, catalogHistoryUndecided) || !matchesHistory(declared, catalogHistoryUndecided) || !matchesHistory(live, catalogHistoryLive) {
		t.Fatal("live only and undecided")
	}
	if !matchesHistory(declared, catalogHistoryAll) {
		t.Fatal("all")
	}
}

func TestManagerMetricListResult(t *testing.T) {
	total := 250
	list := managerMetricList{Total: &total}
	list.Metrics = append(list.Metrics, struct {
		Name     string         `json:"name"`
		Metadata map[string]any `json:"metadata"`
	}{Name: "a.b"})
	if r := list.result(100); r.Total != 250 || !r.Exact || len(r.Metrics) != 1 {
		t.Fatalf("with total: %+v", r)
	}
	list.Total = nil
	if r := list.result(100); r.Total != 101 || r.Exact || !r.Legacy {
		t.Fatalf("without total: %+v", r)
	}
}

func TestTaxonomyTags(t *testing.T) {
	got := taxonomyTags(map[string]any{"room": "r1", "site": "a", "source": "source-x", "position": 3.0, "unit": "W"})
	want := []string{"site=a", "room=r1", "position=3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMatchesQueryFlags(t *testing.T) {
	archived := map[string]any{"historic": true, "archived": "2026-01-01T00:00:00Z"}
	hidden := map[string]any{"historic": true, "hidden": true}
	q := catalogQuery{History: catalogHistoryAll, Archived: "yes"}
	if !matchesQuery(archived, q) || matchesQuery(hidden, q) {
		t.Fatal("archived filter")
	}
	q = catalogQuery{History: catalogHistoryAll, Archived: "no", Hidden: "no"}
	if matchesQuery(archived, q) || matchesQuery(hidden, q) || !matchesQuery(map[string]any{}, q) {
		t.Fatal("negative filters")
	}
}

func TestScopeArgs(t *testing.T) {
	q := catalogQuery{History: catalogHistoryUndecided, Archived: "no", Database: "db-a", Issue: "stale", Filter: map[string]string{"site": "a", "room": "r"}}
	issues := map[string][]string{"stale": {"m.a"}}
	got := scopeArgs(q, "", issues)
	want := map[string]any{"filter": map[string]any{"site": "a", "room": "r"}, "states": []string{"undecided"}, "historic": false, "archived": false, "database": "db-a", "names": []string{"m.a"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	without := scopeArgs(q, "database", issues)
	if _, ok := without["database"]; ok {
		t.Fatal("database facet must ignore its own selection")
	}
	if names := scopeArgs(catalogQuery{History: catalogHistoryAll, Issue: "unknown"}, "", issues)["names"]; !reflect.DeepEqual(names, []string{}) {
		t.Fatalf("unknown issue type must match nothing, got %v", names)
	}
}

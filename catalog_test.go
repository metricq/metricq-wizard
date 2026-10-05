package main

import (
	"net/url"
	"reflect"
	"testing"
)

func TestCatalogQueryRoundTrip(t *testing.T) {
	values := url.Values{"q": {" cpu "}, "mode": {"text"}, "state": {"undecided"}, "archived": {"no"}, "hidden": {"yes"}, "database": {"db-a"}, "issue": {"stale"}, "f.site": {"a"}, "f.unknown": {"x"}, "offset": {"200"}}
	q := parseCatalogQuery(values)
	want := catalogQuery{Query: "cpu", Mode: "text", State: "undecided", Archived: "no", Hidden: "yes", Database: "db-a", Issue: "stale", Filter: map[string]string{"site": "a"}, Offset: 200}
	if !reflect.DeepEqual(q, want) {
		t.Fatalf("parsed %+v, want %+v", q, want)
	}
	if again := parseCatalogQuery(q.values(q.Offset)); !reflect.DeepEqual(again, want) {
		t.Fatalf("round trip %+v, want %+v", again, want)
	}
}

func TestCatalogQueryDefaults(t *testing.T) {
	q := parseCatalogQuery(url.Values{"mode": {"bogus"}, "state": {"bogus"}, "archived": {"maybe"}, "database": {"config"}, "offset": {"-5"}})
	if q.Mode != catalogModeName || q.State != catalogStateAll || q.Archived != "" || q.Database != "" || q.Offset != 0 {
		t.Fatalf("unexpected defaults %+v", q)
	}
	if encoded := q.values(0).Encode(); encoded != "" {
		t.Fatalf("defaults should not be encoded, got %q", encoded)
	}
}

func TestHistoricArg(t *testing.T) {
	if historicArg(catalogStateHistory) != true || historicArg(catalogStateOther) != false || historicArg(catalogStateUndecided) != false || historicArg(catalogStateAll) != nil {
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

func TestMatchesState(t *testing.T) {
	historic, live, declared := map[string]any{"historic": true}, map[string]any{"historic": false}, map[string]any{}
	if !matchesState(historic, catalogStateHistory) || matchesState(live, catalogStateHistory) {
		t.Fatal("historic state")
	}
	if matchesState(historic, catalogStateOther) || !matchesState(live, catalogStateOther) || !matchesState(declared, catalogStateOther) {
		t.Fatal("other state")
	}
	if matchesState(live, catalogStateUndecided) || !matchesState(declared, catalogStateUndecided) || !matchesState(live, catalogStateLive) {
		t.Fatal("live and undecided states")
	}
	if !matchesState(declared, catalogStateAll) {
		t.Fatal("all state")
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
	q := catalogQuery{State: catalogStateAll, Archived: "yes"}
	if !matchesQuery(archived, q) || matchesQuery(hidden, q) {
		t.Fatal("archived filter")
	}
	q = catalogQuery{State: catalogStateAll, Archived: "no", Hidden: "no"}
	if matchesQuery(archived, q) || matchesQuery(hidden, q) || !matchesQuery(map[string]any{}, q) {
		t.Fatal("negative filters")
	}
}

func TestScopeArgs(t *testing.T) {
	q := catalogQuery{State: catalogStateUndecided, Archived: "no", Database: "db-a", Issue: "stale", Filter: map[string]string{"site": "a", "room": "r"}}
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
	if names := scopeArgs(catalogQuery{State: catalogStateAll, Issue: "unknown"}, "", issues)["names"]; !reflect.DeepEqual(names, []string{}) {
		t.Fatalf("unknown issue type must match nothing, got %v", names)
	}
}

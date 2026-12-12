package main

import (
	"reflect"
	"testing"
)

func TestSimilarGroups(t *testing.T) {
	values := []facetValue{{"Room 1", 3}, {"room1", 10}, {"ROOM-1", 1}, {"room2", 4}, {"Lab", 2}, {"lab", 2}}
	got := similarGroups(values)
	want := [][]facetValue{{{"Lab", 2}, {"lab", 2}}, {{"room1", 10}, {"Room 1", 3}, {"ROOM-1", 1}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestMissingFilter(t *testing.T) {
	q := catalogQuery{History: catalogHistoryAll, Filter: map[string]string{"site": missingValue, "room": "r1"}}
	args := scopeArgs(q, "", nil)
	if !reflect.DeepEqual(args["missing"], []string{"site"}) || !reflect.DeepEqual(args["filter"], map[string]any{"room": "r1"}) {
		t.Fatalf("args %v", args)
	}
	if _, ok := scopeArgs(q, "f.site", nil)["missing"]; ok {
		t.Fatal("the facet of a field must ignore its own missing filter")
	}
}

func TestTaxonomyField(t *testing.T) {
	if !taxonomyField("room") || !taxonomyField("source") || taxonomyField("unit") {
		t.Fatal("taxonomy fields")
	}
}

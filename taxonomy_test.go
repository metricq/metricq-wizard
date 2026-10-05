package main

import (
	"context"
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
	q := catalogQuery{State: catalogStateAll, Filter: map[string]string{"site": missingValue, "room": "r1"}}
	args := scopeArgs(q, "", nil)
	if !reflect.DeepEqual(args["missing"], []string{"site"}) || !reflect.DeepEqual(args["filter"], map[string]any{"room": "r1"}) {
		t.Fatalf("args %v", args)
	}
	if _, ok := scopeArgs(q, "f.site", nil)["missing"]; ok {
		t.Fatal("the facet of a field must ignore its own missing filter")
	}
}

func TestPlanSetFieldRejectsDirectMetadataWrites(t *testing.T) {
	s, fake := testService(t)
	fake.put("metadata", "a.x", map[string]any{"site": "old"})
	value := "dresden"
	for _, v := range []*string{&value, nil} {
		plan, err := s.planSetField(context.Background(), []string{"a.x"}, "site", v)
		if err == nil || plan != nil {
			t.Fatal("direct metadata edit accepted")
		}
	}
	if fake.get("metadata", "a.x")["site"] != "old" || fake.count(changesDB) != 0 {
		t.Fatal("metadata was changed")
	}
}

func TestWizardFields(t *testing.T) {
	changes := []*changeRecord{
		{ID: "c2", User: "bob", Status: changeApplied, Docs: []docChange{{DB: "metadata", ID: "m", Before: map[string]any{"site": "a"}, After: map[string]any{"site": "b"}, Result: "ok"}}},
		{ID: "c1", User: "alice", Status: changeApplied, Docs: []docChange{{DB: "metadata", ID: "m", Before: map[string]any{}, After: map[string]any{"site": "a", "room": "r"}, Result: "ok"}}},
		{ID: "c0", User: "eve", Status: changeFailed, Docs: []docChange{{DB: "metadata", ID: "m", Before: map[string]any{}, After: map[string]any{"rack": "x"}, Result: "ok"}}},
	}
	got := wizardFields(changes, "m", map[string]any{"site": "b", "room": "declared by source"})
	if got["site"].ChangeID != "c2" || got["site"].Overwritten {
		t.Fatalf("site %+v", got["site"])
	}
	if got["room"].User != "alice" || !got["room"].Overwritten {
		t.Fatalf("room %+v", got["room"])
	}
	if _, ok := got["rack"]; ok {
		t.Fatal("failed change counted")
	}
}

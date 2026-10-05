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

func TestPlanSetField(t *testing.T) {
	s, fake := testService(t)
	fake.put("metadata", "a.x", map[string]any{"site": "old"})
	fake.put("metadata", "a.y", map[string]any{})
	value := "dresden"
	plan, err := s.planSetField(context.Background(), []string{"a.x", "a.y", "a.missing"}, "site", &value)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Docs) != 2 || plan.Docs[0].After["site"] != "dresden" || plan.Docs[1].After["site"] != "dresden" || len(plan.Skipped) != 1 {
		t.Fatalf("plan %+v", plan)
	}
	plan, _ = s.planSetField(context.Background(), []string{"a.x"}, "site", nil)
	if _, ok := plan.Docs[0].After["site"]; ok || plan.Summary != "Remove site from a.x" {
		t.Fatalf("remove plan %+v", plan)
	}
	if _, err := s.planSetField(context.Background(), []string{"a.x"}, "source", &value); err == nil {
		t.Fatal("source must not be assignable")
	}
	empty := " "
	if _, err := s.planSetField(context.Background(), []string{"a.x"}, "site", &empty); err == nil {
		t.Fatal("empty value accepted")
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

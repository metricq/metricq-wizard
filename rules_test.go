package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRulePatternAndCaptures(t *testing.T) {
	r := rule{Name: "racks", Pattern: "elab.{room}.rack{rack}.*.power", Action: ruleActionFields, Fields: map[string]string{"room": "{room}", "rack": "R{rack}"}}
	if err := r.validate(); err != nil {
		t.Fatal(err)
	}
	captures, ok := r.match("elab.lab1.rack12.node3.power", map[string]any{})
	if !ok {
		t.Fatal("no match")
	}
	if got := r.fieldValues(captures); !reflect.DeepEqual(got, map[string]string{"room": "lab1", "rack": "R12"}) {
		t.Fatalf("values %v", got)
	}
	for _, name := range []string{"elab.lab1.rack12.power", "elab.lab.1.rack12.x.power", "xelab.lab1.rack1.x.power"} {
		if _, ok := r.match(name, map[string]any{}); ok {
			t.Errorf("%s must not match", name)
		}
	}
}

func TestRuleConditions(t *testing.T) {
	r := rule{Name: "x", Pattern: "", Source: "source-a", Unit: "W", Action: ruleActionLiveOnly}
	if err := r.validate(); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.match("any.metric", map[string]any{"source": "source-a", "unit": "W"}); !ok {
		t.Fatal("empty pattern must match everything")
	}
	if _, ok := r.match("any.metric", map[string]any{"source": "source-b", "unit": "W"}); ok {
		t.Fatal("source not checked")
	}
	if _, ok := r.match("a.b", map[string]any{"source": "source-a", "unit": "V"}); ok {
		t.Fatal("unit not checked")
	}
	r = rule{Name: "q", Pattern: "a?c", Action: ruleActionIgnore}
	_ = r.validate()
	if _, ok := r.match("abc", nil); !ok {
		t.Fatal("? must match one character")
	}
}

func TestRuleValidation(t *testing.T) {
	cases := map[string]rule{
		"needs a name":       {Action: ruleActionIgnore},
		"choose a database":  {Name: "a", Action: ruleActionPersist},
		"interval":           {Name: "a", Action: ruleActionPersist, Database: "db-a", IntervalMin: "1s", IntervalMax: "1ms", IntervalFactor: 10},
		"at least one field": {Name: "a", Action: ruleActionFields},
		"not an assignable":  {Name: "a", Action: ruleActionFields, Fields: map[string]string{"source": "x"}},
		"does not capture":   {Name: "a", Action: ruleActionFields, Pattern: "a.*", Fields: map[string]string{"room": "{room}"}},
		"used twice":         {Name: "a", Action: ruleActionIgnore, Pattern: "{x}.{x}"},
		"unknown action":     {Name: "a", Action: "explode"},
	}
	for want, r := range cases {
		if err := r.validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}

func TestRuleDocRoundTrip(t *testing.T) {
	r := rule{Name: "p", Order: 5, Enabled: true, Pattern: "a.*", Source: "source-a", Action: ruleActionPersist, Database: "db-a", IntervalMin: "1s", IntervalMax: "100000s", IntervalFactor: 10}
	back := ruleFromDoc("rule-p", jsonRoundTrip(r.doc()).(map[string]any))
	back.ID, back.regex = "", nil
	if !reflect.DeepEqual(back, r) {
		t.Fatalf("got %+v", back)
	}
}

func TestDefaultIntervals(t *testing.T) {
	min, max, factor := defaultIntervals(nil)
	if min != time.Second || max != 100000*time.Second || factor != 10 {
		t.Fatalf("without rate: %v %v %d", min, max, factor)
	}
	min, max, _ = defaultIntervals(1000.0)
	if min != 40*time.Millisecond || max != 400000*time.Second {
		t.Fatalf("1 kHz: %v %v", min, max)
	}
}

func TestExpressionInputs(t *testing.T) {
	expression := map[string]any{"operation": "sum", "inputs": []any{"a.x", map[string]any{"operation": "-", "left": "b.y", "right": 2.0}}}
	if got := expressionInputs(expression); !reflect.DeepEqual(got, []string{"a.x", "b.y"}) {
		t.Fatalf("got %v", got)
	}
}

func TestPlanSaveRule(t *testing.T) {
	s, _ := testService(t)
	plan, err := s.planSaveRule(context.Background(), "", rule{Name: "Lab power", Action: ruleActionLiveOnly, Enabled: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Docs[0].DB != rulesDB || !strings.HasPrefix(plan.Docs[0].ID, "rule-lab-power-") || plan.Docs[0].After["action"] != ruleActionLiveOnly {
		t.Fatalf("plan %+v", plan.Docs[0])
	}
	if _, err := s.planSaveRule(context.Background(), "", rule{Name: "bad", Action: ruleActionPersist}, false); err == nil {
		t.Fatal("invalid rule accepted")
	}
}

func TestDatabaseCleanupProposal(t *testing.T) {
	s, fake := testService(t)
	fake.put("metadata", "kept", map[string]any{})
	fake.put("config", "db-a", map[string]any{"metrics": map[string]any{"kept": map[string]any{}, "gone": map[string]any{}}})
	missing, err := s.missingMetadata(context.Background(), []string{"gone", "kept"})
	if err != nil || !reflect.DeepEqual(missing, []string{"gone"}) {
		t.Fatalf("missing %v %v", missing, err)
	}
	plan, err := s.planProposal(context.Background(), proposalDBClean+":db-a", missing)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plan.Docs[0].After["metrics"].(map[string]any)["gone"]; ok || plan.Return != "/inbox" {
		t.Fatalf("plan %+v", plan.Docs[0].After)
	}
}

func TestMetricNamesFromListConfig(t *testing.T) {
	got := metricNamesFromConfig(map[string]any{"metrics": []any{"b", map[string]any{"name": "a", "input": "x"}}})
	if !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("got %v", got)
	}
}

package main

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func testTraceGraph() *traceGraph {
	meta := map[string]map[string]any{
		"a.x":        {"source": "source-a"},
		"dash.total": {"source": "transformer-a"},
		"dash.loop":  {"source": "transformer-a"},
	}
	g := &traceGraph{
		derived: map[string]derivedMetric{
			"dash.total": {Token: "transformer-a", Inputs: []string{"a.x", "b.y"}},
			"dash.loop":  {Token: "transformer-a", Inputs: []string{"dash.total"}},
		},
		usedBy:    map[string][]string{"a.x": {"dash.total"}, "b.y": {"dash.total"}, "dash.total": {"dash.loop"}},
		consumers: map[string][]string{"dash.total": {"transformer-a", "sink-1"}, "a.x": {"transformer-a"}},
		issues:    map[string][]issueRef{"a.x": {{"stale", "error", map[string]any{"type": "stale", "last_timestamp": "2026-01-01T00:00:00Z"}}}},
		clients: map[string]uiClient{
			"source-a": {ID: "source-a", Active: false}, "transformer-a": {ID: "transformer-a", Active: true},
		},
		workers:   map[string]map[string]combinatorStatus{},
		workerErr: map[string]string{},
		fetch: func(_ context.Context, names []string) map[string]map[string]any {
			out := map[string]map[string]any{}
			for _, n := range names {
				if m, ok := meta[n]; ok {
					out[n] = m
				}
			}
			return out
		},
		workerState: func(_ context.Context, token string) (map[string]combinatorStatus, error) {
			return map[string]combinatorStatus{"dash.total": {Name: "dash.total", WaitingFor: []string{"b.y"}}}, nil
		},
	}
	return g
}

func problemTexts(n *traceNode) string {
	var parts []string
	for _, p := range n.Problems {
		parts = append(parts, p.Level+": "+p.Text)
	}
	return strings.Join(parts, "\n")
}

// The trace page answers without building the trace (a service without
// manager or CouchDB would fail to); its placeholder loads the result.
func TestTracePageAnswersBeforeTheTrace(t *testing.T) {
	u, err := newUI(&service{}, newStaticAssets(os.DirFS("web"), false))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/metrics/a.x/trace?back=%2Fmetrics%3Fq%3Da", nil)
	r.Header.Set("HX-Request", "true")
	u.metricTrace(w, r, "a.x")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `hx-get="/metrics/a.x/trace?part=result&amp;back=%2Fmetrics%3Fq%3Da"`) || !strings.Contains(body, "spinner-border") {
		t.Fatalf("%d\n%s", w.Code, body)
	}
}

func TestTraceUpstreamFindsMissingInput(t *testing.T) {
	g := testTraceGraph()
	root := g.upstream(context.Background(), "dash.total", g.fetch(context.Background(), []string{"dash.total"})["dash.total"], 0, map[string]bool{})
	if len(root.Children) != 2 || root.Children[0].Name != "a.x" || root.Children[1].Name != "b.y" {
		t.Fatalf("children = %+v", root.Children)
	}
	if got := problemTexts(root); !strings.Contains(got, "waits for data of: b.y") {
		t.Fatalf("root problems = %q", got)
	}
	if got := problemTexts(root.Children[1]); !strings.Contains(got, "error: No metadata") {
		t.Fatalf("b.y problems = %q", got)
	}
	ax := problemTexts(root.Children[0])
	if !strings.Contains(ax, "Source source-a does not answer") || !strings.Contains(ax, "No recent data") {
		t.Fatalf("a.x problems = %q", ax)
	}
	if root.errors() != 2 {
		t.Fatalf("errors = %d, want 2 (a.x and b.y)", root.errors())
	}
}

func TestTraceRunningWorkerOutweighsDiscovery(t *testing.T) {
	g := testTraceGraph()
	g.clients["transformer-a"] = uiClient{ID: "transformer-a", Active: false}
	ctx := context.Background()
	// dash.total has a worker without error: discovery silence is a warning
	total := g.newNode(ctx, "dash.total", map[string]any{"source": "transformer-a"})
	if got := problemTexts(total); !strings.Contains(got, "warning: transformer-a does not answer discovery, but its worker") {
		t.Fatalf("dash.total problems = %q", got)
	}
	// dash.loop has no worker: the combinator may well be down
	loop := g.newNode(ctx, "dash.loop", map[string]any{"source": "transformer-a"})
	if got := problemTexts(loop); !strings.Contains(got, "error: transformer-a does not answer discovery.") {
		t.Fatalf("dash.loop problems = %q", got)
	}
}

func TestTraceDownstreamRecursesAndHidesCombinatorConsumers(t *testing.T) {
	g := testTraceGraph()
	root := g.downstream(context.Background(), "a.x", g.fetch(context.Background(), []string{"a.x"})["a.x"], 0, map[string]bool{})
	if len(root.Consumers) != 0 {
		t.Fatalf("the combinator is shown through its metric, consumers = %v", root.Consumers)
	}
	total := root.Children[0]
	if total.Name != "dash.total" || len(total.Consumers) != 1 || total.Consumers[0] != "sink-1" {
		t.Fatalf("dash.total = %+v", total)
	}
	if len(total.Children) != 1 || total.Children[0].Name != "dash.loop" {
		t.Fatalf("recursion lost: %+v", total.Children)
	}
}

func TestTraceStopsAtCycles(t *testing.T) {
	g := testTraceGraph()
	g.derived["a.x"] = derivedMetric{Token: "transformer-a", Inputs: []string{"dash.total"}}
	root := g.upstream(context.Background(), "dash.total", map[string]any{}, 0, map[string]bool{})
	var repeats int
	var walk func(*traceNode)
	walk = func(n *traceNode) {
		if n.Repeat {
			repeats++
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	if repeats == 0 {
		t.Fatal("cycle through a.x → dash.total was not cut")
	}
}

func TestTraceCausesFoldAndMetadataIssues(t *testing.T) {
	g := testTraceGraph()
	g.issues["a.x"] = append(g.issues["a.x"], issueRef{"missing_metadata", "info", map[string]any{"type": "missing_metadata", "missing": []any{"description"}}})
	root := g.upstream(context.Background(), "dash.total", map[string]any{"source": "transformer-a"}, 0, map[string]bool{})
	if strings.Contains(problemTexts(root.Children[0]), "incomplete") {
		t.Fatal("metadata issues do not explain missing data")
	}
	causes := root.causes()
	// deepest first; b.y (no metadata) and a.x's source are below the root
	if len(causes) < 2 || causes[0].Name == "dash.total" {
		t.Fatalf("causes = %+v", causes)
	}

	healthy := func(name string) *traceNode { return &traceNode{Name: name, Declared: true} }
	n := &traceNode{Name: "sum", Declared: true}
	for i := 0; i < traceFoldAbove+3; i++ {
		n.Children = append(n.Children, healthy(strings.Repeat("x", i+1)))
	}
	n.Children = append(n.Children, &traceNode{Name: "broken", Problems: []traceProblem{{"error", "down"}}, Declared: true})
	n.fold()
	if len(n.Children) != 1 || n.Children[0].Name != "broken" || len(n.Quiet) != traceFoldAbove+3 {
		t.Fatalf("fold: shown %d, quiet %d", len(n.Children), len(n.Quiet))
	}
	if n.errors() != 1 {
		t.Fatalf("errors after fold = %d", n.errors())
	}
}

package main

import (
	"context"
	"html"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestUITemplatesRender(t *testing.T) {
	u, err := newUI(&service{}, newStaticAssets(os.DirFS("web"), false))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		data any
	}{
		{"metrics", metricsPage{catalogQuery: catalogQuery{Mode: "name", History: "all"}, Metrics: []uiMetric{{Name: "x", Metadata: map[string]any{"historic": true}, Tags: []string{"site=a"}}}, Facets: []catalogFacet{{Field: "site", Selected: "b", Values: []facetValue{{Value: "a", Count: 2}}}}, Total: 1, Exact: true, First: 1, Last: 1, NextURL: "/metrics?offset=100"}},
		{"catalog", metricsPage{catalogQuery: catalogQuery{Mode: "text", History: "live"}, Error: "manager unavailable"}},
		{"metric_detail", metricPage{Name: "x", Source: "source-x", Metadata: map[string]any{"unit": "W"}}},
		{"metric_detail", metricPage{Name: "x", Metadata: map[string]any{"historic": true, "archived": "t"}, WebviewURL: "https://webview.example"}},
		{"workshop", workshopPage{FromSelection: true, Databases: []map[string]any{{"id": "db-a"}}, Combinators: []map[string]any{{"id": "transformer-c"}}}},
		{"metric_consumers", metricPage{Name: "x", Consumers: []string{"sink-x"}}},
		{"metric_storage", metricPage{Name: "x", Database: "db-main"}},
		{"clients", clientsPage{Clients: []uiClient{{ID: "sink-x", Active: true}}}},
		{"client_dependencies", clientsPage{Dependencies: []dependencyEdge{{Source: "source-x", Consumer: "sink-x", Count: 1}}, DependencyTime: time.Now()}},
		{"client_dependencies", clientsPage{DependencyError: "no scan yet"}},
		{"client_detail", clientPage{Token: "sink-x", Config: map[string]any{"type": "sink"}}},
		{"client_detail", clientPage{Token: "grafana", Missing: true, Discovery: map[string]any{"hostname": "h"}}},
		{"clients", clientsPage{Round: &discoveryRound{Time: "2026-10-05T10:00:00Z"}, Show: "silent", Clients: []uiClient{{ID: "sink-x", Configured: true, Discovered: true}, {ID: "grafana", Discovered: true, Active: true}}}},
		{"backup_detail", backupPage{Token: "sink-x", ID: "backup-sink-x-1", ReturnURL: "/clients/sink-x", RestoreURL: "/clients/sink-x/backups/backup-sink-x-1", Current: map[string]any{"x": 1}, Backup: map[string]any{"x": 2}}},
		{"metric_lists", metricLists{Token: "source-x", Produced: []string{"x"}, ProducedTotal: 120, Consumed: []string{"y"}, ConsumedTotal: 60}},
		{"metric_lists", metricLists{Token: "sink-x", ProducedTotal: -1, ProducedError: "manager down", ConsumedError: "no RabbitMQ"}},
		{"raw_config", rawConfigPage{Token: "source-x", Action: "/sources/source-x/config", Target: "#source-message", Config: map[string]any{"a": 1}}},
		{"source_workbench", sourceWorkbench{Token: "source-x", Plugin: "BACnet", ItemNoun: "device", Items: []pluginItem{{ID: "10.0.0.1", Name: "dev", Description: "IP", Metrics: 2}}, Selected: "10.0.0.1", Global: []fieldSpec{{Key: "a", Label: "A", Type: "text"}}, Config: map[string]any{"type": "source-bacnet"}, Answering: true}},
		{"source_workbench", sourceWorkbench{Token: "source-y", Plugin: "generic", ItemNoun: "entry", Generic: true, Config: map[string]any{}}},
		{"source_workbench", sourceWorkbench{Token: "sink-nsca-x", Plugin: "NSCA", ItemNoun: "check", Sink: true, Items: []pluginItem{{ID: "pue", Name: "pue", Metrics: 1}}, Global: []fieldSpec{{Key: "ignored_metrics", Label: "Ignored", Type: "lines", Value: "a.*"}}, Config: map[string]any{}}},
		{"source_metrics_pane", sourceMetricsPane{Token: "sink-nsca-x", ID: "pue", Total: 1, Active: 1, Undeclared: 1, List: pluginMetricList{Static: true, Verb: "monitored", Add: "Add metrics", Metrics: []pluginMetric{{ID: "a.b", Name: "a.b", Active: true}}}}},
		{"source_metrics_pane", sourceMetricsPane{Token: "source-snmp", ID: "collection/c", Total: 1, Active: 1, List: pluginMetricList{Static: true, Verb: "kept", SharedName: "c", UsedBy: []pluginItemRef{{ID: "10.0.0.1", Name: "rack1"}}, AddRow: "OID of a new object", Columns: []pluginColumn{{Key: "suffix", Label: "Suffix", Editable: true, Type: "text"}}, Metrics: []pluginMetric{{ID: ".1.3.6", Active: true}}}}},
		{"source_item_pane", sourceItemPane{Token: "source-x", ID: "a/0", ItemNoun: "entry", SupportsMetrics: true, Fields: []fieldSpec{{Key: "n", Label: "N", Type: "number", Required: true}, {Key: "s", Label: "S", Type: "select", Options: []string{"a", "b"}, Value: "b"}, {Key: "j", Label: "J", Type: "json", Value: "{}"}, {Key: "b", Label: "B", Type: "bool", Value: "true"}, {Key: "p", Label: "P", Type: "password"}, {Key: "l", Label: "L", Type: "label", Value: "x"}, {Type: "note", Value: "hint"}}}},
		{"source_item_pane", sourceItemPane{Token: "source-x", New: true, ItemNoun: "device", Advertised: []pluginItem{{ID: "10.0.0.2", Name: "new"}}}},
		{"source_item_pane", sourceItemPane{Error: "broken"}},
		{"source_metrics_pane", sourceMetricsPane{Token: "source-x", ID: "10.0.0.1", Total: 2, Active: 1, List: pluginMetricList{Note: "partial", Columns: []pluginColumn{{Key: "interval", Label: "Interval", Editable: true, Type: "number"}, {Key: "type", Label: "Type"}}, Metrics: []pluginMetric{{ID: "analogInput-1", Name: "x.a", Active: true, Values: map[string]string{"interval": "60", "type": "analogInput"}}, {ID: "analogInput-2", Missing: true}}}}},
		{"issues", issuesPage{Issues: []map[string]any{{"id": "issue-x", "severity": "warning"}}}},
		{"issues", issuesPage{Scan: healthScanState{Running: true, Phase: "history", Done: 1, Total: 3, LastSuccess: time.Now(), LastDuration: time.Minute, HistoryUnavailable: true, Interval: time.Minute}, Issues: []map[string]any{{"id": "stale-metric-m", "type": "stale", "severity": "error", "scope_type": "metric", "scope": "m", "source": "source-a", "first_seen": "2026-10-05T10:00:00Z", "stale_confirmed": true, "last_timestamp": "x"}, {"id": "backlog-client-db", "type": "backlog", "severity": "warning", "scope_type": "client", "scope": "db-a", "queues": []any{"q"}}}, Owners: []issueOwner{{Name: "source-a", Errors: 1}}, Types: []facetValue{{"stale", 1}}, Severities: []facetValue{{"error", 1}}, Shown: 2, Total: 2}},
		{"workshop", workshopPage{Metrics: []uiMetric{{Name: "x", Metadata: map[string]any{"historic": false}}}, Sources: []map[string]any{{"id": "source-x"}}}},
		{"workshop_metrics", workshopPage{Metrics: []uiMetric{{Name: "x", Metadata: map[string]any{"source": "source-x"}, Min: "1s", Max: "1d", Factor: 10}}, Databases: []map[string]any{{"id": "db-main"}}}},
		{"workshop_metrics", workshopPage{Load: "source", LoadID: "source-x", LoadedOf: 30000, Metrics: []uiMetric{{Name: "x"}}}},
		{"workshop_metrics", workshopPage{Load: "source", LoadID: "source-x", Metrics: []uiMetric{{Name: "s", Database: "db-a", Min: "1s", Max: "1d", Factor: 10, Metadata: map[string]any{"historic": true}}, {Name: "t", Metadata: map[string]any{"historic": true}}}}},
		{"workshop_metrics", workshopPage{Metrics: []uiMetric{{Name: "s", Database: "db-a", Min: "1s", Max: "1d", Factor: 10, Metadata: map[string]any{"historic": true}}, {Name: "n", Min: "1s", Max: "1d", Factor: 10}}, Databases: []map[string]any{{"id": "db-a"}}}},
		{"source_declared", sourceDeclared{Token: "source-x", Counts: []declaredCount{{History: "all", Label: "declared", URL: "/metrics?f.source=source-x", Total: 3, Exact: true}, {History: "undecided", Label: "undecided", URL: "/metrics?history=undecided", Total: 2, Exact: true}}}},
		{"source_declared", sourceDeclared{Token: "source-x", Error: "manager down", Counts: []declaredCount{{History: "all", Label: "declared", URL: "/metrics", Legacy: true}}}},
		{"change_preview", previewPage{ID: "p1", Plan: &changePlan{Summary: "Edit x", Docs: []docChange{{DB: "config", ID: "x", Before: map[string]any{"a": 1.0}, After: map[string]any{"a": 2.0}}}, Reconfigure: []string{"x"}, Skipped: map[string]string{"m": "historic"}, Warnings: []string{"w"}}, ReconfigureChecked: true}},
		{"change_preview", previewPage{Error: "nothing"}},
		{"change_result", changeResultPage{Change: &changeRecord{ID: "change-1", Summary: "Edit x", Status: "applied", Reconfigure: []reconfigureResult{{Token: "x", OK: false, Error: "timeout"}}}, Return: "/clients/x"}},
		{"changes", changesPage{Changes: []*changeRecord{{ID: "change-1", Summary: "Edit x", Status: "applied", User: "alice"}}}},
		{"change_panel", changesPage{Token: "x"}},
		{"change_detail", changeResultPage{Change: &changeRecord{ID: "change-1", Summary: "Edit x", Status: "applied", Docs: []docChange{{DB: "config", ID: "x", Before: map[string]any{"a": 1.0}, Result: "ok"}}}}},
		{"combined", combinedOverview{Tokens: []string{"transformer-a"}}},
		{"combined", combinedOverview{Tokens: []string{"transformer-a", "transformer-b"}, Query: "x", OnlyProblems: true}},
		{"metadata", metadataPage{History: "all", Coverage: coverage{Total: 10, Fields: []fieldCoverage{{"site", 4, 2}, {"room", 10, 3}}}, Required: map[string]bool{"site": true}}},
		{"metadata_field", metadataFieldPage{Field: "room", History: "all", Values: []facetValue{{"r1", 2}}, Similar: [][]facetValue{{{"Lab", 2}, {"lab", 1}}}}},
		{"metric_detail", metricPage{Name: "m", Metadata: map[string]any{"site": "b"}}},
		{"metric_undeclared", metricPage{Name: "a.m", Prefix: "a"}},
		{"metric_undeclared", metricPage{Name: "m", Panel: true}},
		{"overview", overviewPage{Metrics: 10, Undecided: 2, Clients: 3, Answering: 2, Silent: 1, Errors: 1, Attention: []attentionItem{{Severity: "error", Title: "No recent data", Scope: "m", Href: "/metrics/m"}}, Changes: []*changeRecord{{ID: "c1", Summary: "s", Status: "failed", Time: "2026-10-05T10:00:00Z"}}}},
		{"overview", overviewPage{MetricsError: true}},
		{"combined", combinedOverview{Tokens: []string{"transformer-c"}}},
		{"combined", combinedOverview{Error: "couch down"}},
		{"combined_metrics", buildCombinedPage("transformer-c", map[string]any{"metrics": map[string]any{"x": map[string]any{"expression": map[string]any{"operation": "sum", "inputs": []any{"a", "b"}}}, "y": map[string]any{}}}, map[string]combinatorStatus{"x": {}}, "", false, 0)},
		{"combined_metrics", combinedPage{Token: "transformer-c", All: 3, StateError: "timeout"}},
		{"combinator_editor", combinatorEditorPage{Token: "transformer-c", Name: "x", Expression: `{"operation":"sum","inputs":["a"]}`, Existing: true, Unit: "W", Status: &combinatorStatus{LastError: "boom", WaitingFor: []string{"a"}, LastOutput: time.Now()}}},
		{"combine_dialog", combineDialogPage{Transformers: []string{"transformer-c"}}},
		{"combine_dialog", combineDialogPage{}},
		{"metric_trace_result", tracePage{Name: "x", Self: &traceNode{Name: "x", Declared: true, Source: "source-s", Consumers: []string{"db-a"}}, Up: &traceNode{Name: "x", Declared: true}, Down: &traceNode{Name: "x", Declared: true}, Causes: []traceCause{{Name: "a", Text: "Source s does not answer discovery."}}, FreshAt: time.Now().Add(-time.Minute)}},
		{"metric_trace_result", tracePage{Name: "x", Self: &traceNode{Name: "x", Declared: true, Source: "source-s", Consumers: []string{"db-a"}}, Up: &traceNode{Name: "x", Declared: true}, Down: &traceNode{Name: "x", Declared: true}, Causes: []traceCause{{Name: "a", Text: "Source s does not answer discovery."}}, MoreCauses: 2}},
		{"metric_trace_result", tracePage{Name: "x", Self: &traceNode{Name: "x", Declared: true, Source: "source-s", Consumers: []string{"db-a"}}, Up: &traceNode{Name: "x", Declared: true, Via: "transformer-c", Children: []*traceNode{{Name: "a", Source: "source-s"}, {Name: "b", Source: "source-s", Repeat: true}}}, Down: &traceNode{Name: "x", Declared: true}}},
		{"metric_trace", tracePage{Name: "x", Back: "/metrics?q=x"}},
		{"selection", nil},
		{"selection_metrics", selectionPage{Undeclared: 1, Rows: []selectionRow{{Name: "a.b", Declared: true, Metadata: map[string]any{"source": "source-a", "unit": "W", "rate": 1, "historic": true, "description": "d"}, Database: "db-a", Issue: "error"}, {Name: "gone.x"}}}},
		{"selection_metrics", selectionPage{}},
		{"metric_trace_result", tracePage{Name: "x", Error: "manager unavailable"}},
		{"metric_source_config", sourceLocation{Name: "x", Source: "transformer-c", Exact: "/workshop/combinators/transformer-c/x", Entry: map[string]any{"expression": map[string]any{"operation": "sum"}}}},
		{"metric_source_config", sourceLocation{Name: "x", Source: "source-s", Hits: []configHit{{Path: []string{"hosts", "0"}, Matched: []string{"x"}, URL: "/sources/source-s"}}, Entry: map[string]any{"host": "h"}, EntryPath: []string{"hosts", "0"}}},
		{"metric_source_config", sourceLocation{Name: "x", Source: "source-s", Entry: map[string]any{"prefix": "p"}}},
		{"metric_source_config", sourceLocation{Name: "x", Error: "The metric's metadata names no source."}},
		{"workshop", workshopPage{Combinators: []map[string]any{{"id": "transformer-c", "metrics": map[string]any{"x": map[string]any{}, "y": map[string]any{}}}}}},
		{"combinator_editor", combinatorEditorPage{Token: "transformer-combinator", Name: "x", Expression: `{"operation":"sum","inputs":[]}`}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/", nil)
			u.render(w, r, test.name, "test", test.data)
			if w.Code != 200 {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if w.Body.Len() == 0 {
				t.Fatal("empty output")
			}
			if test.name == "clients" && !strings.Contains(w.Body.String(), `data-client-token="sink-x"`) {
				t.Fatal("client row is missing topology filter token")
			}
			if pane, ok := test.data.(sourceMetricsPane); ok && pane.List.SharedName != "" {
				body := w.Body.String()
				for _, want := range []string{"Queried by", ">rack1<", "removed on save", `name="new.key"`, `name="new.suffix"`, `form="rename-shared"`, `id="rename-shared"`, "Objects of c", "1 of 1 kept"} {
					if !strings.Contains(body, want) {
						t.Errorf("shared object list lacks %q", want)
					}
				}
			}
			if pane, ok := test.data.(sourceMetricsPane); ok && pane.List.Static && pane.List.Add != "" {
				body := w.Body.String()
				for _, want := range []string{">not declared<", "1 of these metrics is not declared", `name="add_metrics"`, "1 of 1 monitored"} {
					if !strings.Contains(body, want) {
						t.Errorf("configured-only metric list lacks %q", want)
					}
				}
				if strings.Contains(body, "Rediscover") {
					t.Error("configured-only metric list offers Rediscover")
				}
			}
		})
	}
}

func TestTopologyGraphMarkup(t *testing.T) {
	u, err := newUI(&service{}, newStaticAssets(os.DirFS("web"), false))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/clients/dependencies", nil)
	edges := []dependencyEdge{{Source: "source-x", Consumer: "sink-x", Count: 7, Rate: 3.5, Unrated: 1}}
	graph := topologyGraph{Edges: edges, Nodes: []topologyNode{{Token: "sink-x", Known: true}, {Token: "source-x", Declared: 9, Rate: 4, Known: true}}}
	u.render(w, r, "client_dependencies", "Dependencies", clientsPage{Dependencies: edges, Graph: graph, DependencyTime: time.Now()})
	body := w.Body.String()
	if !strings.Contains(body, `<script src="/topology.js?v=`) {
		t.Fatal("base page does not load topology script")
	}
	match := regexp.MustCompile(`data-topology="([^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("topology data attribute missing")
	}
	decoded := html.UnescapeString(match[1])
	want := `{"nodes":[{"token":"sink-x","declared":0,"rate":0,"known":true},{"token":"source-x","declared":9,"rate":4,"known":true}],"edges":[{"source":"source-x","consumer":"sink-x","count":7,"rate":3.5,"unrated":1}]}`
	if decoded != want {
		t.Fatalf("unexpected topology JSON: %s", decoded)
	}
	if !strings.Contains(body, `value="rate"`) || !strings.Contains(body, "3.5 Hz") || !strings.Contains(body, "1 without rate") {
		t.Fatal("measure switch or rates in the table missing")
	}
}

func TestFilterChangesCountsTabsWithinTheQuery(t *testing.T) {
	changes := []*changeRecord{
		{ID: "1", Summary: "Edit source-a", Status: changeApplied},
		{ID: "2", Summary: "Edit source-a", Status: changeFailed},
		{ID: "3", Summary: "Edit db-b", Status: changeApplied, Docs: []docChange{{ID: "db-b"}}},
	}
	p := filterChanges(changes, "", "SOURCE-a", "problems")
	if p.States[0].Count != 2 || p.States[1].Count != 1 || len(p.Changes) != 1 || p.Changes[0].ID != "2" {
		t.Fatalf("tabs %+v, changes %d", p.States, len(p.Changes))
	}
	if p := filterChanges(changes, "", "db-b", ""); len(p.Changes) != 1 || p.All != 1 {
		t.Fatalf("document ids should match: %+v", p)
	}
}

func TestIssuesPageWithKeepsOtherFilters(t *testing.T) {
	p := issuesPage{Query: "rabbit", Severity: "warning", Owner: "source-a"}
	if got := p.With("owner", ""); got != "/problems?q=rabbit&severity=warning" {
		t.Fatalf("remove owner: %s", got)
	}
	if got := (issuesPage{}).With(); got != "/problems" {
		t.Fatalf("no filters: %s", got)
	}
}

func TestMetricSourceRejectsMissingOrInvalidValues(t *testing.T) {
	for _, metadata := range []map[string]any{
		{},
		{"source": nil},
		{"source": ""},
		{"source": "   "},
		{"source": 42},
	} {
		if source, ok := metricSource(metadata); ok {
			t.Fatalf("metricSource(%v) = %q, true; want no source", metadata, source)
		}
	}
	if source, ok := metricSource(map[string]any{"source": " source-x "}); !ok || source != "source-x" {
		t.Fatalf("metricSource did not normalize valid source: %q, %v", source, ok)
	}
}

func TestBuildDependencyEdges(t *testing.T) {
	metadata := map[string]string{
		"metric.valid":        "source-x",
		"metric.unconfigured": "source-missing",
	}
	bindings := []rabbitBinding{
		{Destination: "sink-x-a1-data", RoutingKey: "metric.valid"},
		{Destination: "anonymous-a1-data", RoutingKey: "metric.valid"},
		{Destination: "sink-x-data", RoutingKey: "metric.nil"},
		{Destination: "sink-x-data", RoutingKey: "metric.unconfigured"},
	}
	metadata["metric.slow"] = "source-x"
	bindings = append(bindings, rabbitBinding{Destination: "sink-x-data", RoutingKey: "metric.slow"})
	rates := map[string]float64{"metric.valid": 10}
	tokens := []string{"source-x", "sink-x"}
	got := buildDependencyEdges(metadata, rates, bindings, tokens)
	want := []dependencyEdge{
		{Source: "source-x", Consumer: "anonymous-a1", Count: 1, Rate: 10},
		{Source: "source-x", Consumer: "sink-x", Count: 2, Rate: 10, Unrated: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("edge %d = %v, want %v", i, got[i], want[i])
		}
	}
	if tokens[0] != "source-x" {
		t.Fatal("the caller's token list must not be reordered")
	}
	nodes := buildTopologyNodes(got, metadata, rates, tokens)
	if len(nodes) != 3 || nodes[0].Token != "anonymous-a1" || nodes[0].Known || nodes[2].Token != "source-x" || nodes[2].Declared != 2 || nodes[2].Rate != 10 || !nodes[2].Known {
		t.Fatalf("nodes = %+v", nodes)
	}
}

func TestSourceClientWithoutConfigurationStillOffersCreation(t *testing.T) {
	s, _ := testService(t)
	db, _ := s.issueDBOrMemory()
	_ = db.putDiscovered(context.Background(), "source-discovered", map[string]any{"hostname": "meter"})
	u, err := newUI(s, newStaticAssets(os.DirFS("web"), false))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	u.ServeHTTP(w, httptest.NewRequest("GET", "/clients/source-discovered", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Create configuration") {
		t.Fatalf("discovered source inaccessible: %d %s", w.Code, w.Body.String())
	}
}

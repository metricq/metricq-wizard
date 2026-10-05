package main

import (
	"html"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestUITemplatesRender(t *testing.T) {
	u, err := newUI(&service{}, os.DirFS("web"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		data any
	}{
		{"metrics", metricsPage{catalogQuery: catalogQuery{Mode: "name", State: "all"}, Metrics: []uiMetric{{Name: "x", Metadata: map[string]any{"historic": true}, Tags: []string{"site=a"}}}, Facets: []catalogFacet{{Field: "site", Selected: "b", Values: []facetValue{{Value: "a", Count: 2}}}}, Total: 1, Exact: true, First: 1, Last: 1, NextURL: "/metrics?offset=100"}},
		{"catalog", metricsPage{catalogQuery: catalogQuery{Mode: "text", State: "other"}, Error: "manager unavailable"}},
		{"metric_detail", metricPage{Name: "x", Source: "source-x", Metadata: map[string]any{"unit": "W"}}},
		{"metric_detail", metricPage{Name: "x", Metadata: map[string]any{"historic": true, "archived": "t"}, WebviewURL: "https://webview.example"}},
		{"workshop", workshopPage{FromSelection: true, Databases: []map[string]any{{"id": "db-a"}}, Combinators: []map[string]any{{"id": "transformer-c"}}}},
		{"metric_consumers", metricPage{Name: "x", Consumers: []string{"sink-x"}}},
		{"metric_storage", metricPage{Name: "x", Database: "db-main"}},
		{"clients", clientsPage{Clients: []uiClient{{ID: "sink-x", Active: true}}}},
		{"client_dependencies", clientsPage{Dependencies: []dependencyEdge{{Source: "source-x", Consumer: "sink-x", Count: 1}}}},
		{"client_detail", clientPage{Token: "sink-x", Config: map[string]any{"type": "sink"}}},
		{"client_detail", clientPage{Token: "grafana", Missing: true, Discovery: map[string]any{"hostname": "h"}}},
		{"clients", clientsPage{Round: &discoveryRound{Time: "2026-10-05T10:00:00Z"}, Show: "silent", Clients: []uiClient{{ID: "sink-x", Configured: true, Discovered: true}, {ID: "grafana", Discovered: true, Active: true}}}},
		{"backup_detail", backupPage{Token: "sink-x", ID: "backup-sink-x-1", ReturnURL: "/clients/sink-x", RestoreURL: "/clients/sink-x/backups/backup-sink-x-1", Current: map[string]any{"x": 1}, Backup: map[string]any{"x": 2}}},
		{"metric_lists", metricLists{Produced: []string{"x"}, Consumed: []string{"y"}}},
		{"sources", sourcesPage{Sources: []map[string]any{{"id": "source-x", "type": "dummy"}}}},
		{"source_detail", sourcePage{Token: "source-x", Config: map[string]any{"type": "dummy"}, Groups: []sourceConfigGroup{{Name: "channels", Items: []any{map[string]any{"name": "x"}}}}, MapGroups: []sourceConfigMapGroup{{Name: "devices", Items: []sourceConfigMapItem{{Key: "127.0.0.1", Value: map[string]any{}}}}}}},
		{"source_metrics", metricLists{Produced: []string{"x"}}},
		{"source_item", sourceItemPage{Token: "source-x", Group: "channels", Index: 0, Item: map[string]any{"name": "x"}}},
		{"source_item_metrics", sourceMetricsPage{Token: "source-x", Group: "channels", Metrics: []sourceMetricChoice{{ID: "voltage", Name: "x.voltage", Active: true}}}},
		{"http_source_metrics", httpMetricsPage{Token: "source-http", Host: "example.test", Path: "/metrics", Metrics: []httpMetricChoice{{Key: "power", Name: "meter.power", Value: "1", Active: true}}}},
		{"source_map_item", sourceMapItemPage{Token: "source-x", Group: "devices", Key: "127.0.0.1", Item: map[string]any{"name": "x"}}},
		{"bacnet_devices", bacnetDevicesPage{Token: "source-x", Devices: []bacnetDevice{{IP: "127.0.0.1", Name: "device", ID: 1, Config: map[string]any{}}}}},
		{"bacnet_objects", bacnetObjectsPage{Token: "source-x", IP: "127.0.0.1", Objects: []bacnetObject{{ID: "analog-input-1", Name: "value", Interval: 60}}}},
		{"issues", issuesPage{Issues: []map[string]any{{"id": "issue-x", "severity": "warning"}}}},
		{"issues", issuesPage{Scan: healthScanState{Running: true, Phase: "history", Done: 1, Total: 3, LastSuccess: time.Now(), LastDuration: time.Minute, HistoryUnavailable: true, Interval: time.Minute}, Issues: []map[string]any{{"id": "stale-metric-m", "type": "stale", "severity": "error", "scope_type": "metric", "scope": "m", "source": "source-a", "first_seen": "2026-10-05T10:00:00Z", "stale_confirmed": true, "last_timestamp": "x"}, {"id": "backlog-client-db", "type": "backlog", "severity": "warning", "scope_type": "client", "scope": "db-a", "queues": []any{"q"}}}, Owners: []issueOwner{{Name: "source-a", Errors: 1}}, Types: []facetValue{{"stale", 1}}, Severities: []facetValue{{"error", 1}}, Shown: 2, Total: 2}},
		{"workshop", workshopPage{Metrics: []uiMetric{{Name: "x", Metadata: map[string]any{"historic": false}}}, Sources: []map[string]any{{"id": "source-x"}}}},
		{"workshop_metrics", workshopPage{Metrics: []uiMetric{{Name: "x", Metadata: map[string]any{"source": "source-x"}, Min: "1s", Max: "1d", Factor: 10}}, Databases: []map[string]any{{"id": "db-main"}}}},
		{"change_preview", previewPage{ID: "p1", Plan: &changePlan{Summary: "Edit x", Docs: []docChange{{DB: "config", ID: "x", Before: map[string]any{"a": 1.0}, After: map[string]any{"a": 2.0}}}, Reconfigure: []string{"x"}, Skipped: map[string]string{"m": "historic"}, Warnings: []string{"w"}}, ReconfigureChecked: true}},
		{"change_preview", previewPage{Error: "nothing"}},
		{"change_result", changeResultPage{Change: &changeRecord{ID: "change-1", Summary: "Edit x", Status: "applied", Reconfigure: []reconfigureResult{{Token: "x", OK: false, Error: "timeout"}}}, Return: "/clients/x"}},
		{"changes", changesPage{Changes: []*changeRecord{{ID: "change-1", Summary: "Edit x", Status: "applied", User: "alice"}}}},
		{"change_panel", changesPage{Token: "x"}},
		{"change_detail", changeResultPage{Change: &changeRecord{ID: "change-1", Summary: "Edit x", Status: "applied", Docs: []docChange{{DB: "config", ID: "x", Before: map[string]any{"a": 1.0}, Result: "ok"}}}}},
		{"metadata", metadataPage{State: "all", Coverage: coverage{Total: 10, Fields: []fieldCoverage{{"site", 4, 2}, {"room", 10, 3}}}, Required: map[string]bool{"site": true}}},
		{"metadata_field", metadataFieldPage{Field: "room", State: "all", Values: []facetValue{{"r1", 2}}, Similar: [][]facetValue{{{"Lab", 2}, {"lab", 1}}}}},
		{"metadata_assign", metadataAssignPage{Fields: []string{"site"}, Values: []facetValue{{"a", 1}}}},
		{"metric_detail", metricPage{Name: "m", Metadata: map[string]any{"site": "b"}, WizardFields: map[string]wizardField{"site": {ChangeID: "c1", User: "alice", Value: "a", Overwritten: true}}}},
		{"inbox", inboxPage{Inbox: &inbox{Proposals: []proposal{{Key: "persist:r", Kind: proposalPersist, Title: "Store in db-a", Why: "rule r", Metrics: []proposalMetric{{"m.a", "1s … 1d"}}}}, Unmatched: []string{"u.a"}, UnmatchedTotal: 3, Warnings: []string{"w"}}}},
		{"inbox", inboxPage{Inbox: &inbox{}}},
		{"rules", rulesPage{Rules: []rule{{ID: "rule-a", Name: "a", Action: ruleActionFields, Fields: map[string]string{"room": "x"}}}}},
		{"rule_form", ruleFormPage{New: true, Rule: rule{Action: ruleActionPersist}, Databases: []string{"db-a"}}},
		{"rule_form", ruleFormPage{Rule: rule{ID: "rule-a", Name: "a", Action: ruleActionFields}, Fields: "room={room}"}},
		{"rule_test", ruleTestPage{Total: 1, Examples: []proposalMetric{{"m", "room=x"}}}},
		{"combinator_editor", combinatorEditorPage{Token: "transformer-c", Name: "x", Expression: `{"operation":"sum","inputs":["a"]}`, Existing: true, Unit: "W", Status: &combinatorStatus{LastError: "boom", WaitingFor: []string{"a"}, LastOutput: time.Now()}}},
		{"combine_dialog", combineDialogPage{Transformers: []string{"transformer-c"}}},
		{"combine_dialog", combineDialogPage{}},
		{"workshop", workshopPage{Combinators: []map[string]any{{"id": "transformer-c", "metrics": map[string]any{"x": map[string]any{}, "y": map[string]any{}}}}, States: map[string]map[string]combinatorStatus{"transformer-c": {"x": {}}}, StateErrors: map[string]string{}}},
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
		})
	}
}

func TestDependencyWheelMarkup(t *testing.T) {
	u, err := newUI(&service{}, os.DirFS("web"))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/clients/dependencies", nil)
	u.render(w, r, "client_dependencies", "Dependencies", clientsPage{Dependencies: []dependencyEdge{{Source: "source-x", Consumer: "sink-x", Count: 7}}})
	body := w.Body.String()
	if !strings.Contains(body, `<script src="/topology.js" defer></script>`) {
		t.Fatal("base page does not load topology script")
	}
	if !strings.Contains(body, `<svg viewBox="0 0 800 800"`) || !strings.Contains(body, "source-x → sink-x: 7 metrics") {
		t.Fatal("server-rendered dependency wheel missing")
	}
	match := regexp.MustCompile(`data-dependencies="([^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("dependency data attribute missing")
	}
	decoded := html.UnescapeString(match[1])
	if decoded != `[{"source":"source-x","consumer":"sink-x","count":7}]` {
		t.Fatalf("unexpected dependency JSON: %s", decoded)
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
	metadata := []map[string]any{
		{"id": "metric.valid", "source": "source-x"},
		{"id": "metric.nil", "source": nil},
		{"id": "metric.unconfigured", "source": "source-missing"},
	}
	bindings := []rabbitBinding{
		{Destination: "sink-x-a1-data", RoutingKey: "metric.valid"},
		{Destination: "anonymous-a1-data", RoutingKey: "metric.valid"},
		{Destination: "sink-x-data", RoutingKey: "metric.nil"},
		{Destination: "sink-x-data", RoutingKey: "metric.unconfigured"},
	}
	got := buildDependencyEdges(metadata, bindings, []string{"source-x", "sink-x"})
	want := []dependencyEdge{
		{Source: "source-x", Consumer: "anonymous-a1", Count: 1},
		{Source: "source-x", Consumer: "sink-x", Count: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("edge %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestSourceClientWithoutConfigurationStillOffersCreation(t *testing.T) {
	s, fake := testService(t)
	fake.put("clients", "source-discovered", map[string]any{"hostname": "meter"})
	u, err := newUI(s, os.DirFS("web"))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	u.ServeHTTP(w, httptest.NewRequest("GET", "/clients/source-discovered", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Create configuration") {
		t.Fatalf("discovered source inaccessible: %d %s", w.Code, w.Body.String())
	}
}

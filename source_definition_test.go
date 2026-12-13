package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

func httpSourceFixture() map[string]any {
	return map[string]any{"type": "source-http", "interval": 1, "hosts": []any{map[string]any{"hosts": "meter.example", "names": "elab.rack12", "description": "Rack 12", "metrics": map[string]any{"power": map[string]any{"path": "/data", "plugin": "json", "plugin_params": map[string]any{"json_path": "$.power"}, "description": "Power", "unit": "W"}}}}}
}
func TestSourceDefinitionUsesPrefixAndEditsOnlyConfig(t *testing.T) {
	s, fake := testService(t)
	ctx := context.Background()
	fake.put("config", "source-http", httpSourceFixture())
	fake.put("metadata", "elab.rack12.power", map[string]any{"source": "source-http", "description": "Rack 12 Power", "unit": "W"})
	def, err := s.metricDefinition(ctx, "elab.rack12.power")
	if err != nil {
		t.Fatal(err)
	}
	if def.Key != "power" || def.Prefix != "Rack 12" || def.Description != "Power" {
		t.Fatalf("wrong mapping: %+v", def)
	}
	plan, err := s.planMetricDefinition(ctx, def.Name, def.Source, def.Hash, "Input power", "kW")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Docs) != 1 || plan.Docs[0].DB != "config" || plan.Reconfigure[0] != "source-http" {
		t.Fatalf("wrong plan: %+v", plan)
	}
	check := plan.MetadataChecks[0]
	if check.Expected["description"] != "Rack 12 Input power" {
		t.Fatalf("prefix lost: %+v", check)
	}
	record, err := s.applyChange(ctx, plan, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if record.MetadataChecks[0].Status != "not_requested" {
		t.Fatal("claimed activation without reconfigure")
	}
	if fake.get("metadata", def.Name)["description"] != "Rack 12 Power" {
		t.Fatal("wizard wrote source metadata")
	}
	config := fake.get("config", def.Source)
	actual, err := httpDefinition(config, def.Name)
	if err != nil || actual.Description != "Input power" || actual.Unit != "kW" {
		t.Fatalf("config: %+v %v", actual, err)
	}
	entry := config["hosts"].([]any)[0].(map[string]any)["metrics"].(map[string]any)["power"].(map[string]any)
	if entry["path"] != "/data" || entry["plugin"] != "json" || entry["plugin_params"].(map[string]any)["json_path"] != "$.power" {
		t.Fatal("unrelated source settings changed")
	}
	if fake.count("config_backup") != 1 {
		t.Fatal("missing backup")
	}
}
func TestSourceDefinitionRejectsAmbiguousAndExpandedNames(t *testing.T) {
	for _, kind := range []string{"expanded", "multiple", "duplicate", "missing", "type"} {
		t.Run(kind, func(t *testing.T) {
			c := httpSourceFixture()
			hosts := c["hosts"].([]any)
			host := hosts[0].(map[string]any)
			switch kind {
			case "expanded":
				host["names"] = "elab.rack[1-12]"
			case "multiple":
				host["names"] = []any{"elab.rack12", "elab.rack13"}
			case "duplicate":
				c["hosts"] = append(hosts, deepCopy(host))
			case "missing":
				host["names"] = "other"
			case "type":
				c["type"] = "source-bacnet"
			}
			if _, err := httpDefinition(c, "elab.rack12.power"); err == nil {
				t.Fatal("unsafe mapping accepted")
			}
		})
	}
}
func TestSourceDefinitionRejectsStaleHashAndUnitRemoval(t *testing.T) {
	s, fake := testService(t)
	ctx := context.Background()
	fake.put("config", "source-http", httpSourceFixture())
	fake.put("metadata", "elab.rack12.power", map[string]any{"source": "source-http", "unit": "W"})
	d, _ := s.metricDefinition(ctx, "elab.rack12.power")
	for _, values := range [][3]string{{"", d.Source, "W"}, {"stale", d.Source, "W"}, {d.Hash, "source-other", "W"}, {d.Hash, d.Source, ""}} {
		if _, err := s.planMetricDefinition(ctx, d.Name, values[1], values[0], "new", values[2]); err == nil {
			t.Fatalf("accepted invalid edit: %v", values)
		}
	}
	plan, err := s.planMetricDefinition(ctx, d.Name, d.Source, d.Hash, "new", "W")
	if err != nil {
		t.Fatal(err)
	}
	fake.put("metadata", d.Name, map[string]any{"source": "source-other"})
	if _, err = s.applyChange(ctx, plan, "alice", "", nil); err == nil {
		t.Fatal("applied after producer changed")
	}
}
func TestMetadataVerificationDistinguishesActivationAndDeclaration(t *testing.T) {
	s, fake := testService(t)
	fake.put("metadata", "a.power", map[string]any{"source": "source-a", "unit": "kW"})
	checks := []metadataCheck{{Metric: "a.power", Source: "source-a", Expected: map[string]any{"source": "source-a", "unit": "kW"}}}
	for _, tc := range []struct {
		results []reconfigureResult
		status  string
	}{{nil, "not_requested"}, {[]reconfigureResult{{Token: "source-a", OK: false}}, "reconfigure_failed"}, {[]reconfigureResult{{Token: "source-a", OK: true}}, "observed"}} {
		got := s.checkDeclarations(context.Background(), checks, tc.results)
		if got[0].Status != tc.status {
			t.Fatalf("got %s want %s", got[0].Status, tc.status)
		}
	}
	checks[0].Expected["unit"] = "W"
	if got := s.checkDeclarations(context.Background(), checks, []reconfigureResult{{Token: "source-a", OK: true}}); got[0].Status != "pending" {
		t.Fatal("RPC acceptance confused with matching metadata")
	}
}
func TestSourceEditorHTTPFlow(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "source-http", httpSourceFixture())
	fake.put("metadata", "elab.rack12.power", map[string]any{"source": "source-http"})
	u, err := newUI(s, newStaticAssets(os.DirFS("web"), false))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	u.ServeHTTP(w, httptest.NewRequest("GET", "/metrics/elab.rack12.power/definition?back=%2Fmetrics%3Fq%3Dpower", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="description" value="Power"`) || !strings.Contains(w.Body.String(), `name="back" value="/metrics?q=power"`) {
		t.Fatalf("editor: %d %s", w.Code, w.Body.String())
	}
	def, _ := s.metricDefinition(context.Background(), "elab.rack12.power")
	form := url.Values{"source": {def.Source}, "config_hash": {def.Hash}, "description": {"new"}, "unit": {"W"}, "back": {"/metrics?q=power"}}
	req := httptest.NewRequest(http.MethodPost, "/metrics/elab.rack12.power/definition", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	w = httptest.NewRecorder()
	u.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Review before applying") || w.Header().Get("HX-Retarget") != "#modal" {
		t.Fatalf("preview: %s", w.Body.String())
	}
	if fake.count(changesDB) != 0 {
		t.Fatal("preview applied a change")
	}
	id := regexp.MustCompile(`/changes/pending/([0-9a-f]+)`).FindStringSubmatch(w.Body.String())
	if id == nil {
		t.Fatalf("no pending change in the preview: %s", w.Body.String())
	}
	if plan, err := s.takePending(context.Background(), id[1]); err != nil || plan == nil || plan.Return != "/metrics?inspect=elab.rack12.power&q=power" {
		t.Fatalf("lost catalog context: %+v, %v", plan, err)
	}
}
func TestMetricBackRejectsExternalAndNonCatalogPaths(t *testing.T) {
	for _, raw := range []string{"//evil.test/metrics", "https://evil.test/metrics", "/clients", "/metrics/other"} {
		if metricBack(raw) != "/metrics" {
			t.Fatalf("unsafe back URL: %s", raw)
		}
	}
	if metricBack("/metrics?q=power&offset=100") != "/metrics?q=power&offset=100" {
		t.Fatal("catalog context lost")
	}
}

package main

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// shaped like the production reporters: no nsca section, overrides with
// exact names and prefixes
const nscaSample = `{
  "reporting_host": "--metricq--",
  "resend_interval": "3min",
  "overrides": {"ignored_metrics": ["lzr.a.b", "lzr.off.*"]},
  "checks": {
    "source_bacnet_lzr": {"metrics": ["lzr.a.b", "lzr.a.c", "lzr.off.x"], "timeout": "900s", "transition_debounce_window": "60s"},
    "pue": {"metrics": ["lzr.pue"], "warning_above": 1.4, "critical_above": 1.6, "ignore": [0],
      "transition_postprocessing": {"type": "soft_fail", "max_fail_count": 5}, "future_key": true}
  }
}`

func TestNSCAPluginChosen(t *testing.T) {
	cfg := cfgFrom(t, nscaSample)
	if got := pluginFor("sink-nsca-reporter-lzr", cfg); reflect.TypeOf(got) != reflect.TypeOf(nscaPlugin{}) {
		t.Fatalf("got %T", got)
	}
	if !hasWorkbench("sink-nsca-reporter-lzr", cfg) || hasWorkbench("sink-other", cfgFrom(t, `{"x":1}`)) || !hasWorkbench("source-x", cfgFrom(t, `{}`)) {
		t.Error("hasWorkbench")
	}
	if sourceItemURL("sink-nsca-x", "pue") != "/clients/sink-nsca-x?item=pue" || sourceItemURL("source-x", "") != "/sources/source-x" {
		t.Error(sourceItemURL("sink-nsca-x", "pue"))
	}
}

func TestNSCAItemsAndMetrics(t *testing.T) {
	cfg := cfgFrom(t, nscaSample)
	p := nscaPlugin{}
	items, _ := p.Items(context.Background(), pluginEnv{}, cfg)
	if len(items) != 2 || items[0].ID != "pue" || items[0].Metrics != 1 || items[0].Description != "warn >1.4 · crit >1.6" || items[1].Description != "timeout 900s" {
		t.Fatalf("%+v", items)
	}
	list, err := p.Metrics(context.Background(), pluginEnv{}, cfg, "source_bacnet_lzr")
	if err != nil || !list.Static || len(list.Metrics) != 3 || len(list.Columns) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	got := []string{}
	for _, m := range list.Metrics {
		got = append(got, m.Values["override"])
	}
	if !reflect.DeepEqual(got, []string{"ignored by lzr.a.b", "", "ignored by lzr.off.*"}) {
		t.Error(got)
	}
	// untick one, add two (one already present), keep the order
	if err := p.SaveMetrics(cfg, "source_bacnet_lzr", []string{"lzr.a.b", "lzr.off.x"}, url.Values{"add_metrics": {"lzr.new.one\nlzr.a.b, lzr.new.two"}}); err != nil {
		t.Fatal(err)
	}
	if got := nscaMetrics(nscaChecks(cfg)["source_bacnet_lzr"].(map[string]any)); !reflect.DeepEqual(got, []string{"lzr.a.b", "lzr.off.x", "lzr.new.one", "lzr.new.two"}) {
		t.Error(got)
	}
	if err := p.SaveMetrics(cfg, "pue", nil, url.Values{}); err == nil {
		t.Error("a check without metrics was accepted")
	}
}

func checkForm(extra map[string]string) url.Values {
	v := url.Values{"name": {"pue"}, "postprocessing": {"soft_fail"}, "max_fail_count": {"5"}, "warning_above": {"1.4"}, "critical_above": {"1.6"}, "ignore": {"0"}}
	for k, x := range extra {
		v.Set(k, x)
	}
	return v
}

func TestNSCASaveCheck(t *testing.T) {
	cfg := cfgFrom(t, nscaSample)
	p := nscaPlugin{}
	before, _ := json.Marshal(nscaChecks(cfg)["pue"])
	if _, _, err := p.SaveItem(cfg, "pue", checkForm(nil)); err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(nscaChecks(cfg)["pue"]); string(after) != string(before) {
		t.Errorf("an unchanged form changed the check:\n%s\n%s", before, after)
	}
	bad := map[string]map[string]string{
		"ranges":       {"warning_above": "2"},
		"strict":       {"warning_below": "1.4"},
		"duration":     {"timeout": "5 fortnights"},
		"name":         {"name": "has space"},
		"exists":       {"name": "source_bacnet_lzr"},
		"soft fail":    {"max_fail_count": ""},
		"ignored list": {"ignore": "0, zero"},
	}
	for label, extra := range bad {
		if _, _, err := p.SaveItem(cfgFrom(t, nscaSample), "pue", checkForm(extra)); err == nil {
			t.Errorf("%s: accepted", label)
		}
	}
	// rename, change ranges, drop postprocessing; unknown keys stay
	id, _, err := p.SaveItem(cfg, "pue", checkForm(map[string]string{"name": "PUE_LZR", "postprocessing": "", "timeout": "5min", "ignore": ""}))
	if err != nil || id != "PUE_LZR" || nscaChecks(cfg)["pue"] != nil {
		t.Fatal(id, err)
	}
	check := nscaChecks(cfg)["PUE_LZR"].(map[string]any)
	if check["timeout"] != "5min" || check["transition_postprocessing"] != nil || check["ignore"] != nil || check["future_key"] != true || len(nscaMetrics(check)) != 1 {
		t.Errorf("%v", check)
	}
	// a new check needs metrics
	if _, _, err := p.SaveItem(cfg, "", url.Values{"name": {"NEW"}}); err == nil {
		t.Error("new check without metrics")
	}
	if id, _, err := p.SaveItem(cfg, "", url.Values{"name": {"NEW"}, "metrics": {"a.b\na.c\n"}, "timeout": {"1min"}}); err != nil || id != "NEW" {
		t.Fatal(err)
	}
	if got := nscaMetrics(nscaChecks(cfg)["NEW"].(map[string]any)); !reflect.DeepEqual(got, []string{"a.b", "a.c"}) {
		t.Error(got)
	}
	if err := p.DeleteItem(cfg, "NEW"); err != nil || nscaChecks(cfg)["NEW"] != nil {
		t.Error(err)
	}
}

func TestNSCAGlobal(t *testing.T) {
	cfg := cfgFrom(t, nscaSample)
	p := nscaPlugin{}
	values := url.Values{}
	for _, f := range p.GlobalFields(cfg) {
		if f.Type != "bool" || f.Value == "true" {
			values.Set(f.Key, f.Value)
		}
	}
	before, _ := json.Marshal(cfg)
	if err := p.SaveGlobal(cfg, values); err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(cfg); string(after) != string(before) {
		t.Errorf("unchanged global form changed the configuration:\n%s\n%s", before, after)
	}
	values.Set("nsca_host", "nsca.example.org")
	values.Set("nsca_port", "5667")
	values.Set("checkmk_enabled", "true")
	values.Set("ignored_metrics", "")
	if err := p.SaveGlobal(cfg, values); err != nil {
		t.Fatal(err)
	}
	if mapAt(cfg, "nsca")["host"] != "nsca.example.org" || mapAt(cfg, "nsca")["port"] != json.Number("5667") || cfg["checkmk"] == nil || cfg["overrides"] != nil {
		t.Errorf("%v", cfg)
	}
	for _, pattern := range []string{"foo.*.bar", "*.foo", "foo.b*"} {
		values.Set("ignored_metrics", pattern)
		if err := p.SaveGlobal(cfg, values); err == nil || !strings.Contains(err.Error(), "ignored metrics") {
			t.Errorf("%q accepted: %v", pattern, err)
		}
	}
}

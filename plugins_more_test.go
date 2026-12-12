package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
)

const snmpTestConfig = `{"default_community":"public","default_interval":10,"default_prefix":"pdu",
 "default_object_collections":["power"],"additional_metric_attributes":[],
 "snmp_object_collections":{
  "power":{".1.3.6.1.1":{"suffix":"power","short_description":"power"},".1.3.6.1.2":{"suffix":"current","short_description":"current"}},
  "temp":{".1.3.6.1.9":{"suffix":"temp","short_description":"temperature"}}},
 "hosts":{"10.0.0.1":{"infix":"rack1","description":"Rack 1"}}}`

func TestSNMPCollectionsAsMetrics(t *testing.T) {
	cfg := cfgFrom(t, snmpTestConfig)
	p := snmpPlugin{}
	items, _ := p.Items(context.Background(), pluginEnv{}, cfg)
	if len(items) != 1 || items[0].Metrics != 2 || items[0].Name != "rack1" {
		t.Fatalf("items = %+v", items)
	}
	list, err := p.Metrics(context.Background(), pluginEnv{}, cfg, "10.0.0.1")
	if err != nil || len(list.Metrics) != 2 || !list.Metrics[0].Active || list.Metrics[1].Active {
		t.Fatalf("metrics = %+v, %v", list, err)
	}
	if got := list.Metrics[0].Values["metrics"]; got != "pdu.rack1.{current, power}" {
		t.Fatalf("declares = %q", got)
	}
	if list.Note == "" {
		t.Fatal("a host on the default collections should say so")
	}
	if err := p.SaveMetrics(cfg, "10.0.0.1", []string{"power", "temp"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(mapAt(mapAt(cfg, "hosts"), "10.0.0.1")["objects"]); string(got) != `["power","temp"]` {
		t.Fatalf("objects = %s", got)
	}
	if err := p.SaveMetrics(cfg, "10.0.0.1", []string{"nope"}, nil); err == nil {
		t.Fatal("unknown collections must be refused")
	}
	id, _, err := p.SaveItem(cfg, "", url.Values{"address": {"10.0.0.2"}, "infix": {"rack2"}, "description": {"Rack 2"}, "interval": {"30"}})
	if err != nil || id != "10.0.0.2" {
		t.Fatalf("new host = %q, %v", id, err)
	}
	if _, _, err := p.SaveItem(cfg, "", url.Values{"address": {"10.0.0.2"}, "infix": {"x"}, "description": {"x"}}); err == nil {
		t.Fatal("a second host with the same address must be refused")
	}
	if err := p.SaveGlobal(cfg, url.Values{"default_prefix": {"pdu"}, "default_community": {"public"}, "default_interval": {"10"}, "default_object_collections": {""}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(cfg["default_object_collections"]); string(got) != `[]` {
		t.Fatalf("cleared default collections = %s, want []", got)
	}
}

func TestLocateFindsSNMPAndPrometheusHosts(t *testing.T) {
	hits := locateInConfig("source-snmp", cfgFrom(t, snmpTestConfig), "pdu.rack1.power")
	if len(hits) == 0 || hits[0].URL != "/sources/source-snmp?item=10.0.0.1" {
		t.Fatalf("snmp hits = %+v", hits)
	}
	const key = "http://u:secret@node1:9100/metrics"
	cfg := cfgFrom(t, `{"type":"source-prometheus","prefix":"hpc","hosts":{"`+key+`":{"prefix":"node1","metrics":{"node_load1":{"suffix":"load"}}}}}`)
	hits = locateInConfig("source-prom", cfg, "hpc.node1.load")
	if len(hits) == 0 || hits[0].URL != "/sources/source-prom?item="+prometheusItemID(key) {
		t.Fatalf("prometheus hits = %+v", hits)
	}
}

const modbusTestConfig = `{"interval":1,"hosts":[{"hosts":"pdu1","names":"room.pdu1","slave_id":1,
 "groups":[{"interval":"100ms","metrics":{"power":{"address":0,"unit":"W"},"current":{"address":2}}},
           {"metrics":{"energy":{"address":10,"unit":"Wh"}}}]}]}`

func TestModbusRegisters(t *testing.T) {
	cfg := cfgFrom(t, modbusTestConfig)
	p := modbusPlugin{}
	items, _ := p.Items(context.Background(), pluginEnv{}, cfg)
	if len(items) != 1 || items[0].Metrics != 3 || !strings.Contains(items[0].Description, "pdu1:502") {
		t.Fatalf("items = %+v", items)
	}
	list, _ := p.Metrics(context.Background(), pluginEnv{}, cfg, "0")
	if len(list.Metrics) != 3 || list.Metrics[0].ID != "1/current" || list.Metrics[0].Name != "room.pdu1.current" || list.Metrics[2].Values["interval"] != "1 (default)" {
		t.Fatalf("metrics = %+v", list.Metrics)
	}
	// dropping energy removes its group; the address of power changes
	values := url.Values{"address.1/power": {"4"}, "unit.1/power": {"kW"}, "description.1/current": {"phase current"}}
	if err := p.SaveMetrics(cfg, "0", []string{"1/power", "1/current"}, values); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(mapAt(cfg, "hosts"))
	got, _ = json.Marshal(cfg["hosts"].([]any)[0].(map[string]any)["groups"])
	want := `[{"interval":"100ms","metrics":{"current":{"address":2,"description":"phase current"},"power":{"address":4,"unit":"kW"}}}]`
	if string(got) != want {
		t.Fatalf("groups = %s\nwant     %s", got, want)
	}
	if err := p.SaveMetrics(cfg, "0", nil, nil); err == nil {
		t.Fatal("removing every register must be refused")
	}
	bad := url.Values{"hosts": {"pdu2"}, "names": {"room.pdu2"}, "slave_id": {"1"}, "groups": {`[{"metrics":{"power":{}}}]`}}
	if _, _, err := p.SaveItem(cfg, "", bad); err == nil || !strings.Contains(err.Error(), "address") {
		t.Fatalf("a register without address must be refused, got %v", err)
	}
	if err := p.SaveGlobal(cfg, url.Values{"interval": {"5"}}); err != nil || cfg["interval"] != json.Number("5") {
		t.Fatalf("interval = %#v, %v", cfg["interval"], err)
	}
}

const promExposition = `# HELP node_load1 1m load average.
# TYPE node_load1 gauge
node_load1 0.5
# HELP node_cpu_seconds_total Seconds the CPUs spent in each mode.
# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="idle"} 100
# TYPE node_hwmon_temp_celsius gauge
node_hwmon_temp_celsius{chip="a",sensor="temp1"} 40
node_hwmon_temp_celsius{chip="a",sensor="temp2"} 42
`

func TestParsePrometheusTextKeepsGauges(t *testing.T) {
	families := parsePrometheusText(promExposition)
	if len(families) != 2 || families["node_load1"].Help != "1m load average." || families["node_hwmon_temp_celsius"].Series != 2 {
		t.Fatalf("families = %+v", families)
	}
	if got := families["node_hwmon_temp_celsius"].Sample; got != `{chip="a",sensor="temp1"} 40` {
		t.Fatalf("sample = %q", got)
	}
}

func TestPrometheusExporters(t *testing.T) {
	const key = "http://scraper:secret@node1:9100/metrics"
	cfg := cfgFrom(t, `{"prefix":"hpc","interval":"10s","hosts":{"`+key+`":{"prefix":"node1","metrics":{"node_load1":{"suffix":"load","unit":"1"},"node_gone":{"suffix":"gone"}}}}}`)
	p := prometheusPlugin{}
	items, _ := p.Items(context.Background(), pluginEnv{}, cfg)
	if len(items) != 1 || strings.Contains(items[0].ID+items[0].Description, "secret") || items[0].Metrics != 2 {
		t.Fatalf("items must not show the password: %+v", items)
	}
	id := items[0].ID
	var fetched string
	env := pluginEnv{fetchText: func(_ context.Context, rawURL string) (string, error) { fetched = rawURL; return promExposition, nil }}
	list, err := p.Metrics(context.Background(), env, cfg, id)
	if err != nil || fetched != key {
		t.Fatalf("fetched %q, %v", fetched, err)
	}
	byID := map[string]pluginMetric{}
	for _, m := range list.Metrics {
		byID[m.ID] = m
	}
	if m := byID["node_load1"]; !m.Active || m.Name != "hpc.node1.load" {
		t.Fatalf("node_load1 = %+v", m)
	}
	if m := byID["node_hwmon_temp_celsius"]; m.Active || m.Values["description"] != "" || !strings.Contains(m.Values["sample"], "2 series") {
		t.Fatalf("temp = %+v", m)
	}
	if m := byID["node_gone"]; !m.Missing {
		t.Fatalf("a configured family the exporter no longer offers is missing: %+v", m)
	}
	if _, ok := byID["node_cpu_seconds_total"]; ok {
		t.Fatal("counters cannot be read by the source")
	}
	values := url.Values{"suffix.node_hwmon_temp_celsius": {"temp1"}, "selectors.node_hwmon_temp_celsius": {`sensor="temp1", chip=a`}, "unit.node_hwmon_temp_celsius": {"°C"}}
	if err := p.SaveMetrics(cfg, id, []string{"node_load1", "node_hwmon_temp_celsius"}, values); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(mapAt(mapAt(cfg, "hosts"), key)["metrics"])
	want := `{"node_hwmon_temp_celsius":{"selectors":{"chip":"a","sensor":"temp1"},"suffix":"temp1","unit":"°C"},"node_load1":{"suffix":"load","unit":"1"}}`
	if string(got) != want {
		t.Fatalf("metrics = %s\nwant      %s", got, want)
	}
	dup := url.Values{"suffix.node_hwmon_temp_celsius": {"load"}}
	if err := p.SaveMetrics(cfg, id, []string{"node_load1", "node_hwmon_temp_celsius"}, dup); err == nil {
		t.Fatal("two families with one suffix must be refused")
	}
	// renaming the URL keeps the password and the metrics
	newID, _, err := p.SaveItem(cfg, id, url.Values{"url": {"http://node1:9101/metrics"}, "user": {"scraper"}, "prefix": {"node1"}, "interval": {"30s"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, host, err := prometheusHost(cfg, newID); err != nil || len(mapAt(host, "metrics")) != 2 || mapAt(cfg, "hosts")["http://scraper:secret@node1:9101/metrics"] == nil {
		t.Fatalf("hosts = %v, %v", mapAt(cfg, "hosts"), err)
	}
	if _, _, err := p.SaveItem(cfg, newID, url.Values{"url": {"http://node1:9101/metrics"}, "interval": {"soon"}}); err == nil {
		t.Fatal("an invalid interval must be refused")
	}
	failing := pluginEnv{fetchText: func(context.Context, string) (string, error) { return "", errors.New("connection refused") }}
	if list, _ := p.Metrics(context.Background(), failing, cfg, newID); list.Note == "" || len(list.Metrics) != 2 {
		t.Fatalf("an unreachable exporter shows the configured metrics with a note: %+v", list)
	}
}

package main

import (
	"context"
	"encoding/json"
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

func TestLocateFindsSNMPHosts(t *testing.T) {
	hits := locateInConfig("source-snmp", cfgFrom(t, snmpTestConfig), "pdu.rack1.power")
	if len(hits) == 0 || hits[0].URL != "/sources/source-snmp?item=10.0.0.1" {
		t.Fatalf("snmp hits = %+v", hits)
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
	got, _ := json.Marshal(cfg["hosts"].([]any)[0].(map[string]any)["groups"])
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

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
	if len(items) != 3 || items[2].Metrics != 2 || items[2].Name != "rack1" || items[2].Group != "Hosts" ||
		items[0].ID != "collection/power" || items[0].Description != "2 objects · used by 1 host (1 as default)" {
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

func TestSNMPCollectionsAsItems(t *testing.T) {
	cfg := cfgFrom(t, snmpTestConfig)
	cfg["additional_metric_attributes"] = []any{"unit"}
	cfg["hosts"].(map[string]any)["10.0.0.2"] = map[string]any{"infix": "rack2", "description": "Rack 2", "objects": []any{"power", "temp"}}
	p := snmpPlugin{}

	// a new collection, then an object in it
	id, _, err := p.SaveItem(cfg, "", url.Values{"kind": {"object collection"}, "address": {"ups"}})
	if err != nil || id != "collection/ups" {
		t.Fatalf("new collection = %q, %v", id, err)
	}
	// objects are added in the table's add row
	add := url.Values{"new.key": {"1.3.6.1.4.1.1"}, "new.suffix": {"load"}, "new.short_description": {"load"}, "new.multiplier": {"0.1"}}
	if err := p.SaveMetrics(cfg, id, nil, add); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(mapAt(cfg, "snmp_object_collections")["ups"]); string(got) != `{".1.3.6.1.4.1.1":{"multiplier":0.1,"short_description":"load","suffix":"load"}}` {
		t.Fatalf("ups = %s", got)
	}
	again := url.Values{"new.key": {".1.3.6.1.4.1.2"}, "new.suffix": {"load"}, "new.short_description": {"x"}}
	if err := p.SaveMetrics(cfg, id, []string{".1.3.6.1.4.1.1"}, again); err == nil {
		t.Fatal("a second object with the same suffix must be refused")
	}
	if fields, err := p.ItemFields(cfg, id); err != nil || len(fields) != 0 {
		t.Fatalf("a collection has no settings of its own: %+v, %v", fields, err)
	}

	// objects are rows with editable fields, unit from the additional attributes
	list, err := p.Metrics(context.Background(), pluginEnv{}, cfg, "collection/power")
	if err != nil || len(list.Metrics) != 2 || list.Columns[len(list.Columns)-1].Key != "unit" {
		t.Fatalf("objects = %+v, %v", list, err)
	}
	values := url.Values{"unit..1.3.6.1.1": {"W"}, "multiplier..1.3.6.1.1": {"0.001"}}
	if err := p.SaveMetrics(cfg, "collection/power", []string{".1.3.6.1.1"}, values); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(mapAt(cfg, "snmp_object_collections")["power"]); string(got) != `{".1.3.6.1.1":{"multiplier":0.001,"short_description":"power","suffix":"power","unit":"W"}}` {
		t.Fatalf("power = %s", got)
	}

	// renaming updates the default list and the hosts' own lists
	if _, _, err := p.SaveItem(cfg, "collection/power", url.Values{"name": {"temp"}}); err == nil {
		t.Fatal("renaming onto an existing collection must be refused")
	}
	newID, _, err := p.SaveItem(cfg, "collection/power", url.Values{"name": {"pdu_power"}})
	if err != nil || newID != "collection/pdu_power" {
		t.Fatalf("rename = %q, %v", newID, err)
	}
	if got, _ := json.Marshal(cfg["default_object_collections"]); string(got) != `["pdu_power"]` {
		t.Fatalf("defaults = %s", got)
	}
	if got, _ := json.Marshal(mapAt(mapAt(cfg, "hosts"), "10.0.0.2")["objects"]); string(got) != `["pdu_power","temp"]` {
		t.Fatalf("host objects = %s", got)
	}

	// a collection in use cannot be removed
	if err := p.DeleteItem(cfg, "collection/temp"); err == nil || !strings.Contains(err.Error(), "used by 1 host") {
		t.Fatalf("delete in use: %v", err)
	}
	if err := p.DeleteItem(cfg, "collection/ups"); err != nil {
		t.Fatal(err)
	}
}

func TestLocateFindsSNMPHosts(t *testing.T) {
	hits := locateInConfig("source-snmp", cfgFrom(t, snmpTestConfig), "pdu.rack1.power")
	if len(hits) == 0 || hits[0].URL != "/sources/source-snmp?item=10.0.0.1" {
		t.Fatalf("snmp hits = %+v", hits)
	}
}

func TestConfigItem(t *testing.T) {
	cfg := cfgFrom(t, snmpTestConfig)
	hits := locateInConfig("source-snmp", cfg, "pdu.rack1.power")
	if len(hits) == 0 {
		t.Fatal("no hit")
	}
	host, ok := configItem(cfg, hits[0].Group, hits[0].Key).(map[string]any)
	if !ok || host["infix"] == nil {
		t.Fatalf("entry of %s › %s = %v", hits[0].Group, hits[0].Key, host)
	}
	list := map[string]any{"hosts": []any{"a", "b"}}
	if configItem(list, "hosts", "1") != "b" || configItem(list, "hosts", "2") != nil || configItem(list, "hosts", "x") != nil || configItem(list, "other", "0") != nil {
		t.Fatal("list items")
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

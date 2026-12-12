package main

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"testing"
)

func cfgFrom(t *testing.T, text string) map[string]any {
	t.Helper()
	cfg := map[string]any{}
	if err := decodeJSONBytes([]byte(text), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestPluginFor(t *testing.T) {
	cases := map[string]sourcePlugin{
		`{"type":"source-http","hosts":[]}`:         httpPlugin{},
		`{"type":"source-bacnet","devices":{}}`:     bacnetPlugin{},
		`{"type":"source-lmgd","channels":[]}`:      lmgdPlugin{},
		`{"rate":0.1,"prefix":"x"}`:                 genericPlugin{},
		`{"hosts":{},"snmp_object_collections":{}}`: snmpPlugin{},
		`{"type":"source-modbus","hosts":[]}`:       modbusPlugin{},
		`{"type":"source-prometheus","hosts":{}}`:   prometheusPlugin{},
	}
	for text, want := range cases {
		if got := pluginFor("source-x", cfgFrom(t, text)); reflect.TypeOf(got) != reflect.TypeOf(want) {
			t.Errorf("%s: got %T, want %T", text, got, want)
		}
	}
	// configurations without a type are recognised by token and shape
	if got := pluginFor("source-modbus-pdu", cfgFrom(t, `{"hosts":[]}`)); reflect.TypeOf(got) != reflect.TypeOf(modbusPlugin{}) {
		t.Errorf("modbus token: got %T", got)
	}
	if got := pluginFor("source-prometheus-nodes", cfgFrom(t, `{"hosts":{}}`)); reflect.TypeOf(got) != reflect.TypeOf(prometheusPlugin{}) {
		t.Errorf("prometheus token: got %T", got)
	}
}

func TestRanges(t *testing.T) {
	if got := unpackRange("1-3, 7,9-9"); !reflect.DeepEqual(got, []int{1, 2, 3, 7, 9}) {
		t.Fatalf("unpack = %v", got)
	}
	if got := packRange([]int{7, 1, 3, 2, 9, 10}); got != "1-3,7,9-10" {
		t.Fatalf("pack = %q", got)
	}
}

func TestBACnetSaveMetricsGroupsByTypeAndInterval(t *testing.T) {
	cfg := cfgFrom(t, `{"type":"source-bacnet","devices":{"10.0.0.1":{"metricId":"$objectName","objectGroups":[{"objectType":"analogInput","objectInstance":"1-3","interval":60}]}}}`)
	p := bacnetPlugin{}
	values := url.Values{"interval.analogValue-5": {"10"}}
	// 2 keeps its interval, 3 is dropped, 4 is new with the default, analogValue-5 has its own
	if err := p.SaveMetrics(cfg, "10.0.0.1", []string{"analogInput-1", "analogInput-2", "analogInput-4", "analogValue-5"}, values); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(mapAt(cfg, "devices")["10.0.0.1"].(map[string]any)["objectGroups"])
	want := `[{"interval":60,"objectInstance":"1-2,4","objectType":"analogInput"},{"interval":10,"objectInstance":"5","objectType":"analogValue"}]`
	if string(got) != want {
		t.Fatalf("groups = %s\nwant     %s", got, want)
	}
}

func TestBACnetMetricsWithRPC(t *testing.T) {
	cfg := cfgFrom(t, `{"devices":{"10.0.0.1":{"metricId":"site.$objectName","objectGroups":[{"objectType":"analogInput","objectInstance":"1,9","interval":30}]}}}`)
	env := pluginEnv{rpc: func(_ context.Context, function string, payload map[string]any) (map[string]any, error) {
		if function != "source_bacnet.get_object_list_with_info" || payload["ip"] != "10.0.0.1" {
			t.Fatalf("unexpected rpc %s %v", function, payload)
		}
		return map[string]any{
			"analogInput-1": map[string]any{"objectName": "room 1 temp", "description": "Temperature"},
			"analogInput-2": map[string]any{"objectName": "room2`hum", "description": "Humidity"},
		}, nil
	}}
	list, err := bacnetPlugin{}.Metrics(context.Background(), env, cfg, "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Metrics) != 3 {
		t.Fatalf("metrics = %+v", list.Metrics)
	}
	byID := map[string]pluginMetric{}
	for _, m := range list.Metrics {
		byID[m.ID] = m
	}
	if m := byID["analogInput-1"]; !m.Active || m.Name != "site.room1temp" || m.Values["interval"] != "30" {
		t.Fatalf("configured, offered object: %+v", m)
	}
	if m := byID["analogInput-2"]; m.Active || m.Name != "site.room2.hum" || m.Values["interval"] != "60" {
		t.Fatalf("offered, not configured object: %+v", m)
	}
	if m := byID["analogInput-9"]; !m.Active || !m.Missing {
		t.Fatalf("configured object the device does not offer: %+v", m)
	}
}

func TestHTTPSaveMetricsKeepsExistingEntries(t *testing.T) {
	cfg := cfgFrom(t, `{"type":"source-http","hosts":[{"hosts":"h","names":"p","metrics":{
		"power":{"path":"/a","plugin":"json","plugin_params":{"json_path":"$.power"},"unit":"W","interval":5},
		"old":{"path":"/a","plugin":"json","plugin_params":{"json_path":"$.old"}},
		"other":{"path":"/b","plugin":"json","plugin_params":{"json_path":"$.x"}}}}]}`)
	err := httpPlugin{}.SaveMetrics(cfg, httpItemID(0, "/a"), []string{"power", "temp.inlet"}, url.Values{"unit.temp.inlet": {"°C"}})
	if err != nil {
		t.Fatal(err)
	}
	metrics := mapAt(httpHosts(cfg)[0].(map[string]any), "metrics")
	if _, ok := metrics["old"]; ok {
		t.Fatal("deselected metric of the path was kept")
	}
	if _, ok := metrics["other"]; !ok {
		t.Fatal("metric of another path was removed")
	}
	power := metrics["power"].(map[string]any)
	if power["unit"] != "W" || power["interval"] == nil {
		t.Fatalf("existing entry lost fields: %v", power)
	}
	inlet := metrics["temp.inlet"].(map[string]any)
	if inlet["unit"] != "°C" || mapAt(inlet, "plugin_params")["json_path"] != "$.temp.inlet" {
		t.Fatalf("new entry: %v", inlet)
	}
}

func TestHTTPMetricsFlattensAndMatches(t *testing.T) {
	cfg := cfgFrom(t, `{"hosts":[{"hosts":"h","names":"p","insecure":true,"metrics":{"q":{"path":"/a","plugin_params":{"json_path":"$.totals.queues"}}}}]}`)
	env := pluginEnv{fetchJSON: func(_ context.Context, rawURL, _, _ string) (map[string]any, error) {
		if rawURL != "http://h/a" {
			t.Fatalf("url %s", rawURL)
		}
		return map[string]any{"totals": map[string]any{"queues": json.Number("3"), "name": "x"}, "rate": 1.5}, nil
	}}
	list, err := httpPlugin{}.Metrics(context.Background(), env, cfg, httpItemID(0, "/a"))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Metrics) != 2 {
		t.Fatalf("only numeric leaves are offered: %+v", list.Metrics)
	}
	for _, m := range list.Metrics {
		if m.ID == "totals.queues" && (!m.Active || m.Name != "p.q") {
			t.Fatalf("configured metric not matched by its json path: %+v", m)
		}
	}
}

func TestHTTPNewPathOfExistingHostWritesNothing(t *testing.T) {
	cfg := cfgFrom(t, `{"hosts":[{"hosts":"h","names":"p","metrics":{}}]}`)
	id, changed, err := httpPlugin{}.SaveItem(cfg, "", url.Values{"host_choice": {"0: h (p)"}, "path": {"/new"}})
	if err != nil || changed || id != httpItemID(0, "/new") {
		t.Fatalf("id=%q changed=%v err=%v", id, changed, err)
	}
	id, changed, err = httpPlugin{}.SaveItem(cfg, "", url.Values{"host_choice": {"new"}, "path": {"/x"}, "hosts": {"n2"}, "names": {"q"}, "login_type": {"none"}})
	if err != nil || !changed || id != httpItemID(1, "/x") || len(httpHosts(cfg)) != 2 {
		t.Fatalf("new host: id=%q changed=%v err=%v", id, changed, err)
	}
}

func TestLMGDSaveMetricsRejectsUnknownQuantities(t *testing.T) {
	cfg := cfgFrom(t, `{"type":"source-lmgd","measurement":{"mode":"gapless"},"channels":[{"name":"c","metrics":[]}]}`)
	p := lmgdPlugin{}
	if err := p.SaveMetrics(cfg, "0", []string{"voltage", "power@narrow"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.SaveMetrics(cfg, "0", []string{"phi"}, nil); err == nil {
		t.Fatal("phi is only measured in cycle mode")
	}
}

func TestLMGDSaveGlobalAddsChannels(t *testing.T) {
	cfg := cfgFrom(t, `{"measurement":{"mode":"cycle","device":{"num_channels":1}},"channels":[{"name":"a","metrics":[]}]}`)
	if err := (lmgdPlugin{}).SaveGlobal(cfg, url.Values{"num_channels": {"3"}, "mode": {"cycle"}, "connection": {"socket"}}); err != nil {
		t.Fatal(err)
	}
	if n := len(lmgdChannels(cfg)); n != 3 {
		t.Fatalf("channels = %d", n)
	}
	if mapAt(mapAt(cfg, "measurement"), "device")["connection"] != "socket" {
		t.Fatalf("nested field not written: %v", cfg["measurement"])
	}
}

func TestGenericItems(t *testing.T) {
	cfg := cfgFrom(t, `{"rate":1,"vhosts":[{"name":"a"},{"name":"b"}],"map":{"k":{"x":1}}}`)
	p := genericPlugin{}
	items, _ := p.Items(context.Background(), pluginEnv{}, cfg)
	if len(items) != 3 || items[0].ID != "map/k" || items[1].Name != "vhosts › a" {
		t.Fatalf("items = %+v", items)
	}
	if _, _, err := p.SaveItem(cfg, "vhosts/1", url.Values{"item": {`{"name":"c"}`}}); err != nil {
		t.Fatal(err)
	}
	if err := p.DeleteItem(cfg, "vhosts/0"); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(cfg["vhosts"]); string(got) != `[{"name":"c"}]` {
		t.Fatalf("vhosts = %s", got)
	}
	if err := p.SaveGlobal(cfg, url.Values{"rate": {"0.5"}}); err != nil || cfg["rate"] != json.Number("0.5") {
		t.Fatalf("rate = %v, %v", cfg["rate"], err)
	}
}

func TestParseFieldKeepsEmptyPassword(t *testing.T) {
	target := map[string]any{"password": "secret"}
	if err := applyFields(target, []fieldSpec{{Key: "password", Type: "password"}}, url.Values{"password": {""}}); err != nil {
		t.Fatal(err)
	}
	if target["password"] != "secret" {
		t.Fatal("an empty password field must keep the stored password")
	}
}

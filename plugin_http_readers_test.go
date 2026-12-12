package main

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func httpEnvServing(t *testing.T, pages map[string]string) pluginEnv {
	return pluginEnv{fetchHTTP: func(_ context.Context, _, path string, _ httpLogin) ([]byte, error) {
		page, ok := pages[path]
		if !ok {
			t.Fatalf("unexpected fetch of %s", path)
		}
		return []byte(page), nil
	}}
}

func metricByID(list pluginMetricList, id string) *pluginMetric {
	for i := range list.Metrics {
		if list.Metrics[i].ID == id {
			return &list.Metrics[i]
		}
	}
	return nil
}

const openbmcEnumerate = `{"data": {
	"/xyz/openbmc_project/sensors/power/total_power": {"Scale": 0, "Unit": "xyz.openbmc_project.Sensor.Value.Unit.Watts", "Value": 412},
	"/xyz/openbmc_project/sensors/temperature/cpu-0": {"Scale": -3, "Unit": "xyz.openbmc_project.Sensor.Value.Unit.DegreesC", "Value": 45500},
	"/xyz/openbmc_project/sensors/fan_tach": {"Associations": []}
}, "message": "200 OK", "status": "ok"}`

func TestOpenBMCSensorsAreOneItem(t *testing.T) {
	cfg := cfgFrom(t, `{"type":"source-http","hosts":[{"hosts":"bmc[1-2]","names":"rack.node[1-2]","metrics":{
		"power":{"path":"/xyz/openbmc_project/sensors/power/total_power","plugin":"openbmc","unit":"W","interval":5},
		"inlet":{"path":"/api/x","plugin":"json","plugin_params":{"json_path":"$.t"}}}}]}`)
	items, _ := httpPlugin{}.Items(context.Background(), pluginEnv{}, cfg)
	if len(items) != 2 || items[1].ID != httpItemID(0, openbmcSensors) || !strings.Contains(items[1].Description, "openbmc") {
		t.Fatalf("items = %+v", items)
	}
	id := httpItemID(0, openbmcSensors)
	list, err := httpPlugin{}.Metrics(context.Background(), httpEnvServing(t, map[string]string{openbmcSensors: openbmcEnumerate}), cfg, id)
	if err != nil || len(list.Metrics) != 2 {
		t.Fatalf("metrics = %+v, %v", list, err)
	}
	power := metricByID(list, "/xyz/openbmc_project/sensors/power/total_power")
	if !power.Active || power.Name != "rack.node1.power" || power.Values["value"] != "412" {
		t.Fatalf("configured sensor: %+v", power)
	}
	cpu := metricByID(list, "/xyz/openbmc_project/sensors/temperature/cpu-0")
	if cpu.Active || cpu.Name != "rack.node1.temperature.cpu_0" || cpu.Values["value"] != "45.5" || cpu.Values["unit"] != "degC" {
		t.Fatalf("offered sensor: %+v", cpu)
	}
	err = httpPlugin{}.SaveMetrics(cfg, id, []string{power.ID, cpu.ID}, url.Values{"unit." + cpu.ID: {"degC"}, "unit." + power.ID: {"W"}})
	if err != nil {
		t.Fatal(err)
	}
	metrics := mapAt(httpHosts(cfg)[0].(map[string]any), "metrics")
	added := metrics["temperature.cpu_0"].(map[string]any)
	if added["path"] != cpu.ID || added["plugin"] != "openbmc" || added["unit"] != "degC" {
		t.Fatalf("new sensor entry: %v", added)
	}
	if metrics["power"].(map[string]any)["interval"] == nil || metrics["inlet"] == nil {
		t.Fatal("other entries must stay")
	}
	if err := (httpPlugin{}).SaveMetrics(cfg, id, []string{"/etc/passwd"}, nil); err == nil {
		t.Fatal("only sensor paths can be openbmc metrics")
	}
	if err := (httpPlugin{}).DeleteItem(cfg, id); err != nil || len(mapAt(httpHosts(cfg)[0].(map[string]any), "metrics")) != 1 {
		t.Fatalf("delete removes the openbmc metrics only: %v", err)
	}
}

const sidecoolerPage = `<html><body><!-- status=1; -->
<p>T_Water_In = 18.5;</p><p>Fan.Speed=-1.2;</p>
<p>Alarm=No;</p><script>x</script></body></html>`

func TestSidecoolerPage(t *testing.T) {
	if got := sidecoolerValues(sidecoolerPage); len(got) != 3 || got["T_Water_In"] != "18.5" || got["Alarm"] != "No" {
		t.Fatalf("pairs = %v", got)
	}
	cfg := cfgFrom(t, `{"type":"source-http","hosts":[{"hosts":"sc1","names":"sc.one","metrics":{}}]}`)
	id := httpItemID(0, "/status.html")
	env := httpEnvServing(t, map[string]string{"/status.html": sidecoolerPage})
	list, err := httpPlugin{}.Metrics(context.Background(), env, cfg, id)
	if err != nil || len(list.Metrics) != 3 || list.Columns[1].Key != "data_type" {
		t.Fatalf("a new path with key=value pairs is read with sidecooler: %+v, %v", list, err)
	}
	if alarm := metricByID(list, "Alarm"); alarm.Values["data_type"] != "state" || alarm.Name != "sc.one.Alarm" {
		t.Fatalf("alarm: %+v", alarm)
	}
	if fan := metricByID(list, "Fan.Speed"); fan.Name != "sc.one.Fan_Speed" || fan.Values["data_type"] != "number" {
		t.Fatalf("fan: %+v", fan)
	}
	values := url.Values{"data_type.Fan.Speed": {"absolute"}, "data_type.Alarm": {"state"}, "unit.Fan.Speed": {"rpm"}}
	if err := (httpPlugin{}).SaveMetrics(cfg, id, []string{"Fan.Speed", "Alarm"}, values); err != nil {
		t.Fatal(err)
	}
	fan := mapAt(httpHosts(cfg)[0].(map[string]any), "metrics")["Fan_Speed"].(map[string]any)
	params := mapAt(fan, "plugin_params")
	if fan["plugin"] != "sidecooler" || fan["path"] != "/status.html" || params["key"] != "Fan.Speed" || params["data_type"] != "absolute" || fan["unit"] != "rpm" {
		t.Fatalf("sidecooler entry: %v", fan)
	}
	// once configured, the path keeps its plugin and the stored data type
	list, _ = httpPlugin{}.Metrics(context.Background(), env, cfg, id)
	if m := metricByID(list, "Fan.Speed"); !m.Active || m.Values["data_type"] != "absolute" || m.Values["value"] != "-1.2" {
		t.Fatalf("configured: %+v", m)
	}
	values.Set("data_type.Alarm", "bogus")
	if err := (httpPlugin{}).SaveMetrics(cfg, id, []string{"Alarm"}, values); err == nil {
		t.Fatal("unknown data types are refused")
	}
}

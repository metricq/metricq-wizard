package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ipmiPlugin edits metricq-source-ipmi configurations: ipmi_hosts is a list
// of host groups (a host list with one metric name prefix per host, user,
// password, interval), each with sensors keyed by metric suffix. A sensor
// entry names one ipmi-sensors record, or several for a source-side plugin
// (hyc_tenant, power_supply) that combines them. The source runs
// ipmi-sensors itself; the wizard cannot list a BMC's sensors, so the
// metric table shows the configured ones.
type ipmiPlugin struct{}

func (ipmiPlugin) Name() string     { return "IPMI" }
func (ipmiPlugin) ItemNoun() string { return "host group" }

// ipmiSensorPlugins are the source-side plugins with the number of sensors
// each needs (NEEDED_SENSORS in metricq_source_ipmi.plugin_*).
var ipmiSensorPlugins = map[string]int{"hyc_tenant": 4, "power_supply": 4}

func ipmiGroups(cfg map[string]any) []any {
	groups, _ := cfg["ipmi_hosts"].([]any)
	return groups
}

func ipmiGroup(cfg map[string]any, id string) (map[string]any, error) {
	i, err := strconv.Atoi(id)
	groups := ipmiGroups(cfg)
	if err != nil || i < 0 || i >= len(groups) {
		return nil, fmt.Errorf("host group %s not found", id)
	}
	group, ok := groups[i].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("host group %s is not an object", id)
	}
	return group, nil
}

func (ipmiPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	items := []pluginItem{}
	for i, raw := range ipmiGroups(cfg) {
		group, _ := raw.(map[string]any)
		description := hostlistText(group["hosts"])
		if hosts, err := hostlistValue(group["hosts"]); err == nil && len(hosts) != 1 {
			description = fmt.Sprintf("%d hosts · %s", len(hosts), description)
		}
		if interval := valueText(group["interval"]); interval != "" {
			description += " · every " + interval + " s"
		}
		items = append(items, pluginItem{ID: strconv.Itoa(i), Name: hostlistText(group["names"]), Description: description, Metrics: len(mapAt(group, "sensors"))})
	}
	return items, nil
}

const ipmiSensorsExample = `{"power": {"name": "Power", "unit": "W", "description": "node power"}}`

func ipmiGroupFields(group map[string]any) []fieldSpec {
	sensors := valueText(group["sensors"])
	if sensors == "" {
		sensors = ipmiSensorsExample
	}
	disable := "false"
	if b, _ := group["disable_record_ids"].(bool); b {
		disable = "true"
	}
	return []fieldSpec{
		{Key: "hosts", Label: "Hosts", Help: "BMC host list, e.g. node[001-200]-bmc", Type: "text", Value: hostlistText(group["hosts"]), Required: true},
		{Key: "names", Label: "Metric name prefixes", Help: "one per host, e.g. node[001-200]; the source declares <name>.<sensor key>", Type: "text", Value: hostlistText(group["names"]), Required: true},
		{Key: "username", Label: "User", Type: "text", Value: valueText(group["username"]), Required: true},
		{Key: "password", Label: "Password", Help: "leave empty to keep the current password", Type: "password"},
		{Key: "interval", Label: "Interval [s]", Help: "empty: the default interval", Type: "number", Value: valueText(group["interval"])},
		{Key: "disable_record_ids", Label: "Query all records (no record ids)", Help: "for hosts whose record ids differ", Type: "bool", Value: disable},
		{Key: "sensors", Label: "Sensors", Help: `metric key → name (ipmi-sensors record name, or a list for a plugin), unit, description, offset, plugin (hyc_tenant, power_supply)`, Type: "json", Value: sensors, Required: true},
	}
}

// checkIPMISensors enforces what the source checks when it starts: every
// sensor names its records, as many as its plugin needs (one without).
func checkIPMISensors(v any) error {
	sensors, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("sensors must be a JSON object")
	}
	for key, raw := range sensors {
		if err := checkMetricSuffix(key); err != nil {
			return err
		}
		sensor, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("sensor %s is not an object", key)
		}
		names := ipmiSensorNames(sensor)
		if len(names) == 0 {
			return fmt.Errorf("sensor %s needs a name (the ipmi-sensors record)", key)
		}
		want := 1
		if plugin := valueText(sensor["plugin"]); plugin != "" {
			n, known := ipmiSensorPlugins[plugin]
			if !known {
				return fmt.Errorf("sensor %s: unknown plugin %q", key, plugin)
			}
			want = n
		}
		if len(names) != want {
			return fmt.Errorf("sensor %s needs %d record names, has %d", key, want, len(names))
		}
		if _, ok := sensor["offset"]; ok {
			if _, isNumber := numberValue(sensor["offset"]); !isNumber {
				return fmt.Errorf("sensor %s: the offset must be a number", key)
			}
		}
	}
	return nil
}

func ipmiSensorNames(sensor map[string]any) []string {
	switch name := sensor["name"].(type) {
	case string:
		if name != "" {
			return []string{name}
		}
	case []any:
		return stringList(name)
	}
	return nil
}

// saveIPMIGroup writes the form; a host list that only changed its form
// (list vs. comma-separated string) stays as it was.
func saveIPMIGroup(group map[string]any, values url.Values) error {
	fields := []fieldSpec{}
	for _, f := range ipmiGroupFields(group) {
		if (f.Key == "hosts" || f.Key == "names") && strings.TrimSpace(values.Get(f.Key)) == hostlistText(group[f.Key]) && group[f.Key] != nil {
			continue
		}
		fields = append(fields, f)
	}
	if err := applyFields(group, fields, values); err != nil {
		return err
	}
	if group["disable_record_ids"] == false {
		delete(group, "disable_record_ids")
	}
	if group["password"] == nil {
		return fmt.Errorf("Password is required")
	}
	if _, err := checkHostsAndNames(group["hosts"], group["names"]); err != nil {
		return err
	}
	return checkIPMISensors(group["sensors"])
}

func (ipmiPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		return ipmiGroupFields(map[string]any{}), nil
	}
	group, err := ipmiGroup(cfg, id)
	if err != nil {
		return nil, err
	}
	return ipmiGroupFields(group), nil
}

func (ipmiPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	if id == "" {
		group := map[string]any{}
		if err := saveIPMIGroup(group, values); err != nil {
			return "", false, err
		}
		cfg["ipmi_hosts"] = append(ipmiGroups(cfg), group)
		return strconv.Itoa(len(ipmiGroups(cfg)) - 1), true, nil
	}
	group, err := ipmiGroup(cfg, id)
	if err != nil {
		return "", false, err
	}
	return id, true, saveIPMIGroup(group, values)
}

func (ipmiPlugin) DeleteItem(cfg map[string]any, id string) error {
	if _, err := ipmiGroup(cfg, id); err != nil {
		return err
	}
	i, _ := strconv.Atoi(id)
	groups := ipmiGroups(cfg)
	cfg["ipmi_hosts"] = append(groups[:i:i], groups[i+1:]...)
	return nil
}

func (ipmiPlugin) Metrics(_ context.Context, _ pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	group, err := ipmiGroup(cfg, id)
	if err != nil {
		return pluginMetricList{}, err
	}
	list := pluginMetricList{Columns: []pluginColumn{
		{Key: "records", Label: "ipmi-sensors records", Editable: true, Type: "text"},
		{Key: "plugin", Label: "Plugin"},
		{Key: "unit", Label: "Unit", Editable: true, Type: "text"},
		{Key: "description", Label: "Description", Editable: true, Type: "text"},
		{Key: "offset", Label: "Offset", Editable: true, Type: "text"},
	}, Note: "Configured sensors (the wizard cannot ask a BMC; the source runs ipmi-sensors itself). New sensors: host group settings. Several records: “a | b”."}
	first := ""
	names, _ := hostlistValue(group["names"])
	if len(names) > 0 {
		first = names[0]
		if len(names) > 1 {
			list.Note += fmt.Sprintf(" Names shown for the first of %d hosts.", len(names))
		}
	}
	sensors := mapAt(group, "sensors")
	for _, key := range sortedKeys(sensors) {
		sensor, _ := sensors[key].(map[string]any)
		m := pluginMetric{ID: key, Active: true, Values: map[string]string{
			"records": strings.Join(ipmiSensorNames(sensor), " | "), "plugin": valueText(sensor["plugin"]),
			"unit": valueText(sensor["unit"]), "description": valueText(sensor["description"]), "offset": valueText(sensor["offset"])}}
		if first != "" {
			m.Name = first + "." + key
		}
		list.Metrics = append(list.Metrics, m)
	}
	return list, nil
}

// SaveMetrics removes deselected sensors and writes the edited columns; a
// single record stays a string, several become a list.
func (ipmiPlugin) SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error {
	group, err := ipmiGroup(cfg, id)
	if err != nil {
		return err
	}
	sensors := mapAt(group, "sensors")
	keep := map[string]bool{}
	for _, key := range active {
		if _, ok := sensors[key]; !ok {
			return fmt.Errorf("sensor %s is not configured", key)
		}
		keep[key] = true
	}
	for key, raw := range sensors {
		if !keep[key] {
			delete(sensors, key)
			continue
		}
		sensor, _ := raw.(map[string]any)
		if sensor == nil {
			continue
		}
		if v, ok := values["records."+key]; ok {
			records := []any{}
			for _, r := range strings.Split(v[0], "|") {
				if r = strings.TrimSpace(r); r != "" {
					records = append(records, r)
				}
			}
			if len(records) == 1 {
				sensor["name"] = records[0]
			} else {
				sensor["name"] = records
			}
		}
		for _, column := range []string{"unit", "description"} {
			if v, ok := values[column+"."+key]; ok {
				if text := strings.TrimSpace(v[0]); text != "" {
					sensor[column] = text
				} else {
					delete(sensor, column)
				}
			}
		}
		if v, ok := values["offset."+key]; ok {
			text := strings.TrimSpace(v[0])
			switch {
			case text == "" || text == "0":
				delete(sensor, "offset")
			default:
				if _, err := strconv.ParseFloat(text, 64); err != nil {
					return fmt.Errorf("sensor %s: the offset must be a number", key)
				}
				sensor["offset"] = json.Number(text)
			}
		}
	}
	return checkIPMISensors(sensors)
}

func (ipmiPlugin) GlobalFields(cfg map[string]any) []fieldSpec {
	return []fieldSpec{
		{Key: "interval", Label: "Default interval [s]", Help: "empty: 1 s", Type: "number", Value: valueText(cfg["interval"])},
		{Key: "log_interval", Label: "Status log interval [s]", Help: "empty: 30 s", Type: "number", Value: valueText(cfg["log_interval"])},
		{Key: "ipmi_sensors_cmd", Label: "ipmi-sensors command", Help: "empty: ipmi-sensors", Type: "text", Value: valueText(cfg["ipmi_sensors_cmd"])},
		{Key: "ipmi_sensors_params", Label: "ipmi-sensors parameters", Help: `JSON object overriding the defaults, e.g. {"--session-timeout": 2000}; null for flags`, Type: "json", Value: valueText(cfg["ipmi_sensors_params"])},
	}
}

func (p ipmiPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	if err := applyFields(cfg, p.GlobalFields(cfg), values); err != nil {
		return err
	}
	if v, ok := cfg["ipmi_sensors_params"]; ok {
		if _, isObject := v.(map[string]any); !isObject {
			return fmt.Errorf("ipmi-sensors parameters must be a JSON object")
		}
	}
	return nil
}

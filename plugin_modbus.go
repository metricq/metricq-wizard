package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// modbusPlugin edits metricq-source-modbus configurations: a list of hosts
// (a host list such as foo[1-4] with matching name prefixes), each with
// query groups of registers. Modbus devices do not describe their
// registers, so the metric list shows the configured registers; new ones
// are added in the host's groups.
type modbusPlugin struct{}

func (modbusPlugin) Name() string     { return "Modbus" }
func (modbusPlugin) ItemNoun() string { return "host" }

func modbusHosts(cfg map[string]any) []any {
	hosts, _ := cfg["hosts"].([]any)
	return hosts
}

func modbusHost(cfg map[string]any, id string) (map[string]any, int, error) {
	i, err := strconv.Atoi(id)
	hosts := modbusHosts(cfg)
	if err != nil || i < 0 || i >= len(hosts) {
		return nil, 0, fmt.Errorf("host %s not found", id)
	}
	host, ok := hosts[i].(map[string]any)
	if !ok {
		return nil, 0, fmt.Errorf("host %s is not an object", id)
	}
	return host, i, nil
}

func modbusGroups(host map[string]any) []map[string]any {
	raw, _ := host["groups"].([]any)
	groups := make([]map[string]any, 0, len(raw))
	for _, g := range raw {
		if group, ok := g.(map[string]any); ok {
			groups = append(groups, group)
		}
	}
	return groups
}

func modbusRegisterCount(host map[string]any) int {
	n := 0
	for _, g := range modbusGroups(host) {
		n += len(mapAt(g, "metrics"))
	}
	return n
}

func (modbusPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	items := []pluginItem{}
	for i, raw := range modbusHosts(cfg) {
		host, _ := raw.(map[string]any)
		port := valueText(host["port"])
		if port == "" {
			port = "502"
		}
		items = append(items, pluginItem{ID: strconv.Itoa(i), Name: valueText(host["names"]),
			Description: fmt.Sprintf("%s:%s · slave %s · %d groups", valueText(host["hosts"]), port, valueText(host["slave_id"]), len(modbusGroups(host))),
			Metrics:     modbusRegisterCount(host)})
	}
	return items, nil
}

const modbusGroupsExample = `[{"interval": 1, "metrics": {"power": {"address": 0, "unit": "W", "description": "active power"}}}]`

func modbusHostFields(host map[string]any) []fieldSpec {
	groups := valueText(host["groups"])
	if groups == "" {
		groups = modbusGroupsExample
	}
	return []fieldSpec{
		{Key: "hosts", Label: "Hosts", Help: "host name or host list, e.g. pdu[1-4].example.com", Type: "text", Value: valueText(host["hosts"]), Required: true},
		{Key: "names", Label: "Metric name prefixes", Help: "one per host, e.g. room.pdu[1-4]; the source declares <prefix>.<register name>", Type: "text", Value: valueText(host["names"]), Required: true},
		{Key: "port", Label: "Port", Help: "empty: 502", Type: "number", Value: valueText(host["port"])},
		{Key: "slave_id", Label: "Slave ID", Type: "number", Value: valueText(host["slave_id"]), Required: true},
		{Key: "description", Label: "Description", Help: "put in front of each register's description", Type: "text", Value: valueText(host["description"])},
		{Key: "groups", Label: "Query groups", Help: "registers queried together, each with an interval (seconds or e.g. \"100ms\"), optional double_sample and metrics: name → address (holding register, float, big endian), unit, description", Type: "json", Value: groups, Required: true},
	}
}

// checkModbusGroups enforces what the source's configuration model
// requires: at least one group, each with at least one register address.
func checkModbusGroups(v any) error {
	groups, ok := v.([]any)
	if !ok || len(groups) == 0 {
		return fmt.Errorf("query groups must be a non-empty JSON list")
	}
	for i, g := range groups {
		group, ok := g.(map[string]any)
		if !ok {
			return fmt.Errorf("group %d is not an object", i+1)
		}
		metrics := mapAt(group, "metrics")
		if len(metrics) == 0 {
			return fmt.Errorf("group %d has no metrics", i+1)
		}
		for name, raw := range metrics {
			if err := checkMetricSuffix(name); err != nil {
				return fmt.Errorf("group %d: %v", i+1, err)
			}
			metric, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("group %d: %s is not an object", i+1, name)
			}
			if a, ok := numberValue(metric["address"]); !ok || a < 0 || a != float64(int64(a)) {
				return fmt.Errorf("group %d: %s needs a register address (an integer ≥ 0)", i+1, name)
			}
		}
	}
	return nil
}

// checkMetricSuffix accepts the part of a metric name a source appends.
func checkMetricSuffix(name string) error {
	if name == "" || strings.ContainsAny(name, " -/\t\r\n") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return fmt.Errorf("%q is not a valid metric name part", name)
	}
	return nil
}

func saveModbusHost(host map[string]any, values url.Values) error {
	if err := applyFields(host, modbusHostFields(host), values); err != nil {
		return err
	}
	if _, err := checkHostsAndNames(host["hosts"], host["names"]); err != nil {
		return err
	}
	return checkModbusGroups(host["groups"])
}

func (modbusPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		return modbusHostFields(map[string]any{}), nil
	}
	host, _, err := modbusHost(cfg, id)
	if err != nil {
		return nil, err
	}
	return modbusHostFields(host), nil
}

func (modbusPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	if id == "" {
		host := map[string]any{}
		if err := saveModbusHost(host, values); err != nil {
			return "", false, err
		}
		cfg["hosts"] = append(modbusHosts(cfg), host)
		return strconv.Itoa(len(modbusHosts(cfg)) - 1), true, nil
	}
	host, _, err := modbusHost(cfg, id)
	if err != nil {
		return "", false, err
	}
	return id, true, saveModbusHost(host, values)
}

func (modbusPlugin) DeleteItem(cfg map[string]any, id string) error {
	_, i, err := modbusHost(cfg, id)
	if err != nil {
		return err
	}
	hosts := modbusHosts(cfg)
	cfg["hosts"] = append(hosts[:i:i], hosts[i+1:]...)
	return nil
}

func modbusMetricID(group int, name string) string { return strconv.Itoa(group+1) + "/" + name }

func (modbusPlugin) Metrics(_ context.Context, _ pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	host, _, err := modbusHost(cfg, id)
	if err != nil {
		return pluginMetricList{}, err
	}
	list := pluginMetricList{Columns: []pluginColumn{
		{Key: "interval", Label: "Group interval"},
		{Key: "address", Label: "Address", Editable: true, Type: "text"},
		{Key: "unit", Label: "Unit", Editable: true, Type: "text"},
		{Key: "description", Label: "Description", Editable: true, Type: "text"},
	}, Note: "Modbus devices do not list their registers: these are the configured ones. Add registers in the host settings (query groups)."}
	first := ""
	if names, err := hostlistValue(host["names"]); err == nil && len(names) > 0 {
		first = names[0]
		if len(names) > 1 {
			list.Note += fmt.Sprintf(" Metric names are shown for the first of %d hosts.", len(names))
		}
	}
	defaultInterval := valueText(cfg["interval"])
	for g, group := range modbusGroups(host) {
		interval := valueText(group["interval"])
		if interval == "" {
			interval = defaultInterval + " (default)"
		}
		if b, _ := group["double_sample"].(bool); b {
			interval += ", double sampled"
		}
		metrics := mapAt(group, "metrics")
		for _, name := range sortedKeys(metrics) {
			metric, _ := metrics[name].(map[string]any)
			m := pluginMetric{ID: modbusMetricID(g, name), Active: true, Values: map[string]string{
				"interval": interval, "address": valueText(metric["address"]), "unit": valueText(metric["unit"]), "description": valueText(metric["description"])}}
			if first != "" {
				m.Name = first + "." + name
			}
			list.Metrics = append(list.Metrics, m)
		}
	}
	return list, nil
}

// SaveMetrics removes registers that are no longer selected (and groups
// left empty) and writes address, unit and description.
func (modbusPlugin) SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error {
	host, _, err := modbusHost(cfg, id)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, m := range active {
		keep[m] = true
	}
	groups := []any{}
	for g, group := range modbusGroups(host) {
		metrics := mapAt(group, "metrics")
		for name, raw := range metrics {
			mid := modbusMetricID(g, name)
			if !keep[mid] {
				delete(metrics, name)
				continue
			}
			metric, _ := raw.(map[string]any)
			if metric == nil {
				continue
			}
			if v, ok := values["address."+mid]; ok {
				address, err := strconv.ParseInt(strings.TrimSpace(v[0]), 10, 64)
				if err != nil || address < 0 {
					return fmt.Errorf("%s: the address must be an integer ≥ 0", name)
				}
				metric["address"] = json.Number(strconv.FormatInt(address, 10))
			}
			for _, column := range []string{"unit", "description"} {
				if v, ok := values[column+"."+mid]; ok {
					if text := strings.TrimSpace(v[0]); text != "" {
						metric[column] = text
					} else {
						delete(metric, column)
					}
				}
			}
		}
		if len(metrics) > 0 {
			groups = append(groups, group)
		}
	}
	if len(groups) == 0 {
		return fmt.Errorf("a Modbus host needs at least one register; remove the host instead")
	}
	host["groups"] = groups
	return nil
}

func (modbusPlugin) GlobalFields(cfg map[string]any) []fieldSpec {
	return []fieldSpec{
		{Key: "interval", Label: "Default interval", Help: "seconds, or a duration such as 100ms; used by groups without their own", Type: "text", Value: valueText(cfg["interval"])},
	}
}

// SaveGlobal stores a plain number as a number: the source reads strings as
// durations with a unit.
func (p modbusPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	if err := applyFields(cfg, p.GlobalFields(cfg), values); err != nil {
		return err
	}
	if text, ok := cfg["interval"].(string); ok {
		if _, err := strconv.ParseFloat(text, 64); err == nil {
			cfg["interval"] = json.Number(text)
		}
	}
	return nil
}

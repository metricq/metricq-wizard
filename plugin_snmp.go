package main

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// snmpPlugin edits metricq-source-snmp configurations. Hosts are keyed by
// address and read named object collections (snmp_object_collections: OID →
// suffix, short_description, …). The source declares
// <default_prefix>.<infix>.<suffix> for every object of the host's
// collections, so the metric choice of a host is a choice of collections.
type snmpPlugin struct{}

func (snmpPlugin) Name() string     { return "SNMP" }
func (snmpPlugin) ItemNoun() string { return "host" }

func snmpHosts(cfg map[string]any) map[string]any {
	hosts := mapAt(cfg, "hosts")
	if hosts == nil {
		hosts = map[string]any{}
		cfg["hosts"] = hosts
	}
	return hosts
}

func snmpHost(cfg map[string]any, id string) (map[string]any, error) {
	host, ok := mapAt(cfg, "hosts")[id].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("host %s not found", id)
	}
	return host, nil
}

func stringList(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// snmpCollections returns the collections a host reads: its own list or the
// default collections.
func snmpCollections(cfg, host map[string]any) []string {
	if _, own := host["objects"]; own {
		return stringList(host["objects"])
	}
	return stringList(cfg["default_object_collections"])
}

func snmpObjectCount(cfg map[string]any, collections []string) int {
	oids := map[string]bool{}
	for _, c := range collections {
		for oid := range mapAt(mapAt(cfg, "snmp_object_collections"), c) {
			oids[oid] = true
		}
	}
	return len(oids)
}

func (snmpPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	hosts := mapAt(cfg, "hosts")
	items := make([]pluginItem, 0, len(hosts))
	for _, address := range sortedKeys(hosts) {
		host, _ := hosts[address].(map[string]any)
		collections := snmpCollections(cfg, host)
		items = append(items, pluginItem{ID: address, Name: valueText(host["infix"]),
			Description: fmt.Sprintf("%s · %s · %s", address, valueText(host["description"]), strings.Join(collections, ", ")),
			Metrics:     snmpObjectCount(cfg, collections)})
	}
	return items, nil
}

func snmpHostFields(host map[string]any) []fieldSpec {
	return []fieldSpec{
		{Key: "infix", Label: "Metric name infix", Help: "the source declares <prefix>.<infix>.<object suffix>", Type: "text", Value: valueText(host["infix"]), Required: true},
		{Key: "description", Label: "Description", Help: "put in front of each object's short description", Type: "text", Value: valueText(host["description"]), Required: true},
		{Key: "community", Label: "Community", Help: "empty: the default community", Type: "text", Value: valueText(host["community"])},
		{Key: "interval", Label: "Interval [s]", Help: "empty: the default interval; objects may have their own", Type: "number", Value: valueText(host["interval"])},
	}
}

func (snmpPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		address := fieldSpec{Key: "address", Label: "Address", Help: "host name or IP address, port 161", Type: "text", Required: true}
		return append([]fieldSpec{address}, snmpHostFields(map[string]any{})...), nil
	}
	host, err := snmpHost(cfg, id)
	if err != nil {
		return nil, err
	}
	return append([]fieldSpec{{Key: "address", Label: "Address", Type: "label", Value: id}}, snmpHostFields(host)...), nil
}

func (snmpPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	if id == "" {
		address := strings.TrimSpace(values.Get("address"))
		if address == "" || strings.ContainsAny(address, " /") {
			return "", false, fmt.Errorf("enter a host name or IP address")
		}
		hosts := snmpHosts(cfg)
		if _, exists := hosts[address]; exists {
			return "", false, fmt.Errorf("host %s is already configured", address)
		}
		host := map[string]any{}
		if err := applyFields(host, snmpHostFields(host), values); err != nil {
			return "", false, err
		}
		hosts[address] = host
		return address, true, nil
	}
	host, err := snmpHost(cfg, id)
	if err != nil {
		return "", false, err
	}
	return id, true, applyFields(host, snmpHostFields(host), values)
}

func (snmpPlugin) DeleteItem(cfg map[string]any, id string) error {
	if _, err := snmpHost(cfg, id); err != nil {
		return err
	}
	delete(mapAt(cfg, "hosts"), id)
	return nil
}

// Metrics lists the object collections; the active ones are those the host
// reads.
func (snmpPlugin) Metrics(_ context.Context, _ pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	host, err := snmpHost(cfg, id)
	if err != nil {
		return pluginMetricList{}, err
	}
	list := pluginMetricList{Columns: []pluginColumn{{Key: "objects", Label: "Objects"}, {Key: "metrics", Label: "Declares"}}}
	active := map[string]bool{}
	for _, c := range snmpCollections(cfg, host) {
		active[c] = true
	}
	if _, own := host["objects"]; !own {
		list.Note = "This host reads the default collections. Saving a selection gives it its own list."
	}
	collections := mapAt(cfg, "snmp_object_collections")
	prefix := valueText(cfg["default_prefix"]) + "." + valueText(host["infix"]) + "."
	for _, name := range sortedKeys(collections) {
		objects := mapAt(collections, name)
		suffixes := []string{}
		for _, raw := range objects {
			if object, ok := raw.(map[string]any); ok {
				suffixes = append(suffixes, valueText(object["suffix"]))
			}
		}
		sort.Strings(suffixes)
		declares := prefix + "{" + strings.Join(suffixes, ", ") + "}"
		if len(suffixes) > 6 {
			declares = prefix + "{" + strings.Join(suffixes[:6], ", ") + ", …}"
		}
		list.Metrics = append(list.Metrics, pluginMetric{ID: name, Active: active[name],
			Values: map[string]string{"objects": fmt.Sprint(len(objects)), "metrics": declares}})
		delete(active, name)
	}
	for _, name := range sortedKeys(active) {
		list.Metrics = append(list.Metrics, pluginMetric{ID: name, Active: true, Missing: true})
	}
	if len(collections) == 0 {
		list.Note = "The configuration has no snmp_object_collections; define them in the raw configuration."
	}
	return list, nil
}

func (snmpPlugin) SaveMetrics(cfg map[string]any, id string, active []string, _ url.Values) error {
	host, err := snmpHost(cfg, id)
	if err != nil {
		return err
	}
	collections := mapAt(cfg, "snmp_object_collections")
	selected := make([]any, 0, len(active))
	for _, name := range active {
		if _, ok := collections[name]; !ok {
			return fmt.Errorf("collection %q is not defined", name)
		}
		selected = append(selected, name)
	}
	host["objects"] = selected
	return nil
}

func (snmpPlugin) GlobalFields(cfg map[string]any) []fieldSpec {
	return []fieldSpec{
		{Key: "default_prefix", Label: "Metric name prefix", Type: "text", Value: valueText(cfg["default_prefix"]), Required: true},
		{Key: "default_community", Label: "Default community", Type: "text", Value: valueText(cfg["default_community"]), Required: true},
		{Key: "default_interval", Label: "Default interval [s]", Type: "number", Value: valueText(cfg["default_interval"]), Required: true},
		{Key: "default_object_collections", Label: "Default collections", Help: `JSON list, read by hosts without their own, e.g. ["pdu"]`, Type: "json", Value: valueText(cfg["default_object_collections"])},
		{Key: "additional_metric_attributes", Label: "Additional metadata attributes", Help: "JSON list of object or host keys copied into the metadata", Type: "json", Value: valueText(cfg["additional_metric_attributes"])},
		{Key: "num_procs", Label: "Worker processes", Help: "empty: one per CPU", Type: "number", Value: valueText(cfg["num_procs"])},
		{Type: "note", Value: "Object collections (OIDs with suffix and description) are edited in the raw configuration."},
	}
}

// SaveGlobal keeps the two lists the source requires even when cleared.
func (p snmpPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	if err := applyFields(cfg, p.GlobalFields(cfg), values); err != nil {
		return err
	}
	for _, key := range []string{"default_object_collections", "additional_metric_attributes"} {
		if cfg[key] == nil {
			cfg[key] = []any{}
		}
		if _, ok := cfg[key].([]any); !ok {
			return fmt.Errorf("%s must be a JSON list", key)
		}
	}
	return nil
}

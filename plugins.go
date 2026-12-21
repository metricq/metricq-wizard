package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Source plugins know the configuration format of one source type. They
// turn a configuration into items (devices, hosts, channels, …), describe
// forms for the items and the global settings, discover the metrics an item
// can provide and write selections back. They only mutate a copy of the
// configuration; every change still goes through review, backup and the
// change record (planConfigEdit).
//
// This replaces the per-source Python plugins of the legacy wizard
// (metricq-wizard-plugin-source-*), without their per-user sessions.

// fieldSpec is one form field. Type is text, number, password, select,
// bool, json, lines (a text area, one entry per line) or label (read-only).
type fieldSpec struct {
	Key, Label, Help, Type string
	Options                []string
	Value                  string
	Required               bool
	Placeholder            string
}

type pluginItem struct {
	ID, Name, Description string
	// Metrics is the number of metrics configured for the item, -1 if the
	// plugin cannot tell without asking the source.
	Metrics int
	// Group heads a run of items in the list (SNMP: collections and hosts).
	Group string
}

type pluginColumn struct {
	Key, Label string
	// Editable columns become inputs of the given Type (number, text or
	// select with Options).
	Editable bool
	Type     string
	Options  []string
}

type pluginMetric struct {
	ID string
	// Name is the metric name the source will declare, if known.
	Name   string
	Active bool
	Values map[string]string
	// Missing: configured, but the device/endpoint does not offer it (any more).
	Missing bool
	// Declared: MetricQ has metadata for Name (set by the workbench).
	Declared bool
}

type pluginMetricList struct {
	Columns []pluginColumn
	Metrics []pluginMetric
	// Note explains limitations of the list, e.g. a failed discovery.
	Note string
	// Static: the list is the configuration itself, nothing is discovered
	// (no Rediscover, unticked metrics are removed).
	Static bool
	// Verb names the ticked state ("active" if empty, "monitored").
	Verb string
	// Add, if set, offers a field "add_metrics" for new metric names, with
	// this text as its help.
	Add string
	// SharedName names a list that is an item of its own and shared by
	// others (an SNMP object collection): the pane offers Rename… and
	// Remove…, and UsedBy lists the items it changes for.
	SharedName string
	UsedBy     []pluginItemRef
	// AddRow, if set, ends the table with an empty row for a new entry: its
	// key (field "new.key", this text as placeholder) and the editable
	// columns (fields "new.<column>").
	AddRow string
}

// pluginItemRef names an item of the same client.
type pluginItemRef struct{ ID, Name string }

// pluginEnv gives plugins access to the running source and the network.
type pluginEnv struct {
	token string
	// rpc calls a function of the running source and decodes its answer.
	rpc func(ctx context.Context, function string, payload map[string]any) (map[string]any, error)
	// fetchHTTP reads the page at path below baseURL (scheme and host),
	// logging in as the HTTP source does (HTTP discovery).
	fetchHTTP func(ctx context.Context, baseURL, path string, login httpLogin) ([]byte, error)
	// keyOrder reads the key order of the stored configuration, for objects
	// whose order matters (BACnet substitutions); nil or empty if unknown.
	keyOrder func(ctx context.Context) keyOrder
}

func (e pluginEnv) order(ctx context.Context) keyOrder {
	if e.keyOrder == nil {
		return nil
	}
	return e.keyOrder(ctx)
}

var errPluginUnsupported = errors.New("not supported for this source type")

type sourcePlugin interface {
	// Name of the plugin as shown to users, e.g. "BACnet".
	Name() string
	// ItemNoun names one configuration item: "device", "path", "channel".
	ItemNoun() string
	Items(ctx context.Context, env pluginEnv, cfg map[string]any) ([]pluginItem, error)
	// ItemFields describes the form of an item; id "" is the form for a new one.
	ItemFields(cfg map[string]any, id string) ([]fieldSpec, error)
	// SaveItem writes the form into cfg and returns the item's id. changed is
	// false when nothing has to be written (e.g. a new HTTP path that only
	// exists once metrics are selected).
	SaveItem(cfg map[string]any, id string, values url.Values) (newID string, changed bool, err error)
	DeleteItem(cfg map[string]any, id string) error
	Metrics(ctx context.Context, env pluginEnv, cfg map[string]any, id string) (pluginMetricList, error)
	// SaveMetrics activates exactly the metrics in active; values holds the
	// editable columns as "<column>.<metric id>".
	SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error
	GlobalFields(cfg map[string]any) []fieldSpec
	SaveGlobal(cfg map[string]any, values url.Values) error
}

// hasWorkbench reports whether a client is edited in the workbench: every
// source, and the sinks that have a plugin (NSCA).
func hasWorkbench(token string, cfg map[string]any) bool {
	return strings.HasPrefix(token, "source-") || nscaConfig(token, cfg)
}

// pluginFor picks the plugin of a source configuration by its "type" or,
// for configurations without one, by its token and shape.
func pluginFor(token string, cfg map[string]any) sourcePlugin {
	kind := strings.ToLower(fmt.Sprint(cfg["type"]))
	_, hostList := cfg["hosts"].([]any)
	switch {
	case nscaConfig(token, cfg):
		return nscaPlugin{}
	case strings.Contains(kind, "snmp") || cfg["snmp_object_collections"] != nil:
		return snmpPlugin{}
	case strings.Contains(kind, "ipmi") || cfg["ipmi_hosts"] != nil:
		return ipmiPlugin{}
	case strings.Contains(kind, "modbus") || strings.Contains(token, "modbus") && hostList:
		return modbusPlugin{}
	case kind == "source-http" || strings.Contains(token, "http") && cfg["hosts"] != nil:
		return httpPlugin{}
	case strings.Contains(kind, "bacnet") || strings.Contains(token, "bacnet") && cfg["devices"] != nil:
		return bacnetPlugin{}
	case strings.Contains(kind, "lmg") || strings.Contains(token, "lmg") && cfg["channels"] != nil:
		return lmgdPlugin{}
	}
	return genericPlugin{}
}

// --- form helpers ---

func valueText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case map[string]any, []any:
		b, _ := json.MarshalIndent(x, "", "  ")
		return string(b)
	}
	return fmt.Sprint(v)
}

// parseField converts a submitted value to the JSON type of the field.
// ok is false when the field should be left untouched (an empty password).
func parseField(f fieldSpec, values url.Values) (value any, ok bool, err error) {
	raw, present := values[f.Key]
	text := ""
	if present && len(raw) > 0 {
		text = strings.TrimSpace(raw[len(raw)-1])
	}
	switch f.Type {
	case "label", "note":
		return nil, false, nil
	case "bool":
		return present && text != "" && text != "false", true, nil
	case "password":
		if text == "" {
			return nil, false, nil
		}
		return text, true, nil
	case "number":
		if text == "" {
			if f.Required {
				return nil, false, fmt.Errorf("%s is required", f.Label)
			}
			return nil, true, nil
		}
		if i, err := strconv.ParseInt(text, 10, 64); err == nil {
			return json.Number(strconv.FormatInt(i, 10)), true, nil
		}
		if _, err := strconv.ParseFloat(text, 64); err != nil {
			return nil, false, fmt.Errorf("%s must be a number", f.Label)
		}
		return json.Number(text), true, nil
	case "json":
		if text == "" {
			return nil, true, nil
		}
		var v any
		if err := decodeJSONBytes([]byte(text), &v); err != nil {
			return nil, false, fmt.Errorf("%s is not valid JSON: %v", f.Label, err)
		}
		return v, true, nil
	}
	if text == "" && f.Required {
		return nil, false, fmt.Errorf("%s is required", f.Label)
	}
	if f.Type == "select" && text != "" && len(f.Options) > 0 && !containsString(f.Options, text) {
		return nil, false, fmt.Errorf("%s: %q is not an allowed value", f.Label, text)
	}
	return text, true, nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// applyFields writes the submitted fields into target; nil values remove keys.
func applyFields(target map[string]any, fields []fieldSpec, values url.Values) error {
	for _, f := range fields {
		v, ok, err := parseField(f, values)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if v == nil || v == "" {
			delete(target, f.Key)
		} else {
			target[f.Key] = v
		}
	}
	return nil
}

func mapAt(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}

// --- generic plugin ---

// genericPlugin handles every source without a dedicated plugin: items are
// the entries of the configuration's lists and keyed objects, edited as
// JSON; global settings are its scalar values.
type genericPlugin struct{}

func (genericPlugin) Name() string     { return "generic" }
func (genericPlugin) ItemNoun() string { return "entry" }

func genericGroups(cfg map[string]any) []string {
	groups := []string{}
	for key, value := range cfg {
		if strings.HasPrefix(key, "_") {
			continue
		}
		switch v := value.(type) {
		case []any:
			groups = append(groups, key)
		case map[string]any:
			if structuredConfigMap(key, v) {
				groups = append(groups, key)
			}
		}
	}
	sort.Strings(groups)
	return groups
}

func splitItemID(id string) (string, string) {
	group, key, _ := strings.Cut(id, "/")
	return group, key
}

func (genericPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	items := []pluginItem{}
	for _, group := range genericGroups(cfg) {
		add := func(key string, value any) {
			name := group + " › " + key
			if m, ok := value.(map[string]any); ok {
				for _, k := range []string{"name", "names", "prefix", "hosts", "host"} {
					if s, ok := m[k].(string); ok && s != "" {
						name = group + " › " + s
						break
					}
				}
			}
			description := jsonText(value)
			if len(description) > 140 {
				description = description[:140] + "…"
			}
			items = append(items, pluginItem{ID: group + "/" + key, Name: name, Description: description, Metrics: -1})
		}
		switch v := cfg[group].(type) {
		case []any:
			for i, item := range v {
				add(strconv.Itoa(i), item)
			}
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				add(k, v[k])
			}
		}
	}
	return items, nil
}

func genericItem(cfg map[string]any, id string) (any, error) {
	group, key := splitItemID(id)
	switch v := cfg[group].(type) {
	case []any:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(v) {
			return nil, fmt.Errorf("entry %s not found", id)
		}
		return v[i], nil
	case map[string]any:
		item, ok := v[key]
		if !ok {
			return nil, fmt.Errorf("entry %s not found", id)
		}
		return item, nil
	}
	return nil, fmt.Errorf("entry %s not found", id)
}

func (genericPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		groups := genericGroups(cfg)
		return []fieldSpec{
			{Key: "group", Label: "Add to", Type: "select", Options: groups, Required: true},
			{Key: "key", Label: "Key", Help: "only for keyed groups (objects); lists append", Type: "text"},
			{Key: "item", Label: "Entry", Type: "json", Value: "{}", Required: true},
		}, nil
	}
	item, err := genericItem(cfg, id)
	if err != nil {
		return nil, err
	}
	return []fieldSpec{{Key: "item", Label: "Entry", Type: "json", Value: valueText(item), Required: true}}, nil
}

func (p genericPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	var item any
	if err := decodeJSONBytes([]byte(values.Get("item")), &item); err != nil {
		return "", false, fmt.Errorf("entry is not valid JSON: %v", err)
	}
	if id == "" {
		group, key := values.Get("group"), strings.TrimSpace(values.Get("key"))
		switch v := cfg[group].(type) {
		case []any:
			cfg[group] = append(v, item)
			return fmt.Sprintf("%s/%d", group, len(v)), true, nil
		case map[string]any:
			if key == "" {
				return "", false, fmt.Errorf("a key is required for %s", group)
			}
			if _, exists := v[key]; exists {
				return "", false, fmt.Errorf("%s already has %s", group, key)
			}
			v[key] = item
			return group + "/" + key, true, nil
		}
		return "", false, fmt.Errorf("unknown group %q", group)
	}
	group, key := splitItemID(id)
	switch v := cfg[group].(type) {
	case []any:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(v) {
			return "", false, fmt.Errorf("entry %s not found", id)
		}
		v[i] = item
	case map[string]any:
		if _, ok := v[key]; !ok {
			return "", false, fmt.Errorf("entry %s not found", id)
		}
		v[key] = item
	default:
		return "", false, fmt.Errorf("entry %s not found", id)
	}
	return id, true, nil
}

func (genericPlugin) DeleteItem(cfg map[string]any, id string) error {
	group, key := splitItemID(id)
	switch v := cfg[group].(type) {
	case []any:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(v) {
			return fmt.Errorf("entry %s not found", id)
		}
		cfg[group] = append(v[:i:i], v[i+1:]...)
		return nil
	case map[string]any:
		if _, ok := v[key]; !ok {
			return fmt.Errorf("entry %s not found", id)
		}
		delete(v, key)
		return nil
	}
	return fmt.Errorf("entry %s not found", id)
}

func (genericPlugin) Metrics(context.Context, pluginEnv, map[string]any, string) (pluginMetricList, error) {
	return pluginMetricList{}, errPluginUnsupported
}

func (genericPlugin) SaveMetrics(map[string]any, string, []string, url.Values) error {
	return errPluginUnsupported
}

// scalarFields offers the top-level scalar values of a configuration.
func scalarFields(cfg map[string]any, skip ...string) []fieldSpec {
	fields := []fieldSpec{}
	for key, value := range cfg {
		if strings.HasPrefix(key, "_") || key == "type" || containsString(skip, key) {
			continue
		}
		f := fieldSpec{Key: key, Label: key, Value: valueText(value)}
		switch value.(type) {
		case bool:
			f.Type = "bool"
		case json.Number, float64, int, int64:
			f.Type = "number"
		case string:
			f.Type = "text"
			if strings.Contains(strings.ToLower(key), "password") || strings.Contains(strings.ToLower(key), "secret") {
				f.Type, f.Value = "password", ""
			}
		default:
			continue
		}
		fields = append(fields, f)
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].Key < fields[j].Key })
	return fields
}

func (genericPlugin) GlobalFields(cfg map[string]any) []fieldSpec { return scalarFields(cfg) }

func (genericPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	return applyFields(cfg, scalarFields(cfg), values)
}

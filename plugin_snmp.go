package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// snmpPlugin edits metricq-source-snmp configurations. Hosts are keyed by
// address and read named object collections (snmp_object_collections: OID →
// suffix, short_description, multiplier, absolute, interval and the
// additional metadata attributes). The source declares
// <default_prefix>.<infix>.<suffix> for every object of the host's
// collections, so the metric choice of a host is a choice of collections,
// and the objects are edited in the collections, which are items of their
// own (id "collection/<name>").
type snmpPlugin struct{}

func (snmpPlugin) Name() string     { return "SNMP" }
func (snmpPlugin) ItemNoun() string { return "host" }

// ItemNounOf tells collections from hosts (see itemNoun).
func (snmpPlugin) ItemNounOf(id string) string {
	if strings.HasPrefix(id, snmpCollectionItem) {
		return "object collection"
	}
	return "host"
}

const snmpCollectionItem = "collection/"

var snmpOIDPattern = regexp.MustCompile(`^\.?[0-9]+(\.[0-9]+)+$`)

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

func snmpCollectionsMap(cfg map[string]any) map[string]any {
	collections := mapAt(cfg, "snmp_object_collections")
	if collections == nil {
		collections = map[string]any{}
		cfg["snmp_object_collections"] = collections
	}
	return collections
}

// snmpCollection resolves a collection item id.
func snmpCollection(cfg map[string]any, id string) (string, map[string]any, error) {
	name, ok := strings.CutPrefix(id, snmpCollectionItem)
	if !ok {
		return "", nil, fmt.Errorf("%s is not a collection", id)
	}
	objects, ok := mapAt(cfg, "snmp_object_collections")[name].(map[string]any)
	if !ok {
		return "", nil, fmt.Errorf("collection %s not found", name)
	}
	return name, objects, nil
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

// snmpUsers counts the hosts reading a collection: with their own list, and
// through the default collections.
func snmpUsers(cfg map[string]any, name string) (own, byDefault int) {
	isDefault := containsString(stringList(cfg["default_object_collections"]), name)
	for _, raw := range mapAt(cfg, "hosts") {
		host, _ := raw.(map[string]any)
		if _, hasOwn := host["objects"]; hasOwn {
			if containsString(stringList(host["objects"]), name) {
				own++
			}
		} else if isDefault {
			byDefault++
		}
	}
	return own, byDefault
}

// snmpUserHosts lists the hosts that query a collection, by address.
func snmpUserHosts(cfg map[string]any, name string) []pluginItemRef {
	isDefault := containsString(stringList(cfg["default_object_collections"]), name)
	hosts := mapAt(cfg, "hosts")
	out := []pluginItemRef{}
	for _, address := range sortedKeys(hosts) {
		host, _ := hosts[address].(map[string]any)
		_, hasOwn := host["objects"]
		if (hasOwn && containsString(stringList(host["objects"]), name)) || (!hasOwn && isDefault) {
			label := valueText(host["infix"])
			if label == "" {
				label = address
			}
			out = append(out, pluginItemRef{ID: address, Name: label})
		}
	}
	return out
}

func snmpUsersText(cfg map[string]any, name string) string {
	own, byDefault := snmpUsers(cfg, name)
	switch {
	case own+byDefault == 0:
		return "used by no host"
	case byDefault == 0:
		return "used by " + countNoun(own, "host")
	}
	return fmt.Sprintf("used by %s (%d as default)", countNoun(own+byDefault, "host"), byDefault)
}

func countNoun(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (snmpPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	items := []pluginItem{}
	collections := mapAt(cfg, "snmp_object_collections")
	for _, name := range sortedKeys(collections) {
		objects := mapAt(collections, name)
		items = append(items, pluginItem{ID: snmpCollectionItem + name, Name: name, Group: "Object collections",
			Description: countNoun(len(objects), "object") + " · " + snmpUsersText(cfg, name), Metrics: -1})
	}
	hosts := mapAt(cfg, "hosts")
	for _, address := range sortedKeys(hosts) {
		host, _ := hosts[address].(map[string]any)
		collections := snmpCollections(cfg, host)
		items = append(items, pluginItem{ID: address, Name: valueText(host["infix"]), Group: "Hosts",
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

// snmpObjectFields is the form part that adds an object to a collection.
func snmpObjectFields() []fieldSpec {
	return []fieldSpec{
		{Key: "oid", Label: "New object: OID", Help: "numeric, e.g. .1.3.6.1.4.1.318.1.1.12.1.16.0; leave empty to add nothing", Type: "text"},
		{Key: "suffix", Label: "Name suffix", Type: "text"},
		{Key: "short_description", Label: "Short description", Type: "text"},
		{Key: "multiplier", Label: "Multiplier", Help: "empty: 1", Type: "text"},
		{Key: "obj_interval", Label: "Interval [s]", Help: "empty: the host's interval", Type: "text"},
	}
}

func snmpCollectionFields(cfg map[string]any, name string) []fieldSpec {
	return append([]fieldSpec{
		{Type: "note", Value: fmt.Sprintf("Collection %s is %s. Renaming it updates the hosts and the default collections.", name, snmpUsersText(cfg, name))},
		{Key: "name", Label: "Name", Type: "text", Value: name, Required: true},
	}, snmpObjectFields()...)
}

func (snmpPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		fields := []fieldSpec{
			{Key: "kind", Label: "Add", Type: "select", Options: []string{"host", "object collection"}, Value: "host"},
			{Key: "address", Label: "Address or collection name", Help: "a host's name or IP address (port 161), or the name of a new collection", Type: "text", Required: true},
		}
		host := snmpHostFields(map[string]any{})
		for i := range host {
			host[i].Required = false
			host[i].Help = "host only: " + host[i].Help
		}
		return append(fields, host...), nil
	}
	if strings.HasPrefix(id, snmpCollectionItem) {
		name, _, err := snmpCollection(cfg, id)
		if err != nil {
			return nil, err
		}
		return snmpCollectionFields(cfg, name), nil
	}
	host, err := snmpHost(cfg, id)
	if err != nil {
		return nil, err
	}
	return append([]fieldSpec{{Key: "address", Label: "Address", Type: "label", Value: id}}, snmpHostFields(host)...), nil
}

func checkSNMPName(name string) error {
	if name == "" || strings.ContainsAny(name, " /\t\r\n") {
		return fmt.Errorf("%q is not a valid collection name", name)
	}
	return nil
}

func (p snmpPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	switch {
	case id == "" && values.Get("kind") == "object collection":
		name := strings.TrimSpace(values.Get("address"))
		if err := checkSNMPName(name); err != nil {
			return "", false, err
		}
		collections := snmpCollectionsMap(cfg)
		if _, exists := collections[name]; exists {
			return "", false, fmt.Errorf("collection %s already exists", name)
		}
		collections[name] = map[string]any{}
		return snmpCollectionItem + name, true, nil
	case id == "":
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
	case strings.HasPrefix(id, snmpCollectionItem):
		return p.saveCollection(cfg, id, values)
	}
	host, err := snmpHost(cfg, id)
	if err != nil {
		return "", false, err
	}
	return id, true, applyFields(host, snmpHostFields(host), values)
}

// saveCollection renames a collection (and every reference to it) and adds
// an object if an OID is given.
func (snmpPlugin) saveCollection(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	name, objects, err := snmpCollection(cfg, id)
	if err != nil {
		return "", false, err
	}
	newName := strings.TrimSpace(values.Get("name"))
	if err := checkSNMPName(newName); err != nil {
		return "", false, err
	}
	collections := snmpCollectionsMap(cfg)
	if newName != name {
		if _, exists := collections[newName]; exists {
			return "", false, fmt.Errorf("collection %s already exists", newName)
		}
		delete(collections, name)
		collections[newName] = objects
		rename := func(list any) any {
			names, ok := list.([]any)
			if !ok {
				return list
			}
			for i, n := range names {
				if fmt.Sprint(n) == name {
					names[i] = newName
				}
			}
			return names
		}
		cfg["default_object_collections"] = rename(cfg["default_object_collections"])
		for _, raw := range mapAt(cfg, "hosts") {
			if host, ok := raw.(map[string]any); ok {
				if _, own := host["objects"]; own {
					host["objects"] = rename(host["objects"])
				}
			}
		}
	}
	if oid := strings.TrimSpace(values.Get("oid")); oid != "" {
		if !snmpOIDPattern.MatchString(oid) {
			return "", false, fmt.Errorf("%q is not a numeric OID", oid)
		}
		if !strings.HasPrefix(oid, ".") {
			oid = "." + oid // the source matches answers as ".<OID>"
		}
		if _, exists := objects[oid]; exists {
			return "", false, fmt.Errorf("the collection already reads %s", oid)
		}
		object := map[string]any{"suffix": strings.TrimSpace(values.Get("suffix")), "short_description": strings.TrimSpace(values.Get("short_description"))}
		if err := snmpSetNumber(object, "multiplier", values.Get("multiplier")); err != nil {
			return "", false, err
		}
		if err := snmpSetNumber(object, "interval", values.Get("obj_interval")); err != nil {
			return "", false, err
		}
		objects[oid] = object
		if err := checkSNMPObjects(objects); err != nil {
			return "", false, err
		}
	}
	return snmpCollectionItem + newName, true, nil
}

func snmpSetNumber(object map[string]any, key, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		delete(object, key)
		return nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || (key == "interval" && f <= 0) {
		return fmt.Errorf("%s must be a positive number", key)
	}
	object[key] = json.Number(text)
	return nil
}

// checkSNMPObjects requires what the source reads unconditionally (suffix,
// short description) and unique suffixes within the collection.
func checkSNMPObjects(objects map[string]any) error {
	suffixes := map[string]string{}
	for _, oid := range sortedKeys(objects) {
		object, ok := objects[oid].(map[string]any)
		if !ok {
			return fmt.Errorf("object %s is not an object", oid)
		}
		suffix := valueText(object["suffix"])
		if err := checkMetricSuffix(suffix); err != nil {
			return fmt.Errorf("%s: %v", oid, err)
		}
		if valueText(object["short_description"]) == "" {
			return fmt.Errorf("%s needs a short description", oid)
		}
		if other, taken := suffixes[suffix]; taken {
			return fmt.Errorf("%s and %s both declare the suffix %s", other, oid, suffix)
		}
		suffixes[suffix] = oid
	}
	return nil
}

func (snmpPlugin) DeleteItem(cfg map[string]any, id string) error {
	if strings.HasPrefix(id, snmpCollectionItem) {
		name, _, err := snmpCollection(cfg, id)
		if err != nil {
			return err
		}
		if own, byDefault := snmpUsers(cfg, name); own+byDefault > 0 {
			return fmt.Errorf("collection %s is %s; remove it from them first", name, snmpUsersText(cfg, name))
		}
		if containsString(stringList(cfg["default_object_collections"]), name) {
			return fmt.Errorf("collection %s is a default collection; remove it there first", name)
		}
		delete(mapAt(cfg, "snmp_object_collections"), name)
		return nil
	}
	if _, err := snmpHost(cfg, id); err != nil {
		return err
	}
	delete(mapAt(cfg, "hosts"), id)
	return nil
}

func (p snmpPlugin) Metrics(ctx context.Context, env pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	if strings.HasPrefix(id, snmpCollectionItem) {
		return p.collectionObjects(cfg, id)
	}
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
		list.Note = "There are no object collections yet; add one with + Add."
	}
	return list, nil
}

// snmpObjectColumns are the editable object fields: the source's own and
// the additional metadata attributes (e.g. unit).
func snmpObjectColumns(cfg map[string]any) []pluginColumn {
	columns := []pluginColumn{
		{Key: "suffix", Label: "Suffix", Editable: true, Type: "text"},
		{Key: "short_description", Label: "Short description", Editable: true, Type: "text"},
		{Key: "multiplier", Label: "Multiplier", Editable: true, Type: "text"},
		{Key: "interval", Label: "Interval [s]", Editable: true, Type: "text"},
	}
	for _, attribute := range stringList(cfg["additional_metric_attributes"]) {
		switch attribute {
		case "suffix", "short_description", "multiplier", "interval", "absolute":
			continue
		}
		columns = append(columns, pluginColumn{Key: attribute, Label: attribute, Editable: true, Type: "text"})
	}
	return columns
}

func (snmpPlugin) collectionObjects(cfg map[string]any, id string) (pluginMetricList, error) {
	name, objects, err := snmpCollection(cfg, id)
	if err != nil {
		return pluginMetricList{}, err
	}
	columns := snmpObjectColumns(cfg)
	list := pluginMetricList{Columns: append([]pluginColumn{{Key: "absolute", Label: "abs"}}, columns...),
		Static: true, Verb: "kept", SharedName: name, UsedBy: snmpUserHosts(cfg, name), AddField: "oid", AddLabel: "Add object…"}
	for _, oid := range sortedKeys(objects) {
		object, _ := objects[oid].(map[string]any)
		values := map[string]string{}
		for _, c := range columns {
			values[c.Key] = valueText(object[c.Key])
		}
		if b, _ := object["absolute"].(bool); b {
			values["absolute"] = "yes"
		}
		list.Metrics = append(list.Metrics, pluginMetric{ID: oid, Active: true, Values: values})
	}
	return list, nil
}

func (p snmpPlugin) SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error {
	if strings.HasPrefix(id, snmpCollectionItem) {
		return p.saveObjects(cfg, id, active, values)
	}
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

func (snmpPlugin) saveObjects(cfg map[string]any, id string, active []string, values url.Values) error {
	_, objects, err := snmpCollection(cfg, id)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, oid := range active {
		keep[oid] = true
	}
	for oid, raw := range objects {
		if !keep[oid] {
			delete(objects, oid)
			continue
		}
		object, _ := raw.(map[string]any)
		if object == nil {
			continue
		}
		for _, c := range snmpObjectColumns(cfg) {
			v, ok := values[c.Key+"."+oid]
			if !ok {
				continue
			}
			text := strings.TrimSpace(v[0])
			switch c.Key {
			case "multiplier", "interval":
				if text == valueText(object[c.Key]) {
					continue // keep the stored number as it is
				}
				if err := snmpSetNumber(object, c.Key, text); err != nil {
					return fmt.Errorf("%s: %v", oid, err)
				}
			default:
				if text != "" {
					object[c.Key] = text
				} else {
					delete(object, c.Key)
				}
			}
		}
	}
	return checkSNMPObjects(objects)
}

func (snmpPlugin) GlobalFields(cfg map[string]any) []fieldSpec {
	return []fieldSpec{
		{Key: "default_prefix", Label: "Metric name prefix", Type: "text", Value: valueText(cfg["default_prefix"]), Required: true},
		{Key: "default_community", Label: "Default community", Type: "text", Value: valueText(cfg["default_community"]), Required: true},
		{Key: "default_interval", Label: "Default interval [s]", Type: "number", Value: valueText(cfg["default_interval"]), Required: true},
		{Key: "default_object_collections", Label: "Default collections", Help: `JSON list, read by hosts without their own, e.g. ["pdu"]`, Type: "json", Value: valueText(cfg["default_object_collections"])},
		{Key: "additional_metric_attributes", Label: "Additional metadata attributes", Help: "JSON list of object or host keys copied into the metadata (e.g. unit); they become columns of the collections", Type: "json", Value: valueText(cfg["additional_metric_attributes"])},
		{Key: "num_procs", Label: "Worker processes", Help: "empty: one per CPU", Type: "number", Value: valueText(cfg["num_procs"])},
	}
}

// SaveGlobal keeps the two lists the source requires even when cleared and
// refuses default collections that do not exist.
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
	for _, name := range stringList(cfg["default_object_collections"]) {
		if _, ok := mapAt(cfg, "snmp_object_collections")[name]; !ok {
			return fmt.Errorf("default collection %s is not defined", name)
		}
	}
	return nil
}

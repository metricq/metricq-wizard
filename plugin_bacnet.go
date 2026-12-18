package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// bacnetPlugin edits metricq-source-bacnet configurations: devices keyed by
// IP with a metric name template and object groups (object type, comma
// separated instances or ranges, interval). Devices and their objects are
// discovered through the running source's RPCs
// source_bacnet.get_advertised_devices, get_device_name_from_ip and
// get_object_list_with_info, as the legacy wizard plugin did.
type bacnetPlugin struct{}

func (bacnetPlugin) Name() string     { return "BACnet" }
func (bacnetPlugin) ItemNoun() string { return "device" }

func bacnetDevices(cfg map[string]any) map[string]any {
	devices := mapAt(cfg, "devices")
	if devices == nil {
		devices = map[string]any{}
		cfg["devices"] = devices
	}
	return devices
}

// unpackRange expands "1,3-5" to 1,3,4,5.
func unpackRange(s string) []int {
	out := []int{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		start, stop, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(strings.TrimSpace(start))
		if err != nil {
			continue
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(strings.TrimSpace(stop)); err != nil {
				continue
			}
		}
		for i := a; i <= b; i++ {
			out = append(out, i)
		}
	}
	return out
}

// packRange is the reverse of unpackRange: sorted, consecutive runs as ranges.
func packRange(values []int) string {
	sort.Ints(values)
	parts := []string{}
	for i := 0; i < len(values); {
		j := i
		for j+1 < len(values) && values[j+1] <= values[j]+1 {
			j++
		}
		if j > i {
			parts = append(parts, fmt.Sprintf("%d-%d", values[i], values[j]))
		} else {
			parts = append(parts, strconv.Itoa(values[i]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

// bacnetConfigured maps "type-instance" to the configured interval.
func bacnetConfigured(device map[string]any) map[string]int64 {
	out := map[string]int64{}
	groups, _ := device["objectGroups"].([]any)
	for _, raw := range groups {
		group, _ := raw.(map[string]any)
		for _, instance := range unpackRange(valueText(group["objectInstance"])) {
			out[fmt.Sprintf("%v-%d", group["objectType"], instance)] = numberInt64(group["interval"])
		}
	}
	return out
}

var bacnetNameCleaner = strings.NewReplacer("'", ".", "`", ".", "´", ".", " ", "")

// bacnetSubstitute fills the $placeholders of a metric or description template.
var bacnetPlaceholder = regexp.MustCompile(`\$\{?([A-Za-z]+)\}?`)

func bacnetSubstitute(template string, values map[string]string) string {
	return bacnetPlaceholder.ReplaceAllStringFunc(template, func(m string) string {
		name := strings.Trim(m, "${}")
		if v, ok := values[name]; ok {
			return v
		}
		return m
	})
}

// bacnetNaming turns object and device names into metric names as the
// source does: vendorSpecificMapping replaces a whole name, then the
// vendorSpecificNameSubstitutions replace parts of it one after another, in
// the order of the configuration. Descriptions get the
// vendorSpecificDescriptionSubstitutions after their template is filled.
type bacnetNaming struct {
	mapping                     map[string]string
	nameSubst, descriptionSubst [][2]string
}

func newBacnetNaming(cfg map[string]any, order keyOrder) bacnetNaming {
	pairs := func(key string) [][2]string {
		m := mapAt(cfg, key)
		out := [][2]string{}
		for _, k := range order.keys(m, key) {
			out = append(out, [2]string{k, valueText(m[k])})
		}
		return out
	}
	n := bacnetNaming{mapping: map[string]string{}, nameSubst: pairs("vendorSpecificNameSubstitutions"), descriptionSubst: pairs("vendorSpecificDescriptionSubstitutions")}
	for k, v := range mapAt(cfg, "vendorSpecificMapping") {
		n.mapping[k] = valueText(v)
	}
	return n
}

func substituteAll(s string, pairs [][2]string) string {
	for _, p := range pairs {
		s = strings.ReplaceAll(s, p[0], p[1])
	}
	return s
}

func (n bacnetNaming) name(raw string) string {
	if mapped, ok := n.mapping[raw]; ok {
		raw = mapped
	}
	return substituteAll(raw, n.nameSubst)
}

// metric fills the metric and description templates of a device for one
// object; values holds objectName, objectDescription and, if known,
// deviceName and deviceDescription, as the source has them.
func (n bacnetNaming) metric(metricTemplate, descriptionTemplate string, values map[string]string) (name, description string) {
	name = bacnetNameCleaner.Replace(bacnetSubstitute(metricTemplate, values))
	description = substituteAll(bacnetDescriptionCleaner.Replace(bacnetSubstitute(descriptionTemplate, values)), n.descriptionSubst)
	return name, description
}

var bacnetDescriptionCleaner = strings.NewReplacer("'", ".", "`", ".", "´", ".")

// bacnetDeviceName is the device's object name as the source uses it in
// metric names. The source reports a mapped name as "mapped (orig: name)".
func (n bacnetNaming) deviceName(reported string) string {
	if i := strings.LastIndex(reported, " (orig: "); i >= 0 && strings.HasSuffix(reported, ")") {
		reported = reported[i+len(" (orig: ") : len(reported)-1]
	}
	if reported == "" || reported == "N/A" {
		return ""
	}
	return n.name(reported)
}

func (bacnetPlugin) Items(ctx context.Context, env pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	devices := mapAt(cfg, "devices")
	names := map[string]string{}
	if len(devices) > 0 && env.rpc != nil {
		ips := make([]any, 0, len(devices))
		for ip := range devices {
			ips = append(ips, ip)
		}
		// names are a convenience: do not hold up the page for them
		nameCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		answer, err := env.rpc(nameCtx, "source_bacnet.get_device_name_from_ip", map[string]any{"ips": ips})
		cancel()
		if err == nil {
			for ip, raw := range answer {
				if info, ok := raw.(map[string]any); ok {
					names[ip] = valueText(info["device_name"])
				}
			}
		}
	}
	items := make([]pluginItem, 0, len(devices))
	for ip, raw := range devices {
		device, _ := raw.(map[string]any)
		name := names[ip]
		if name == "" {
			name = ip
		}
		description := "IP " + ip
		if id := valueText(device["deviceIdentifier"]); id != "" {
			description += ", device " + id
		}
		items = append(items, pluginItem{ID: ip, Name: name, Description: description, Metrics: len(bacnetConfigured(device))})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func bacnetDeviceFields(device map[string]any) []fieldSpec {
	metricID := valueText(device["metricId"])
	if metricID == "" {
		metricID = "$objectName"
	}
	return []fieldSpec{
		{Key: "metricId", Label: "Metric name template", Help: "placeholders: $objectName, $deviceName", Type: "text", Value: metricID, Required: true},
		{Key: "description", Label: "Description template", Help: "placeholders: $objectName, $objectDescription, $deviceName, $deviceDescription", Type: "text", Value: valueText(device["description"])},
		{Key: "deviceIdentifier", Label: "Device identifier", Help: "optional; the source warns if the device at the IP has another one", Type: "number", Value: valueText(device["deviceIdentifier"])},
		{Key: "chunkSize", Label: "Chunk size", Help: "optional; requests per BACnet multi request", Type: "number", Value: valueText(device["chunkSize"])},
	}
}

func (bacnetPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		return append([]fieldSpec{{Key: "ip", Label: "Device IP", Type: "text", Required: true, Placeholder: "192.0.2.10"}}, bacnetDeviceFields(map[string]any{})...), nil
	}
	device, ok := mapAt(cfg, "devices")[id].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("device %s is not configured", id)
	}
	return bacnetDeviceFields(device), nil
}

func (bacnetPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	devices := bacnetDevices(cfg)
	if id == "" {
		id = strings.TrimSpace(values.Get("ip"))
		if id == "" {
			return "", false, fmt.Errorf("the device IP is required")
		}
		if _, exists := devices[id]; exists {
			return "", false, fmt.Errorf("device %s is already configured", id)
		}
		devices[id] = map[string]any{"objectGroups": []any{}}
	}
	device, ok := devices[id].(map[string]any)
	if !ok {
		return "", false, fmt.Errorf("device %s is not configured", id)
	}
	return id, true, applyFields(device, bacnetDeviceFields(device), values)
}

func (bacnetPlugin) DeleteItem(cfg map[string]any, id string) error {
	devices := mapAt(cfg, "devices")
	if _, ok := devices[id]; !ok {
		return fmt.Errorf("device %s is not configured", id)
	}
	delete(devices, id)
	return nil
}

func (bacnetPlugin) Metrics(ctx context.Context, env pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	device, _ := mapAt(cfg, "devices")[id].(map[string]any)
	if device == nil {
		device = map[string]any{}
	}
	list := pluginMetricList{Columns: []pluginColumn{
		{Key: "type", Label: "Object type"}, {Key: "description", Label: "Description"},
		{Key: "interval", Label: "Interval [s]", Editable: true, Type: "number"},
	}}
	configured := bacnetConfigured(device)
	metricTemplate := valueText(device["metricId"])
	if metricTemplate == "" {
		metricTemplate = "$objectName"
	}
	descriptionTemplate := valueText(device["description"])
	if descriptionTemplate == "" {
		descriptionTemplate = "$objectDescription"
	}
	objects := map[string]any{}
	if env.rpc == nil {
		list.Note = "The source is not reachable; only configured objects are shown."
	} else if answer, err := env.rpc(ctx, "source_bacnet.get_object_list_with_info", map[string]any{"ip": id}); err != nil {
		list.Note = "The device's objects could not be read from the source (" + err.Error() + "); only configured objects are shown."
	} else {
		objects = answer
	}
	naming := newBacnetNaming(cfg, env.order(ctx))
	deviceValues := map[string]string{}
	if len(objects) > 0 && strings.Contains(metricTemplate+descriptionTemplate, "deviceName") {
		nameCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		answer, err := env.rpc(nameCtx, "source_bacnet.get_device_name_from_ip", map[string]any{"ips": []any{id}})
		cancel()
		if info, ok := answer[id].(map[string]any); err == nil && ok {
			if name := naming.deviceName(valueText(info["device_name"])); name != "" {
				deviceValues["deviceName"] = name
			}
		}
	}
	seen := map[string]bool{}
	for objectID, raw := range objects {
		info, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		seen[objectID] = true
		objectType, _, _ := strings.Cut(objectID, "-")
		// the source prefers the vendor-specific address (property 3000)
		objectName := valueText(info["objectName"])
		if vendor := valueText(info["3000"]); vendor != "" {
			objectName = vendor
		}
		values := map[string]string{"objectName": naming.name(objectName), "objectDescription": valueText(info["description"])}
		for k, v := range deviceValues {
			values[k] = v
		}
		name, description := naming.metric(metricTemplate, descriptionTemplate, values)
		interval, active := configured[objectID]
		if interval <= 0 {
			interval = 60
		}
		list.Metrics = append(list.Metrics, pluginMetric{ID: objectID, Active: active, Name: name,
			Values: map[string]string{"type": objectType, "description": description, "interval": strconv.FormatInt(interval, 10)}})
	}
	for objectID, interval := range configured {
		if seen[objectID] {
			continue
		}
		objectType, _, _ := strings.Cut(objectID, "-")
		list.Metrics = append(list.Metrics, pluginMetric{ID: objectID, Active: true, Missing: len(objects) > 0,
			Values: map[string]string{"type": objectType, "interval": strconv.FormatInt(interval, 10)}})
	}
	sort.Slice(list.Metrics, func(i, j int) bool { return list.Metrics[i].ID < list.Metrics[j].ID })
	return list, nil
}

// SaveMetrics stores the selected objects as object groups, one per object
// type and interval, with instance ranges packed.
func (bacnetPlugin) SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error {
	device, ok := mapAt(cfg, "devices")[id].(map[string]any)
	if !ok {
		return fmt.Errorf("device %s is not configured; save its settings first", id)
	}
	type groupKey struct {
		objectType string
		interval   int64
	}
	groups := map[groupKey][]int{}
	configured := bacnetConfigured(device)
	for _, objectID := range active {
		sep := strings.LastIndex(objectID, "-")
		instance, err := strconv.Atoi(objectID[sep+1:])
		if sep < 1 || err != nil {
			return fmt.Errorf("invalid BACnet object %q", objectID)
		}
		interval := configured[objectID]
		if text := strings.TrimSpace(values.Get("interval." + objectID)); text != "" {
			if interval, err = strconv.ParseInt(text, 10, 64); err != nil {
				return fmt.Errorf("invalid interval for %s", objectID)
			}
		}
		if interval <= 0 {
			interval = 60
		}
		key := groupKey{objectID[:sep], interval}
		groups[key] = append(groups[key], instance)
	}
	keys := make([]groupKey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].objectType == keys[j].objectType {
			return keys[i].interval < keys[j].interval
		}
		return keys[i].objectType < keys[j].objectType
	})
	objectGroups := make([]any, 0, len(keys))
	for _, k := range keys {
		objectGroups = append(objectGroups, map[string]any{"objectType": k.objectType, "interval": k.interval, "objectInstance": packRange(groups[k])})
	}
	device["objectGroups"] = objectGroups
	return nil
}

func (bacnetPlugin) GlobalFields(cfg map[string]any) []fieldSpec {
	filter := ""
	if list, ok := cfg["discoverObjectTypeFilter"].([]any); ok {
		parts := make([]string, len(list))
		for i, v := range list {
			parts[i] = fmt.Sprint(v)
		}
		filter = strings.Join(parts, ",")
	}
	return []fieldSpec{
		{Key: "bacnetReaderAddress", Label: "Reader address", Help: "IP address of the source as a BACnet device, in CIDR notation", Type: "text", Value: valueText(cfg["bacnetReaderAddress"])},
		{Key: "bacnetReaderObjectIdentifier", Label: "Reader object identifier", Type: "number", Value: valueText(cfg["bacnetReaderObjectIdentifier"])},
		{Key: "devicePrefix", Label: "Device name filter", Help: "regular expression; discovery lists only matching devices", Type: "text", Value: valueText(cfg["devicePrefix"])},
		{Key: "discoverObjectTypeFilter", Label: "Discovered object types", Help: "comma separated, e.g. analogInput,analogValue", Type: "text", Value: filter},
		{Key: "vendorSpecificNameSubstitutions", Label: "Name substitutions", Help: "JSON object; replaces matching parts of object and device names after the mapping, one after another in the stored order (new entries are appended)", Type: "json", Value: valueText(cfg["vendorSpecificNameSubstitutions"])},
		{Key: "vendorSpecificDescriptionSubstitutions", Label: "Description substitutions", Help: "JSON object; replaces matching parts of descriptions", Type: "json", Value: valueText(cfg["vendorSpecificDescriptionSubstitutions"])},
		{Key: "vendorSpecificMapping", Label: "Name mapping", Help: "JSON object; replaces whole object and device names, before the substitutions", Type: "json", Value: valueText(cfg["vendorSpecificMapping"])},
	}
}

func (p bacnetPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	fields := p.GlobalFields(cfg)
	if err := applyFields(cfg, fields, values); err != nil {
		return err
	}
	if text, ok := cfg["discoverObjectTypeFilter"].(string); ok {
		list := []any{}
		for _, part := range strings.Split(strings.ReplaceAll(text, " ", ""), ",") {
			if part != "" {
				list = append(list, part)
			}
		}
		cfg["discoverObjectTypeFilter"] = list
	}
	for _, key := range []string{"vendorSpecificNameSubstitutions", "vendorSpecificDescriptionSubstitutions", "vendorSpecificMapping"} {
		if v, ok := cfg[key]; ok {
			if _, isObject := v.(map[string]any); !isObject {
				return fmt.Errorf("%s must be a JSON object", key)
			}
		}
	}
	return nil
}

// Devices advertised on the network but not configured yet, for the
// "add device" form.
func bacnetAdvertised(ctx context.Context, env pluginEnv, cfg map[string]any) []pluginItem {
	if env.rpc == nil {
		return nil
	}
	answer, err := env.rpc(ctx, "source_bacnet.get_advertised_devices", nil)
	if err != nil {
		return nil
	}
	configured := mapAt(cfg, "devices")
	filter, _ := regexp.Compile("^(?:" + valueText(cfg["devicePrefix"]) + ")$")
	out := []pluginItem{}
	for ip, raw := range answer {
		info, _ := raw.(map[string]any)
		if _, exists := configured[ip]; exists || info == nil {
			continue
		}
		name := valueText(info["device_name"])
		if filter != nil && cfg["devicePrefix"] != nil && !filter.MatchString(name) {
			continue
		}
		out = append(out, pluginItem{ID: ip, Name: name, Description: "device " + valueText(info["device_id"])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

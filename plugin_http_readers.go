package main

import (
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The parse plugins of metricq-source-http (metricq_source_http/plugins):
// what a metric of each reads, which values the workbench offers for a
// page, and the configuration entry of a new metric.

// sidecoolerDataTypes are the conversions of the sidecooler plugin: the
// number, its absolute value, the absolute value times 1000, or 1 if the
// value is "Yes".
var sidecoolerDataTypes = []string{"number", "absolute", "absolute_kilo", "state"}

func httpColumns(reader string) []pluginColumn {
	columns := []pluginColumn{{Key: "value", Label: "Value at endpoint"}}
	if reader == httpReadSidecooler {
		columns = append(columns, pluginColumn{Key: "data_type", Label: "Data type", Editable: true, Type: "select", Options: sidecoolerDataTypes})
	}
	return append(columns, pluginColumn{Key: "unit", Label: "Unit", Editable: true, Type: "text"}, pluginColumn{Key: "description", Label: "Description", Editable: true, Type: "text"})
}

// httpConfiguredID is what a configured metric reads: its JSON path
// (without "$."), its sensor path or its sidecooler key.
func httpConfiguredID(reader string, m map[string]any) string {
	switch reader {
	case httpReadOpenBMC:
		return valueText(m["path"])
	case httpReadSidecooler:
		return valueText(mapAt(m, "plugin_params")["key"])
	}
	return strings.TrimPrefix(valueText(mapAt(m, "plugin_params")["json_path"]), "$.")
}

func httpConfiguredValues(reader string, m map[string]any, value string) map[string]string {
	values := map[string]string{"value": value, "unit": valueText(m["unit"]), "description": valueText(m["description"])}
	if reader == httpReadSidecooler {
		values["data_type"] = valueText(mapAt(m, "plugin_params")["data_type"])
	}
	return values
}

var nonNamePart = regexp.MustCompile(`[^A-Za-z0-9_.]+`)

// httpNewKey derives the metric key (name suffix) of a new metric: JSON
// list indices and sensor path parts become name parts.
func httpNewKey(reader, id string) string {
	switch reader {
	case httpReadOpenBMC:
		id = strings.ReplaceAll(strings.TrimPrefix(id, openbmcSensorPrefix), "/", ".")
	case httpReadSidecooler:
		id = strings.ReplaceAll(id, ".", "_")
	default:
		id = strings.NewReplacer("[", ".", "]", "").Replace(id)
	}
	return nonNamePart.ReplaceAllString(id, "_")
}

func httpNewEntry(reader, path, id string) map[string]any {
	switch reader {
	case httpReadOpenBMC:
		return map[string]any{"path": id, "plugin": httpReadOpenBMC}
	case httpReadSidecooler:
		return map[string]any{"path": path, "plugin": httpReadSidecooler, "plugin_params": map[string]any{"key": id, "data_type": "number"}}
	}
	return map[string]any{"path": path, "plugin": httpReadJSON, "plugin_params": map[string]any{"json_path": "$." + id}}
}

// httpDetectReader guesses the plugin for a path without metrics: JSON
// answers are read with json, HTML pages with key=value; pairs with
// sidecooler.
func httpDetectReader(body []byte) string {
	var object map[string]any
	if decodeJSONBytes(body, &object) == nil {
		return httpReadJSON
	}
	if len(sidecoolerValues(string(body))) > 0 {
		return httpReadSidecooler
	}
	return ""
}

// httpOffers lists what the page offers, by metric id.
func httpOffers(reader string, body []byte) (map[string]map[string]string, error) {
	offered := map[string]map[string]string{}
	switch reader {
	case httpReadSidecooler:
		pairs := sidecoolerValues(string(body))
		if len(pairs) == 0 {
			return nil, fmt.Errorf("the page has no key=value; pairs")
		}
		for key, value := range pairs {
			dataType := "number"
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				dataType = "state"
			}
			offered[key] = map[string]string{"value": value, "data_type": dataType}
		}
		return offered, nil
	}
	var object map[string]any
	if err := decodeJSONBytes(body, &object); err != nil {
		return nil, fmt.Errorf("the answer is not a JSON object")
	}
	if reader == httpReadOpenBMC {
		for path, sensor := range openbmcValues(object) {
			offered[path] = sensor
		}
		if len(offered) == 0 {
			return nil, fmt.Errorf("the answer lists no sensors")
		}
		return offered, nil
	}
	leaves := map[string]any{}
	flattenJSON("", object, leaves)
	for jp, v := range leaves {
		offered[jp] = map[string]string{"value": valueText(v)}
	}
	return offered, nil
}

// openbmcValues reads the sensor list of an OpenBMC
// (GET /xyz/openbmc_project/sensors/enumerate):
// {"data": {"<sensor path>": {"Value": 23000, "Scale": -3, "Unit": "….DegreesC"}}};
// the openbmc plugin reports Value·10^Scale of one sensor path.
func openbmcValues(object map[string]any) map[string]map[string]string {
	out := map[string]map[string]string{}
	for path, raw := range mapAt(object, "data") {
		sensor, ok := raw.(map[string]any)
		if !ok || !strings.HasPrefix(path, openbmcSensorPrefix) {
			continue
		}
		value, ok := numberValue(sensor["Value"])
		if !ok {
			continue
		}
		scale, _ := numberValue(sensor["Scale"])
		out[path] = map[string]string{
			"value": strconv.FormatFloat(value*math.Pow(10, scale), 'g', 6, 64),
			"unit":  openbmcUnit(valueText(sensor["Unit"])),
		}
	}
	return out
}

// openbmcUnit suggests the unit metadata for an OpenBMC unit name.
func openbmcUnit(unit string) string {
	unit = unit[strings.LastIndex(unit, ".")+1:]
	switch unit {
	case "DegreesC":
		return "degC"
	case "RPMS":
		return "rpm"
	case "Volts":
		return "V"
	case "Amperes":
		return "A"
	case "Watts":
		return "W"
	case "Joules":
		return "J"
	case "Meters":
		return "m"
	case "Percent":
		return "%"
	}
	return unit
}

var (
	htmlComment    = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlTag        = regexp.MustCompile(`<[^>]*>`)
	whitespace     = regexp.MustCompile(`\s`)
	sidecoolerPair = regexp.MustCompile(`^(.+)=(.+);`)
)

// sidecoolerValues reads the page as the sidecooler plugin does: in each
// text run between tags, without any whitespace, "key=value;".
func sidecoolerValues(page string) map[string]string {
	out := map[string]string{}
	for _, text := range htmlTag.Split(htmlComment.ReplaceAllString(page, ""), -1) {
		text = whitespace.ReplaceAllString(html.UnescapeString(text), "")
		if pair := sidecoolerPair.FindStringSubmatch(text); pair != nil {
			out[pair[1]] = pair[2]
		}
	}
	return out
}

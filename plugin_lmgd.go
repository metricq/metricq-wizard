package main

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// lmgdPlugin edits metricq-source-lmgd configurations (ZES LMG power
// analyzers): channels with name, coupling and ranges, each with a list of
// measured quantities; which quantities exist depends on the measurement
// mode.
type lmgdPlugin struct{}

var lmgdMetricNames = map[string]string{"voltage_min": "voltage.min", "voltage_max": "voltage.max", "voltage_crest": "voltage_crest", "current_min": "current.min", "current_max": "current.max", "current_crest": "current_crest", "apparent_power": "apparent_power", "reactive_power": "reactive_power"}

type sourceMetricChoice struct {
	ID, Name, Bandwidth string
	Active              bool
}

// lmgdMetricChoices lists the quantities a channel can measure in the
// configured mode, with the metric names the source declares for them.
func lmgdMetricChoices(doc map[string]any, index int) ([]sourceMetricChoice, error) {
	channels, ok := doc["channels"].([]any)
	if !ok || index < 0 || index >= len(channels) {
		return nil, fmt.Errorf("channel not found")
	}
	channel, ok := channels[index].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid channel config")
	}
	measurement, _ := doc["measurement"].(map[string]any)
	mode := fmt.Sprint(measurement["mode"])
	ids := []string{"voltage", "current", "power"}
	if mode == "cycle" {
		ids = append(ids, "voltage_min", "voltage_max", "voltage_crest", "current_min", "current_max", "current_crest", "apparent_power", "reactive_power", "phi")
	}
	if mode == "gapless" {
		ids = append(ids, "voltage@narrow", "current@narrow", "power@narrow")
	}
	active := map[string]bool{}
	if configured, ok := channel["metrics"].([]any); ok {
		for _, id := range configured {
			active[fmt.Sprint(id)] = true
		}
	}
	name := fmt.Sprint(channel["name"])
	out := make([]sourceMetricChoice, 0, len(ids))
	for _, id := range ids {
		mapped := lmgdMetricNames[id]
		if mapped == "" {
			mapped = strings.ReplaceAll(id, "@", ".")
		}
		bandwidth := ""
		if mode == "gapless" {
			bandwidth = "wide"
			if strings.Contains(id, "@") {
				bandwidth = strings.SplitN(id, "@", 2)[1]
			}
		}
		out = append(out, sourceMetricChoice{id, name + "." + mapped, bandwidth, active[id]})
	}
	return out, nil
}

func (lmgdPlugin) Name() string     { return "LMG" }
func (lmgdPlugin) ItemNoun() string { return "channel" }

func lmgdChannels(cfg map[string]any) []any {
	channels, _ := cfg["channels"].([]any)
	return channels
}

func lmgdChannel(cfg map[string]any, id string) (map[string]any, int, error) {
	i, err := strconv.Atoi(id)
	channels := lmgdChannels(cfg)
	if err != nil || i < 0 || i >= len(channels) {
		return nil, 0, fmt.Errorf("channel %s not found", id)
	}
	channel, ok := channels[i].(map[string]any)
	if !ok {
		return nil, 0, fmt.Errorf("channel %s is not an object", id)
	}
	return channel, i, nil
}

func (lmgdPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	items := []pluginItem{}
	for i, raw := range lmgdChannels(cfg) {
		channel, _ := raw.(map[string]any)
		metrics, _ := channel["metrics"].([]any)
		items = append(items, pluginItem{ID: strconv.Itoa(i), Name: valueText(channel["name"]),
			Description: fmt.Sprintf("channel %d · %v · %v V · %v A", i+1, channel["coupling"], channel["voltage_range"], channel["current_range"]), Metrics: len(metrics)})
	}
	return items, nil
}

func lmgdChannelFields(channel map[string]any) []fieldSpec {
	coupling := valueText(channel["coupling"])
	if coupling == "" {
		coupling = "AC"
	}
	return []fieldSpec{
		{Key: "name", Label: "Name", Help: "metric name prefix of the channel", Type: "text", Value: valueText(channel["name"]), Required: true},
		{Key: "coupling", Label: "Coupling", Type: "select", Options: []string{"AC", "ACDC"}, Value: coupling},
		{Key: "voltage_range", Label: "Voltage range [V]", Type: "number", Value: valueText(channel["voltage_range"])},
		{Key: "current_range", Label: "Current range [A]", Type: "number", Value: valueText(channel["current_range"])},
	}
}

func (lmgdPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		return lmgdChannelFields(map[string]any{}), nil
	}
	channel, _, err := lmgdChannel(cfg, id)
	if err != nil {
		return nil, err
	}
	return lmgdChannelFields(channel), nil
}

func (lmgdPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	if id == "" {
		channel := map[string]any{"metrics": []any{}}
		if err := applyFields(channel, lmgdChannelFields(channel), values); err != nil {
			return "", false, err
		}
		cfg["channels"] = append(lmgdChannels(cfg), channel)
		return strconv.Itoa(len(lmgdChannels(cfg)) - 1), true, nil
	}
	channel, _, err := lmgdChannel(cfg, id)
	if err != nil {
		return "", false, err
	}
	return id, true, applyFields(channel, lmgdChannelFields(channel), values)
}

func (lmgdPlugin) DeleteItem(cfg map[string]any, id string) error {
	_, i, err := lmgdChannel(cfg, id)
	if err != nil {
		return err
	}
	channels := lmgdChannels(cfg)
	cfg["channels"] = append(channels[:i:i], channels[i+1:]...)
	return nil
}

func (lmgdPlugin) Metrics(_ context.Context, _ pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	index, err := strconv.Atoi(id)
	if err != nil {
		return pluginMetricList{}, fmt.Errorf("channel %s not found", id)
	}
	choices, err := lmgdMetricChoices(cfg, index)
	if err != nil {
		return pluginMetricList{}, err
	}
	list := pluginMetricList{}
	gapless := false
	for _, c := range choices {
		if c.Bandwidth != "" {
			gapless = true
		}
		list.Metrics = append(list.Metrics, pluginMetric{ID: c.ID, Name: c.Name, Active: c.Active, Values: map[string]string{"bandwidth": c.Bandwidth}})
	}
	if gapless {
		list.Columns = []pluginColumn{{Key: "bandwidth", Label: "Bandwidth"}}
	}
	return list, nil
}

func (lmgdPlugin) SaveMetrics(cfg map[string]any, id string, active []string, _ url.Values) error {
	channel, index, err := lmgdChannel(cfg, id)
	if err != nil {
		return err
	}
	choices, err := lmgdMetricChoices(cfg, index)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, c := range choices {
		allowed[c.ID] = true
	}
	selected := make([]any, 0, len(active))
	for _, m := range active {
		if !allowed[m] {
			return fmt.Errorf("%q is not measured in this mode", m)
		}
		selected = append(selected, m)
	}
	channel["metrics"] = selected
	return nil
}

func lmgdGlobalFields(cfg map[string]any) []fieldSpec {
	measurement := mapAt(cfg, "measurement")
	device := mapAt(measurement, "device")
	return []fieldSpec{
		{Key: "mode", Label: "Measurement mode", Help: "cycle offers min/max/crest/apparent and reactive power, gapless a narrow band", Type: "select", Options: []string{"cycle", "gapless"}, Value: valueText(measurement["mode"])},
		{Key: "sampling_rate", Label: "Sampling rate [Hz]", Type: "number", Value: valueText(measurement["sampling_rate"])},
		{Key: "filter", Label: "Filter", Type: "text", Value: valueText(measurement["filter"])},
		{Key: "chunk_size", Label: "Chunk size", Type: "number", Value: valueText(cfg["chunk_size"])},
		{Key: "connection", Label: "Connection", Type: "select", Options: []string{"serial", "socket"}, Value: valueText(device["connection"])},
		{Key: "ip", Label: "IP (socket)", Type: "text", Value: valueText(device["ip"])},
		{Key: "port", Label: "Port (serial device or socket port)", Type: "text", Value: valueText(device["port"])},
		{Key: "serial", Label: "Device serial number", Type: "text", Value: valueText(device["serial"])},
		{Key: "num_channels", Label: "Number of channels", Type: "number", Value: valueText(device["num_channels"])},
	}
}

func (lmgdPlugin) GlobalFields(cfg map[string]any) []fieldSpec { return lmgdGlobalFields(cfg) }

// SaveGlobal writes the nested measurement settings; more channels than
// configured are added as empty channels, as the legacy plugin did.
func (lmgdPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	measurement := mapAt(cfg, "measurement")
	if measurement == nil {
		measurement = map[string]any{}
		cfg["measurement"] = measurement
	}
	device := mapAt(measurement, "device")
	if device == nil {
		device = map[string]any{}
		measurement["device"] = device
	}
	targets := map[string]map[string]any{"mode": measurement, "sampling_rate": measurement, "filter": measurement, "chunk_size": cfg}
	for _, f := range lmgdGlobalFields(cfg) {
		target := targets[f.Key]
		if target == nil {
			target = device
		}
		if err := applyFields(target, []fieldSpec{f}, values); err != nil {
			return err
		}
	}
	want := int(numberInt64(device["num_channels"]))
	for i := len(lmgdChannels(cfg)); i < want; i++ {
		cfg["channels"] = append(lmgdChannels(cfg), map[string]any{"name": fmt.Sprintf("empty%d", i+1), "coupling": "AC", "voltage_range": 250, "current_range": 16, "metrics": []any{}})
	}
	return nil
}

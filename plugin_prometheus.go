package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// prometheusPlugin edits metricq-source-prometheus configurations: hosts
// keyed by the exporter URL (which may carry credentials), each with
// metrics keyed by the Prometheus metric family. The source reads the
// first gauge series of a family that matches the label selectors and
// declares <prefix>.<host prefix>.<suffix>.
type prometheusPlugin struct{}

func (prometheusPlugin) Name() string     { return "Prometheus" }
func (prometheusPlugin) ItemNoun() string { return "exporter" }

// prometheusItemID hides the exporter URL, which may contain a password,
// from item ids (they end up in request URLs and logs).
func prometheusItemID(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return hex.EncodeToString(sum[:6])
}

func prometheusHost(cfg map[string]any, id string) (string, map[string]any, error) {
	for key, raw := range mapAt(cfg, "hosts") {
		if prometheusItemID(key) == id {
			host, ok := raw.(map[string]any)
			if !ok {
				return "", nil, fmt.Errorf("exporter is not an object")
			}
			return key, host, nil
		}
	}
	return "", nil, fmt.Errorf("exporter not found")
}

// redactURL shows an exporter URL without its password.
func redactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.User == nil {
		return rawURL
	}
	u.User = url.User(u.User.Username())
	return u.String()
}

func (prometheusPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	hosts := mapAt(cfg, "hosts")
	items := make([]pluginItem, 0, len(hosts))
	for _, key := range sortedKeys(hosts) {
		host, _ := hosts[key].(map[string]any)
		name := valueText(host["prefix"])
		if name == "" {
			name = redactURL(key)
		}
		description := redactURL(key)
		if interval := valueText(host["interval"]); interval != "" {
			description += " · every " + interval
		}
		items = append(items, pluginItem{ID: prometheusItemID(key), Name: name, Description: description, Metrics: len(mapAt(host, "metrics"))})
	}
	return items, nil
}

func prometheusHostFields(rawURL string, host map[string]any) []fieldSpec {
	plain, user := rawURL, ""
	if u, err := url.Parse(rawURL); err == nil && u.User != nil {
		user = u.User.Username()
		u.User = nil
		plain = u.String()
	}
	return []fieldSpec{
		{Key: "url", Label: "Exporter URL", Help: "e.g. http://node1:9100/metrics", Type: "text", Value: plain, Required: true},
		{Key: "user", Label: "User", Help: "basic auth, stored in the URL", Type: "text", Value: user},
		{Key: "password", Label: "Password", Help: "leave empty to keep the current password", Type: "password"},
		{Key: "prefix", Label: "Metric name prefix", Help: "appended to the global prefix", Type: "text", Value: valueText(host["prefix"])},
		{Key: "interval", Label: "Interval", Help: "Go duration such as 10s; empty: the default interval", Type: "text", Value: valueText(host["interval"])},
	}
}

func checkDuration(label string, v any) error {
	text, _ := v.(string)
	if text == "" {
		return nil
	}
	if d, err := time.ParseDuration(text); err != nil || d <= 0 {
		return fmt.Errorf("%s: %q is not a duration such as 10s or 500ms", label, text)
	}
	return nil
}

// prometheusURL builds the host key from the form: URL plus credentials;
// an empty password keeps the one of the old URL.
func prometheusURL(old string, values url.Values) (string, error) {
	u, err := url.Parse(strings.TrimSpace(values.Get("url")))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("the exporter URL must be an http or https URL")
	}
	user, password := strings.TrimSpace(values.Get("user")), values.Get("password")
	if password == "" {
		if o, err := url.Parse(old); err == nil && o.User != nil {
			password, _ = o.User.Password()
		}
	}
	u.User = nil
	if user != "" {
		if password != "" {
			u.User = url.UserPassword(user, password)
		} else {
			u.User = url.User(user)
		}
	}
	return u.String(), nil
}

func (prometheusPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		return prometheusHostFields("", map[string]any{}), nil
	}
	key, host, err := prometheusHost(cfg, id)
	if err != nil {
		return nil, err
	}
	return prometheusHostFields(key, host), nil
}

func (prometheusPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	hosts := mapAt(cfg, "hosts")
	if hosts == nil {
		hosts = map[string]any{}
		cfg["hosts"] = hosts
	}
	old, host := "", map[string]any{"metrics": map[string]any{}}
	if id != "" {
		var err error
		if old, host, err = prometheusHost(cfg, id); err != nil {
			return "", false, err
		}
	}
	key, err := prometheusURL(old, values)
	if err != nil {
		return "", false, err
	}
	if _, taken := hosts[key]; taken && key != old {
		return "", false, fmt.Errorf("%s is already configured", redactURL(key))
	}
	fields := prometheusHostFields(old, host)[3:] // prefix, interval
	if err := applyFields(host, fields, values); err != nil {
		return "", false, err
	}
	if err := checkDuration("Interval", host["interval"]); err != nil {
		return "", false, err
	}
	if old != "" {
		delete(hosts, old)
	}
	hosts[key] = host
	return prometheusItemID(key), true, nil
}

func (prometheusPlugin) DeleteItem(cfg map[string]any, id string) error {
	key, _, err := prometheusHost(cfg, id)
	if err != nil {
		return err
	}
	delete(mapAt(cfg, "hosts"), key)
	return nil
}

type promFamily struct {
	Help, Sample string
	Series       int
}

// parsePrometheusText reads the gauge families of a text exposition: the
// only type the source reads.
func parsePrometheusText(text string) map[string]*promFamily {
	types, help := map[string]string{}, map[string]string{}
	families := map[string]*promFamily{}
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			name, kind, _ := strings.Cut(rest, " ")
			types[name] = strings.TrimSpace(kind)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# HELP "); ok {
			name, text, _ := strings.Cut(rest, " ")
			help[name] = text
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name := line
		if i := strings.IndexAny(line, "{ "); i >= 0 {
			name = line[:i]
		}
		if types[name] != "gauge" {
			continue
		}
		f := families[name]
		if f == nil {
			f = &promFamily{Help: help[name], Sample: strings.TrimSpace(strings.TrimPrefix(line, name))}
			families[name] = f
		}
		f.Series++
	}
	return families
}

func selectorsText(v any) string {
	selectors, _ := v.(map[string]any)
	parts := []string{}
	for _, k := range sortedKeys(selectors) {
		parts = append(parts, k+"="+valueText(selectors[k]))
	}
	return strings.Join(parts, ", ")
}

func parseSelectors(text string) (map[string]any, error) {
	out := map[string]any{}
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("label selector %q is not label=value", part)
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return out, nil
}

func prometheusPrefix(cfg, host map[string]any) string {
	prefix := ""
	if p := valueText(cfg["prefix"]); p != "" {
		prefix = p + "."
	}
	if p := valueText(host["prefix"]); p != "" {
		prefix += p + "."
	}
	return prefix
}

func (prometheusPlugin) Metrics(ctx context.Context, env pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	key, host, err := prometheusHost(cfg, id)
	if err != nil {
		return pluginMetricList{}, err
	}
	list := pluginMetricList{Columns: []pluginColumn{
		{Key: "sample", Label: "First series"},
		{Key: "suffix", Label: "Name suffix", Editable: true, Type: "text"},
		{Key: "selectors", Label: "Label selectors", Editable: true, Type: "text"},
		{Key: "unit", Label: "Unit", Editable: true, Type: "text"},
		{Key: "description", Label: "Description", Editable: true, Type: "text"},
	}}
	families := map[string]*promFamily{}
	if env.fetchText == nil {
		list.Note = "The exporter cannot be read from here; only configured metrics are shown."
	} else if text, err := env.fetchText(ctx, key); err != nil {
		list.Note = "The exporter could not be read (" + strings.ReplaceAll(err.Error(), key, redactURL(key)) + "); only configured metrics are shown."
	} else {
		families = parsePrometheusText(text)
		if len(families) == 0 {
			list.Note = "The exporter offers no gauges; the source reads only gauges."
		}
	}
	prefix := prometheusPrefix(cfg, host)
	configured := mapAt(host, "metrics")
	for name, f := range families {
		m, active := configured[name].(map[string]any)
		suffix, description := name, f.Help
		if active {
			suffix, description = valueText(m["suffix"]), valueText(m["description"])
		}
		sample := f.Sample
		if f.Series > 1 {
			sample = fmt.Sprintf("%s (%d series)", sample, f.Series)
		}
		list.Metrics = append(list.Metrics, pluginMetric{ID: name, Name: prefix + suffix, Active: active, Values: map[string]string{
			"sample": sample, "suffix": suffix, "selectors": selectorsText(m["selectors"]), "unit": valueText(m["unit"]), "description": description}})
	}
	for name, raw := range configured {
		if families[name] != nil {
			continue
		}
		m, _ := raw.(map[string]any)
		list.Metrics = append(list.Metrics, pluginMetric{ID: name, Name: prefix + valueText(m["suffix"]), Active: true, Missing: len(families) > 0, Values: map[string]string{
			"suffix": valueText(m["suffix"]), "selectors": selectorsText(m["selectors"]), "unit": valueText(m["unit"]), "description": valueText(m["description"])}})
	}
	sort.Slice(list.Metrics, func(i, j int) bool { return list.Metrics[i].ID < list.Metrics[j].ID })
	return list, nil
}

// SaveMetrics configures exactly the selected families with the edited
// suffix, selectors, unit and description; a new family gets its name as
// suffix.
func (prometheusPlugin) SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error {
	_, host, err := prometheusHost(cfg, id)
	if err != nil {
		return err
	}
	old := mapAt(host, "metrics")
	metrics := map[string]any{}
	suffixes := map[string]string{}
	for _, name := range active {
		if name == "" || strings.ContainsAny(name, "{} \t\r\n") {
			return fmt.Errorf("invalid metric family %q", name)
		}
		m, _ := old[name].(map[string]any)
		if m == nil {
			m = map[string]any{"suffix": name}
		}
		if v, ok := values["suffix."+name]; ok {
			m["suffix"] = strings.TrimSpace(v[0])
		}
		suffix := valueText(m["suffix"])
		if err := checkMetricSuffix(suffix); err != nil {
			return fmt.Errorf("%s: %v", name, err)
		}
		if other, taken := suffixes[suffix]; taken {
			return fmt.Errorf("%s and %s both declare the suffix %s", other, name, suffix)
		}
		suffixes[suffix] = name
		if v, ok := values["selectors."+name]; ok {
			selectors, err := parseSelectors(v[0])
			if err != nil {
				return fmt.Errorf("%s: %v", name, err)
			}
			if len(selectors) > 0 {
				m["selectors"] = selectors
			} else {
				delete(m, "selectors")
			}
		}
		for _, column := range []string{"unit", "description"} {
			if v, ok := values[column+"."+name]; ok {
				if text := strings.TrimSpace(v[0]); text != "" {
					m[column] = text
				} else {
					delete(m, column)
				}
			}
		}
		metrics[name] = m
	}
	host["metrics"] = metrics
	return nil
}

func (prometheusPlugin) GlobalFields(cfg map[string]any) []fieldSpec {
	return []fieldSpec{
		{Key: "prefix", Label: "Metric name prefix", Type: "text", Value: valueText(cfg["prefix"])},
		{Key: "interval", Label: "Default interval", Help: "Go duration such as 10s, for exporters without their own", Type: "text", Value: valueText(cfg["interval"])},
	}
}

func (p prometheusPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	if err := applyFields(cfg, p.GlobalFields(cfg), values); err != nil {
		return err
	}
	return checkDuration("Default interval", cfg["interval"])
}

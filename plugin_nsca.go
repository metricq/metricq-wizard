package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// nscaPlugin edits metricq-sink-nsca configurations: passive checks for
// Centreon/Nagios (or Checkmk local checks), each a list of metrics with
// value ranges and a timeout. It is the only plugin of a sink; the workbench
// shows it like a source, with the checks as items and their metrics as the
// metric list. Unlike a source, nothing is discovered: the list is the
// configured metrics, and new ones are entered by name.
type nscaPlugin struct{}

// nscaConfig tells a metricq-sink-nsca configuration by its checks and the
// settings only this sink has.
func nscaConfig(token string, cfg map[string]any) bool {
	if _, ok := cfg["checks"].(map[string]any); !ok {
		return false
	}
	kind := strings.ToLower(fmt.Sprint(cfg["type"]))
	return strings.Contains(token, "nsca") || strings.Contains(kind, "nsca") || cfg["nsca"] != nil || cfg["checkmk"] != nil || cfg["reporting_host"] != nil
}

func (nscaPlugin) Name() string     { return "NSCA" }
func (nscaPlugin) ItemNoun() string { return "check" }

func nscaChecks(cfg map[string]any) map[string]any {
	checks, _ := cfg["checks"].(map[string]any)
	return checks
}

func nscaCheck(cfg map[string]any, id string) (map[string]any, error) {
	check, ok := nscaChecks(cfg)[id].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("check %s not found", id)
	}
	return check, nil
}

func nscaMetrics(check map[string]any) []string {
	raw, _ := check["metrics"].([]any)
	out := make([]string, 0, len(raw))
	for _, m := range raw {
		out = append(out, fmt.Sprint(m))
	}
	return out
}

// nscaSummary describes a check in one line: ranges and timeout.
func nscaSummary(check map[string]any) string {
	parts := []string{}
	ranges := func(label, below, above string) {
		b, a := valueText(check[below]), valueText(check[above])
		switch {
		case b != "" && a != "":
			parts = append(parts, fmt.Sprintf("%s <%s or >%s", label, b, a))
		case b != "":
			parts = append(parts, fmt.Sprintf("%s <%s", label, b))
		case a != "":
			parts = append(parts, fmt.Sprintf("%s >%s", label, a))
		}
	}
	ranges("warn", "warning_below", "warning_above")
	ranges("crit", "critical_below", "critical_above")
	if t := valueText(check["timeout"]); t != "" {
		parts = append(parts, "timeout "+t)
	}
	if len(parts) == 0 {
		return "no ranges, no timeout"
	}
	return strings.Join(parts, " · ")
}

func (nscaPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	names := make([]string, 0, len(nscaChecks(cfg)))
	for name := range nscaChecks(cfg) {
		names = append(names, name)
	}
	sort.Strings(names)
	items := make([]pluginItem, 0, len(names))
	for _, name := range names {
		check, _ := nscaChecks(cfg)[name].(map[string]any)
		items = append(items, pluginItem{ID: name, Name: name, Description: nscaSummary(check), Metrics: len(nscaMetrics(check))})
	}
	return items, nil
}

const nscaDurationHelp = "e.g. 30s, 5min, 1h; a number alone means seconds"

var postprocessingTypes = []string{"", "debounce", "ignore_short_transitions", "soft_fail"}

func nscaCheckFields(name string, check map[string]any) []fieldSpec {
	post, _ := check["transition_postprocessing"].(map[string]any)
	fields := []fieldSpec{
		{Key: "name", Label: "Service name", Help: "the passive check's service name in Centreon/Nagios (Checkmk: the service); no spaces or semicolons", Type: "text", Value: name, Required: true},
		{Key: "timeout", Label: "Timeout", Help: "WARNING if no value arrives for this long; " + nscaDurationHelp, Type: "text", Value: valueText(check["timeout"]), Placeholder: "no timeout check"},
		{Key: "warning_below", Label: "Warning below", Type: "number", Value: valueText(check["warning_below"])},
		{Key: "warning_above", Label: "Warning above", Type: "number", Value: valueText(check["warning_above"])},
		{Key: "critical_below", Label: "Critical below", Type: "number", Value: valueText(check["critical_below"])},
		{Key: "critical_above", Label: "Critical above", Type: "number", Value: valueText(check["critical_above"])},
		{Type: "note", Value: "Ranges must satisfy critical below ≤ warning below < warning above ≤ critical above. Any range makes the sink decode every value of these metrics; leave them empty to check only the timeout."},
		{Key: "ignore", Label: "Ignored values", Help: "values never reported as WARNING or CRITICAL, comma-separated (e.g. 0)", Type: "text", Value: nscaNumberList(check["ignore"])},
		{Key: "resend_interval", Label: "Resend interval", Help: "report the state again after this long, also when it did not change; empty: the global interval", Type: "text", Value: valueText(check["resend_interval"])},
		{Key: "transition_debounce_window", Label: "Debounce window", Help: "suppress state changes that do not hold for most of this window; " + nscaDurationHelp, Type: "text", Value: valueText(check["transition_debounce_window"])},
		{Key: "postprocessing", Label: "Transition postprocessing", Type: "select", Options: postprocessingTypes, Value: valueText(post["type"])},
		{Key: "minimum_duration", Label: "Minimum duration (ignore_short_transitions)", Type: "text", Value: valueText(post["minimum_duration"])},
		{Key: "max_fail_count", Label: "Max fail count (soft_fail)", Help: "consecutive bad states ignored in favour of the preceding good one", Type: "number", Value: valueText(post["max_fail_count"])},
		{Key: "plugins", Label: "Plugins", Help: "Python plugin files of the sink, as JSON: {\"name\": {\"file\": \"…\", \"config\": {…}}}", Type: "json", Value: valueText(check["plugins"])},
	}
	if name == "" {
		fields = append(fields[:1], append([]fieldSpec{{Key: "metrics", Label: "Metrics", Help: "one metric name per line; at least one", Type: "lines", Required: true}}, fields[1:]...)...)
	}
	return fields
}

func nscaNumberList(v any) string {
	list, _ := v.([]any)
	parts := make([]string, 0, len(list))
	for _, x := range list {
		parts = append(parts, valueText(x))
	}
	return strings.Join(parts, ", ")
}

func (nscaPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		return nscaCheckFields("", map[string]any{}), nil
	}
	check, err := nscaCheck(cfg, id)
	if err != nil {
		return nil, err
	}
	return nscaCheckFields(id, check), nil
}

var (
	nscaServiceName = regexp.MustCompile(`^[^\s;]+$`)
	nscaDuration    = regexp.MustCompile(`^\s*[+-]?\d*[.,]?\d+\s*([^\d\s]*)\s*$`)
	nscaUnits       = map[string]bool{"": true, "s": true, "second": true, "seconds": true, "ms": true, "millisecond": true, "milliseconds": true,
		"us": true, "μs": true, "microsecond": true, "microseconds": true, "ns": true, "nanosecond": true, "nanoseconds": true,
		"min": true, "minute": true, "minutes": true, "h": true, "hour": true, "hours": true, "d": true, "day": true, "days": true}
)

// nscaCheckDuration accepts what metricq's Timedelta.from_string parses.
func nscaCheckDuration(label, text string) error {
	if text == "" {
		return nil
	}
	m := nscaDuration.FindStringSubmatch(text)
	if m == nil || !nscaUnits[m[1]] {
		return fmt.Errorf("%s: %q is not a duration (%s)", label, text, nscaDurationHelp)
	}
	return nil
}

// nscaLines splits a list of metric names or patterns entered one per line
// (commas and spaces separate as well), without duplicates.
func nscaLines(text string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r' }) {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

func (nscaPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	name := strings.TrimSpace(values.Get("name"))
	if !nscaServiceName.MatchString(name) {
		return "", false, fmt.Errorf("service name %q must not be empty or contain spaces or semicolons", name)
	}
	checks := nscaChecks(cfg)
	if checks == nil {
		checks = map[string]any{}
		cfg["checks"] = checks
	}
	if name != id && checks[name] != nil {
		return "", false, fmt.Errorf("a check %s exists already", name)
	}
	check := map[string]any{}
	if id != "" {
		var err error
		if check, err = nscaCheck(cfg, id); err != nil {
			return "", false, err
		}
	} else {
		metrics := nscaLines(values.Get("metrics"))
		if len(metrics) == 0 {
			return "", false, fmt.Errorf("a check needs at least one metric")
		}
		check["metrics"] = stringsToAny(metrics)
	}
	plain := []fieldSpec{}
	for _, f := range nscaCheckFields(name, check) {
		switch f.Key {
		case "timeout", "resend_interval", "transition_debounce_window":
			if err := nscaCheckDuration(f.Label, strings.TrimSpace(values.Get(f.Key))); err != nil {
				return "", false, err
			}
			plain = append(plain, f)
		case "warning_below", "warning_above", "critical_below", "critical_above", "plugins":
			plain = append(plain, f)
		}
	}
	if err := applyFields(check, plain, values); err != nil {
		return "", false, err
	}
	if err := nscaCheckRanges(check); err != nil {
		return "", false, err
	}
	ignore := []any{}
	for _, text := range nscaLines(values.Get("ignore")) {
		if _, err := strconv.ParseFloat(text, 64); err != nil {
			return "", false, fmt.Errorf("ignored values: %q is not a number", text)
		}
		ignore = append(ignore, jsonNumber(text))
	}
	if len(ignore) > 0 {
		check["ignore"] = ignore
	} else {
		delete(check, "ignore")
	}
	if err := nscaSavePostprocessing(check, values); err != nil {
		return "", false, err
	}
	if id != "" && name != id {
		delete(checks, id)
	}
	checks[name] = check
	return name, true, nil
}

func jsonNumber(text string) any {
	f := fieldSpec{Key: "n", Label: "n", Type: "number"}
	v, _, _ := parseField(f, url.Values{"n": {text}})
	return v
}

func stringsToAny(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

// nscaCheckRanges enforces the order the sink requires of the ranges that
// are set: critical_below ≤ warning_below < warning_above ≤ critical_above.
func nscaCheckRanges(check map[string]any) error {
	type bound struct {
		key   string
		value float64
	}
	set := []bound{}
	for _, key := range []string{"critical_below", "warning_below", "warning_above", "critical_above"} {
		if text := valueText(check[key]); text != "" {
			v, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return fmt.Errorf("%s is not a number", key)
			}
			set = append(set, bound{key, v})
		}
	}
	for i := 1; i < len(set); i++ {
		a, b := set[i-1], set[i]
		strict := a.key == "warning_below" && b.key == "warning_above"
		if a.value > b.value || strict && a.value == b.value {
			return fmt.Errorf("%s (%v) must be %s %s (%v)", strings.ReplaceAll(a.key, "_", " "), a.value, map[bool]string{true: "below", false: "at most"}[strict], strings.ReplaceAll(b.key, "_", " "), b.value)
		}
	}
	return nil
}

func nscaSavePostprocessing(check map[string]any, values url.Values) error {
	kind := strings.TrimSpace(values.Get("postprocessing"))
	if !containsString(postprocessingTypes, kind) {
		return fmt.Errorf("unknown transition postprocessing %q", kind)
	}
	if kind == "" {
		delete(check, "transition_postprocessing")
		return nil
	}
	post := map[string]any{"type": kind}
	switch kind {
	case "ignore_short_transitions":
		d := strings.TrimSpace(values.Get("minimum_duration"))
		if d == "" {
			return fmt.Errorf("ignore_short_transitions needs a minimum duration")
		}
		if err := nscaCheckDuration("Minimum duration", d); err != nil {
			return err
		}
		post["minimum_duration"] = d
	case "soft_fail":
		n, err := strconv.Atoi(strings.TrimSpace(values.Get("max_fail_count")))
		if err != nil || n < 1 {
			return fmt.Errorf("soft_fail needs a max fail count of at least 1")
		}
		post["max_fail_count"] = jsonNumber(strconv.Itoa(n))
	}
	check["transition_postprocessing"] = post
	return nil
}

func (nscaPlugin) DeleteItem(cfg map[string]any, id string) error {
	if _, err := nscaCheck(cfg, id); err != nil {
		return err
	}
	delete(nscaChecks(cfg), id)
	return nil
}

// nscaIgnored returns the override pattern that silences a metric, if any.
func nscaIgnored(cfg map[string]any, metric string) string {
	list, _ := mapAt(cfg, "overrides")["ignored_metrics"].([]any)
	for _, raw := range list {
		pattern := fmt.Sprint(raw)
		if pattern == metric || strings.HasSuffix(pattern, "*") && strings.HasPrefix(metric, strings.TrimSuffix(pattern, "*")) {
			return pattern
		}
	}
	return ""
}

func (nscaPlugin) Metrics(_ context.Context, _ pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	check, err := nscaCheck(cfg, id)
	if err != nil {
		return pluginMetricList{}, err
	}
	list := pluginMetricList{Static: true, Verb: "monitored",
		Add: "Add metrics: one name per line. Unticked metrics are removed from the check."}
	ignored := false
	for _, name := range nscaMetrics(check) {
		m := pluginMetric{ID: name, Name: name, Active: true, Values: map[string]string{}}
		if p := nscaIgnored(cfg, name); p != "" {
			m.Values["override"] = "ignored by " + p
			ignored = true
		}
		list.Metrics = append(list.Metrics, m)
	}
	if ignored {
		list.Columns = []pluginColumn{{Key: "override", Label: "Override"}}
	}
	return list, nil
}

// SaveMetrics keeps the ticked metrics in their order and appends the ones
// entered in the add field.
func (nscaPlugin) SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error {
	check, err := nscaCheck(cfg, id)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, m := range active {
		keep[m] = true
	}
	metrics, seen := []string{}, map[string]bool{}
	for _, m := range nscaMetrics(check) {
		if keep[m] && !seen[m] {
			metrics, seen[m] = append(metrics, m), true
		}
	}
	for _, m := range nscaLines(values.Get("add_metrics")) {
		if !seen[m] {
			metrics, seen[m] = append(metrics, m), true
		}
	}
	if len(metrics) == 0 {
		return fmt.Errorf("a check needs at least one metric; remove the check instead")
	}
	check["metrics"] = stringsToAny(metrics)
	return nil
}

func nscaGlobalFields(cfg map[string]any) []fieldSpec {
	nsca, checkmk := mapAt(cfg, "nsca"), mapAt(cfg, "checkmk")
	ignored, _ := mapAt(cfg, "overrides")["ignored_metrics"].([]any)
	lines := []string{}
	for _, p := range ignored {
		lines = append(lines, fmt.Sprint(p))
	}
	return []fieldSpec{
		{Key: "reporting_host", Label: "Reporting host", Help: "host name of the checks in Centreon/Nagios; empty: the sink's hostname", Type: "text", Value: valueText(cfg["reporting_host"])},
		{Key: "resend_interval", Label: "Resend interval", Help: "default of all checks (sink default 3min); " + nscaDurationHelp, Type: "text", Value: valueText(cfg["resend_interval"])},
		{Key: "nsca_host", Label: "NSCA host", Help: "send_nsca -H; empty: as given to the sink on its command line", Type: "text", Value: valueText(nsca["host"])},
		{Key: "nsca_port", Label: "NSCA port", Help: "send_nsca -p", Type: "number", Value: valueText(nsca["port"])},
		{Key: "nsca_executable", Label: "send_nsca executable", Type: "text", Value: valueText(nsca["executable"])},
		{Key: "nsca_config_file", Label: "send_nsca configuration file", Help: "send_nsca -c", Type: "text", Value: valueText(nsca["config_file"])},
		{Key: "checkmk_directory", Label: "Checkmk directory", Help: "write Checkmk local checks into this directory (sink default /var/lib/metricq-checkmk); instead of or in addition to NSCA", Type: "text", Value: valueText(checkmk["directory"])},
		{Key: "checkmk_max_age", Label: "Checkmk max age [s]", Help: "UNKNOWN after this long without a refresh (sink default 900)", Type: "number", Value: valueText(checkmk["max_age"])},
		{Key: "checkmk_enabled", Label: "Write Checkmk local checks", Type: "bool", Value: strconv.FormatBool(checkmk != nil)},
		{Key: "ignored_metrics", Label: "Ignored metrics (override)", Help: "temporarily excluded from all checks, one per line: a metric name or a prefix ending in .* (e.g. foo.bar.*)", Type: "lines", Value: strings.Join(lines, "\n")},
	}
}

func (nscaPlugin) GlobalFields(cfg map[string]any) []fieldSpec { return nscaGlobalFields(cfg) }

var nscaPattern = regexp.MustCompile(`^(\*|([^.*\s]+\.)*([^.*\s]+|\*))$`)

func (nscaPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	for _, key := range []string{"resend_interval"} {
		if err := nscaCheckDuration("Resend interval", strings.TrimSpace(values.Get(key))); err != nil {
			return err
		}
	}
	fields := nscaGlobalFields(cfg)
	byKey := map[string]fieldSpec{}
	for _, f := range fields {
		byKey[f.Key] = f
	}
	if err := applyFields(cfg, []fieldSpec{byKey["reporting_host"], byKey["resend_interval"]}, values); err != nil {
		return err
	}
	// nested sections: written only when something is set, removed when empty
	section := func(name string, keys ...string) (map[string]any, error) {
		target := mapAt(cfg, name)
		if target == nil {
			target = map[string]any{}
		}
		for _, key := range keys {
			f := byKey[name+"_"+key]
			f.Key = key
			renamed := url.Values{key: values[name+"_"+key]}
			if err := applyFields(target, []fieldSpec{f}, renamed); err != nil {
				return nil, err
			}
		}
		return target, nil
	}
	nsca, err := section("nsca", "host", "port", "executable", "config_file")
	if err != nil {
		return err
	}
	if len(nsca) > 0 {
		cfg["nsca"] = nsca
	} else {
		delete(cfg, "nsca")
	}
	checkmk, err := section("checkmk", "directory", "max_age")
	if err != nil {
		return err
	}
	if values.Get("checkmk_enabled") != "" || len(checkmk) > 0 {
		cfg["checkmk"] = checkmk
	} else {
		delete(cfg, "checkmk")
	}
	patterns := nscaLines(values.Get("ignored_metrics"))
	for _, p := range patterns {
		if !nscaPattern.MatchString(p) {
			return fmt.Errorf("ignored metrics: %q is neither a metric name nor a prefix ending in .*", p)
		}
	}
	overrides := mapAt(cfg, "overrides")
	switch {
	case len(patterns) > 0:
		if overrides == nil {
			overrides = map[string]any{}
			cfg["overrides"] = overrides
		}
		overrides["ignored_metrics"] = stringsToAny(patterns)
	case overrides != nil:
		delete(overrides, "ignored_metrics")
		if len(overrides) == 0 {
			delete(cfg, "overrides")
		}
	}
	return nil
}

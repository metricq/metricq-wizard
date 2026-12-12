package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// httpPlugin edits metricq-source-http configurations: hosts with a name
// prefix and credentials, and per metric (key = name suffix) the path and
// how to read the value from the answer (plugin_http_readers.go). An item is
// one host and path; the openbmc metrics of a host, one path per sensor,
// form one item.
type httpPlugin struct{}

func (httpPlugin) Name() string     { return "HTTP" }
func (httpPlugin) ItemNoun() string { return "path" }

func httpHosts(cfg map[string]any) []any {
	hosts, _ := cfg["hosts"].([]any)
	return hosts
}

func httpHostAt(doc map[string]any, index int) (map[string]any, error) {
	hosts, ok := doc["hosts"].([]any)
	if !ok || index < 0 || index >= len(hosts) {
		return nil, fmt.Errorf("HTTP host not found")
	}
	host, ok := hosts[index].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid HTTP host config")
	}
	return host, nil
}

func httpItemID(host int, path string) string { return strconv.Itoa(host) + "|" + path }

func parseHTTPItemID(cfg map[string]any, id string) (int, map[string]any, string, error) {
	index, path, ok := strings.Cut(id, "|")
	i, err := strconv.Atoi(index)
	if !ok || err != nil {
		return 0, nil, "", fmt.Errorf("invalid HTTP item %q", id)
	}
	host, err := httpHostAt(cfg, i)
	if err != nil {
		return 0, nil, "", err
	}
	return i, host, path, nil
}

// The source reads a value from a page with one of its parse plugins:
// json (a JSON path into the answer), openbmc (one sensor per path, the
// answer is {"data": {"Value", "Scale"}}) or sidecooler (key=value; pairs
// in the text of an HTML page).
const (
	httpReadJSON       = "json"
	httpReadOpenBMC    = "openbmc"
	httpReadSidecooler = "sidecooler"
)

// openbmcSensors lists all sensors of an OpenBMC with their values; the
// openbmc metrics of a host are chosen from it, so they form one item.
const openbmcSensors = "/xyz/openbmc_project/sensors/enumerate"

const openbmcSensorPrefix = "/xyz/openbmc_project/sensors/"

// httpItemPath is the item a metric belongs to: its path, for openbmc
// metrics the sensor list.
func httpItemPath(m map[string]any) string {
	if valueText(m["plugin"]) == httpReadOpenBMC {
		return openbmcSensors
	}
	return fmt.Sprint(m["path"])
}

// httpPathMetrics returns the configured metrics of an item by key.
func httpPathMetrics(host map[string]any, path string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for key, raw := range mapAt(host, "metrics") {
		if m, ok := raw.(map[string]any); ok && httpItemPath(m) == path {
			out[key] = m
		}
	}
	return out
}

// httpConfiguredReader is the parse plugin the metrics of an item use, ""
// if it has none yet.
func httpConfiguredReader(path string, configured map[string]map[string]any) string {
	if path == openbmcSensors {
		return httpReadOpenBMC
	}
	for _, m := range configured {
		if r := valueText(m["plugin"]); r != "" {
			return r
		}
	}
	return ""
}

func (httpPlugin) Items(_ context.Context, _ pluginEnv, cfg map[string]any) ([]pluginItem, error) {
	items := []pluginItem{}
	for i, raw := range httpHosts(cfg) {
		host, _ := raw.(map[string]any)
		counts := map[string]int{}
		readers := map[string]string{}
		for _, m := range mapAt(host, "metrics") {
			if metric, ok := m.(map[string]any); ok {
				counts[httpItemPath(metric)]++
				if r := valueText(metric["plugin"]); r != "" && r != httpReadJSON {
					readers[httpItemPath(metric)] = r
				}
			}
		}
		paths := make([]string, 0, len(counts))
		for p := range counts {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		if len(paths) == 0 {
			items = append(items, pluginItem{ID: httpItemID(i, ""), Name: fmt.Sprint(host["names"]), Description: fmt.Sprint(host["hosts"]) + " (no metrics yet)", Metrics: 0})
		}
		for _, p := range paths {
			description := fmt.Sprint(host["hosts"]) + p
			if r := readers[p]; r != "" {
				description += " · " + r
			}
			items = append(items, pluginItem{ID: httpItemID(i, p), Name: fmt.Sprint(host["names"]), Description: description, Metrics: counts[p]})
		}
	}
	return items, nil
}

func httpHostFields(host map[string]any) []fieldSpec {
	get := func(k string) string { return valueText(host[k]) }
	login := get("login_type")
	if login == "" {
		login = "none"
	}
	insecure := "false"
	if b, _ := host["insecure"].(bool); b {
		insecure = "true"
	}
	skipVerify := "false"
	if b, ok := host["verify_ssl"].(bool); ok && !b {
		skipVerify = "true"
	}
	return []fieldSpec{
		{Key: "hosts", Label: "Host", Help: "host name, or a host range such as node[01-10]", Type: "text", Value: hostlistText(host["hosts"]), Required: true},
		{Key: "names", Label: "Metric name prefix", Help: "the source declares <prefix>.<metric key>; a range like hosts for several hosts", Type: "text", Value: hostlistText(host["names"]), Required: true},
		{Key: "description", Label: "Description", Help: "of the host, for the metadata", Type: "text", Value: get("description")},
		{Key: "login_type", Label: "Login", Help: "redfish: session token from /redfish/v1/SessionService/Sessions; cookie: POST of user and password to the login path", Type: "select", Options: []string{"none", "basic", "cookie", "redfish"}, Value: login},
		{Key: "user", Label: "User", Type: "text", Value: get("user")},
		{Key: "password", Label: "Password", Help: "leave empty to keep the current password", Type: "password"},
		{Key: "login_path", Label: "Login path", Help: "cookie login only, e.g. /api/login", Type: "text", Value: get("login_path")},
		{Key: "insecure", Label: "Use plain HTTP instead of HTTPS", Type: "bool", Value: insecure},
		{Key: "verify_ssl", Label: "Accept any TLS certificate", Help: "for devices with self-signed certificates (BMCs)", Type: "bool", Value: skipVerify},
	}
}

// saveHTTPHost writes the host form. verify_ssl is stored inverted and only
// when false; a host list that only changed its form stays as it was; the
// fields a login type needs are checked as the source does.
func saveHTTPHost(host map[string]any, values url.Values) error {
	fields := []fieldSpec{}
	for _, f := range httpHostFields(host) {
		switch {
		case f.Key == "verify_ssl":
			continue
		case (f.Key == "hosts" || f.Key == "names") && host[f.Key] != nil && strings.TrimSpace(values.Get(f.Key)) == hostlistText(host[f.Key]):
			continue
		}
		fields = append(fields, f)
	}
	if err := applyFields(host, fields, values); err != nil {
		return err
	}
	if host["insecure"] == false {
		delete(host, "insecure")
	}
	if v := values.Get("verify_ssl"); v != "" && v != "false" {
		host["verify_ssl"] = false
	} else {
		delete(host, "verify_ssl")
	}
	login := valueText(host["login_type"])
	if login == "basic" || login == "cookie" || login == "redfish" {
		if valueText(host["user"]) == "" || host["password"] == nil {
			return fmt.Errorf("the %s login needs user and password", login)
		}
	}
	if login == "cookie" && !strings.HasPrefix(valueText(host["login_path"]), "/") {
		return fmt.Errorf("the cookie login needs a login path starting with /")
	}
	if login != "cookie" {
		delete(host, "login_path")
	}
	_, err := checkHostsAndNames(host["hosts"], host["names"])
	return err
}

// httpBase is the URL of the first host of a host entry, as the source
// builds it, and the login it uses.
func httpBase(host map[string]any) (string, httpLogin, error) {
	hosts, err := hostlistValue(host["hosts"])
	if err != nil || len(hosts) == 0 {
		return "", httpLogin{}, fmt.Errorf("the host entry has no hosts")
	}
	scheme := "https"
	if insecure, _ := host["insecure"].(bool); insecure {
		scheme = "http"
	}
	login := httpLogin{Type: valueText(host["login_type"]), User: valueText(host["user"]), Password: valueText(host["password"]), LoginPath: valueText(host["login_path"])}
	if verify, ok := host["verify_ssl"].(bool); ok && !verify {
		login.SkipVerify = true
	}
	return scheme + "://" + hosts[0], login, nil
}

func (httpPlugin) ItemFields(cfg map[string]any, id string) ([]fieldSpec, error) {
	if id == "" {
		options := []string{"new"}
		for i, raw := range httpHosts(cfg) {
			host, _ := raw.(map[string]any)
			options = append(options, fmt.Sprintf("%d: %v (%v)", i, host["hosts"], host["names"]))
		}
		fields := []fieldSpec{
			{Key: "host_choice", Label: "Host", Type: "select", Options: options, Value: "new"},
			{Key: "path", Label: "Path", Help: "URL path that answers with a JSON object (e.g. /redfish/v1/Chassis/1/Power) or an HTML page of key=value; pairs (sidecooler); " + openbmcSensors + " for the sensors of an OpenBMC", Type: "text", Required: true, Placeholder: "/api/…"},
		}
		newHost := httpHostFields(map[string]any{})
		for i := range newHost {
			newHost[i].Required = false
			newHost[i].Help = "for a new host: " + newHost[i].Help
		}
		return append(fields, newHost...), nil
	}
	_, host, path, err := parseHTTPItemID(cfg, id)
	if err != nil {
		return nil, err
	}
	paths := map[string]bool{}
	for _, raw := range mapAt(host, "metrics") {
		if m, ok := raw.(map[string]any); ok {
			paths[httpItemPath(m)] = true
		}
	}
	fields := []fieldSpec{{Key: "path", Label: "Path", Type: "label", Value: path}}
	if len(paths) > 1 {
		fields = append(fields, fieldSpec{Type: "note", Value: fmt.Sprintf("Host, prefix and login are shared by all %d paths of %v.", len(paths), host["hosts"])})
	}
	return append(fields, httpHostFields(host)...), nil
}

func (p httpPlugin) SaveItem(cfg map[string]any, id string, values url.Values) (string, bool, error) {
	if id == "" {
		path := strings.TrimSpace(values.Get("path"))
		if path == "" || !strings.HasPrefix(path, "/") {
			return "", false, fmt.Errorf("the path must start with /")
		}
		choice := values.Get("host_choice")
		if choice != "new" && choice != "" {
			index, _, _ := strings.Cut(choice, ":")
			i, err := strconv.Atoi(index)
			if _, err2 := httpHostAt(cfg, i); err != nil || err2 != nil {
				return "", false, fmt.Errorf("unknown host")
			}
			// a path exists once metrics of it are selected
			return httpItemID(i, path), false, nil
		}
		host := map[string]any{"metrics": map[string]any{}}
		if err := saveHTTPHost(host, values); err != nil {
			return "", false, err
		}
		cfg["hosts"] = append(httpHosts(cfg), host)
		return httpItemID(len(httpHosts(cfg))-1, path), true, nil
	}
	_, host, _, err := parseHTTPItemID(cfg, id)
	if err != nil {
		return "", false, err
	}
	if err := saveHTTPHost(host, values); err != nil {
		return "", false, err
	}
	return id, true, nil
}

// DeleteItem removes the metrics of a path; a host without metrics is removed.
func (httpPlugin) DeleteItem(cfg map[string]any, id string) error {
	index, host, path, err := parseHTTPItemID(cfg, id)
	if err != nil {
		return err
	}
	metrics := mapAt(host, "metrics")
	for key := range httpPathMetrics(host, path) {
		delete(metrics, key)
	}
	if len(metrics) == 0 {
		hosts := httpHosts(cfg)
		cfg["hosts"] = append(hosts[:index:index], hosts[index+1:]...)
	}
	return nil
}

// jsonPathField matches the object keys a plain JSON path can name
// (jsonpath_rw identifiers); others, like Redfish's "Members@odata.count",
// are left out.
var jsonPathField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// flattenJSON lists the numeric leaves of a JSON value as JSON paths without
// "$.": dotted keys and list indices, e.g. PowerControl[0].PowerConsumedWatts
// (Redfish answers are mostly lists).
func flattenJSON(prefix string, v any, out map[string]any) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if !jsonPathField.MatchString(k) {
				continue
			}
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			flattenJSON(key, child, out)
		}
	case []any:
		if prefix == "" {
			return
		}
		for i, child := range x {
			flattenJSON(fmt.Sprintf("%s[%d]", prefix, i), child, out)
		}
	default:
		if _, ok := numberValue(x); ok && prefix != "" {
			out[prefix] = x
		}
	}
}

// httpFirstName is the metric name prefix of the first host of an entry.
func httpFirstName(host map[string]any) string {
	if names, err := hostlistValue(host["names"]); err == nil && len(names) > 0 {
		return names[0]
	}
	return valueText(host["names"])
}

func (httpPlugin) Metrics(ctx context.Context, env pluginEnv, cfg map[string]any, id string) (pluginMetricList, error) {
	_, host, path, err := parseHTTPItemID(cfg, id)
	if err != nil {
		return pluginMetricList{}, err
	}
	prefix := httpFirstName(host)
	configured := httpPathMetrics(host, path) // key -> metric config of this item
	reader := httpConfiguredReader(path, configured)
	var body []byte
	var fetchErr error
	if path != "" {
		base, login, err := httpBase(host)
		if err == nil {
			body, err = env.fetchHTTP(ctx, base, path, login)
		}
		fetchErr = err
	}
	if reader == "" && fetchErr == nil {
		reader = httpDetectReader(body)
	}
	if reader == "" {
		reader = httpReadJSON
	}
	list := pluginMetricList{Columns: httpColumns(reader)}
	offered := map[string]map[string]string{} // metric id -> column values
	if path != "" && fetchErr == nil {
		offered, fetchErr = httpOffers(reader, body)
	}
	switch {
	case fetchErr != nil:
		list.Note = "The endpoint could not be read (" + fetchErr.Error() + "); only configured metrics are shown."
	case path != "":
		if hosts, _ := hostlistValue(host["hosts"]); len(hosts) > 1 {
			list.Note = fmt.Sprintf("Values and names are those of the first of %d hosts.", len(hosts))
		}
	}
	// configured metrics are matched by what they read (JSON path, sensor
	// path, key); the values of selected metrics are their configuration
	byID := map[string]string{}
	for key, m := range configured {
		byID[httpConfiguredID(reader, m)] = key
	}
	for id, values := range offered {
		key, active := byID[id]
		if !active {
			key = httpNewKey(reader, id)
		} else {
			values = httpConfiguredValues(reader, configured[key], values["value"])
		}
		list.Metrics = append(list.Metrics, pluginMetric{ID: id, Name: prefix + "." + key, Active: active, Values: values})
	}
	for id, key := range byID {
		if _, ok := offered[id]; !ok {
			list.Metrics = append(list.Metrics, pluginMetric{ID: id, Name: prefix + "." + key, Active: true, Missing: len(offered) > 0,
				Values: httpConfiguredValues(reader, configured[key], "")})
		}
	}
	sort.Slice(list.Metrics, func(i, j int) bool { return list.Metrics[i].ID < list.Metrics[j].ID })
	return list, nil
}

// SaveMetrics keeps the configuration of metrics that stay selected (unit,
// description, interval, plugin parameters) and adds new ones with the
// item's parse plugin; the metric key is derived from what it reads (JSON
// path with list indices as name parts, sensor path, sidecooler key).
func (httpPlugin) SaveMetrics(cfg map[string]any, id string, active []string, values url.Values) error {
	_, host, path, err := parseHTTPItemID(cfg, id)
	if err != nil {
		return err
	}
	if path == "" {
		return fmt.Errorf("choose a path first")
	}
	metrics := mapAt(host, "metrics")
	if metrics == nil {
		metrics = map[string]any{}
		host["metrics"] = metrics
	}
	configured := httpPathMetrics(host, path)
	reader := httpConfiguredReader(path, configured)
	if reader == "" {
		// a new path: only the sidecooler table has a data type column
		reader = httpReadJSON
		for k := range values {
			if strings.HasPrefix(k, "data_type.") {
				reader = httpReadSidecooler
				break
			}
		}
	}
	existing := map[string]string{} // metric id -> key
	for key, m := range configured {
		existing[httpConfiguredID(reader, m)] = key
	}
	keep := map[string]bool{}
	for _, id := range active {
		if id == "" || strings.ContainsAny(id, "\r\n") || reader == httpReadOpenBMC && !strings.HasPrefix(id, openbmcSensorPrefix) {
			return fmt.Errorf("invalid metric %q", id)
		}
		key, ok := existing[id]
		if !ok {
			key = httpNewKey(reader, id)
			if err := checkMetricSuffix(key); err != nil {
				return err
			}
			if other, taken := metrics[key].(map[string]any); taken {
				return fmt.Errorf("metric %s.%s is already read from %v %v", host["names"], key, other["path"], valueText(other["plugin_params"]))
			}
			metrics[key] = httpNewEntry(reader, path, id)
		}
		keep[key] = true
		m := metrics[key].(map[string]any)
		for _, column := range []string{"unit", "description"} {
			if v, ok := values[column+"."+id]; ok {
				if text := strings.TrimSpace(v[0]); text != "" {
					m[column] = text
				} else {
					delete(m, column)
				}
			}
		}
		if v, ok := values["data_type."+id]; ok && reader == httpReadSidecooler {
			if !slices.Contains(sidecoolerDataTypes, v[0]) {
				return fmt.Errorf("unknown data type %q", v[0])
			}
			params := mapAt(m, "plugin_params")
			if params == nil {
				params = map[string]any{}
				m["plugin_params"] = params
			}
			params["data_type"] = v[0]
		}
	}
	for _, key := range existing {
		if !keep[key] {
			delete(metrics, key)
		}
	}
	return nil
}

func (httpPlugin) GlobalFields(cfg map[string]any) []fieldSpec {
	return []fieldSpec{
		{Key: "interval", Label: "Default interval [s]", Help: "request interval of metrics without their own", Type: "number", Value: valueText(cfg["interval"])},
		{Key: "http_timeout", Label: "HTTP timeout [s]", Help: "should be shorter than the interval", Type: "number", Value: valueText(cfg["http_timeout"])},
	}
}

func (p httpPlugin) SaveGlobal(cfg map[string]any, values url.Values) error {
	return applyFields(cfg, p.GlobalFields(cfg), values)
}

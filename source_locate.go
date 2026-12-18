package main

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Sources derive metric names from their configuration in source-specific
// ways (prefix + keys, templates, sanitised object names). Instead of one
// reverse mapping per source type, the wizard ranks configuration entries by
// how many name tokens their keys and string values share with the metric.
// The result is a hint to the entry to look at, not a proof.

var tokenSplit = regexp.MustCompile(`[^a-z0-9]+`)

func nameTokens(s string) []string {
	out := []string{}
	for _, t := range tokenSplit.Split(strings.ToLower(s), -1) {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

type configHit struct {
	Group, Key string // top-level key and the item (list index or map key) in it
	Path       []string
	Matched    []string
	Score      int
	URL        string
}

// locateInConfig finds the entries of a source configuration whose keys and
// string values share tokens with the metric name.
func locateInConfig(token string, config map[string]any, metric string) []configHit {
	return locateMetricInConfig(token, config, metric, nil)
}

// locateMetricInConfig is locateInConfig with the metric's metadata, which
// lets sources that declare where a metric comes from be matched exactly.
func locateMetricInConfig(token string, config map[string]any, metric string, metadata map[string]any) []configHit {
	// Some sources build names from parts that share no tokens with the
	// entry (SNMP collections, expanded host lists, BACnet names rewritten
	// by substitutions); they are matched exactly.
	switch pluginFor(token, config).(type) {
	case bacnetPlugin:
		if hits := locateBACnetObject(token, config, metadata); len(hits) > 0 {
			return hits
		}
	case snmpPlugin:
		if hits := locateSNMPHost(token, config, metric); len(hits) > 0 {
			return hits
		}
	case ipmiPlugin:
		if hits := locateIPMIGroup(token, config, metric); len(hits) > 0 {
			return hits
		}
	}
	want := map[string]bool{}
	for _, t := range nameTokens(metric) {
		want[t] = true
	}
	bestByItem := map[string]*configHit{}
	var walk func(path []string, value any, matched map[string]bool)
	walk = func(path []string, value any, matched map[string]bool) {
		own := func(text string) map[string]bool {
			next := map[string]bool{}
			for k := range matched {
				next[k] = true
			}
			for _, t := range nameTokens(text) {
				if want[t] {
					next[t] = true
				}
			}
			return next
		}
		record := func(m map[string]bool) {
			if len(path) < 2 {
				return
			}
			id := path[0] + "\x00" + path[1]
			score := len(m)
			if current := bestByItem[id]; current == nil || score > current.Score || (score == current.Score && len(path) < len(current.Path)) {
				tokens := make([]string, 0, len(m))
				for t := range m {
					tokens = append(tokens, t)
				}
				sort.Strings(tokens)
				bestByItem[id] = &configHit{Group: path[0], Key: path[1], Path: append([]string{}, path...), Matched: tokens, Score: score}
			}
		}
		switch v := value.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(append(path, k), v[k], own(k))
			}
		case []any:
			for i, item := range v {
				walk(append(path, strconv.Itoa(i)), item, matched)
			}
		case string:
			record(own(v))
		default:
			record(matched)
		}
	}
	for key, value := range config {
		if key == "type" || strings.HasPrefix(key, "_") {
			continue
		}
		walk([]string{key}, value, map[string]bool{})
	}
	minimum := 2
	if len(want) < minimum {
		minimum = len(want)
	}
	hits := []configHit{}
	for _, hit := range bestByItem {
		if hit.Score >= minimum && minimum > 0 {
			hits = append(hits, *hit)
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return strings.Join(hits[i].Path, "/") < strings.Join(hits[j].Path, "/")
	})
	if len(hits) > 8 {
		hits = hits[:8]
	}
	for i := range hits {
		hits[i].URL = configItemURL(token, config, hits[i])
	}
	return hits
}

// locateSNMPHost finds the hosts that declare metric:
// <default_prefix>.<infix>.<suffix of an object in the host's collections>.
func locateSNMPHost(token string, config map[string]any, metric string) []configHit {
	hits := []configHit{}
	hosts := mapAt(config, "hosts")
	for _, address := range sortedKeys(hosts) {
		host, _ := hosts[address].(map[string]any)
		suffix, ok := strings.CutPrefix(metric, valueText(config["default_prefix"])+"."+valueText(host["infix"])+".")
		if !ok {
			continue
		}
		for _, c := range snmpCollections(config, host) {
			for oid, raw := range mapAt(mapAt(config, "snmp_object_collections"), c) {
				if object, _ := raw.(map[string]any); valueText(object["suffix"]) == suffix {
					hit := configHit{Group: "hosts", Key: address, Path: []string{"hosts", address, c, oid}, Matched: nameTokens(metric), Score: len(nameTokens(metric))}
					hit.URL = sourceItemURL(token, address)
					hits = append(hits, hit)
				}
			}
		}
	}
	return hits
}

// locateIPMIGroup finds the host group that declares metric as
// <one of its expanded names>.<sensor key>.
// locateBACnetObject finds the device and object group of a BACnet metric
// from the metadata the source declares with it (device, objectType,
// objectInstance): its name passes through the mapping and substitutions
// and may share nothing with the configuration.
func locateBACnetObject(token string, config map[string]any, metadata map[string]any) []configHit {
	ip, objectType := valueText(metadata["device"]), valueText(metadata["objectType"])
	instance, err := strconv.ParseInt(valueText(metadata["objectInstance"]), 10, 64)
	device, ok := mapAt(config, "devices")[ip].(map[string]any)
	if ip == "" || !ok {
		return nil
	}
	hit := configHit{Group: "devices", Key: ip, Path: []string{"devices", ip}, Matched: []string{"device " + ip}, Score: 1, URL: sourceItemURL(token, ip)}
	if err == nil && objectType != "" {
		groups, _ := device["objectGroups"].([]any)
		for i, raw := range groups {
			group, _ := raw.(map[string]any)
			if valueText(group["objectType"]) != objectType {
				continue
			}
			for _, n := range unpackRange(valueText(group["objectInstance"])) {
				if int64(n) == instance {
					hit.Path = []string{"devices", ip, "objectGroups", strconv.Itoa(i)}
					hit.Matched = append(hit.Matched, fmt.Sprintf("%s %d", objectType, instance))
					hit.Score = 2
				}
			}
		}
	}
	return []configHit{hit}
}

func locateIPMIGroup(token string, config map[string]any, metric string) []configHit {
	hits := []configHit{}
	for i, raw := range ipmiGroups(config) {
		group, _ := raw.(map[string]any)
		names, err := hostlistValue(group["names"])
		if err != nil {
			continue
		}
		for _, name := range names {
			key, ok := strings.CutPrefix(metric, name+".")
			if _, configured := mapAt(group, "sensors")[key]; ok && configured {
				id := strconv.Itoa(i)
				hits = append(hits, configHit{Group: "ipmi_hosts", Key: id, Path: []string{"ipmi_hosts", id, "sensors", key}, Matched: nameTokens(metric), Score: len(nameTokens(metric)), URL: sourceItemURL(token, id)})
				break
			}
		}
	}
	return hits
}

// configItemURL links to the item editor for list and keyed groups, and to
// the source page otherwise.
func configItemURL(token string, config map[string]any, hit configHit) string {
	switch pluginFor(token, config).(type) {
	case bacnetPlugin:
		if hit.Group == "devices" {
			return sourceItemURL(token, hit.Key)
		}
	case lmgdPlugin:
		if hit.Group == "channels" {
			return sourceItemURL(token, hit.Key)
		}
	case snmpPlugin, modbusPlugin:
		// SNMP hosts are keyed by address, Modbus hosts by list index
		if hit.Group == "hosts" {
			return sourceItemURL(token, hit.Key)
		}

	case httpPlugin:
		// path: hosts › <index> › metrics › <key> › …
		if hit.Group == "hosts" && len(hit.Path) >= 4 && hit.Path[2] == "metrics" {
			if i, err := strconv.Atoi(hit.Key); err == nil {
				if host, err := httpHostAt(config, i); err == nil {
					if m, ok := mapAt(host, "metrics")[hit.Path[3]].(map[string]any); ok {
						return sourceItemURL(token, httpItemID(i, httpItemPath(m)))
					}
				}
			}
		}
	case genericPlugin:
		switch group := config[hit.Group].(type) {
		case []any:
			return sourceItemURL(token, hit.Group+"/"+hit.Key)
		case map[string]any:
			if structuredConfigMap(hit.Group, group) {
				return sourceItemURL(token, hit.Group+"/"+hit.Key)
			}
		}
	}
	return sourceItemURL(token, "")
}

type sourceLocation struct {
	Name, Source string
	Exact        string // link to the entry of a combined metric
	// Entry is the configuration of a combined metric (Exact), or of the
	// best match among Hits.
	Entry any
	// EntryPath is where Entry is in the configuration, for a hit.
	EntryPath []string
	Hits      []configHit
	Error     string
}

// configItem returns the item key of the top-level group in config (a list
// index or a map key), or nil.
func configItem(config map[string]any, group, key string) any {
	switch v := config[group].(type) {
	case []any:
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(v) {
			return v[i]
		}
	case map[string]any:
		return v[key]
	}
	return nil
}

// metricSourceConfig renders where in its source's configuration a metric
// probably comes from. ?client= names the producing client (from the trace,
// also for a metric without metadata); otherwise the metadata's source.
func (u *ui) metricSourceConfig(w http.ResponseWriter, r *http.Request, name string) {
	page := sourceLocation{Name: name, Source: r.URL.Query().Get("client")}
	metadata, _ := u.service.metric(r.Context(), name)
	if page.Source == "" {
		page.Source, _ = metricSource(metadata)
	}
	if page.Source == "" {
		page.Error = "The metric's metadata names no source."
	} else if config, err := u.service.couch.get(r.Context(), "config", page.Source); err != nil {
		page.Error = fmt.Sprintf("%s has no configuration document (%v).", page.Source, err)
	} else if metrics, ok := config["metrics"].(map[string]any); ok && strings.HasPrefix(page.Source, "transformer-") && metrics[name] != nil {
		page.Exact = "/workshop/combinators/" + url.PathEscape(page.Source) + "/" + url.PathEscape(name)
		page.Entry = metrics[name]
	} else {
		config = stripCouch(config)
		page.Hits = locateMetricInConfig(page.Source, config, name, metadata)
		if len(page.Hits) > 0 {
			best := page.Hits[0]
			page.Entry = configItem(config, best.Group, best.Key)
			page.EntryPath = []string{best.Group, best.Key}
		} else {
			// no entry for the metric (e.g. sysinfo: only a prefix and a
			// rate): the settings that produce it are the whole document
			page.Entry = config
		}
	}
	var body strings.Builder
	if err := u.templates.ExecuteTemplate(&body, "metric_source_config", page); err != nil {
		apiError(w, 500, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(body.String()))
}

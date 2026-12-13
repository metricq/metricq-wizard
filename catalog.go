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
	"sync"
	"time"
)

// taxonomyFields are the metadata fields the manager can filter and suggest
// (Manager.SUGGESTABLE_FIELDS), in the order More filters shows them: the
// data-centre fields by topic (location, power, asset, organisation), then
// source, which belongs to the MetricQ group (metricqFacet).
var taxonomyFields = []string{
	"site", "room", "rack", "position", "location_code",
	"feed", "circuit", "phase",
	"asset_type", "asset_id", "metric_type", "scope",
	"cluster", "system", "service", "team", "criticality",
	"source",
}

// metricqFacet reports whether a catalog filter is about the metric in
// MetricQ (who produces and stores it, its problems) rather than about what
// is measured in the data centre.
func metricqFacet(field string) bool {
	return field == "f.source" || field == "database" || field == "issue"
}

// searchableFields are the metadata fields metrics.search matches text in
// (Manager.SEARCHABLE_FIELDS).
var searchableFields = []string{"description", "display_name", "location_code", "asset_id"}

const (
	catalogPageSize   = 100
	catalogNameLimit  = 5000
	catalogFacetLimit = 100
	// catalogSelectLimit caps "select all results".
	catalogSelectLimit = 20000

	// values of the history filter (URL parameter history=)
	catalogHistoryAll       = "all"
	catalogHistoryStored    = "stored"
	catalogHistoryLive      = "live"
	catalogHistoryUndecided = "undecided"
	catalogModeName         = "name"
	catalogModeText         = "text"
	catalogIssueAny         = "any"
)

// The manager's lifecycle states, from the historic metadata field.
const (
	lifecycleHistoric  = "historic"
	lifecycleLive      = "live"
	lifecycleUndecided = "undecided"
)

// catalogHistories maps the history filter to the manager's lifecycle states.
var catalogHistories = map[string][]string{
	catalogHistoryAll:       {lifecycleHistoric, lifecycleLive, lifecycleUndecided},
	catalogHistoryStored:    {lifecycleHistoric},
	catalogHistoryLive:      {lifecycleLive},
	catalogHistoryUndecided: {lifecycleUndecided},
}

type selectOption struct{ Value, Label string }

// historyOptions are the values of the history filter (tabs above the
// catalog, filter on the metadata page), named as on the metric badges.
var historyOptions = []selectOption{
	{catalogHistoryAll, "All"},
	{catalogHistoryUndecided, "Undecided"},
	{catalogHistoryStored, "Stored"},
	{catalogHistoryLive, "Live only"},
}

type catalogQuery struct {
	Query, Mode string
	// History is one of the catalogHistory* values.
	History string
	// Archived and Hidden are "", "yes" or "no".
	Archived, Hidden string
	// Database is a db-* token, Issue an issue type or "any".
	Database, Issue string
	Filter          map[string]string
	Offset          int
}

func flagValue(v string) string {
	if v == "yes" || v == "no" {
		return v
	}
	return ""
}

func parseCatalogQuery(values url.Values) catalogQuery {
	q := catalogQuery{
		Query:    strings.TrimSpace(values.Get("q")),
		Mode:     values.Get("mode"),
		History:  values.Get("history"),
		Archived: flagValue(values.Get("archived")),
		Hidden:   flagValue(values.Get("hidden")),
		Database: strings.TrimSpace(values.Get("database")),
		Issue:    strings.TrimSpace(values.Get("issue")),
		Filter:   map[string]string{},
	}
	if q.Mode != catalogModeText {
		q.Mode = catalogModeName
	}
	if _, ok := catalogHistories[q.History]; !ok {
		q.History = catalogHistoryAll
	}
	if !strings.HasPrefix(q.Database, "db-") {
		q.Database = ""
	}
	for _, field := range taxonomyFields {
		if value := values.Get("f." + field); value != "" {
			q.Filter[field] = value
		}
	}
	q.Offset, _ = strconv.Atoi(values.Get("offset"))
	if q.Offset < 0 {
		q.Offset = 0
	}
	return q
}

// values encodes the query as URL parameters; offset 0 is omitted.
func (q catalogQuery) values(offset int) url.Values {
	values := url.Values{}
	set := func(key, value, unless string) {
		if value != unless {
			values.Set(key, value)
		}
	}
	set("q", q.Query, "")
	set("mode", q.Mode, catalogModeName)
	set("history", q.History, catalogHistoryAll)
	set("archived", q.Archived, "")
	set("hidden", q.Hidden, "")
	set("database", q.Database, "")
	set("issue", q.Issue, "")
	for field, value := range q.Filter {
		values.Set("f."+field, value)
	}
	if offset > 0 {
		values.Set("offset", strconv.Itoa(offset))
	}
	return values
}

// filtered reports whether anything beyond the search text and the state
// restricts the result.
func (q catalogQuery) filtered() bool {
	return len(q.Filter) > 0 || q.Archived != "" || q.Hidden != "" || q.Database != "" || q.Issue != ""
}

// historicArg maps the history filter to the historic argument of managers
// that do not know states: true, false (live-only and undecided) or null.
func historicArg(history string) any {
	switch history {
	case catalogHistoryStored:
		return true
	case catalogHistoryLive, catalogHistoryUndecided:
		return false
	}
	return nil
}

func filterArg(filter map[string]string, without string) map[string]any {
	out := map[string]any{}
	for field, value := range filter {
		if "f."+field != without && value != missingValue {
			out[field] = value
		}
	}
	return out
}

// missingArg lists the fields filtered for "no value".
func missingArg(filter map[string]string, without string) []string {
	out := []string{}
	for field, value := range filter {
		if "f."+field != without && value == missingValue {
			out = append(out, field)
		}
	}
	sort.Strings(out)
	return out
}

func flagArg(v string) any {
	switch v {
	case "yes":
		return true
	case "no":
		return false
	}
	return nil
}

// issueNames maps every issue type, and "any", to the metrics with an issue
// of that type.
// issueLevels maps metric names to the worst severity of their open health
// issues: "error" if any is an error, "warning" if any is a warning; info
// issues are left out so that the badge stays meaningful.
func (s *service) issueLevels(ctx context.Context) map[string]string {
	docs, err := s.openIssues(ctx)
	if err != nil {
		return nil
	}
	levels := map[string]string{}
	for _, doc := range docs {
		if doc["scope_type"] != "metric" {
			continue
		}
		name := fmt.Sprint(doc["scope"])
		switch fmt.Sprint(doc["severity"]) {
		case "error":
			levels[name] = "error"
		case "warning":
			if levels[name] == "" {
				levels[name] = "warning"
			}
		}
	}
	return levels
}

func (s *service) issueNames(ctx context.Context) (map[string][]string, error) {
	docs, err := s.openIssues(ctx)
	if err != nil {
		return nil, err
	}
	sets := map[string]map[string]bool{catalogIssueAny: {}}
	for _, doc := range docs {
		if doc["scope_type"] != "metric" {
			continue
		}
		metric, kind := fmt.Sprint(doc["scope"]), fmt.Sprint(doc["type"])
		if sets[kind] == nil {
			sets[kind] = map[string]bool{}
		}
		sets[kind][metric] = true
		sets[catalogIssueAny][metric] = true
	}
	out := map[string][]string{}
	for kind, set := range sets {
		names := make([]string, 0, len(set))
		for name := range set {
			names = append(names, name)
		}
		sort.Strings(names)
		out[kind] = names
	}
	return out, nil
}

// scopeArgs are the arguments that select the catalog's metrics in
// metrics.resolve, .search and .suggest. without names a facet to leave out
// ("f.<field>", "database" or "issue"), for facet counts.
func scopeArgs(q catalogQuery, without string, issues map[string][]string) map[string]any {
	args := map[string]any{
		"filter":   filterArg(q.Filter, without),
		"states":   catalogHistories[q.History],
		"historic": historicArg(q.History),
	}
	if missing := missingArg(q.Filter, without); len(missing) > 0 {
		args["missing"] = missing
	}
	if v := flagArg(q.Archived); v != nil {
		args["archived"] = v
	}
	if v := flagArg(q.Hidden); v != nil {
		args["hidden"] = v
	}
	if q.Database != "" && without != "database" {
		args["database"] = q.Database
	}
	if q.Issue != "" && without != "issue" {
		names := issues[q.Issue]
		if names == nil {
			names = []string{}
		}
		args["names"] = names
	}
	return args
}

func withArgs(base map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

type catalogResult struct {
	Metrics []uiMetric
	Total   int
	// Exact is false when the manager did not report a total or a name search
	// hit catalogNameLimit.
	Exact bool
	// Legacy is set when the manager answered without a total: it predates
	// the catalog arguments and returned historic metrics only.
	Legacy bool
}

type facetValue struct {
	Value string
	Count int
}

// catalogFacet is a filter with its values. Field is the URL parameter.
type catalogFacet struct {
	Field, Label, Selected string
	Values                 []facetValue
}

// managerRPC calls a management RPC and decodes its answer into out. An
// {"error": …} answer becomes an error.
func (s *service) managerRPC(ctx context.Context, function string, payload map[string]any, out any) error {
	if s.agent == nil {
		return errNotConnected
	}
	body, err := s.agent.Rpc(ctx, "metricq.management", function, payload)
	if err != nil {
		return err
	}
	var failure struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &failure) == nil && failure.Error != "" {
		return fmt.Errorf("manager %s: %s", function, failure.Error)
	}
	return json.Unmarshal(body, out)
}

type managerMetricList struct {
	Metrics []struct {
		Name     string         `json:"name"`
		Metadata map[string]any `json:"metadata"`
	} `json:"metrics"`
	Total *int `json:"total"`
}

func (l managerMetricList) result(offset int) catalogResult {
	metrics := make([]uiMetric, 0, len(l.Metrics))
	for _, m := range l.Metrics {
		metrics = append(metrics, uiMetric{Name: m.Name, Metadata: m.Metadata})
	}
	if l.Total == nil {
		return catalogResult{Metrics: metrics, Total: offset + len(metrics), Legacy: true}
	}
	return catalogResult{Metrics: metrics, Total: *l.Total, Exact: true}
}

func (s *service) catalog(ctx context.Context, q catalogQuery, issues map[string][]string) (catalogResult, error) {
	result, err := s.catalogPage(ctx, q, issues, catalogPageSize)
	if result.Legacy {
		kept := result.Metrics[:0]
		for _, m := range result.Metrics {
			if matchesQuery(m.Metadata, q) {
				kept = append(kept, m)
			}
		}
		result.Metrics = kept
		result.Total = q.Offset + len(kept)
	}
	return result, err
}

// catalogPage returns limit metrics from q.Offset; limit < 0 returns all.
func (s *service) catalogPage(ctx context.Context, q catalogQuery, issues map[string][]string, limit int) (catalogResult, error) {
	var limitArg any = limit
	if limit < 0 {
		limitArg = nil
	}
	switch {
	case q.Query != "" && q.Mode == catalogModeText:
		var list managerMetricList
		err := s.managerRPC(ctx, "metrics.search", withArgs(scopeArgs(q, "", issues), map[string]any{
			"query": q.Query, "mode": "words", "fields": searchableFields,
			"limit": limitArg, "offset": q.Offset,
		}), &list)
		return list.result(q.Offset), err
	case q.Query != "":
		return s.catalogByName(ctx, q, issues, limit)
	default:
		var list managerMetricList
		err := s.managerRPC(ctx, "metrics.resolve", withArgs(scopeArgs(q, "", issues), map[string]any{
			"limit": limitArg, "offset": q.Offset,
		}), &list)
		return list.result(q.Offset), err
	}
}

// catalogByName searches metric names like get_metrics' infix: the query must
// match the beginning of a dot-separated name component. With filters, the
// filtered metrics are resolved first and matched here.
func (s *service) catalogByName(ctx context.Context, q catalogQuery, issues map[string][]string, limit int) (catalogResult, error) {
	var found map[string]map[string]any
	exact := true
	if !q.filtered() {
		var err error
		if found, err = s.metrics(ctx, q.Query, "", catalogNameLimit); err != nil {
			return catalogResult{}, err
		}
		exact = len(found) < catalogNameLimit
	} else {
		// The name matches first (bounded), then the filters on just those
		// names: resolving the filters first would transfer every metric
		// they match, e.g. all stored metrics, with metadata.
		byName, err := s.metrics(ctx, q.Query, "", catalogNameLimit)
		if err != nil {
			return catalogResult{}, err
		}
		exact = len(byName) < catalogNameLimit
		args := scopeArgs(q, "", issues)
		names := make([]string, 0, len(byName))
		allowed, restricted := args["names"].([]string)
		allowedSet := map[string]bool{}
		for _, name := range allowed {
			allowedSet[name] = true
		}
		for name := range byName {
			if !restricted || allowedSet[name] {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		found = map[string]map[string]any{}
		if len(names) > 0 {
			args["names"] = names
			var list managerMetricList
			if err := s.managerRPC(ctx, "metrics.resolve", withArgs(args, map[string]any{"limit": nil}), &list); err != nil {
				return catalogResult{}, err
			}
			for _, m := range list.Metrics {
				found[m.Name] = m.Metadata
			}
		}
	}
	metrics := make([]uiMetric, 0, len(found))
	for name, metadata := range found {
		if matchesQuery(metadata, q) {
			metrics = append(metrics, uiMetric{Name: name, Metadata: metadata})
		}
	}
	sort.Slice(metrics, func(i, j int) bool { return metrics[i].Name < metrics[j].Name })
	total := len(metrics)
	start := min(q.Offset, total)
	end := total
	if limit >= 0 {
		end = min(start+limit, total)
	}
	return catalogResult{Metrics: metrics[start:end], Total: total, Exact: exact}, nil
}

// catalogNames returns all names of the catalog result (at most
// catalogSelectLimit), for "select all results".
func (s *service) catalogNames(ctx context.Context, q catalogQuery) ([]string, error) {
	issues, err := s.issueNamesFor(ctx, q)
	if err != nil {
		return nil, err
	}
	q.Offset = 0
	result, err := s.catalogPage(ctx, q, issues, catalogSelectLimit)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, m := range result.Metrics {
		if !result.Legacy || matchesQuery(m.Metadata, q) {
			names = append(names, m.Name)
		}
	}
	return names, nil
}

// issueNamesFor reads the issues only if the query filters by them.
func (s *service) issueNamesFor(ctx context.Context, q catalogQuery) (map[string][]string, error) {
	if q.Issue == "" {
		return nil, nil
	}
	return s.issueNames(ctx)
}

func nameComponentMatch(name, query string) bool {
	for {
		if strings.HasPrefix(name, query) {
			return true
		}
		dot := strings.IndexByte(name, '.')
		if dot < 0 {
			return false
		}
		name = name[dot+1:]
	}
}

func lifecycleState(metadata map[string]any) string {
	switch metadata["historic"] {
	case true:
		return lifecycleHistoric
	case false:
		return lifecycleLive
	}
	return lifecycleUndecided
}

func matchesHistory(metadata map[string]any, history string) bool {
	for _, s := range catalogHistories[history] {
		if s == lifecycleState(metadata) {
			return true
		}
	}
	return false
}

func matchesFlag(set bool, want string) bool {
	return want == "" || (want == "yes") == set
}

// truthy follows JavaScript truthiness, like the manager's views.
func truthyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		n, err := x.Float64()
		return err != nil || n != 0
	case float64:
		return x != 0
	}
	return true
}

// matchesQuery checks the state and flags locally; used when the metrics did
// not come from a scoped manager request.
func matchesQuery(metadata map[string]any, q catalogQuery) bool {
	return matchesHistory(metadata, q.History) && matchesFlag(truthyValue(metadata["archived"]), q.Archived) && matchesFlag(truthyValue(metadata["hidden"]), q.Hidden)
}

var errLegacyManager = errors.New("manager does not report totals")

// catalogSearchNames returns the names of the metrics that match the search
// text, regardless of the filters (facets apply those themselves), at most
// catalogNameLimit; exact is false when there may be more. Without search
// text it returns nil: no restriction.
func (s *service) catalogSearchNames(ctx context.Context, q catalogQuery) (names []string, exact bool, err error) {
	if q.Query == "" {
		return nil, true, nil
	}
	if q.Mode != catalogModeText {
		found, err := s.metrics(ctx, q.Query, "", catalogNameLimit)
		if err != nil {
			return nil, false, err
		}
		names = make([]string, 0, len(found))
		for name := range found {
			names = append(names, name)
		}
		sort.Strings(names)
		return names, len(found) < catalogNameLimit, nil
	}
	unfiltered := catalogQuery{History: q.History, Archived: q.Archived, Hidden: q.Hidden}
	var list managerMetricList
	if err := s.managerRPC(ctx, "metrics.search", withArgs(scopeArgs(unfiltered, "", nil), map[string]any{
		"query": q.Query, "mode": "words", "fields": searchableFields, "limit": catalogNameLimit,
	}), &list); err != nil {
		return nil, false, err
	}
	names = make([]string, 0, len(list.Metrics))
	for _, m := range list.Metrics {
		names = append(names, m.Name)
	}
	return names, list.Total != nil && *list.Total <= len(names), nil
}

// restrictNames limits the scope arguments to names (nil: no limit), keeping
// a names restriction that is already there (issues).
func restrictNames(args map[string]any, names []string) map[string]any {
	if names == nil {
		return args
	}
	have, ok := args["names"].([]string)
	if !ok {
		args["names"] = names
		return args
	}
	allowed := map[string]bool{}
	for _, name := range have {
		allowed[name] = true
	}
	both := []string{}
	for _, name := range names {
		if allowed[name] {
			both = append(both, name)
		}
	}
	args["names"] = both
	return args
}

// facetResult are the facets of a catalog query with what their counts cover.
type facetResult struct {
	Facets []catalogFacet
	// Partial: the search text matched more than catalogNameLimit metrics
	// and the counts cover only those.
	Partial bool
	// Unscoped: the manager predates the catalog arguments and ignores the
	// names of the search results, so the counts ignore the search text.
	Unscoped bool
}

// catalogFacets returns the values of every taxonomy field with counts, and
// the database and issue facets. The counts of a facet ignore the facet's own
// selection, so other values stay selectable. names (from
// catalogSearchNames) limits the counts to the metrics matching the search
// text; nil counts all. Facets without values are left out unless selected;
// database and issue facets need a manager that reports totals.
func (s *service) catalogFacets(ctx context.Context, q catalogQuery, issues map[string][]string, databases, names []string) (facetResult, error) {
	facets := []*catalogFacet{}
	jobs := []func() error{}
	if names != nil {
		// an older manager silently ignores "names"; it also reports no total
		jobs = append(jobs, func() error {
			var list managerMetricList
			if err := s.managerRPC(ctx, "metrics.resolve", map[string]any{"names": names, "limit": 0}, &list); err != nil {
				return err
			}
			if list.Total == nil {
				return errLegacyManager
			}
			return nil
		})
	}
	scope := func(without string) map[string]any {
		return restrictNames(scopeArgs(q, without, issues), names)
	}
	for _, field := range taxonomyFields {
		facet := &catalogFacet{Field: "f." + field, Label: field, Selected: q.Filter[field]}
		facets = append(facets, facet)
		jobs = append(jobs, func() error {
			var answer struct {
				Values []facetValue `json:"values"`
			}
			err := s.managerRPC(ctx, "metrics.suggest", withArgs(scope(facet.Field), map[string]any{"field": field, "limit": catalogFacetLimit}), &answer)
			facet.Values = answer.Values
			return err
		})
	}
	countFacet := func(name, selected string, values []string, extra func(string) map[string]any) {
		facet := &catalogFacet{Field: name, Label: name, Selected: selected, Values: make([]facetValue, len(values))}
		facets = append(facets, facet)
		for i, value := range values {
			facet.Values[i].Value = value
			jobs = append(jobs, func() error {
				var list managerMetricList
				args := scope(name)
				for k, v := range extra(value) {
					args[k] = v
				}
				if issueNames, ok := args["names"].([]string); ok && name == "issue" {
					// the issue's metrics, still limited to the search results
					args["names"] = restrictNames(map[string]any{"names": issueNames}, names)["names"]
				}
				args["limit"] = 0
				err := s.managerRPC(ctx, "metrics.resolve", args, &list)
				if err != nil {
					return err
				}
				if list.Total == nil {
					return errLegacyManager
				}
				facet.Values[i].Count = *list.Total
				return nil
			})
		}
	}
	countFacet("database", q.Database, databases, func(v string) map[string]any { return map[string]any{"database": v} })
	if issues != nil {
		kinds := []string{}
		for kind := range issues {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		countFacet("issue", q.Issue, kinds, func(v string) map[string]any { return map[string]any{"names": issues[v]} })
	}

	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i, run := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = run()
		}()
	}
	wg.Wait()
	legacy := false
	for _, err := range errs {
		if errors.Is(err, errLegacyManager) {
			legacy = true
		} else if err != nil {
			return facetResult{}, err
		}
	}
	out := []catalogFacet{}
	for _, facet := range facets {
		if legacy && (facet.Field == "database" || facet.Field == "issue") {
			continue
		}
		values := []facetValue{}
		for _, v := range facet.Values {
			if v.Count > 0 || v.Value == facet.Selected {
				values = append(values, v)
			}
		}
		facet.Values = values
		if len(values) > 0 || facet.Selected != "" {
			out = append(out, *facet)
		}
	}
	return facetResult{Facets: out, Unscoped: legacy && names != nil}, nil
}

// taxonomyTags lists the taxonomy fields set in metadata as field=value.
func taxonomyTags(metadata map[string]any) []string {
	tags := []string{}
	for _, field := range taxonomyFields {
		if field == "source" {
			continue
		}
		if value, ok := metadata[field]; ok && value != nil {
			tags = append(tags, field+"="+fmt.Sprint(value))
		}
	}
	return tags
}

// facetCache keeps computed facets for a short time. Facets depend on the
// filters and the search text but not on the page, so paging reuses them
// instead of repeating one manager request per facet.
type facetCache struct {
	mu      sync.Mutex
	entries map[string]cachedFacets
}

type cachedFacets struct {
	facetResult
	expires time.Time
}

const (
	facetCacheTTL     = 15 * time.Second
	facetCacheEntries = 64
)

// facetKey identifies the filters and search text facets depend on.
func facetKey(q catalogQuery) string {
	q.Offset = 0
	if q.Query == "" {
		q.Mode = catalogModeName
	}
	return q.values(0).Encode()
}

func (c *facetCache) get(key string) (facetResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || time.Now().After(entry.expires) {
		return facetResult{}, false
	}
	return entry.facetResult, true
}

func (c *facetCache) put(key string, result facetResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= facetCacheEntries {
		c.entries = map[string]cachedFacets{}
	}
	c.entries[key] = cachedFacets{result, time.Now().Add(facetCacheTTL)}
}

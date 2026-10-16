package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ui struct {
	service   *service
	templates *template.Template
}
type uiPage struct {
	Nav                         string
	Title, WebviewURL, CodexURL string
	Body                        template.HTML
}
type uiMetric struct {
	Name     string
	Metadata map[string]any
	Database string
	Min, Max string
	Factor   int64
	Tags     []string
}
type uiClient struct {
	ID   string
	Type any
	// Configured: has a config document; Discovered: answered a discovery
	// once; Active: answered the last discovery (or was ever discovered, if
	// no discovery round is known).
	Configured, Discovered, Active           bool
	Hostname, Version, MetricQVersion        string
	StartingTime, DiscoverTime, LastSeenTime string
}
type metricsPage struct {
	Inspect string
	catalogQuery
	Metrics          []uiMetric
	Facets           []catalogFacet
	Total            int
	Exact            bool
	Error, Notice    string
	First, Last      int
	PrevURL, NextURL string
	Return           string
	// IssueLevels maps metric names to their worst open health issue
	// ("error" or "warning").
	IssueLevels map[string]string
}
type metricPage struct {
	Back                   string
	Name, Source, Database string
	WebviewURL, CodexLink  string
	Metadata               map[string]any
	Consumers              []string
	Issues                 []map[string]any
	// SourceState is "answering", "silent" or "unknown" (not a known client).
	SourceState string
	Historic    bool
}
type clientsPage struct {
	Query, Show, Kind               string
	Round                           *discoveryRound
	Answering, Silent, Unconfigured int
	Clients                         []uiClient
	Dependencies                    []dependencyEdge
	DependencyError                 string
}
type dependencyEdge struct {
	Source   string `json:"source"`
	Consumer string `json:"consumer"`
	Count    int    `json:"count"`
}

type dependencyWheelNode struct {
	name               string
	weight             int
	start, end, middle float64
	color              string
}

func renderDependencyWheel(edges []dependencyEdge) template.HTML {
	if len(edges) == 0 {
		return ""
	}
	weights := map[string]int{}
	for _, edge := range edges {
		if edge.Count > 0 {
			weights[edge.Source] += edge.Count
			weights[edge.Consumer] += edge.Count
		}
	}
	nodes := make([]dependencyWheelNode, 0, len(weights))
	for name, weight := range weights {
		nodes = append(nodes, dependencyWheelNode{name: name, weight: weight})
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].weight == nodes[j].weight {
			return nodes[i].name < nodes[j].name
		}
		return nodes[i].weight > nodes[j].weight
	})
	if len(nodes) == 0 {
		return ""
	}
	colors := []string{"#1769aa", "#13a08d", "#d77a16", "#8c5bb3", "#cf4d6f", "#497a3e", "#2d8fbd", "#9b6b35", "#5d6bc4", "#bb4b42"}
	total := 0
	for _, node := range nodes {
		total += node.weight
	}
	gap := math.Min(.035, math.Pi/float64(len(nodes)*8))
	available, angle := math.Pi*2-gap*float64(len(nodes)), -math.Pi/2
	lookup := map[string]dependencyWheelNode{}
	for i := range nodes {
		span := available * float64(nodes[i].weight) / float64(total)
		nodes[i].start, nodes[i].end = angle, angle+span
		nodes[i].middle = (nodes[i].start + nodes[i].end) / 2
		nodes[i].color = colors[i%len(colors)]
		lookup[nodes[i].name] = nodes[i]
		angle += span + gap
	}
	point := func(a, radius float64) (float64, float64) {
		return 400 + math.Cos(a)*radius, 400 + math.Sin(a)*radius
	}
	maxEdge := 1
	for _, edge := range edges {
		if edge.Count > maxEdge {
			maxEdge = edge.Count
		}
	}
	var b strings.Builder
	b.WriteString(`<svg viewBox="0 0 800 800" role="img" aria-label="Dependency wheel"><g class="wheel-edges">`)
	for _, edge := range edges {
		from, fromOK := lookup[edge.Source]
		to, toOK := lookup[edge.Consumer]
		if !fromOK || !toOK || edge.Count <= 0 {
			continue
		}
		x1, y1 := point(from.middle, 300)
		x2, y2 := point(to.middle, 300)
		width := 1 + 18*math.Sqrt(float64(edge.Count)/float64(maxEdge))
		fmt.Fprintf(&b, `<path class="wheel-edge" d="M %.2f %.2f C 400 400 400 400 %.2f %.2f" fill="none" stroke="%s" stroke-width="%.2f" stroke-opacity=".38"><title>%s → %s: %d metrics</title></path>`, x1, y1, x2, y2, from.color, width, template.HTMLEscapeString(edge.Source), template.HTMLEscapeString(edge.Consumer), edge.Count)
	}
	b.WriteString(`</g><g class="wheel-nodes">`)
	for _, node := range nodes {
		x1, y1 := point(node.start, 320)
		x2, y2 := point(node.end, 320)
		lx, ly := point(node.middle, 354)
		anchor := "end"
		if math.Cos(node.middle) >= 0 {
			anchor = "start"
		}
		large := 0
		if node.end-node.start > math.Pi {
			large = 1
		}
		fmt.Fprintf(&b, `<a href="/clients/%s"><g class="wheel-node"><path d="M %.2f %.2f A 320 320 0 %d 1 %.2f %.2f" fill="none" stroke="%s" stroke-width="24"/><text x="%.2f" y="%.2f" text-anchor="%s" dominant-baseline="middle">%s</text></g></a>`, url.PathEscape(node.name), x1, y1, large, x2, y2, node.color, lx, ly, anchor, template.HTMLEscapeString(node.name))
	}
	b.WriteString(`</g></svg>`)
	return template.HTML(b.String())
}

type metricLists struct{ Produced, Consumed []string }
type clientPage struct {
	Token                       string
	Config                      map[string]any
	Discovery                   map[string]any
	Produced, Consumed, Backups []string
	ConfigHash                  string
	Active, Missing             bool
}
type backupPage struct {
	Token, ID, Kind, ReturnURL, RestoreURL string
	Current, Backup                        map[string]any
}
type sourcesPage struct{ Sources []map[string]any }
type sourcePage struct {
	Token             string
	Config            map[string]any
	Discovery         map[string]any
	Produced, Backups []string
	Groups            []sourceConfigGroup
	MapGroups         []sourceConfigMapGroup
	HTTPItems         []httpSourceItem
}
type httpSourceItem struct {
	HostIndex          int
	Host, Prefix, Path string
}
type httpMetricChoice struct {
	Key, Name, Value string
	Active           bool
}
type httpMetricsPage struct {
	Token, Path, Host string
	HostIndex         int
	Metrics           []httpMetricChoice
}
type sourceConfigGroup struct {
	Name  string
	Items []any
}
type sourceConfigMapGroup struct {
	Name  string
	Items []sourceConfigMapItem
}
type sourceConfigMapItem struct {
	Key   string
	Value any
}
type sourceItemPage struct {
	Token, Group string
	Index        int
	Item         any
}
type sourceMapItemPage struct {
	Token, Group, Key string
	Item              any
}
type bacnetDevice struct {
	IP, Name string
	ID       any
	Config   map[string]any
}
type bacnetDevicesPage struct {
	Token   string
	Devices []bacnetDevice
}
type bacnetObject struct {
	ID, Name, Description string
	Active                bool
	Interval              int64
}
type bacnetObjectsPage struct {
	Token, IP string
	Objects   []bacnetObject
}
type sourceMetricChoice struct {
	ID, Name, Bandwidth string
	Active              bool
}
type sourceMetricsPage struct {
	Token, Group string
	Index        int
	Metrics      []sourceMetricChoice
}

func structuredConfigMap(name string, items map[string]any) bool {
	if name == "devices" {
		return true
	}
	if len(items) == 0 {
		return false
	}
	for _, value := range items {
		if _, ok := value.(map[string]any); !ok {
			return false
		}
	}
	return true
}

type issuesPage struct {
	Issues                       []map[string]any
	Shown, Total                 int
	Scan                         healthScanState
	Severity, Type, Scope, Owner string
	Types, Severities            []facetValue
	Owners                       []issueOwner
	Error                        string
}
type workshopPage struct {
	FromSelection                   bool
	Query, Source, Load, LoadID     string
	Metrics                         []uiMetric
	Sources, Databases, Combinators []map[string]any
	// States holds the worker states per transformer (only those with a
	// state address); StateErrors why a state could not be read.
	States      map[string]map[string]combinatorStatus
	StateErrors map[string]string
}
type combinatorEditorPage struct {
	Token, Name, Expression, Hash string
	Existing                      bool
	Unit, Description             string
	Status                        *combinatorStatus
}

func newUI(service *service, files fs.FS) (*ui, error) {
	funcs := template.FuncMap{
		"withoutFilter": func(query, field string) string {
			q, _ := url.ParseQuery(query)
			q.Del(field)
			q.Del("offset")
			return "/metrics?" + q.Encode()
		},
		"path":           url.PathEscape,
		"clientURL":      clientURL,
		"taxonomyFields": func() []string { return taxonomyFields },
		"plain": func(v any) string {
			if text, ok := v.(string); ok {
				return text
			}
			b, _ := json.Marshal(v)
			return string(b)
		},
		"json":            func(v any) string { b, _ := json.Marshal(v); return string(b) },
		"jsonPretty":      func(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) },
		"urlquery":        url.QueryEscape,
		"hasKey":          func(m map[string]any, key string) bool { _, ok := m[key]; return ok },
		"dependencyWheel": renderDependencyWheel,
		"hash":            func(v any) string { return configEntryHash(v) },
		"minus":           func(a, b int) int { return a - b },
		"hasPrefix":       strings.HasPrefix,
		"when": func(v string) string {
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				return t.Local().Format("2006-01-02 15:04:05")
			}
			return v
		},
		"stateOptions":      func() []selectOption { return stateOptions },
		"ruleActions":       func() []selectOption { return ruleActions },
		"join":              strings.Join,
		"combineOperations": func() []selectOption { return combineOperations },
		"worker": func(states map[string]combinatorStatus, name string) *combinatorStatus {
			if st, ok := states[name]; ok {
				return &st
			}
			return nil
		},
		"issueDetails": issueDetails,
		"explainIssue": explainIssue,
		"rateText":     metadataRateText,
		"breakable": func(name string) template.HTML {
			return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(name), ".", ".<wbr>"))
		},
		"facetHas": func(values []facetValue, value string) bool {
			for _, v := range values {
				if v.Value == value {
					return true
				}
			}
			return false
		},
	}
	t, err := template.New("ui").Funcs(funcs).ParseFS(files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	return &ui{service: service, templates: t}, nil
}

func (u *ui) render(w http.ResponseWriter, r *http.Request, name, title string, data any) {
	var body bytes.Buffer
	if err := u.templates.ExecuteTemplate(&body, name, data); err != nil {
		apiError(w, 500, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" {
		if r.Header.Get("HX-Target") == "content" {
			fmt.Fprintf(w, "<title>%s · MetricQ Wizard</title>", template.HTMLEscapeString(title))
		}
		_, _ = w.Write(body.Bytes())
		return
	}
	if err := u.templates.ExecuteTemplate(w, "base", uiPage{Nav: navigationArea(r.URL.Path), Title: title, WebviewURL: u.service.cfg.WebviewURL, CodexURL: u.service.cfg.CodexURL, Body: template.HTML(body.String())}); err != nil {
		apiError(w, 500, err)
	}
}

func (u *ui) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSuffix(r.URL.Path, "/")
	if p == "" {
		p = "/metrics"
	}
	switch {
	case p == "/metrics" && r.Method == http.MethodGet:
		u.metrics(w, r)
	case p == "/metrics/filters" && r.Method == http.MethodGet:
		u.metricFilters(w, r)
	case strings.HasPrefix(p, "/metrics/") && strings.HasSuffix(p, "/definition") && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		u.metricDefinition(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/definition"))
	case p == "/metrics/names" && r.Method == http.MethodGet:
		u.metricNames(w, r)
	case p == "/metrics/results" && r.Method == http.MethodGet:
		u.metricResults(w, r)
	case p == "/metrics/lifecycle" && r.Method == http.MethodPost:
		u.bulkMetricLifecycle(w, r)
	case strings.HasSuffix(p, "/lifecycle") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodPost:
		u.metricLifecycle(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/lifecycle"))
	case strings.HasSuffix(p, "/trace") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodGet:
		u.metricTrace(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/trace"))
	case strings.HasSuffix(p, "/rate") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodGet:
		u.metricRate(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/rate"))
	case strings.HasSuffix(p, "/scan") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodPost:
		u.scanMetric(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/scan"))
	case strings.HasSuffix(p, "/source-config") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodGet:
		u.metricSourceConfig(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/source-config"))
	case strings.HasSuffix(p, "/lastvalue") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodGet:
		u.metricLastValue(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/lastvalue"))
	case strings.HasSuffix(p, "/consumers") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodGet:
		u.metricConsumers(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/consumers"))
	case strings.HasSuffix(p, "/storage") && strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodGet:
		u.metricStorage(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/metrics/"), "/storage"))
	case strings.HasPrefix(p, "/metrics/") && r.Method == http.MethodGet:
		u.metric(w, r, strings.TrimPrefix(p, "/metrics/"))
	case p == "/clients" && r.Method == http.MethodGet:
		u.clients(w, r)
	case p == "/clients" && r.Method == http.MethodPut:
		u.createClient(w, r)
	case p == "/clients/discover" && r.Method == http.MethodPost:
		u.discover(w, r)
	case p == "/clients/dependencies" && r.Method == http.MethodGet:
		u.clientDependencies(w, r)
	case strings.HasPrefix(p, "/clients/"):
		u.client(w, r, strings.TrimPrefix(p, "/clients/"))
	case p == "/sources" && r.Method == http.MethodGet:
		http.Redirect(w, r, "/clients?kind=source", http.StatusSeeOther)
	case strings.HasPrefix(p, "/sources/"):
		u.source(w, r, strings.TrimPrefix(p, "/sources/"))
	case p == "/cluster/health" && r.Method == http.MethodGet:
		u.issues(w, r)
	case p == "/cluster/health/scan" && r.Method == http.MethodPost:
		u.healthScan(w, r)
	case strings.HasPrefix(p, "/cluster/issues/") && r.Method == http.MethodDelete:
		u.deleteIssue(w, r, strings.TrimPrefix(p, "/cluster/issues/"))
	case p == "/workshop" && r.Method == http.MethodGet:
		u.workshop(w, r)
	case p == "/workshop/metrics" && r.Method == http.MethodGet:
		u.workshopMetricTable(w, r)
	case p == "/workshop/combine" && r.Method == http.MethodGet:
		u.combineDialog(w, r)
	case p == "/workshop/combine" && r.Method == http.MethodPost:
		u.combine(w, r)
	case p == "/workshop/selection" && r.Method == http.MethodPost:
		u.workshopSelection(w, r)
	case p == "/workshop/database" && r.Method == http.MethodPost:
		u.saveDatabase(w, r)
	case p == "/workshop/combinator" && r.Method == http.MethodPut:
		u.saveCombinator(w, r)
	case p == "/inbox" && r.Method == http.MethodGet:
		u.inboxPage(w, r)
	case p == "/inbox/apply" && r.Method == http.MethodPost:
		u.applyProposal(w, r)
	case p == "/rules" && r.Method == http.MethodGet:
		u.rulesList(w, r)
	case p == "/rules" && r.Method == http.MethodPost:
		u.saveRule(w, r, "", false)
	case p == "/rules/new" && r.Method == http.MethodGet:
		u.ruleForm(w, r, "")
	case p == "/rules/test" && r.Method == http.MethodPost:
		u.testRule(w, r)
	case strings.HasPrefix(p, "/rules/") && r.Method == http.MethodGet:
		u.ruleForm(w, r, strings.TrimPrefix(p, "/rules/"))
	case strings.HasPrefix(p, "/rules/") && r.Method == http.MethodPut:
		u.saveRule(w, r, strings.TrimPrefix(p, "/rules/"), false)
	case strings.HasPrefix(p, "/rules/") && r.Method == http.MethodDelete:
		u.saveRule(w, r, strings.TrimPrefix(p, "/rules/"), true)
	case p == "/metadata" && r.Method == http.MethodGet:
		u.metadataOverview(w, r)
	case strings.HasPrefix(p, "/metadata/fields/") && r.Method == http.MethodGet:
		u.metadataField(w, r, strings.TrimPrefix(p, "/metadata/fields/"))
	case p == "/changes" && r.Method == http.MethodGet:
		u.changesList(w, r)
	case strings.HasPrefix(p, "/changes/pending/") && r.Method == http.MethodPost:
		u.applyPending(w, r, strings.TrimPrefix(p, "/changes/pending/"))
	case strings.HasPrefix(p, "/changes/") && strings.HasSuffix(p, "/rollback") && r.Method == http.MethodPost:
		u.rollback(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/changes/"), "/rollback"))
	case strings.HasPrefix(p, "/changes/") && r.Method == http.MethodGet:
		u.changeDetail(w, r, strings.TrimPrefix(p, "/changes/"))
	case strings.HasPrefix(p, "/jobs/") && r.Method == http.MethodGet:
		u.jobStatus(w, r, strings.TrimPrefix(p, "/jobs/"))
	case strings.HasPrefix(p, "/workshop/combinators/"):
		u.combinatorMetric(w, r, strings.TrimPrefix(p, "/workshop/combinators/"))
	default:
		http.NotFound(w, r)
	}
}

func (u *ui) jobStatus(w http.ResponseWriter, r *http.Request, id string) {
	job, ok := u.service.job(id)
	if !ok {
		apiError(w, 404, fmt.Errorf("job not found"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	switch job.State {
	case "running":
		fmt.Fprintf(w, `<span class="job running" hx-get="/jobs/%s" hx-trigger="load delay:1s" hx-swap="outerHTML">%s…</span>`, template.HTMLEscapeString(job.ID), template.HTMLEscapeString(job.Label))
	case "failed":
		fmt.Fprintf(w, `<span class="job failed">%s failed: %s</span>`, template.HTMLEscapeString(job.Label), template.HTMLEscapeString(job.Error))
	default:
		fmt.Fprintf(w, `<span class="job done">%s completed.</span>`, template.HTMLEscapeString(job.Label))
		writeJobRefresh(w, r, job)
		if job.Kind == "bacnet-devices" {
			u.renderBACnetDevices(w, job)
			return
		}
		if job.Kind == "bacnet-objects" {
			u.renderBACnetObjects(w, job)
			return
		}
		if job.Kind == "source-http" {
			u.renderHTTPSourceMetrics(w, job)
			return
		}
		if job.Result != "" {
			fmt.Fprintf(w, `<pre class="job-result">%s</pre>`, template.HTMLEscapeString(job.Result))
		}
	}
}

// writeJobRefresh reloads what a finished job changed, if the page that
// started it is still open: the health scan renews the issue list and the
// discovery the client table. The current page URL keeps its filters.
func writeJobRefresh(w http.ResponseWriter, r *http.Request, job backgroundJob) {
	current, err := url.Parse(r.Header.Get("HX-Current-URL"))
	if err != nil {
		return
	}
	target := current.RequestURI()
	switch {
	case job.Label == "Health scan" && current.Path == "/cluster/health":
		fmt.Fprintf(w, `<span hidden hx-get="%s" hx-trigger="load" hx-target="#content" hx-swap="morph:innerHTML"></span>`, template.HTMLEscapeString(target))
	case job.Label == "Client discovery" && current.Path == "/clients":
		fmt.Fprintf(w, `<span hidden hx-get="%s" hx-trigger="load" hx-target="#client-results" hx-select="#client-results" hx-swap="morph:outerHTML"></span>`, template.HTMLEscapeString(target))
	}
}

func (u *ui) jobAccepted(w http.ResponseWriter, job backgroundJob) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, `<span class="job running" hx-get="/jobs/%s" hx-trigger="load delay:1s" hx-swap="outerHTML">%s…</span>`, template.HTMLEscapeString(job.ID), template.HTMLEscapeString(job.Label))
}

func (u *ui) metricLifecycle(w http.ResponseWriter, r *http.Request, name string) {
	_ = r.ParseForm()
	plan, err := u.service.planLifecycle(r.Context(), []string{name}, r.FormValue("action"))
	if err == nil && r.FormValue("action") == "delete" {
		plan.Return = "/metrics"
	}
	u.preview(w, r, plan, err)
}
func (u *ui) bulkMetricLifecycle(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	plan, err := u.service.planLifecycle(r.Context(), r.Form["metric"], r.FormValue("action"))
	if err == nil && r.FormValue("return") != "" {
		back, _ := url.ParseQuery(r.FormValue("return"))
		plan.Return = "/metrics?" + back.Encode()
	}
	u.preview(w, r, plan, err)
}
func sortedMetrics(metrics map[string]map[string]any) []uiMetric {
	out := make([]uiMetric, 0, len(metrics))
	for name, m := range metrics {
		out = append(out, uiMetric{Name: name, Metadata: m})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
func (u *ui) catalogPage(ctx context.Context, q catalogQuery) metricsPage {
	page := metricsPage{catalogQuery: q, Return: q.values(q.Offset).Encode()}
	for _, field := range taxonomyFields {
		page.Facets = append(page.Facets, catalogFacet{Field: "f." + field, Label: field, Selected: q.Filter[field]})
	}
	page.Facets = append(page.Facets, catalogFacet{Field: "database", Label: "Database", Selected: q.Database}, catalogFacet{Field: "issue", Label: "Issue", Selected: q.Issue})
	issues, err := u.service.issueNames(ctx)
	if err != nil {
		page.Error = "Issues unavailable: " + err.Error()
		issues = nil
	}
	result, resultErr := u.service.catalog(ctx, q, issues)
	if resultErr != nil {
		page.Error = resultErr.Error()
		return page
	}
	for i := range result.Metrics {
		result.Metrics[i].Tags = taxonomyTags(result.Metrics[i].Metadata)
	}
	page.Metrics, page.Total, page.Exact = result.Metrics, result.Total, result.Exact
	page.IssueLevels = u.service.issueLevels(ctx)
	if result.Legacy {
		page.Notice = "This metricq-manager predates the catalog: it searches historic metrics only and reports no totals. Update the manager to see all metrics."
	}
	if len(page.Metrics) > 0 {
		page.First, page.Last = q.Offset+1, q.Offset+len(page.Metrics)
	}
	if q.Offset > 0 {
		page.PrevURL = "/metrics?" + q.values(max(q.Offset-catalogPageSize, 0)).Encode()
	}
	if page.Last < page.Total || (!page.Exact && len(page.Metrics) == catalogPageSize) {
		page.NextURL = "/metrics?" + q.values(q.Offset+catalogPageSize).Encode()
	}
	return page
}

func (u *ui) codexLink(names ...string) string {
	if u.service.cfg.CodexURL == "" {
		return ""
	}
	return codexLink(u.service.cfg.CodexURL, names)
}

// metricNames answers the names of all catalog results as JSON, for
// selecting them.
func (u *ui) metricNames(w http.ResponseWriter, r *http.Request) {
	names, err := u.service.catalogNames(r.Context(), parseCatalogQuery(r.URL.Query()))
	if err != nil {
		apiError(w, 502, err)
		return
	}
	writeJSON(w, 200, map[string]any{"names": names, "limit": catalogSelectLimit})
}
func (u *ui) metrics(w http.ResponseWriter, r *http.Request) {
	q := parseCatalogQuery(r.URL.Query())
	page := u.catalogPage(r.Context(), q)
	page.Inspect = r.URL.Query().Get("inspect")
	u.render(w, r, "metrics", "Metrics", page)
}
func (u *ui) metricResults(w http.ResponseWriter, r *http.Request) {
	q := parseCatalogQuery(r.URL.Query())
	w.Header().Set("HX-Push-Url", "/metrics?"+q.values(q.Offset).Encode())
	u.render(w, r, "catalog_results", "Metrics", u.catalogPage(r.Context(), q))
}
func (u *ui) metric(w http.ResponseWriter, r *http.Request, name string) {
	m, err := u.service.metric(r.Context(), name)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	back := metricBack(r.URL.Query().Get("back"))
	source, _ := metricSource(m)
	if r.URL.Query().Get("panel") == "1" {
		u.render(w, r, "metric_inspector", name, metricPage{Name: name, Source: source, Metadata: m, Back: back})
		return
	}
	issues := []map[string]any{}
	if docs, e := u.service.couch.list(r.Context(), "issues"); e == nil {
		for _, x := range docs {
			if x["scope_type"] == "metric" && fmt.Sprint(x["scope"]) == name {
				issues = append(issues, stripCouch(x))
			}
		}
	}
	state := "unknown"
	if source != "" {
		if clients, _, err := u.clientList(r.Context()); err == nil {
			for _, c := range clients {
				if c.ID == source {
					state = "silent"
					if c.Active {
						state = "answering"
					}
				}
			}
		}
	}
	u.render(w, r, "metric_detail", name, metricPage{Back: back, Name: name, Source: source, SourceState: state, Historic: m["historic"] == true, Metadata: m, Issues: issues, WebviewURL: u.service.cfg.WebviewURL, CodexLink: u.codexLink(name)})
}
func (u *ui) metricStorage(w http.ResponseWriter, r *http.Request, name string) {
	database, err := u.service.metricDatabase(r.Context(), name)
	if err != nil {
		apiError(w, 502, err)
		return
	}
	u.render(w, r, "metric_storage", name, metricPage{Name: name, Database: database})
}
func (u *ui) metricConsumers(w http.ResponseWriter, r *http.Request, name string) {
	consumers, err := u.service.consumers(r.Context(), name)
	if err != nil {
		apiError(w, 502, err)
		return
	}
	u.render(w, r, "metric_consumers", name, metricPage{Name: name, Consumers: consumers})
}
func (u *ui) clientList(ctx context.Context) ([]uiClient, *discoveryRound, error) {
	docs, err := u.service.couch.list(ctx, "config")
	if err != nil {
		return nil, nil, err
	}
	discovered, _ := u.service.couch.list(ctx, "clients")
	round, err := u.service.lastDiscovery(ctx)
	if err != nil {
		return nil, nil, err
	}
	answered := map[string]bool{}
	if round != nil {
		for _, token := range round.Answered {
			answered[token] = true
		}
	}
	clients := map[string]*uiClient{}
	get := func(id string) *uiClient {
		if clients[id] == nil {
			clients[id] = &uiClient{ID: id}
		}
		return clients[id]
	}
	for _, x := range docs {
		c := get(fmt.Sprint(x["id"]))
		c.Configured, c.Type = true, x["type"]
	}
	for _, x := range discovered {
		c := get(fmt.Sprint(x["id"]))
		value := func(key string) string {
			if x[key] == nil {
				return ""
			}
			return fmt.Sprint(x[key])
		}
		c.Discovered = true
		c.Hostname, c.Version, c.MetricQVersion = value("hostname"), value("version"), value("metricqVersion")
		c.StartingTime, c.DiscoverTime, c.LastSeenTime = value("startingTime"), value("discoverTime"), value("lastseen")
	}
	out := make([]uiClient, 0, len(clients))
	for _, c := range clients {
		c.Active = c.Discovered && (round == nil || answered[c.ID])
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, round, nil
}
func (u *ui) clients(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	show := r.URL.Query().Get("show")
	all, round, err := u.clientList(r.Context())
	if err != nil {
		apiError(w, 502, err)
		return
	}
	page := clientsPage{Query: q, Show: show, Kind: r.URL.Query().Get("kind"), Round: round}
	for _, x := range all {
		if x.Active {
			page.Answering++
		} else if x.Configured {
			page.Silent++
		}
		if !x.Configured {
			page.Unconfigured++
		}
		match := (q == "" || strings.Contains(strings.ToLower(x.ID), q)) && (page.Kind == "" || strings.HasPrefix(x.ID, page.Kind+"-"))
		switch show {
		case "silent":
			match = match && x.Configured && !x.Active
		case "unconfigured":
			match = match && !x.Configured
		}
		if match {
			page.Clients = append(page.Clients, x)
		}
	}
	if r.Header.Get("HX-Target") == "client-results" {
		u.render(w, r, "client_results", "Clients", page)
	} else {
		u.render(w, r, "clients", "Clients", page)
	}
}
func (u *ui) clientDependencies(w http.ResponseWriter, r *http.Request) {
	all, _, err := u.clientList(r.Context())
	if err != nil {
		u.render(w, r, "client_dependencies", "Dependencies", clientsPage{DependencyError: err.Error()})
		return
	}
	edges, err := u.dependencies(r.Context(), all)
	if err != nil {
		u.render(w, r, "client_dependencies", "Dependencies", clientsPage{DependencyError: err.Error()})
		return
	}
	u.render(w, r, "client_dependencies", "Dependencies", clientsPage{Dependencies: edges})
}

func metricSource(metadata map[string]any) (string, bool) {
	value, exists := metadata["source"]
	if !exists || value == nil {
		return "", false
	}
	source, ok := value.(string)
	if !ok {
		return "", false
	}
	source = strings.TrimSpace(source)
	return source, source != ""
}

func (u *ui) dependencies(ctx context.Context, clients []uiClient) ([]dependencyEdge, error) {
	metadata, err := u.service.couch.list(ctx, "metadata")
	if err != nil {
		return nil, fmt.Errorf("CouchDB metadata: %w", err)
	}
	bindings, err := u.service.rabbitBindings(ctx)
	if err != nil {
		return nil, fmt.Errorf("RabbitMQ bindings: %w", err)
	}
	tokens := make([]string, 0, len(clients))
	for _, client := range clients {
		tokens = append(tokens, client.ID)
	}
	return buildDependencyEdges(metadata, bindings, tokens), nil
}

func buildDependencyEdges(metadata []map[string]any, bindings []rabbitBinding, tokens []string) []dependencyEdge {
	clientSet := map[string]bool{}
	for _, token := range tokens {
		clientSet[token] = true
	}
	sort.Slice(tokens, func(i, j int) bool { return len(tokens[i]) > len(tokens[j]) })
	sources := map[string]string{}
	for _, metric := range metadata {
		if source, ok := metricSource(metric); ok {
			if clientSet[source] {
				sources[fmt.Sprint(metric["id"])] = source
			}
		}
	}
	counts := map[string]int{}
	for _, binding := range bindings {
		source := sources[binding.RoutingKey]
		if source == "" {
			continue
		}
		consumer, _ := resolveConsumerToken(binding.Destination, tokens)
		if consumer == "" {
			continue
		}
		key := source + "\x00" + consumer
		counts[key]++
	}
	out := make([]dependencyEdge, 0, len(counts))
	for key, count := range counts {
		parts := strings.SplitN(key, "\x00", 2)
		out = append(out, dependencyEdge{parts[0], parts[1], count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Source == out[j].Source {
			return out[i].Consumer < out[j].Consumer
		}
		return out[i].Source < out[j].Source
	})
	return out
}
func (u *ui) discover(w http.ResponseWriter, r *http.Request) {
	job := u.service.startJob("Client discovery", 5*time.Second, func(ctx context.Context) error {
		_, err := u.service.discover(ctx)
		return err
	})
	u.jobAccepted(w, job)
}
func validClientToken(token string) bool {
	return token != "" && len(token) <= 200 && !strings.ContainsAny(token, "/\\\x00\r\n")
}
func (u *ui) createClient(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	plan, err := u.service.planCreateClient(r.Context(), strings.TrimSpace(r.FormValue("token")))
	u.preview(w, r, plan, err)
}
func (u *ui) client(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(rest, "/")
	token := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		cfg, _, err := u.service.loadDoc(r.Context(), "config", token)
		if err != nil {
			apiError(w, 502, err)
			return
		}
		if cfg != nil && strings.HasPrefix(token, "source-") {
			u.source(w, r, rest)
			return
		}
		discovery := map[string]any{}
		if doc, e := u.service.couch.get(r.Context(), "clients", token); e == nil {
			discovery = stripCouch(doc)
		}
		if cfg == nil && len(discovery) == 0 {
			apiError(w, 404, fmt.Errorf("client %s has neither a configuration nor discovery data", token))
			return
		}
		backups, _ := u.backups(r.Context(), token)
		u.render(w, r, "client_detail", token, clientPage{Token: token, Config: cfg, Missing: cfg == nil, Discovery: discovery, Backups: backups, ConfigHash: configEntryHash(cfg), Active: len(discovery) > 0})
		return
	}
	if len(parts) == 1 && r.Method == http.MethodDelete {
		u.deleteClient(w, r, token)
		return
	}
	if len(parts) > 1 && parts[1] == "metrics" && r.Method == http.MethodGet {
		var produced map[string]map[string]any
		var consumed []string
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); produced, _ = u.service.metrics(r.Context(), "", token, 5000) }()
		go func() { defer wg.Done(); consumed, _ = u.service.consumedMetrics(r.Context(), token) }()
		wg.Wait()
		pn := make([]string, 0, len(produced))
		for n := range produced {
			pn = append(pn, n)
		}
		sort.Strings(pn)
		u.render(w, r, "metric_lists", token, metricLists{pn, consumed})
		return
	}
	if len(parts) > 1 && parts[1] == "config" && r.Method == http.MethodPut {
		u.saveRawConfig(w, r, token)
		return
	}
	if len(parts) > 1 && parts[1] == "reconfigure" && r.Method == http.MethodPost {
		u.reconfigureNow(w, r, token)
		return
	}
	if len(parts) > 2 && parts[1] == "backups" && r.Method == http.MethodPost {
		u.restore(w, r, token, strings.Join(parts[2:], "/"))
		return
	}
	if len(parts) > 2 && parts[1] == "backups" && r.Method == http.MethodGet {
		u.viewBackup(w, r, token, strings.Join(parts[2:], "/"), "client")
		return
	}
	http.NotFound(w, r)
}
func (u *ui) deleteClient(w http.ResponseWriter, r *http.Request, token string) {
	plan, err := u.service.planDeleteClient(r.Context(), token, r.FormValue("config_hash"))
	u.preview(w, r, plan, err)
}
func (u *ui) backups(ctx context.Context, token string) ([]string, error) {
	docs, err := u.service.couch.list(ctx, "config_backup")
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, x := range docs {
		if x["x-metricq-id"] == token {
			out = append(out, fmt.Sprint(x["id"]))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}
func (u *ui) saveRawConfig(w http.ResponseWriter, r *http.Request, token string) {
	_ = r.ParseForm()
	var config map[string]any
	if err := decodeJSONBytes([]byte(r.FormValue("config")), &config); err != nil {
		u.preview(w, r, nil, fmt.Errorf("invalid JSON: %w", err))
		return
	}
	plan, err := u.service.planReplaceConfig(r.Context(), token, config, r.FormValue("config_hash"), true)
	u.preview(w, r, plan, err)
}
func (u *ui) restore(w http.ResponseWriter, r *http.Request, token, id string) {
	plan, err := u.service.planRestore(r.Context(), token, id)
	if err == nil {
		base := "/clients/"
		if strings.HasPrefix(r.URL.Path, "/sources/") {
			base = "/sources/"
		}
		plan.Return = base + url.PathEscape(token)
	}
	u.preview(w, r, plan, err)
}

func (u *ui) viewBackup(w http.ResponseWriter, r *http.Request, token, id, kind string) {
	backup, err := u.service.getBackup(r.Context(), token, id)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	current := map[string]any{}
	if doc, getErr := u.service.couch.get(r.Context(), "config", token); getErr == nil {
		current = stripCouch(doc)
	}
	base := "/" + kind + "s/" + url.PathEscape(token)
	u.render(w, r, "backup_detail", "Backup "+id, backupPage{
		Token: token, ID: id, Kind: kind, ReturnURL: base,
		RestoreURL: base + "/backups/" + url.PathEscape(id),
		Current:    current, Backup: stripCouch(backup),
	})
}
func (u *ui) sourceList(ctx context.Context) ([]map[string]any, error) {
	docs, err := u.service.couch.list(ctx, "config")
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, x := range docs {
		id := fmt.Sprint(x["id"])
		if strings.HasPrefix(id, "source-") {
			out = append(out, map[string]any{"id": id, "type": x["type"]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["id"]) < fmt.Sprint(out[j]["id"]) })
	return out, nil
}
func (u *ui) sources(w http.ResponseWriter, r *http.Request) {
	list, err := u.sourceList(r.Context())
	if err != nil {
		apiError(w, 502, err)
		return
	}
	u.render(w, r, "sources", "Sources", sourcesPage{list})
}
func (u *ui) source(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(rest, "/")
	token := parts[0]
	if len(parts) == 5 && parts[1] == "items" && parts[4] == "metrics" {
		index, err := strconv.Atoi(parts[3])
		if err != nil {
			apiError(w, 400, err)
			return
		}
		if r.Method == http.MethodGet {
			u.sourceItemMetrics(w, r, token, parts[2], index)
			return
		}
		if r.Method == http.MethodPost {
			u.saveSourceItemMetrics(w, r, token, parts[2], index)
			return
		}
	}
	if len(parts) == 2 && parts[1] == "http-metrics" {
		if r.Method == http.MethodGet {
			u.httpSourceMetrics(w, r, token)
			return
		}
		if r.Method == http.MethodPost {
			u.saveHTTPSourceMetrics(w, r, token)
			return
		}
	}
	if len(parts) == 4 && parts[1] == "map-items" {
		switch r.Method {
		case http.MethodGet:
			u.sourceMapItem(w, r, token, parts[2], parts[3])
		case http.MethodPut:
			u.saveSourceMapItem(w, r, token, parts[2], parts[3])
		case http.MethodDelete:
			u.deleteSourceMapItem(w, r, token, parts[2], parts[3])
		default:
			http.NotFound(w, r)
		}
		return
	}
	if len(parts) == 3 && (parts[1] == "items" || parts[1] == "map-items") && r.Method == http.MethodPost {
		u.addSourceItem(w, r, token, parts[2], parts[1] == "map-items")
		return
	}
	if len(parts) > 1 && parts[1] == "discovery" && r.Method == http.MethodPost {
		u.sourceDiscovery(w, r, token)
		return
	}
	if len(parts) > 1 && parts[1] == "bacnet-objects" && r.Method == http.MethodPost {
		u.saveBACnetObjects(w, r, token)
		return
	}
	if len(parts) == 4 && parts[1] == "items" {
		index, err := strconv.Atoi(parts[3])
		if err != nil {
			apiError(w, 400, err)
			return
		}
		if r.Method == http.MethodGet {
			u.sourceItem(w, r, token, parts[2], index)
			return
		}
		if r.Method == http.MethodPut {
			u.saveSourceItem(w, r, token, parts[2], index)
			return
		}
		if r.Method == http.MethodDelete {
			u.deleteSourceItem(w, r, token, parts[2], index)
			return
		}
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		cfg, err := u.service.couch.get(r.Context(), "config", token)
		if err != nil {
			apiError(w, 404, err)
			return
		}
		backups, _ := u.backups(r.Context(), token)
		clean := stripCouch(cfg)
		groups := []sourceConfigGroup{}
		mapGroups := []sourceConfigMapGroup{}
		httpItems := []httpSourceItem{}
		for key, value := range clean {
			if items, ok := value.([]any); ok {
				groups = append(groups, sourceConfigGroup{key, items})
			} else if items, ok := value.(map[string]any); ok && key != "metrics" && structuredConfigMap(key, items) {
				mapped := make([]sourceConfigMapItem, 0, len(items))
				for itemKey, item := range items {
					mapped = append(mapped, sourceConfigMapItem{itemKey, item})
				}
				sort.Slice(mapped, func(i, j int) bool { return mapped[i].Key < mapped[j].Key })
				mapGroups = append(mapGroups, sourceConfigMapGroup{key, mapped})
			}
		}
		if fmt.Sprint(clean["type"]) == "source-http" {
			if hosts, ok := clean["hosts"].([]any); ok {
				for index, rawHost := range hosts {
					host, _ := rawHost.(map[string]any)
					paths := map[string]bool{}
					if metrics, ok := host["metrics"].(map[string]any); ok {
						for _, rawMetric := range metrics {
							if metric, ok := rawMetric.(map[string]any); ok {
								paths[fmt.Sprint(metric["path"])] = true
							}
						}
					}
					for path := range paths {
						httpItems = append(httpItems, httpSourceItem{index, fmt.Sprint(host["hosts"]), fmt.Sprint(host["names"]), path})
					}
				}
			}
			sort.Slice(httpItems, func(i, j int) bool {
				if httpItems[i].HostIndex == httpItems[j].HostIndex {
					return httpItems[i].Path < httpItems[j].Path
				}
				return httpItems[i].HostIndex < httpItems[j].HostIndex
			})
		}
		sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
		sort.Slice(mapGroups, func(i, j int) bool { return mapGroups[i].Name < mapGroups[j].Name })
		discovery, _ := u.service.couch.get(r.Context(), "clients", token)
		u.render(w, r, "source_detail", token, sourcePage{Token: token, Discovery: stripCouch(discovery), Config: clean, Backups: backups, Groups: groups, MapGroups: mapGroups, HTTPItems: httpItems})
		return
	}
	if len(parts) > 1 && parts[1] == "metrics" && r.Method == http.MethodGet {
		m, err := u.service.metrics(r.Context(), "", token, 5000)
		if err != nil {
			apiError(w, 502, err)
			return
		}
		names := make([]string, 0, len(m))
		for n := range m {
			names = append(names, n)
		}
		sort.Strings(names)
		u.render(w, r, "source_metrics", token, metricLists{Produced: names})
		return
	}
	if len(parts) > 1 && parts[1] == "config" && r.Method == http.MethodPut {
		u.saveRawConfig(w, r, token)
		return
	}
	if len(parts) > 1 && parts[1] == "reconfigure" && r.Method == http.MethodPost {
		u.reconfigureNow(w, r, token)
		return
	}
	if len(parts) > 2 && parts[1] == "backups" && r.Method == http.MethodPost {
		u.restore(w, r, token, strings.Join(parts[2:], "/"))
		return
	}
	if len(parts) > 2 && parts[1] == "backups" && r.Method == http.MethodGet {
		u.viewBackup(w, r, token, strings.Join(parts[2:], "/"), "source")
		return
	}
	http.NotFound(w, r)
}
func (u *ui) sourceDiscovery(w http.ResponseWriter, r *http.Request, token string) {
	if err := r.ParseForm(); err != nil {
		apiError(w, 400, err)
		return
	}
	action := r.FormValue("action")
	function, payload := "", map[string]any{}
	switch action {
	case "devices":
		function = "source_bacnet.get_advertised_devices"
	case "objects":
		if strings.TrimSpace(r.FormValue("ip")) == "" {
			apiError(w, 400, fmt.Errorf("device IP is required"))
			return
		}
		function, payload["ip"] = "source_bacnet.get_object_list_with_info", strings.TrimSpace(r.FormValue("ip"))
	default:
		apiError(w, 400, fmt.Errorf("unknown discovery action"))
		return
	}
	kind := "bacnet-" + action
	job := u.service.startResultJob("BACnet discovery", kind, token, strings.TrimSpace(r.FormValue("ip")), 15*time.Second, func(ctx context.Context) (string, error) {
		body, err := u.service.agent.RpcRoutingKey(ctx, "", token+"-rpc", function, payload)
		if err != nil {
			return "", err
		}
		var value any
		if decodeJSONBytes(body, &value) == nil {
			pretty, _ := json.MarshalIndent(value, "", "  ")
			return string(pretty), nil
		}
		return string(body), nil
	})
	u.jobAccepted(w, job)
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
func (u *ui) httpSourceMetrics(w http.ResponseWriter, r *http.Request, token string) {
	index, err := strconv.Atoi(r.URL.Query().Get("host"))
	if err != nil {
		apiError(w, 400, fmt.Errorf("invalid host index"))
		return
	}
	path := r.URL.Query().Get("path")
	doc, err := u.service.couch.get(r.Context(), "config", token)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	host, err := httpHostAt(doc, index)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	param, _ := json.Marshal(map[string]any{"host": index, "path": path})
	job := u.service.startResultJob("HTTP metric discovery", "source-http", token, string(param), u.service.cfg.RequestTimeout, func(ctx context.Context) (string, error) {
		scheme := "https"
		if insecure, _ := host["insecure"].(bool); insecure {
			scheme = "http"
		}
		base, err := url.Parse(scheme + "://" + fmt.Sprint(host["hosts"]))
		if err != nil {
			return "", err
		}
		relative, err := url.Parse(path)
		if err != nil {
			return "", err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.ResolveReference(relative).String(), nil)
		if err != nil {
			return "", err
		}
		if fmt.Sprint(host["login_type"]) == "basic" {
			request.SetBasicAuth(fmt.Sprint(host["user"]), fmt.Sprint(host["password"]))
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return "", err
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return "", fmt.Errorf("HTTP endpoint returned %s", response.Status)
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
		if err != nil {
			return "", err
		}
		var object map[string]any
		if err = decodeJSONBytes(body, &object); err != nil {
			return "", fmt.Errorf("response is not a JSON object: %w", err)
		}
		pretty, _ := json.Marshal(object)
		return string(pretty), nil
	})
	u.jobAccepted(w, job)
}
func (u *ui) renderHTTPSourceMetrics(w http.ResponseWriter, job backgroundJob) {
	var params struct {
		Host int    `json:"host"`
		Path string `json:"path"`
	}
	var values map[string]any
	if decodeJSONBytes([]byte(job.Param), &params) != nil || decodeJSONBytes([]byte(job.Result), &values) != nil {
		fmt.Fprintf(w, `<pre class="job-result">%s</pre>`, template.HTMLEscapeString(job.Result))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	doc, err := u.service.couch.get(ctx, "config", job.Token)
	if err != nil {
		fmt.Fprintf(w, `<span class="job failed">%s</span>`, template.HTMLEscapeString(err.Error()))
		return
	}
	host, err := httpHostAt(doc, params.Host)
	if err != nil {
		fmt.Fprintf(w, `<span class="job failed">%s</span>`, template.HTMLEscapeString(err.Error()))
		return
	}
	configured, _ := host["metrics"].(map[string]any)
	active := map[string]bool{}
	for name, raw := range configured {
		if metric, ok := raw.(map[string]any); ok && fmt.Sprint(metric["path"]) == params.Path {
			if plugin, ok := metric["plugin_params"].(map[string]any); ok {
				key := strings.TrimPrefix(fmt.Sprint(plugin["json_path"]), "$.")
				active[key] = true
			}
			_ = name
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	metrics := make([]httpMetricChoice, 0, len(keys))
	prefix := fmt.Sprint(host["names"])
	for _, key := range keys {
		preview, _ := json.Marshal(values[key])
		metrics = append(metrics, httpMetricChoice{key, prefix + "." + key, string(preview), active[key]})
	}
	_ = u.templates.ExecuteTemplate(w, "http_source_metrics", httpMetricsPage{job.Token, params.Path, fmt.Sprint(host["hosts"]), params.Host, metrics})
}
func (u *ui) saveHTTPSourceMetrics(w http.ResponseWriter, r *http.Request, token string) {
	_ = r.ParseForm()
	index, err := strconv.Atoi(r.FormValue("host"))
	if err != nil {
		u.preview(w, r, nil, fmt.Errorf("invalid host index"))
		return
	}
	plan, err := u.service.planHTTPMetrics(r.Context(), token, index, r.FormValue("path"), r.Form["metric"])
	u.preview(w, r, sourceReturn(plan, token), err)
}

func sourceReturn(plan *changePlan, token string) *changePlan {
	if plan != nil {
		plan.Return = "/sources/" + url.PathEscape(token)
	}
	return plan
}
func (u *ui) renderBACnetDevices(w http.ResponseWriter, job backgroundJob) {
	raw, err := decodeBACnetMap(job.Result)
	if err != nil {
		fmt.Fprintf(w, `<pre class="job-result">%s</pre>`, template.HTMLEscapeString(job.Result))
		return
	}
	devices := make([]bacnetDevice, 0, len(raw))
	for ip, info := range raw {
		if ip == "from_token" {
			continue
		}
		id := info["device_id"]
		devices = append(devices, bacnetDevice{ip, fmt.Sprint(info["device_name"]), id, map[string]any{"metricId": "$objectName", "deviceIdentifier": id, "objectGroups": []any{}}})
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].IP < devices[j].IP })
	_ = u.templates.ExecuteTemplate(w, "bacnet_devices", bacnetDevicesPage{job.Token, devices})
}
func (u *ui) renderBACnetObjects(w http.ResponseWriter, job backgroundJob) {
	raw, err := decodeBACnetMap(job.Result)
	if err != nil {
		fmt.Fprintf(w, `<pre class="job-result">%s</pre>`, template.HTMLEscapeString(job.Result))
		return
	}
	objects := make([]bacnetObject, 0, len(raw))
	configured := map[string]int64{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if doc, err := u.service.couch.get(ctx, "config", job.Token); err == nil {
		if devices, ok := doc["devices"].(map[string]any); ok {
			if device, ok := devices[job.Param].(map[string]any); ok {
				if groups, ok := device["objectGroups"].([]any); ok {
					for _, rawGroup := range groups {
						group, _ := rawGroup.(map[string]any)
						objectType, interval := fmt.Sprint(group["objectType"]), numberInt64(group["interval"])
						for _, part := range strings.Split(fmt.Sprint(group["objectInstance"]), ",") {
							bounds := strings.SplitN(strings.TrimSpace(part), "-", 2)
							start, err := strconv.Atoi(bounds[0])
							if err != nil {
								continue
							}
							stop := start
							if len(bounds) == 2 {
								if value, e := strconv.Atoi(bounds[1]); e == nil {
									stop = value
								}
							}
							for instance := start; instance <= stop; instance++ {
								configured[objectType+"-"+strconv.Itoa(instance)] = interval
							}
						}
					}
				}
			}
		}
	}
	for id, info := range raw {
		if id == "from_token" {
			continue
		}
		interval, active := configured[id]
		if interval <= 0 {
			interval = 60
		}
		objects = append(objects, bacnetObject{id, fmt.Sprint(info["objectName"]), fmt.Sprint(info["description"]), active, interval})
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].ID < objects[j].ID })
	_ = u.templates.ExecuteTemplate(w, "bacnet_objects", bacnetObjectsPage{job.Token, job.Param, objects})
}
func decodeBACnetMap(data string) (map[string]map[string]any, error) {
	var envelope map[string]json.RawMessage
	if err := decodeJSONBytes([]byte(data), &envelope); err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	for key, raw := range envelope {
		if key == "from_token" {
			continue
		}
		var value map[string]any
		if err := decodeJSONBytes(raw, &value); err == nil {
			out[key] = value
		}
	}
	return out, nil
}
func (u *ui) saveBACnetObjects(w http.ResponseWriter, r *http.Request, token string) {
	_ = r.ParseForm()
	intervals := map[string]int64{}
	for _, id := range r.Form["object"] {
		interval, err := strconv.ParseInt(r.FormValue("interval."+id), 10, 64)
		if err != nil {
			interval = 0
		}
		intervals[id] = interval
	}
	plan, err := u.service.planBACnetObjects(r.Context(), token, strings.TrimSpace(r.FormValue("ip")), intervals)
	u.preview(w, r, sourceReturn(plan, token), err)
}

var lmgdMetricNames = map[string]string{"voltage_min": "voltage.min", "voltage_max": "voltage.max", "voltage_crest": "voltage_crest", "current_min": "current.min", "current_max": "current.max", "current_crest": "current_crest", "apparent_power": "apparent_power", "reactive_power": "reactive_power"}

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
func (u *ui) sourceItemMetrics(w http.ResponseWriter, r *http.Request, token, group string, index int) {
	if group != "channels" {
		apiError(w, 404, fmt.Errorf("metric workflow unsupported for %s", group))
		return
	}
	doc, err := u.service.couch.get(r.Context(), "config", token)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	if fmt.Sprint(doc["type"]) != "source-lmgd" {
		apiError(w, 400, fmt.Errorf("metric workflow is only available for source-lmgd"))
		return
	}
	metrics, err := lmgdMetricChoices(doc, index)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	u.render(w, r, "source_item_metrics", token, sourceMetricsPage{token, group, index, metrics})
}
func (u *ui) saveSourceItemMetrics(w http.ResponseWriter, r *http.Request, token, group string, index int) {
	_ = r.ParseForm()
	if group != "channels" {
		u.preview(w, r, nil, fmt.Errorf("metric workflow unsupported for %s", group))
		return
	}
	plan, err := u.service.planLMGDMetrics(r.Context(), token, index, r.Form["metric"])
	u.preview(w, r, sourceReturn(plan, token), err)
}
func (u *ui) sourceItem(w http.ResponseWriter, r *http.Request, token, group string, index int) {
	doc, err := u.service.couch.get(r.Context(), "config", token)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	items, ok := doc[group].([]any)
	if !ok || index < 0 || index >= len(items) {
		apiError(w, 404, fmt.Errorf("config item not found"))
		return
	}
	u.render(w, r, "source_item", token+" "+group, sourceItemPage{token, group, index, items[index]})
}
func (u *ui) saveSourceItem(w http.ResponseWriter, r *http.Request, token, group string, index int) {
	_ = r.ParseForm()
	var item any
	if err := decodeJSONBytes([]byte(r.FormValue("item")), &item); err != nil {
		u.preview(w, r, nil, fmt.Errorf("invalid item JSON: %w", err))
		return
	}
	plan, err := u.service.planSetItem(r.Context(), token, group, index, item, false, r.FormValue("item_hash"))
	u.preview(w, r, sourceReturn(plan, token), err)
}
func (u *ui) deleteSourceItem(w http.ResponseWriter, r *http.Request, token, group string, index int) {
	plan, err := u.service.planSetItem(r.Context(), token, group, index, nil, true, r.FormValue("item_hash"))
	u.preview(w, r, sourceReturn(plan, token), err)
}
func (u *ui) addSourceItem(w http.ResponseWriter, r *http.Request, token, group string, mapped bool) {
	_ = r.ParseForm()
	var item any
	if err := decodeJSONBytes([]byte(r.FormValue("item")), &item); err != nil {
		u.preview(w, r, nil, fmt.Errorf("invalid item JSON: %w", err))
		return
	}
	plan, err := u.service.planAddItem(r.Context(), token, group, item, mapped, strings.TrimSpace(r.FormValue("key")))
	u.preview(w, r, sourceReturn(plan, token), err)
}
func (u *ui) sourceMapItem(w http.ResponseWriter, r *http.Request, token, group, key string) {
	doc, err := u.service.couch.get(r.Context(), "config", token)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	items, ok := doc[group].(map[string]any)
	item, exists := items[key]
	if !ok || !exists {
		apiError(w, 404, fmt.Errorf("config item not found"))
		return
	}
	u.render(w, r, "source_map_item", token+" "+group, sourceMapItemPage{token, group, key, item})
}
func (u *ui) saveSourceMapItem(w http.ResponseWriter, r *http.Request, token, group, key string) {
	_ = r.ParseForm()
	var item any
	if err := decodeJSONBytes([]byte(r.FormValue("item")), &item); err != nil {
		u.preview(w, r, nil, fmt.Errorf("invalid item JSON: %w", err))
		return
	}
	plan, err := u.service.planSetMapItem(r.Context(), token, group, key, item, false, r.FormValue("item_hash"))
	u.preview(w, r, sourceReturn(plan, token), err)
}
func (u *ui) deleteSourceMapItem(w http.ResponseWriter, r *http.Request, token, group, key string) {
	plan, err := u.service.planSetMapItem(r.Context(), token, group, key, nil, true, r.FormValue("item_hash"))
	u.preview(w, r, sourceReturn(plan, token), err)
}
func (u *ui) issues(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := issuesPage{Scan: u.service.scanStatus(), Severity: q.Get("severity"), Type: q.Get("type"), Scope: q.Get("scope"), Owner: q.Get("owner")}
	docs, err := u.service.couch.list(r.Context(), "issues")
	if err != nil {
		page.Error = err.Error()
	}
	page.Total = len(docs)
	page.Issues, page.Types, page.Severities, page.Owners = filterIssues(docs, page.Severity, page.Type, page.Scope, page.Owner)
	page.Shown = len(page.Issues)
	if len(page.Issues) > issuesShown {
		page.Issues = page.Issues[:issuesShown]
	}
	u.render(w, r, "issues", "Cluster Health", page)
}
func (u *ui) deleteIssue(w http.ResponseWriter, r *http.Request, id string) {
	doc, err := u.service.couch.get(r.Context(), "issues", id)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	if err = u.service.couch.del(r.Context(), "issues", id, fmt.Sprint(doc["_rev"])); err != nil {
		apiError(w, 409, err)
	}
}

func (u *ui) healthScan(w http.ResponseWriter, r *http.Request) {
	if u.service.scanStatus().Running {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<span class="job running">A health scan is already running.</span>`))
		return
	}
	job := u.service.startJob("Health scan", 2*time.Hour, func(ctx context.Context) error {
		return u.service.runHealthScan(ctx, "manual")
	})
	u.jobAccepted(w, job)
}
func configsByPrefix(ctx context.Context, c *couch, prefix string) ([]map[string]any, error) {
	docs, err := c.list(ctx, "config")
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, x := range docs {
		if strings.HasPrefix(fmt.Sprint(x["id"]), prefix) {
			out = append(out, x)
		}
	}
	return out, nil
}

// metricNamesFromConfig lists the metrics of a configuration's metrics map,
// or of a metrics list of names or {"name": …} objects (database form).
func metricNamesFromConfig(config map[string]any) []string {
	names := []string{}
	switch metrics := config["metrics"].(type) {
	case map[string]any:
		for name := range metrics {
			names = append(names, name)
		}
	case []any:
		for _, m := range metrics {
			if name, ok := m.(string); ok {
				names = append(names, name)
			} else if obj, ok := m.(map[string]any); ok && obj["name"] != nil {
				names = append(names, fmt.Sprint(obj["name"]))
			}
		}
	}
	sort.Strings(names)
	return names
}
func numberInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		i, _ := strconv.ParseInt(fmt.Sprint(v), 10, 64)
		return i
	}
}
func workshopMetrics(metrics map[string]map[string]any, databases []map[string]any) []uiMetric {
	out := sortedMetrics(metrics)
	byName := make(map[string]*uiMetric, len(out))
	for i := range out {
		m := &out[i]
		min, max, factor := defaultIntervals(m.Metadata["rate"])
		m.Min, m.Max, m.Factor = min.String(), max.String(), factor
		byName[m.Name] = m
	}
	for _, db := range databases {
		configured, _ := db["metrics"].(map[string]any)
		for name, raw := range configured {
			metric := byName[name]
			entry, ok := raw.(map[string]any)
			if metric == nil || !ok {
				continue
			}
			metric.Database = fmt.Sprint(db["id"])
			metric.Min = time.Duration(numberInt64(entry["interval_min"])).String()
			metric.Max = time.Duration(numberInt64(entry["interval_max"])).String()
			metric.Factor = numberInt64(entry["interval_factor"])
		}
	}
	return out
}
func (u *ui) workshop(w http.ResponseWriter, r *http.Request) {
	q, source, load, loadID := r.URL.Query().Get("q"), r.URL.Query().Get("source"), r.URL.Query().Get("load"), r.URL.Query().Get("load_id")
	sources, _ := u.sourceList(r.Context())
	dbs, _ := configsByPrefix(r.Context(), u.service.couch, "db-")
	combs, _ := configsByPrefix(r.Context(), u.service.couch, "transformer-")
	page := workshopPage{FromSelection: r.URL.Query().Get("selection") == "1", Query: q, Source: source, Load: load, LoadID: loadID, Sources: sources, Databases: dbs, Combinators: combs, States: map[string]map[string]combinatorStatus{}, StateErrors: map[string]string{}}
	for _, comb := range combs {
		token := fmt.Sprint(comb["id"])
		states, err := u.service.combinatorState(r.Context(), token)
		if err != nil {
			page.StateErrors[token] = err.Error()
		} else if states != nil {
			page.States[token] = states
		}
	}
	u.render(w, r, "workshop", "Metric Workshop", page)
}
func (u *ui) workshopMetricTable(w http.ResponseWriter, r *http.Request) {
	q, source, load, loadID := r.URL.Query().Get("q"), r.URL.Query().Get("source"), r.URL.Query().Get("load"), r.URL.Query().Get("load_id")
	if r.Header.Get("HX-Request") == "true" {
		query := url.Values{}
		if q != "" {
			query.Set("q", q)
		}
		if source != "" {
			query.Set("source", source)
		}
		if load != "" {
			query.Set("load", load)
		}
		if loadID != "" {
			query.Set("load_id", loadID)
		}
		w.Header().Set("HX-Push-Url", "/workshop?"+query.Encode())
	}
	var m map[string]map[string]any
	var err error
	if (load == "database" || load == "transformer") && loadID != "" {
		config, getErr := u.service.couch.get(r.Context(), "config", loadID)
		if getErr != nil {
			apiError(w, 404, getErr)
			return
		}
		m, err = u.service.metricsByNames(r.Context(), metricNamesFromConfig(config))
	} else {
		m, err = u.service.metrics(r.Context(), q, source, 500)
	}
	if err != nil {
		apiError(w, 502, err)
		return
	}
	dbs, _ := configsByPrefix(r.Context(), u.service.couch, "db-")
	u.render(w, r, "workshop_metrics", "Metric Workshop", workshopPage{Query: q, Source: source, Load: load, LoadID: loadID, Metrics: workshopMetrics(m, dbs), Databases: dbs})
}

// workshopSelection shows the metric table for the selected metrics.
func (u *ui) workshopSelection(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	m, err := u.service.metricsByNames(r.Context(), r.Form["metric"])
	if err != nil {
		apiError(w, 502, err)
		return
	}
	dbs, _ := configsByPrefix(r.Context(), u.service.couch, "db-")
	u.render(w, r, "workshop_metrics", "Metric Workshop", workshopPage{Metrics: workshopMetrics(m, dbs), Databases: dbs})
}
func configEntryHash(v any) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (u *ui) combinatorMetric(w http.ResponseWriter, r *http.Request, tail string) {
	parts := strings.SplitN(tail, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		http.NotFound(w, r)
		return
	}
	token, name := parts[0], parts[1]
	doc, err := u.service.couch.get(r.Context(), "config", token)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	metrics, _ := doc["metrics"].(map[string]any)
	entry, exists := metrics[name]
	if r.Method == http.MethodDelete {
		plan, err := u.service.planCombinatorMetric(r.Context(), token, name, nil, nil, r.FormValue("config_hash"), false)
		u.preview(w, r, plan, err)
		return
	}
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	page := combinatorEditorPage{Token: token, Name: name, Existing: exists}
	expression := any(map[string]any{"operation": "sum", "inputs": []any{}})
	if exists {
		page.Hash = configEntryHash(entry)
		if m, ok := entry.(map[string]any); ok {
			if m["expression"] != nil {
				expression = m["expression"]
			}
			if md, ok := m["metadata"].(map[string]any); ok {
				page.Unit, page.Description = stringValue(md["unit"]), stringValue(md["description"])
			}
		}
		if states, err := u.service.combinatorState(r.Context(), token); err == nil && states != nil {
			if st, ok := states[name]; ok {
				page.Status = &st
			}
		}
	}
	b, _ := json.Marshal(expression)
	page.Expression = string(b)
	u.render(w, r, "combinator_editor", "Combinator", page)
}
func (u *ui) saveDatabase(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	entries := []dbEntry{}
	for _, name := range r.Form["metric"] {
		entry, err := newDBEntry(name, r.FormValue("min."+name), r.FormValue("max."+name), r.FormValue("factor."+name))
		if err != nil {
			u.preview(w, r, nil, err)
			return
		}
		entries = append(entries, entry)
	}
	plan, err := u.service.planDatabaseAssign(r.Context(), r.FormValue("database"), entries)
	u.preview(w, r, plan, err)
}
func (u *ui) saveCombinator(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	var expression any
	if err := decodeJSONBytes([]byte(r.FormValue("expression")), &expression); err != nil || expression == nil {
		u.preview(w, r, nil, fmt.Errorf("invalid expression JSON: %v", err))
		return
	}
	metadata := map[string]string{"unit": strings.TrimSpace(r.FormValue("unit")), "description": strings.TrimSpace(r.FormValue("description"))}
	plan, err := u.service.planCombinatorMetric(r.Context(), r.FormValue("combinator"), strings.TrimSpace(r.FormValue("metric")), expression, metadata, r.FormValue("config_hash"), true)
	u.preview(w, r, plan, err)
}

func navigationArea(path string) string {
	switch {
	case strings.HasPrefix(path, "/clients"), strings.HasPrefix(path, "/sources"), strings.HasPrefix(path, "/workshop"):
		return "clients"
	case strings.HasPrefix(path, "/cluster"), strings.HasPrefix(path, "/inbox"), strings.HasPrefix(path, "/rules"):
		return "operations"
	case strings.HasPrefix(path, "/changes"):
		return "changes"
	default:
		return "metrics"
	}
}
func clientURL(token string) string { return "/clients/" + url.PathEscape(token) }
func (u *ui) metricFilters(w http.ResponseWriter, r *http.Request) {
	q := parseCatalogQuery(r.URL.Query())
	key := facetKey(q)
	facets, cached := u.service.facets.get(key)
	var err error
	if !cached {
		issues, _ := u.service.issueNames(r.Context())
		databases := []string{}
		if docs, e := configsByPrefix(r.Context(), u.service.couch, "db-"); e == nil {
			for _, doc := range docs {
				databases = append(databases, fmt.Sprint(doc["id"]))
			}
		}
		if facets, err = u.service.catalogFacets(r.Context(), q, issues, databases); err == nil {
			u.service.facets.put(key, facets)
		}
	}
	facets = append([]catalogFacet(nil), facets...) // the cached slice is shared
	present := map[string]bool{}
	for _, facet := range facets {
		present[facet.Field] = true
	}
	for _, field := range taxonomyFields {
		if !present["f."+field] {
			facets = append(facets, catalogFacet{Field: "f." + field})
		}
	}
	page := metricsPage{catalogQuery: q, Facets: facets}
	if err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "catalog_suggestions", "Filters", page)
}

// scanMetric re-checks one metric and reloads the page the request came from
// so that its issues are current.
func (u *ui) scanMetric(w http.ResponseWriter, r *http.Request, name string) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := u.service.scanMetric(ctx, name); err != nil {
		status := 502
		if errors.Is(err, errMetricScanBusy) {
			status = 409
		}
		apiError(w, status, err)
		return
	}
	target := "/metrics/" + url.PathEscape(name)
	if current, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && current.Path != "" {
		target = current.RequestURI()
	}
	location, _ := json.Marshal(map[string]string{"path": target, "target": "#content", "swap": "innerHTML"})
	w.Header().Set("HX-Location", string(location))
	w.WriteHeader(http.StatusNoContent)
}

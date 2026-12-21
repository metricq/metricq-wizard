package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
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
	Configured, Discovered, Active    bool
	Hostname, Version, MetricQVersion string
	StartingTime, LastSeenTime        string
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
	// FacetsPartial: the search text matched more metrics than the facet
	// counts cover (catalogNameLimit).
	FacetsPartial bool
	// FacetsUnscoped: the manager cannot limit the counts to the search
	// results; they ignore the search text.
	FacetsUnscoped bool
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
	// Panel: rendered in the catalog's side panel; Prefix: the name without
	// its last part, to find its siblings (metric_undeclared).
	Panel  bool
	Prefix string
}

// buttonIcons is the fixed icon set for buttons, always shown before the
// button's text: create, delete, reload, and links that leave the wizard.
// Other actions have no icon (see docs/development/code-structure.md).
var buttonIcons = map[string]string{
	"plus":     "M12 5v14M5 12h14",
	"lock":     "M6 11h12v9H6zM8 11V8a4 4 0 0 1 8 0v3",
	"trash":    "M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3",
	"refresh":  "M20 12a8 8 0 1 1-2.3-5.7M20 4v5h-5",
	"external": "M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5",
}

func buttonIcon(name string) template.HTML {
	path, ok := buttonIcons[name]
	if !ok {
		panic("unknown button icon " + name)
	}
	return template.HTML(`<svg class="btn-icon" viewBox="0 0 24 24" aria-hidden="true"><path d="` + path + `"/></svg>`)
}

func pluralNoun(noun string) string {
	if strings.HasSuffix(noun, "y") {
		return strings.TrimSuffix(noun, "y") + "ies"
	}
	return noun + "s"
}

// facetOption is a filter tab: its query value, label and match count.
type facetOption struct {
	Value, Label string
	Count        int
}

type clientsPage struct {
	Query, Show, Kind string
	// Noun names one listed client (source, database, client).
	Noun  string
	Round *discoveryRound
	// States are the state tabs with the counts of the clients that match
	// the search and type; All is the count of the first tab.
	States       []facetOption
	All          int
	Clients      []uiClient
	Dependencies []dependencyEdge
	// Graph is what the topology graph draws: the edges and their clients.
	Graph           topologyGraph
	DependencyError string
	// DependencyTime is when the last health scan computed the edges.
	DependencyTime time.Time
	// TopologyFilter and TopologyFlow (direct or chain) preset the graph
	// filter from ?client= and ?flow=, so a filtered view can be linked.
	TopologyFilter, TopologyFlow string
}

// dependencyEdge is the data flow from a source (the client that declares
// the metrics) to a consumer (a client with a data queue bound to them).
type dependencyEdge struct {
	Source   string `json:"source"`
	Consumer string `json:"consumer"`
	Count    int    `json:"count"`
	// Rate sums the declared rates (values per second) of the metrics;
	// Unrated counts the metrics without a rate in their metadata.
	Rate    float64 `json:"rate"`
	Unrated int     `json:"unrated"`
}

// topologyNode is a client of the graph with what it declares itself.
type topologyNode struct {
	Token    string  `json:"token"`
	Declared int     `json:"declared"`
	Rate     float64 `json:"rate"`
	// Sent and Received are the data messages per second RabbitMQ measures
	// right now (measured.go), filled per page view; nil if unknown.
	Sent     *float64 `json:"sent,omitempty"`
	Received *float64 `json:"received,omitempty"`
	// Known: a configured or discovered client with a page of its own (not
	// an anonymous consumer).
	Known bool `json:"known"`
}

type topologyGraph struct {
	Nodes []topologyNode   `json:"nodes"`
	Edges []dependencyEdge `json:"edges"`
	// MeasuredError says why the measured message rates are missing.
	MeasuredError string `json:"measured_error,omitempty"`
}

// withMeasured returns a copy of the nodes with the measured message rates.
func withMeasured(nodes []topologyNode, m measuredMessages) []topologyNode {
	out := make([]topologyNode, len(nodes))
	for i, n := range nodes {
		if rate, ok := m.Sent[n.Token]; ok {
			n.Sent = &rate
		}
		if rate, ok := m.Received[n.Token]; ok {
			n.Received = &rate
		}
		out[i] = n
	}
	return out
}

// clientMetricsShown caps the metric lists on a client page; the rest is in
// the catalog.
const clientMetricsShown = 50

// metricLists are the first metrics a client declares and consumes, with
// their totals (ProducedTotal from the catalog, -1 if unknown).
type metricLists struct {
	Token                        string
	Produced, Consumed           []string
	ProducedTotal, ConsumedTotal int
	ProducedError, ConsumedError string
}

// rawConfigPage is the raw JSON editor of a configuration, loaded when its
// fold is opened (configurations can be several MB).
type rawConfigPage struct {
	Token, Action, Target string
	Config                map[string]any
	ConfigHash            string
	// Reconfigure offers "reconfigure afterwards" (the source workbench
	// offers it in the review instead).
	Reconfigure bool
}
type clientPage struct {
	Token                       string
	Config                      map[string]any
	Discovery                   map[string]any
	Produced, Consumed, Backups []string
	ConfigHash                  string
	Active, Missing             bool
	// DB is the prepared configuration of a db-* client, Stored its first page.
	DB     *databaseView
	Stored dbStoredPage
}

// databaseOf prepares a db-* configuration with its bindings.
func (u *ui) databaseOf(ctx context.Context, token string, cfg map[string]any) *databaseView {
	v := newDatabaseView(cfg)
	if consumed, err := u.service.consumedMetrics(ctx, token); err == nil {
		v.markBindings(consumed)
	}
	return v
}

type backupPage struct {
	Token, ID, Kind, ReturnURL, RestoreURL string
	Current, Backup                        map[string]any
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
	Groups                       []issueGroup
	Shown, Total                 int
	Scan                         healthScanState
	Severity, Type, Scope, Owner string
	// Query filters by metric or client name and by source.
	Query             string
	Types, Severities []facetValue
	SeverityCount     map[string]int
	Owners            []issueOwner
	Error             string
}

// With is the URL of the page with the current filters, changed by
// key/value pairs (an empty value removes that filter).
func (p issuesPage) With(pairs ...string) string {
	values := map[string]string{"q": p.Query, "severity": p.Severity, "type": p.Type, "scope": p.Scope, "owner": p.Owner}
	for i := 0; i+1 < len(pairs); i += 2 {
		values[pairs[i]] = pairs[i+1]
	}
	q := url.Values{}
	for k, v := range values {
		if v != "" {
			q.Set(k, v)
		}
	}
	if len(q) == 0 {
		return "/problems"
	}
	return "/problems?" + q.Encode()
}

// issueGroup collects the issues of one type and severity, so that the
// explanation is shown once for all affected metrics or clients.
type issueGroup struct {
	Type, Severity         string
	Title, Meaning, Action string
	Count                  int
	Items                  []issueRow
	More                   int
	// Finding is set when all issues of a group (at least two) have the same
	// finding; it is then shown once in the explanation, not in every row.
	Finding string
}

type issueRow struct {
	Doc              map[string]any
	ID, Scope, Owner string
	Client           bool
	Finding, Since   string
}

const issueGroupShown = 15

// groupIssues groups sorted issues by type and severity; all lists every
// issue of a group (when the page is filtered to one type).
func groupIssues(docs []map[string]any, all bool) []issueGroup {
	groups := []issueGroup{}
	for _, d := range docs {
		kind, severity := fmt.Sprint(d["type"]), fmt.Sprint(d["severity"])
		e := explainIssue(d)
		if len(groups) == 0 || groups[len(groups)-1].Type != kind || groups[len(groups)-1].Severity != severity {
			groups = append(groups, issueGroup{Type: kind, Severity: severity, Title: e.Title, Meaning: e.Meaning, Action: e.Action, Finding: e.Finding})
		}
		g := &groups[len(groups)-1]
		g.Count++
		if g.Finding != e.Finding {
			g.Finding = ""
		}
		if !all && len(g.Items) >= issueGroupShown {
			g.More++
			continue
		}
		since := ""
		if v, ok := d["first_seen"]; ok && v != nil {
			if t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(v)); err == nil {
				since = strings.TrimSuffix(agoText(time.Since(t)), " ago")
			}
		}
		g.Items = append(g.Items, issueRow{Doc: d, ID: fmt.Sprint(d["id"]), Scope: fmt.Sprint(d["scope"]), Owner: issueOwnerName(d),
			Client: d["scope_type"] == "client", Finding: e.Finding, Since: since})
	}
	for i := range groups {
		if groups[i].Count < 2 {
			groups[i].Finding = ""
		}
	}
	return groups
}

// workshopLoadLimit is how many metrics Store metrics loads from a source or
// database at once.
const workshopLoadLimit = 2000

type workshopPage struct {
	FromSelection               bool
	Query, Source, Load, LoadID string
	// LoadedOf is the number of metrics the loaded source or database has
	// when only the first workshopLoadLimit were loaded; 0 if all were.
	LoadedOf                        int
	Metrics                         []uiMetric
	Sources, Databases, Combinators []map[string]any
}

// Storable counts the loaded metrics that can still be assigned to a
// database; Stored those that are already persisted.
func (p workshopPage) Storable() int { return len(p.Metrics) - p.Stored() }
func (p workshopPage) Stored() int {
	n := 0
	for _, m := range p.Metrics {
		if m.Metadata["historic"] == true {
			n++
		}
	}
	return n
}

// expressionSummary describes a combinator expression in a few words.
func expressionSummary(expression any) string {
	e, ok := expression.(map[string]any)
	if !ok {
		return valueText(expression)
	}
	op := valueText(e["operation"])
	inputs := uniqueStrings(expressionInputs(expression))
	switch op {
	case "sum", "min", "max":
		names := map[string]string{"sum": "sum", "min": "minimum", "max": "maximum"}
		return fmt.Sprintf("%s of %d metrics", names[op], len(inputs))
	case "throttle":
		return "throttled " + strings.Join(inputs, ", ")
	case "+", "-", "*", "/":
		left, right := valueText(e["left"]), valueText(e["right"])
		if _, ok := e["left"].(map[string]any); ok {
			left = "(" + expressionSummary(e["left"]) + ")"
		}
		if _, ok := e["right"].(map[string]any); ok {
			right = "(" + expressionSummary(e["right"]) + ")"
		}
		return left + " " + op + " " + right
	}
	return op
}

type combinatorEditorPage struct {
	Token, Name, Expression, Hash string
	Existing                      bool
	Unit, Description             string
	Status                        *combinatorStatus
}

func newUI(service *service, assets *staticAssets) (*ui, error) {
	files := assets.files
	funcs := template.FuncMap{
		"asset": assets.url,
		"build": func() string { return assets.build },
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
		"json":       func(v any) string { b, _ := json.Marshal(v); return string(b) },
		"jsonPretty": func(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) },
		"urlquery":   url.QueryEscape,
		"hasKey":     func(m map[string]any, key string) bool { _, ok := m[key]; return ok },
		"hash":       func(v any) string { return configEntryHash(v) },
		"minus":      func(a, b int) int { return a - b },
		"hasPrefix":  strings.HasPrefix,
		"hasSuffix":  strings.HasSuffix,
		"hzText":     hzText,
		"when": func(v string) string {
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				return t.Local().Format("2006-01-02 15:04:05")
			}
			return v
		},
		// "undecided" is where new metrics wait to be stored or marked live-only
		"historyOptions":    func() []selectOption { return historyOptions },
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
		"sourceItem":   sourceItemURL,
		"navItem":      navItem,
		"exprSummary":  expressionSummary,
		"severityList": func() []string { return []string{"", "error", "warning", "info"} },
		"healthURL": func(severity, issueType, scope, owner string) string {
			q := url.Values{}
			for k, v := range map[string]string{"severity": severity, "type": issueType, "scope": scope, "owner": owner} {
				if v != "" {
					q.Set(k, v)
				}
			}
			if len(q) == 0 {
				return "/problems"
			}
			return "/problems?" + q.Encode()
		},
		"plural": pluralNoun,
		// counted is "1 source" or "7 sources".
		"icon":         buttonIcon,
		"metricqFacet": metricqFacet,
		"counted": func(n int, noun string) string {
			if n == 1 {
				return "1 " + noun
			}
			return strconv.Itoa(n) + " " + pluralNoun(noun)
		},
		"since": func(t time.Time) string { return strings.TrimSuffix(agoText(time.Since(t)), " ago") },
		"title": func(s string) string {
			if s == "" {
				return s
			}
			return strings.ToUpper(s[:1]) + s[1:]
		},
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
	if err := u.templates.ExecuteTemplate(w, "base", uiPage{Title: title, WebviewURL: u.service.cfg.WebviewURL, CodexURL: u.service.cfg.CodexURL, Body: template.HTML(body.String())}); err != nil {
		apiError(w, 500, err)
	}
}

func (u *ui) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSuffix(r.URL.Path, "/")
	switch {
	case p == "" && r.Method == http.MethodGet:
		u.overview(w, r)
	case (p == "/problems" || p == "/cluster/health") && r.Method == http.MethodGet:
		u.issues(w, r)
	case p == "/combined" && r.Method == http.MethodGet:
		u.combined(w, r)
	case strings.HasPrefix(p, "/combined/") && r.Method == http.MethodGet:
		u.combinedMetrics(w, r, strings.TrimPrefix(p, "/combined/"))
	case p == "/nav/counts" && r.Method == http.MethodGet:
		u.navCounts(w, r)
	case p == "/search/quick" && r.Method == http.MethodGet:
		u.quickSearch(w, r)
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
	case p == "/selection" && r.Method == http.MethodGet:
		u.selectionPage(w, r)
	case p == "/selection/metrics" && r.Method == http.MethodPost:
		u.selectionMetrics(w, r)
	case p == "/workshop/database" && r.Method == http.MethodPost:
		u.saveDatabase(w, r)
	case p == "/workshop/combinator" && r.Method == http.MethodPut:
		u.saveCombinator(w, r)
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
	case job.Label == "Health scan" && (current.Path == "/" || current.Path == "/problems" || current.Path == "/cluster/health"):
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
	back := metricBack(r.URL.Query().Get("back"))
	if errors.Is(err, errMetricNotDeclared) {
		// a page, not an error: links from source configurations lead to
		// metrics the source has not declared (yet); htmx swaps only 2xx
		if r.Header.Get("HX-Request") != "true" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
		}
		page := metricPage{Name: name, Back: back, Panel: r.URL.Query().Get("panel") == "1"}
		if i := strings.LastIndex(name, "."); i > 0 {
			page.Prefix = name[:i]
		}
		u.render(w, r, "metric_undeclared", name, page)
		return
	}
	if err != nil {
		apiError(w, 502, err)
		return
	}
	source, _ := metricSource(m)
	if r.URL.Query().Get("panel") == "1" {
		u.render(w, r, "metric_inspector", name, metricPage{Name: name, Source: source, Metadata: m, Back: back})
		return
	}
	issues := []map[string]any{}
	if docs, e := u.service.openIssues(r.Context()); e == nil {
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
	// only the type of each configuration, not the (large) configurations
	docs, err := u.service.couch.listFields(ctx, "config", "type")
	if err != nil {
		return nil, nil, err
	}
	discovered, _ := u.service.discoveredClients(ctx)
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
	for token, x := range discovered {
		c := get(token)
		value := func(key string) string {
			if x[key] == nil {
				return ""
			}
			return fmt.Sprint(x[key])
		}
		c.Discovered = true
		c.Hostname, c.Version, c.MetricQVersion = value("hostname"), value("version"), value("metricqVersion")
		c.StartingTime, c.LastSeenTime = value("startingTime"), value("lastseen")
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
	page.Noun = map[string]string{"source": "source", "db": "database", "transformer": "transformer", "sink": "sink"}[page.Kind]
	if page.Noun == "" {
		page.Noun = "client"
	}
	page.States = []facetOption{{Value: "", Label: "All"}, {Value: "answering", Label: "Answering"}, {Value: "silent", Label: "Not answering"}, {Value: "unconfigured", Label: "No configuration"}}
	inState := func(x uiClient, state string) bool {
		switch state {
		case "answering":
			return x.Active
		case "silent":
			return x.Configured && !x.Active
		case "unconfigured":
			return !x.Configured
		}
		return true
	}
	for _, x := range all {
		if q != "" && !strings.Contains(strings.ToLower(x.ID), q) || page.Kind != "" && !strings.HasPrefix(x.ID, page.Kind+"-") {
			continue
		}
		for i := range page.States {
			if inState(x, page.States[i].Value) {
				page.States[i].Count++
			}
		}
		if inState(x, show) {
			page.Clients = append(page.Clients, x)
		}
	}
	page.All = page.States[0].Count
	if r.Header.Get("HX-Target") == "client-results" {
		u.render(w, r, "client_results", "Clients", page)
	} else {
		title := map[string]string{"source": "Sources", "db": "Databases"}[page.Kind]
		if title == "" {
			title = "Clients"
		}
		u.render(w, r, "clients", title, page)
	}
}
func (u *ui) clientDependencies(w http.ResponseWriter, r *http.Request) {
	t := &u.service.topology
	t.mu.Lock()
	page := clientsPage{Dependencies: t.edges, Graph: topologyGraph{Nodes: t.nodes, Edges: t.edges}, DependencyError: t.err, DependencyTime: t.at,
		TopologyFilter: r.URL.Query().Get("client"), TopologyFlow: r.URL.Query().Get("flow")}
	t.mu.Unlock()
	if page.DependencyTime.IsZero() && page.DependencyError == "" {
		page.DependencyError = "The topology is computed by the health scan, the first one a minute after the wizard starts (or Problems → Scan now)."
	}
	if len(page.Graph.Nodes) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		measured, err := func() (measuredMessages, error) {
			tokens, err := u.service.knownClientTokens(ctx)
			if err != nil {
				return measuredMessages{}, err
			}
			return u.service.measuredMessageRates(ctx, tokens)
		}()
		cancel()
		if err != nil {
			page.Graph.MeasuredError = "Measured message rates unavailable: " + err.Error()
		} else {
			page.Graph.Nodes = withMeasured(page.Graph.Nodes, measured)
		}
	}
	u.render(w, r, "client_dependencies", "Dependencies", page)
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

// topologyState holds the client dependency edges, computed by the health
// scan, which reads all metadata anyway; computing them per page view would
// read hundreds of thousands of metadata documents each time.
type topologyState struct {
	mu    sync.Mutex
	edges []dependencyEdge
	nodes []topologyNode
	at    time.Time
	err   string
}

// updateTopology computes the graph from the metric → source and metric →
// rate maps of a scan.
func (s *service) updateTopology(ctx context.Context, sources map[string]string, rates map[string]float64) {
	graph, err := func() (topologyGraph, error) {
		bindings, err := s.rabbitBindings(ctx)
		if err != nil {
			return topologyGraph{}, fmt.Errorf("RabbitMQ bindings: %w", err)
		}
		tokens, err := s.knownClientTokens(ctx)
		if err != nil {
			return topologyGraph{}, err
		}
		edges := buildDependencyEdges(sources, rates, bindings, tokens)
		return topologyGraph{Edges: edges, Nodes: buildTopologyNodes(edges, sources, rates, tokens)}, nil
	}()
	s.topology.mu.Lock()
	defer s.topology.mu.Unlock()
	if err != nil {
		s.topology.err = err.Error()
		return
	}
	s.topology.edges, s.topology.nodes, s.topology.at, s.topology.err = graph.Edges, graph.Nodes, time.Now(), ""
}

// buildTopologyNodes lists the clients of the edges with the number and
// summed rate of the metrics each declares.
func buildTopologyNodes(edges []dependencyEdge, sources map[string]string, rates map[string]float64, tokens []string) []topologyNode {
	known := map[string]bool{}
	for _, token := range tokens {
		known[token] = true
	}
	nodes := map[string]*topologyNode{}
	add := func(token string) {
		if nodes[token] == nil {
			nodes[token] = &topologyNode{Token: token, Known: known[token]}
		}
	}
	for _, e := range edges {
		add(e.Source)
		add(e.Consumer)
	}
	for metric, source := range sources {
		if n := nodes[source]; n != nil {
			n.Declared++
			n.Rate += rates[metric]
		}
	}
	out := make([]topologyNode, 0, len(nodes))
	for _, token := range sortedKeys(nodes) {
		out = append(out, *nodes[token])
	}
	return out
}

// buildDependencyEdges counts per (source, consumer) the metrics of the
// source bound to a data queue of the consumer and sums their rates;
// sources maps metric → source, rates metric → values per second.
func buildDependencyEdges(sources map[string]string, rates map[string]float64, bindings []rabbitBinding, tokens []string) []dependencyEdge {
	clientSet := map[string]bool{}
	for _, token := range tokens {
		clientSet[token] = true
	}
	tokens = append([]string(nil), tokens...)
	sort.Slice(tokens, func(i, j int) bool { return len(tokens[i]) > len(tokens[j]) })
	edges := map[[2]string]*dependencyEdge{}
	resolve := consumerResolver(tokens)
	for _, binding := range bindings {
		source := sources[binding.RoutingKey]
		if source == "" || !clientSet[source] {
			continue
		}
		consumer, _ := resolve(binding.Destination)
		if consumer == "" {
			continue
		}
		key := [2]string{source, consumer}
		e := edges[key]
		if e == nil {
			e = &dependencyEdge{Source: source, Consumer: consumer}
			edges[key] = e
		}
		e.Count++
		if rate := rates[binding.RoutingKey]; rate > 0 {
			e.Rate += rate
		} else {
			e.Unrated++
		}
	}
	out := make([]dependencyEdge, 0, len(edges))
	for _, e := range edges {
		out = append(out, *e)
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
		if cfg != nil && hasWorkbench(token, cfg) {
			u.source(w, r, rest)
			return
		}
		discovery := map[string]any{}
		if doc := u.service.discoveredClient(r.Context(), token); doc != nil {
			discovery = doc
		}
		if cfg == nil && len(discovery) == 0 {
			apiError(w, 404, fmt.Errorf("client %s has neither a configuration nor discovery data", token))
			return
		}
		backups, _ := u.backups(r.Context(), token)
		page := clientPage{Token: token, Config: cfg, Missing: cfg == nil, Discovery: discovery, Backups: backups, ConfigHash: configEntryHash(cfg), Active: u.answering(r.Context(), token)}
		if cfg != nil && strings.HasPrefix(token, "db-") {
			page.DB = u.databaseOf(r.Context(), token, cfg)
			page.Stored = page.DB.page(token, "", false, 0)
		}
		u.render(w, r, "client_detail", token, page)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodDelete {
		u.deleteClient(w, r, token)
		return
	}
	if len(parts) == 2 && parts[1] == "stored" && r.Method == http.MethodGet {
		cfg, _, err := u.service.loadDoc(r.Context(), "config", token)
		if err != nil || cfg == nil {
			apiError(w, 404, fmt.Errorf("%s has no configuration", token))
			return
		}
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		u.render(w, r, "db_stored", token, u.databaseOf(r.Context(), token, cfg).page(token, q.Get("q"), q.Get("unbound") == "1", offset))
		return
	}
	if len(parts) == 2 && parts[1] == "settings" && r.Method == http.MethodPost {
		_ = r.ParseForm()
		plan, err := u.service.planConfigEdit(r.Context(), token, "edit-config", "Change settings of "+token, func(cfg map[string]any) error {
			if err := checkHash(r.FormValue("config_hash"), cfg, "configuration"); err != nil {
				return err
			}
			return applyFields(cfg, dbSettingsFields(cfg), r.Form)
		})
		u.preview(w, r, withReturn(plan, clientURL(token)), err)
		return
	}
	if len(parts) > 1 && parts[1] == "metrics" && r.Method == http.MethodGet {
		lists := metricLists{Token: token, ProducedTotal: -1}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			// the metrics whose metadata names this client as source
			q := catalogQuery{History: catalogHistoryAll, Filter: map[string]string{"source": token}}
			result, err := u.service.catalogPage(r.Context(), q, nil, clientMetricsShown)
			if err != nil {
				lists.ProducedError = err.Error()
				return
			}
			for _, m := range result.Metrics {
				lists.Produced = append(lists.Produced, m.Name)
			}
			if result.Exact {
				lists.ProducedTotal = result.Total
			}
		}()
		go func() {
			defer wg.Done()
			consumed, err := u.service.consumedMetrics(r.Context(), token)
			if err != nil {
				lists.ConsumedError = err.Error()
				return
			}
			lists.ConsumedTotal = len(consumed)
			lists.Consumed = consumed[:min(len(consumed), clientMetricsShown)]
		}()
		wg.Wait()
		u.render(w, r, "metric_lists", token, lists)
		return
	}
	if len(parts) == 2 && parts[1] == "config" && r.Method == http.MethodGet {
		cfg, _, err := u.service.loadDoc(r.Context(), "config", token)
		if err != nil || cfg == nil {
			apiError(w, 404, fmt.Errorf("%s has no configuration", token))
			return
		}
		page := rawConfigPage{Token: token, Config: cfg, ConfigHash: configEntryHash(cfg), Action: clientURL(token) + "/config", Reconfigure: true}
		if r.URL.Query().Get("form") == "source" {
			page.Action, page.Target, page.Reconfigure = "/sources/"+url.PathEscape(token)+"/config", "#source-message", false
		}
		u.render(w, r, "raw_config", token, page)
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
	return u.service.backupIDs(ctx, token)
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
	docs, err := u.service.couch.listFields(ctx, "config", "type")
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
func (u *ui) source(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(rest, "/")
	token := parts[0]
	if pluginRouteFor(parts) {
		u.sourcePluginRoute(w, r, token, parts[1:])
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		u.sourceWorkbenchPage(w, r, token)
		return
	}
	if len(parts) > 1 && parts[1] == "config" && r.Method == http.MethodPut {
		u.saveRawConfig(w, r, token)
		return
	}
	if len(parts) == 2 && parts[1] == "declared" && r.Method == http.MethodGet {
		u.sourceDeclared(w, r, token)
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
func (u *ui) issues(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := issuesPage{Scan: u.service.scanStatus(), Severity: q.Get("severity"), Type: q.Get("type"), Scope: q.Get("scope"), Owner: q.Get("owner"), Query: strings.TrimSpace(q.Get("q")), SeverityCount: map[string]int{}}
	docs, err := u.service.openIssues(r.Context())
	if err != nil {
		page.Error = err.Error()
	}
	if page.Query != "" {
		needle := strings.ToLower(page.Query)
		matching := []map[string]any{}
		for _, d := range docs {
			if strings.Contains(strings.ToLower(fmt.Sprint(d["scope"])), needle) || strings.Contains(strings.ToLower(issueOwnerName(d)), needle) {
				matching = append(matching, d)
			}
		}
		docs = matching
	}
	page.Total = len(docs)
	page.Issues, page.Types, page.Severities, page.Owners = filterIssues(docs, page.Severity, page.Type, page.Scope, page.Owner)
	page.Shown = len(page.Issues)
	if len(page.Issues) > issuesShown {
		page.Issues = page.Issues[:issuesShown]
	}
	page.Groups = groupIssues(page.Issues, page.Type != "")
	for _, s := range page.Severities {
		page.SeverityCount[s.Value] = s.Count
		page.SeverityCount[""] += s.Count
	}
	u.render(w, r, "issues", "Problems", page)
}
func (u *ui) deleteIssue(w http.ResponseWriter, r *http.Request, id string) {
	if found, err := u.service.dismissIssue(r.Context(), id); err != nil {
		apiError(w, map[bool]int{false: 404, true: 409}[found], err)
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
	return c.listPrefix(ctx, "config", prefix)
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
		m.Min, m.Max, m.Factor = intervalText(int64(min)), intervalText(int64(max)), factor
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
			metric.Min = intervalText(numberInt64(entry["interval_min"]))
			metric.Max = intervalText(numberInt64(entry["interval_max"]))
			metric.Factor = numberInt64(entry["interval_factor"])
		}
	}
	return out
}
func (u *ui) workshop(w http.ResponseWriter, r *http.Request) {
	q, source, load, loadID := r.URL.Query().Get("q"), r.URL.Query().Get("source"), r.URL.Query().Get("load"), r.URL.Query().Get("load_id")
	sources, _ := u.sourceList(r.Context())
	dbs, _, _ := u.service.databaseConfigs(r.Context())
	combs, _ := configsByPrefix(r.Context(), u.service.couch, "transformer-")
	page := workshopPage{FromSelection: r.URL.Query().Get("selection") == "1", Query: q, Source: source, Load: load, LoadID: loadID, Sources: sources, Databases: dbs, Combinators: combs}
	u.render(w, r, "workshop", "Store metrics", page)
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
	page := workshopPage{Query: q, Source: source, Load: load, LoadID: loadID}
	// loadNames fetches the metadata of at most workshopLoadLimit names:
	// every row is a form row, a database or source may have tens of
	// thousands of metrics.
	loadNames := func(names []string) {
		sort.Strings(names)
		if len(names) > workshopLoadLimit {
			page.LoadedOf = len(names)
			names = names[:workshopLoadLimit]
		}
		m, err = u.service.metricsByNames(r.Context(), names)
	}
	if (load == "database" || load == "transformer") && loadID != "" {
		config, getErr := u.service.couch.get(r.Context(), "config", loadID)
		if getErr != nil {
			apiError(w, 404, getErr)
			return
		}
		loadNames(metricNamesFromConfig(config))
	} else if load == "source" && loadID != "" {
		var names []string
		names, err = u.service.catalogNames(r.Context(), parseCatalogQuery(url.Values{"f.source": {loadID}}))
		if err == nil {
			loadNames(names)
		}
	} else {
		m, err = u.service.metrics(r.Context(), q, source, 500)
	}
	if err != nil {
		apiError(w, 502, err)
		return
	}
	page.Databases, _, _ = u.service.databaseConfigs(r.Context())
	page.Metrics = workshopMetrics(m, page.Databases)
	u.render(w, r, "workshop_metrics", "Metric Workshop", page)
}

// workshopSelection shows the metric table for the selected metrics.
func (u *ui) workshopSelection(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	m, err := u.service.metricsByNames(r.Context(), r.Form["metric"])
	if err != nil {
		apiError(w, 502, err)
		return
	}
	dbs, _, _ := u.service.databaseConfigs(r.Context())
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

func clientURL(token string) string { return "/clients/" + url.PathEscape(token) }
func (u *ui) metricFilters(w http.ResponseWriter, r *http.Request) {
	q := parseCatalogQuery(r.URL.Query())
	key := facetKey(q)
	result, cached := u.service.facets.get(key)
	var err error
	if !cached {
		issues, _ := u.service.issueNames(r.Context())
		databases := []string{}
		if ids, e := u.service.couch.ids(r.Context(), "config", "db-"); e == nil {
			databases = ids
		}
		var names []string
		exact := true
		if names, exact, err = u.service.catalogSearchNames(r.Context(), q); err == nil {
			if result, err = u.service.catalogFacets(r.Context(), q, issues, databases, names); err == nil {
				result.Partial = !exact && !result.Unscoped
				u.service.facets.put(key, result)
			}
		}
	}
	facets := append([]catalogFacet(nil), result.Facets...) // the cached slice is shared
	present := map[string]bool{}
	for _, facet := range facets {
		present[facet.Field] = true
	}
	for _, field := range taxonomyFields {
		if !present["f."+field] {
			facets = append(facets, catalogFacet{Field: "f." + field})
		}
	}
	page := metricsPage{catalogQuery: q, Facets: facets, FacetsPartial: result.Partial, FacetsUnscoped: result.Unscoped}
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

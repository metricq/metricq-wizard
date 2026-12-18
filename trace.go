package main

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"
)

// The metric trace follows a metric through the dependency graph: upstream
// to what it is computed from (combinator inputs, then the producing source)
// and downstream to what is built on it (combined metrics and the clients
// consuming it), each node with the problems that explain missing data.

const (
	traceMaxDepth = 8
	traceMaxNodes = 150
	// traceFoldAbove: with more children, those without problems are folded
	// (a combined metric over hundreds of inputs shows the broken ones).
	traceFoldAbove = 6
	// traceCauseLimit caps the likely causes listed above the trees.
	traceCauseLimit = 5
	// traceValueTimeout bounds the one last-value request of the trace.
	traceValueTimeout = 5 * time.Second
)

// traceRelevantIssue lists the health issues that can explain missing or
// wrong data; metadata issues (description, taxonomy, name) do not and stay
// on the metric page.
var traceRelevantIssue = map[string]bool{
	"timeout": true, "errored": true, "no_value": true, "stale": true,
	"serious_clock_error": true, "rate_mismatch": true, "infinite": true,
	"combinator_no_worker": true, "combinator_error": true, "combinator_backlog": true,
	"not_answering": true, "never_discovered": true, "reconfigure_failed": true, "backlog": true,
}

type traceProblem struct {
	Level string // "error" or "warning"
	Text  string
}

type traceNode struct {
	Name     string
	Declared bool
	Metadata map[string]any
	Source   string // producing client of a plain metric
	Via      string // transformer that derives the metric
	Problems []traceProblem
	// Consumers are clients that consume the metric directly (downstream).
	Consumers []string
	Children  []*traceNode
	// Quiet are children without problems in their subtree, folded when
	// there are many (see fold).
	Quiet []*traceNode
	// Repeat: shown elsewhere in this trace, not expanded again.
	Repeat bool
	// Cut: not expanded because of the depth or size limit.
	Cut bool
}

type derivedMetric struct {
	Token  string
	Inputs []string
}

type traceGraph struct {
	derived   map[string]derivedMetric
	usedBy    map[string][]string
	consumers map[string][]string
	wildcard  []string
	issues    map[string][]issueRef
	clients   map[string]uiClient
	workers   map[string]map[string]combinatorStatus
	workerErr map[string]string
	nodes     int
	// fetch reads metric metadata, workerState the gombinator worker states
	// of a transformer; both are replaced in tests.
	fetch       func(ctx context.Context, names []string) map[string]map[string]any
	workerState func(ctx context.Context, token string) (map[string]combinatorStatus, error)
}

type issueRef struct {
	Type, Severity string
	Doc            map[string]any
}

// loadTraceGraph reads everything the trace needs once: combinator
// definitions, RabbitMQ bindings, health issues and client states.
func (u *ui) loadTraceGraph(ctx context.Context) (*traceGraph, error) {
	g := &traceGraph{
		derived: map[string]derivedMetric{}, usedBy: map[string][]string{}, consumers: map[string][]string{},
		issues: map[string][]issueRef{}, clients: map[string]uiClient{},
		workers: map[string]map[string]combinatorStatus{}, workerErr: map[string]string{},
		workerState: u.service.combinatorState,
		fetch: func(ctx context.Context, names []string) map[string]map[string]any {
			found, err := u.service.metricsByNames(ctx, names)
			if err != nil || found == nil {
				return map[string]map[string]any{}
			}
			return found
		},
	}
	transformers, err := configsByPrefix(ctx, u.service.couch, "transformer-")
	if err != nil {
		return nil, err
	}
	for _, doc := range transformers {
		token := fmt.Sprint(doc["id"])
		metrics, _ := doc["metrics"].(map[string]any)
		for name, raw := range metrics {
			entry, _ := raw.(map[string]any)
			expression, ok := entry["expression"]
			if !ok {
				continue
			}
			inputs := uniqueStrings(expressionInputs(expression))
			g.derived[name] = derivedMetric{Token: token, Inputs: inputs}
			for _, input := range inputs {
				g.usedBy[input] = append(g.usedBy[input], name)
			}
		}
	}
	for input := range g.usedBy {
		sort.Strings(g.usedBy[input])
	}
	if clients, _, err := u.clientList(ctx); err == nil {
		for _, c := range clients {
			g.clients[c.ID] = c
		}
	}
	if docs, err := u.service.openIssues(ctx); err == nil {
		for _, doc := range docs {
			if doc["scope_type"] == "metric" {
				name := fmt.Sprint(doc["scope"])
				g.issues[name] = append(g.issues[name], issueRef{fmt.Sprint(doc["type"]), fmt.Sprint(doc["severity"]), doc})
			}
		}
	}
	if rows, err := u.service.rabbitBindings(ctx); err == nil {
		tokens, _ := u.service.knownClientTokens(ctx)
		for _, row := range rows {
			token, ok := resolveConsumerToken(row.Destination, tokens)
			if !ok {
				continue
			}
			if row.RoutingKey == "#" {
				g.wildcard = append(g.wildcard, token)
			} else if row.RoutingKey != "" {
				g.consumers[row.RoutingKey] = append(g.consumers[row.RoutingKey], token)
			}
		}
	}
	return g, nil
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// worker returns the gombinator worker state of a combined metric, or nil
// when the transformer exposes none.
func (g *traceGraph) worker(ctx context.Context, token, metric string) (*combinatorStatus, bool) {
	states, loaded := g.workers[token]
	if !loaded {
		var err error
		states, err = g.workerState(ctx, token)
		if err != nil {
			g.workerErr[token] = err.Error()
		}
		g.workers[token] = states
	}
	if states == nil {
		return nil, false
	}
	state, ok := states[metric]
	if !ok {
		return nil, true
	}
	return &state, true
}

// diagnose lists why a node may not deliver data.
func (g *traceGraph) diagnose(ctx context.Context, n *traceNode) {
	add := func(level, format string, args ...any) {
		n.Problems = append(n.Problems, traceProblem{level, fmt.Sprintf(format, args...)})
	}
	client := func(token string) (uiClient, bool) { c, ok := g.clients[token]; return c, ok }
	switch {
	case n.Via != "":
		if !n.Declared {
			add("error", "Configured in %s, but no client declares it: the combinator was not reconfigured or is not running.", n.Via)
		}
		state, hasState := g.worker(ctx, n.Via, n.Name)
		// a worker reporting its state proves the combinator runs, whatever
		// discovery says (not every combinator answers discovery)
		working := hasState && state != nil && state.LastError == ""
		if c, ok := client(n.Via); !ok {
			add("warning", "%s is not a known client.", n.Via)
		} else if !c.Active && working {
			add("warning", "%s does not answer discovery, but its worker for this metric runs.", n.Via)
		} else if !c.Active {
			add("error", "%s does not answer discovery.", n.Via)
		}
		if hasState {
			switch {
			case state == nil:
				add("error", "%s runs no worker for this metric (not reconfigured yet?).", n.Via)
			case state.LastError != "":
				add("error", "Worker error: %s", state.LastError)
			case len(state.WaitingFor) > 0:
				add("warning", "Worker waits for data of: %s.", strings.Join(state.WaitingFor, ", "))
			}
		}
	case !n.Declared:
		add("error", "No metadata: no client declares this metric and no combinator produces it.")
	case n.Source == "":
		add("warning", "The metadata names no source.")
	default:
		if c, ok := client(n.Source); !ok {
			add("warning", "Source %s is not a known client.", n.Source)
		} else if !c.Active {
			add("error", "Source %s does not answer discovery.", n.Source)
		}
	}
	for _, issue := range g.issues[n.Name] {
		if !traceRelevantIssue[issue.Type] {
			continue
		}
		level := "warning"
		if issue.Severity == "error" {
			level = "error"
		}
		e := explainIssue(issue.Doc)
		add(level, "%s: %s", e.Title, e.Finding)
	}
}

func (g *traceGraph) newNode(ctx context.Context, name string, metadata map[string]any) *traceNode {
	g.nodes++
	n := &traceNode{Name: name, Metadata: metadata, Declared: metadata != nil}
	n.Source, _ = metricSource(metadata)
	n.Via = g.derived[name].Token
	g.diagnose(ctx, n)
	return n
}

// upstream builds the tree of what a metric is computed from.
func (g *traceGraph) upstream(ctx context.Context, name string, metadata map[string]any, depth int, seen map[string]bool) *traceNode {
	n := g.newNode(ctx, name, metadata)
	seen[name] = true
	inputs := g.derived[name].Inputs
	if len(inputs) == 0 {
		return n
	}
	if depth >= traceMaxDepth || g.nodes >= traceMaxNodes {
		n.Cut = true
		return n
	}
	meta := g.fetch(ctx, inputs)
	for _, input := range inputs {
		if seen[input] {
			n.Children = append(n.Children, &traceNode{Name: input, Declared: meta[input] != nil, Repeat: true})
			continue
		}
		n.Children = append(n.Children, g.upstream(ctx, input, meta[input], depth+1, seen))
	}
	return n
}

// downstream builds the tree of what is built on a metric.
func (g *traceGraph) downstream(ctx context.Context, name string, metadata map[string]any, depth int, seen map[string]bool) *traceNode {
	n := g.newNode(ctx, name, metadata)
	seen[name] = true
	users := g.usedBy[name]
	derivedBy := map[string]bool{}
	for _, user := range users {
		derivedBy[g.derived[user].Token] = true
	}
	consumers := append(append([]string{}, g.consumers[name]...), g.wildcard...)
	sort.Strings(consumers)
	for _, c := range uniqueStrings(consumers) {
		if !derivedBy[c] { // combinators are shown through the metrics they derive
			n.Consumers = append(n.Consumers, c)
		}
	}
	if len(users) == 0 {
		return n
	}
	if depth >= traceMaxDepth || g.nodes >= traceMaxNodes {
		n.Cut = true
		return n
	}
	meta := g.fetch(ctx, users)
	for _, user := range users {
		if seen[user] {
			n.Children = append(n.Children, &traceNode{Name: user, Declared: meta[user] != nil, Repeat: true})
			continue
		}
		n.Children = append(n.Children, g.downstream(ctx, user, meta[user], depth+1, seen))
	}
	return n
}

// errors returns the number of nodes with errors in the tree.
func (n *traceNode) errors() int {
	total := 0
	for _, p := range n.Problems {
		if p.Level == "error" {
			total++
			break
		}
	}
	for _, c := range n.Children {
		total += c.errors()
	}
	for _, c := range n.Quiet {
		total += c.errors()
	}
	return total
}

// troubled reports whether the node or anything below it has a problem.
func (n *traceNode) troubled() bool {
	if len(n.Problems) > 0 || !n.Declared && !n.Repeat {
		return true
	}
	for _, c := range n.Children {
		if c.troubled() {
			return true
		}
	}
	return false
}

// fold moves children without problems into Quiet when a node has more than
// traceFoldAbove of them, keeping the troubled ones in view.
func (n *traceNode) fold() {
	for _, c := range n.Children {
		c.fold()
	}
	if len(n.Children) <= traceFoldAbove {
		return
	}
	shown := []*traceNode{}
	for _, c := range n.Children {
		if c.troubled() {
			shown = append(shown, c)
		} else {
			n.Quiet = append(n.Quiet, c)
		}
	}
	n.Children = shown
}

// traceCause is a node with an error that may explain missing data.
type traceCause struct {
	Name, Text string
}

// causes lists the errors in the tree, deepest first: upstream, the node
// furthest from the metric is usually where the data stops.
func (n *traceNode) causes() []traceCause {
	var out []traceCause
	var walk func(*traceNode, int)
	type found struct {
		c     traceCause
		depth int
	}
	all := []found{}
	walk = func(m *traceNode, depth int) {
		for _, p := range m.Problems {
			if p.Level == "error" {
				all = append(all, found{traceCause{m.Name, p.Text}, depth})
			}
		}
		for _, c := range m.Children {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	sort.SliceStable(all, func(i, j int) bool { return all[i].depth > all[j].depth })
	seen := map[string]bool{}
	for _, f := range all {
		if seen[f.c.Text] {
			continue // the same client failing for many inputs is one cause
		}
		seen[f.c.Text] = true
		out = append(out, f.c)
	}
	return out
}

type tracePage struct {
	Name       string
	Back       string
	Up, Down   *traceNode
	UpErrors   int
	DownErrors int
	Limited    bool
	// Causes are the errors upstream, MoreCauses how many are not listed.
	Causes     []traceCause
	MoreCauses int
	// FreshAt is the time of the metric's last value when it is recent
	// enough for its rate: the metric delivers data, the causes are only
	// remarks then.
	FreshAt time.Time
	// Error: the trace could not be built (shown in place of the result)
	Error string
}

// metricTrace answers /metrics/<name>/trace at once with the page head and a
// placeholder; the placeholder loads the trace itself (?part=result), which
// takes seconds on a large cluster.
func (u *ui) metricTrace(w http.ResponseWriter, r *http.Request, name string) {
	back := metricBack(r.URL.Query().Get("back"))
	if r.URL.Query().Get("part") != "result" {
		u.render(w, r, "metric_trace", "Trace "+name, tracePage{Name: name, Back: back})
		return
	}
	ctx := r.Context()
	graph, err := u.loadTraceGraph(ctx)
	if err != nil {
		u.render(w, r, "metric_trace_result", "Trace "+name, tracePage{Name: name, Back: back, Error: err.Error()})
		return
	}
	metadata, _ := u.service.metric(ctx, name)
	up := graph.upstream(ctx, name, metadata, 0, map[string]bool{})
	down := graph.downstream(ctx, name, metadata, 0, map[string]bool{})
	page := tracePage{Name: name, Back: back, Up: up, Down: down, UpErrors: up.errors(), DownErrors: down.errors(), Limited: graph.nodes >= traceMaxNodes}
	page.Causes = up.causes()
	// Whether the metric delivers data now outweighs every upstream signal:
	// a client may not answer discovery and still send data.
	if historic, _ := metadata["historic"].(bool); historic {
		vctx, cancel := context.WithTimeout(ctx, traceValueTimeout)
		last := u.service.lastValue(vctx, name)
		cancel()
		if !last.Timestamp.IsZero() && last.Answered.Sub(last.Timestamp) <= allowedAge(metadata)+last.Answered.Sub(last.Started) {
			page.FreshAt = last.Timestamp
		}
	}
	if len(page.Causes) > traceCauseLimit {
		page.Causes, page.MoreCauses = page.Causes[:traceCauseLimit], len(page.Causes)-traceCauseLimit
	}
	up.fold()
	down.fold()
	u.render(w, r, "metric_trace_result", "Trace "+name, page)
}

// metricLastValue answers the newest stored value of a metric as a small
// HTML fragment, for the trace's on-demand checks.
func (u *ui) metricLastValue(w http.ResponseWriter, r *http.Request, name string) {
	metadata, _ := u.service.metric(r.Context(), name)
	result := u.service.lastValue(r.Context(), name)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	badge := func(class, text string) {
		fmt.Fprintf(w, `<span class="badge %s">%s</span>`, class, template.HTMLEscapeString(text))
	}
	switch {
	case result.Timeout:
		badge("text-bg-danger", "history did not answer")
	case result.Errored:
		badge("text-bg-danger", "history error: "+result.Error)
	case result.NoValue:
		badge("text-bg-warning", "no value stored")
	default:
		age := time.Since(result.Timestamp).Round(time.Second)
		class := "text-bg-success"
		if metadata != nil && age > allowedAge(metadata) {
			class = "text-bg-danger"
		}
		badge(class, fmt.Sprintf("%s · %s ago", formatValue(result.Value), age))
	}
}

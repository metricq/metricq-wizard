package main

import (
	"context"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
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
	var err error
	if g.derived, g.usedBy, err = u.service.traceDerived(ctx); err != nil {
		return nil, err
	}
	g.consumers, g.wildcard = u.service.traceConsumers(ctx)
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
	return g, nil
}

// traceIndexCache keeps what every trace needs and what is expensive to
// rebuild on a large cluster: the combinator expressions of all
// transformer-* configurations (MBs of JSON) and the consumers of every
// metric from the hundreds of thousands of bindings. The maps are replaced,
// never changed, so running traces can keep reading them.
type traceIndexCache struct {
	mu sync.Mutex
	// revs and perToken: the transformer configurations as last read
	revs     map[string]string
	perToken map[string]map[string]derivedMetric
	derived  map[string]derivedMetric
	usedBy   map[string][]string
	// consumers and wildcard were built from the bindings read at
	// bindingsAt and the client tokens tokensKey
	bindingsAt time.Time
	tokensKey  string
	consumers  map[string][]string
	wildcard   []string
}

// traceDerived returns the combined metrics with their inputs and the
// reverse index. Like the db-* cache it compares revisions, so it is always
// current (also after changes made outside the wizard) and reads only the
// transformer configurations that changed.
func (s *service) traceDerived(ctx context.Context) (map[string]derivedMetric, map[string][]string, error) {
	revs, err := s.couch.revs(ctx, "config", "transformer-")
	if err != nil {
		return nil, nil, err
	}
	c := &s.traceIndex
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := c.perToken == nil || len(revs) != len(c.revs)
	for id, rev := range revs {
		if c.revs[id] != rev {
			changed = true
			break
		}
	}
	if !changed {
		return c.derived, c.usedBy, nil
	}
	perToken := map[string]map[string]derivedMetric{}
	if c.perToken == nil {
		all, err := configsByPrefix(ctx, s.couch, "transformer-")
		if err != nil {
			return nil, nil, err
		}
		for _, doc := range all {
			token := fmt.Sprint(doc["id"])
			perToken[token] = derivedOf(token, doc)
		}
	} else {
		for id, rev := range revs {
			if old, ok := c.perToken[id]; ok && c.revs[id] == rev {
				perToken[id] = old
				continue
			}
			doc, err := s.couch.get(ctx, "config", id)
			if isNotFound(err) {
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			perToken[id] = derivedOf(id, doc)
		}
	}
	derived, usedBy := map[string]derivedMetric{}, map[string][]string{}
	for _, token := range sortedKeys(perToken) {
		for name, d := range perToken[token] {
			derived[name] = d
			for _, input := range d.Inputs {
				usedBy[input] = append(usedBy[input], name)
			}
		}
	}
	for input := range usedBy {
		sort.Strings(usedBy[input])
	}
	c.revs, c.perToken, c.derived, c.usedBy = revs, perToken, derived, usedBy
	return derived, usedBy, nil
}

// derivedOf lists the metrics a transformer configuration derives by an
// expression, with their inputs.
func derivedOf(token string, doc map[string]any) map[string]derivedMetric {
	out := map[string]derivedMetric{}
	metrics, _ := doc["metrics"].(map[string]any)
	for name, raw := range metrics {
		entry, _ := raw.(map[string]any)
		expression, ok := entry["expression"]
		if !ok {
			continue
		}
		out[name] = derivedMetric{Token: token, Inputs: uniqueStrings(expressionInputs(expression))}
	}
	return out
}

// traceConsumers returns the consuming clients of each metric and those
// bound to everything ("#"), rebuilt only when the bindings were read again
// (bindingCacheTTL) or the known clients changed. Without bindings the trace
// shows no consumers.
func (s *service) traceConsumers(ctx context.Context) (map[string][]string, []string) {
	rows, at, err := s.rabbitBindingsAt(ctx)
	if err != nil {
		return map[string][]string{}, nil
	}
	tokens, _ := s.knownClientTokens(ctx)
	key := strings.Join(tokens, "\n")
	c := &s.traceIndex
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.consumers != nil && at.Equal(c.bindingsAt) && key == c.tokensKey {
		return c.consumers, c.wildcard
	}
	consumers, wildcard := map[string][]string{}, []string{}
	resolve := consumerResolver(tokens)
	for _, row := range rows {
		token, ok := resolve(row.Destination)
		if !ok {
			continue
		}
		if row.RoutingKey == "#" {
			wildcard = append(wildcard, token)
		} else if row.RoutingKey != "" {
			consumers[row.RoutingKey] = append(consumers[row.RoutingKey], token)
		}
	}
	c.bindingsAt, c.tokensKey, c.consumers, c.wildcard = at, key, consumers, wildcard
	return consumers, wildcard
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
// childErrors counts errors below the node, not in it: the metric itself
// stands above the trees.
func (n *traceNode) childErrors() int {
	total := 0
	for _, c := range n.Children {
		total += c.errors()
	}
	for _, c := range n.Quiet {
		total += c.errors()
	}
	return total
}

// self is the metric itself, shown once above both trees: the upstream root
// (problems, source or combinator) with the consumers found downstream.
func self(up, down *traceNode) *traceNode {
	n := *up
	n.Children, n.Quiet, n.Consumers = nil, nil, down.Consumers
	return &n
}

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
	Name string
	Back string
	// Self is the metric, shown once; Up and Down are its trees, of which
	// only the children are shown.
	Self       *traceNode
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
	timing := newStepTiming()
	graph, err := u.loadTraceGraph(ctx)
	timing.step("index")
	if err != nil {
		timing.report(w, "trace "+name)
		u.render(w, r, "metric_trace_result", "Trace "+name, tracePage{Name: name, Back: back, Error: err.Error()})
		return
	}
	metadata, _ := u.service.metric(ctx, name)
	up := graph.upstream(ctx, name, metadata, 0, map[string]bool{})
	timing.step("upstream")
	down := graph.downstream(ctx, name, metadata, 0, map[string]bool{})
	timing.step("downstream")
	page := tracePage{Name: name, Back: back, Self: self(up, down), Up: up, Down: down, UpErrors: up.childErrors(), DownErrors: down.childErrors(), Limited: graph.nodes >= traceMaxNodes}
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
		timing.step("last-value")
	}
	if len(page.Causes) > traceCauseLimit {
		page.Causes, page.MoreCauses = page.Causes[:traceCauseLimit], len(page.Causes)-traceCauseLimit
	}
	up.fold()
	down.fold()
	timing.report(w, "trace "+name)
	u.render(w, r, "metric_trace_result", "Trace "+name, page)
}

// traceSlowLog: traces slower than this are logged with their steps, to
// find what is slow on a large cluster.
const traceSlowLog = 2 * time.Second

// stepTiming measures the steps of a request for the Server-Timing header
// (shown by the browser's developer tools) and the log.
type stepTiming struct {
	start, last time.Time
	steps       []string
	reported    bool
}

func newStepTiming() *stepTiming {
	now := time.Now()
	return &stepTiming{start: now, last: now}
}

func (t *stepTiming) step(name string) {
	now := time.Now()
	t.steps = append(t.steps, fmt.Sprintf("%s;dur=%.1f", name, float64(now.Sub(t.last).Microseconds())/1000))
	t.last = now
}

// report sets the header (before the answer is written) and logs a slow
// request; only the first call counts.
func (t *stepTiming) report(w http.ResponseWriter, what string) {
	if t.reported {
		return
	}
	t.reported = true
	w.Header().Set("Server-Timing", strings.Join(t.steps, ", "))
	if total := time.Since(t.start); total > traceSlowLog {
		log.Printf("%s took %s: %s", what, total.Round(time.Millisecond), strings.Join(t.steps, ", "))
	}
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

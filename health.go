package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	metricq "github.com/metricq/metricq-go"
)

// The health scan checks metric metadata, the history of historic metrics
// and the clients, and keeps one issue document per finding in the wizard's
// SQLite database (issue_db.go). See docs/usage/cluster-health.md.

type healthScanState struct {
	Running                 bool
	Phase                   string
	Done, Total             int
	Started, Finished       time.Time
	LastSuccess             time.Time
	LastDuration            time.Duration
	Error, Trigger          string
	HistoryUnavailable      bool
	Interval                time.Duration
	IssuesBefore, IssuesNow int
}

// clockSkewTolerance is how far a value may lie ahead of the wizard's clock
// before it counts as a clock error; hosts of sources, databases and the
// wizard never agree to the millisecond.
const clockSkewTolerance = time.Minute

var errScanRunning = errors.New("a health scan is already running")

// issueStore holds the issue documents during a scan, so that each check
// needs no extra read.
type issueStore struct {
	db   *issueDB
	mu   sync.Mutex
	docs map[string]map[string]any
	seen map[string]bool
	now  string
}

func issueID(issueType, scopeType, scope string) string {
	return issueType + "-" + scopeType + "-" + scope
}

// issueDBOrMemory returns the issue database; a service built without one
// (tests) gets an in-memory database on first use.
func (s *service) issueDBOrMemory() (*issueDB, error) {
	s.issueDBOnce.Do(func() {
		if s.issues == nil {
			s.issues, s.issueDBErr = openIssueDB("")
		}
	})
	return s.issues, s.issueDBErr
}

// issueCache keeps the open issues in memory for readers: the catalog asks
// for them on every keystroke, the sidebar every minute, and the database
// holds one row per open issue (tens of thousands with many metrics). Only
// this wizard writes issues, and every write drops the cache.
// Callers must not modify the returned documents.
type issueCache struct {
	mu   sync.Mutex
	docs []map[string]any
}

// openIssues returns all open issues, from the cache when it is filled.
func (s *service) openIssues(ctx context.Context) ([]map[string]any, error) {
	s.issueCache.mu.Lock()
	defer s.issueCache.mu.Unlock()
	if s.issueCache.docs != nil {
		return s.issueCache.docs, nil
	}
	db, err := s.issueDBOrMemory()
	if err != nil {
		return nil, err
	}
	docs, err := db.all(ctx)
	if err != nil {
		return nil, err
	}
	s.issueCache.docs = docs
	return docs, nil
}

// issuesChanged drops the cached issues after a write.
func (s *service) issuesChanged() {
	s.issueCache.mu.Lock()
	s.issueCache.docs = nil
	s.issueCache.mu.Unlock()
}

var errIssueNotFound = errors.New("issue not found")

// dismissIssue deletes an open issue (the next scan recreates it if it
// persists).
func (s *service) dismissIssue(ctx context.Context, id string) (found bool, err error) {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return true, err
	}
	defer s.issuesChanged()
	if found, err = db.remove(ctx, id); err != nil {
		return true, err
	}
	if !found {
		return false, errIssueNotFound
	}
	return true, nil
}

func (s *service) loadIssues(ctx context.Context) (*issueStore, error) {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return nil, err
	}
	docs, err := db.all(ctx)
	if err != nil {
		return nil, err
	}
	store := &issueStore{db: db, docs: map[string]map[string]any{}, seen: map[string]bool{}, now: time.Now().Format(time.RFC3339)}
	for _, doc := range docs {
		store.docs[fmt.Sprint(doc["id"])] = doc
	}
	return store, nil
}

func (st *issueStore) snapshot() []map[string]any {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]map[string]any, 0, len(st.docs))
	for _, doc := range st.docs {
		out = append(out, doc)
	}
	return out
}

func (st *issueStore) get(id string) map[string]any {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.docs[id]
}

// set creates or updates an issue when active and deletes it otherwise.
// first_seen is kept from the existing issue, last_seen is now.
func (st *issueStore) set(ctx context.Context, active bool, issueType, severity, scopeType, scope string, extra map[string]any) {
	id := issueID(issueType, scopeType, scope)
	st.mu.Lock()
	old := st.docs[id]
	st.mu.Unlock()
	if !active {
		if old != nil {
			if _, err := st.db.remove(ctx, id); err != nil {
				log.Printf("health scan: deleting issue %s: %v", id, err)
				return
			}
			st.mu.Lock()
			delete(st.docs, id)
			st.mu.Unlock()
		}
		return
	}
	doc := map[string]any{"id": id, "scope_type": scopeType, "scope": scope, "type": issueType, "severity": severity, "first_seen": st.now, "last_seen": st.now}
	for k, v := range extra {
		doc[k] = v
	}
	if old != nil {
		if first, ok := old["first_seen"]; ok {
			doc["first_seen"] = first
		}
	}
	if err := st.db.put(ctx, id, doc); err != nil {
		log.Printf("health scan: writing issue %s: %v", id, err)
		return
	}
	st.mu.Lock()
	st.docs[id] = doc
	st.mu.Unlock()
}

// issueChecker writes the issues of a scan.
type issueChecker struct {
	store *issueStore
	// rate holds the metrics whose sampling rate is measured in this scan;
	// the others keep their last result.
	rate map[string]bool
	// aliases maps names that a database stores under a name of its own
	// ("input" in a db-* configuration) to that database. They are declared
	// by the manager, not by a source, so their metadata is not checked.
	aliases map[string]string
}

// databaseAliases lists the stored names that db-* configurations derive
// from another metric with "input", mapped to the database.
func (s *service) databaseAliases(ctx context.Context) map[string]string {
	aliases := map[string]string{}
	configs, _, err := s.databaseConfigs(ctx)
	if err != nil {
		log.Printf("health scan: database aliases: %v", err)
		return aliases
	}
	for _, cfg := range configs {
		db := fmt.Sprint(cfg["id"])
		for name, input := range databaseInputs(cfg) {
			if input != "" && input != name {
				aliases[name] = db
			}
		}
	}
	return aliases
}

// databaseInputs reads name → input of a database configuration, from the
// keyed form ({"name": {"input": …}}) and the list form ([{"name", "input"}]).
func databaseInputs(cfg map[string]any) map[string]string {
	out := map[string]string{}
	switch metrics := cfg["metrics"].(type) {
	case map[string]any:
		for name, raw := range metrics {
			if entry, ok := raw.(map[string]any); ok {
				out[name] = valueText(entry["input"])
			}
		}
	case []any:
		for _, raw := range metrics {
			if entry, ok := raw.(map[string]any); ok {
				out[valueText(entry["name"])] = valueText(entry["input"])
			}
		}
	}
	return out
}

func (c *issueChecker) set(ctx context.Context, active bool, issueType, severity, scopeType, scope string, _ map[string]any, extra map[string]any) {
	c.store.set(ctx, active, issueType, severity, scopeType, scope, extra)
}

// maxMetricNameBytes is the AMQP limit for a routing key (short string); the
// metric name is the routing key on metricq.data.
const maxMetricNameBytes = 255

// validMetricName reports whether name is a usable metric name: at most 255
// bytes of UTF-8, at least two non-empty dot-separated components (a
// hyphen is only allowed inside a component, not at its start or end), the first
// starting with a letter, and none of the characters that are wildcards in
// RabbitMQ topic bindings (* #), whitespace or control characters, or
// characters that need escaping in the management API URL (/ % ?).
func validMetricName(name string) bool {
	if len(name) > maxMetricNameBytes || !utf8.ValidString(name) {
		return false
	}
	if first, _ := utf8.DecodeRuneInString(name); !unicode.IsLetter(first) {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("*#/%?", r) {
			return false
		}
	}
	parts := strings.Split(name, ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || p[0] == '-' || p[len(p)-1] == '-' {
			return false
		}
	}
	return true
}

func positiveNumber(value any) bool {
	switch v := value.(type) {
	case float64:
		return v > 0
	case json.Number:
		f, e := v.Float64()
		return e == nil && f > 0
	case string:
		f, e := strconv.ParseFloat(v, 64)
		return e == nil && f > 0
	}
	return false
}

func (s *service) scanStatus() healthScanState {
	s.scanMu.RLock()
	defer s.scanMu.RUnlock()
	state := s.scan
	state.Interval = s.cfg.HealthInterval
	return state
}

func (s *service) setScan(update func(*healthScanState)) {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	update(&s.scan)
}

// runHealthScan runs all checks once. Only one scan runs at a time.
func (s *service) runHealthScan(ctx context.Context, trigger string) error {
	s.scanMu.Lock()
	if s.scan.Running {
		s.scanMu.Unlock()
		return errScanRunning
	}
	started := time.Now()
	s.scan = healthScanState{Running: true, Phase: "discovery", Started: started, Trigger: trigger, LastSuccess: s.scan.LastSuccess, LastDuration: s.scan.LastDuration}
	s.scanMu.Unlock()
	s.issueWriteMu.Lock()
	err := s.healthScan(ctx)
	s.issueWriteMu.Unlock()
	s.issuesChanged()
	s.setScan(func(st *healthScanState) {
		st.Running, st.Phase, st.Finished = false, "", time.Now()
		if err != nil {
			st.Error = err.Error()
		} else {
			st.LastSuccess, st.LastDuration = st.Finished, st.Finished.Sub(started)
		}
	})
	return err
}

// rateCheckSet picks the next RateCheckPerScan historic metrics, continuing
// where the previous scan stopped and wrapping around, so that every metric
// is measured eventually without one history request per metric per scan.
func (s *service) rateCheckSet(historic []map[string]any) map[string]bool {
	set := map[string]bool{}
	budget := s.cfg.RateCheckPerScan
	if budget <= 0 || len(historic) == 0 {
		return set
	}
	budget = min(budget, len(historic))
	names := make([]string, 0, len(historic))
	for _, m := range historic {
		names = append(names, fmt.Sprint(m["id"]))
	}
	sort.Strings(names)
	start := s.rateCursor % len(names)
	for i := 0; i < budget; i++ {
		set[names[(start+i)%len(names)]] = true
	}
	s.rateCursor = (start + budget) % len(names)
	return set
}

var errMetricScanBusy = errors.New("another health scan is running; try again when it has finished")

// scanMetric runs the health checks for one metric (metadata, history and
// combinator checks) and updates its issues, without a full scan. Issues of
// a metric whose metadata no longer exists are closed.
func (s *service) scanMetric(ctx context.Context, name string) error {
	if !s.issueWriteMu.TryLock() {
		return errMetricScanBusy
	}
	defer s.issueWriteMu.Unlock()
	defer s.issuesChanged()
	var err error
	checker := &issueChecker{}
	if checker.store, err = s.loadIssues(ctx); err != nil {
		return err
	}
	m, err := s.couch.get(ctx, "metadata", name)
	if isNotFound(err) {
		for _, doc := range checker.store.docs {
			kind := fmt.Sprint(doc["type"])
			if doc["scope_type"] == "metric" && fmt.Sprint(doc["scope"]) == name && !strings.HasPrefix(kind, "combinator_") {
				checker.store.set(ctx, false, kind, "", "metric", name, nil)
			}
		}
		return nil
	}
	if err != nil {
		return err
	}
	m["id"] = name
	checker.rate = map[string]bool{name: true}
	checker.aliases = s.databaseAliases(ctx)
	s.checkMetadata(ctx, checker, name, m)
	if value, ok := m["historic"].(bool); ok && value && s.history != nil {
		s.checkHistory(ctx, checker, m)
	}
	s.checkCombinators(ctx, checker)
	return nil
}

func (s *service) healthScan(ctx context.Context) error {
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if _, err := s.discover(dctx); err != nil {
		log.Printf("health scan: discovery: %v", err)
	}
	cancel()

	var err error
	checker := &issueChecker{}
	if checker.store, err = s.loadIssues(ctx); err != nil {
		return err
	}
	s.setScan(func(st *healthScanState) { st.Phase, st.IssuesBefore = "metadata", len(checker.store.docs) })

	// Metadata is read page by page and only what later phases need is
	// kept: names, sources and the fields of the history checks.
	checker.aliases = s.databaseAliases(ctx)
	exists := map[string]bool{}
	sources := map[string]string{}
	rates := map[string]float64{}
	historic := []map[string]any{}
	err = s.couch.each(ctx, "metadata", func(name string, m map[string]any) error {
		exists[name] = true
		s.checkMetadata(ctx, checker, name, m)
		if source, ok := metricSource(m); ok {
			sources[name] = source
			if rate, ok := declaredRate(m); ok {
				rates[name] = rate
			}
		}
		if value, ok := m["historic"].(bool); ok && value {
			historic = append(historic, historyFields(name, m))
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.updateTopology(ctx, sources, rates)
	// issues of metrics that no longer exist; combinator issues concern
	// configured metrics that may not be declared yet and are checked below
	for _, doc := range checker.store.docs {
		kind := fmt.Sprint(doc["type"])
		if doc["scope_type"] == "metric" && !exists[fmt.Sprint(doc["scope"])] && !strings.HasPrefix(kind, "combinator_") {
			checker.store.set(ctx, false, kind, "", "metric", fmt.Sprint(doc["scope"]), nil)
		}
	}

	checker.rate = s.rateCheckSet(historic)
	s.setScan(func(st *healthScanState) { st.Phase, st.Total = "history", len(historic) })
	if s.history == nil {
		s.setScan(func(st *healthScanState) { st.HistoryUnavailable = true })
	} else {
		sem := make(chan struct{}, 8)
		var wg sync.WaitGroup
		for _, m := range historic {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem; s.setScan(func(st *healthScanState) { st.Done++ }) }()
				s.checkHistory(ctx, checker, m)
			}()
		}
		wg.Wait()
	}

	s.setScan(func(st *healthScanState) { st.Phase = "clients" })
	if err := s.checkClients(ctx, checker); err != nil {
		return err
	}
	s.checkCombinators(ctx, checker)
	s.setScan(func(st *healthScanState) { st.IssuesNow = len(checker.store.docs) })
	return nil
}

// historyFields keeps of a metadata document what checkHistory and the rate
// check read.
func historyFields(name string, m map[string]any) map[string]any {
	out := map[string]any{"id": name}
	for _, key := range []string{"source", "archived", "rate", "interval"} {
		if value, ok := m[key]; ok {
			out[key] = value
		}
	}
	return out
}

func (s *service) checkMetadata(ctx context.Context, c *issueChecker, name string, m map[string]any) {
	source := m["source"]
	_, hasHistoric := m["historic"].(bool)
	c.set(ctx, !hasHistoric, "missing_historic", "warning", "metric", name, m, map[string]any{"source": source})
	missing := []string{}
	if _, alias := c.aliases[name]; alias {
		// a database's own name for another metric: no source to fix it
		c.set(ctx, false, "missing_metadata", "info", "metric", name, m, nil)
		c.set(ctx, false, "missing_taxonomy", "info", "metric", name, m, nil)
		c.set(ctx, !validMetricName(name), "invalid_name", "info", "metric", name, m, map[string]any{"source": source})
		return
	}
	if !positiveNumber(m["rate"]) {
		missing = append(missing, "rate")
	}
	for _, field := range []string{"description", "unit", "source"} {
		if value, ok := m[field].(string); !ok || value == "" {
			missing = append(missing, field)
		}
	}
	severity := "info"
	for _, field := range missing {
		if field == "source" {
			severity = "error"
		}
	}
	c.set(ctx, len(missing) > 0, "missing_metadata", severity, "metric", name, m, map[string]any{"source": source, "missing_metadata": missing})
	c.set(ctx, !validMetricName(name), "invalid_name", "info", "metric", name, m, map[string]any{"source": source})
	missingFields := []string{}
	for _, field := range s.cfg.RequiredFields {
		if value, ok := m[field]; !ok || value == nil || value == "" {
			missingFields = append(missingFields, field)
		}
	}
	c.set(ctx, len(missingFields) > 0, "missing_taxonomy", "info", "metric", name, m, map[string]any{"source": source, "missing_fields": missingFields})
}

// allowedAge is how old the last value of a metric may be: one minute plus
// one sampling interval (from rate, or from interval as duration or seconds).
func allowedAge(metadata map[string]any) time.Duration {
	allowed := time.Minute
	if rate, err := strconv.ParseFloat(fmt.Sprint(metadata["rate"]), 64); err == nil && rate > 0 {
		return allowed + time.Duration(float64(time.Second)/rate)
	}
	switch interval := metadata["interval"].(type) {
	case string:
		if d, err := time.ParseDuration(interval); err == nil {
			allowed += d
		}
	case json.Number:
		if n, err := interval.Float64(); err == nil {
			allowed += time.Duration(n * float64(time.Second))
		}
	case float64:
		allowed += time.Duration(interval * float64(time.Second))
	}
	return allowed
}

type lastValueResult struct {
	Timestamp         time.Time
	Value             float64
	Started, Answered time.Time
	Timeout, Errored  bool
	NoValue           bool
	Error             string
}

// lastValue asks the history for the newest value of a metric and
// distinguishes timeouts, database errors and missing values.
func (s *service) lastValue(ctx context.Context, name string) lastValueResult {
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result := lastValueResult{Started: time.Now()}
	resp, _, err := s.history.Request(rctx, name, result.Started, result.Started, 0, metricq.HistoryRequestTypeLastValue)
	result.Answered = time.Now()
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		result.Timeout, result.Error = true, err.Error()
	case err != nil:
		result.Errored, result.Error = true, err.Error()
	case resp.GetError() != "":
		result.Errored, result.Error = true, resp.GetError()
	case len(resp.GetValue()) == 0 || len(resp.GetTimeDelta()) == 0:
		result.NoValue = true
	default:
		result.Timestamp, result.Value = time.Unix(0, resp.GetTimeDelta()[0]), resp.GetValue()[0]
	}
	return result
}

func (s *service) checkHistory(ctx context.Context, c *issueChecker, m map[string]any) {
	name := fmt.Sprint(m["id"])
	source := m["source"]
	archived := truthyValue(m["archived"])
	r := s.lastValue(ctx, name)
	c.set(ctx, r.Timeout, "timeout", "warning", "metric", name, m, map[string]any{"source": source})
	c.set(ctx, r.Errored, "errored", "error", "metric", name, m, map[string]any{"source": source, "error": r.Error})
	c.set(ctx, r.NoValue, "no_value", "warning", "metric", name, m, map[string]any{"source": source})
	if r.Timestamp.IsZero() {
		return
	}
	last := r.Timestamp.UTC().Format(time.RFC3339Nano)
	// a large scan keeps requests in flight; count their runtime as allowed age
	candidate := !archived && r.Answered.Sub(r.Timestamp) > allowedAge(m)+r.Answered.Sub(r.Started)
	confirmed := false
	if previous := c.store.get(issueID("stale", "metric", name)); candidate && previous != nil {
		confirmed = fmt.Sprint(previous["last_timestamp"]) == last
	}
	c.set(ctx, candidate, "stale", "error", "metric", name, m, map[string]any{"source": source, "last_timestamp": last, "stale_confirmed": confirmed})
	ahead := r.Timestamp.Sub(r.Answered)
	c.set(ctx, !archived && ahead > clockSkewTolerance, "serious_clock_error", "error", "metric", name, m, map[string]any{"source": source, "last_timestamp": last, "ahead_seconds": int64(ahead.Seconds())})
	undead := false
	if at, err := time.Parse(time.RFC3339, fmt.Sprint(m["archived"])); err == nil {
		undead = r.Timestamp.After(at)
	}
	c.set(ctx, undead, "undead", "warning", "metric", name, m, map[string]any{"source": source, "last_timestamp": last, "archived": m["archived"]})

	// the sampling rate is only judged for metrics that deliver data now;
	// stale ones are reported by the stale check
	if !candidate && !archived {
		if c.rate[name] {
			rate := s.measureRate(ctx, name, m)
			c.set(ctx, rate.Error == "" && rate.mismatch(), "rate_mismatch", "warning", "metric", name, m, map[string]any{
				"source": source, "declared_rate": rate.Declared, "measured_rate": rate.Measured,
				"samples": rate.Samples, "window_seconds": int64(rate.Window.Seconds()),
			})
		}
	} else {
		c.set(ctx, false, "rate_mismatch", "warning", "metric", name, m, nil)
	}

	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, _, err := s.history.Request(actx, name, time.Unix(0, 0), time.Now(), 0, metricq.HistoryRequestTypeAggregate)
	if err != nil || resp.GetError() != "" || len(resp.GetAggregate()) == 0 {
		return // reported by the last-value checks
	}
	agg := resp.GetAggregate()[0]
	infinite := agg.GetCount() > 0 && (math.IsInf(agg.GetMinimum(), 0) || math.IsNaN(agg.GetMinimum()) || math.IsInf(agg.GetMaximum(), 0) || math.IsNaN(agg.GetMaximum()))
	c.set(ctx, infinite, "infinite", "info", "metric", name, m, map[string]any{"source": source})
}

type rabbitQueue struct {
	Name          string `json:"name"`
	MessagesReady int    `json:"messages_ready"`
	Consumers     int    `json:"consumers"`
}

func (s *service) rabbitQueues(ctx context.Context) ([]rabbitQueue, error) {
	u := strings.TrimRight(s.cfg.RabbitMQAPIURL, "/") + "/queues/" + url.PathEscape(s.cfg.RabbitMQDataVHost) + "?columns=name,messages_ready,consumers"
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("RabbitMQ API: %s", resp.Status)
	}
	var queues []rabbitQueue
	return queues, json.NewDecoder(resp.Body).Decode(&queues)
}

// checkClients reports configured clients that do not answer discovery,
// failed reconfigures and data queues with a backlog.
func (s *service) checkClients(ctx context.Context, c *issueChecker) error {
	configured, err := s.couch.ids(ctx, "config", "")
	if err != nil {
		return err
	}
	discovered, err := s.discoveredClients(ctx)
	if err != nil {
		return err
	}
	round, err := s.lastDiscovery(ctx)
	if err != nil {
		return err
	}
	answered := map[string]bool{}
	roundTime := ""
	if round != nil {
		roundTime = round.Time
		for _, token := range round.Answered {
			answered[token] = true
		}
	}
	tokens := []string{}
	for _, token := range configured {
		tokens = append(tokens, token)
		doc, wasDiscovered := discovered[token]
		silent := round != nil && !answered[token]
		c.set(ctx, silent && wasDiscovered, "not_answering", "warning", "client", token, nil, map[string]any{"last_seen_by_discovery": doc["lastseen"], "discovery": roundTime})
		c.set(ctx, silent && !wasDiscovered, "never_discovered", "info", "client", token, nil, nil)

		failed, change := false, map[string]any{}
		if changes, err := s.changes(ctx, token, 20); err == nil {
		search:
			for _, record := range changes {
				for _, result := range record.Reconfigure {
					if result.Token == token {
						failed = !result.OK
						change = map[string]any{"change": record.ID, "error": result.Error, "time": result.Time}
						break search
					}
				}
			}
		}
		c.set(ctx, failed, "reconfigure_failed", "warning", "client", token, nil, change)
	}

	queues, err := s.rabbitQueues(ctx)
	if err != nil {
		log.Printf("health scan: RabbitMQ queues: %v", err)
		return nil
	}
	sort.Slice(tokens, func(i, j int) bool { return len(tokens[i]) > len(tokens[j]) })
	backlog := map[string]int{}
	queuesOf := map[string][]string{}
	for _, q := range queues {
		if !strings.HasSuffix(q.Name, "-data") {
			continue
		}
		token, known := resolveConsumerToken(q.Name, tokens)
		if !known {
			continue
		}
		backlog[token] += q.MessagesReady
		queuesOf[token] = append(queuesOf[token], q.Name)
	}
	for _, token := range tokens {
		c.set(ctx, backlog[token] >= s.cfg.BacklogThreshold, "backlog", "warning", "client", token, nil, map[string]any{"messages_ready": backlog[token], "queues": queuesOf[token], "threshold": s.cfg.BacklogThreshold})
	}
	return nil
}

// startHealthScheduler runs the health scan every interval, the first time
// one minute after the start.
func (s *service) startHealthScheduler(ctx context.Context) {
	interval := s.cfg.HealthInterval
	if interval <= 0 {
		return
	}
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			sctx, cancel := context.WithTimeout(ctx, 2*interval+30*time.Minute)
			if err := s.runHealthScan(sctx, "schedule"); err != nil && !errors.Is(err, errScanRunning) {
				log.Printf("health scan: %v", err)
			}
			cancel()
			timer.Reset(interval)
		}
	}()
}

const issuesShown = 500

// issueOwner is the client an issue belongs to: the source of a metric, or
// the client itself.
type issueOwner struct {
	Name                   string
	Errors, Warnings, Info int
}

func issueOwnerName(doc map[string]any) string {
	if doc["scope_type"] == "client" {
		return fmt.Sprint(doc["scope"])
	}
	if source, ok := doc["source"].(string); ok && source != "" {
		return source
	}
	return "(no source)"
}

// filterIssues filters issues and counts them by type, severity and owner.
// The counts of each facet ignore the facet's own filter.
func filterIssues(docs []map[string]any, severity, issueType, scope, owner string) ([]map[string]any, []facetValue, []facetValue, []issueOwner) {
	match := func(doc map[string]any, skip string) bool {
		return (skip == "severity" || severity == "" || doc["severity"] == severity) &&
			(skip == "type" || issueType == "" || doc["type"] == issueType) &&
			(skip == "scope" || scope == "" || doc["scope_type"] == scope) &&
			(skip == "owner" || owner == "" || issueOwnerName(doc) == owner)
	}
	types, severities := map[string]int{}, map[string]int{}
	owners := map[string]*issueOwner{}
	out := []map[string]any{}
	for _, doc := range docs {
		if match(doc, "type") {
			types[fmt.Sprint(doc["type"])]++
		}
		if match(doc, "severity") {
			severities[fmt.Sprint(doc["severity"])]++
		}
		if match(doc, "owner") {
			name := issueOwnerName(doc)
			if owners[name] == nil {
				owners[name] = &issueOwner{Name: name}
			}
			switch doc["severity"] {
			case "error":
				owners[name].Errors++
			case "warning":
				owners[name].Warnings++
			default:
				owners[name].Info++
			}
		}
		if match(doc, "") {
			out = append(out, doc)
		}
	}
	rank := map[any]int{"error": 0, "warning": 1, "info": 2}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if rank[a["severity"]] != rank[b["severity"]] {
			return rank[a["severity"]] < rank[b["severity"]]
		}
		if a["type"] != b["type"] {
			return fmt.Sprint(a["type"]) < fmt.Sprint(b["type"])
		}
		return fmt.Sprint(a["scope"]) < fmt.Sprint(b["scope"])
	})
	counts := func(m map[string]int) []facetValue {
		values := []facetValue{}
		for k, v := range m {
			values = append(values, facetValue{k, v})
		}
		sort.Slice(values, func(i, j int) bool { return values[i].Value < values[j].Value })
		return values
	}
	ownerList := []issueOwner{}
	for _, o := range owners {
		ownerList = append(ownerList, *o)
	}
	sort.Slice(ownerList, func(i, j int) bool {
		a, b := ownerList[i], ownerList[j]
		if a.Errors != b.Errors {
			return a.Errors > b.Errors
		}
		if a.Warnings != b.Warnings {
			return a.Warnings > b.Warnings
		}
		return a.Name < b.Name
	})
	return out, counts(types), counts(severities), ownerList
}

// handlePrometheus exposes issue counts and the state of the health scan in
// the Prometheus text format. Like /api/health it needs no authentication.
func (s *service) handlePrometheus(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	metric := func(name, help, kind string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
	}
	label := func(v any) string { return strconv.Quote(fmt.Sprint(v)) }
	docs, err := s.openIssues(r.Context())
	metric("metricq_wizard_issues_up", "Whether the issues could be read from the wizard's database.", "gauge")
	if err != nil {
		b.WriteString("metricq_wizard_issues_up 0\n")
	} else {
		b.WriteString("metricq_wizard_issues_up 1\n")
		counts := map[[3]string]int{}
		owners := map[[2]string]int{}
		for _, doc := range docs {
			counts[[3]string{fmt.Sprint(doc["scope_type"]), fmt.Sprint(doc["type"]), fmt.Sprint(doc["severity"])}]++
			owners[[2]string{issueOwnerName(doc), fmt.Sprint(doc["severity"])}]++
		}
		keys := make([][3]string, 0, len(counts))
		for k := range counts {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
		metric("metricq_wizard_issues", "Open issues of the health scan.", "gauge")
		for _, k := range keys {
			fmt.Fprintf(&b, "metricq_wizard_issues{scope_type=%s,type=%s,severity=%s} %d\n", label(k[0]), label(k[1]), label(k[2]), counts[k])
		}
		ownerKeys := make([][2]string, 0, len(owners))
		for k := range owners {
			ownerKeys = append(ownerKeys, k)
		}
		sort.Slice(ownerKeys, func(i, j int) bool { return fmt.Sprint(ownerKeys[i]) < fmt.Sprint(ownerKeys[j]) })
		metric("metricq_wizard_client_issues", "Open issues by client (source of a metric, or the client itself).", "gauge")
		for _, k := range ownerKeys {
			fmt.Fprintf(&b, "metricq_wizard_client_issues{client=%s,severity=%s} %d\n", label(k[0]), label(k[1]), owners[k])
		}
	}
	scan := s.scanStatus()
	running := 0
	if scan.Running {
		running = 1
	}
	metric("metricq_wizard_health_scan_running", "Whether a health scan is running.", "gauge")
	fmt.Fprintf(&b, "metricq_wizard_health_scan_running %d\n", running)
	if !scan.LastSuccess.IsZero() {
		metric("metricq_wizard_health_scan_last_success_timestamp_seconds", "End of the last successful health scan.", "gauge")
		fmt.Fprintf(&b, "metricq_wizard_health_scan_last_success_timestamp_seconds %d\n", scan.LastSuccess.Unix())
		metric("metricq_wizard_health_scan_duration_seconds", "Duration of the last successful health scan.", "gauge")
		fmt.Fprintf(&b, "metricq_wizard_health_scan_duration_seconds %.3f\n", scan.LastDuration.Seconds())
	}
	metric("metricq_wizard_health_scan_interval_seconds", "Interval of the scheduled health scan; 0 if disabled.", "gauge")
	fmt.Fprintf(&b, "metricq_wizard_health_scan_interval_seconds %.0f\n", s.cfg.HealthInterval.Seconds())
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// issueDetails formats the type-specific fields of an issue.
func issueDetails(doc map[string]any) string {
	skip := map[string]bool{"id": true, "_id": true, "_rev": true, "scope": true, "scope_type": true, "type": true, "severity": true, "source": true, "first_seen": true, "last_seen": true, "stale_confirmed": true}
	keys := []string{}
	for k := range doc {
		if !skip[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		v := doc[k]
		if v == nil || v == "" {
			continue
		}
		text := fmt.Sprint(v)
		if list, ok := v.([]any); ok {
			items := []string{}
			for _, item := range list {
				items = append(items, fmt.Sprint(item))
			}
			text = strings.Join(items, ", ")
		}
		parts = append(parts, k+": "+text)
	}
	return strings.Join(parts, " · ")
}

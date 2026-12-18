package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	metricq "github.com/metricq/metricq-go"
)

type service struct {
	cfg       config
	agent     *metricq.Agent
	history   *metricq.HistoryClient
	couch     *couch
	closeOnce sync.Once
	scanMu    sync.RWMutex
	// rateCursor is where the next full scan continues its round-robin
	// through the metrics for the sampling rate check.
	rateCursor int
	// issueWriteMu serialises writers of the issues database: the full scan
	// and scans of single metrics.
	issueWriteMu sync.Mutex
	scan         healthScanState
	issueCache   issueCache
	bindings     bindingCache
	dbConfigs    dbConfigCache
	traceIndex   traceIndexCache
	topology     topologyState
	jobs         jobStore
	facets       facetCache
	// issues holds the open issues; see issueDBOrMemory.
	issues      *issueDB
	issueDBOnce sync.Once
	issueDBErr  error
}

func newService(ctx context.Context, cfg config) (*service, error) {
	a, err := metricq.NewAgent(cfg.MetricQToken, cfg.MetricQServer)
	if err != nil {
		return nil, err
	}
	if err = a.Connect(ctx); err != nil {
		return nil, err
	}
	db, err := newCouch(cfg.CouchDBURL, cfg.RequestTimeout)
	if err != nil {
		a.Close()
		return nil, err
	}
	if err = (&service{couch: db}).ensureChangesDB(ctx); err != nil {
		a.Close()
		return nil, fmt.Errorf("CouchDB database %s for change records: %w", changesDB, err)
	}
	issues, err := openIssueDB(cfg.DataDir)
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("issue database: %w", err)
	}
	if issues.path == "" {
		log.Printf("WIZARD_DATA_DIR not set: issues are kept in memory until the next restart")
	}
	history, historyErr := metricq.NewHistoryClient(ctx, a)
	if historyErr != nil {
		log.Printf("history health checks disabled: %v", historyErr)
	}
	return &service{cfg: cfg, agent: a, history: history, couch: db, issues: issues}, nil
}
func (s *service) Close() {
	s.closeOnce.Do(func() {
		if s.issues != nil {
			_ = s.issues.Close()
		}
		if s.history != nil {
			_ = s.history.Close()
		}
		s.agent.Close()
	})
}

var errNotConnected = errors.New("not connected to MetricQ")

type rpcMessage struct {
	Function string `json:"function"`
}
type metricRequest struct {
	Function string `json:"function"`
	Infix    string `json:"infix,omitempty"`
	Source   string `json:"source,omitempty"`
	Selector any    `json:"selector,omitempty"`
	Format   string `json:"format"`
	Historic *bool  `json:"historic,omitempty"`
	Hidden   *bool  `json:"hidden,omitempty"`
	Limit    int    `json:"limit"`
}

func (s *service) metricsRPC(ctx context.Context, p metricRequest) (map[string]map[string]any, error) {
	if s.agent == nil {
		return nil, errNotConnected
	}
	b, err := s.agent.Rpc(ctx, "metricq.management", "get_metrics", p)
	if err != nil {
		return nil, err
	}
	var r struct {
		Metrics map[string]map[string]any `json:"metrics"`
		Error   string                    `json:"error"`
	}
	if err = json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r.Error != "" {
		return nil, fmt.Errorf("manager get_metrics: %s", r.Error)
	}
	return r.Metrics, nil
}

func (s *service) metrics(ctx context.Context, query, source string, limit int) (map[string]map[string]any, error) {
	base := metricRequest{Function: "get_metrics", Format: "object", Limit: limit}
	if query == "" {
		all, err := s.metricsRPC(ctx, base)
		if err != nil {
			return nil, err
		}
		if source == "" {
			return all, nil
		}
		filtered := map[string]map[string]any{}
		for name, metadata := range all {
			if fmt.Sprint(metadata["source"]) == source {
				filtered[name] = metadata
			}
		}
		return filtered, nil
	}
	request := base
	request.Infix = query
	found, err := s.metricsRPC(ctx, request)
	if err != nil && strings.Contains(err.Error(), "non-historic infix lookup not yet supported") {
		// managers before the components/all lookup can only search historic metrics
		historic := true
		request.Historic = &historic
		found, err = s.metricsRPC(ctx, request)
	}
	if err != nil {
		return nil, err
	}
	result := map[string]map[string]any{}
	for name, metadata := range found {
		if source == "" || fmt.Sprint(metadata["source"]) == source {
			result[name] = metadata
		}
	}
	return result, nil
}
func (s *service) metric(ctx context.Context, name string) (map[string]any, error) {
	metrics, err := s.metricsRPC(ctx, metricRequest{Function: "get_metrics", Selector: []string{name}, Format: "object", Limit: 1})
	if err != nil {
		return nil, err
	}
	m, ok := metrics[name]
	if !ok {
		return nil, errMetricNotDeclared
	}
	return m, nil
}

// errMetricNotDeclared: the manager knows no metadata for the metric.
var errMetricNotDeclared = errors.New("metric not declared")

func (s *service) metricsByNames(ctx context.Context, names []string) (map[string]map[string]any, error) {
	if len(names) == 0 {
		return map[string]map[string]any{}, nil
	}
	return s.metricsRPC(ctx, metricRequest{Function: "get_metrics", Selector: names, Format: "object", Limit: len(names)})
}
func (s *service) rpcConfig(ctx context.Context, token string) error {
	d, err := s.couch.get(ctx, "config", token)
	if err != nil {
		return err
	}
	d = stripCouch(d)
	_, err = s.agent.RpcRoutingKey(ctx, "", token+"-rpc", "config", d)
	return err
}

// discoveryRound is the last discovery: when it started and who answered.
// Discovery answers and the round live in the wizard's SQLite database, not
// in CouchDB: they are runtime state, and the legacy wizard keeps its own
// copy in the clients database, which this wizard neither reads nor writes.
type discoveryRound struct {
	Time     string   `json:"time"`
	Answered []string `json:"answered"`
}

func (s *service) lastDiscovery(ctx context.Context) (*discoveryRound, error) {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return nil, err
	}
	return db.lastRound(ctx)
}

// discoveredClients returns the last discovery answer of every client.
func (s *service) discoveredClients(ctx context.Context) (map[string]map[string]any, error) {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return nil, err
	}
	return db.discoveredClients(ctx)
}

// discoveredClient returns the last discovery answer of a client, or nil.
func (s *service) discoveredClient(ctx context.Context, token string) map[string]any {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return nil
	}
	doc, _ := db.discoveredClient(ctx, token)
	return doc
}

func (s *service) discover(ctx context.Context) ([]string, error) {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return nil, err
	}
	started := time.Now()
	responses, err := s.agent.RpcMany(ctx, "metricq.broadcast", "discover", "discover", rpcMessage{Function: "discover"})
	if err != nil {
		return nil, err
	}
	tokens := make([]string, 0, len(responses))
	answered := []string{}
	for _, response := range responses {
		if response.Sender == "" {
			continue
		}
		answered = append(answered, response.Sender)
		var document map[string]any
		if err := json.Unmarshal(response.Body, &document); err != nil {
			continue
		}
		document = stripCouch(document)
		document["lastseen"] = time.Now().Format(time.RFC3339)
		if err := db.putDiscovered(context.Background(), response.Sender, document); err == nil {
			tokens = append(tokens, response.Sender)
		}
	}
	sort.Strings(tokens)
	sort.Strings(answered)
	if err := db.saveRound(context.Background(), discoveryRound{Time: started.Format(time.RFC3339), Answered: answered}); err != nil {
		return tokens, fmt.Errorf("discovery answers stored, but the discovery round could not be saved: %w", err)
	}
	return tokens, nil
}

type rabbitBinding struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RoutingKey  string `json:"routing_key"`
}

// bindingCacheTTL: every database binds every metric it stores, so the
// bindings of the data exchange run into the hundreds of thousands. Pages
// share one copy for this long.
const bindingCacheTTL = 30 * time.Second

type bindingCache struct {
	mu     sync.Mutex
	rows   []rabbitBinding
	loaded time.Time
}

// errRabbitNotFound is returned by rabbitGet for a 404 (e.g. no such queue).
var errRabbitNotFound = errors.New("RabbitMQ API: not found")

func rabbitGet(ctx context.Context, u string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errRabbitNotFound
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("RabbitMQ API: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// rabbitBindings returns all bindings of the data exchange, at most
// bindingCacheTTL old.
func (s *service) rabbitBindings(ctx context.Context) ([]rabbitBinding, error) {
	rows, _, err := s.rabbitBindingsAt(ctx)
	return rows, err
}

// rabbitBindingsAt also tells when the bindings were read, so indexes built
// from them can be kept until they are read again.
func (s *service) rabbitBindingsAt(ctx context.Context) ([]rabbitBinding, time.Time, error) {
	s.bindings.mu.Lock()
	defer s.bindings.mu.Unlock()
	if s.bindings.rows != nil && time.Since(s.bindings.loaded) < bindingCacheTTL {
		return s.bindings.rows, s.bindings.loaded, nil
	}
	var rows []rabbitBinding
	if err := rabbitGet(ctx, s.rabbitBindingsURL(), &rows); err != nil {
		return nil, time.Time{}, err
	}
	s.bindings.rows, s.bindings.loaded = rows, time.Now()
	return rows, s.bindings.loaded, nil
}

// queueBindings returns the data exchange bindings of one queue; for a
// client this is far less than all bindings.
func (s *service) queueBindings(ctx context.Context, queue string) ([]rabbitBinding, error) {
	vhost := url.PathEscape(s.cfg.RabbitMQDataVHost)
	u := strings.TrimRight(s.cfg.RabbitMQAPIURL, "/") + "/queues/" + vhost + "/" + url.PathEscape(queue) + "/bindings"
	var rows []rabbitBinding
	if err := rabbitGet(ctx, u, &rows); err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, row := range rows {
		if row.Source == "metricq.data" {
			out = append(out, row)
		}
	}
	return out, nil
}
func (s *service) consumers(ctx context.Context, metric string) ([]string, error) {
	rows, err := s.rabbitBindings(ctx)
	if err != nil {
		return nil, err
	}
	tokens, err := s.knownClientTokens(ctx)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	resolve := consumerResolver(tokens)
	for _, r := range rows {
		if r.RoutingKey == metric || r.RoutingKey == "#" {
			if token, ok := resolve(r.Destination); ok {
				set[token] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for x := range set {
		out = append(out, x)
	}
	sort.Strings(out)
	return out, nil
}

func (s *service) knownClientTokens(ctx context.Context) ([]string, error) {
	set := map[string]bool{}
	ids, err := s.couch.ids(ctx, "config", "")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if id != "" {
			set[id] = true
		}
	}
	if discovered, err := s.discoveredClients(ctx); err == nil {
		for token := range discovered {
			set[token] = true
		}
	}
	tokens := make([]string, 0, len(set))
	for token := range set {
		tokens = append(tokens, token)
	}
	sort.Slice(tokens, func(i, j int) bool {
		if len(tokens[i]) == len(tokens[j]) {
			return tokens[i] < tokens[j]
		}
		return len(tokens[i]) > len(tokens[j])
	})
	return tokens, nil
}

// consumerResolver resolves queue names like resolveConsumerToken, each
// distinct queue once: hundreds of thousands of bindings share a few hundred
// queues, and each lookup scans all tokens.
func consumerResolver(tokens []string) func(destination string) (string, bool) {
	type answer struct {
		token string
		ok    bool
	}
	known := map[string]answer{}
	return func(destination string) (string, bool) {
		a, seen := known[destination]
		if !seen {
			a.token, a.ok = resolveConsumerToken(destination, tokens)
			known[destination] = a
		}
		return a.token, a.ok
	}
}

func resolveConsumerToken(destination string, tokens []string) (string, bool) {
	queueBase := strings.TrimSuffix(destination, "-data")
	best := ""
	for _, token := range tokens {
		if (queueBase == token || strings.HasPrefix(queueBase, token+"-")) && len(token) > len(best) {
			best = token
		}
	}
	if best != "" {
		return best, true
	}
	return queueBase, false
}

// consumedMetrics lists the metrics a client's queues are bound to: the
// bindings of its queue <token>-data, or, if there is no such queue (sinks
// with queues of their own naming), those of all queues <token>-….
func (s *service) consumedMetrics(ctx context.Context, token string) ([]string, error) {
	rows, err := s.queueBindings(ctx, token+"-data")
	if errors.Is(err, errRabbitNotFound) {
		rows, err = s.rabbitBindings(ctx)
	}
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, row := range rows {
		consumer := strings.TrimSuffix(row.Destination, "-data")
		if consumer != token && !strings.HasPrefix(consumer, token+"-") {
			continue
		}
		if row.RoutingKey != "" {
			set[row.RoutingKey] = true
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func (s *service) rabbitBindingsURL() string {
	vhost := url.PathEscape(s.cfg.RabbitMQDataVHost)
	return strings.TrimRight(s.cfg.RabbitMQAPIURL, "/") + "/exchanges/" + vhost + "/metricq.data/bindings/source"
}
func basicAuthURL(raw string, req *http.Request) {
	if u, e := url.Parse(raw); e == nil && u.User != nil {
		p, _ := u.User.Password()
		req.SetBasicAuth(u.User.Username(), p)
	}
}

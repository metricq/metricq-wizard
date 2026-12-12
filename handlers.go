package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	metricq "github.com/metricq/metricq-go"
)

func (s *service) handleMetrics(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 1000 {
		limit = 100
	}
	m, err := s.metrics(r.Context(), q, strings.TrimSpace(r.URL.Query().Get("source")), limit)
	if err != nil {
		apiError(w, 502, err)
		return
	}
	type item struct {
		Name     string         `json:"name"`
		Metadata map[string]any `json:"metadata"`
	}
	a := make([]item, 0, len(m))
	for n, x := range m {
		a = append(a, item{n, x})
	}
	sort.Slice(a, func(i, j int) bool { return a[i].Name < a[j].Name })
	writeJSON(w, 200, a)
}
func (s *service) handleMetric(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/metrics/")
	if name == "" {
		apiError(w, 400, fmt.Errorf("metric missing"))
		return
	}
	m, err := s.metric(r.Context(), name)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	consumers, _ := s.consumers(r.Context(), name)
	issues := []map[string]any{}
	if docs, issueErr := s.openIssues(r.Context()); issueErr == nil {
		for _, issue := range docs {
			if issue["scope_type"] == "metric" && fmt.Sprint(issue["scope"]) == name {
				issues = append(issues, stripCouch(issue))
			}
		}
	}
	writeJSON(w, 200, map[string]any{"name": name, "metadata": m, "source": m["source"], "consumers": consumers, "issues": issues})
}
func (s *service) handleClients(w http.ResponseWriter, r *http.Request) {
	docs, err := s.couch.listFields(r.Context(), "config", "type")
	if err != nil {
		apiError(w, 502, err)
		return
	}
	active, _ := s.couch.list(r.Context(), "clients")
	set := map[string]bool{}
	for _, d := range active {
		set[fmt.Sprint(d["id"])] = true
	}
	type row struct {
		ID     string `json:"id"`
		Type   any    `json:"type,omitempty"`
		Active bool   `json:"active"`
	}
	out := make([]row, 0, len(docs))
	for _, d := range docs {
		id := fmt.Sprint(d["id"])
		out = append(out, row{id, d["type"], set[id]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	writeJSON(w, 200, out)
}
func (s *service) handleClient(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/clients/")
	if rest == "discover" {
		if r.Method != "POST" {
			apiError(w, 405, fmt.Errorf("method not allowed"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		tokens, err := s.discover(ctx)
		if err != nil {
			apiError(w, 502, err)
			return
		}
		writeJSON(w, 200, map[string]any{"clients": tokens, "count": len(tokens)})
		return
	}
	parts := strings.Split(rest, "/")
	token := parts[0]
	if token == "" {
		apiError(w, 400, fmt.Errorf("client missing"))
		return
	}
	if len(parts) > 1 && parts[1] == "backups" {
		s.handleBackups(w, r, token, parts[2:])
		return
	}
	if len(parts) > 1 && parts[1] == "produced" {
		m, err := s.metrics(r.Context(), "", token, 5000)
		if err != nil {
			apiError(w, 502, err)
			return
		}
		names := make([]string, 0, len(m))
		for name := range m {
			names = append(names, name)
		}
		sort.Strings(names)
		writeJSON(w, 200, names)
		return
	}
	if len(parts) > 1 && parts[1] == "consumed" {
		names, err := s.consumedMetrics(r.Context(), token)
		if err != nil {
			apiError(w, 502, err)
			return
		}
		writeJSON(w, 200, names)
		return
	}
	if len(parts) > 1 && parts[1] == "reconfigure" {
		if r.Method != "POST" {
			apiError(w, 405, fmt.Errorf("method not allowed"))
			return
		}
		s.apiChange(w, r, s.planReconfigure(token), nil, true)
		return
	}
	s.handleConfig(w, r, token, false)
}

// handleConfig reads, replaces (PUT) or deletes a configuration. PUT creates
// missing configurations unless mustExist.
func (s *service) handleConfig(w http.ResponseWriter, r *http.Request, token string, mustExist bool) {
	switch r.Method {
	case "GET":
		d, err := s.couch.get(r.Context(), "config", token)
		if err != nil {
			apiError(w, 404, err)
			return
		}
		writeJSON(w, 200, stripCouch(d))
	case "PUT":
		var d map[string]any
		if err := decodeJSON(r, &d); err != nil {
			apiError(w, 400, err)
			return
		}
		plan, err := s.planReplaceConfig(r.Context(), token, d, "", mustExist)
		s.apiChange(w, r, plan, err, false)
	case "DELETE":
		if mustExist {
			apiError(w, 405, fmt.Errorf("method not allowed"))
			return
		}
		plan, err := s.planDeleteClient(r.Context(), token, "")
		s.apiChange(w, r, plan, err, false)
	default:
		apiError(w, 405, fmt.Errorf("method not allowed"))
	}
}

// backupWithChange stores content as a backup of token's configuration, in
// the format of the legacy wizard, referencing the change that replaced it.
func (s *service) backupWithChange(ctx context.Context, token string, content map[string]any, change string) error {
	id := "backup-" + token + "-" + time.Now().Format("2006-01-02T15:04:05.000000")
	b := stripCouch(content)
	b["x-metricq-id"] = token
	b["x-wizard-change"] = change
	return s.couch.put(ctx, "config_backup", id, b)
}

// backupTime matches the timestamp that follows "backup-<token>-" in a
// backup id; it tells backups of source-a from those of source-a-b.
var backupTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T`)

// backupIDs lists the backups of a client, newest first, by id alone
// (backup-<token>-<time>); the backups themselves stay in CouchDB.
func (s *service) backupIDs(ctx context.Context, token string) ([]string, error) {
	prefix := "backup-" + token + "-"
	all, err := s.couch.ids(ctx, "config_backup", prefix)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, id := range all {
		if backupTime.MatchString(strings.TrimPrefix(id, prefix)) {
			ids = append(ids, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids, nil
}

func (s *service) handleBackups(w http.ResponseWriter, r *http.Request, token string, tail []string) {
	if len(tail) == 0 || tail[0] == "" {
		ids, err := s.backupIDs(r.Context(), token)
		if err != nil {
			apiError(w, 502, err)
			return
		}
		writeJSON(w, 200, ids)
		return
	}
	id := tail[0]
	if !strings.HasPrefix(id, "backup-"+token+"-") {
		apiError(w, 400, fmt.Errorf("invalid backup"))
		return
	}
	if r.Method == "POST" {
		plan, err := s.planRestore(r.Context(), token, id)
		s.apiChange(w, r, plan, err, false)
		return
	}
	d, err := s.getBackup(r.Context(), token, id)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	writeJSON(w, 200, stripCouch(d))
}
func (s *service) handleLive(w http.ResponseWriter, r *http.Request) {
	metric := r.URL.Query().Get("metric")
	if metric == "" {
		apiError(w, 400, fmt.Errorf("metric missing"))
		return
	}
	ws, err := upgradeWebsocket(w, r)
	if err != nil {
		apiError(w, http.StatusUpgradeRequired, err)
		return
	}
	defer ws.Close()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	done := make(chan struct{})
	go ws.readUntilClosed(done)
	fail := func(err error) {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		_ = ws.writeFrame(0x1, b)
		_ = ws.writeFrame(0x8, []byte{0x03, 0xf3})
	}
	sink, err := metricq.NewSink(s.cfg.MetricQToken+"-live-"+strconv.FormatInt(time.Now().UnixNano(), 36), s.cfg.MetricQServer)
	if err != nil {
		fail(err)
		return
	}
	defer sink.Close()
	if err = sink.Connect(ctx); err != nil {
		fail(err)
		return
	}
	points := make(chan metricq.MetricDataPoint, 64)
	_ = sink.NotifyDataPoint(points)
	subctx, subcancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	err = sink.Subscribe(subctx, ctx, []string{metric}, 0)
	subcancel()
	if err != nil {
		fail(err)
		return
	}
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case p, ok := <-points:
			if !ok {
				return
			}
			if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
				continue
			}
			payload, _ := json.Marshal(map[string]any{"time": p.Timestamp.UnixMilli(), "value": p.Value})
			if ws.writeFrame(0x1, payload) != nil {
				return
			}
		case <-keepalive.C:
			if ws.writeFrame(0x9, nil) != nil {
				return
			}
		case <-done:
			return
		case <-ctx.Done():
			return
		}
	}
}

// handleHealth checks the connections the wizard depends on. It is
// answered without authentication.
func (s *service) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	checks := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	run := func(name string, check func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result := "ok"
			if err := check(); err != nil {
				result = err.Error()
			}
			mu.Lock()
			checks[name] = result
			mu.Unlock()
		}()
	}
	run("metricq", func() error {
		_, err := s.metricsRPC(ctx, metricRequest{Function: "get_metrics", Format: "object", Limit: 1})
		return err
	})
	run("couchdb", func() error { return s.couch.request(ctx, "GET", "/"+changesDB, nil, nil) })
	// the exchange itself, not its (many) bindings: probes call this often
	run("rabbitmq_api", func() error {
		var exchange map[string]any
		return rabbitGet(ctx, strings.TrimSuffix(s.rabbitBindingsURL(), "/bindings/source"), &exchange)
	})
	wg.Wait()
	status, ok := http.StatusOK, true
	for _, result := range checks {
		if result != "ok" {
			status, ok = http.StatusServiceUnavailable, false
		}
	}
	writeJSON(w, status, map[string]any{"ok": ok, "checks": checks})
}

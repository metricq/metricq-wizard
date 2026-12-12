package main

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"sync"
)

func (s *service) metricDatabase(ctx context.Context, name string) (string, error) {
	assignments, err := s.metricDatabases(ctx, []string{name})
	return assignments[name], err
}
func (s *service) metricDatabases(ctx context.Context, names []string) (map[string]string, error) {
	_, byMetric, err := s.databaseConfigs(ctx)
	if err != nil {
		return nil, err
	}
	result := map[string]string{}
	for _, name := range names {
		if db := byMetric[name]; db != "" {
			result[name] = db
		}
	}
	return result, nil
}

// dbConfigCache holds the db-* configurations. Each lists every metric its
// database stores (tens of thousands in production); pages ask "where is
// this metric stored?" all the time. Only documents whose revision changed
// are read again.
type dbConfigCache struct {
	mu   sync.Mutex
	revs map[string]string
	docs map[string]map[string]any
	// byMetric maps a metric to the first database (by token) listing it.
	byMetric map[string]string
}

// databaseConfigs returns the db-* configurations sorted by token and the
// metric → database index. The documents are shared: do not modify them.
func (s *service) databaseConfigs(ctx context.Context) ([]map[string]any, map[string]string, error) {
	revs, err := s.couch.revs(ctx, "config", "db-")
	if err != nil {
		return nil, nil, err
	}
	c := &s.dbConfigs
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := c.docs == nil || len(revs) != len(c.revs)
	for id, rev := range revs {
		if c.revs[id] != rev {
			changed = true
			break
		}
	}
	if changed {
		docs := map[string]map[string]any{}
		if c.docs == nil {
			all, err := s.couch.listPrefix(ctx, "config", "db-")
			if err != nil {
				return nil, nil, err
			}
			for _, doc := range all {
				docs[fmt.Sprint(doc["id"])] = doc
			}
		} else {
			for id, rev := range revs {
				if old := c.docs[id]; old != nil && c.revs[id] == rev {
					docs[id] = old
					continue
				}
				doc, err := s.couch.get(ctx, "config", id)
				if isNotFound(err) {
					continue
				}
				if err != nil {
					return nil, nil, err
				}
				doc["id"] = id
				docs[id] = doc
			}
		}
		c.docs, c.revs = docs, revs
		c.byMetric = map[string]string{}
		for _, id := range sortedKeys(docs) {
			for _, name := range metricNamesFromConfig(docs[id]) {
				if c.byMetric[name] == "" {
					c.byMetric[name] = id
				}
			}
		}
	}
	out := make([]map[string]any, 0, len(c.docs))
	for _, id := range sortedKeys(c.docs) {
		out = append(out, c.docs[id])
	}
	return out, c.byMetric, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

type lifecycleRequest struct {
	Metrics []string `json:"metrics"`
	Action  string   `json:"action"`
}

func (s *service) handleLifecycle(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		apiError(w, 405, fmt.Errorf("method not allowed"))
		return
	}
	var in lifecycleRequest
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, 400, err)
		return
	}
	plan, err := s.planLifecycle(r.Context(), in.Metrics, in.Action)
	s.apiChange(w, r, plan, err, false)
}

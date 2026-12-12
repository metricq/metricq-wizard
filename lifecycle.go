package main

import (
	"context"
	"fmt"
	"net/http"
)

func (s *service) metricDatabase(ctx context.Context, name string) (string, error) {
	assignments, err := s.metricDatabases(ctx, []string{name})
	return assignments[name], err
}
func (s *service) metricDatabases(ctx context.Context, names []string) (map[string]string, error) {
	docs, err := s.couch.listPrefix(ctx, "config", "db-")
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}
	result := map[string]string{}
	for _, doc := range docs {
		id := fmt.Sprint(doc["id"])
		if len(id) < 3 || id[:3] != "db-" {
			continue
		}
		for _, name := range metricNamesFromConfig(doc) {
			if wanted[name] && result[name] == "" {
				result[name] = id
			}
		}
	}
	return result, nil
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

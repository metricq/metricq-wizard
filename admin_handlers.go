package main

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

func (s *service) handleSources(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiError(w, 405, fmt.Errorf("method not allowed"))
		return
	}
	docs, err := s.couch.listFields(r.Context(), "config", "type")
	if err != nil {
		apiError(w, 502, err)
		return
	}
	out := []map[string]any{}
	for _, doc := range docs {
		id := fmt.Sprint(doc["id"])
		if strings.HasPrefix(id, "source-") {
			out = append(out, map[string]any{"id": id, "type": doc["type"]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["id"]) < fmt.Sprint(out[j]["id"]) })
	writeJSON(w, 200, out)
}

func (s *service) handleSource(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/sources/")
	parts := strings.Split(rest, "/")
	token := parts[0]
	if token == "" || !strings.HasPrefix(token, "source-") {
		apiError(w, 400, fmt.Errorf("invalid source"))
		return
	}
	if len(parts) > 1 && parts[1] == "reconfigure" {
		if r.Method != http.MethodPost {
			apiError(w, 405, fmt.Errorf("method not allowed"))
			return
		}
		s.apiChange(w, r, s.planReconfigure(token), nil, true)
		return
	}
	if len(parts) > 1 && parts[1] == "backups" {
		s.handleBackups(w, r, token, parts[2:])
		return
	}
	s.handleConfig(w, r, token, true)
}

func (s *service) handleIssues(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		docs, err := s.openIssues(r.Context())
		if err != nil {
			apiError(w, 502, err)
			return
		}
		writeJSON(w, 200, docs)
		return
	}
	if r.Method == http.MethodDelete {
		id := strings.TrimPrefix(r.URL.Path, "/api/issues/")
		if id == "" {
			apiError(w, 400, fmt.Errorf("issue missing"))
			return
		}
		if found, err := s.dismissIssue(r.Context(), id); err != nil {
			apiError(w, map[bool]int{false: 404, true: 409}[found], err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	apiError(w, 405, fmt.Errorf("method not allowed"))
}

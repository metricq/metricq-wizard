package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// JSON API writes go through the same plans as the UI. They are applied
// immediately; ?dry_run=1 returns the planned change instead. The reason is
// taken from the header X-Change-Reason or the query parameter reason.

type apiDocChange struct {
	DB        string         `json:"db"`
	ID        string         `json:"id"`
	Operation string         `json:"operation"`
	Before    map[string]any `json:"before"`
	After     map[string]any `json:"after"`
	Diff      []apiFieldDiff `json:"diff"`
}
type apiFieldDiff struct {
	Path   string `json:"path"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

func planJSON(plan *changePlan) map[string]any {
	docs := []apiDocChange{}
	for _, d := range plan.Docs {
		if sameContent(d.Before, d.After) {
			continue
		}
		diff := []apiFieldDiff{}
		for _, f := range d.Diff() {
			diff = append(diff, apiFieldDiff{f.Path, f.Before, f.After})
		}
		docs = append(docs, apiDocChange{d.DB, d.ID, d.Operation(), d.Before, d.After, diff})
	}
	return map[string]any{"kind": plan.Kind, "summary": plan.Summary, "documents": docs, "skipped": plan.Skipped, "warnings": plan.Warnings, "reconfigure_candidates": plan.Reconfigure}
}

func planErrorStatus(err error) int {
	text := err.Error()
	if strings.Contains(text, "changed since") || strings.Contains(text, "already exists") {
		return http.StatusConflict
	}
	if strings.Contains(text, "does not exist") || strings.Contains(text, "not found") {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}

func truthy(v string) bool { return v == "1" || v == "true" || v == "yes" }

// apiChange plans, applies and answers. With reconfigure, the plan's
// reconfigure candidates are reconfigured after writing.
func (s *service) apiChange(w http.ResponseWriter, r *http.Request, plan *changePlan, err error, reconfigure bool) {
	if err != nil {
		apiError(w, planErrorStatus(err), err)
		return
	}
	if truthy(r.URL.Query().Get("dry_run")) {
		writeJSON(w, http.StatusOK, planJSON(plan))
		return
	}
	reason := r.Header.Get("X-Change-Reason")
	if reason == "" {
		reason = r.URL.Query().Get("reason")
	}
	tokens := []string{}
	if reconfigure || truthy(r.URL.Query().Get("reconfigure")) {
		tokens = plan.Reconfigure
	}
	record, err := s.applyChange(r.Context(), plan, userFrom(r), strings.TrimSpace(reason), tokens)
	switch {
	case errors.Is(err, errNothingToApply):
		writeJSON(w, http.StatusOK, map[string]any{"status": "unchanged", "skipped": plan.Skipped})
	case err != nil && record == nil:
		apiError(w, planErrorStatus(err), err)
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "change": record})
	default:
		status := http.StatusOK
		for _, result := range record.Reconfigure {
			if !result.OK {
				status = http.StatusBadGateway
			}
		}
		writeJSON(w, status, record)
	}
}

// handleChanges serves GET /api/changes?token=&limit=, GET /api/changes/<id>
// and POST /api/changes/<id>/rollback.
func (s *service) handleChanges(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/changes"), "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || limit < 1 || limit > 1000 {
			limit = 100
		}
		changes, err := s.changes(r.Context(), r.URL.Query().Get("token"), limit)
		if err != nil {
			apiError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, changes)
	case strings.HasSuffix(rest, "/rollback") && r.Method == http.MethodPost:
		plan, err := s.planRollback(r.Context(), strings.TrimSuffix(rest, "/rollback"))
		s.apiChange(w, r, plan, err, false)
	case rest != "" && r.Method == http.MethodGet:
		record, err := s.change(r.Context(), rest)
		if err != nil {
			apiError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, record)
	default:
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

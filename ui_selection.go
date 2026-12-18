package main

import (
	"net/http"
	"sort"
)

// The selection review: /selection shows the metrics selected in this
// browser tab (kept in sessionStorage, so the page loads them itself with a
// POST of the names) as table rows with what decides the bulk actions:
// description, source, unit, rate, history, database and open problems.
// Unticking a row takes the metric out of the selection at once.

type selectionRow struct {
	Name     string
	Metadata map[string]any
	// Declared: MetricQ has metadata for the name
	Declared bool
	Database string
	Issue    string
}

type selectionPage struct {
	Rows       []selectionRow
	Undeclared int
	Error      string
}

func (u *ui) selectionPage(w http.ResponseWriter, r *http.Request) {
	u.render(w, r, "selection", "Selection", nil)
}

// selectionMetrics renders the rows of the posted names (form metric=…).
func (u *ui) selectionMetrics(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	names := append([]string(nil), r.Form["metric"]...)
	sort.Strings(names)
	page := selectionPage{}
	found, err := u.service.metricsByNames(r.Context(), names)
	if err != nil {
		page.Error = err.Error()
	}
	databases, _ := u.service.metricDatabases(r.Context(), names)
	levels := u.service.issueLevels(r.Context())
	for _, name := range names {
		metadata, declared := found[name]
		if !declared {
			page.Undeclared++
		}
		page.Rows = append(page.Rows, selectionRow{Name: name, Metadata: metadata, Declared: declared, Database: databases[name], Issue: levels[name]})
	}
	u.render(w, r, "selection_metrics", "Selection", page)
}

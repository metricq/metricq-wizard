package main

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// combinedPageSize is how many combined metrics of one combinator a page
// shows; a combinator may define thousands.
const combinedPageSize = 50

// combinedRow is one combined metric of a combinator.
type combinedRow struct {
	Name, Summary, Unit string
	// Worker is the worker state; nil with HasStates means no worker runs.
	Worker *combinatorStatus
	// Problem: no worker or a worker error (only known with states).
	Problem bool
}

// combinedPage is one page of the combined metrics of a combinator,
// filtered by a search text and optionally to those with problems.
type combinedPage struct {
	Token, Query string
	OnlyProblems bool
	Rows         []combinedRow
	Total        int // matching rows
	All          int // metrics in the configuration
	Problems     int
	HasStates    bool
	StateError   string
	Offset       int
	First, Last  int
	PrevOffset   int
	NextOffset   int // -1 if there is no next page
}

// buildCombinedPage pages the metrics of a transformer configuration;
// states are the worker states (nil: unknown).
func buildCombinedPage(token string, config map[string]any, states map[string]combinatorStatus, query string, onlyProblems bool, offset int) combinedPage {
	p := combinedPage{Token: token, Query: query, OnlyProblems: onlyProblems, HasStates: states != nil, NextOffset: -1}
	metrics, _ := config["metrics"].(map[string]any)
	p.All = len(metrics)
	names := make([]string, 0, len(metrics))
	for name := range metrics {
		names = append(names, name)
	}
	sort.Strings(names)
	words := strings.Fields(strings.ToLower(query))
	matching := []combinedRow{}
	for _, name := range names {
		entry, _ := metrics[name].(map[string]any)
		row := combinedRow{Name: name}
		if states != nil {
			if st, ok := states[name]; ok {
				row.Worker = &st
				row.Problem = st.LastError != ""
			} else {
				row.Problem = true
			}
		}
		if row.Problem {
			p.Problems++
		}
		if onlyProblems && !row.Problem {
			continue
		}
		if !containsWords(strings.ToLower(name), words) {
			continue
		}
		row.Summary = expressionSummary(entry["expression"])
		if meta, ok := entry["metadata"].(map[string]any); ok {
			if unit, ok := meta["unit"].(string); ok {
				row.Unit = unit
			}
		}
		matching = append(matching, row)
	}
	p.Total = len(matching)
	if offset < 0 || offset >= len(matching) {
		offset = 0
	}
	end := min(offset+combinedPageSize, len(matching))
	p.Rows, p.Offset = matching[offset:end], offset
	if len(p.Rows) > 0 {
		p.First, p.Last = offset+1, end
	}
	p.PrevOffset = max(offset-combinedPageSize, 0)
	if end < len(matching) {
		p.NextOffset = end
	}
	return p
}

func containsWords(text string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// combinedOverview is the Combined page: the combinators, each loading its
// metrics as a fragment (so their worker states are asked in parallel).
type combinedOverview struct {
	Tokens []string
	Error  string
	// Query and OnlyProblems preset the filter bar from ?q= and ?problems=1.
	Query        string
	OnlyProblems bool
}

func (u *ui) combined(w http.ResponseWriter, r *http.Request) {
	tokens, err := u.service.couch.ids(r.Context(), "config", "transformer-")
	page := combinedOverview{Tokens: tokens, Query: r.URL.Query().Get("q"), OnlyProblems: r.URL.Query().Get("problems") == "1"}
	if err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "combined", "Combined metrics", page)
}

// combinedMetrics renders one page of a combinator's metrics.
func (u *ui) combinedMetrics(w http.ResponseWriter, r *http.Request, token string) {
	if !strings.HasPrefix(token, "transformer-") {
		http.NotFound(w, r)
		return
	}
	config, err := u.service.couch.get(r.Context(), "config", token)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	states, stateErr := u.service.combinatorState(r.Context(), token)
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	page := buildCombinedPage(token, config, states, q.Get("q"), q.Get("problems") == "1", offset)
	if stateErr != nil {
		page.StateError = fmt.Sprint(stateErr)
	}
	u.render(w, r, "combined_metrics", token, page)
}

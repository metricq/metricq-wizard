package main

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type dbMetric struct {
	Name           string  `json:"name"`
	IntervalMin    string  `json:"intervalMin"`
	IntervalMax    string  `json:"intervalMax"`
	IntervalFactor float64 `json:"intervalFactor"`
}
type dbAssign struct {
	Database    string     `json:"database"`
	Metrics     []dbMetric `json:"metrics"`
	Reconfigure bool       `json:"reconfigure"`
}

// parseDurationNS reads an interval: a Go duration ("6m40s", "400ms"),
// optionally led by whole days ("4d15h6m40s", "7d").
func parseDurationNS(v string) (int64, error) {
	v = strings.TrimSpace(v)
	var days int64
	if i := strings.IndexByte(v, 'd'); i > 0 {
		n, err := strconv.ParseInt(v[:i], 10, 64)
		if err != nil || n < 0 || n > 100000 {
			return 0, fmt.Errorf("invalid duration %q", v)
		}
		days, v = n, v[i+1:]
	}
	var d time.Duration
	if v != "" {
		var err error
		if d, err = time.ParseDuration(v); err != nil {
			return 0, err
		}
		if d < 0 {
			return 0, fmt.Errorf("duration must be positive")
		}
	}
	d += time.Duration(days) * 24 * time.Hour
	if d <= 0 {
		return 0, fmt.Errorf("duration must be positive")
	}
	return int64(d), nil
}

// intervalText writes an interval exactly and short, with days for long
// ones: "400ms", "6m40s", "4d15h6m40s". parseDurationNS reads it back.
func intervalText(ns int64) string {
	if ns <= 0 {
		return "—"
	}
	d := time.Duration(ns)
	if d < time.Second {
		return d.String()
	}
	var b strings.Builder
	for _, u := range []struct {
		unit time.Duration
		name string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}} {
		if n := d / u.unit; n > 0 {
			fmt.Fprintf(&b, "%d%s", n, u.name)
			d -= n * u.unit
		}
	}
	if d > 0 {
		b.WriteString(strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "s")
	}
	return b.String()
}

func validateDatabaseIntervals(min, max int64, factor int64) error {
	if factor <= 1 {
		return fmt.Errorf("interval factor must be an integer greater than 1")
	}
	if max < min {
		return fmt.Errorf("interval max must not be smaller than interval min")
	}
	if min%factor != 0 {
		return fmt.Errorf("interval min must be divisible by interval factor")
	}
	return nil
}
func (s *service) handleDatabases(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		docs, err := s.couch.list(r.Context(), "config")
		if err != nil {
			apiError(w, 502, err)
			return
		}
		out := []map[string]any{}
		for _, d := range docs {
			if strings.HasPrefix(fmt.Sprint(d["id"]), "db-") {
				out = append(out, map[string]any{"id": d["id"], "metrics": d["metrics"]})
			}
		}
		writeJSON(w, 200, out)
		return
	}
	if r.Method != "POST" {
		apiError(w, 405, fmt.Errorf("method not allowed"))
		return
	}
	var in dbAssign
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, 400, err)
		return
	}
	entries := []dbEntry{}
	for _, m := range in.Metrics {
		entry, err := newDBEntry(m.Name, m.IntervalMin, m.IntervalMax, strconv.FormatFloat(m.IntervalFactor, 'f', -1, 64))
		if err != nil {
			apiError(w, 400, err)
			return
		}
		entries = append(entries, entry)
	}
	plan, err := s.planDatabaseAssign(r.Context(), in.Database, entries)
	s.apiChange(w, r, plan, err, in.Reconfigure)
}
func (s *service) handleCombinators(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/combinators" {
		docs, err := s.couch.list(r.Context(), "config")
		if err != nil {
			apiError(w, 502, err)
			return
		}
		out := []map[string]any{}
		for _, d := range docs {
			id := fmt.Sprint(d["id"])
			if strings.HasPrefix(id, "transformer-") && strings.Contains(strings.ToLower(id), "combinator") {
				out = append(out, map[string]any{"id": id, "metrics": d["metrics"]})
			}
		}
		writeJSON(w, 200, out)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/combinators/")
	p := strings.SplitN(rest, "/", 2)
	if len(p) != 2 {
		apiError(w, 400, fmt.Errorf("combinator and metric required"))
		return
	}
	token, name := p[0], p[1]
	switch r.Method {
	case "GET":
		d, err := s.couch.get(r.Context(), "config", token)
		if err != nil {
			apiError(w, 404, err)
			return
		}
		metrics, _ := d["metrics"].(map[string]any)
		v, ok := metrics[name]
		if !ok {
			apiError(w, 404, fmt.Errorf("combined metric not found"))
			return
		}
		writeJSON(w, 200, v)
	case "PUT":
		var body struct {
			Expression  any               `json:"expression"`
			Metadata    map[string]string `json:"metadata"`
			Reconfigure bool              `json:"reconfigure"`
		}
		if err := decodeJSON(r, &body); err != nil || body.Expression == nil {
			apiError(w, 400, fmt.Errorf("expression required"))
			return
		}
		plan, err := s.planCombinatorMetric(r.Context(), token, name, body.Expression, body.Metadata, "", false)
		s.apiChange(w, r, plan, err, body.Reconfigure)
	case "DELETE":
		plan, err := s.planCombinatorMetric(r.Context(), token, name, nil, nil, "", false)
		s.apiChange(w, r, plan, err, false)
	default:
		apiError(w, 405, fmt.Errorf("method not allowed"))
	}
}

// defaultIntervals are the database intervals proposed for a metric, as in the
// legacy wizard: interval_min = 40 s / rate (at least 1 ms, 1 s without a
// rate), interval_max the first interval_min · 10ⁿ of at least one day,
// factor 10.
func defaultIntervals(rate any) (time.Duration, time.Duration, int64) {
	min := time.Second
	if r, err := strconv.ParseFloat(fmt.Sprint(rate), 64); err == nil && r > 0 {
		min = time.Duration(float64(40*time.Second) / r)
		if min < time.Millisecond {
			min = time.Millisecond
		}
		min = min.Truncate(time.Millisecond)
	}
	max := min
	for max < 24*time.Hour && max <= time.Duration(math.MaxInt64/10) {
		max *= 10
	}
	return min, max, 10
}

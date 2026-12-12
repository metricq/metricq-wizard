package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/metricq/metricq-go"
)

// Sampling rate: how a metric's declared rate is shown, and how it is
// compared with the rate at which values are actually stored.

const (
	// rateTolerance is how far the measured rate may differ from the declared
	// one (as a factor) before it is reported: sources jitter, windows have
	// edges and some sources send in bursts.
	rateTolerance = 1.3
	// rateMinSamples is the number of samples needed for a measurement to
	// count; with fewer, the ratio is too noisy to judge.
	rateMinSamples = 5
	rateSamples    = 30 // samples the measuring window aims to contain
)

// declaredRate returns the sampling rate in Hz that the metadata declares:
// "rate", or else the reciprocal of "interval" (a duration string or seconds).
func declaredRate(metadata map[string]any) (float64, bool) {
	if rate, err := strconv.ParseFloat(fmt.Sprint(metadata["rate"]), 64); err == nil && rate > 0 && !math.IsInf(rate, 0) {
		return rate, true
	}
	var seconds float64
	switch interval := metadata["interval"].(type) {
	case string:
		if d, err := time.ParseDuration(interval); err == nil {
			seconds = d.Seconds()
		} else if f, err := strconv.ParseFloat(interval, 64); err == nil {
			seconds = f
		}
	case json.Number:
		seconds, _ = interval.Float64()
	case float64:
		seconds = interval
	}
	if seconds > 0 {
		return 1 / seconds, true
	}
	return 0, false
}

// periodText formats a duration in seconds for people: "10 ms", "2.5 s",
// "5 min", "1 h".
func periodText(seconds float64) string {
	trim := func(v float64) string {
		v = roundSig(v, 3)
		s := strconv.FormatFloat(v, 'f', 3, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		return s
	}
	switch {
	case seconds < 1e-3:
		return trim(seconds*1e6) + " µs"
	case seconds < 1:
		return trim(seconds*1e3) + " ms"
	case seconds < 60:
		return trim(seconds) + " s"
	case seconds < 3600:
		return trim(seconds/60) + " min"
	case seconds < 86400:
		return trim(seconds/3600) + " h"
	}
	if days := trim(seconds / 86400); days != "1" {
		return days + " days"
	}
	return "1 day"
}

// roundSig rounds to the given number of significant digits.
func roundSig(v float64, digits int) float64 {
	if v == 0 || math.IsInf(v, 0) || math.IsNaN(v) {
		return v
	}
	scale := math.Pow(10, float64(digits-1)-math.Floor(math.Log10(math.Abs(v))))
	return math.Round(v*scale) / scale
}

func hzText(hz float64) string {
	hz = roundSig(hz, 3)
	switch {
	case hz >= 100:
		return strconv.FormatFloat(hz, 'f', -1, 64) + " Hz"
	case hz >= 1:
		return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(hz, 'f', 2, 64), "0"), ".") + " Hz"
	}
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(hz, 'f', 4, 64), "0"), ".") + " Hz"
}

// rateText describes a rate in Hz: "100 Hz (every 10 ms)" for fast metrics,
// "every 10 s (0.1 Hz)" for slow ones.
func rateText(hz float64) string {
	if hz <= 0 || math.IsInf(hz, 0) || math.IsNaN(hz) {
		return ""
	}
	if hz >= 1 {
		return hzText(hz) + " (every " + periodText(1/hz) + ")"
	}
	return "every " + periodText(1/hz) + " (" + hzText(hz) + ")"
}

// metadataRateText describes the declared rate of a metric, or "" if none.
func metadataRateText(metadata map[string]any) string {
	if hz, ok := declaredRate(metadata); ok {
		return rateText(hz)
	}
	return ""
}

type rateMeasurement struct {
	Declared, Measured float64 // Hz; Measured is 0 if it could not be determined
	Samples            uint64
	Window             time.Duration
	Error              string
}

// ratio is measured/declared, 0 if either is unknown.
func (m rateMeasurement) ratio() float64 {
	if m.Declared <= 0 || m.Measured <= 0 {
		return 0
	}
	return m.Measured / m.Declared
}

// mismatch reports whether the measured rate deviates from the declared one
// by more than rateTolerance, given enough samples.
func (m rateMeasurement) mismatch() bool {
	if m.Samples < rateMinSamples || m.Measured <= 0 || m.Declared <= 0 {
		return false
	}
	r := m.ratio()
	return r < 1/rateTolerance || r > rateTolerance
}

// measureRate counts the samples stored for a metric in a recent window and
// divides by the time the data covers. The window holds about rateSamples
// samples at the declared rate, between one minute and one hour.
func (s *service) measureRate(ctx context.Context, name string, metadata map[string]any) rateMeasurement {
	result := rateMeasurement{}
	result.Declared, _ = declaredRate(metadata)
	window := 5 * time.Minute
	if result.Declared > 0 {
		window = time.Duration(rateSamples / result.Declared * float64(time.Second))
	}
	window = min(max(window, time.Minute), time.Hour)
	result.Window = window
	if s.history == nil {
		result.Error = "history is not available"
		return result
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	end := time.Now()
	resp, _, err := s.history.Request(rctx, name, end.Add(-window), end, 0, metricq.HistoryRequestTypeAggregate)
	switch {
	case err != nil:
		result.Error = err.Error()
		return result
	case resp.GetError() != "":
		result.Error = resp.GetError()
		return result
	case len(resp.GetAggregate()) == 0:
		return result
	}
	agg := resp.GetAggregate()[0]
	result.Samples = agg.GetCount()
	if active := time.Duration(agg.GetActiveTime()); active > 0 && result.Samples > 0 {
		result.Measured = float64(result.Samples) / active.Seconds()
	}
	return result
}

// metricRate answers the sampling-rate tile of the metric page as a
// fragment: the measured rate next to the declared one.
func (u *ui) metricRate(w http.ResponseWriter, r *http.Request, name string) {
	metadata, err := u.service.metric(r.Context(), name)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	m := u.service.measureRate(r.Context(), name, metadata)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	badge := func(class, text string) {
		fmt.Fprintf(w, `<span class="badge %s">%s</span>`, class, template.HTMLEscapeString(text))
	}
	switch {
	case m.Error != "":
		badge("text-bg-danger", "not measurable: "+m.Error)
	case m.Samples == 0:
		badge("text-bg-warning", "no samples stored in the last "+periodText(m.Window.Seconds()))
	case m.Measured <= 0 || m.Samples < 2:
		badge("text-bg-warning", fmt.Sprintf("only %d sample in the last %s", m.Samples, periodText(m.Window.Seconds())))
	case m.mismatch():
		badge("text-bg-danger", "measured "+rateText(m.Measured))
		fmt.Fprintf(w, `<small class="text-secondary d-block">%.0f%% of the declared rate, %d samples in the last %s</small>`, m.ratio()*100, m.Samples, template.HTMLEscapeString(periodText(m.Window.Seconds())))
	case m.Declared <= 0:
		badge("text-bg-light", "measured "+rateText(m.Measured))
		fmt.Fprint(w, `<small class="text-secondary d-block">no rate declared to compare with</small>`)
	default:
		badge("text-bg-success", "measured "+rateText(m.Measured))
		fmt.Fprintf(w, `<small class="text-secondary d-block">matches the declared rate (%d samples in the last %s)</small>`, m.Samples, template.HTMLEscapeString(periodText(m.Window.Seconds())))
	}
}

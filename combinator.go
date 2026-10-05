package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// metricq-gombinator reports the state of its workers (one per combined
// metric) at GET <observe address>/debug/state. WIZARD_COMBINATOR_STATE maps
// transformer tokens to these addresses.

type combinatorStatus struct {
	Name            string         `json:"name"`
	PendingEvents   int            `json:"pendingEvents"`
	InputQueues     map[string]int `json:"inputQueues"`
	MaxInputQueue   int            `json:"maxInputQueue"`
	WaitingFor      []string       `json:"waitingFor"`
	Processing      bool           `json:"processing"`
	ProcessedInputs uint64         `json:"processedInputs"`
	ProducedOutputs uint64         `json:"producedOutputs"`
	LastInput       time.Time      `json:"lastInput"`
	LastOutput      time.Time      `json:"lastOutput"`
	LastError       string         `json:"lastError"`
}

// combinatorState returns the worker states of a transformer, or nil when no
// state address is configured for it.
func (s *service) combinatorState(ctx context.Context, token string) (map[string]combinatorStatus, error) {
	base := s.cfg.CombinatorURLs[token]
	if base == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/debug/state", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", base, resp.Status)
	}
	var state struct {
		Metrics map[string]combinatorStatus `json:"metrics"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		return nil, fmt.Errorf("%s: %w", base, err)
	}
	if state.Metrics == nil {
		state.Metrics = map[string]combinatorStatus{}
	}
	return state.Metrics, nil
}

// parseTokenURLs reads "token=url,token=url".
func parseTokenURLs(v string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(v, ",") {
		token, address, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && strings.TrimSpace(token) != "" && strings.TrimSpace(address) != "" {
			out[strings.TrimSpace(token)] = strings.TrimSpace(address)
		}
	}
	return out
}

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// codexLink opens metrics in metricq-codex for the last hour; codex encodes
// its view as base64 JSON in the state parameter.
func codexLink(base string, metrics []string) string {
	m := make([]map[string]string, len(metrics))
	for i, name := range metrics {
		m[i] = map[string]string{"n": name}
	}
	state, _ := json.Marshal(map[string]any{"v": 1, "m": m, "r": map[string]any{"a": 1, "u": "h"}})
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "state=" + url.QueryEscape(base64.StdEncoding.EncodeToString(state))
}

// checkCombinators reports, for transformers with a state address, workers
// with errors or backlogs and configured metrics without a worker.
func (s *service) checkCombinators(ctx context.Context, c *issueChecker) {
	for token := range s.cfg.CombinatorURLs {
		states, err := s.combinatorState(ctx, token)
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		c.set(ctx, err != nil, "state_unreachable", "warning", "client", token, nil, map[string]any{"error": errText})
		if err != nil {
			continue
		}
		config, _, err := s.loadDoc(ctx, "config", token)
		if err != nil || config == nil {
			continue
		}
		configured := map[string]bool{}
		for _, name := range metricNamesFromConfig(config) {
			configured[name] = true
		}
		// metrics removed from the configuration
		for _, doc := range c.store.snapshot() {
			kind, name := fmt.Sprint(doc["type"]), fmt.Sprint(doc["scope"])
			if strings.HasPrefix(kind, "combinator_") && doc["source"] == token && !configured[name] {
				c.store.set(ctx, false, kind, "", "metric", name, nil)
			}
		}
		for _, name := range metricNamesFromConfig(config) {
			state, ok := states[name]
			extra := map[string]any{"source": token}
			c.set(ctx, !ok, "combinator_no_worker", "warning", "metric", name, nil, extra)
			c.set(ctx, ok && state.LastError != "", "combinator_error", "error", "metric", name, nil, map[string]any{"source": token, "error": state.LastError})
			c.set(ctx, ok && state.PendingEvents >= s.cfg.BacklogThreshold, "combinator_backlog", "warning", "metric", name, nil, map[string]any{"source": token, "pending_events": state.PendingEvents, "waiting_for": state.WaitingFor})
		}
	}
}

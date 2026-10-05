package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The Inbox lists proposals computed from the current state and the rules.
// Nothing is applied without review; see docs/usage/inbox.md.

const (
	proposalPersist  = "persist"
	proposalLiveOnly = "live-only"
	proposalField    = "field"
	proposalDelete   = "delete"
	proposalArchive  = "archive"
	proposalDBClean  = "db-clean"

	inboxStaleAge     = 30 * 24 * time.Hour
	inboxUnmatchedMax = 200
	allDocsChunk      = 5000
)

type proposalMetric struct {
	Name, Detail string
}

type proposal struct {
	// Key identifies the group when it is applied: "<kind>:<argument>".
	Key, Kind, Title, Why string
	Metrics               []proposalMetric
}

type inbox struct {
	Proposals []proposal
	// Unmatched are undecided metrics no rule decides about.
	Unmatched      []string
	UnmatchedTotal int
	Ignored        int
	Warnings       []string
}

func (s *service) resolveAll(ctx context.Context, args map[string]any) (managerMetricList, error) {
	var list managerMetricList
	err := s.managerRPC(ctx, "metrics.resolve", withArgs(args, map[string]any{"limit": nil}), &list)
	if err == nil && list.Total == nil {
		err = fmt.Errorf("the Inbox needs a metricq-manager with lifecycle filters (states, missing); update the manager")
	}
	return list, err
}

// missingMetadata returns the names without a metadata document.
func (s *service) missingMetadata(ctx context.Context, names []string) ([]string, error) {
	missing := []string{}
	for start := 0; start < len(names); start += allDocsChunk {
		chunk := names[start:min(start+allDocsChunk, len(names))]
		var answer struct {
			Rows []struct {
				Key   string `json:"key"`
				Error string `json:"error"`
			} `json:"rows"`
		}
		if err := s.couch.request(ctx, "POST", "/metadata/_all_docs", map[string]any{"keys": chunk}, &answer); err != nil {
			return nil, err
		}
		for _, row := range answer.Rows {
			if row.Error != "" {
				missing = append(missing, row.Key)
			}
		}
	}
	return missing, nil
}

// databaseMetrics maps each metric listed in a db-* configuration to its
// databases.
func databaseMetrics(dbs []map[string]any) map[string][]string {
	out := map[string][]string{}
	for _, db := range dbs {
		for _, name := range metricNamesFromConfig(db) {
			out[name] = append(out[name], fmt.Sprint(db["id"]))
		}
	}
	return out
}

func (s *service) inbox(ctx context.Context) (*inbox, error) {
	rules, err := s.rules(ctx)
	if err != nil {
		return nil, err
	}
	dbs, err := configsByPrefix(ctx, s.couch, "db-")
	if err != nil {
		return nil, err
	}
	inDatabase := databaseMetrics(dbs)
	box := &inbox{}
	groups := map[string]*proposal{}
	add := func(key, kind, title, why string, metric proposalMetric) {
		p := groups[key]
		if p == nil {
			p = &proposal{Key: key, Kind: kind, Title: title, Why: why}
			groups[key] = p
		}
		p.Metrics = append(p.Metrics, metric)
	}

	// decisions about undecided metrics: the first matching rule wins
	undecided, err := s.resolveAll(ctx, map[string]any{"states": []string{"undecided"}, "historic": false})
	if err != nil {
		return nil, err
	}
	for _, m := range undecided.Metrics {
		if dbs := inDatabase[m.Name]; len(dbs) > 0 {
			continue // configured, waiting for the database to subscribe
		}
		decided := false
		for i := range rules {
			r := &rules[i]
			if !r.Enabled || r.regex == nil || (r.Action != ruleActionPersist && r.Action != ruleActionLiveOnly && r.Action != ruleActionIgnore) {
				continue
			}
			if _, ok := r.match(m.Name, m.Metadata); !ok {
				continue
			}
			decided = true
			switch r.Action {
			case ruleActionPersist:
				entry, err := r.entry(m.Name, m.Metadata)
				if err != nil {
					box.Warnings = append(box.Warnings, fmt.Sprintf("rule %q: %v", r.Name, err))
					break
				}
				add(proposalPersist+":"+r.ID, proposalPersist, "Store in "+r.Database, "rule "+r.Name,
					proposalMetric{m.Name, fmt.Sprintf("%s … %s ×%d", time.Duration(entry.Min), time.Duration(entry.Max), entry.Factor)})
			case ruleActionLiveOnly:
				add(proposalLiveOnly+":"+r.ID, proposalLiveOnly, "Mark live-only", "rule "+r.Name, proposalMetric{Name: m.Name})
			case ruleActionIgnore:
				box.Ignored++
			}
			break
		}
		if !decided {
			box.UnmatchedTotal++
			if len(box.Unmatched) < inboxUnmatchedMax {
				box.Unmatched = append(box.Unmatched, m.Name)
			}
		}
	}

	// missing taxonomy fields, from set-fields rules
	type fieldQuery struct{ field, source string }
	candidates := map[fieldQuery]managerMetricList{}
	for i := range rules {
		r := &rules[i]
		if !r.Enabled || r.regex == nil || r.Action != ruleActionFields {
			continue
		}
		for field := range r.Fields {
			key := fieldQuery{field, r.Source}
			list, ok := candidates[key]
			if !ok {
				args := map[string]any{"states": catalogStates[catalogStateAll], "historic": nil, "missing": []string{field}}
				if r.Source != "" {
					args["filter"] = map[string]any{"source": r.Source}
				}
				if list, err = s.resolveAll(ctx, args); err != nil {
					return nil, err
				}
				candidates[key] = list
			}
			for _, m := range list.Metrics {
				captures, ok := r.match(m.Name, m.Metadata)
				if !ok {
					continue
				}
				value := r.fieldValues(captures)[field]
				add(proposalField+":"+field+"="+value, proposalField, fmt.Sprintf("Set %s=%s", field, value), "rule "+r.Name, proposalMetric{Name: m.Name})
			}
		}
	}

	// clean-up: metrics of sources that are gone
	clients := map[string]bool{}
	if configs, err := s.couch.list(ctx, "config"); err == nil {
		for _, c := range configs {
			clients[fmt.Sprint(c["id"])] = true
		}
	}
	if round, err := s.lastDiscovery(ctx); err == nil && round != nil {
		for _, token := range round.Answered {
			clients[token] = true
		}
	}
	live, err := s.resolveAll(ctx, map[string]any{"states": []string{"live", "undecided"}, "historic": false})
	if err != nil {
		return nil, err
	}
	for _, m := range live.Metrics {
		source, ok := metricSource(m.Metadata)
		if ok && !clients[source] && len(inDatabase[m.Name]) == 0 {
			add(proposalDelete+":gone-source", proposalDelete, "Delete metadata of metrics whose source is gone", "source neither configured nor answering discovery", proposalMetric{m.Name, source})
		}
	}

	// clean-up: database entries without metadata
	for _, db := range dbs {
		token := fmt.Sprint(db["id"])
		missing, err := s.missingMetadata(ctx, metricNamesFromConfig(db))
		if err != nil {
			return nil, err
		}
		for _, name := range missing {
			add(proposalDBClean+":"+token, proposalDBClean, "Remove entries without metadata from "+token, "no metadata document", proposalMetric{Name: name})
		}
	}

	// clean-up: no data for a long time
	if issues, err := s.couch.list(ctx, "issues"); err == nil {
		for _, issue := range issues {
			if issue["type"] != "stale" || issue["scope_type"] != "metric" {
				continue
			}
			last, err := time.Parse(time.RFC3339, fmt.Sprint(issue["last_timestamp"]))
			if err == nil && time.Since(last) > inboxStaleAge {
				add(proposalArchive+":stale", proposalArchive, "Archive metrics without data for 30 days", "health scan: stale", proposalMetric{fmt.Sprint(issue["scope"]), "last value " + last.Format("2006-01-02")})
			}
		}
	}

	// hints: combined metrics with missing inputs
	if transformers, err := configsByPrefix(ctx, s.couch, "transformer-"); err == nil {
		for _, t := range transformers {
			metrics, _ := t["metrics"].(map[string]any)
			inputs := map[string][]string{}
			for name, raw := range metrics {
				entry, _ := raw.(map[string]any)
				for _, input := range expressionInputs(entry["expression"]) {
					inputs[input] = append(inputs[input], name)
				}
			}
			names := make([]string, 0, len(inputs))
			for input := range inputs {
				names = append(names, input)
			}
			sort.Strings(names)
			missing, err := s.missingMetadata(ctx, names)
			if err != nil {
				return nil, err
			}
			for _, input := range missing {
				box.Warnings = append(box.Warnings, fmt.Sprintf("%s: %s uses %s, which has no metadata", t["id"], strings.Join(inputs[input], ", "), input))
			}
		}
	}

	for _, p := range groups {
		sort.Slice(p.Metrics, func(i, j int) bool { return p.Metrics[i].Name < p.Metrics[j].Name })
		box.Proposals = append(box.Proposals, *p)
	}
	order := map[string]int{proposalPersist: 0, proposalLiveOnly: 1, proposalField: 2, proposalDBClean: 3, proposalDelete: 4, proposalArchive: 5}
	sort.Slice(box.Proposals, func(i, j int) bool {
		a, b := box.Proposals[i], box.Proposals[j]
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Key < b.Key
	})
	return box, nil
}

// expressionInputs lists the metric names in a combinator expression.
func expressionInputs(expression any) []string {
	switch e := expression.(type) {
	case string:
		return []string{e}
	case map[string]any:
		out := []string{}
		for _, key := range []string{"inputs", "left", "right", "input"} {
			switch v := e[key].(type) {
			case []any:
				for _, input := range v {
					out = append(out, expressionInputs(input)...)
				}
			case nil:
			default:
				out = append(out, expressionInputs(v)...)
			}
		}
		return out
	}
	return nil
}

// planProposal plans applying a proposal to the chosen metrics.
func (s *service) planProposal(ctx context.Context, key string, names []string) (*changePlan, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("select at least one metric")
	}
	kind, arg, _ := strings.Cut(key, ":")
	var plan *changePlan
	var err error
	switch kind {
	case proposalPersist:
		var r rule
		if r, err = s.rule(ctx, arg); err != nil {
			return nil, fmt.Errorf("rule %s: %w", arg, err)
		}
		metadata, err := s.metricsByNames(ctx, names)
		if err != nil {
			return nil, err
		}
		entries := []dbEntry{}
		for _, name := range names {
			entry, err := r.entry(name, metadata[name])
			if err != nil {
				return nil, err
			}
			entries = append(entries, entry)
		}
		if plan, err = s.planDatabaseAssign(ctx, r.Database, entries); err == nil {
			plan.ReconfigureDefault = true
			plan.Summary += " (rule " + r.Name + ")"
		}
	case proposalLiveOnly:
		plan, err = s.planLifecycle(ctx, names, "live-only")
	case proposalDelete:
		plan, err = s.planLifecycle(ctx, names, "delete")
	case proposalArchive:
		plan, err = s.planLifecycle(ctx, names, "archive")
	case proposalField:
		field, value, ok := strings.Cut(arg, "=")
		if !ok {
			return nil, fmt.Errorf("invalid proposal")
		}
		plan, err = s.planSetField(ctx, names, field, &value)
	case proposalDBClean:
		remove := map[string]bool{}
		for _, name := range names {
			remove[name] = true
		}
		plan, err = s.planConfigEdit(ctx, arg, "database", fmt.Sprintf("Remove %d entries without metadata from %s", len(names), arg), func(config map[string]any) error {
			switch metrics := config["metrics"].(type) {
			case map[string]any:
				for name := range remove {
					delete(metrics, name)
				}
			case []any:
				kept := []any{}
				for _, m := range metrics {
					name, _ := m.(string)
					if obj, ok := m.(map[string]any); ok {
						name = fmt.Sprint(obj["name"])
					}
					if !remove[name] {
						kept = append(kept, m)
					}
				}
				config["metrics"] = kept
			default:
				return fmt.Errorf("%s has no metric list", arg)
			}
			return nil
		})
	default:
		return nil, fmt.Errorf("unknown proposal %q", key)
	}
	if plan != nil {
		plan.Return = "/inbox"
	}
	return plan, err
}

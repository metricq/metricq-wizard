package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Curation of the metadata taxonomy: coverage, values, near-duplicates and
// assigning fields. See docs/usage/metadata.md.

// missingValue as a facet value selects metrics without a value.
const missingValue = "__missing__"

// assignableFields are the taxonomy fields the wizard sets; source is
// reserved by the manager.
func assignableField(field string) bool {
	if field == "source" {
		return false
	}
	for _, f := range taxonomyFields {
		if f == field {
			return true
		}
	}
	return false
}

type fieldCoverage struct {
	Field  string `json:"field"`
	Count  int    `json:"count"`
	Values int    `json:"values"`
}

type coverage struct {
	Total  int             `json:"total"`
	Fields []fieldCoverage `json:"fields"`
}

func (c fieldCoverage) Percent(total int) int {
	if total == 0 {
		return 0
	}
	return c.Count * 100 / total
}

func (s *service) coverage(ctx context.Context, q catalogQuery) (coverage, error) {
	var answer coverage
	err := s.managerRPC(ctx, "metrics.coverage", withArgs(scopeArgs(q, "", nil), map[string]any{"fields": taxonomyFields}), &answer)
	return answer, err
}

// fieldValues returns all values of a field with their number of metrics.
func (s *service) fieldValues(ctx context.Context, q catalogQuery, field string) ([]facetValue, error) {
	var answer struct {
		Values []facetValue `json:"values"`
	}
	err := s.managerRPC(ctx, "metrics.suggest", withArgs(scopeArgs(q, "f."+field, nil), map[string]any{"field": field, "limit": nil}), &answer)
	return answer.Values, err
}

// similarityKey reduces a value to lower-case letters and digits, so that
// "Room 1", "room1" and "ROOM-1" share a key.
func similarityKey(value string) string {
	var b strings.Builder
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// similarGroups returns the groups of at least two values with the same
// similarity key, most used value first in each group.
func similarGroups(values []facetValue) [][]facetValue {
	groups := map[string][]facetValue{}
	for _, v := range values {
		key := similarityKey(v.Value)
		groups[key] = append(groups[key], v)
	}
	out := [][]facetValue{}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		sort.Slice(group, func(i, j int) bool {
			if group[i].Count == group[j].Count {
				return group[i].Value < group[j].Value
			}
			return group[i].Count > group[j].Count
		})
		out = append(out, group)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].Value < out[j][0].Value })
	return out
}

// planSetField sets (value != nil) or removes a taxonomy field of metrics.
func (s *service) planSetField(ctx context.Context, names []string, field string, value *string) (*changePlan, error) {
	if !assignableField(field) {
		return nil, fmt.Errorf("%q is not an assignable taxonomy field", field)
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("select at least one metric")
	}
	summary := fmt.Sprintf("Remove %s from %d metrics", field, len(names))
	if value != nil {
		if strings.TrimSpace(*value) == "" {
			return nil, fmt.Errorf("value is empty; use remove to delete the field")
		}
		summary = fmt.Sprintf("Set %s=%s for %d metrics", field, *value, len(names))
	}
	if len(names) == 1 {
		summary = strings.Replace(summary, "1 metrics", names[0], 1)
	}
	plan := &changePlan{Kind: "metadata", Summary: summary, Skipped: map[string]string{}}
	for _, name := range names {
		doc, err := s.planEdit(ctx, "metadata", name, func(d map[string]any) (map[string]any, error) {
			if d == nil {
				return nil, fmt.Errorf("metadata not found")
			}
			if value == nil {
				delete(d, field)
			} else {
				d[field] = *value
			}
			return d, nil
		})
		if err != nil {
			plan.Skipped[name] = err.Error()
			continue
		}
		plan.Docs = append(plan.Docs, doc)
	}
	return plan, nil
}

// planUnify replaces the values from of a field by to, in all metrics.
func (s *service) planUnify(ctx context.Context, field string, from []string, to string) (*changePlan, error) {
	if len(from) == 0 {
		return nil, fmt.Errorf("choose the values to replace")
	}
	var list managerMetricList
	if err := s.managerRPC(ctx, "metrics.resolve", map[string]any{
		"filter": map[string]any{field: from}, "states": catalogStates[catalogStateAll], "historic": nil, "limit": nil,
	}, &list); err != nil {
		return nil, err
	}
	names := []string{}
	for _, m := range list.Metrics {
		names = append(names, m.Name)
	}
	plan, err := s.planSetField(ctx, names, field, &to)
	if err == nil {
		plan.Summary = fmt.Sprintf("Unify %s: %s → %s (%d metrics)", field, strings.Join(from, ", "), to, len(names))
	}
	return plan, err
}

// wizardField describes the last change of a metadata field through the
// wizard.
type wizardField struct {
	ChangeID, User, Time string
	Value                any
	// Overwritten: the current value differs from what the wizard set.
	Overwritten bool
}

// wizardFields finds, for each field of a metric's metadata, the newest
// applied change that set or removed it. changes are newest first.
func wizardFields(changes []*changeRecord, metric string, current map[string]any) map[string]wizardField {
	out := map[string]wizardField{}
	for _, change := range changes {
		if change.Status != changeApplied {
			continue
		}
		for _, d := range change.Docs {
			if d.DB != "metadata" || d.ID != metric || d.Result != "ok" {
				continue
			}
			for _, diff := range d.Diff() {
				field := strings.SplitN(diff.Path, ".", 2)[0]
				if _, seen := out[field]; seen || field == "" {
					continue
				}
				var value any
				if d.After != nil {
					value = d.After[field]
				}
				out[field] = wizardField{ChangeID: change.ID, User: change.User, Time: change.Time, Value: value, Overwritten: jsonText(value) != jsonText(current[field])}
			}
		}
	}
	return out
}

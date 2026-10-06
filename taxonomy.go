package main

import (
	"context"
	"sort"
	"strings"
	"unicode"
)

// Curation of the metadata taxonomy: coverage, values, near-duplicates and
// assigning fields. See docs/usage/metadata.md.

// missingValue as a facet value selects metrics without a value.
const missingValue = "__missing__"

func taxonomyField(field string) bool {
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

package main

import (
	"fmt"
	"testing"
)

func TestCombinedPageFiltersAndPages(t *testing.T) {
	metrics := map[string]any{}
	states := map[string]combinatorStatus{}
	for i := range 120 {
		name := fmt.Sprintf("room.%03d.power", i)
		metrics[name] = map[string]any{"expression": map[string]any{"operation": "sum", "inputs": []any{"a"}}, "metadata": map[string]any{"unit": "W"}}
		switch {
		case i == 7:
			states[name] = combinatorStatus{LastError: "boom"}
		case i == 8: // no worker
		default:
			states[name] = combinatorStatus{}
		}
	}
	config := map[string]any{"metrics": metrics}

	p := buildCombinedPage("transformer-x", config, states, "", false, 0)
	if p.All != 120 || p.Total != 120 || len(p.Rows) != combinedPageSize || p.NextOffset != combinedPageSize || p.Problems != 2 {
		t.Fatalf("first page: all=%d total=%d rows=%d next=%d problems=%d", p.All, p.Total, len(p.Rows), p.NextOffset, p.Problems)
	}
	if p.Rows[0].Name != "room.000.power" || p.Rows[0].Unit != "W" || p.Rows[0].Summary == "" {
		t.Fatalf("row = %+v", p.Rows[0])
	}
	last := buildCombinedPage("transformer-x", config, states, "", false, 100)
	if len(last.Rows) != 20 || last.NextOffset != -1 || last.First != 101 || last.Last != 120 {
		t.Fatalf("last page: %+v", last)
	}
	problems := buildCombinedPage("transformer-x", config, states, "", true, 0)
	if problems.Total != 2 || problems.Rows[0].Worker == nil || problems.Rows[1].Worker != nil {
		t.Fatalf("problems: %+v", problems.Rows)
	}
	found := buildCombinedPage("transformer-x", config, states, "011 POWER", false, 0)
	if found.Total != 1 || found.Rows[0].Name != "room.011.power" {
		t.Fatalf("filter: %+v", found.Rows)
	}
	unknown := buildCombinedPage("transformer-x", config, nil, "", true, 0)
	if unknown.HasStates || unknown.Total != 0 || unknown.Problems != 0 {
		t.Fatalf("without states nothing is a problem: %+v", unknown)
	}
}

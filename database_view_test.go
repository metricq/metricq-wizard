package main

import (
	"fmt"
	"testing"
)

func TestDatabaseViewPaging(t *testing.T) {
	metrics := map[string]any{}
	for i := 0; i < 250; i++ {
		metrics[fmt.Sprintf("m%03d.power", i)] = map[string]any{"interval_min": 10.0, "interval_max": 1000.0, "interval_factor": 10.0}
	}
	v := newDatabaseView(map[string]any{"metrics": metrics})
	p := v.page("db-x", "", false, 0)
	if len(p.Rows) != dbPageSize || p.First != 1 || p.Last != 100 || p.NextOffset != 100 || p.Total != 250 {
		t.Fatalf("first page: first=%d last=%d next=%d total=%d", p.First, p.Last, p.NextOffset, p.Total)
	}
	p = v.page("db-x", "", false, 200)
	if len(p.Rows) != 50 || p.NextOffset != -1 || p.PrevOffset != 100 {
		t.Fatalf("last page: rows=%d next=%d prev=%d", len(p.Rows), p.NextOffset, p.PrevOffset)
	}
	p = v.page("db-x", "M01 power", false, 0)
	if p.Total != 10 || p.Rows[0].Name != "m010.power" {
		t.Fatalf("filter: total=%d", p.Total)
	}
}

func TestDatabaseView(t *testing.T) {
	cfg := cfgFrom(t, `{"type":"file","threads":4,"password":"x","metrics":{
		"b.power":{"mode":"RW","interval_min":400000000,"interval_max":400000000000000,"interval_factor":10},
		"a.stored":{"input":"a.real","interval_min":1000000000,"interval_max":100000000000,"interval_factor":10},
		"c.bad":{"interval_min":5,"interval_max":1000,"interval_factor":10}}}`)
	v := newDatabaseView(cfg)
	types := map[string]string{}
	for _, f := range v.Fields {
		types[f.Key] = f.Type + "=" + f.Value
	}
	if len(v.Fields) != 3 || types["password"] != "password=" || types["threads"] != "number=4" || types["type"] != "text=file" {
		t.Fatalf("fields = %v", types)
	}
	if v.Metrics[0].Name != "a.stored" || v.Metrics[0].Input != "a.real" || v.Metrics[0].Levels != 3 {
		t.Fatalf("hta-s3 entry = %+v", v.Metrics[0])
	}
	power := v.Metrics[1]
	if power.Min != "400 ms" || power.Max != "4.63 days" || power.Levels != 7 || power.Mode != "RW" {
		t.Fatalf("power = %+v", power)
	}
	if v.Problems != 1 || v.Metrics[2].Invalid == "" {
		t.Fatalf("interval_min not divisible by the factor must be reported: %+v", v.Metrics[2])
	}
	v.markBindings([]string{"b.power"})
	if v.Unbound != 2 || !v.Metrics[0].Unbound || v.Metrics[1].Unbound {
		t.Fatalf("bindings: %+v", v.Metrics)
	}
	if p := v.page("db-x", "", true, 0); p.Total != 2 || p.All != 3 {
		t.Fatalf("only unbound: %+v", p)
	}
	if list := newDatabaseView(cfgFrom(t, `{"metrics":["x","y"]}`)); !list.ListOnly || len(list.Metrics) != 2 {
		t.Fatalf("list form = %+v", list)
	}
}

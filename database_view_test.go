package main

import "testing"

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
	if list := newDatabaseView(cfgFrom(t, `{"metrics":["x","y"]}`)); !list.ListOnly || len(list.Metrics) != 2 {
		t.Fatalf("list form = %+v", list)
	}
}

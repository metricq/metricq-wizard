package main

import "testing"

func TestLocateInConfigRanksSharedNameParts(t *testing.T) {
	config := map[string]any{
		"type":   "source-example",
		"prefix": "site",
		"hosts": []any{
			map[string]any{"name": "rack1", "objects": map[string]any{"in": map[string]any{"suffix": "octets"}}},
			map[string]any{"name": "rack2", "prefix": "site.room", "objects": map[string]any{"out": map[string]any{"suffix": "octets"}}},
		},
		"vhosts": map[string]any{
			"main": map[string]any{"exchanges": map[string]any{"metricq.data": map[string]any{"rates": []any{"publish_in"}}}},
		},
	}
	hits := locateInConfig("source-x", config, "site.room.rack2.out.octets")
	if len(hits) == 0 || hits[0].Group != "hosts" || hits[0].Key != "1" {
		t.Fatalf("best hit = %+v", hits)
	}
	if hits[0].URL != "/sources/source-x?item=hosts%2F1" {
		t.Fatalf("url = %q", hits[0].URL)
	}

	hits = locateInConfig("source-x", config, "x.main.exchange.metricq_data.publish_in.rate")
	if len(hits) == 0 || hits[0].Group != "vhosts" || hits[0].URL != "/sources/source-x?item=vhosts%2Fmain" {
		t.Fatalf("vhost hit = %+v", hits)
	}
}

func TestLocateInConfigNoMatch(t *testing.T) {
	if hits := locateInConfig("s", map[string]any{"hosts": []any{map[string]any{"name": "a"}}}, "zzz.yyy.xxx"); len(hits) != 0 {
		t.Fatalf("unexpected hits %+v", hits)
	}
}

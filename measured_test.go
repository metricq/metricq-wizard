package main

import (
	"encoding/json"
	"testing"
)

func TestAggregateMessageRates(t *testing.T) {
	var connections []rabbitConnection
	var channels []rabbitChannel
	var queues []rabbitQueueStats
	must := func(raw string, out any) {
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			t.Fatal(err)
		}
	}
	must(`[
		{"name":"a","vhost":"/","client_properties":{"connection_name":"data connection source-x"}},
		{"name":"b","vhost":"/","client_properties":{"connection_name":"management connection source-x"}},
		{"name":"c","vhost":"/"},
		{"name":"d","vhost":"other","client_properties":{"connection_name":"data connection source-y"}},
		{"name":"e","vhost":"/","client_properties":{"connection_name":"Data connection source-cpp"}},
		{"name":"f","vhost":"/","client_properties":{"connection_name":"transformer output transformer-t"}},
		{"name":"g","vhost":"/","client_properties":{"connection_name":"transformer input transformer-t"}}
	]`, &connections)
	must(`[
		{"vhost":"/","connection_details":{"name":"a"},"message_stats":{"publish_details":{"avg_rate":4}}},
		{"vhost":"/","connection_details":{"name":"a"},"message_stats":{"publish_details":{"avg_rate":1.5}}},
		{"vhost":"/","connection_details":{"name":"a"},"message_stats":[]},
		{"vhost":"/","connection_details":{"name":"b"},"message_stats":{"publish_details":{"avg_rate":9}}},
		{"vhost":"/","connection_details":{"name":"c"},"message_stats":{"publish_details":{"avg_rate":9}}},
		{"vhost":"other","connection_details":{"name":"d"},"message_stats":{"publish_details":{"avg_rate":9}}},
		{"vhost":"/","connection_details":{"name":"e"},"message_stats":{"publish_details":{"avg_rate":10}}},
		{"vhost":"/","connection_details":{"name":"f"},"message_stats":{"publish_details":{"avg_rate":0.1}}},
		{"vhost":"/","connection_details":{"name":"g"},"message_stats":{"publish_details":{"avg_rate":9}}}
	]`, &channels)
	must(`[
		{"name":"sink-x-data","message_stats":{"publish_details":{"avg_rate":2}}},
		{"name":"sink-x-1234-data","message_stats":{"publish_details":{"avg_rate":3}}},
		{"name":"sink-x-rpc","message_stats":{"publish_details":{"avg_rate":7}}},
		{"name":"anon-data"}
	]`, &queues)
	m := aggregateMessageRates("/", connections, channels, queues, []string{"source-x", "sink-x"})
	if len(m.Sent) != 3 || m.Sent["source-x"] != 5.5 || m.Sent["source-cpp"] != 10 || m.Sent["transformer-t"] != 0.1 {
		t.Fatalf("sent = %v, want source-x 5.5, source-cpp 10, transformer-t 0.1", m.Sent)
	}
	if len(m.Received) != 2 || m.Received["sink-x"] != 5 || m.Received["anon"] != 0 {
		t.Fatalf("received = %v, want sink-x 5 and anon 0", m.Received)
	}
	nodes := withMeasured([]topologyNode{{Token: "source-x"}, {Token: "sink-x"}, {Token: "other"}}, m)
	if nodes[0].Sent == nil || *nodes[0].Sent != 5.5 || nodes[0].Received != nil || *nodes[1].Received != 5 || nodes[2].Sent != nil {
		t.Fatalf("nodes = %+v", nodes)
	}
}

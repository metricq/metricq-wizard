package main

import "testing"

func TestRabbitBindingsURL(t *testing.T) {
	s := service{cfg: config{RabbitMQAPIURL: "http://rabbit:15672/api/", RabbitMQDataVHost: "/"}}
	got := s.rabbitBindingsURL()
	want := "http://rabbit:15672/api/exchanges/%2F/metricq.data/bindings/source"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveConsumerToken(t *testing.T) {
	tokens := []string{"db-hta-dummy", "db-hta", "sink-test"}
	for _, tc := range []struct{ queue, want string }{
		{"db-hta-dummy-data", "db-hta-dummy"},
		{"db-hta-dummy-worker-123-data", "db-hta-dummy"},
		{"sink-test-data", "sink-test"},
	} {
		got, ok := resolveConsumerToken(tc.queue, tokens)
		if !ok || got != tc.want {
			t.Errorf("resolveConsumerToken(%q) = %q, %v; want %q", tc.queue, got, ok, tc.want)
		}
	}
	if got, ok := resolveConsumerToken("unknown-data", tokens); ok || got != "unknown" {
		t.Errorf("unknown queue = %q, %v", got, ok)
	}
}

package main

import "testing"

func TestValidClientToken(t *testing.T) {
	for _, token := range []string{"sink-example", "transformer-go-combinator", "db-test"} {
		if !validClientToken(token) {
			t.Errorf("valid token rejected: %q", token)
		}
	}
	for _, token := range []string{"", "bad/token", "bad\nname", "bad\\name"} {
		if validClientToken(token) {
			t.Errorf("invalid token accepted: %q", token)
		}
	}
}

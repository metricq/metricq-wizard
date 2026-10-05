package main

import "testing"

func TestWebsocketAcceptRFCExample(t *testing.T) {
	got := websocketAccept("dGhlIHNhbXBsZSBub25jZQ==")
	if want := "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="; got != want {
		t.Fatalf("accept = %q, want %q", got, want)
	}
}

func TestHeaderToken(t *testing.T) {
	if !headerToken("keep-alive, Upgrade", "upgrade") {
		t.Fatal("upgrade token not found")
	}
	if headerToken("keep-alive", "upgrade") {
		t.Fatal("unexpected upgrade token")
	}
}

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCouchListUsesIncludeDocsAndSkipsDesignDocs(t *testing.T) {
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/config/_all_docs" || r.URL.Query().Get("include_docs") != "true" {
			t.Fatalf("unexpected URL: %s", r.URL.String())
		}
		var body strings.Builder
		_ = json.NewEncoder(&body).Encode(map[string]any{"rows": []any{map[string]any{"id": "_design/index", "doc": map[string]any{}}, map[string]any{"id": "source-a", "doc": map[string]any{"type": "source"}}}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body.String())), Header: make(http.Header)}, nil
	})
	c, _ := newCouch("http://couch.invalid", time.Second)
	c.client.Transport = transport
	docs, err := c.list(context.Background(), "config")
	if err != nil || len(docs) != 1 || docs[0]["id"] != "source-a" {
		t.Fatalf("docs=%v err=%v", docs, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStripCouchKeepsOnlyConfiguration(t *testing.T) {
	d := stripCouch(map[string]any{"_id": "x", "_rev": "1-a", "x-metricq-id": "x", "type": "source"})
	if len(d) != 1 || d["type"] != "source" {
		t.Fatalf("unexpected result: %#v", d)
	}
}

func TestGetBackupRejectsDifferentToken(t *testing.T) {
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"_id":"backup-source-a-1","x-metricq-id":"source-a","type":"source"}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	c, _ := newCouch("http://couch.invalid", time.Second)
	c.client.Transport = transport
	s := &service{couch: c}
	if _, err := s.getBackup(context.Background(), "source-b", "backup-source-a-1"); err == nil {
		t.Fatal("backup belonging to another token was accepted")
	}
	if backup, err := s.getBackup(context.Background(), "source-a", "backup-source-a-1"); err != nil || backup["type"] != "source" {
		t.Fatalf("matching backup rejected: backup=%v err=%v", backup, err)
	}
}

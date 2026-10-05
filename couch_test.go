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

func TestCouchDocumentIDEscaping(t *testing.T) {
	for _, id := range []string{"a/b", "a%2Fb", "a b", "a?b#c", "ä.power"} {
		t.Run(id, func(t *testing.T) {
			c, _ := newCouch("http://couch.invalid/proxy%20path", time.Second)
			c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.EscapedPath() != "/proxy%20path/metadata/"+escaped(id) {
					t.Fatalf("incorrect escaped path: %s", r.URL.EscapedPath())
				}
				if r.Method == "DELETE" && r.URL.Query().Get("rev") != "1-x" {
					t.Fatal("missing revision")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"_id":"x"}`)), Header: make(http.Header)}, nil
			})
			if _, err := c.get(context.Background(), "metadata", id); err != nil {
				t.Fatal(err)
			}
			if err := c.put(context.Background(), "metadata", id, map[string]any{}); err != nil {
				t.Fatal(err)
			}
			if err := c.del(context.Background(), "metadata", id, "1-x"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConfigEditPreservesLargeIntegers(t *testing.T) {
	const large = "9007199254740993"
	c, _ := newCouch("http://couch.invalid", time.Second)
	writes := 0
	c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"_rev":"1-x","large":` + large + `,"nested":{"large":` + large + `},"label":"old"}`
		if r.Method == "PUT" {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "9007199254740992") {
				t.Fatalf("rounded integer in %s: %s", r.URL.Path, data)
			}
			if !strings.Contains(string(data), large) {
				t.Fatalf("integer missing in %s: %s", r.URL.Path, data)
			}
			writes++
			body = `{"rev":"2-x"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	s := &service{couch: c}
	plan, err := s.planConfigEdit(context.Background(), "source-a", "edit-config", "Edit label", func(doc map[string]any) error { doc["label"] = "new"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	record, err := s.applyChange(context.Background(), plan, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if writes != 4 {
		t.Fatalf("got %d writes", writes)
	}
	// The persisted record must retain numbers when decoded for rollback.
	data, _ := json.Marshal(record)
	var stored map[string]any
	if err := decodeJSONBytes(data, &stored); err != nil {
		t.Fatal(err)
	}
	restored, err := decodeChange(record.ID, stored)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Docs[0].Before["large"] != json.Number(large) {
		t.Fatalf("record rounded number: %v", restored)
	}
	var editor map[string]any
	if err := decodeJSONBytes([]byte(`{"large":`+large+`}`), &editor); err != nil || editor["large"] != json.Number(large) {
		t.Fatalf("editor: %v, %v", editor, err)
	}
}

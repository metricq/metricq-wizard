package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMarshalOrderedKeepsStoredOrder(t *testing.T) {
	raw := []byte(`{"type":"source-bacnet","vendorSpecificNameSubstitutions":{"zB":"1","aB":"2","mB":"3"},"devices":{"10.0.0.2":{"x":1},"10.0.0.1":{"x":2}},"list":[{"b":1,"a":2}]}`)
	var doc map[string]any
	if err := decodeJSONBytes(raw, &doc); err != nil {
		t.Fatal(err)
	}
	mapAt(doc, "vendorSpecificNameSubstitutions")["new"] = "4"
	delete(mapAt(doc, "vendorSpecificNameSubstitutions"), "aB")
	out, err := marshalOrdered(doc, keyOrderOf(raw))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"source-bacnet","vendorSpecificNameSubstitutions":{"zB":"1","mB":"3","new":"4"},"devices":{"10.0.0.2":{"x":1},"10.0.0.1":{"x":2}},"list":[{"b":1,"a":2}]}`
	if string(out) != want {
		t.Errorf("ordered:\n%s\nwant\n%s", out, want)
	}
	// without a recorded order, the result equals json.Marshal
	plain, _ := json.Marshal(doc)
	if out, _ := marshalOrdered(doc, nil); string(out) != string(plain) {
		t.Errorf("unordered:\n%s\nwant\n%s", out, plain)
	}
	if text := orderedText(doc["vendorSpecificNameSubstitutions"], keyOrderOf(raw), "vendorSpecificNameSubstitutions"); strings.Index(text, "zB") > strings.Index(text, "mB") {
		t.Errorf("text not in stored order:\n%s", text)
	}
}

// A change writes the configuration in the order it was stored in.
func TestPutKeepingOrder(t *testing.T) {
	stored := []byte(`{"_id":"source-b","_rev":"1-a","type":"source-bacnet","vendorSpecificNameSubstitutions":{"zz":"1","aa":"2"}}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			stored, _ = io.ReadAll(r.Body)
		}
		_, _ = w.Write(stored)
	}))
	t.Cleanup(server.Close)
	c, err := newCouch(server.URL, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s := &service{couch: c}
	doc, _ := c.get(context.Background(), "config", "source-b")
	doc["note"] = "x"
	if err := s.putKeepingOrder(context.Background(), "config", "source-b", doc); err != nil {
		t.Fatal(err)
	}
	want := `{"_id":"source-b","_rev":"1-a","type":"source-bacnet","vendorSpecificNameSubstitutions":{"zz":"1","aa":"2"},"note":"x"}`
	if string(stored) != want {
		t.Errorf("stored:\n%s\nwant\n%s", stored, want)
	}
}

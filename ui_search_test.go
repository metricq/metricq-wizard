package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestMatchClients(t *testing.T) {
	all := []uiClient{{ID: "db-hta-dummy"}, {ID: "source-dummy", Active: true, Discovered: true}, {ID: "sink-websocket"}, {ID: "dummyfeed"}, {ID: "source-sysinfo"}}
	got := matchClients(all, "DUMMY")
	want := []string{"dummyfeed", "db-hta-dummy", "source-dummy"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("order: got %v, want %v", got, want)
		}
	}
	if len(matchClients(all, "")) != len(all) {
		t.Fatal("an empty text matches all clients")
	}
	if h := clientHit(got[2]); h.State != "ok" || h.Detail != "" || h.Href != "/clients/source-dummy" {
		t.Fatalf("hit: %+v", h)
	}
}

func TestClientKindAndScope(t *testing.T) {
	for token, want := range map[string][2]string{
		"source-x": {"Source", "source"}, "db-hta": {"Database", "db"}, "transformer-example-combinator": {"Combined", "combined"},
		"transformer-agg": {"Transformer", "client"}, "sink-websocket": {"Sink", "client"}, "manager": {"Client", "client"},
	} {
		if kind, scope := clientKind(token), clientScope(token); kind != want[0] || scope != want[1] {
			t.Errorf("%s: got %s/%s, want %v", token, kind, scope, want)
		}
	}
}

func TestSearchTemplate(t *testing.T) {
	u, err := newUI(&service{}, newStaticAssets(os.DirFS("web"), false))
	if err != nil {
		t.Fatal(err)
	}
	scope, _ := searchScopeByKey("source")
	for _, page := range []searchPage{
		{Scopes: searchScopes},
		{Query: "dum", Scopes: searchScopes, Groups: []searchGroup{{Scope: scope, Hits: []searchHit{{Name: "source-dummy", Href: "/clients/source-dummy", State: "ok", StateText: "Answering"}}, More: 2}}, AllHref: "/metrics?q=dum", AllLabel: "Search all metrics for “dum”"},
		{Query: "zz", Scope: scope, Scoped: true, Scopes: searchScopes},
	} {
		w := httptest.NewRecorder()
		if err := u.templates.ExecuteTemplate(w, "quick_search", page); err != nil {
			t.Fatal(err)
		}
		body := w.Body.String()
		if page.Scoped != !strings.Contains(body, "Search for") {
			t.Errorf("Search for section: %q", body)
		}
		if page.Query == "zz" && !strings.Contains(body, "Nothing found for “zz” in sources.") {
			t.Errorf("empty scoped: %q", body)
		}
		if page.Query == "dum" && (!strings.Contains(body, `data-search-scope="source">2 more`) || !strings.Contains(body, `<i class="ok">`)) {
			t.Errorf("group: %q", body)
		}
	}
}

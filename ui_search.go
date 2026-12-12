package main

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// The search dialog (sidebar field, "/" or Ctrl+K) finds metrics and clients
// by name, grouped by kind: sources, databases, combined metrics, other
// clients and metrics. A scope narrows it to one kind and shows more of it;
// for client kinds an empty text lists them all. Recently visited pages and
// recent searches are kept in the browser (web/ui.js).

const (
	searchGroupLimit = 4
	searchScopeLimit = 30
)

// searchScope is one kind the dialog can search for.
type searchScope struct {
	// Noun is the label inside a sentence, Letter the tile of its hits.
	Key, Label, Noun, Letter string
}

var searchScopes = []searchScope{
	{"metric", "Metrics", "metrics", "M"},
	{"source", "Sources", "sources", "S"},
	{"db", "Databases", "databases", "D"},
	{"combined", "Combined", "combined metrics", "C"},
	{"client", "Other clients", "other clients", "K"},
}

func searchScopeByKey(key string) (searchScope, bool) {
	for _, s := range searchScopes {
		if s.Key == key {
			return s, true
		}
	}
	return searchScope{}, false
}

type searchHit struct {
	Name, Href, Detail string
	// State is "ok", "bad" or "idle" for clients, "" for metrics.
	State, StateText string
}

type searchGroup struct {
	Scope searchScope
	Hits  []searchHit
	More  int
}

type searchPage struct {
	Query  string
	Scope  searchScope
	Scoped bool
	Groups []searchGroup
	Scopes []searchScope
	// AllHref is the full list for the text: the metric search, or the
	// client list of the scoped kind.
	AllHref, AllLabel string
	Error             string
}

// clientScope sorts a client token into a search scope.
func clientScope(token string) string {
	prefix, _, _ := strings.Cut(token, "-")
	switch {
	case prefix == "source":
		return "source"
	case prefix == "db":
		return "db"
	case prefix == "transformer" && strings.Contains(token, "combinator"):
		return "combined"
	}
	return "client"
}

// clientKind names what a client is from its token prefix.
func clientKind(token string) string {
	prefix, _, _ := strings.Cut(token, "-")
	switch prefix {
	case "source":
		return "Source"
	case "db":
		return "Database"
	case "transformer":
		if strings.Contains(token, "combinator") {
			return "Combined"
		}
		return "Transformer"
	case "sink":
		return "Sink"
	}
	return "Client"
}

// matchClients returns the clients whose token contains q, those starting
// with q or with a component starting with q first. An empty q matches all.
func matchClients(all []uiClient, q string) []uiClient {
	q = strings.ToLower(q)
	type hit struct {
		c    uiClient
		rank int
	}
	hits := []hit{}
	for _, c := range all {
		id := strings.ToLower(c.ID)
		i := strings.Index(id, q)
		if i < 0 {
			continue
		}
		rank := 2
		if i == 0 {
			rank = 0
		} else if id[i-1] == '-' || id[i-1] == '.' || id[i-1] == '_' {
			rank = 1
		}
		hits = append(hits, hit{c, rank})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].rank != hits[j].rank {
			return hits[i].rank < hits[j].rank
		}
		return hits[i].c.ID < hits[j].c.ID
	})
	out := make([]uiClient, len(hits))
	for i, h := range hits {
		out[i] = h.c
	}
	return out
}

func clientHit(c uiClient) searchHit {
	// the group already says the kind, except for other clients
	h := searchHit{Name: c.ID, Href: clientURL(c.ID), State: "idle", StateText: "Not discovered"}
	if clientScope(c.ID) == "client" {
		h.Detail = clientKind(c.ID)
	}
	switch {
	case c.Active:
		h.State, h.StateText = "ok", "Answering"
	case c.Discovered:
		h.State, h.StateText = "bad", "Not answering"
	}
	if c.Hostname != "" {
		h.Detail = strings.TrimPrefix(h.Detail+" · "+c.Hostname, " · ")
	}
	return h
}

func (u *ui) quickSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	page := searchPage{Query: q, Scopes: searchScopes}
	page.Scope, page.Scoped = searchScopeByKey(r.URL.Query().Get("scope"))
	limit := searchGroupLimit
	if page.Scoped {
		limit = searchScopeLimit
	}
	wants := func(key string) bool { return !page.Scoped || page.Scope.Key == key }

	groups := map[string]*searchGroup{}
	if (q != "" || page.Scoped) && (!page.Scoped || page.Scope.Key != "metric") {
		all, _, err := u.clientList(r.Context())
		if err != nil {
			page.Error = err.Error()
		}
		for _, c := range matchClients(all, q) {
			key := clientScope(c.ID)
			if !wants(key) {
				continue
			}
			if groups[key] == nil {
				scope, _ := searchScopeByKey(key)
				groups[key] = &searchGroup{Scope: scope}
			}
			g := groups[key]
			if len(g.Hits) < limit {
				g.Hits = append(g.Hits, clientHit(c))
			} else {
				g.More++
			}
		}
	}
	if q != "" && wants("metric") {
		found, err := u.service.metrics(r.Context(), q, "", limit+1)
		if err != nil {
			page.Error = err.Error()
		}
		g := &searchGroup{Scope: searchScopes[0]}
		for name, m := range found {
			source, _ := metricSource(m)
			description, _ := m["description"].(string)
			detail := description
			if detail == "" {
				detail = source
			}
			g.Hits = append(g.Hits, searchHit{Name: name, Href: "/metrics/" + url.PathEscape(name), Detail: detail})
		}
		sort.Slice(g.Hits, func(i, j int) bool { return g.Hits[i].Name < g.Hits[j].Name })
		if len(g.Hits) > limit {
			g.Hits, g.More = g.Hits[:limit], -1 // more than shown, count unknown
		}
		if len(g.Hits) > 0 {
			groups["metric"] = g
		}
	}
	// clients first (there are few, and a name usually means one), metrics last
	for _, key := range []string{"source", "db", "combined", "client", "metric"} {
		if g := groups[key]; g != nil {
			page.Groups = append(page.Groups, *g)
		}
	}
	switch {
	case !page.Scoped || page.Scope.Key == "metric":
		if q != "" {
			page.AllHref, page.AllLabel = "/metrics?q="+url.QueryEscape(q), "Search all metrics for “"+q+"”"
		}
	case page.Scope.Key == "source" || page.Scope.Key == "db":
		page.AllHref, page.AllLabel = "/clients?kind="+page.Scope.Key+"&q="+url.QueryEscape(q), "Open the list of "+page.Scope.Noun
	case page.Scope.Key == "combined":
		page.AllHref, page.AllLabel = "/combined", "Open combined metrics"
	default:
		page.AllHref, page.AllLabel = "/clients?q="+url.QueryEscape(q), "Open the list of all clients"
	}
	u.render(w, r, "quick_search", "Search", page)
}

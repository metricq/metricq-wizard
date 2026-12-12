package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"sync"
)

// The overview (start page) answers "is everything fine, and if not,
// where do I look?": counts of metrics, clients and issues, the problems
// that need attention first, and the latest changes. The sidebar links and
// badges live here too.

type navLink struct {
	Href, Match, Label, Icon, Count string
}

func navItem(href, match, label, icon, count string) navLink {
	return navLink{href, match, label, icon, count}
}

type attentionItem struct {
	Severity, Title, Finding, Scope, Href string
}

type overviewPage struct {
	Metrics, Undecided         int
	MetricsExact, MetricsError bool
	Clients, Answering, Silent int
	Errors, Warnings, Infos    int
	Scan                       healthScanState
	Attention                  []attentionItem
	MoreAttention              int
	Changes                    []*changeRecord
}

func (u *ui) issueCounts(ctx context.Context) (errors, warnings, infos int, docs []map[string]any) {
	docs, _ = u.service.couch.list(ctx, "issues")
	for _, d := range docs {
		switch fmt.Sprint(d["severity"]) {
		case "error":
			errors++
		case "warning":
			warnings++
		default:
			infos++
		}
	}
	return
}

func (u *ui) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	page := overviewPage{Scan: u.service.scanStatus()}
	var wg sync.WaitGroup
	var issueDocs []map[string]any
	wg.Add(4)
	go func() {
		defer wg.Done()
		result, err := u.service.catalog(ctx, parseCatalogQuery(url.Values{}), nil)
		page.Metrics, page.MetricsExact, page.MetricsError = result.Total, result.Exact, err != nil
	}()
	go func() {
		defer wg.Done()
		result, err := u.service.catalog(ctx, parseCatalogQuery(url.Values{"history": {catalogHistoryUndecided}}), nil)
		if err == nil {
			page.Undecided = result.Total
		}
	}()
	go func() {
		defer wg.Done()
		clients, _, err := u.clientList(ctx)
		if err != nil {
			return
		}
		for _, c := range clients {
			if !c.Configured && !c.Discovered {
				continue
			}
			page.Clients++
			switch {
			case c.Active:
				page.Answering++
			case c.Configured:
				page.Silent++
				page.Attention = append(page.Attention, attentionItem{Severity: "warning", Title: "Clients not answering", Scope: c.ID, Href: clientURL(c.ID)})
			}
		}
	}()
	go func() {
		defer wg.Done()
		page.Errors, page.Warnings, page.Infos, issueDocs = u.issueCounts(ctx)
		page.Changes, _ = u.service.changes(ctx, "", 6)
	}()
	wg.Wait()
	for _, d := range issueDocs {
		if fmt.Sprint(d["severity"]) != "error" {
			continue
		}
		e := explainIssue(d)
		scope := fmt.Sprint(d["scope"])
		href := "/metrics/" + url.PathEscape(scope)
		if d["scope_type"] == "client" {
			href = clientURL(scope)
		}
		page.Attention = append(page.Attention, attentionItem{Severity: "error", Title: e.Title, Finding: e.Finding, Scope: scope, Href: href})
	}
	// errors first, the same kind together (the page shows one heading per kind)
	sort.SliceStable(page.Attention, func(i, j int) bool {
		a, b := page.Attention[i], page.Attention[j]
		if (a.Severity == "error") != (b.Severity == "error") {
			return a.Severity == "error"
		}
		return a.Title < b.Title
	})
	if len(page.Attention) > 12 {
		page.MoreAttention = len(page.Attention) - 12
		page.Attention = page.Attention[:12]
	}
	u.render(w, r, "overview", "Overview", page)
}

// navCounts answers out-of-band badges for the sidebar.
func (u *ui) navCounts(w http.ResponseWriter, r *http.Request) {
	errors, _, _, _ := u.issueCounts(r.Context())
	badge := func(id string, n int, title string) string {
		if n == 0 {
			return fmt.Sprintf(`<span class="side-count" id="%s" hx-swap-oob="true"></span>`, id)
		}
		return fmt.Sprintf(`<span class="side-count bad" id="%s" hx-swap-oob="true" title="%s">%d</span>`, id, title, n)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, badge("nav-count-problems", errors, "open errors"))
}

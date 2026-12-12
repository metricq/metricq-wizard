package main

import (
	"context"
	"fmt"
	"net/http"
)

// Sidebar navigation: its links and the badges that show open problems.

type navLink struct {
	Href, Match, Label, Icon, Count string
}

func navItem(href, match, label, icon, count string) navLink {
	return navLink{href, match, label, icon, count}
}

func (u *ui) issueCounts(ctx context.Context) (errors, warnings, infos int) {
	docs, _ := u.service.couch.list(ctx, "issues")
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

// navCounts answers out-of-band badges for the sidebar.
func (u *ui) navCounts(w http.ResponseWriter, r *http.Request) {
	errors, _, _ := u.issueCounts(r.Context())
	badge := func(id string, n int, title string) string {
		if n == 0 {
			return fmt.Sprintf(`<span class="side-count" id="%s" hx-swap-oob="true"></span>`, id)
		}
		return fmt.Sprintf(`<span class="side-count bad" id="%s" hx-swap-oob="true" title="%s">%d</span>`, id, title, n)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, badge("nav-count-problems", errors, "open errors"))
}

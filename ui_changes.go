package main

import (
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

type previewPage struct {
	ID                 string
	Plan               *changePlan
	ReconfigureChecked bool
	// Silent are clients to reconfigure that did not answer the last
	// discovery: not preselected, and marked in the dialog.
	Silent map[string]bool
	Error  string
}

type changeResultPage struct {
	Change *changeRecord
	Return string
	Error  string
}

type changesPage struct {
	Token   string
	Changes []*changeRecord
	Error   string
}

// modal makes HTMX show the response in the dialog instead of the element
// that sent the request.
func modal(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Retarget", "#modal")
		w.Header().Set("HX-Reswap", "innerHTML")
	}
}

// preview shows the diff of a planned change with the buttons to apply it.
// Plan errors are shown in the dialog too.
func (u *ui) preview(w http.ResponseWriter, r *http.Request, plan *changePlan, err error) {
	modal(w, r)
	if err != nil {
		u.render(w, r, "change_preview", "Change", previewPage{Error: err.Error()})
		return
	}
	changed := []docChange{}
	for _, d := range plan.Docs {
		if !sameContent(d.Before, d.After) {
			changed = append(changed, d)
		}
	}
	plan.Docs = changed
	if len(changed) == 0 && len(plan.Reconfigure) == 0 {
		message := "Nothing to change: the documents already have this content."
		if len(plan.Skipped) > 0 {
			reasons := []string{}
			for name, reason := range plan.Skipped {
				reasons = append(reasons, name+": "+reason)
			}
			sort.Strings(reasons)
			message = "Nothing to change. " + strings.Join(reasons, "; ")
		}
		u.render(w, r, "change_preview", "Change", previewPage{Error: message})
		return
	}
	if plan.Return == "" {
		plan.Return = returnURL(r)
	}
	reconfigure := plan.ReconfigureDefault || r.FormValue("reconfigure") == "true"
	silent := map[string]bool{}
	if len(plan.Reconfigure) > 0 {
		if clients, _, err := u.clientList(r.Context()); err == nil {
			active := map[string]bool{}
			for _, c := range clients {
				active[c.ID] = c.Active
			}
			for _, token := range plan.Reconfigure {
				silent[token] = !active[token]
			}
		}
	}
	id, err := u.service.addPending(r.Context(), plan)
	if err != nil {
		u.render(w, r, "change_result", "Change", changeResultPage{Error: "The change could not be kept for review: " + err.Error()})
		return
	}
	u.render(w, r, "change_preview", "Change", previewPage{ID: id, Plan: plan, ReconfigureChecked: reconfigure, Silent: silent})
}

// returnURL is the page the change was started from.
func returnURL(r *http.Request) string {
	if current := r.Header.Get("HX-Current-URL"); current != "" {
		if u, err := url.Parse(current); err == nil && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") && !strings.Contains(u.Path, "\\") {
			return u.RequestURI()
		}
	}
	return "/"
}

func (u *ui) applyPending(w http.ResponseWriter, r *http.Request, id string) {
	modal(w, r)
	plan, err := u.service.takePending(r.Context(), id)
	if err != nil {
		u.render(w, r, "change_result", "Change", changeResultPage{Error: err.Error()})
		return
	}
	if plan == nil {
		u.render(w, r, "change_result", "Change", changeResultPage{Error: "This change is no longer pending (applied, cancelled or expired). Start it again."})
		return
	}
	u.apply(w, r, plan)
}

func (u *ui) apply(w http.ResponseWriter, r *http.Request, plan *changePlan) {
	_ = r.ParseForm()
	allowed := map[string]bool{}
	for _, token := range plan.Reconfigure {
		allowed[token] = true
	}
	reconfigure := []string{}
	for _, token := range r.Form["reconfigure_token"] {
		if allowed[token] {
			reconfigure = append(reconfigure, token)
		}
	}
	record, err := u.service.applyChange(r.Context(), plan, userFrom(r), strings.TrimSpace(r.FormValue("reason")), reconfigure)
	page := changeResultPage{Change: record, Return: plan.Return}
	if errors.Is(err, errNothingToApply) {
		page.Error = "Nothing to change: the documents already have this content."
	} else if err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "change_result", "Change", page)
}

// reconfigureNow sends a configuration without changing documents; the
// action is recorded like a change.
func (u *ui) reconfigureNow(w http.ResponseWriter, r *http.Request, token string) {
	modal(w, r)
	plan := u.service.planReconfigure(token)
	plan.Return = returnURL(r)
	_ = r.ParseForm()
	r.Form.Set("reconfigure_token", token)
	u.apply(w, r, plan)
}

func (u *ui) changesList(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	changes, err := u.service.changes(r.Context(), token, 200)
	page := changesPage{Token: token, Changes: changes}
	if err != nil {
		page.Error = err.Error()
	}
	name := "changes"
	if r.URL.Query().Get("panel") == "1" {
		name = "change_panel"
	}
	u.render(w, r, name, "Changes", page)
}

func (u *ui) changeDetail(w http.ResponseWriter, r *http.Request, id string) {
	record, err := u.service.change(r.Context(), id)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	u.render(w, r, "change_detail", record.Summary, changeResultPage{Change: record})
}

func (u *ui) rollback(w http.ResponseWriter, r *http.Request, id string) {
	plan, err := u.service.planRollback(r.Context(), id)
	if err == nil {
		plan.Return = "/changes"
	}
	u.preview(w, r, plan, err)
}

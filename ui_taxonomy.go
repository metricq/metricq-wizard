package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type metadataPage struct {
	State    string
	Coverage coverage
	Required map[string]bool
	Error    string
}

type metadataFieldPage struct {
	Field, State string
	Values       []facetValue
	Similar      [][]facetValue
	Error        string
}

func stateQuery(r *http.Request) catalogQuery {
	q := parseCatalogQuery(url.Values{"state": {r.URL.Query().Get("state")}})
	return q
}

func (u *ui) metadataOverview(w http.ResponseWriter, r *http.Request) {
	q := stateQuery(r)
	page := metadataPage{State: q.State, Required: map[string]bool{}}
	for _, field := range u.service.cfg.RequiredFields {
		page.Required[field] = true
	}
	var err error
	if page.Coverage, err = u.service.coverage(r.Context(), q); err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "metadata", "Metadata quality", page)
}

func (u *ui) metadataField(w http.ResponseWriter, r *http.Request, field string) {
	if !taxonomyField(field) {
		http.NotFound(w, r)
		return
	}
	q := stateQuery(r)
	page := metadataFieldPage{Field: field, State: q.State}
	values, err := u.service.fieldValues(r.Context(), q, field)
	if err != nil {
		page.Error = err.Error()
	}
	page.Values, page.Similar = values, similarGroups(values)
	u.render(w, r, "metadata_field", "Metadata "+field, page)
}

type combineDialogPage struct {
	Transformers []string
}

var combineOperations = []selectOption{
	{"sum", "sum"}, {"avg", "average"}, {"min", "minimum"}, {"max", "maximum"},
	{"+", "a + b"}, {"-", "a − b"}, {"*", "a × b"}, {"/", "a ÷ b"},
}

// combineDialog is the dialog to create a combined metric from the selection.
func (u *ui) combineDialog(w http.ResponseWriter, r *http.Request) {
	page := combineDialogPage{}
	if combs, err := configsByPrefix(r.Context(), u.service.couch, "transformer-"); err == nil {
		for _, c := range combs {
			page.Transformers = append(page.Transformers, fmt.Sprint(c["id"]))
		}
	}
	u.render(w, r, "combine_dialog", "Combine", page)
}

func (u *ui) combine(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	expression, err := combineExpression(r.FormValue("operation"), r.Form["metric"])
	if err != nil {
		u.preview(w, r, nil, err)
		return
	}
	metadata := map[string]string{}
	for _, key := range []string{"unit", "description"} {
		if v := strings.TrimSpace(r.FormValue(key)); v != "" {
			metadata[key] = v
		}
	}
	token := r.FormValue("transformer")
	plan, err := u.service.planCombinatorMetric(r.Context(), token, strings.TrimSpace(r.FormValue("name")), expression, metadata, "", true)
	if err == nil {
		plan.ReconfigureDefault = r.FormValue("reconfigure") == "true"
		plan.Return = "/workshop"
	}
	u.preview(w, r, plan, err)
}

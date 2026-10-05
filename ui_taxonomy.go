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

type metadataAssignPage struct {
	Fields []string
	Field  string
	Values []facetValue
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
	u.render(w, r, "metadata", "Metadata", page)
}

func (u *ui) metadataField(w http.ResponseWriter, r *http.Request, field string) {
	if !assignableField(field) && field != "source" {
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

// metadataUnify plans replacing similar values of a field by one value.
func (u *ui) metadataUnify(w http.ResponseWriter, r *http.Request, field string) {
	_ = r.ParseForm()
	to := strings.TrimSpace(r.FormValue("custom"))
	if to == "" {
		to = r.FormValue("to")
	}
	from := []string{}
	for _, v := range r.Form["from"] {
		if v != to {
			from = append(from, v)
		}
	}
	if !assignableField(field) {
		u.preview(w, r, nil, fmt.Errorf("%q is not an assignable taxonomy field", field))
		return
	}
	if to == "" {
		u.preview(w, r, nil, fmt.Errorf("choose or enter the value to keep"))
		return
	}
	plan, err := u.service.planUnify(r.Context(), field, from, to)
	u.preview(w, r, plan, err)
}

func assignableFields() []string {
	out := []string{}
	for _, f := range taxonomyFields {
		if assignableField(f) {
			out = append(out, f)
		}
	}
	return out
}

// metadataAssignForm is the dialog to set a field for the selection; with
// ?field= only the value suggestions are answered.
func (u *ui) metadataAssignForm(w http.ResponseWriter, r *http.Request) {
	field := r.URL.Query().Get("field")
	page := metadataAssignPage{Fields: assignableFields(), Field: field}
	if assignableField(field) {
		page.Values, _ = u.service.fieldValues(r.Context(), parseCatalogQuery(url.Values{}), field)
	}
	if r.URL.Query().Get("values") == "1" {
		u.render(w, r, "metadata_values", "Metadata", page)
		return
	}
	u.render(w, r, "metadata_assign", "Set metadata", page)
}

func (u *ui) metadataAssign(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	var value *string
	if r.FormValue("remove") != "true" {
		v := strings.TrimSpace(r.FormValue("value"))
		value = &v
	}
	plan, err := u.service.planSetField(r.Context(), r.Form["metric"], r.FormValue("field"), value)
	u.preview(w, r, plan, err)
}

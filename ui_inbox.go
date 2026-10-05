package main

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type inboxPage struct {
	Inbox *inbox
	Error string
}

type rulesPage struct {
	Rules []rule
	Error string
}

type ruleFormPage struct {
	Rule      rule
	New       bool
	Databases []string
	Sources   []string
	Fields    string
	Error     string
}

type ruleTestPage struct {
	Total    int
	Examples []proposalMetric
	Error    string
}

func (u *ui) inboxPage(w http.ResponseWriter, r *http.Request) {
	box, err := u.service.inbox(r.Context())
	page := inboxPage{Inbox: box}
	if err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "inbox", "Inbox", page)
}

func (u *ui) applyProposal(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	plan, err := u.service.planProposal(r.Context(), r.FormValue("key"), r.Form["metric"])
	u.preview(w, r, plan, err)
}

func (u *ui) rulesList(w http.ResponseWriter, r *http.Request) {
	rules, err := u.service.rules(r.Context())
	page := rulesPage{Rules: rules}
	if err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "rules", "Rules", page)
}

// ruleFromForm reads a rule from the rule form.
func ruleFromForm(r *http.Request) (rule, error) {
	_ = r.ParseForm()
	order, _ := strconv.Atoi(r.FormValue("order"))
	factor, _ := strconv.ParseInt(r.FormValue("interval_factor"), 10, 64)
	rl := rule{
		Name: strings.TrimSpace(r.FormValue("name")), Order: order, Enabled: r.FormValue("enabled") == "true",
		Pattern: strings.TrimSpace(r.FormValue("pattern")), Source: strings.TrimSpace(r.FormValue("source")), Unit: strings.TrimSpace(r.FormValue("unit")),
		Action: r.FormValue("action"), Database: r.FormValue("database"),
	}
	if r.FormValue("intervals") == "fixed" {
		rl.IntervalMin, rl.IntervalMax, rl.IntervalFactor = strings.TrimSpace(r.FormValue("interval_min")), strings.TrimSpace(r.FormValue("interval_max")), factor
	}
	if rl.Action == ruleActionIgnoreIssues {
		for _, issue := range strings.Split(r.FormValue("issues"), ",") {
			if issue = strings.TrimSpace(issue); issue != "" {
				rl.Issues = append(rl.Issues, issue)
			}
		}
	}
	if rl.Action == ruleActionFields {
		rl.Fields = map[string]string{}
		for _, line := range strings.Split(r.FormValue("fields"), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			field, value, ok := strings.Cut(line, "=")
			if !ok {
				return rl, fmt.Errorf("fields: expected field=value, got %q", line)
			}
			rl.Fields[strings.TrimSpace(field)] = strings.TrimSpace(value)
		}
	}
	return rl, nil
}

func fieldsText(fields map[string]string) string {
	lines := []string{}
	for k, v := range fields {
		lines = append(lines, k+"="+v)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func (u *ui) ruleForm(w http.ResponseWriter, r *http.Request, id string) {
	page := ruleFormPage{New: id == "", Rule: rule{Enabled: true, Order: 100, Action: ruleActionPersist}}
	if id != "" {
		rl, err := u.service.rule(r.Context(), id)
		if err != nil {
			apiError(w, 404, err)
			return
		}
		page.Rule = rl
	}
	page.Fields = fieldsText(page.Rule.Fields)
	if dbs, err := configsByPrefix(r.Context(), u.service.couch, "db-"); err == nil {
		for _, db := range dbs {
			page.Databases = append(page.Databases, fmt.Sprint(db["id"]))
		}
	}
	if sources, err := u.sourceList(r.Context()); err == nil {
		for _, source := range sources {
			page.Sources = append(page.Sources, fmt.Sprint(source["id"]))
		}
	}
	u.render(w, r, "rule_form", "Rule", page)
}

func (u *ui) saveRule(w http.ResponseWriter, r *http.Request, id string, remove bool) {
	rl, err := ruleFromForm(r)
	if err != nil && !remove {
		u.preview(w, r, nil, err)
		return
	}
	if remove {
		if rl, err = u.service.rule(r.Context(), id); err != nil {
			u.preview(w, r, nil, err)
			return
		}
	}
	plan, err := u.service.planSaveRule(r.Context(), id, rl, remove)
	u.preview(w, r, plan, err)
}

// testRule shows which metrics a rule from the form would apply to.
func (u *ui) testRule(w http.ResponseWriter, r *http.Request) {
	page := ruleTestPage{}
	rl, err := ruleFromForm(r)
	if err == nil {
		err = rl.validate()
	}
	if err == nil {
		args := map[string]any{"states": []string{"undecided"}, "historic": false}
		if rl.Action == ruleActionFields {
			missing := []string{}
			for field := range rl.Fields {
				missing = append(missing, field)
			}
			sort.Strings(missing)
			args = map[string]any{"states": catalogStates[catalogStateAll], "historic": nil, "missing": missing[:1]}
		}
		var list managerMetricList
		if list, err = u.service.resolveAll(r.Context(), args); err == nil {
			for _, m := range list.Metrics {
				captures, ok := rl.match(m.Name, m.Metadata)
				if !ok {
					continue
				}
				page.Total++
				if len(page.Examples) < 20 {
					detail := ""
					switch rl.Action {
					case ruleActionFields:
						detail = fieldsLine(rl.fieldValues(captures))
					case ruleActionPersist:
						if entry, e := rl.entry(m.Name, m.Metadata); e == nil {
							detail = fmt.Sprintf("%s … %s ×%d", durationText(entry.Min), durationText(entry.Max), entry.Factor)
						}
					}
					page.Examples = append(page.Examples, proposalMetric{m.Name, detail})
				}
			}
		}
	}
	if err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "rule_test", "Rule test", page)
}

func fieldsLine(fields map[string]string) string {
	return strings.ReplaceAll(fieldsText(fields), "\n", ", ")
}

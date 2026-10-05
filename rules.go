package main

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Rules prepare proposals for the Inbox; they never change anything by
// themselves. See docs/usage/inbox.md.

const rulesDB = "wizard_rules"

const (
	ruleActionPersist  = "persist"
	ruleActionLiveOnly = "live-only"
	ruleActionIgnore   = "ignore"
	ruleActionFields   = "set-fields"
	// ruleActionIgnoreIssues suppresses health issues of matching metrics or
	// clients; it makes no Inbox proposal.
	ruleActionIgnoreIssues = "ignore-issues"
)

var ruleActions = []selectOption{
	{ruleActionPersist, "store in a database"},
	{ruleActionLiveOnly, "mark live-only"},
	{ruleActionIgnore, "ignore (no proposal)"},
	{ruleActionFields, "set metadata fields"},
	{ruleActionIgnoreIssues, "ignore health issues"},
}

type rule struct {
	ID      string `json:"-"`
	Name    string `json:"name"`
	Order   int    `json:"order"`
	Enabled bool   `json:"enabled"`
	// Pattern matches the whole metric name: * matches anything, {name}
	// matches one name component part (no dots) and captures it.
	Pattern string `json:"pattern"`
	Source  string `json:"source,omitempty"`
	Unit    string `json:"unit,omitempty"`
	Action  string `json:"action"`
	// persist
	Database       string `json:"database,omitempty"`
	IntervalMin    string `json:"interval_min,omitempty"`
	IntervalMax    string `json:"interval_max,omitempty"`
	IntervalFactor int64  `json:"interval_factor,omitempty"`
	// set-fields; values may use {name} captures
	Fields map[string]string `json:"fields,omitempty"`
	// ignore-issues: issue types; empty means all
	Issues []string `json:"issues,omitempty"`

	regex *regexp.Regexp
}

var placeholder = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)

// compilePattern turns a rule pattern into an anchored regular expression.
func compilePattern(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		pattern = "*"
	}
	var b strings.Builder
	b.WriteString("^")
	rest := pattern
	seen := map[string]bool{}
	for rest != "" {
		if loc := placeholder.FindStringSubmatchIndex(rest); loc != nil && loc[0] == 0 {
			name := rest[loc[2]:loc[3]]
			if seen[name] {
				return nil, fmt.Errorf("placeholder {%s} is used twice", name)
			}
			seen[name] = true
			fmt.Fprintf(&b, "(?P<%s>[^.]+?)", name)
			rest = rest[loc[1]:]
			continue
		}
		switch rest[0] {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(rest[:1]))
		}
		rest = rest[1:]
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// validate checks a rule and compiles its pattern.
func (r *rule) validate() error {
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("the rule needs a name")
	}
	regex, err := compilePattern(r.Pattern)
	if err != nil {
		return fmt.Errorf("pattern: %w", err)
	}
	r.regex = regex
	captures := map[string]bool{}
	for _, name := range regex.SubexpNames() {
		captures[name] = name != ""
	}
	switch r.Action {
	case ruleActionPersist:
		if !strings.HasPrefix(r.Database, "db-") {
			return fmt.Errorf("choose a database")
		}
		if r.IntervalMin != "" || r.IntervalMax != "" || r.IntervalFactor != 0 {
			if _, err := newDBEntry("rule", r.IntervalMin, r.IntervalMax, strconv.FormatInt(r.IntervalFactor, 10)); err != nil {
				return err
			}
		}
	case ruleActionLiveOnly, ruleActionIgnore, ruleActionIgnoreIssues:
	case ruleActionFields:
		if len(r.Fields) == 0 {
			return fmt.Errorf("set at least one field")
		}
		for field, value := range r.Fields {
			if !assignableField(field) {
				return fmt.Errorf("%q is not an assignable taxonomy field", field)
			}
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("field %s has no value", field)
			}
			for _, m := range placeholder.FindAllStringSubmatch(value, -1) {
				if !captures[m[1]] {
					return fmt.Errorf("field %s uses {%s}, which the pattern does not capture", field, m[1])
				}
			}
		}
	default:
		return fmt.Errorf("unknown action %q", r.Action)
	}
	return nil
}

// match reports whether the rule applies to a metric and returns the
// captured name parts.
func (r *rule) match(name string, metadata map[string]any) (map[string]string, bool) {
	if r.regex == nil {
		if err := r.validate(); err != nil {
			return nil, false
		}
	}
	if r.Source != "" && fmt.Sprint(metadata["source"]) != r.Source {
		return nil, false
	}
	if r.Unit != "" && fmt.Sprint(metadata["unit"]) != r.Unit {
		return nil, false
	}
	m := r.regex.FindStringSubmatch(name)
	if m == nil {
		return nil, false
	}
	captures := map[string]string{}
	for i, key := range r.regex.SubexpNames() {
		if key != "" {
			captures[key] = m[i]
		}
	}
	return captures, true
}

// fieldValues returns the rule's field values with captures filled in.
func (r *rule) fieldValues(captures map[string]string) map[string]string {
	out := map[string]string{}
	for field, value := range r.Fields {
		out[field] = placeholder.ReplaceAllStringFunc(value, func(p string) string {
			return captures[p[1:len(p)-1]]
		})
	}
	return out
}

// entry is the database entry the rule proposes for a metric.
func (r *rule) entry(name string, metadata map[string]any) (dbEntry, error) {
	if r.IntervalMin == "" {
		min, max, factor := defaultIntervals(metadata["rate"])
		return dbEntry{name, int64(min), int64(max), factor}, nil
	}
	return newDBEntry(name, r.IntervalMin, r.IntervalMax, strconv.FormatInt(r.IntervalFactor, 10))
}

func (r *rule) Describe() string {
	switch r.Action {
	case ruleActionPersist:
		intervals := "automatic intervals"
		if r.IntervalMin != "" {
			intervals = fmt.Sprintf("%s…%s ×%d", r.IntervalMin, r.IntervalMax, r.IntervalFactor)
		}
		return fmt.Sprintf("store in %s (%s)", r.Database, intervals)
	case ruleActionFields:
		keys := make([]string, 0, len(r.Fields))
		for k := range r.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := []string{}
		for _, k := range keys {
			parts = append(parts, k+"="+r.Fields[k])
		}
		return "set " + strings.Join(parts, ", ")
	case ruleActionIgnoreIssues:
		if len(r.Issues) == 0 {
			return "ignore all health issues"
		}
		return "ignore health issues " + strings.Join(r.Issues, ", ")
	case ruleActionLiveOnly:
		return "mark live-only"
	case ruleActionIgnore:
		return "ignore"
	}
	return r.Action
}

func ruleFromDoc(id string, doc map[string]any) rule {
	r := rule{ID: id, Name: fmt.Sprint(doc["name"]), Enabled: doc["enabled"] == true, Action: fmt.Sprint(doc["action"])}
	str := func(key string) string {
		if v, ok := doc[key].(string); ok {
			return v
		}
		return ""
	}
	r.Pattern, r.Source, r.Unit = str("pattern"), str("source"), str("unit")
	r.Database, r.IntervalMin, r.IntervalMax = str("database"), str("interval_min"), str("interval_max")
	r.Order, r.IntervalFactor = int(numberInt64(doc["order"])), numberInt64(doc["interval_factor"])
	if issues, ok := doc["issues"].([]any); ok {
		for _, issue := range issues {
			r.Issues = append(r.Issues, fmt.Sprint(issue))
		}
	}
	if fields, ok := doc["fields"].(map[string]any); ok {
		r.Fields = map[string]string{}
		for k, v := range fields {
			r.Fields[k] = fmt.Sprint(v)
		}
	}
	return r
}

func (r rule) doc() map[string]any {
	doc := map[string]any{"name": r.Name, "order": r.Order, "enabled": r.Enabled, "pattern": r.Pattern, "action": r.Action}
	set := func(key, value string) {
		if value != "" {
			doc[key] = value
		}
	}
	set("source", r.Source)
	set("unit", r.Unit)
	if r.Action == ruleActionPersist {
		set("database", r.Database)
		set("interval_min", r.IntervalMin)
		set("interval_max", r.IntervalMax)
		if r.IntervalFactor != 0 {
			doc["interval_factor"] = r.IntervalFactor
		}
	}
	if r.Action == ruleActionIgnoreIssues && len(r.Issues) > 0 {
		issues := []any{}
		for _, issue := range r.Issues {
			issues = append(issues, issue)
		}
		doc["issues"] = issues
	}
	if r.Action == ruleActionFields {
		fields := map[string]any{}
		for k, v := range r.Fields {
			fields[k] = v
		}
		doc["fields"] = fields
	}
	return doc
}

// rules returns all rules, ordered by Order and name.
func (s *service) rules(ctx context.Context) ([]rule, error) {
	docs, err := s.couch.list(ctx, rulesDB)
	if err != nil {
		return nil, err
	}
	out := make([]rule, 0, len(docs))
	for _, doc := range docs {
		r := ruleFromDoc(fmt.Sprint(doc["id"]), doc)
		_ = r.validate()
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order == out[j].Order {
			return out[i].Name < out[j].Name
		}
		return out[i].Order < out[j].Order
	})
	return out, nil
}

func (s *service) rule(ctx context.Context, id string) (rule, error) {
	doc, err := s.couch.get(ctx, rulesDB, id)
	if err != nil {
		return rule{}, err
	}
	r := ruleFromDoc(id, doc)
	_ = r.validate()
	return r, nil
}

var ruleIDCleaner = regexp.MustCompile(`[^a-z0-9]+`)

// planSaveRule creates (id == "") or replaces a rule; remove deletes it.
func (s *service) planSaveRule(ctx context.Context, id string, r rule, remove bool) (*changePlan, error) {
	if !remove {
		if err := r.validate(); err != nil {
			return nil, err
		}
	}
	creating := id == ""
	if creating {
		id = "rule-" + strings.Trim(ruleIDCleaner.ReplaceAllString(strings.ToLower(r.Name), "-"), "-") + "-" + strconv.FormatInt(time.Now().Unix(), 36)
	}
	doc, err := s.planEdit(ctx, rulesDB, id, func(current map[string]any) (map[string]any, error) {
		switch {
		case remove && current == nil:
			return nil, fmt.Errorf("rule not found")
		case remove:
			return nil, nil
		case !creating && current == nil:
			return nil, fmt.Errorf("rule not found")
		}
		return r.doc(), nil
	})
	if err != nil {
		return nil, err
	}
	verb := "Save"
	if remove {
		verb = "Delete"
	} else if creating {
		verb = "Create"
	}
	return &changePlan{Kind: "rule", Summary: fmt.Sprintf("%s rule %q", verb, r.Name), Docs: []docChange{doc}, Return: "/rules"}, nil
}

// ensureDB creates a database of the wizard if missing.
func (s *service) ensureDB(ctx context.Context, db string) error {
	if err := s.couch.request(ctx, "PUT", "/"+db, nil, nil); err != nil && !strings.Contains(err.Error(), "412") {
		return err
	}
	return nil
}

func durationText(ns int64) string { return time.Duration(ns).String() }

// ignoresIssue reports whether an ignore-issues rule suppresses an issue
// type for a metric or client.
func (r *rule) ignoresIssue(scope string, metadata map[string]any, issueType string) bool {
	if !r.Enabled || r.Action != ruleActionIgnoreIssues {
		return false
	}
	if _, ok := r.match(scope, metadata); !ok {
		return false
	}
	if len(r.Issues) == 0 {
		return true
	}
	for _, t := range r.Issues {
		if t == issueType {
			return true
		}
	}
	return false
}

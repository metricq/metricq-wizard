package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// HTTP source names are host.names + '.' + the metrics map key. Only a
// single literal host/name is supported here: expanded hostlists share the
// metric definition and require a separate multi-metric editing workflow.
type sourceDefinition struct {
	Name, Source, Back, Hash             string
	HostIndex                            int
	Key, Host, Prefix, Description, Unit string
	Observed                             map[string]any
	Error                                string
}

func literalHost(v any) (string, bool) {
	if list, ok := v.([]any); ok {
		if len(list) != 1 {
			return "", false
		}
		v = list[0]
	}
	s, ok := v.(string)
	return s, ok && s != "" && !strings.ContainsAny(s, "[], \t\r\n")
}

func httpDefinition(config map[string]any, name string) (sourceDefinition, error) {
	if config["type"] != "source-http" {
		return sourceDefinition{}, fmt.Errorf("This source type has no metric definition editor yet. Open the source configuration to make the change.")
	}
	hosts, ok := config["hosts"].([]any)
	if !ok {
		return sourceDefinition{}, fmt.Errorf("The HTTP source has no hosts list.")
	}
	var matches []sourceDefinition
	for i, raw := range hosts {
		host, ok := raw.(map[string]any)
		if !ok {
			return sourceDefinition{}, fmt.Errorf("Host configuration is not an object.")
		}
		prefix, simpleName := literalHost(host["names"])
		hostname, simpleHost := literalHost(host["hosts"])
		if !simpleName || !simpleHost {
			return sourceDefinition{}, fmt.Errorf("This source uses grouped hosts or name expansion. Edit its configuration to review all affected metrics together.")
		}
		metrics, _ := host["metrics"].(map[string]any)
		for key, rawMetric := range metrics {
			if prefix+"."+key != name {
				continue
			}
			metric, ok := rawMetric.(map[string]any)
			if !ok {
				return sourceDefinition{}, fmt.Errorf("The metric definition is not an object.")
			}
			value := sourceDefinition{Name: name, HostIndex: i, Key: key, Host: hostname}
			for field, dst := range map[string]*string{"description": &value.Description, "unit": &value.Unit} {
				if raw := metric[field]; raw != nil {
					var ok bool
					*dst, ok = raw.(string)
					if !ok {
						return sourceDefinition{}, fmt.Errorf("%s is not a text value; edit the source configuration.", field)
					}
				}
			}
			if raw := host["description"]; raw != nil {
				var ok bool
				value.Prefix, ok = raw.(string)
				if !ok {
					return sourceDefinition{}, fmt.Errorf("The host description is not a text value.")
				}
			}
			matches = append(matches, value)
		}
	}
	if len(matches) != 1 {
		return sourceDefinition{}, fmt.Errorf("Expected one source definition for %s, found %d. Open the source configuration.", name, len(matches))
	}
	return matches[0], nil
}

func (s *service) metricDefinition(ctx context.Context, name string) (sourceDefinition, error) {
	page := sourceDefinition{Name: name}
	metadata, err := s.couch.get(ctx, "metadata", name)
	if err != nil {
		return page, err
	}
	page.Observed = stripCouch(metadata)
	page.Source, _ = metricSource(metadata)
	if page.Source == "" {
		return page, fmt.Errorf("This metric has no producing source.")
	}
	config, _, err := s.loadDoc(ctx, "config", page.Source)
	if err != nil {
		return page, err
	}
	if config == nil {
		return page, fmt.Errorf("The source has no configuration in the wizard.")
	}
	definition, err := httpDefinition(config, name)
	if err != nil {
		return page, err
	}
	definition.Source, definition.Observed, definition.Hash = page.Source, page.Observed, configEntryHash(config)
	return definition, nil
}

func metricBack(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path != "/metrics" {
		return "/metrics"
	}
	return u.RequestURI()
}
func inspectBack(back, name string) string {
	u, _ := url.Parse(metricBack(back))
	q := u.Query()
	q.Set("inspect", name)
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *service) planMetricDefinition(ctx context.Context, name, source, hash, description, unit string) (*changePlan, error) {
	definition, err := s.metricDefinition(ctx, name)
	if err != nil {
		return nil, err
	}
	if source != definition.Source || hash == "" || hash != definition.Hash {
		return nil, fmt.Errorf("The source or its configuration changed since this editor was loaded; reload before saving.")
	}
	// Omitting unit from the next declaration would retain the old unit in the
	// manager's merge. Do not offer that as a removal operation.
	if unit == "" && (definition.Unit != "" || definition.Observed["unit"] != nil) {
		return nil, fmt.Errorf("Enter a unit. Clearing it in this source does not remove the previously declared unit.")
	}
	plan, err := s.planConfigEdit(ctx, source, "source-metadata", "Edit source definition of "+name, func(config map[string]any) error {
		if err := checkHash(hash, config, "the source configuration"); err != nil {
			return err
		}
		current, err := httpDefinition(config, name)
		if err != nil {
			return err
		}
		host := config["hosts"].([]any)[current.HostIndex].(map[string]any)
		metric := host["metrics"].(map[string]any)[current.Key].(map[string]any)
		metric["description"] = description
		if unit != "" {
			metric["unit"] = unit
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	declared := description
	if definition.Prefix != "" {
		declared = definition.Prefix + " " + description
	}
	expected := map[string]any{"description": declared, "source": source}
	if unit != "" {
		expected["unit"] = unit
	}
	plan.MetadataChecks = []metadataCheck{{Metric: name, Source: source, Expected: expected}}
	plan.ReconfigureDefault = true
	return plan, nil
}

func (u *ui) metricDefinition(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		plan, err := u.service.planMetricDefinition(r.Context(), name, r.FormValue("source"), r.FormValue("config_hash"), r.FormValue("description"), strings.TrimSpace(r.FormValue("unit")))
		if err == nil {
			plan.Return = inspectBack(r.FormValue("back"), name)
		}
		u.preview(w, r, plan, err)
		return
	}
	page, err := u.service.metricDefinition(r.Context(), name)
	page.Back = metricBack(r.URL.Query().Get("back"))
	if err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "metric_definition", "Edit at source", page)
}

type metadataCheck struct {
	Metric   string         `json:"metric"`
	Source   string         `json:"source"`
	Expected map[string]any `json:"expected"`
	Observed map[string]any `json:"observed,omitempty"`
	Status   string         `json:"status"`
	Error    string         `json:"error,omitempty"`
}

func (s *service) checkDeclarations(ctx context.Context, checks []metadataCheck, results []reconfigureResult) []metadataCheck {
	out := make([]metadataCheck, len(checks))
	copy(out, checks)
	for i := range out {
		check := &out[i]
		check.Status = "not_requested"
		for _, result := range results {
			if result.Token == check.Source {
				check.Status = "reconfigure_failed"
				if result.OK {
					check.Status = "pending"
				}
				break
			}
		}
		if check.Status != "pending" {
			continue
		}
		doc, err := s.couch.get(ctx, "metadata", check.Metric)
		if err != nil {
			check.Error = err.Error()
			continue
		}
		check.Observed = map[string]any{}
		matches := true
		for field, expected := range check.Expected {
			check.Observed[field] = doc[field]
			if jsonText(doc[field]) != jsonText(expected) {
				matches = false
			}
		}
		if matches {
			check.Status = "observed"
		}
	}
	return out
}

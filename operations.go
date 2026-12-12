package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Plans for every write operation of the wizard. The UI and the JSON API
// both build their changes here; see changes.go for applying them.

func checkHash(supplied string, current any, what string) error {
	if supplied != "" && supplied != configEntryHash(current) {
		return fmt.Errorf("%s changed since it was loaded; reload before saving", what)
	}
	return nil
}

// --- metric lifecycle ---

var lifecycleActions = map[string]string{"live-only": "Mark live-only", "archive": "Archive", "unarchive": "Unarchive", "hide": "Hide", "unhide": "Unhide", "delete": "Delete metadata of"}

func (s *service) planLifecycle(ctx context.Context, names []string, action string) (*changePlan, error) {
	verb, ok := lifecycleActions[action]
	if !ok {
		return nil, fmt.Errorf("unknown action")
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("select at least one metric")
	}
	databases := map[string]string{}
	if action == "delete" || action == "live-only" {
		var err error
		if databases, err = s.metricDatabases(ctx, names); err != nil {
			return nil, err
		}
	}
	plan := &changePlan{Kind: "lifecycle", Skipped: map[string]string{}}
	if len(names) == 1 {
		plan.Summary = verb + " " + names[0]
	} else {
		plan.Summary = fmt.Sprintf("%s %d metrics", verb, len(names))
	}
	now := time.Now().Format(time.RFC3339)
	for _, name := range names {
		doc, err := s.planEdit(ctx, "metadata", name, func(d map[string]any) (map[string]any, error) {
			if d == nil {
				return nil, fmt.Errorf("metadata not found")
			}
			historic, _ := d["historic"].(bool)
			switch action {
			case "live-only", "delete":
				if database := databases[name]; database != "" {
					return nil, fmt.Errorf("metric is configured in database %s", database)
				}
				if historic {
					return nil, fmt.Errorf("historic metrics cannot be %s", map[string]string{"live-only": "changed to live-only", "delete": "deleted"}[action])
				}
				if action == "delete" {
					return nil, nil
				}
				d["historic"] = false
			case "archive":
				if _, ok := d["archived"]; !ok {
					d["archived"] = now
				}
			case "unarchive":
				delete(d, "archived")
			case "hide":
				d["hidden"] = true
			case "unhide":
				delete(d, "hidden")
			}
			return d, nil
		})
		if err != nil {
			plan.Skipped[name] = err.Error()
			continue
		}
		plan.Docs = append(plan.Docs, doc)
	}
	return plan, nil
}

// --- client configurations ---

func (s *service) planCreateClient(ctx context.Context, token string) (*changePlan, error) {
	if !validClientToken(token) {
		return nil, fmt.Errorf("invalid client token")
	}
	doc, err := s.planEdit(ctx, "config", token, func(current map[string]any) (map[string]any, error) {
		if current != nil {
			return nil, fmt.Errorf("client configuration already exists")
		}
		return map[string]any{}, nil
	})
	if err != nil {
		return nil, err
	}
	return &changePlan{Kind: "create-client", Summary: "Create configuration " + token, Docs: []docChange{doc}, Return: "/clients/" + token}, nil
}

// planReplaceConfig replaces a whole configuration. hash, if given, must
// match the configuration the editor was loaded with.
func (s *service) planReplaceConfig(ctx context.Context, token string, config map[string]any, hash string, mustExist bool) (*changePlan, error) {
	if !validClientToken(token) {
		return nil, fmt.Errorf("invalid client token")
	}
	config = stripCouch(config)
	doc, err := s.planEdit(ctx, "config", token, func(current map[string]any) (map[string]any, error) {
		if current == nil && mustExist {
			return nil, fmt.Errorf("configuration %s does not exist", token)
		}
		if current != nil {
			if err := checkHash(hash, current, "the configuration"); err != nil {
				return nil, err
			}
		}
		return config, nil
	})
	if err != nil {
		return nil, err
	}
	return &changePlan{Kind: "edit-config", Summary: "Edit configuration " + token, Docs: []docChange{doc}, Reconfigure: []string{token}}, nil
}

func (s *service) planDeleteClient(ctx context.Context, token, hash string) (*changePlan, error) {
	config, err := s.planEdit(ctx, "config", token, func(current map[string]any) (map[string]any, error) {
		if current == nil {
			return nil, fmt.Errorf("configuration %s does not exist", token)
		}
		return nil, checkHash(hash, current, "the configuration")
	})
	if err != nil {
		return nil, err
	}
	plan := &changePlan{Kind: "delete-client", Summary: "Delete client " + token, Docs: []docChange{config}, Return: "/clients"}
	discovery, err := s.planEdit(ctx, "clients", token, func(map[string]any) (map[string]any, error) { return nil, nil })
	if err != nil {
		return nil, err
	}
	if discovery.Before != nil {
		plan.Docs = append(plan.Docs, discovery)
	}
	return plan, nil
}

func (s *service) getBackup(ctx context.Context, token, id string) (map[string]any, error) {
	backup, err := s.couch.get(ctx, "config_backup", id)
	if err != nil {
		return nil, err
	}
	if fmt.Sprint(backup["x-metricq-id"]) != token {
		return nil, fmt.Errorf("backup does not belong to %s", token)
	}
	return backup, nil
}

func (s *service) planRestore(ctx context.Context, token, backupID string) (*changePlan, error) {
	backup, err := s.getBackup(ctx, token, backupID)
	if err != nil {
		return nil, err
	}
	content := stripCouch(backup)
	delete(content, "x-wizard-change")
	doc, err := s.planEdit(ctx, "config", token, func(map[string]any) (map[string]any, error) { return content, nil })
	if err != nil {
		return nil, err
	}
	return &changePlan{Kind: "restore", Summary: "Restore " + token + " from " + backupID, Docs: []docChange{doc}, Reconfigure: []string{token}}, nil
}

func (s *service) planReconfigure(token string) *changePlan {
	return &changePlan{Kind: "reconfigure", Summary: "Reconfigure " + token, Reconfigure: []string{token}, ReconfigureDefault: true}
}

// Configuration items of sources are edited through their plugins
// (plugins.go, ui_sources.go).

// --- databases and combinators ---

type dbEntry struct {
	Name             string
	Min, Max, Factor int64
}

func newDBEntry(name, intervalMin, intervalMax, factor string) (dbEntry, error) {
	min, err := parseDurationNS(intervalMin)
	if err != nil {
		return dbEntry{}, fmt.Errorf("%s interval min: %w", name, err)
	}
	max, err := parseDurationNS(intervalMax)
	if err != nil {
		return dbEntry{}, fmt.Errorf("%s interval max: %w", name, err)
	}
	f, err := strconv.ParseInt(factor, 10, 64)
	if err != nil {
		return dbEntry{}, fmt.Errorf("%s: interval factor must be an integer", name)
	}
	if err = validateDatabaseIntervals(min, max, f); err != nil {
		return dbEntry{}, fmt.Errorf("%s: %w", name, err)
	}
	return dbEntry{name, min, max, f}, nil
}

// allDocsChunk is how many documents one _all_docs request reads.
const allDocsChunk = 5000

// metadataDocs reads metadata documents; metrics without a document are
// missing from the result.
func (s *service) metadataDocs(ctx context.Context, names []string) (map[string]map[string]any, error) {
	out := make(map[string]map[string]any, len(names))
	for start := 0; start < len(names); start += allDocsChunk {
		chunk := names[start:min(start+allDocsChunk, len(names))]
		var answer struct {
			Rows []struct {
				Key string         `json:"key"`
				Doc map[string]any `json:"doc"`
			} `json:"rows"`
		}
		if err := s.couch.request(ctx, "POST", "/metadata/_all_docs?include_docs=true", map[string]any{"keys": chunk}, &answer); err != nil {
			return nil, err
		}
		for _, row := range answer.Rows {
			if row.Doc != nil {
				out[row.Key] = row.Doc
			}
		}
	}
	return out, nil
}

// planDatabaseAssign stores metrics in a database configuration. Metrics that
// are already persisted (historic) or stored in another database are
// skipped: moving them is a different operation (see Phase 7 of the roadmap).
func (s *service) planDatabaseAssign(ctx context.Context, database string, entries []dbEntry) (*changePlan, error) {
	if !strings.HasPrefix(database, "db-") {
		return nil, fmt.Errorf("choose a database")
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("select at least one metric")
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	docs, err := s.metadataDocs(ctx, names)
	if err != nil {
		return nil, err
	}
	stored, err := s.metricDatabases(ctx, names)
	if err != nil {
		return nil, err
	}
	skipped := map[string]string{}
	accepted := []dbEntry{}
	for _, e := range entries {
		switch {
		case docs[e.Name] == nil:
			skipped[e.Name] = "no metadata: no source declares this metric"
		case docs[e.Name]["historic"] == true:
			skipped[e.Name] = "already persisted (historic)"
		case stored[e.Name] != "" && stored[e.Name] != database:
			skipped[e.Name] = "already configured in " + stored[e.Name]
		default:
			accepted = append(accepted, e)
		}
	}
	plan, err := s.planConfigEdit(ctx, database, "database", fmt.Sprintf("Store %d metrics in %s", len(accepted), database), func(config map[string]any) error {
		metrics, ok := config["metrics"].(map[string]any)
		if !ok {
			if config["metrics"] != nil {
				return fmt.Errorf("%s lists its metrics as names without intervals; edit its configuration directly", database)
			}
			metrics = map[string]any{}
		}
		for _, e := range accepted {
			metrics[e.Name] = map[string]any{"mode": "RW", "interval_min": e.Min, "interval_max": e.Max, "interval_factor": e.Factor}
		}
		config["metrics"] = metrics
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(skipped) > 0 {
		plan.Skipped = skipped
	}
	return plan, nil
}

// planCombinatorMetric saves (expression != nil) or deletes a combined metric.
// Other fields of an existing entry (chunk_size, metadata) are kept;
// metadata sets keys of the entry's metadata, an empty value removes a key
// (nil leaves the metadata unchanged). With strict, changing an existing
// metric requires its hash.
func (s *service) planCombinatorMetric(ctx context.Context, token, name string, expression any, metadata map[string]string, hash string, strict bool) (*changePlan, error) {
	if name == "" {
		return nil, fmt.Errorf("metric name is required")
	}
	var inputs []string
	if expression != nil {
		var err error
		if inputs, err = validateExpression(expression); err != nil {
			return nil, err
		}
		for _, input := range inputs {
			if input == name {
				return nil, fmt.Errorf("%s cannot use itself as an input", name)
			}
		}
		if existing, err := s.metricsByNames(ctx, []string{name}); err == nil {
			if m, ok := existing[name]; ok {
				if source, _ := metricSource(m); source != "" && source != token {
					return nil, fmt.Errorf("metric %s is already produced by %s", name, source)
				}
			}
		}
	}
	summary := "Save combined metric " + name
	if expression == nil {
		summary = "Delete combined metric " + name
	}
	var entryMetadata map[string]any
	plan, err := s.planConfigEdit(ctx, token, "combinator", summary, func(config map[string]any) error {
		metrics, ok := config["metrics"].(map[string]any)
		if !ok {
			metrics = map[string]any{}
		}
		current, exists := metrics[name]
		if exists && strict && hash == "" {
			return fmt.Errorf("metric %s already exists; open it to edit", name)
		}
		if exists {
			if err := checkHash(hash, current, "the combined metric"); err != nil {
				return err
			}
		}
		if expression == nil {
			if !exists {
				return fmt.Errorf("combined metric not found")
			}
			delete(metrics, name)
			config["metrics"] = metrics
			return nil
		}
		entry, _ := current.(map[string]any)
		if entry == nil {
			entry = map[string]any{}
		}
		entry["expression"] = expression
		if metadata != nil {
			md, _ := entry["metadata"].(map[string]any)
			if md == nil {
				md = map[string]any{}
			}
			for key, value := range metadata {
				if value == "" {
					delete(md, key)
				} else {
					md[key] = value
				}
			}
			if len(md) > 0 {
				entry["metadata"] = md
			} else {
				delete(entry, "metadata")
			}
		}
		entryMetadata, _ = entry["metadata"].(map[string]any)
		metrics[name] = entry
		config["metrics"] = metrics
		return nil
	})
	if err != nil {
		return nil, err
	}
	plan.Return = "/combined"
	if expression != nil {
		s.describeCombinedMetric(ctx, plan, token, expression, inputs, entryMetadata)
	}
	return plan, nil
}

// describeCombinedMetric adds warnings about the inputs and a preview of the
// result from the inputs' last values.
func (s *service) describeCombinedMetric(ctx context.Context, plan *changePlan, token string, expression any, inputs []string, entryMetadata map[string]any) {
	metadata, err := s.metricsByNames(ctx, inputs)
	if err != nil {
		plan.Warnings = append(plan.Warnings, "Inputs could not be checked: "+err.Error())
		return
	}
	units := map[string][]string{}
	for _, input := range inputs {
		m, ok := metadata[input]
		if !ok {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("Input %s has no metadata; no source declares it (yet).", input))
			continue
		}
		unit := fmt.Sprint(m["unit"])
		if m["unit"] == nil {
			unit = "(none)"
		}
		units[unit] = append(units[unit], input)
	}
	if len(units) > 1 {
		parts := []string{}
		for unit, names := range units {
			parts = append(parts, fmt.Sprintf("%s: %s", unit, strings.Join(names, ", ")))
		}
		sort.Strings(parts)
		plan.Warnings = append(plan.Warnings, "The inputs have different units — "+strings.Join(parts, "; ")+".")
	} else if len(units) == 1 && (entryMetadata == nil || entryMetadata["unit"] == nil) {
		for unit := range units {
			if unit != "(none)" {
				plan.Notes = append(plan.Notes, fmt.Sprintf("The combinator derives the unit %s from the inputs.", unit))
			}
		}
	}
	if s.history == nil || len(inputs) == 0 {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	values := map[string]float64{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	missing := []string{}
	for _, input := range inputs {
		if historic, _ := metadata[input]["historic"].(bool); !historic {
			mu.Lock()
			missing = append(missing, input)
			mu.Unlock()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := s.lastValue(pctx, input)
			mu.Lock()
			defer mu.Unlock()
			if r.Timestamp.IsZero() {
				missing = append(missing, input)
			} else {
				values[input] = r.Value
			}
		}()
	}
	wg.Wait()
	sort.Strings(missing)
	if len(missing) > 0 {
		plan.Notes = append(plan.Notes, "No stored last value for "+strings.Join(missing, ", ")+"; no preview of the result.")
		return
	}
	result, err := evaluateExpression(expression, values)
	if err != nil {
		return
	}
	parts := []string{}
	for _, input := range inputs {
		parts = append(parts, input+" = "+formatValue(values[input]))
	}
	plan.Notes = append(plan.Notes, fmt.Sprintf("With the last stored values (%s) the result is %s.", strings.Join(parts, ", "), formatValue(result)))
}

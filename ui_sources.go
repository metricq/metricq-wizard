package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The source workbench: one page per source with its items (devices, paths,
// channels, …) on the left and the selected item's settings and metrics on
// the right, driven by the source's plugin.

type sourceWorkbench struct {
	Token, Type, Plugin, ItemNoun string
	// Sink: the workbench of a sink (NSCA), without the source actions
	Sink                    bool
	Generic                 bool
	Items                   []pluginItem
	ItemsError              string
	Selected                string
	Global                  []fieldSpec
	ConfigHash              string
	Answering, Known        bool
	LastSeen, Version, Host string
	Backups                 []string
	Config                  map[string]any
	Discovery               map[string]any
}

type sourceItemPane struct {
	Token, ID, ItemNoun string
	New                 bool
	Fields              []fieldSpec
	Error               string
	SupportsMetrics     bool
	Advertised          []pluginItem
}

type sourceMetricsPane struct {
	Token, ID string
	List      pluginMetricList
	Error     string
	Total     int
	Active    int
	// Undeclared counts ticked metrics MetricQ does not know, for
	// configured-only lists (a check of a sink that waits in vain)
	Undeclared int
}

// answering reports whether a client answered the last discovery.
func (u *ui) answering(ctx context.Context, token string) bool {
	clients, _, err := u.clientList(ctx)
	if err != nil {
		return false
	}
	for _, c := range clients {
		if c.ID == token {
			return c.Active
		}
	}
	return false
}

// pluginEnv offers RPCs only to a source that answers discovery: a request
// to a stopped source would just wait for its timeout.
func (u *ui) pluginEnv(ctx context.Context, token string) pluginEnv {
	env := pluginEnv{token: token}
	if u.service.agent != nil && u.answering(ctx, token) {
		env.rpc = func(ctx context.Context, function string, payload map[string]any) (map[string]any, error) {
			ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			if payload == nil {
				payload = map[string]any{}
			}
			body, err := u.service.agent.RpcRoutingKey(ctx, "", token+"-rpc", function, payload)
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) {
					return nil, fmt.Errorf("the source did not answer %s within 12 s", function)
				}
				return nil, err
			}
			answer := map[string]any{}
			if err := decodeJSONBytes(body, &answer); err != nil {
				return nil, fmt.Errorf("unexpected answer to %s: %v", function, err)
			}
			if msg, ok := answer["error"].(string); ok && msg != "" {
				return nil, fmt.Errorf("%s: %s", function, msg)
			}
			delete(answer, "from_token")
			return answer, nil
		}
	}
	env.fetchHTTP = func(ctx context.Context, baseURL, path string, login httpLogin) ([]byte, error) {
		return fetchHTTPBody(ctx, u.service.cfg.RequestTimeout, baseURL, path, login)
	}
	env.keyOrder = func(ctx context.Context) keyOrder {
		raw, _ := u.service.couch.getRaw(ctx, "config", token)
		return keyOrderOf(raw)
	}
	return env
}

func (u *ui) sourceConfig(ctx context.Context, token string) (map[string]any, sourcePlugin, error) {
	cfg, _, err := u.service.loadDoc(ctx, "config", token)
	if err != nil {
		return nil, nil, err
	}
	if cfg == nil {
		return nil, nil, fmt.Errorf("%s has no configuration", token)
	}
	cfg = stripCouch(cfg)
	return cfg, pluginFor(token, cfg), nil
}

// sourceItemURL is the page of an item in the workbench; a sink's workbench
// lives under /clients/ so the sidebar does not mark Sources.
func sourceItemURL(token, id string) string {
	u := "/sources/" + url.PathEscape(token)
	if !strings.HasPrefix(token, "source-") {
		u = "/clients/" + url.PathEscape(token)
	}
	if id != "" {
		u += "?item=" + url.QueryEscape(id)
	}
	return u
}

// sourceWorkbenchPage renders /sources/<token>.
func (u *ui) sourceWorkbenchPage(w http.ResponseWriter, r *http.Request, token string) {
	ctx := r.Context()
	cfg, plugin, err := u.sourceConfig(ctx, token)
	if err != nil {
		apiError(w, 404, err)
		return
	}
	page := sourceWorkbench{Token: token, Type: valueText(cfg["type"]), Plugin: plugin.Name(), ItemNoun: plugin.ItemNoun(), Config: cfg,
		ConfigHash: configEntryHash(cfg), Selected: r.URL.Query().Get("item"), Sink: !strings.HasPrefix(token, "source-")}
	_, page.Generic = plugin.(genericPlugin)
	page.Items, err = plugin.Items(ctx, u.pluginEnv(ctx, token), cfg)
	if err != nil {
		page.ItemsError = err.Error()
	}
	page.Global = plugin.GlobalFields(cfg)
	if _, ok := plugin.(bacnetPlugin); ok {
		// the order of the substitutions matters: show them as stored
		raw, _ := u.service.couch.getRaw(ctx, "config", token)
		order := keyOrderOf(raw)
		for i, f := range page.Global {
			if f.Type == "json" {
				page.Global[i].Value = orderedText(cfg[f.Key], order, f.Key)
			}
		}
	}
	page.Backups, _ = u.backups(ctx, token)
	if doc := u.service.discoveredClient(ctx, token); doc != nil {
		page.Discovery = doc
		page.Known = true
		page.LastSeen, page.Version, page.Host = valueText(doc["lastseen"]), valueText(doc["version"]), valueText(doc["hostname"])
	}
	if clients, _, err := u.clientList(ctx); err == nil {
		for _, c := range clients {
			if c.ID == token {
				page.Answering = c.Active
			}
		}
	}
	if page.Selected == "" && len(page.Items) > 0 {
		page.Selected = page.Items[0].ID
	}
	u.render(w, r, "source_workbench", token, page)
}

// sourcePluginRoute handles /sources/<token>/item… and /sources/<token>/global.
func (u *ui) sourcePluginRoute(w http.ResponseWriter, r *http.Request, token string, rest []string) {
	ctx := r.Context()
	id := r.URL.Query().Get("id")
	_ = r.ParseForm()
	switch {
	case rest[0] == "global" && r.Method == http.MethodPost:
		plan, err := u.service.planConfigEdit(ctx, token, "edit-config", "Change global settings of "+token, func(cfg map[string]any) error {
			if err := checkHash(r.FormValue("config_hash"), cfg, "configuration"); err != nil {
				return err
			}
			return pluginFor(token, cfg).SaveGlobal(cfg, r.Form)
		})
		u.preview(w, r, withReturn(plan, sourceItemURL(token, "")), err)
	case len(rest) == 1 && r.Method == http.MethodGet:
		u.sourceItemPane(w, r, token, id, false)
	case len(rest) == 2 && rest[1] == "new" && r.Method == http.MethodGet:
		u.sourceItemPane(w, r, token, "", true)
	case len(rest) == 1 && r.Method == http.MethodPost:
		u.saveSourcePluginItem(w, r, token, id)
	case len(rest) == 2 && rest[1] == "delete" && r.Method == http.MethodPost:
		cfg, plugin, err := u.sourceConfig(ctx, token)
		if err != nil {
			u.preview(w, r, nil, err)
			return
		}
		name := itemLabel(ctx, plugin, cfg, id)
		plan, err := u.service.planConfigEdit(ctx, token, "edit-config", fmt.Sprintf("Remove %s %s from %s", itemNoun(plugin, id), name, token), func(cfg map[string]any) error {
			return pluginFor(token, cfg).DeleteItem(cfg, id)
		})
		u.preview(w, r, withReturn(plan, sourceItemURL(token, "")), err)
	case len(rest) == 2 && rest[1] == "metrics" && r.Method == http.MethodGet:
		u.sourceMetricsPane(w, r, token, id)
	case len(rest) == 2 && rest[1] == "metrics" && r.Method == http.MethodPost:
		summary := "Select metrics of " + id + " in " + token
		if cfg, plugin, err := u.sourceConfig(ctx, token); err == nil {
			summary = "Select metrics of " + itemLabel(ctx, plugin, cfg, id) + " in " + token
		}
		plan, err := u.service.planConfigEdit(ctx, token, "edit-config", summary, func(cfg map[string]any) error {
			return pluginFor(token, cfg).SaveMetrics(cfg, id, r.Form["metric"], r.Form)
		})
		u.preview(w, r, withReturn(plan, sourceItemURL(token, id)), err)
	default:
		http.NotFound(w, r)
	}
}

// itemNoun names the kind of one item: plugins with more than one kind
// (SNMP hosts and object collections) say so per item.
func itemNoun(plugin sourcePlugin, id string) string {
	if p, ok := plugin.(interface{ ItemNounOf(string) string }); ok && id != "" {
		return p.ItemNounOf(id)
	}
	return plugin.ItemNoun()
}

// itemLabel names an item for change summaries, without asking the source.
func itemLabel(ctx context.Context, plugin sourcePlugin, cfg map[string]any, id string) string {
	if items, err := plugin.Items(ctx, pluginEnv{}, cfg); err == nil {
		for _, it := range items {
			if it.ID == id {
				if it.Description != "" && len(it.Description) < 80 {
					return it.Name + " (" + it.Description + ")"
				}
				return it.Name
			}
		}
	}
	return id
}

func withReturn(plan *changePlan, back string) *changePlan {
	if plan != nil {
		plan.Return = back
	}
	return plan
}

func (u *ui) sourceItemPane(w http.ResponseWriter, r *http.Request, token, id string, isNew bool) {
	cfg, plugin, err := u.sourceConfig(r.Context(), token)
	pane := sourceItemPane{Token: token, ID: id, New: isNew}
	if err != nil {
		pane.Error = err.Error()
	} else {
		pane.ItemNoun = itemNoun(plugin, id)
		_, generic := plugin.(genericPlugin)
		pane.SupportsMetrics = !generic && !isNew
		pane.Fields, err = plugin.ItemFields(cfg, id)
		if err != nil {
			pane.Error = err.Error()
		}
		if isNew {
			if _, ok := plugin.(bacnetPlugin); ok {
				pane.Advertised = bacnetAdvertised(r.Context(), u.pluginEnv(r.Context(), token), cfg)
			}
			// prefill from the query, e.g. an advertised device
			for i := range pane.Fields {
				if v := r.URL.Query().Get(pane.Fields[i].Key); v != "" {
					pane.Fields[i].Value = v
				}
			}
		}
	}
	u.render(w, r, "source_item_pane", token, pane)
}

func (u *ui) saveSourcePluginItem(w http.ResponseWriter, r *http.Request, token, id string) {
	ctx := r.Context()
	cfg, plugin, err := u.sourceConfig(ctx, token)
	if err != nil {
		u.preview(w, r, nil, err)
		return
	}
	// a dry run tells whether something has to be written and the new id
	newID, changed, err := plugin.SaveItem(deepCopy(cfg), id, r.Form)
	if err != nil {
		u.preview(w, r, nil, err)
		return
	}
	if !changed {
		location, _ := json.Marshal(map[string]string{"path": sourceItemURL(token, newID), "target": "#content"})
		w.Header().Set("HX-Location", string(location))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	summary := fmt.Sprintf("Change %s %s of %s", itemNoun(plugin, id), itemLabel(ctx, plugin, cfg, id), token)
	if id == "" {
		summary = fmt.Sprintf("Add %s %s to %s", itemNoun(plugin, newID), newID, token)
	}
	plan, err := u.service.planConfigEdit(ctx, token, "edit-config", summary, func(cfg map[string]any) error {
		_, _, err := pluginFor(token, cfg).SaveItem(cfg, id, r.Form)
		return err
	})
	u.preview(w, r, withReturn(plan, sourceItemURL(token, newID)), err)
}

func (u *ui) sourceMetricsPane(w http.ResponseWriter, r *http.Request, token, id string) {
	pane := sourceMetricsPane{Token: token, ID: id}
	cfg, plugin, err := u.sourceConfig(r.Context(), token)
	if err == nil {
		pane.List, err = plugin.Metrics(r.Context(), u.pluginEnv(r.Context(), token), cfg, id)
	}
	if err != nil {
		pane.Error = err.Error()
	}
	pane.Total = len(pane.List.Metrics)
	names := []string{}
	for _, m := range pane.List.Metrics {
		if m.Active {
			pane.Active++
		}
		if m.Name != "" {
			names = append(names, m.Name)
		}
	}
	// only metrics MetricQ knows get a link to their page; the others are
	// candidates read from the device by the wizard, not data in MetricQ
	if declared, err := u.service.metricsByNames(r.Context(), names); err == nil {
		for i := range pane.List.Metrics {
			m := &pane.List.Metrics[i]
			_, m.Declared = declared[m.Name]
			if pane.List.Static && m.Active && m.Name != "" && !m.Declared {
				pane.Undeclared++
			}
		}
	}
	u.render(w, r, "source_metrics_pane", token, pane)
}

// pluginRouteFor reports whether a /sources/<token>/… path belongs to the workbench.
// sourceDeclared counts the metrics naming a source as theirs, by history,
// each linking to the catalog filtered to them: there they can be selected
// and stored.
type sourceDeclared struct {
	Token  string
	Counts []declaredCount
	Error  string
}

type declaredCount struct {
	History, Label, URL string
	Total               int
	// Exact is false for a lower bound; Legacy marks a manager that reports
	// no totals and searches stored metrics only.
	Exact, Legacy bool
}

// Legacy reports whether the manager could not count the metrics.
func (p sourceDeclared) Legacy() bool {
	for _, c := range p.Counts {
		if c.Legacy {
			return true
		}
	}
	return false
}

func (u *ui) sourceDeclared(w http.ResponseWriter, r *http.Request, token string) {
	page := sourceDeclared{Token: token}
	histories := []struct{ value, label string }{
		{catalogHistoryAll, "declared"}, {catalogHistoryUndecided, "undecided"},
		{catalogHistoryStored, "stored"}, {catalogHistoryLive, "live only"},
	}
	page.Counts = make([]declaredCount, len(histories))
	errs := make([]error, len(histories))
	var wg sync.WaitGroup
	for i, h := range histories {
		q := catalogQuery{Mode: catalogModeName, History: h.value, Filter: map[string]string{"source": token}}
		page.Counts[i] = declaredCount{History: h.value, Label: h.label, URL: "/metrics?" + q.values(0).Encode()}
		wg.Add(1)
		go func(i int, q catalogQuery) {
			defer wg.Done()
			result, err := u.service.catalog(r.Context(), q, nil)
			page.Counts[i].Total, page.Counts[i].Exact, errs[i] = result.Total, result.Exact, err
			if result.Legacy {
				page.Counts[i].Legacy = true
			}
		}(i, q)
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		page.Error = err.Error()
	}
	u.render(w, r, "source_declared", token, page)
}

func pluginRouteFor(parts []string) bool {
	return len(parts) >= 2 && (parts[1] == "item" || parts[1] == "global") && !strings.Contains(parts[1], ".")
}

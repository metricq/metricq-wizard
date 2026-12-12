package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The source workbench: one page per source with its items (devices, paths,
// channels, …) on the left and the selected item's settings and metrics on
// the right, driven by the source's plugin.

type sourceWorkbench struct {
	Token, Type, Plugin, ItemNoun string
	Generic                       bool
	Items                         []pluginItem
	ItemsError                    string
	Selected                      string
	Global                        []fieldSpec
	ConfigHash                    string
	Answering, Known              bool
	LastSeen, Version, Host       string
	Backups                       []string
	Config                        map[string]any
	Discovery                     map[string]any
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
	fetch := func(ctx context.Context, rawURL, user, password string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, u.service.cfg.RequestTimeout)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		if user != "" {
			request.SetBasicAuth(user, password)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, fmt.Errorf("%s answered %s", redactURL(rawURL), response.Status)
		}
		return io.ReadAll(io.LimitReader(response.Body, 4<<20))
	}
	env.fetchText = func(ctx context.Context, rawURL string) (string, error) {
		body, err := fetch(ctx, rawURL, "", "")
		if err != nil {
			// errors of net/http quote the URL, which may contain a password
			return "", errors.New(strings.ReplaceAll(err.Error(), rawURL, redactURL(rawURL)))
		}
		return string(body), nil
	}
	env.fetchJSON = func(ctx context.Context, rawURL, user, password string) (map[string]any, error) {
		body, err := fetch(ctx, rawURL, user, password)
		if err != nil {
			return nil, err
		}
		object := map[string]any{}
		if err := decodeJSONBytes(body, &object); err != nil {
			return nil, fmt.Errorf("the answer is not a JSON object")
		}
		return object, nil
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

func sourceItemURL(token, id string) string {
	u := "/sources/" + url.PathEscape(token)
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
		ConfigHash: configEntryHash(cfg), Selected: r.URL.Query().Get("item")}
	_, page.Generic = plugin.(genericPlugin)
	page.Items, err = plugin.Items(ctx, u.pluginEnv(ctx, token), cfg)
	if err != nil {
		page.ItemsError = err.Error()
	}
	page.Global = plugin.GlobalFields(cfg)
	page.Backups, _ = u.backups(ctx, token)
	if doc, err := u.service.couch.get(ctx, "clients", token); err == nil {
		page.Discovery = stripCouch(doc)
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
		plan, err := u.service.planConfigEdit(ctx, token, "edit-config", fmt.Sprintf("Remove %s %s from %s", plugin.ItemNoun(), name, token), func(cfg map[string]any) error {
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
		pane.ItemNoun = plugin.ItemNoun()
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
	summary := fmt.Sprintf("Change %s %s of %s", plugin.ItemNoun(), itemLabel(ctx, plugin, cfg, id), token)
	if id == "" {
		summary = fmt.Sprintf("Add %s %s to %s", plugin.ItemNoun(), newID, token)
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
	for _, m := range pane.List.Metrics {
		if m.Active {
			pane.Active++
		}
	}
	u.render(w, r, "source_metrics_pane", token, pane)
}

// pluginRouteFor reports whether a /sources/<token>/… path belongs to the workbench.
func pluginRouteFor(parts []string) bool {
	return len(parts) >= 2 && (parts[1] == "item" || parts[1] == "global") && !strings.Contains(parts[1], ".")
}

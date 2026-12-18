//go:build browser

// Browser tests: the wizard runs in-process against the MetricQ development
// environment (../metricq/docker-compose-development.yml, the defaults of
// config.go), and a headless Chromium driven by go-rod clicks through it like
// a user. Run with
//
//	go test -tags browser -run Browser ./...
//
// go-rod downloads a Chromium into ~/.cache/rod on the first run. Set
// WIZARD_BROWSER_SHOW=1 to watch the browser. Each test creates its own
// documents (token prefix "browsertest-") and removes them afterwards,
// including their backups and change records.
// See docs/development/testing.md#browser-tests.
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

type browserEnv struct {
	t       *testing.T
	svc     *service
	url     string
	browser *rod.Browser
	prefix  string
	// loginExpired makes the server answer like an authenticating proxy
	// whose session expired: a redirect to its identity provider.
	loginExpired atomic.Bool
}

// errorRecorder collects JavaScript errors and failed HTMX requests of a page.
const errorRecorder = `window.__wizErrors = [];
addEventListener('error', e => __wizErrors.push('error: ' + e.message));
addEventListener('unhandledrejection', e => __wizErrors.push('rejection: ' + e.reason));
document.addEventListener('htmx:responseError', e => __wizErrors.push('htmx ' + e.detail.xhr.status + ' ' + e.detail.pathInfo.requestPath));
document.addEventListener('htmx:swapError', e => __wizErrors.push('htmx swap error ' + e.detail.pathInfo.requestPath));
document.addEventListener('htmx:targetError', e => __wizErrors.push('htmx target missing: ' + e.detail.target));`

// skipUnlessRequired skips a test whose environment is missing something;
// with WIZARD_BROWSER_REQUIRE set (in CI) it fails instead, so a broken
// environment cannot pass as green.
func skipUnlessRequired(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("WIZARD_BROWSER_REQUIRE") != "" {
		t.Fatalf(format, args...)
	}
	t.Skipf(format, args...)
}

func newBrowserEnv(t *testing.T) *browserEnv {
	t.Helper()
	prefix := fmt.Sprintf("browsertest-%d", time.Now().UnixNano()%1_000_000_000)
	cfg := configFromEnv()
	// own token per test: the RPC queue is exclusive to one connection
	cfg.MetricQToken = "metricq-wizard-" + prefix
	cfg.HealthInterval = 0
	cfg.WebDir = "web"
	cfg.DataDir = t.TempDir()
	cfg.Users, cfg.HtpasswdFile, cfg.UserHeader = "", "", ""
	// the connection lives as long as this context, as in main
	svc, err := newService(context.Background(), cfg)
	if err != nil {
		skipUnlessRequired(t, "MetricQ development environment not reachable: %v", err)
	}
	t.Cleanup(svc.Close)
	handler, err := newHandler(svc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	e := &browserEnv{t: t, svc: svc, prefix: prefix}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.loginExpired.Load() {
			// an identity provider on another origin (here: nothing listens)
			http.Redirect(w, r, "http://127.0.0.1:9/idp/profile/SAML2/Redirect/SSO", http.StatusFound)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	e.url = srv.URL
	dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, _ = svc.discover(dctx)
	dcancel()

	l := launcher.New().Headless(os.Getenv("WIZARD_BROWSER_SHOW") == "")
	controlURL, err := l.Launch()
	if err != nil {
		t.Fatalf("launching Chromium: %v", err)
	}
	browser := rod.New().ControlURL(controlURL).Timeout(time.Minute)
	if err := browser.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = browser.Close(); l.Cleanup() })
	e.browser = browser
	return e
}

// open loads a page in a new tab and waits for its HTMX requests.
func (e *browserEnv) open(path string) *rod.Page {
	e.t.Helper()
	page, err := e.browser.Page(proto.TargetCreateTarget{})
	if err != nil {
		e.t.Fatalf("new tab: %v", err)
	}
	if _, err := page.EvalOnNewDocument(errorRecorder); err != nil {
		e.t.Fatalf("installing the error recorder: %v", err)
	}
	if err := page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: 1400, Height: 900, DeviceScaleFactor: 1}); err != nil {
		e.t.Fatalf("viewport: %v", err)
	}
	if err := page.Timeout(30 * time.Second).Navigate(e.url + path); err != nil {
		e.t.Fatalf("opening %s: %v", path, err)
	}
	// rod's WaitLoad sometimes fails with "Object reference chain is too
	// long"; ask for the ready state instead
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		state, err := page.Eval(`() => document.readyState`)
		if err == nil && state.Value.String() == "complete" {
			break
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("loading %s: %v", path, err)
		}
	}
	e.settle(page)
	return page
}

// settle waits until HTMX has no request, swap or settle in progress twice
// in a row.
func (e *browserEnv) settle(page *rod.Page) {
	e.t.Helper()
	quiet := 0
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		busy := page.MustEval(`() => !!document.querySelector('.htmx-request, .htmx-swapping, .htmx-settling, .htmx-added')`).Bool()
		if busy {
			quiet = 0
			continue
		}
		if quiet++; quiet >= 3 {
			return
		}
	}
	e.t.Fatalf("%s: HTMX did not settle", page.MustInfo().URL)
}

// noErrors fails the test for JavaScript errors and failed HTMX requests.
func (e *browserEnv) noErrors(page *rod.Page) {
	e.t.Helper()
	for _, msg := range page.MustEval(`() => window.__wizErrors || []`).Arr() {
		e.t.Errorf("%s: %s", page.MustInfo().URL, msg.String())
	}
}

// layoutIntact checks that a swap replaced the content of <main id="content">
// and not the element itself.
func (e *browserEnv) layoutIntact(page *rod.Page) {
	e.t.Helper()
	ok := page.MustEval(`() => { const c = document.getElementById('content'); return !!c && c.tagName === 'MAIN' && !!c.closest('.main-col') && c.children.length > 0; }`).Bool()
	if !ok {
		e.t.Errorf("%s: <main id=\"content\"> is missing or empty", page.MustInfo().URL)
	}
}

// outerSwapLinks lists elements that load into #content but would swap
// outerHTML, directly or inherited from an ancestor (HTMX inherits hx-swap).
func outerSwapLinks(page *rod.Page) []string {
	out := []string{}
	for _, v := range page.MustEval(`() => [...document.querySelectorAll('[hx-target="#content"]')].filter(a => {
		if (a.hasAttribute('hx-swap')) return /outerHTML/.test(a.getAttribute('hx-swap'));
		for (let p = a.parentElement; p; p = p.parentElement) {
			if (p.hasAttribute('hx-disinherit') && /hx-swap|\*/.test(p.getAttribute('hx-disinherit'))) return false;
			if (p.hasAttribute('hx-swap')) return /outerHTML/.test(p.getAttribute('hx-swap'));
		}
		return false;
	}).map(a => a.outerHTML.slice(0, 160))`).Arr() {
		out = append(out, v.String())
	}
	return out
}

// couchDoc reads a document, or nil.
func (e *browserEnv) couchDoc(db, id string) map[string]any {
	doc, err := e.svc.couch.get(context.Background(), db, id)
	if err != nil {
		return nil
	}
	return doc
}

// configFixture creates a configuration and removes it with its backups and
// change records when the test ends.
func (e *browserEnv) configFixture(token string, doc map[string]any) {
	e.t.Helper()
	ctx := context.Background()
	if err := e.svc.couch.put(ctx, "config", token, doc); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		if d, err := e.svc.couch.get(ctx, "config", token); err == nil {
			_ = e.svc.couch.del(ctx, "config", token, fmt.Sprint(d["_rev"]))
		}
		if revs, err := e.svc.couch.revs(ctx, "config_backup", "backup-"+token+"-"); err == nil {
			for id, rev := range revs {
				_ = e.svc.couch.del(ctx, "config_backup", id, rev)
			}
		}
		if records, err := e.svc.changes(ctx, token, 1000); err == nil {
			for _, r := range records {
				if d, err := e.svc.couch.get(ctx, changesDB, r.ID); err == nil {
					_ = e.svc.couch.del(ctx, changesDB, r.ID, fmt.Sprint(d["_rev"]))
				}
			}
		}
	})
}

// click clicks the first element matching selector and waits for HTMX.
func (e *browserEnv) click(page *rod.Page, selector string) {
	e.t.Helper()
	el, err := page.Timeout(10 * time.Second).Element(selector)
	if err != nil {
		e.t.Fatalf("%s: %s not found: %v", page.MustInfo().URL, selector, err)
	}
	el.MustScrollIntoView().MustClick()
	e.settle(page)
}

// clickText clicks the first element matching selector whose text matches.
func (e *browserEnv) clickText(page *rod.Page, selector, text string) {
	e.t.Helper()
	el, err := page.Timeout(10*time.Second).ElementR(selector, text)
	if err != nil {
		e.t.Fatalf("%s: %s with text %q not found: %v", page.MustInfo().URL, selector, text, err)
	}
	el.MustScrollIntoView().MustClick()
	e.settle(page)
}

// apply clicks Apply in the open review dialog and waits for the result.
func (e *browserEnv) apply(page *rod.Page) string {
	e.t.Helper()
	e.clickText(page, "dialog[open] button", "^Apply$")
	result, err := page.Timeout(30 * time.Second).Element("#change-feedback [data-change-result]")
	if err != nil {
		e.t.Fatalf("no change result after Apply: %v", err)
	}
	e.settle(page)
	return result.MustText()
}

// TestBrowserNavigation opens every sidebar entry like a user and checks
// that each page keeps the layout, has a heading and raises no errors.
func TestBrowserNavigation(t *testing.T) {
	e := newBrowserEnv(t)
	page := e.open("/")
	// open "More" so its entries are clickable
	page.MustEval(`() => document.querySelectorAll('nav details').forEach(d => d.open = true)`)
	hrefs := []string{}
	for _, v := range page.MustEval(`() => [...document.querySelectorAll('[data-nav-match]')].map(a => a.getAttribute('href'))`).Arr() {
		hrefs = append(hrefs, v.String())
	}
	if len(hrefs) < 5 {
		t.Fatalf("sidebar has only %d entries: %v", len(hrefs), hrefs)
	}
	for _, href := range hrefs {
		e.click(page, `[data-nav-match][href="`+href+`"]`)
		if got := page.MustInfo().URL; !strings.HasSuffix(got, href) {
			t.Errorf("clicking %s ended at %s", href, got)
		}
		e.layoutIntact(page)
		if !page.MustHas("#content h1") {
			t.Errorf("%s: no heading", href)
		}
		if current := page.MustEval(`() => document.querySelector('[data-nav-match][aria-current]')?.getAttribute('href') || ''`).String(); current != href {
			t.Errorf("%s: sidebar marks %q as current", href, current)
		}
		for _, link := range outerSwapLinks(page) {
			t.Errorf("%s: link would replace <main> instead of its content: %s", href, link)
		}
	}
	e.noErrors(page)
}

// TestBrowserCombinedMetric creates a combined metric from the Combined page,
// follows the result to its change record and rolls it back.
func TestBrowserCombinedMetric(t *testing.T) {
	e := newBrowserEnv(t)
	token := "transformer-" + e.prefix
	metric := e.prefix + ".sum"
	e.configFixture(token, map[string]any{"metrics": map[string]any{}})

	page := e.open("/combined")
	// with several combinators, New combined metric asks for the combinator
	if page.MustHas(".page-actions details.action-menu") {
		e.click(page, ".page-actions details.action-menu > summary")
	}
	e.click(page, `.page-actions a[href="/workshop/combinators/`+token+`/_new"]`)
	e.layoutIntact(page)
	if !page.MustHas(".expression-tree .expression-node") {
		t.Fatal("expression editor not initialised")
	}
	page.MustElement(`input[name="metric"]`).MustInput(metric)
	page.MustElement(`input[name="unit"]`).MustInput("W")
	for _, input := range []string{e.prefix + ".a", e.prefix + ".b"} {
		e.clickText(page, ".expression-tree button", "^Add input$")
		inputs := page.MustElements(`.expression-tree input[placeholder="metric.name"]`)
		inputs[len(inputs)-1].MustSelectAllText().MustInput(input)
	}
	e.clickText(page, "button", "^Review…$")
	dialog := page.MustElement("dialog[open]")
	if !strings.Contains(dialog.MustText(), metric) {
		t.Fatalf("review does not show %s:\n%s", metric, dialog.MustText())
	}
	// the combinator is not running: not preselected for reconfiguring
	if box := page.MustElement(`dialog[open] input[name="reconfigure_token"]`); box.MustProperty("checked").Bool() {
		t.Error("a combinator that does not answer is preselected for reconfiguring")
	}
	if result := e.apply(page); !strings.Contains(result, "Saved.") || !strings.Contains(result, "Not reconfigured") {
		t.Errorf("unexpected result: %s", result)
	}
	config := e.couchDoc("config", token)
	entry, _ := config["metrics"].(map[string]any)[metric].(map[string]any)
	if entry == nil || !strings.Contains(fmt.Sprint(entry["expression"]), e.prefix+".b") {
		t.Fatalf("combined metric not stored: %v", config)
	}

	// the result closes when its change record is opened
	e.clickText(page, "#change-feedback a", "View change record")
	e.layoutIntact(page)
	if page.MustHas("#change-feedback [data-change-result]") {
		t.Error("the result stays open on its own change record")
	}
	if !strings.Contains(page.MustElement("#content").MustText(), "Not reconfigured with this change") {
		t.Error("the change record does not name the client that was not reconfigured")
	}

	e.clickText(page, "button", "^Roll back…$")
	if result := e.apply(page); !strings.Contains(result, "Saved.") {
		t.Errorf("unexpected rollback result: %s", result)
	}
	config = e.couchDoc("config", token)
	if metrics, _ := config["metrics"].(map[string]any); metrics[metric] != nil {
		t.Errorf("rollback left %s in the configuration", metric)
	}
	e.noErrors(page)
}

// TestBrowserSourceWorkbench edits an LMGD source like a user: activates a
// metric of a channel and changes a channel setting, each through review and
// apply.
func TestBrowserSourceWorkbench(t *testing.T) {
	e := newBrowserEnv(t)
	token := "source-" + e.prefix
	channel := e.prefix + ".ch1"
	e.configFixture(token, map[string]any{
		"type": "source-lmgd",
		"channels": []any{
			map[string]any{"name": channel, "coupling": "AC", "voltage_range": 250, "current_range": 16, "metrics": []any{"voltage", "power"}},
		},
		"measurement": map[string]any{"mode": "cycle", "sampling_rate": 20, "filter": "none",
			"device": map[string]any{"connection": "socket", "ip": "192.0.2.5", "port": "5025", "num_channels": 1}},
	})
	page := e.open("/clients/" + token)
	e.layoutIntact(page)
	if title := page.MustElement("#content h1").MustText(); title != token {
		t.Fatalf("workbench heading %q", title)
	}
	e.click(page, `#source-items a.item-link`)
	if _, err := page.Timeout(15 * time.Second).Element(`#plugin-metrics input[name="metric"][value="current"]`); err != nil {
		t.Fatalf("metrics of the channel not shown: %v", err)
	}
	countText := func() string { return page.MustElement("[data-active-count]").MustText() }
	before := countText()
	e.click(page, `#plugin-metrics input[name="metric"][value="current"]`)
	if after := countText(); after == before {
		t.Errorf("active count did not change after selecting a metric (%q)", after)
	}
	e.clickText(page, ".metrics-pane button", "^Review selection…$")
	review := page.MustElement("dialog[open]").MustText()
	if !strings.Contains(review, "channels[0].metrics") || !strings.Contains(review, "current") {
		t.Fatalf("review does not show the new metric:\n%s", review)
	}
	if result := e.apply(page); !strings.Contains(result, "Saved.") {
		t.Errorf("unexpected result: %s", result)
	}
	ch := e.couchDoc("config", token)["channels"].([]any)[0].(map[string]any)
	if fmt.Sprint(ch["metrics"]) != "[voltage current power]" {
		t.Errorf("metrics after apply: %v", ch["metrics"])
	}

	// channel settings, after the page refreshed with the new state
	e.click(page, `#source-items a.item-link`)
	e.click(page, `details.item-settings > summary`)
	page.MustElement(`details.item-settings input[name="voltage_range"]`).MustSelectAllText().MustInput("400")
	e.clickText(page, "details.item-settings button", "^Review changes…$")
	if review := page.MustElement("dialog[open]").MustText(); !strings.Contains(review, "voltage_range") {
		t.Fatalf("review does not show the voltage range:\n%s", review)
	}
	e.apply(page)
	ch = e.couchDoc("config", token)["channels"].([]any)[0].(map[string]any)
	if fmt.Sprint(ch["voltage_range"]) != "400" || fmt.Sprint(ch["metrics"]) != "[voltage current power]" {
		t.Errorf("channel after the settings change: %v", ch)
	}
	e.noErrors(page)
}

// TestBrowserTopology filters the topology graph by a client, switches the
// measure and the data flow, opens a client from the graph and comes back
// with "Show in topology".
func TestBrowserTopology(t *testing.T) {
	e := newBrowserEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := e.svc.runHealthScan(ctx, "browser test"); err != nil {
		t.Fatalf("health scan: %v", err)
	}
	page := e.open("/clients/dependencies")
	e.layoutIntact(page)
	if _, err := page.Timeout(10 * time.Second).Element(".topology-svg a.topology-node"); err != nil {
		skipUnlessRequired(t, "the development environment has no topology to test: %v", err)
	}
	all := len(page.MustElements(".topology-svg .topology-node"))
	// a source that sends to someone, taken from the graph data
	source := page.MustEval(`() => { const g = JSON.parse(document.querySelector('.topology').dataset.topology); const known = new Set(g.nodes.filter(n => n.known).map(n => n.token)); return (g.edges.find(e => known.has(e.source)) || {}).source || ''; }`).String()
	if source == "" {
		skipUnlessRequired(t, "no edge from a known client")
	}

	page.MustElement(".topology-search").MustInput(source)
	page.KeyActions().Press('\r').MustDo()
	e.settle(page)
	shown := len(page.MustElements(".topology-svg .topology-node"))
	if shown >= all && all > 2 {
		t.Errorf("filter by %s still shows %d of %d clients", source, shown, all)
	}
	// SVG elements have no innerText
	svgText := func(el *rod.Element) string { return el.MustEval(`() => this.textContent`).String() }
	if match := page.MustElements(".topology-node.match"); len(match) != 1 || !strings.Contains(svgText(match[0]), source) {
		t.Errorf("%s is not the one marked match (%d marked)", source, len(match))
	}
	if !strings.Contains(page.MustInfo().URL, "client="+source) {
		t.Errorf("filter not in the URL: %s", page.MustInfo().URL)
	}
	page.MustElement(".topology-flow").MustSelect("with the whole data flow")
	e.settle(page)
	if !strings.Contains(page.MustInfo().URL, "flow=chain") {
		t.Errorf("flow not in the URL: %s", page.MustInfo().URL)
	}
	e.click(page, `label[for="topology-rate"]`)
	for _, v := range page.MustElements(".topology-node .node-value") {
		if text := svgText(v); !strings.HasSuffix(text, "/s") {
			t.Errorf("value %q in values-per-second mode", text)
		}
	}

	// a click highlights the client and stays on the graph; it lasts after
	// the pointer leaves, until a click on the background
	before := page.MustInfo().URL
	page.MustElement(`a.topology-node.match`).MustClick()
	page.Mouse.MustMoveTo(5, 5)
	e.settle(page)
	if page.MustInfo().URL != before {
		t.Fatalf("a single click on %s navigated to %s", source, page.MustInfo().URL)
	}
	if !page.MustHas(`.topology-svg.focused a.topology-node.match.pinned`) {
		t.Errorf("a click on %s does not keep its connections highlighted", source)
	}
	box := page.MustElement(".topology-svg").MustShape().Box()
	page.Mouse.MustMoveTo(box.X+3, box.Y+box.Height-3)
	page.Mouse.MustClick(proto.InputMouseButtonLeft)
	if page.MustHas(".topology-node.pinned") || page.MustHas(".topology-svg.focused") {
		t.Errorf("a click on the background keeps the highlight")
	}

	// a double click opens its page
	wait := page.MustWaitNavigation()
	page.MustElement(`a.topology-node.match`).MustDoubleClick()
	wait()
	e.settle(page)
	if !strings.HasSuffix(page.MustInfo().URL, "/clients/"+source) {
		t.Fatalf("double click on %s opened %s", source, page.MustInfo().URL)
	}
	e.layoutIntact(page)

	// and "Show in topology" leads back to its data flow
	e.clickText(page, "#content a", "^Show in topology$")
	if _, err := page.Timeout(10 * time.Second).Element(".topology-node.match"); err != nil {
		t.Fatalf("Show in topology does not mark %s: %v", source, err)
	}
	if got := page.MustElement(".topology-flow").MustProperty("value").String(); got != "chain" {
		t.Errorf("Show in topology flow = %q, want chain", got)
	}
	e.noErrors(page)
}

// TestBrowserCatalogSelection selects metrics in the catalog, keeps the
// selection across pages, combines them through the selection bar and
// clears it.
func TestBrowserCatalogSelection(t *testing.T) {
	e := newBrowserEnv(t)
	token := "transformer-" + e.prefix
	e.configFixture(token, map[string]any{"metrics": map[string]any{}})
	metric := strings.ReplaceAll(e.prefix, "-", "_") + ".total"

	page := e.open("/metrics")
	e.layoutIntact(page)
	boxes := page.MustElements("[data-select-metric]")
	if len(boxes) < 2 {
		skipUnlessRequired(t, "the development environment has %d metrics; 2 are needed", len(boxes))
	}
	names := []string{}
	for _, box := range boxes[:2] {
		names = append(names, *box.MustAttribute("data-select-metric"))
	}
	// the first by its checkbox, the second by a click elsewhere in its row
	e.click(page, `[data-select-metric="`+names[0]+`"]`)
	page.MustElementByJS(`n => document.querySelector('[data-select-metric="' + n + '"]').closest('tr').querySelector('td:last-child')`, names[1]).MustClick()
	e.settle(page)
	if !boxes[1].MustProperty("checked").Bool() {
		t.Errorf("a click in the row of %s does not tick its checkbox", names[1])
	}
	// a click on the metric name opens its details instead
	if len(boxes) > 2 {
		third := *boxes[2].MustAttribute("data-select-metric")
		page.MustElementByJS(`n => document.querySelector('[data-select-metric="' + n + '"]').closest('tr').querySelector('a.metric-name')`, third).MustClick()
		e.settle(page)
		if boxes[2].MustProperty("checked").Bool() {
			t.Errorf("a click on the name of %s ticks its checkbox", third)
		}
	}
	count := func() string { return page.MustElement("#selection-bar [data-selection-count]").MustText() }
	if bar := page.MustElement("#selection-bar"); !bar.MustVisible() || count() != "2 metrics" {
		t.Fatalf("selection bar after selecting two metrics: visible %v, %q", bar.MustVisible(), count())
	}

	// the selection survives navigating elsewhere
	e.clickText(page, "[data-nav-match]", "^Sources$")
	if !strings.Contains(page.MustElement("#content h1").MustText(), "Sources") {
		t.Errorf("navigation to Sources did not happen")
	}
	if count() != "2 metrics" {
		t.Errorf("selection after navigating: %q", count())
	}
	if hint := page.MustElement("#selection-bar [data-selection-outside]").MustText(); hint != "" {
		t.Errorf("a page without the metric list counts metrics outside it: %q", hint)
	}

	// the review page lists both with their source; unticking one removes it
	e.clickText(page, "#selection-bar a", "^Review selection$")
	rows, err := page.Timeout(10 * time.Second).Elements("#selection-metrics tbody tr")
	if err != nil || len(rows) != 2 {
		t.Fatalf("selection review rows: %d, %v", len(rows), err)
	}
	if text := page.MustElement("#selection-metrics").MustText(); !strings.Contains(text, names[0]) || !strings.Contains(text, names[1]) {
		t.Errorf("selection review lacks the names:\n%s", text)
	}
	rows[1].MustElement("[data-select-metric]").MustClick()
	if count() != "1 metric" {
		t.Errorf("after unticking on the review page: %q", count())
	}
	rows[1].MustElement("[data-select-metric]").MustClick()
	if count() != "2 metrics" {
		t.Errorf("after ticking again: %q", count())
	}

	e.clickText(page, "#selection-bar button", "^Combine…$")
	dialog, err := page.Timeout(10 * time.Second).Element("dialog[open]")
	if err != nil {
		t.Fatalf("Combine dialog did not open: %v", err)
	}
	if size := dialog.MustElement("[data-selection-size]").MustText(); size != "2" {
		t.Errorf("Combine dialog counts %q inputs", size)
	}
	dialog.MustElement(`select[name="transformer"]`).MustSelect(token)
	dialog.MustElement(`input[name="name"]`).MustInput(metric)
	dialog.MustElement(`input[name="reconfigure"]`).MustClick() // the test combinator does not run
	e.clickText(page, "dialog[open] button", "^Review…$")
	review := page.MustElement("dialog[open]").MustText()
	for _, want := range append([]string{metric}, names...) {
		if !strings.Contains(review, want) {
			t.Errorf("review does not mention %s:\n%s", want, review)
		}
	}
	e.apply(page)
	entry, _ := e.couchDoc("config", token)["metrics"].(map[string]any)[metric].(map[string]any)
	stored := fmt.Sprint(entry["expression"])
	for _, name := range names {
		if !strings.Contains(stored, name) {
			t.Errorf("stored expression %s lacks input %s", stored, name)
		}
	}

	e.clickText(page, "#selection-bar button", "^Clear$")
	if page.MustElement("#selection-bar").MustVisible() {
		t.Error("selection bar still visible after Clear")
	}
	e.noErrors(page)
}

// TestBrowserInspectorInView clicks the last metric of a long catalog page:
// its details must appear in the viewport, wide (beside the list) and
// narrow (above it).
func TestBrowserInspectorInView(t *testing.T) {
	e := newBrowserEnv(t)
	for _, width := range []int{1400, 700} {
		page := e.open("/metrics")
		if err := page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: width, Height: 700, DeviceScaleFactor: 1}); err != nil {
			t.Fatal(err)
		}
		links := page.MustElements("#catalog-results a.metric-name")
		if len(links) < 10 {
			skipUnlessRequired(t, "the development environment has %d metrics; 10 are needed for a long list", len(links))
		}
		last := links[len(links)-1]
		last.MustScrollIntoView()
		before := last.MustEval(`() => this.getBoundingClientRect().top`).Num()
		last.MustClick()
		if _, err := page.Timeout(10 * time.Second).Element("#metric-inspector:not([hidden]) h2"); err != nil {
			t.Fatalf("width %d: no details after clicking the last metric: %v", width, err)
		}
		e.settle(page)
		time.Sleep(600 * time.Millisecond) // smooth scrolling
		box := page.MustEval(`() => { const r = document.querySelector('#metric-inspector h2').getBoundingClientRect(); return [r.top, r.bottom, innerHeight]; }`).Arr()
		if top, bottom, height := box[0].Num(), box[1].Num(), box[2].Num(); top < 0 || bottom > height {
			t.Errorf("width %d: the details heading is out of view (top %.0f, bottom %.0f, viewport %.0f)", width, top, bottom, height)
		}
		if width >= 1100 {
			// beside the list: the list does not move (the column is reserved)
			if top := last.MustEval(`() => this.getBoundingClientRect().top`).Num(); top < before-2 || top > before+2 {
				t.Errorf("width %d: the clicked metric moved from %.0f to %.0f", width, before, top)
			}
		}
		e.noErrors(page)
	}
}

// TestBrowserCatalogFacetsFollowSearch opens "More filters" and searches for
// one metric: the suggested counts must then count only that metric.
func TestBrowserCatalogFacetsFollowSearch(t *testing.T) {
	e := newBrowserEnv(t)
	page := e.open("/metrics")
	boxes := page.MustElements("[data-select-metric]")
	if len(boxes) < 2 {
		skipUnlessRequired(t, "the development environment has %d metrics; 2 are needed", len(boxes))
	}
	metric := *boxes[0].MustAttribute("data-select-metric")
	// the largest count of any suggested value, and the number of values
	counts := func() (largest, values int) {
		r := page.MustEval(`() => {
			let largest = 0, values = 0;
			document.querySelectorAll('#catalog-suggestions datalist option').forEach(o => {
				const m = o.textContent.match(/\((\d+)\)$/);
				if (m) { values++; largest = Math.max(largest, +m[1]); }
			});
			return [largest, values];
		}`).Arr()
		return r[0].Int(), r[1].Int()
	}
	e.click(page, "[data-catalog-filters] > summary")
	if _, values := counts(); values == 0 {
		t.Fatal("no suggested filter values")
	}
	largest, _ := counts()
	if largest < 2 {
		skipUnlessRequired(t, "no filter value with more than one metric")
	}

	page.MustElement("#metric-search").MustInput(metric)
	deadline := time.Now().Add(10 * time.Second)
	for {
		e.settle(page)
		if has, _, _ := page.Has("[data-facets-unscoped]"); has {
			// the published manager lacks the catalog arguments; the UI says so
			t.Skip("the manager cannot limit counts to the search results; the suggestions say so")
		}
		if largest, values := counts(); largest <= 1 && values > 0 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("after searching %s the suggestions still count up to %d metrics (%d values)", metric, largest, values)
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.noErrors(page)
}

// TestBrowserTraceShowsConfiguration traces a combined metric and opens the
// configuration of its node and of its input.
func TestBrowserTraceShowsConfiguration(t *testing.T) {
	e := newBrowserEnv(t)
	page := e.open("/metrics")
	boxes := page.MustElements("[data-select-metric]")
	if len(boxes) == 0 {
		skipUnlessRequired(t, "the development environment has no metrics")
	}
	input := *boxes[0].MustAttribute("data-select-metric")
	token := "transformer-" + e.prefix
	metric := strings.ReplaceAll(e.prefix, "-", "_") + ".traced"
	e.configFixture(token, map[string]any{"metrics": map[string]any{
		metric: map[string]any{"expression": map[string]any{"operation": "sum", "inputs": []any{input}}},
	}})

	page = e.open("/metrics/" + metric + "/trace")
	e.layoutIntact(page)
	// the traced metric itself, shown once above the trees
	if n := len(page.MustElements(".trace-self > .trace-node")); n != 1 {
		t.Errorf("the metric itself is shown %d times above the trees", n)
	}
	if names := page.MustElements(".trace-root:not(.trace-self) > .trace-node > .trace-head .trace-name"); len(names) > 0 && names[0].MustText() == metric {
		t.Errorf("a tree starts with the traced metric again")
	}
	// its combinator entry
	e.clickText(page, ".trace-self > .trace-node > .trace-config > summary", "^combinator entry$")
	entry, err := page.Timeout(10 * time.Second).Element(".trace-self > .trace-node > .trace-config pre.config-entry")
	if err != nil {
		t.Fatalf("combinator entry not shown: %v", err)
	}
	if text := entry.MustText(); !strings.Contains(text, `"operation": "sum"`) || !strings.Contains(text, input) {
		t.Errorf("combinator entry:\n%s", text)
	}
	// its input: the configuration of the source, if the metric names one
	summaries := page.MustElements(".trace-root:not(.trace-self) .trace-config > summary")
	if len(summaries) == 0 {
		t.Logf("input %s names no source; only the combinator entry was checked", input)
	} else {
		summaries[0].MustClick()
		e.settle(page)
		slot := page.MustElement(".trace-root:not(.trace-self) .trace-config .trace-config-slot")
		if text := slot.MustText(); strings.Contains(text, "Loading") || text == "" {
			t.Errorf("source configuration of %s not loaded: %q", input, text)
		}
	}
	e.noErrors(page)
}

// TestBrowserSessionExpired simulates the expired login of an
// authenticating proxy such as Shibboleth: every request is redirected to an
// identity provider on another origin. Clicking on must then say that the
// login expired, not that the wizard is unreachable.
func TestBrowserSessionExpired(t *testing.T) {
	e := newBrowserEnv(t)
	page := e.open("/metrics")
	e.layoutIntact(page)

	e.loginExpired.Store(true)
	e.clickText(page, "[data-nav-match]", "^Sources$")
	bar, err := page.Timeout(10 * time.Second).Element(".session-expired")
	if err != nil {
		t.Fatalf("no session-expired message: %v", err)
	}
	if text := bar.MustText(); !strings.Contains(text, "Your login has expired") {
		t.Errorf("message %q", text)
	}
	if !bar.MustVisible() {
		t.Error("session-expired message not visible")
	}
	if toast := page.MustElement("#toast"); toast.MustVisible() {
		t.Errorf("a toast is shown as well: %q", toast.MustText())
	}
	// further failures do not stack messages
	e.clickText(page, "[data-nav-match]", "^Databases$")
	if n := len(page.MustElements(".session-expired")); n != 1 {
		t.Errorf("%d session-expired messages", n)
	}
}

// TestBrowserReconfigureSilentClientAsks checks that the Reconfigure button
// of a client that does not answer asks first, and that declining does
// nothing.
func TestBrowserReconfigureSilentClientAsks(t *testing.T) {
	e := newBrowserEnv(t)
	token := "source-" + e.prefix
	e.configFixture(token, map[string]any{"type": "source-example"})
	page := e.open("/clients/" + token)
	e.layoutIntact(page)
	button := page.MustElementR("button", "^Reconfigure$")
	asked := ""
	wait, handle := page.MustHandleDialog()
	go func() {
		dialog := wait()
		asked = dialog.Message
		handle(false, "")
	}()
	button.MustClick()
	time.Sleep(300 * time.Millisecond)
	e.settle(page)
	if !strings.Contains(asked, "did not answer the last discovery") {
		t.Errorf("no confirmation before reconfiguring a silent client (dialog: %q)", asked)
	}
	if records, _ := e.svc.changes(context.Background(), token, 10); len(records) != 0 {
		t.Errorf("declining the confirmation still recorded %d changes", len(records))
	}
	e.noErrors(page)
}

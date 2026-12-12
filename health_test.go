package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// putIssue and getIssue access the issue database directly.
func putIssue(t *testing.T, s *service, id string, doc map[string]any) {
	t.Helper()
	db, err := s.issueDBOrMemory()
	if err == nil {
		err = db.put(context.Background(), id, doc)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func getIssue(t *testing.T, s *service, id string) map[string]any {
	t.Helper()
	db, err := s.issueDBOrMemory()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := db.get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestDiscoveryInWizardDB(t *testing.T) {
	dir := t.TempDir()
	db, err := openIssueDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if round, err := db.lastRound(ctx); round != nil || err != nil {
		t.Fatalf("round before the first discovery: %v %v", round, err)
	}
	_ = db.putDiscovered(ctx, "sink-a", map[string]any{"hostname": "old"})
	_ = db.putDiscovered(ctx, "sink-a", map[string]any{"hostname": "h", "lastseen": "t"})
	_ = db.putDiscovered(ctx, "db-b", map[string]any{})
	if err := db.saveRound(ctx, discoveryRound{Time: "t", Answered: []string{"sink-a"}}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if db, err = openIssueDB(dir); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all, err := db.discoveredClients(ctx)
	if err != nil || len(all) != 2 || all["sink-a"]["hostname"] != "h" {
		t.Fatalf("after reopen: %v %v", all, err)
	}
	round, err := db.lastRound(ctx)
	if err != nil || round.Time != "t" || len(round.Answered) != 1 || round.Answered[0] != "sink-a" {
		t.Fatalf("round: %+v %v", round, err)
	}
	_ = db.removeDiscovered(ctx, "sink-a")
	if doc, err := db.discoveredClient(ctx, "sink-a"); doc != nil || err != nil {
		t.Fatalf("after remove: %v %v", doc, err)
	}
}

func TestIssueDBFile(t *testing.T) {
	dir := t.TempDir()
	db, err := openIssueDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.put(ctx, "stale-metric-m", map[string]any{"id": "ignored", "type": "stale", "rate": 1.5}); err != nil {
		t.Fatal(err)
	}
	if err := db.put(ctx, "stale-metric-m", map[string]any{"type": "stale", "rate": 2}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if db, err = openIssueDB(dir); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	docs, err := db.all(ctx)
	if err != nil || len(docs) != 1 || docs[0]["id"] != "stale-metric-m" || docs[0]["rate"] != json.Number("2") {
		t.Fatalf("after reopen: %v %v", docs, err)
	}
	if found, err := db.remove(ctx, "stale-metric-m"); !found || err != nil {
		t.Fatalf("remove: %v %v", found, err)
	}
	if found, _ := db.remove(ctx, "stale-metric-m"); found {
		t.Fatal("removed twice")
	}
	if doc, err := db.get(ctx, "stale-metric-m"); doc != nil || err != nil {
		t.Fatalf("get after remove: %v %v", doc, err)
	}
}

func TestIssueStoreKeepsFirstSeen(t *testing.T) {
	s, _ := testService(t)
	putIssue(t, s, "stale-metric-m", map[string]any{"type": "stale", "first_seen": "2026-01-01T00:00:00Z"})
	store, err := s.loadIssues(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	store.set(context.Background(), true, "stale", "error", "metric", "m", map[string]any{"last_timestamp": "t"})
	doc := getIssue(t, s, "stale-metric-m")
	if doc["first_seen"] != "2026-01-01T00:00:00Z" || doc["last_seen"] != store.now || doc["last_timestamp"] != "t" {
		t.Fatalf("issue %v", doc)
	}
	store.set(context.Background(), true, "stale", "error", "metric", "m", nil)
	if getIssue(t, s, "stale-metric-m")["first_seen"] != "2026-01-01T00:00:00Z" {
		t.Fatal("second update lost first_seen")
	}
	store.set(context.Background(), false, "stale", "", "metric", "m", nil)
	if getIssue(t, s, "stale-metric-m") != nil {
		t.Fatal("resolved issue not deleted")
	}
}

func TestCheckMetadata(t *testing.T) {
	s, _ := testService(t)
	s.cfg.RequiredFields = []string{"site"}
	store, _ := s.loadIssues(context.Background())
	c := &issueChecker{store: store}
	s.checkMetadata(context.Background(), c, "Bad-Name", map[string]any{"rate": 1.0, "unit": "W", "description": "d"})
	for _, id := range []string{"missing_historic-metric-Bad-Name", "missing_metadata-metric-Bad-Name", "invalid_name-metric-Bad-Name", "missing_taxonomy-metric-Bad-Name"} {
		if getIssue(t, s, id) == nil {
			t.Errorf("missing issue %s", id)
		}
	}
	if getIssue(t, s, "missing_metadata-metric-Bad-Name")["severity"] != "error" {
		t.Fatal("missing source must be an error")
	}
}

func TestDatabaseAliasHasNoMetadataIssue(t *testing.T) {
	s, fake := testService(t)
	s.cfg.RequiredFields = []string{"site"}
	fake.put("config", "db-s3", map[string]any{"metrics": map[string]any{
		"a.copy": map[string]any{"input": "a", "interval_min": 1.0},
		"b":      map[string]any{"interval_min": 1.0},
	}})
	fake.put("config", "db-list", map[string]any{"metrics": []any{"c", map[string]any{"name": "d.copy", "input": "d"}}})
	aliases := s.databaseAliases(context.Background())
	if len(aliases) != 2 || aliases["a.copy"] != "db-s3" || aliases["d.copy"] != "db-list" {
		t.Fatalf("aliases %v", aliases)
	}
	store, _ := s.loadIssues(context.Background())
	c := &issueChecker{store: store, aliases: aliases}
	s.checkMetadata(context.Background(), c, "a.copy", map[string]any{"historic": true})
	for _, id := range []string{"missing_metadata-metric-a.copy", "missing_taxonomy-metric-a.copy"} {
		if getIssue(t, s, id) != nil {
			t.Errorf("database alias got issue %s", id)
		}
	}
}

func TestAllowedAge(t *testing.T) {
	if got := allowedAge(map[string]any{"rate": 0.1}); got != time.Minute+10*time.Second {
		t.Fatalf("rate: %v", got)
	}
	if got := allowedAge(map[string]any{"interval": "5m"}); got != 6*time.Minute {
		t.Fatalf("interval string: %v", got)
	}
	if got := allowedAge(map[string]any{"interval": 30.0}); got != time.Minute+30*time.Second {
		t.Fatalf("interval seconds: %v", got)
	}
	if got := allowedAge(map[string]any{}); got != time.Minute {
		t.Fatalf("default: %v", got)
	}
}

func TestFilterIssues(t *testing.T) {
	docs := []map[string]any{
		{"type": "stale", "severity": "error", "scope_type": "metric", "scope": "a", "source": "source-a"},
		{"type": "no_value", "severity": "warning", "scope_type": "metric", "scope": "b", "source": "source-a"},
		{"type": "backlog", "severity": "warning", "scope_type": "client", "scope": "db-x"},
	}
	out, types, severities, owners := filterIssues(docs, "warning", "", "", "")
	if len(out) != 2 || len(types) != 2 || len(severities) != 2 {
		t.Fatalf("out %v types %v severities %v", out, types, severities)
	}
	if owners[0].Name != "db-x" && owners[0].Name != "source-a" || len(owners) != 2 {
		t.Fatalf("owners %v", owners)
	}
	out, _, _, _ = filterIssues(docs, "", "", "", "source-a")
	if len(out) != 2 || out[0]["type"] != "stale" {
		t.Fatalf("owner filter %v", out)
	}
}

func TestIssueDetails(t *testing.T) {
	got := issueDetails(map[string]any{"type": "backlog", "messages_ready": 12.0, "queues": []any{"a", "b"}, "error": ""})
	if got != "messages_ready: 12 · queues: a, b" {
		t.Fatalf("got %q", got)
	}
}

func TestPrometheus(t *testing.T) {
	s, _ := testService(t)
	s.cfg.HealthInterval = 15 * time.Minute
	putIssue(t, s, "stale-metric-a", map[string]any{"type": "stale", "severity": "error", "scope_type": "metric", "scope": "a", "source": "source-a"})
	w := httptest.NewRecorder()
	s.handlePrometheus(w, httptest.NewRequest("GET", "/prometheus", nil))
	body := w.Body.String()
	for _, want := range []string{
		`metricq_wizard_issues_up 1`,
		`metricq_wizard_issues{scope_type="metric",type="stale",severity="error"} 1`,
		`metricq_wizard_client_issues{client="source-a",severity="error"} 1`,
		`metricq_wizard_health_scan_interval_seconds 900`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
}

func TestCheckClients(t *testing.T) {
	s, fake := testService(t)
	rabbit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"name":"db-a-data","messages_ready":500},{"name":"sink-b-1234-data","messages_ready":5},{"name":"unrelated","messages_ready":9999}]`))
	}))
	t.Cleanup(rabbit.Close)
	s.cfg.RabbitMQAPIURL, s.cfg.RabbitMQDataVHost, s.cfg.BacklogThreshold = rabbit.URL, "/", 100
	fake.put("config", "db-a", map[string]any{})
	fake.put("config", "sink-b", map[string]any{})
	fake.put("config", "source-new", map[string]any{})
	db, _ := s.issueDBOrMemory()
	_ = db.putDiscovered(context.Background(), "sink-b", map[string]any{"lastseen": "2026-10-01T00:00:00Z"})
	_ = db.saveRound(context.Background(), discoveryRound{Time: "2026-10-05T00:00:00Z", Answered: []string{"db-a"}})
	store, _ := s.loadIssues(context.Background())
	if err := s.checkClients(context.Background(), &issueChecker{store: store}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{
		"backlog-client-db-a":                true,
		"backlog-client-sink-b":              false,
		"not_answering-client-sink-b":        true,
		"not_answering-client-db-a":          false,
		"never_discovered-client-source-new": true,
	} {
		if got := getIssue(t, s, id) != nil; got != want {
			t.Errorf("%s: got %v, want %v", id, got, want)
		}
	}
}

func TestCheckCombinators(t *testing.T) {
	s, fake := testService(t)
	gombinator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/debug/state" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"metrics":{"ok.metric":{"name":"ok.metric","pendingEvents":1},"bad.metric":{"name":"bad.metric","lastError":"publish failed","pendingEvents":500,"waitingFor":["in.a"]}}}`))
	}))
	t.Cleanup(gombinator.Close)
	s.cfg.CombinatorURLs = map[string]string{"transformer-c": gombinator.URL, "transformer-down": "http://127.0.0.1:1"}
	s.cfg.BacklogThreshold = 100
	fake.put("config", "transformer-c", map[string]any{"metrics": map[string]any{"ok.metric": map[string]any{}, "bad.metric": map[string]any{}, "new.metric": map[string]any{}}})
	putIssue(t, s, "combinator_error-metric-removed.metric", map[string]any{"type": "combinator_error", "scope_type": "metric", "scope": "removed.metric", "source": "transformer-c"})
	store, _ := s.loadIssues(context.Background())
	s.checkCombinators(context.Background(), &issueChecker{store: store})
	for id, want := range map[string]bool{
		"combinator_error-metric-bad.metric":        true,
		"combinator_backlog-metric-bad.metric":      true,
		"combinator_error-metric-ok.metric":         false,
		"combinator_no_worker-metric-new.metric":    true,
		"combinator_error-metric-removed.metric":    false,
		"state_unreachable-client-transformer-down": true,
		"state_unreachable-client-transformer-c":    false,
	} {
		if got := getIssue(t, s, id) != nil; got != want {
			t.Errorf("%s: got %v, want %v", id, got, want)
		}
	}
}

func TestCodexLink(t *testing.T) {
	link := codexLink("https://codex.example/", []string{"a.b"})
	if !strings.HasPrefix(link, "https://codex.example/?state=") {
		t.Fatalf("link %s", link)
	}
	u, _ := url.Parse(link)
	raw, err := base64.StdEncoding.DecodeString(u.Query().Get("state"))
	if err != nil || string(raw) != `{"m":[{"n":"a.b"}],"r":{"a":1,"u":"h"},"v":1}` {
		t.Fatalf("state %s %v", raw, err)
	}
	if got := parseTokenURLs(" transformer-a = http://a:8080 , bad, =x"); len(got) != 1 || got["transformer-a"] != "http://a:8080" {
		t.Fatalf("parse %v", got)
	}
}

func TestClockSkewToleranceKeepsSmallDifferences(t *testing.T) {
	if clockSkewTolerance < 30*time.Second {
		t.Fatal("a tolerance below 30 s flags normal clock differences between hosts as errors")
	}
}

func TestDatabaseConfigsFollowRevisions(t *testing.T) {
	s, fake := testService(t)
	ctx := context.Background()
	fake.dbs["config"]["db-b"] = map[string]any{"_id": "db-b", "_rev": "1-b", "metrics": map[string]any{"x": map[string]any{}, "y": map[string]any{}}}
	fake.dbs["config"]["db-a"] = map[string]any{"_id": "db-a", "_rev": "1-a", "metrics": []any{"x"}}
	fake.dbs["config"]["source-z"] = map[string]any{"_id": "source-z", "_rev": "1-z", "metrics": map[string]any{"z": map[string]any{}}}
	docs, byMetric, err := s.databaseConfigs(ctx)
	if err != nil || len(docs) != 2 || docs[0]["id"] != "db-a" || byMetric["x"] != "db-a" || byMetric["y"] != "db-b" || byMetric["z"] != "" {
		t.Fatalf("docs=%v index=%v err=%v", docs, byMetric, err)
	}
	// db-a no longer stores x: a new revision is read again
	fake.dbs["config"]["db-a"] = map[string]any{"_id": "db-a", "_rev": "2-a", "metrics": []any{}}
	if _, byMetric, _ = s.databaseConfigs(ctx); byMetric["x"] != "db-b" {
		t.Fatalf("after change: %v", byMetric)
	}
	delete(fake.dbs["config"], "db-b")
	if docs, byMetric, _ = s.databaseConfigs(ctx); len(docs) != 1 || byMetric["y"] != "" {
		t.Fatalf("after delete: %v %v", docs, byMetric)
	}
	if found, _ := s.metricDatabases(ctx, []string{"x", "y"}); len(found) != 0 {
		t.Fatalf("metricDatabases = %v", found)
	}
}

func TestIssueCacheServesReadersAndDropsOnDismiss(t *testing.T) {
	s, _ := testService(t)
	putIssue(t, s, "stale-metric-a", map[string]any{"type": "stale", "severity": "error", "scope_type": "metric", "scope": "a"})
	ctx := context.Background()
	if docs, err := s.openIssues(ctx); err != nil || len(docs) != 1 {
		t.Fatalf("docs=%v err=%v", docs, err)
	}
	// written past the cache: served from the cache until it is dropped
	putIssue(t, s, "stale-metric-b", map[string]any{"type": "stale", "severity": "error", "scope_type": "metric", "scope": "b"})
	if docs, _ := s.openIssues(ctx); len(docs) != 1 {
		t.Fatal("readers should be served from the cache")
	}
	if _, err := s.dismissIssue(ctx, "stale-metric-a"); err != nil {
		t.Fatal(err)
	}
	docs, _ := s.openIssues(ctx)
	if len(docs) != 1 || docs[0]["scope"] != "b" {
		t.Fatalf("after dismiss: %v", docs)
	}
	if found, err := s.dismissIssue(ctx, "nope"); found || err == nil {
		t.Fatal("dismissing an unknown issue is not found")
	}
}

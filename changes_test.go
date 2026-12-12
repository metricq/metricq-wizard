package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// fakeCouch is an in-memory CouchDB with documents, revisions and _all_docs.
type fakeCouch struct {
	mu   sync.Mutex
	dbs  map[string]map[string]map[string]any
	fail map[string]bool // "PUT db" or "PUT db/id" fails with 500
}

func newFakeCouch() *fakeCouch {
	return &fakeCouch{dbs: map[string]map[string]map[string]any{}, fail: map[string]bool{}}
}

func (f *fakeCouch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	db := parts[0]
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if len(parts) == 1 {
		if _, ok := f.dbs[db]; ok && r.Method == "PUT" {
			reply(412, map[string]string{"error": "file_exists"})
			return
		}
		if r.Method == "PUT" {
			f.dbs[db] = map[string]map[string]any{}
		}
		reply(200, map[string]bool{"ok": true})
		return
	}
	id := parts[1]
	docs, ok := f.dbs[db]
	if !ok {
		reply(404, map[string]string{"error": "not_found"})
		return
	}
	if id == "_all_docs" && r.Method == "POST" {
		var body struct {
			Keys []string `json:"keys"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rows := []map[string]any{}
		for _, key := range body.Keys {
			if _, ok := docs[key]; ok {
				rows = append(rows, map[string]any{"id": key, "key": key, "doc": docs[key], "value": map[string]any{"rev": docs[key]["_rev"], "deleted": docs[key]["_deleted"] == true}})
			} else {
				rows = append(rows, map[string]any{"key": key, "error": "not_found"})
			}
		}
		reply(200, map[string]any{"rows": rows})
		return
	}
	if id == "_all_docs" {
		var start, end string
		_ = json.Unmarshal([]byte(r.URL.Query().Get("startkey")), &start)
		_ = json.Unmarshal([]byte(r.URL.Query().Get("endkey")), &end)
		ids := []string{}
		for id := range docs {
			if docs[id]["_deleted"] != true && id >= start && (end == "" || id <= end) {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		if limit, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && limit < len(ids) {
			ids = ids[:limit]
		}
		rows := []map[string]any{}
		for _, id := range ids {
			row := map[string]any{"id": id, "value": map[string]any{"rev": docs[id]["_rev"]}}
			if r.URL.Query().Get("include_docs") == "true" {
				row["doc"] = docs[id]
			}
			rows = append(rows, row)
		}
		reply(200, map[string]any{"rows": rows})
		return
	}
	if id == "_find" && r.Method == "POST" {
		var body struct {
			Fields []string `json:"fields"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		ids := []string{}
		for id := range docs {
			if docs[id]["_deleted"] != true {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		out := []map[string]any{}
		for _, id := range ids {
			doc := map[string]any{"_id": id}
			for _, field := range body.Fields {
				if v, ok := docs[id][field]; ok {
					doc[field] = v
				}
			}
			out = append(out, doc)
		}
		reply(200, map[string]any{"docs": out, "bookmark": "end"})
		return
	}
	current, exists := docs[id]
	switch r.Method {
	case "GET":
		if !exists || current["_deleted"] == true {
			reply(404, map[string]string{"error": "not_found"})
			return
		}
		reply(200, current)
	case "PUT":
		if f.fail["PUT "+db] || f.fail["PUT "+db+"/"+id] {
			reply(500, map[string]string{"error": "injected"})
			return
		}
		var doc map[string]any
		_ = json.NewDecoder(r.Body).Decode(&doc)
		if exists && doc["_rev"] != current["_rev"] || !exists && doc["_rev"] != nil {
			reply(409, map[string]string{"error": "conflict"})
			return
		}
		rev := 1
		if exists {
			fmt.Sscanf(fmt.Sprint(current["_rev"]), "%d-", &rev)
			rev++
		}
		doc["_id"], doc["_rev"] = id, fmt.Sprintf("%d-x", rev)
		docs[id] = doc
		reply(201, map[string]any{"ok": true, "id": id, "rev": doc["_rev"]})
	case "DELETE":
		if !exists || r.URL.Query().Get("rev") != current["_rev"] {
			reply(409, map[string]string{"error": "conflict"})
			return
		}
		rev := 0
		fmt.Sscanf(fmt.Sprint(current["_rev"]), "%d-", &rev)
		docs[id] = map[string]any{"_id": id, "_rev": fmt.Sprintf("%d-x", rev+1), "_deleted": true}
		reply(200, map[string]bool{"ok": true})
	}
}

func (f *fakeCouch) put(db, id string, doc map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dbs[db] == nil {
		f.dbs[db] = map[string]map[string]any{}
	}
	doc["_id"], doc["_rev"] = id, "1-x"
	f.dbs[db][id] = doc
}

func (f *fakeCouch) get(db, id string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if doc, ok := f.dbs[db][id]; ok && doc["_deleted"] != true {
		return stripCouch(doc)
	}
	return nil
}

func (f *fakeCouch) count(db string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.dbs[db])
}

func testService(t *testing.T) (*service, *fakeCouch) {
	t.Helper()
	fake := newFakeCouch()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	c, err := newCouch(server.URL, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []string{"config", "clients", "metadata", "config_backup", changesDB} {
		fake.dbs[db] = map[string]map[string]any{}
	}
	return &service{couch: c, cfg: config{RequestTimeout: time.Second}}, fake
}

func TestDiffValues(t *testing.T) {
	before := map[string]any{"a": 1.0, "list": []any{1.0, 2.0}, "nested": map[string]any{"x": "old", "gone": true}, "same": "s"}
	after := map[string]any{"a": 2.0, "list": []any{1.0, 3.0}, "nested": map[string]any{"x": "new", "added": 1.0}, "same": "s"}
	got := docChange{Before: before, After: after}.Diff()
	want := []fieldDiff{
		{Path: "a", Before: "1", After: "2"},
		{Path: "list[1]", Before: "2", After: "3"},
		{Path: "nested.added", After: "1", Added: true},
		{Path: "nested.gone", Before: "true", Removed: true},
		{Path: "nested.x", Before: `"old"`, After: `"new"`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff\n got %+v\nwant %+v", got, want)
	}
}

func TestReadableJSON(t *testing.T) {
	cases := map[string]string{
		`"old"`:                              "old",
		`""`:                                 `""`,
		`10`:                                 "10",
		`{"mode":"RW","interval_factor":10}`: "interval_factor 10 · mode RW",
		`{"a":{"b":1}}`:                      `{"a":{"b":1}}`,
		`[1,2]`:                              `[1,2]`,
		`not json`:                           "not json",
	}
	for in, want := range cases {
		if got := readableJSON(in); got != want {
			t.Errorf("readableJSON(%s) = %q, want %q", in, got, want)
		}
	}
	if got := readableJSON(`{"interval_min":400000000,"mode":"RW"}`); got != "interval_min "+readableNS(400000000)+" · mode RW" {
		t.Errorf("interval in object: %q", got)
	}
	if got := readableField("metrics.a.interval_max", "400000000"); got != readableNS(400000000) {
		t.Errorf("interval field: %q", got)
	}
	if got := readableField("metrics.a.interval_factor", "10"); got != "10" {
		t.Errorf("factor field: %q", got)
	}
}

func TestDocChangeOperation(t *testing.T) {
	doc := map[string]any{"a": 1.0}
	if (docChange{After: doc}).Operation() != "create" || (docChange{Before: doc}).Operation() != "delete" || (docChange{Before: doc, After: doc}).Operation() != "update" {
		t.Fatal("unexpected operation")
	}
}

func TestPendingPlanTakenOnce(t *testing.T) {
	ctx := context.Background()
	s := &service{}
	id, err := s.addPending(ctx, &changePlan{Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := s.takePending(ctx, id); err != nil || plan == nil || plan.Summary != "x" {
		t.Fatalf("pending plan missing: %v", err)
	}
	if plan, err := s.takePending(ctx, id); err != nil || plan != nil {
		t.Fatal("pending plan applied twice")
	}
	db, _ := s.issueDBOrMemory()
	old := time.Now().Add(-2 * pendingLifetime)
	if err := db.addPending(ctx, "old", old, []byte(`{"plan":{"documents":[]},"revs":[]}`), old.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if plan, err := s.takePending(ctx, "old"); err != nil || plan != nil {
		t.Fatal("expired plan accepted")
	}
}

// A plan waiting for review survives a restart with everything applying
// needs: the planned revisions, preselection, return page, exact numbers.
func TestPendingPlanSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := openIssueDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	var after map[string]any
	if err := decodeJSONBytes([]byte(`{"big": 9007199254740993, "rate": 0.5}`), &after); err != nil {
		t.Fatal(err)
	}
	plan := &changePlan{Kind: "edit-config", Summary: "s", Docs: []docChange{{DB: "config", ID: "a", Before: map[string]any{"x": 1.0}, After: after, rev: "3-abc"}},
		ReconfigureDefault: true, Return: "/sources/a", Reconfigure: []string{"a"}}
	id, err := (&service{issues: db}).addPending(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	db, err = openIssueDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := (&service{issues: db}).takePending(ctx, id)
	if err != nil || got == nil {
		t.Fatalf("plan lost on restart: %v", err)
	}
	d := got.Docs[0]
	if d.rev != "3-abc" || !got.ReconfigureDefault || got.Return != "/sources/a" || got.Reconfigure[0] != "a" {
		t.Fatalf("plan = %+v, doc = %+v", got, d)
	}
	if !sameContent(d.After, after) || fmt.Sprint(d.After["big"]) != "9007199254740993" {
		t.Fatalf("documents changed: %v", d.After)
	}
}

func TestApplyChangeRecordsAndBacksUp(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "db-a", map[string]any{"metrics": map[string]any{}})
	fake.put("metadata", "x.y", map[string]any{"rate": 1.0})
	entry, err := newDBEntry("x.y", "1s", "24h", "10")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.planDatabaseAssign(context.Background(), "db-a", []dbEntry{entry})
	if err != nil {
		t.Fatal(err)
	}
	record, err := s.applyChange(context.Background(), plan, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if record.Status != changeApplied || record.User != "alice" || record.Reason != "test" {
		t.Fatalf("record %+v", record)
	}
	metrics := fake.get("config", "db-a")["metrics"].(map[string]any)
	if metrics["x.y"].(map[string]any)["interval_factor"] != 10.0 {
		t.Fatalf("metric not stored: %v", metrics)
	}
	stored := fake.get(changesDB, record.ID)
	if stored["status"] != changeApplied || stored["user"] != "alice" {
		t.Fatalf("change record %v", stored)
	}
	if fake.count("config_backup") != 1 {
		t.Fatal("no backup written")
	}
	for _, backup := range fake.dbs["config_backup"] {
		if backup["x-wizard-change"] != record.ID || backup["x-metricq-id"] != "db-a" {
			t.Fatalf("backup %v", backup)
		}
	}
}

func TestApplyChangeDetectsConcurrentEdit(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "source-a", map[string]any{"x": 1.0})
	plan, err := s.planReplaceConfig(context.Background(), "source-a", map[string]any{"x": 2.0}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	fake.put("config", "source-a", map[string]any{"x": 3.0})
	fake.dbs["config"]["source-a"]["_rev"] = "2-x"
	if _, err := s.applyChange(context.Background(), plan, "alice", "", nil); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("expected conflict, got %v", err)
	}
	if fake.count(changesDB) != 0 || fake.get("config", "source-a")["x"] != 3.0 {
		t.Fatal("conflicting change was applied or recorded")
	}
}

func TestApplyChangeStopsWhenBackupFails(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "source-a", map[string]any{"x": 1.0})
	fake.fail["PUT config_backup"] = true
	plan, _ := s.planReplaceConfig(context.Background(), "source-a", map[string]any{"x": 2.0}, "", true)
	record, err := s.applyChange(context.Background(), plan, "alice", "", nil)
	if err == nil || record == nil || record.Status != changeFailed {
		t.Fatalf("expected failed change, got %+v, %v", record, err)
	}
	if fake.get("config", "source-a")["x"] != 1.0 {
		t.Fatal("configuration changed although the backup failed")
	}
}

func TestApplyChangeStopsWhenRecordFails(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "source-a", map[string]any{"x": 1.0})
	fake.fail["PUT "+changesDB] = true
	plan, _ := s.planReplaceConfig(context.Background(), "source-a", map[string]any{"x": 2.0}, "", true)
	if _, err := s.applyChange(context.Background(), plan, "alice", "", nil); err == nil {
		t.Fatal("change applied without record")
	}
	if fake.get("config", "source-a")["x"] != 1.0 {
		t.Fatal("configuration changed without record")
	}
}

func TestHashMismatchIsRejected(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "source-a", map[string]any{"x": 1.0})
	if _, err := s.planReplaceConfig(context.Background(), "source-a", map[string]any{"x": 2.0}, "stale", true); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("expected hash conflict, got %v", err)
	}
	hash := configEntryHash(map[string]any{"x": 1.0})
	if _, err := s.planReplaceConfig(context.Background(), "source-a", map[string]any{"x": 2.0}, hash, true); err != nil {
		t.Fatal(err)
	}
}

func TestLifecyclePlanSkipsGuardedMetrics(t *testing.T) {
	s, fake := testService(t)
	fake.put("metadata", "a.historic", map[string]any{"historic": true})
	fake.put("metadata", "a.stored", map[string]any{})
	fake.put("metadata", "a.free", map[string]any{})
	fake.put("config", "db-x", map[string]any{"metrics": map[string]any{"a.stored": map[string]any{}}})
	plan, err := s.planLifecycle(context.Background(), []string{"a.historic", "a.stored", "a.free", "a.missing"}, "delete")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Docs) != 1 || plan.Docs[0].ID != "a.free" || plan.Docs[0].After != nil {
		t.Fatalf("docs %+v", plan.Docs)
	}
	if len(plan.Skipped) != 3 {
		t.Fatalf("skipped %v", plan.Skipped)
	}
}

func TestRollbackRestoresAndWarns(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "source-a", map[string]any{"x": 1.0})
	plan, _ := s.planReplaceConfig(context.Background(), "source-a", map[string]any{"x": 2.0}, "", true)
	record, err := s.applyChange(context.Background(), plan, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	rollback, err := s.planRollback(context.Background(), record.ID)
	if err != nil || len(rollback.Warnings) != 0 || fmt.Sprint(rollback.Docs[0].After["x"]) != "1" {
		t.Fatalf("rollback %+v %v", rollback, err)
	}
	if _, err = s.applyChange(context.Background(), rollback, "bob", "", nil); err != nil {
		t.Fatal(err)
	}
	if fake.get("config", "source-a")["x"] != 1.0 {
		t.Fatal("rollback not applied")
	}
	// changed again after the change: rollback warns
	again, _ := s.planReplaceConfig(context.Background(), "source-a", map[string]any{"x": 5.0}, "", true)
	if _, err = s.applyChange(context.Background(), again, "alice", "", nil); err != nil {
		t.Fatal(err)
	}
	if rollback, _ = s.planRollback(context.Background(), record.ID); len(rollback.Warnings) != 1 {
		t.Fatalf("expected warning, got %+v", rollback)
	}
}

func TestChangeOutcome(t *testing.T) {
	doc := docChange{DB: "config", ID: "source-a", After: map[string]any{}}
	failed := []reconfigureResult{{Token: "source-a", Error: "timeout"}}
	for _, tc := range []struct {
		c     changeRecord
		text  string
		level string
	}{
		{changeRecord{Status: changeApplied, Docs: []docChange{doc}}, "applied", "ok"},
		{changeRecord{Status: changeApplied, Docs: []docChange{doc}, Reconfigure: failed}, "saved, reconfigure failed", "warn"},
		{changeRecord{Status: changeApplied, Reconfigure: failed}, "reconfigure failed", "bad"},
		{changeRecord{Status: changeApplied, Reconfigure: []reconfigureResult{{Token: "source-a", OK: true}}}, "reconfigured", "ok"},
		{changeRecord{Status: changeFailed, Docs: []docChange{doc}}, "failed", "bad"},
	} {
		if text, level := tc.c.Outcome(); text != tc.text || level != tc.level {
			t.Errorf("%+v: %s/%s, want %s/%s", tc.c, text, level, tc.text, tc.level)
		}
	}
	if got := (changeRecord{Status: changeApplied, Docs: []docChange{doc}}).NotReconfigured(); len(got) != 1 || got[0] != "source-a" {
		t.Fatalf("not reconfigured: %v", got)
	}
	if got := (changeRecord{Status: changeApplied, Docs: []docChange{doc}, Reconfigure: failed}).NotReconfigured(); got != nil {
		t.Fatalf("a failed reconfigure was requested: %v", got)
	}
}

func TestDeleteClientForgetsDiscoveryButLeavesLegacyClients(t *testing.T) {
	s, fake := testService(t)
	ctx := context.Background()
	fake.put("config", "sink-a", map[string]any{})
	fake.put("clients", "sink-a", map[string]any{"hostname": "legacy"})
	db, _ := s.issueDBOrMemory()
	_ = db.putDiscovered(ctx, "sink-a", map[string]any{"hostname": "h"})
	plan, err := s.planDeleteClient(ctx, "sink-a", "")
	if err != nil || len(plan.Docs) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if _, err = s.applyChange(ctx, plan, "alice", "", nil); err != nil {
		t.Fatal(err)
	}
	if fake.get("config", "sink-a") != nil || s.discoveredClient(ctx, "sink-a") != nil {
		t.Fatal("client not deleted")
	}
	if fake.get("clients", "sink-a")["hostname"] != "legacy" {
		t.Fatal("the legacy wizard's clients document must stay untouched")
	}
}

func TestAuthenticator(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	a, err := newAuthenticator("alice:"+string(hash), "", "")
	if err != nil {
		t.Fatal(err)
	}
	var seen string
	handler := a.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = userFrom(r) }))
	for _, test := range []struct {
		user, password string
		status         int
	}{{"alice", "secret", 200}, {"alice", "wrong", 401}, {"", "", 401}} {
		r := httptest.NewRequest("GET", "/metrics", nil)
		if test.user != "" {
			r.SetBasicAuth(test.user, test.password)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatalf("%s/%s: status %d", test.user, test.password, w.Code)
		}
	}
	if seen != "alice" {
		t.Fatalf("user %q", seen)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/health", nil))
	if w.Code != 200 {
		t.Fatal("health check requires authentication")
	}
	if _, err := newAuthenticator("bob:plain", "", ""); err == nil {
		t.Fatal("non-bcrypt hash accepted")
	}
}

func TestUserFromProxy(t *testing.T) {
	a, _ := newAuthenticator("", "", "X-Forwarded-User")
	var seen string
	handler := a.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = userFrom(r) }))
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-User", "carol")
	handler.ServeHTTP(httptest.NewRecorder(), r)
	if seen != "carol" {
		t.Fatalf("user %q", seen)
	}
	r = httptest.NewRequest("GET", "/", nil)
	r.SetBasicAuth("dave", "checked-by-proxy")
	handler.ServeHTTP(httptest.NewRecorder(), r)
	if seen != "dave" {
		t.Fatalf("user %q", seen)
	}
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	if seen != "anonymous" {
		t.Fatalf("user %q", seen)
	}
}

func TestEnsureChangesDBIsIdempotent(t *testing.T) {
	s, fake := testService(t)
	delete(fake.dbs, changesDB)
	delete(fake.dbs, "config_backup")
	for i := 0; i < 3; i++ {
		if err := s.ensureChangesDB(context.Background()); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if rev := fake.dbs[changesDB]["_design/changes"]["_rev"]; rev != "1-x" {
		t.Fatalf("design document rewritten: rev %v", rev)
	}
	if _, ok := fake.dbs["config_backup"]; !ok {
		t.Fatal("config_backup not created")
	}
}

func TestRollbackRecreatesDeletedClient(t *testing.T) {
	s, fake := testService(t)
	fake.put("config", "sink-a", map[string]any{"label": "original"})
	plan, err := s.planDeleteClient(context.Background(), "sink-a", "")
	if err != nil {
		t.Fatal(err)
	}
	record, err := s.applyChange(context.Background(), plan, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	rollback, err := s.planRollback(context.Background(), record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rollback.Docs) != 1 {
		t.Fatalf("rollback: %+v", rollback)
	}
	for _, doc := range rollback.Docs {
		if doc.rev != "2-x" || doc.Before != nil {
			t.Fatalf("missing tombstone revision: %+v", doc)
		}
	}
	if _, err := s.applyChange(context.Background(), rollback, "alice", "", nil); err != nil {
		t.Fatal(err)
	}
	if fake.get("config", "sink-a")["label"] != "original" {
		t.Fatal("client not restored")
	}
}

func TestTombstoneRevisionDetectsConcurrentRecreation(t *testing.T) {
	s, fake := testService(t)
	fake.dbs["config"]["sink-a"] = map[string]any{"_id": "sink-a", "_rev": "2-x", "_deleted": true}
	plan, err := s.planCreateClient(context.Background(), "sink-a")
	if err != nil {
		t.Fatal(err)
	}
	fake.dbs["config"]["sink-a"]["_rev"] = "4-x"
	if _, err := s.applyChange(context.Background(), plan, "alice", "", nil); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("expected revision conflict: %v", err)
	}
}

func testHash(t *testing.T) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(hash)
}

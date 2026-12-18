package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A change is every modification of configuration or metric metadata made
// through the wizard. It is first planned (documents before and after),
// shown as a diff, then applied: the change record is written to
// changesDB, config documents are backed up, the documents are written and
// the affected clients are reconfigured. See docs/usage/changes.md.

const (
	changesDB       = "wizard_changes"
	changesDesign   = "changes"
	pendingLifetime = time.Hour
)

// docChange is one document of a plan. Before and After hold the content
// without _id/_rev; nil means the document does not exist / is deleted.
type docChange struct {
	DB     string         `json:"db"`
	ID     string         `json:"id"`
	Before map[string]any `json:"before"`
	After  map[string]any `json:"after"`
	Result string         `json:"result,omitempty"`
	rev    string
}

type changePlan struct {
	MetadataChecks []metadataCheck   `json:"metadata_checks,omitempty"`
	Kind           string            `json:"kind"`
	Summary        string            `json:"summary"`
	Docs           []docChange       `json:"documents"`
	Reconfigure    []string          `json:"reconfigure_candidates,omitempty"`
	Skipped        map[string]string `json:"skipped,omitempty"`
	Warnings       []string          `json:"warnings,omitempty"`
	Notes          []string          `json:"notes,omitempty"`
	RollbackOf     string            `json:"rollback_of,omitempty"`
	// ReconfigureDefault preselects reconfiguring the candidates.
	ReconfigureDefault bool `json:"-"`
	// Return is the page to show after applying.
	Return string `json:"-"`
}

type reconfigureResult struct {
	Token string `json:"token"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Time  string `json:"time"`
}

type changeRecord struct {
	MetadataChecks []metadataCheck     `json:"metadata_checks,omitempty"`
	ID             string              `json:"id"`
	Kind           string              `json:"kind"`
	Summary        string              `json:"summary"`
	Reason         string              `json:"reason,omitempty"`
	User           string              `json:"user"`
	Time           string              `json:"time"`
	Status         string              `json:"status"`
	Error          string              `json:"error,omitempty"`
	Docs           []docChange         `json:"documents"`
	Skipped        map[string]string   `json:"skipped,omitempty"`
	Reconfigure    []reconfigureResult `json:"reconfigure,omitempty"`
	RollbackOf     string              `json:"rollback_of,omitempty"`
}

const (
	changeApplying = "applying"
	changeApplied  = "applied"
	changeFailed   = "failed"
)

// ReconfigureFailed reports whether a client did not accept its configuration.
func (c changeRecord) ReconfigureFailed() bool {
	for _, r := range c.Reconfigure {
		if !r.OK {
			return true
		}
	}
	return false
}

// Outcome is the status as shown to people: a change can be written but not
// taken over by its client, and a change without documents only reconfigures.
// Level is "ok", "warn" or "bad".
func (c changeRecord) Outcome() (text, level string) {
	switch {
	case c.Status != changeApplied:
		return c.Status, "bad"
	case len(c.Docs) == 0 && c.ReconfigureFailed():
		return "reconfigure failed", "bad"
	case len(c.Docs) == 0:
		return "reconfigured", "ok"
	case c.ReconfigureFailed():
		return "saved, reconfigure failed", "warn"
	}
	return "applied", "ok"
}

// NotReconfigured lists the clients whose configuration the change wrote
// without reconfiguring them: they keep running with the previous one.
func (c changeRecord) NotReconfigured() []string {
	if c.Status != changeApplied {
		return nil
	}
	done := map[string]bool{}
	for _, r := range c.Reconfigure {
		done[r.Token] = true
	}
	var out []string
	for _, d := range c.Docs {
		if d.DB == "config" && d.After != nil && !done[d.ID] {
			out = append(out, d.ID)
		}
	}
	return out
}

// OutcomeText and OutcomeLevel give Outcome to templates.
func (c changeRecord) OutcomeText() string  { text, _ := c.Outcome(); return text }
func (c changeRecord) OutcomeLevel() string { _, level := c.Outcome(); return level }

// --- planning helpers ---

func deepCopy(doc map[string]any) map[string]any {
	if doc == nil {
		return nil
	}
	b, _ := json.Marshal(doc)
	var out map[string]any
	_ = decodeJSONBytes(b, &out)
	return out
}

func sameContent(a, b map[string]any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// putKeepingOrder writes a document with the keys of its objects in the
// order of the stored revision (new keys follow, sorted), so a change does
// not reorder what it did not touch. Clients may depend on that order, e.g.
// the BACnet source's name substitutions.
func (s *service) putKeepingOrder(ctx context.Context, db, id string, doc map[string]any) error {
	var order keyOrder
	if db == "config" {
		if raw, err := s.couch.getRaw(ctx, db, id); err == nil {
			order = keyOrderOf(raw)
		}
	}
	if len(order) == 0 {
		return s.couch.put(ctx, db, id, doc)
	}
	body, err := marshalOrdered(doc, order)
	if err != nil {
		return err
	}
	return s.couch.request(ctx, "PUT", "/"+db+"/"+escaped(id), json.RawMessage(body), nil)
}

// loadDoc returns the content (without _id/_rev) and revision of a document,
// or nil content if it does not exist.
func (s *service) loadDoc(ctx context.Context, db, id string) (map[string]any, string, error) {
	doc, err := s.couch.get(ctx, db, id)
	if err != nil {
		if isNotFound(err) {
			rev, lookupErr := s.couch.deletedRevision(ctx, db, id)
			return nil, rev, lookupErr
		}
		return nil, "", err
	}
	return stripCouch(doc), fmt.Sprint(doc["_rev"]), nil
}

// planEdit plans a modification of one document by mutate, which works on a
// copy of the current content (nil if the document does not exist) and
// returns the new content (nil deletes the document).
func (s *service) planEdit(ctx context.Context, db, id string, mutate func(current map[string]any) (map[string]any, error)) (docChange, error) {
	current, rev, err := s.loadDoc(ctx, db, id)
	if err != nil {
		return docChange{}, err
	}
	after, err := mutate(deepCopy(current))
	if err != nil {
		return docChange{}, err
	}
	// Preserve JSON numbers through the plan and its copies.
	return docChange{DB: db, ID: id, Before: current, After: deepCopy(after), rev: rev}, nil
}

// planConfigEdit plans a change of an existing client configuration.
func (s *service) planConfigEdit(ctx context.Context, token, kind, summary string, mutate func(config map[string]any) error) (*changePlan, error) {
	doc, err := s.planEdit(ctx, "config", token, func(current map[string]any) (map[string]any, error) {
		if current == nil {
			return nil, fmt.Errorf("configuration %s does not exist", token)
		}
		return current, mutate(current)
	})
	if err != nil {
		return nil, err
	}
	return &changePlan{Kind: kind, Summary: summary, Docs: []docChange{doc}, Reconfigure: []string{token}}, nil
}

// --- diff ---

type fieldDiff struct {
	Path, Before, After string
	Added, Removed      bool
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// BeforeText and AfterText are the values for people: strings without
// quotes, flat objects as "key value · key value", everything else as JSON.
func (f fieldDiff) BeforeText() string { return readableField(f.Path, f.Before) }
func (f fieldDiff) AfterText() string  { return readableField(f.Path, f.After) }

// readableField reads a single interval value (database configurations store
// interval_min and interval_max in nanoseconds) as a duration.
func readableField(path, text string) string {
	key := path[strings.LastIndex(path, ".")+1:]
	var n float64
	if isIntervalKey(key) && json.Unmarshal([]byte(text), &n) == nil {
		return readableNS(int64(n))
	}
	return readableJSON(text)
}

func isIntervalKey(key string) bool { return key == "interval_min" || key == "interval_max" }

func readableJSON(text string) string {
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return text
	}
	switch x := v.(type) {
	case string:
		if x == "" {
			return `""`
		}
		return x
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k, val := range x {
			switch val.(type) {
			case map[string]any, []any:
				return text
			}
			keys = append(keys, k)
		}
		if len(keys) == 0 || len(keys) > 8 {
			return text
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			val := jsonText(x[k])
			switch t := x[k].(type) {
			case string:
				val = t
			case float64:
				if isIntervalKey(k) {
					val = readableNS(int64(t))
				}
			}
			parts[i] = k + " " + val
		}
		return strings.Join(parts, " · ")
	}
	return text
}

// diffValues lists the changed leaves between two JSON values. Objects are
// compared key by key, arrays of equal length element by element; anything
// else is reported as a whole.
func diffValues(path string, before, after any, out *[]fieldDiff) {
	if reflect.DeepEqual(before, after) {
		return
	}
	bm, bok := before.(map[string]any)
	am, aok := after.(map[string]any)
	if bok && aok {
		keys := map[string]bool{}
		for k := range bm {
			keys[k] = true
		}
		for k := range am {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			bv, inB := bm[k]
			av, inA := am[k]
			child := k
			if path != "" {
				child = path + "." + k
			}
			switch {
			case !inB:
				*out = append(*out, fieldDiff{Path: child, After: jsonText(av), Added: true})
			case !inA:
				*out = append(*out, fieldDiff{Path: child, Before: jsonText(bv), Removed: true})
			default:
				diffValues(child, bv, av, out)
			}
		}
		return
	}
	ba, bok := before.([]any)
	aa, aok := after.([]any)
	if bok && aok && len(ba) == len(aa) {
		for i := range ba {
			diffValues(fmt.Sprintf("%s[%d]", path, i), ba[i], aa[i], out)
		}
		return
	}
	*out = append(*out, fieldDiff{Path: path, Before: jsonText(before), After: jsonText(after)})
}

func (d docChange) Diff() []fieldDiff {
	out := []fieldDiff{}
	switch {
	case d.Before == nil && d.After == nil:
	case d.Before == nil:
		diffValues("", map[string]any{}, d.After, &out)
	case d.After == nil:
		diffValues("", d.Before, map[string]any{}, &out)
	default:
		diffValues("", d.Before, d.After, &out)
	}
	return out
}

func (d docChange) Operation() string {
	switch {
	case d.Before == nil && d.After != nil:
		return "create"
	case d.After == nil:
		return "delete"
	}
	return "update"
}

// --- pending plans ---

// Changes shown for review wait in the wizard's SQLite database
// (pending_changes), so a restart between review and Apply loses nothing.
// They expire after pendingLifetime and are applied at most once.

// storedPlan is a pending plan as stored, with what the plan's JSON leaves
// out: the planned revisions (the conflict check when applying), the
// reconfigure preselection and the page to return to.
type storedPlan struct {
	Plan               *changePlan `json:"plan"`
	Revs               []string    `json:"revs"`
	ReconfigureDefault bool        `json:"reconfigure_default,omitempty"`
	Return             string      `json:"return,omitempty"`
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// addPending stores a plan for review and returns its id.
func (s *service) addPending(ctx context.Context, plan *changePlan) (string, error) {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return "", err
	}
	stored := storedPlan{Plan: plan, Revs: make([]string, len(plan.Docs)), ReconfigureDefault: plan.ReconfigureDefault, Return: plan.Return}
	for i, d := range plan.Docs {
		stored.Revs[i] = d.rev
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return "", err
	}
	id := randomID()
	now := time.Now()
	return id, db.addPending(ctx, id, now, raw, now.Add(-pendingLifetime))
}

// takePending returns a pending plan and removes it; nil if it is not
// pending (applied, cancelled, expired or unknown).
func (s *service) takePending(ctx context.Context, id string) (*changePlan, error) {
	db, err := s.issueDBOrMemory()
	if err != nil {
		return nil, err
	}
	raw, created, err := db.takePending(ctx, id)
	if err != nil || raw == nil || time.Since(created) > pendingLifetime {
		return nil, err
	}
	var stored storedPlan
	if err := decodeJSONBytes(raw, &stored); err != nil {
		return nil, fmt.Errorf("pending change %s: %w", id, err)
	}
	plan := stored.Plan
	if plan == nil || len(stored.Revs) != len(plan.Docs) {
		return nil, fmt.Errorf("pending change %s is damaged", id)
	}
	for i := range plan.Docs {
		plan.Docs[i].rev = stored.Revs[i]
	}
	plan.ReconfigureDefault, plan.Return = stored.ReconfigureDefault, stored.Return
	return plan, nil
}

// --- applying ---

func changeID(now time.Time) string {
	return "change-" + now.UTC().Format("20060102T150405.000000Z") + "-" + randomID()[:6]
}

func (s *service) saveChange(ctx context.Context, record *changeRecord, rev *string) error {
	doc := map[string]any{}
	b, _ := json.Marshal(record)
	_ = decodeJSONBytes(b, &doc)
	delete(doc, "id")
	if *rev != "" {
		doc["_rev"] = *rev
	}
	var answer struct {
		Rev string `json:"rev"`
	}
	if err := s.couch.request(ctx, "PUT", "/"+changesDB+"/"+escaped(record.ID), doc, &answer); err != nil {
		return err
	}
	*rev = answer.Rev
	return nil
}

var errNothingToApply = errors.New("nothing to change")

// applyChange applies a plan and records it. The returned record describes
// what happened, also when an error is returned after the record was written.
func (s *service) applyChange(ctx context.Context, plan *changePlan, user, reason string, reconfigure []string) (*changeRecord, error) {
	docs := []docChange{}
	for _, d := range plan.Docs {
		if !sameContent(d.Before, d.After) {
			docs = append(docs, d)
		}
	}
	if len(docs) == 0 && len(reconfigure) == 0 {
		return nil, errNothingToApply
	}
	// the documents must still be as planned
	for _, d := range docs {
		_, rev, err := s.loadDoc(ctx, d.DB, d.ID)
		if err != nil {
			return nil, err
		}
		if rev != d.rev {
			return nil, fmt.Errorf("%s/%s was changed since this change was planned; plan it again", d.DB, d.ID)
		}
	}

	for _, check := range plan.MetadataChecks {
		doc, err := s.couch.get(ctx, "metadata", check.Metric)
		if err != nil {
			return nil, err
		}
		if source, _ := metricSource(doc); source != check.Source {
			return nil, fmt.Errorf("the source of %s changed since planning; reload before saving", check.Metric)
		}
	}
	now := time.Now()
	record := &changeRecord{ID: changeID(now), Kind: plan.Kind, Summary: plan.Summary, Reason: reason, User: user, Time: now.Format(time.RFC3339Nano), Status: changeApplying, Docs: docs, Skipped: plan.Skipped, RollbackOf: plan.RollbackOf}
	recordRev := ""
	if err := s.saveChange(ctx, record, &recordRev); err != nil {
		return nil, fmt.Errorf("recording the change failed, nothing was changed: %w", err)
	}
	fail := func(err error) (*changeRecord, error) {
		record.Status, record.Error = changeFailed, err.Error()
		if saveErr := s.saveChange(ctx, record, &recordRev); saveErr != nil {
			return record, fmt.Errorf("%w (updating the change record failed too: %v)", err, saveErr)
		}
		return record, err
	}
	for _, d := range docs {
		if d.DB == "config" && d.Before != nil {
			if err := s.backupWithChange(ctx, d.ID, d.Before, record.ID); err != nil {
				return fail(fmt.Errorf("backup of %s failed, nothing was changed: %w", d.ID, err))
			}
		}
	}
	for i := range record.Docs {
		d := &record.Docs[i]
		var err error
		if d.After == nil {
			err = s.couch.del(ctx, d.DB, d.ID, d.rev)
		} else {
			doc := deepCopy(d.After)
			if d.rev != "" {
				doc["_rev"] = d.rev
			}
			err = s.putKeepingOrder(ctx, d.DB, d.ID, doc)
		}
		if err != nil {
			d.Result = err.Error()
			return fail(fmt.Errorf("writing %s/%s failed: %w", d.DB, d.ID, err))
		}
		d.Result = "ok"
		// a deleted client is forgotten until it answers discovery again
		if d.DB == "config" && d.After == nil {
			if db, err := s.issueDBOrMemory(); err == nil {
				_ = db.removeDiscovered(ctx, d.ID)
			}
		}
	}
	record.Reconfigure = s.reconfigureAll(ctx, reconfigure)
	record.MetadataChecks = s.checkDeclarations(ctx, plan.MetadataChecks, record.Reconfigure)
	record.Status = changeApplied
	if err := s.saveChange(ctx, record, &recordRev); err != nil {
		return record, fmt.Errorf("the change was applied, but updating its record failed: %w", err)
	}
	return record, nil
}

func (s *service) reconfigureAll(ctx context.Context, tokens []string) []reconfigureResult {
	results := make([]reconfigureResult, len(tokens))
	var wg sync.WaitGroup
	for i, token := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rctx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
			defer cancel()
			err := s.rpcConfig(rctx, token)
			results[i] = reconfigureResult{Token: token, OK: err == nil, Time: time.Now().Format(time.RFC3339)}
			if err != nil {
				results[i].Error = err.Error()
			}
		}()
	}
	wg.Wait()
	return results
}

// --- reading changes ---

func (s *service) change(ctx context.Context, id string) (*changeRecord, error) {
	doc, err := s.couch.get(ctx, changesDB, id)
	if err != nil {
		return nil, err
	}
	return decodeChange(id, doc)
}

func decodeChange(id string, doc map[string]any) (*changeRecord, error) {
	b, _ := json.Marshal(stripCouch(doc))
	var record changeRecord
	if err := decodeJSONBytes(b, &record); err != nil {
		return nil, err
	}
	record.ID = id
	return &record, nil
}

// changes lists the newest changes; with a token, only changes that touched
// the token's configuration or reconfigured it.
func (s *service) changes(ctx context.Context, token string, limit int) ([]*changeRecord, error) {
	var rows struct {
		Rows []struct {
			ID  string         `json:"id"`
			Doc map[string]any `json:"doc"`
		} `json:"rows"`
	}
	query := url.Values{"include_docs": {"true"}, "descending": {"true"}, "limit": {strconv.Itoa(limit)}}
	path := "/" + changesDB + "/_all_docs"
	if token == "" {
		query.Set("startkey", jsonText("change-\ufff0"))
		query.Set("endkey", jsonText("change-"))
	} else {
		path = "/" + changesDB + "/_design/" + changesDesign + "/_view/by_token"
		query.Set("startkey", jsonText([]any{token, map[string]any{}}))
		query.Set("endkey", jsonText([]any{token}))
	}
	path += "?" + query.Encode()
	if err := s.couch.request(ctx, "GET", path, nil, &rows); err != nil {
		return nil, err
	}
	out := []*changeRecord{}
	seen := map[string]bool{}
	for _, row := range rows.Rows {
		if row.Doc == nil || seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		record, err := decodeChange(row.ID, row.Doc)
		if err == nil {
			out = append(out, record)
		}
	}
	return out, nil
}

// ensureChangesDB creates the changes database and its view if missing, and
// the backup database: a MetricQ installed without the legacy wizard has no
// config_backup, and no change could be applied without a backup.
func (s *service) ensureChangesDB(ctx context.Context) error {
	for _, db := range []string{changesDB, "config_backup"} {
		if err := s.couch.request(ctx, "PUT", "/"+db, nil, nil); err != nil && !strings.Contains(err.Error(), "412") {
			return err
		}
	}
	design := map[string]any{"language": "javascript", "views": map[string]any{
		"by_token": map[string]any{"map": `function (doc) {
  var seen = {};
  (doc.documents || []).forEach(function (d) {
    var key = d.db === "config" ? d.id : (d.db === "metadata" ? "metric:" + d.id : null);
    if (key !== null && !seen[key]) { seen[key] = true; emit([key, doc.time], null); }
  });
  (doc.reconfigure || []).forEach(function (r) {
    if (!seen[r.token]) { seen[r.token] = true; emit([r.token, doc.time], null); }
  });
}`},
	}}
	var current map[string]any
	err := s.couch.request(ctx, "GET", "/"+changesDB+"/_design/"+changesDesign, nil, &current)
	if err == nil {
		if reflect.DeepEqual(current["views"], jsonRoundTrip(design["views"])) {
			return nil
		}
		design["_rev"] = current["_rev"]
	}
	return s.couch.request(ctx, "PUT", "/"+changesDB+"/_design/"+changesDesign, design, nil)
}

func jsonRoundTrip(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = decodeJSONBytes(b, &out)
	return out
}

// --- rollback ---

// revertFields returns current with every top-level field that differs
// between before and after set back to its value in before (or removed if
// before did not have it).
func revertFields(current, before, after map[string]any) map[string]any {
	out := deepCopy(current)
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	for k := range keys {
		if reflect.DeepEqual(before[k], after[k]) {
			continue
		}
		if value, ok := before[k]; ok {
			out[k] = deepCopy(map[string]any{"v": value})["v"]
		} else {
			delete(out, k)
		}
	}
	return out
}

// planRollback restores every document of a change to its state before the
// change. Metadata documents are reverted field by field; other documents
// are restored completely, with a warning if they were changed again.
func (s *service) planRollback(ctx context.Context, id string) (*changePlan, error) {
	record, err := s.change(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.Status == changeApplying {
		return nil, fmt.Errorf("change %s is still being applied", id)
	}
	plan := &changePlan{Kind: "rollback", Summary: "Roll back: " + record.Summary, RollbackOf: id, ReconfigureDefault: true}
	for i := len(record.Docs) - 1; i >= 0; i-- {
		d := record.Docs[i]
		if d.Result != "ok" {
			continue
		}
		current, rev, err := s.loadDoc(ctx, d.DB, d.ID)
		if err != nil {
			return nil, err
		}
		if d.DB != "metadata" && !sameContent(current, d.After) {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s/%s was changed after this change; rolling back also discards those later changes.", d.DB, d.ID))
		}
		after := d.Before
		if d.DB == "metadata" && current != nil && d.Before != nil && d.After != nil {
			// the manager and sources keep writing metadata: revert only the
			// fields this change touched and keep everything else
			after = revertFields(current, d.Before, d.After)
		}
		plan.Docs = append(plan.Docs, docChange{DB: d.DB, ID: d.ID, Before: current, After: after, rev: rev})
		if d.DB == "config" && d.Before != nil {
			plan.Reconfigure = append(plan.Reconfigure, d.ID)
		}
	}
	return plan, nil
}

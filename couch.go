package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type couch struct {
	base   *url.URL
	client *http.Client
}
type couchRows struct {
	Rows []struct {
		ID    string         `json:"id"`
		Doc   map[string]any `json:"doc"`
		Value struct {
			Rev string `json:"rev"`
		} `json:"value"`
	} `json:"rows"`
}

func newCouch(raw string, timeout time.Duration) (*couch, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil {
		return nil, err
	}
	return &couch{u, &http.Client{Timeout: timeout}}, nil
}
func (c *couch) request(ctx context.Context, method, path string, body any, out any) error {
	u := *c.base
	pathParts := strings.SplitN(path, "?", 2)
	u.RawPath = strings.TrimRight(c.base.EscapedPath(), "/") + pathParts[0]
	var err error
	u.Path, err = url.PathUnescape(u.RawPath)
	if err != nil {
		return err
	}
	u.RawQuery = ""
	if len(pathParts) == 2 {
		u.RawQuery = pathParts[1]
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &couchError{Status: resp.StatusCode, Message: fmt.Sprintf("CouchDB %s: %s", resp.Status, strings.TrimSpace(string(b)))}
	}
	if out != nil {
		d := json.NewDecoder(resp.Body)
		d.UseNumber()
		return d.Decode(out)
	}
	return nil
}
func escaped(v string) string { return url.PathEscape(v) }
func stripCouch(doc map[string]any) map[string]any {
	out := make(map[string]any, len(doc))
	for k, v := range doc {
		if k != "_id" && k != "_rev" && k != "x-metricq-id" {
			out[k] = v
		}
	}
	return out
}
func (c *couch) list(ctx context.Context, db string) ([]map[string]any, error) {
	var r couchRows
	err := c.request(ctx, "GET", "/"+db+"/_all_docs?include_docs=true", nil, &r)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, row := range r.Rows {
		if !strings.HasPrefix(row.ID, "_") {
			row.Doc["id"] = row.ID
			out = append(out, row.Doc)
		}
	}
	return out, nil
}

// list reads every document in full. In production the config db holds
// documents of several MB and metadata hundreds of thousands of documents:
// prefer ids, listPrefix or listFields wherever they suffice.

// prefixRange is the _all_docs query for ids starting with prefix.
func prefixRange(prefix string) string {
	start, _ := json.Marshal(prefix)
	end, _ := json.Marshal(prefix + "￰")
	return "startkey=" + url.QueryEscape(string(start)) + "&endkey=" + url.QueryEscape(string(end))
}

// ids returns the ids of the documents starting with prefix ("" for all),
// without their bodies.
func (c *couch) ids(ctx context.Context, db, prefix string) ([]string, error) {
	var r couchRows
	query := ""
	if prefix != "" {
		query = "?" + prefixRange(prefix)
	}
	if err := c.request(ctx, "GET", "/"+db+"/_all_docs"+query, nil, &r); err != nil {
		return nil, err
	}
	out := []string{}
	for _, row := range r.Rows {
		if !strings.HasPrefix(row.ID, "_") {
			out = append(out, row.ID)
		}
	}
	return out, nil
}

// couchEachPage is how many documents each reads per request.
const couchEachPage = 2000

// each calls fn for every document of db in id order, reading couchEachPage
// documents per request, so that a database of a million documents is never
// held in memory at once. fn must not keep doc beyond what it needs.
func (c *couch) each(ctx context.Context, db string, fn func(id string, doc map[string]any) error) error {
	start := ""
	for {
		q := url.Values{"include_docs": {"true"}, "limit": {strconv.Itoa(couchEachPage + 1)}}
		if start != "" {
			key, _ := json.Marshal(start)
			q.Set("startkey", string(key))
		}
		var r couchRows
		if err := c.request(ctx, "GET", "/"+db+"/_all_docs?"+q.Encode(), nil, &r); err != nil {
			return err
		}
		rows := r.Rows
		more := len(rows) > couchEachPage
		if more {
			start, rows = rows[couchEachPage].ID, rows[:couchEachPage]
		}
		for _, row := range rows {
			if strings.HasPrefix(row.ID, "_") || row.Doc == nil {
				continue
			}
			if err := fn(row.ID, row.Doc); err != nil {
				return err
			}
		}
		if !more {
			return nil
		}
	}
}

// revs returns id → current revision of the documents starting with prefix,
// without their bodies: enough to tell which cached documents changed.
func (c *couch) revs(ctx context.Context, db, prefix string) (map[string]string, error) {
	var r couchRows
	if err := c.request(ctx, "GET", "/"+db+"/_all_docs?"+prefixRange(prefix), nil, &r); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, row := range r.Rows {
		if !strings.HasPrefix(row.ID, "_") {
			out[row.ID] = row.Value.Rev
		}
	}
	return out, nil
}

// listPrefix reads the documents whose id starts with prefix, e.g. all
// db-* configurations, without touching the others.
func (c *couch) listPrefix(ctx context.Context, db, prefix string) ([]map[string]any, error) {
	var r couchRows
	if err := c.request(ctx, "GET", "/"+db+"/_all_docs?include_docs=true&"+prefixRange(prefix), nil, &r); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, row := range r.Rows {
		if row.Doc != nil && !strings.HasPrefix(row.ID, "_") {
			row.Doc["id"] = row.ID
			out = append(out, row.Doc)
		}
	}
	return out, nil
}

// couchFindPage is the page size of listFields.
const couchFindPage = 5000

// listFields reads only the given top-level fields of every document
// (Mango _find with a projection), so large documents are not transferred.
func (c *couch) listFields(ctx context.Context, db string, fields ...string) ([]map[string]any, error) {
	out := []map[string]any{}
	bookmark := ""
	for {
		body := map[string]any{
			"selector": map[string]any{"_id": map[string]any{"$gt": nil}},
			"fields":   append([]string{"_id"}, fields...),
			"limit":    couchFindPage,
		}
		if bookmark != "" {
			body["bookmark"] = bookmark
		}
		var r struct {
			Docs     []map[string]any `json:"docs"`
			Bookmark string           `json:"bookmark"`
		}
		if err := c.request(ctx, "POST", "/"+db+"/_find", body, &r); err != nil {
			return nil, err
		}
		for _, doc := range r.Docs {
			id := fmt.Sprint(doc["_id"])
			if strings.HasPrefix(id, "_") {
				continue
			}
			delete(doc, "_id")
			doc["id"] = id
			out = append(out, doc)
		}
		if len(r.Docs) < couchFindPage || r.Bookmark == "" || r.Bookmark == bookmark {
			return out, nil
		}
		bookmark = r.Bookmark
	}
}

func (c *couch) get(ctx context.Context, db, id string) (map[string]any, error) {
	var d map[string]any
	err := c.request(ctx, "GET", "/"+db+"/"+escaped(id), nil, &d)
	return d, err
}

// getRaw returns a document as stored, for the order of its keys.
func (c *couch) getRaw(ctx context.Context, db, id string) ([]byte, error) {
	var raw json.RawMessage
	err := c.request(ctx, "GET", "/"+db+"/"+escaped(id), nil, &raw)
	return raw, err
}

func (c *couch) put(ctx context.Context, db, id string, document map[string]any) error {
	return c.request(ctx, "PUT", "/"+db+"/"+escaped(id), document, nil)
}
func (c *couch) del(ctx context.Context, db, id, rev string) error {
	return c.request(ctx, "DELETE", "/"+db+"/"+escaped(id)+"?rev="+url.QueryEscape(rev), nil, nil)
}

type couchError struct {
	Status  int
	Message string
}

func (e *couchError) Error() string { return e.Message }
func isNotFound(err error) bool {
	var e *couchError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// deletedRevision distinguishes a deleted document from an unused ID.
// CouchDB's _all_docs includes tombstones when queried with explicit keys.
func (c *couch) deletedRevision(ctx context.Context, db, id string) (string, error) {
	var result struct {
		Rows []struct {
			Value struct {
				Rev     string `json:"rev"`
				Deleted bool   `json:"deleted"`
			} `json:"value"`
			Error string `json:"error"`
		} `json:"rows"`
	}
	if err := c.request(ctx, "POST", "/"+db+"/_all_docs", map[string]any{"keys": []string{id}}, &result); err != nil {
		return "", err
	}
	if len(result.Rows) != 1 {
		return "", fmt.Errorf("CouchDB returned no row for %s/%s", db, id)
	}
	row := result.Rows[0]
	if row.Error == "not_found" {
		return "", nil
	}
	if row.Error != "" {
		return "", fmt.Errorf("CouchDB lookup %s/%s: %s", db, id, row.Error)
	}
	if !row.Value.Deleted {
		return "", fmt.Errorf("%s/%s changed while loading; retry", db, id)
	}
	return row.Value.Rev, nil
}

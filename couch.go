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
	"strings"
	"time"
)

type couch struct {
	base   *url.URL
	client *http.Client
}
type couchRows struct {
	Rows []struct {
		ID  string         `json:"id"`
		Doc map[string]any `json:"doc"`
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
func (c *couch) get(ctx context.Context, db, id string) (map[string]any, error) {
	var d map[string]any
	err := c.request(ctx, "GET", "/"+db+"/"+escaped(id), nil, &d)
	return d, err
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

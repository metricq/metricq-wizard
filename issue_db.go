package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// issueDB is the wizard's SQLite database: a file in WIZARD_DATA_DIR, or
// memory when no directory is configured. It holds the wizard's own runtime
// state: the open issues (only first_seen would be lost) and the discovery
// answers of the clients with the last discovery round, which a health scan
// or discovery regenerates, and the changes waiting for review, which survive
// a restart this way. See docs/architecture/data-model.md#wizard-database.
type issueDB struct {
	db   *sql.DB
	path string
}

const issueDBFile = "wizard.db"

func openIssueDB(dir string) (*issueDB, error) {
	dsn, path := "file::memory:", ""
	if dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
		path = filepath.Join(dir, issueDBFile)
		dsn = "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// one connection: an in-memory database exists per connection, and the
	// wizard is the only writer
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS issues (id TEXT PRIMARY KEY, doc TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS discovered (token TEXT PRIMARY KEY, doc TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS discovery_round (id INTEGER PRIMARY KEY CHECK (id = 1), time TEXT NOT NULL, answered TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS pending_changes (id TEXT PRIMARY KEY, created TEXT NOT NULL, plan TEXT NOT NULL)`)
	if err != nil {
		_ = db.Close()
		if path != "" {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return nil, err
	}
	return &issueDB{db: db, path: path}, nil
}

func (d *issueDB) Close() error { return d.db.Close() }

func decodeIssue(id, raw string) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	doc := map[string]any{}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("issue %s: %w", id, err)
	}
	doc["id"] = id
	return doc, nil
}

// all returns every open issue, each with its id in "id".
func (d *issueDB) all(ctx context.Context) ([]map[string]any, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT id, doc FROM issues`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		doc, err := decodeIssue(id, raw)
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

// get returns an issue or nil if it is not open.
func (d *issueDB) get(ctx context.Context, id string) (map[string]any, error) {
	var raw string
	err := d.db.QueryRowContext(ctx, `SELECT doc FROM issues WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeIssue(id, raw)
}

// put creates or replaces an issue; the "id" field is not stored.
func (d *issueDB) put(ctx context.Context, id string, doc map[string]any) error {
	stored := make(map[string]any, len(doc))
	for k, v := range doc {
		if k != "id" {
			stored[k] = v
		}
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = d.db.ExecContext(ctx, `INSERT INTO issues (id, doc) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET doc = excluded.doc`, id, string(raw))
	return err
}

// putDiscovered stores the discovery answer of a client, replacing the
// previous one.
func (d *issueDB) putDiscovered(ctx context.Context, token string, doc map[string]any) error {
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	_, err = d.db.ExecContext(ctx, `INSERT INTO discovered (token, doc) VALUES (?, ?) ON CONFLICT(token) DO UPDATE SET doc = excluded.doc`, token, string(raw))
	return err
}

// discoveredClients returns the last discovery answer of every client that
// ever answered, by token.
func (d *issueDB) discoveredClients(ctx context.Context) (map[string]map[string]any, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT token, doc FROM discovered`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]any{}
	for rows.Next() {
		var token, raw string
		if err := rows.Scan(&token, &raw); err != nil {
			return nil, err
		}
		doc := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			return nil, fmt.Errorf("discovery of %s: %w", token, err)
		}
		out[token] = doc
	}
	return out, rows.Err()
}

// discoveredClient returns the last discovery answer of a client, or nil.
func (d *issueDB) discoveredClient(ctx context.Context, token string) (map[string]any, error) {
	var raw string
	err := d.db.QueryRowContext(ctx, `SELECT doc FROM discovered WHERE token = ?`, token).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	doc := map[string]any{}
	return doc, json.Unmarshal([]byte(raw), &doc)
}

// removeDiscovered forgets the discovery answer of a (deleted) client.
func (d *issueDB) removeDiscovered(ctx context.Context, token string) error {
	_, err := d.db.ExecContext(ctx, `DELETE FROM discovered WHERE token = ?`, token)
	return err
}

// saveRound stores the last discovery round.
func (d *issueDB) saveRound(ctx context.Context, round discoveryRound) error {
	answered, err := json.Marshal(round.Answered)
	if err != nil {
		return err
	}
	_, err = d.db.ExecContext(ctx, `INSERT INTO discovery_round (id, time, answered) VALUES (1, ?, ?) ON CONFLICT(id) DO UPDATE SET time = excluded.time, answered = excluded.answered`, round.Time, string(answered))
	return err
}

// lastRound returns the last discovery round, or nil before the first.
func (d *issueDB) lastRound(ctx context.Context) (*discoveryRound, error) {
	var round discoveryRound
	var answered string
	err := d.db.QueryRowContext(ctx, `SELECT time, answered FROM discovery_round WHERE id = 1`).Scan(&round.Time, &answered)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &round, json.Unmarshal([]byte(answered), &round.Answered)
}

// addPending stores a planned change waiting for review and drops the ones
// planned before expired.
func (d *issueDB) addPending(ctx context.Context, id string, created time.Time, plan []byte, expired time.Time) error {
	if _, err := d.db.ExecContext(ctx, `DELETE FROM pending_changes WHERE created < ?`, expired.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	_, err := d.db.ExecContext(ctx, `INSERT INTO pending_changes (id, created, plan) VALUES (?, ?, ?)`, id, created.UTC().Format(time.RFC3339Nano), string(plan))
	return err
}

// takePending removes a pending change and returns it, nil if it is not
// pending (any more). Removing and reading in one statement makes sure a
// change is applied at most once.
func (d *issueDB) takePending(ctx context.Context, id string) (plan []byte, created time.Time, err error) {
	var raw, when string
	err = d.db.QueryRowContext(ctx, `DELETE FROM pending_changes WHERE id = ? RETURNING created, plan`, id).Scan(&when, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	created, err = time.Parse(time.RFC3339Nano, when)
	return []byte(raw), created, err
}

// remove deletes an issue and reports whether it was open.
func (d *issueDB) remove(ctx context.Context, id string) (bool, error) {
	res, err := d.db.ExecContext(ctx, `DELETE FROM issues WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

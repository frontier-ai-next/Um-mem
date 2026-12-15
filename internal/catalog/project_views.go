package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// These are presentation settings and content-free receipts. All prose,
// including summaries and open questions, lives in canonical records.
const projectViewSchema = `CREATE TABLE IF NOT EXISTS project_views (
 workspace_id TEXT, profile_id TEXT, project_id TEXT, revision INTEGER, payload TEXT NOT NULL,
 created_at TEXT NOT NULL, PRIMARY KEY(workspace_id,profile_id,project_id,revision))`

const viewEventSchema = `CREATE TABLE IF NOT EXISTS project_view_events (
 workspace_id TEXT, profile_id TEXT, project_id TEXT, event_id TEXT, payload TEXT NOT NULL,
 PRIMARY KEY(workspace_id,profile_id,project_id,event_id))`

type ViewRef struct {
	RecordID   string `json:"record_id"`
	RevisionID string `json:"revision_id,omitempty"`
}

type Forecast struct {
	Benefit float64 `json:"benefit"`
	Harm    float64 `json:"harm"`
}

type ProjectView struct {
	Focus         []ViewRef `json:"focus,omitempty"`
	OnRequest     []ViewRef `json:"on_request,omitempty"`
	SearchPercent int       `json:"search_percent"`
	Questions     []ViewRef `json:"questions,omitempty"`
	Forecast      *Forecast `json:"forecast,omitempty"`
	Disabled      bool      `json:"disabled,omitempty"`
}

type ViewVersion struct {
	Revision  int         `json:"revision"`
	View      ProjectView `json:"view"`
	CreatedAt string      `json:"created_at,omitempty"`
}

type ViewEvent struct {
	EventID     string    `json:"event_id"`
	Kind        string    `json:"kind"`
	Revision    int       `json:"revision"`
	DecisionID  string    `json:"decision_id,omitempty"`
	ContextHash string    `json:"context_hash,omitempty"`
	SessionHash string    `json:"session_hash,omitempty"`
	QueryHash   string    `json:"query_hash,omitempty"`
	Focus       []ViewRef `json:"focus,omitempty"`
	OnRequest   []ViewRef `json:"on_request,omitempty"`
	Search      []ViewRef `json:"search,omitempty"`
	Rendered    []ViewRef `json:"rendered,omitempty"`
	RelatedID   string    `json:"related_id,omitempty"`
	Tokens      int       `json:"estimated_tokens,omitempty"`
	Budget      int       `json:"max_tokens,omitempty"`
	CreatedAt   string    `json:"created_at,omitempty"`
}

func (s *Store) ProjectView(ctx context.Context, project string, revision int) (ViewVersion, error) {
	var v ViewVersion
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT revision,payload,created_at FROM project_views
 WHERE workspace_id=? AND profile_id=? AND project_id=? AND (?=0 OR revision=?) ORDER BY revision DESC LIMIT 1`,
		s.workspaceID, s.profileID, project, revision, revision).Scan(&v.Revision, &data, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) && revision == 0 {
		v.View.Disabled = true
		return v, nil
	}
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal([]byte(data), &v.View)
}

func (s *Store) SaveProjectView(ctx context.Context, project string, expected int, view ProjectView) (ViewVersion, error) {
	data, err := json.Marshal(view)
	if err != nil {
		return ViewVersion{}, err
	}
	v := ViewVersion{Revision: expected + 1, View: view, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	err = immediate(ctx, s.db, func(c *sql.Conn) error {
		var current int
		var prev, created string
		err := c.QueryRowContext(ctx, `SELECT revision,payload,created_at FROM project_views WHERE workspace_id=? AND profile_id=? AND project_id=? ORDER BY revision DESC LIMIT 1`, s.workspaceID, s.profileID, project).Scan(&current, &prev, &created)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if current == expected+1 && prev == string(data) {
			v.CreatedAt = created
			return nil
		}
		if expected != current {
			return errors.New("project view revision conflict, inspect again")
		}
		_, err = c.ExecContext(ctx, `INSERT INTO project_views VALUES(?,?,?,?,?,?)`, s.workspaceID, s.profileID, project, v.Revision, string(data), v.CreatedAt)
		return err
	})
	return v, err
}

func (s *Store) RecordViewEvent(ctx context.Context, project string, event ViewEvent) error {
	event.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return immediate(ctx, s.db, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO project_view_events VALUES(?,?,?,?,?)`, s.workspaceID, s.profileID, project, event.EventID, string(data))
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `DELETE FROM project_view_events WHERE rowid IN (SELECT rowid FROM project_view_events
 WHERE workspace_id=? AND profile_id=? AND project_id=? ORDER BY rowid DESC LIMIT -1 OFFSET 64)`, s.workspaceID, s.profileID, project)
		return err
	})
}

func (s *Store) ViewEvents(ctx context.Context, project string) ([]ViewEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT payload FROM project_view_events WHERE workspace_id=? AND profile_id=? AND project_id=? ORDER BY rowid DESC LIMIT 64`, s.workspaceID, s.profileID, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var events []ViewEvent
	for rows.Next() {
		var data string
		var event ViewEvent
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

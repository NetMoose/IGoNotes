package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"IGoNotes/internal/model"
)

const workspaceSchema = `
 CREATE TABLE workspace_snapshots (
  base_root TEXT PRIMARY KEY NOT NULL,
  snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json) AND json_type(snapshot_json) = 'object')
 );
 CREATE TABLE workspace_preferences (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  warning_enabled INTEGER NOT NULL CHECK(warning_enabled IN (0,1)),
  warning_threshold INTEGER NOT NULL CHECK(warning_threshold BETWEEN 1 AND 1000000)
 );`

type WorkspaceRepository struct{ db *sql.DB }

func NewWorkspaceRepository(db *sql.DB) *WorkspaceRepository { return &WorkspaceRepository{db} }
func (r *WorkspaceRepository) Read(ctx context.Context, root string) (model.Workspace, error) {
	var raw string
	err := r.db.QueryRowContext(ctx, "SELECT snapshot_json FROM workspace_snapshots WHERE base_root = ?", root).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return model.EmptyWorkspace(), nil
	}
	if err != nil {
		return model.Workspace{}, err
	}
	var snapshot model.Workspace
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&snapshot)
	return snapshot, err
}
func (r *WorkspaceRepository) Write(ctx context.Context, root string, snapshot model.Workspace) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO workspace_snapshots(base_root,snapshot_json) VALUES (?,?) ON CONFLICT(base_root) DO UPDATE SET snapshot_json=excluded.snapshot_json`, root, string(raw))
	return err
}
func (r *WorkspaceRepository) Delete(ctx context.Context, root string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM workspace_snapshots WHERE base_root = ?", root)
	return err
}
func (r *WorkspaceRepository) Preferences(ctx context.Context) (model.WorkspacePreferences, error) {
	var p model.WorkspacePreferences
	err := r.db.QueryRowContext(ctx, "SELECT warning_enabled,warning_threshold FROM workspace_preferences WHERE id = 1").Scan(&p.WarningEnabled, &p.WarningThreshold)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DefaultWorkspacePreferences(), nil
	}
	return p, err
}
func (r *WorkspaceRepository) SavePreferences(ctx context.Context, p model.WorkspacePreferences) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO workspace_preferences(id,warning_enabled,warning_threshold) VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET warning_enabled=excluded.warning_enabled,warning_threshold=excluded.warning_threshold`, p.WarningEnabled, p.WarningThreshold)
	return err
}

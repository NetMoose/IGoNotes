package repository

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"IGoNotes/internal/model"
)

func TestWorkspaceMigrationPreservesExistingSubsystems(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "db")
	db := openRawDB(t, dbPath)
	if _, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:6] {
		if _, err := db.Exec(m.sql); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO schema_migrations(version)VALUES(?)", m.version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO git_status(repository_path,base_name,state,updated_at_unix_ms)VALUES('/base','base','ready',1);
 INSERT INTO clipper_connections(id,label,secret_digest,created_at)VALUES('clip','clip','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','now');
 INSERT INTO clip_imports(import_id,request_digest,base_name,base_path,root_identity,destination_revision,note_path,note_content_hash,journal_json,state,created_at,updated_at)
 VALUES('import','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','base','/base','identity','revision','one.md','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','{}','prepared','now','now');
 INSERT INTO search_roots(root_key,path)VALUES('root','/base');
 INSERT INTO search_documents(root_key,path,body,revision,seen)VALUES('root','one.md','preserved searchable text','rev',1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"git_status", "clipper_connections", "clip_imports", "search_documents"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 1 {
			t.Fatal(table, n, err)
		}
	}
	var matches int
	if err := db.QueryRow(`SELECT count(*) FROM search_words WHERE search_words MATCH 'preserved'`).Scan(&matches); err != nil || matches != 1 {
		t.Fatal("search index lost", matches, err)
	}
	r := NewWorkspaceRepository(db)
	got, err := r.Read(t.Context(), "/base")
	if err != nil || got.Version != 1 || len(got.Tabs) != 0 {
		t.Fatal(got, err)
	}
	prefs, err := r.Preferences(t.Context())
	if err != nil || prefs != model.DefaultWorkspacePreferences() {
		t.Fatal(prefs, err)
	}
	snapshot := model.EmptyWorkspace()
	snapshot.Search.Query = "first"
	if err := r.Write(t.Context(), "/base", snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.Search.Query = "second"
	if err := r.Write(t.Context(), "/base", snapshot); err != nil {
		t.Fatal(err)
	}
	got, err = r.Read(t.Context(), "/base")
	if err != nil || got.Search.Query != "second" {
		t.Fatal("last write", got, err)
	}
	raw, _ := json.Marshal(got)
	for _, field := range []string{"body", "content", "undo", "html", "cursor", "scope"} {
		if strings.Contains(string(raw), `"`+field+`"`) {
			t.Fatal("private payload field persisted", field)
		}
	}
	if err := r.SavePreferences(t.Context(), model.WorkspacePreferences{WarningThreshold: 50}); err != nil {
		t.Fatal(err)
	}
	if err := r.Delete(t.Context(), "/base"); err != nil {
		t.Fatal(err)
	}
	got, err = r.Read(t.Context(), "/base")
	if err != nil || got.Search.Query != "" {
		t.Fatal("delete", got, err)
	}
	prefs, err = r.Preferences(t.Context())
	if err != nil || prefs.WarningThreshold != 50 || prefs.WarningEnabled {
		t.Fatal("preferences lost on forget", prefs, err)
	}
}

package repository

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSearchRepositoryAtomicContentAndIndices(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := NewSearchRepository(db)
	ctx := context.Background()
	if _, err := r.EnsureRoot(ctx, "a", "/a"); err != nil {
		t.Fatal(err)
	}
	pass, err := r.BeginPass(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := r.Put(ctx, "a", "one.md", "Настройка GET /api/notes", "v1", pass)
	if err != nil || !changed {
		t.Fatalf("put: %v %v", changed, err)
	}
	if err := r.FinishPass(ctx, "a", pass); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []struct{ word, tri string }{{`"настройка"`, ""}, {"", `"/api/notes"`}} {
		rows, err := r.Candidates(ctx, "a", filter.word, filter.tri, "", 10)
		if err != nil || len(rows) != 1 || rows[0].Body != "Настройка GET /api/notes" {
			t.Fatalf("candidates: %+v %v", rows, err)
		}
	}
	before, _ := r.Root(ctx, "a")
	changed, err = r.Put(ctx, "a", "one.md", "Настройка GET /api/notes", "v1", pass)
	after, _ := r.Root(ctx, "a")
	if err != nil || changed || before.Revision != after.Revision {
		t.Fatalf("unchanged put: %v %v %+v %+v", changed, err, before, after)
	}
	if _, err = r.Put(ctx, "a", "one.md", "replacement", "v2", pass); err != nil {
		t.Fatal(err)
	}
	rows, err := r.Candidates(ctx, "a", `"настройка"`, "", "", 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("stale word index: %+v %v", rows, err)
	}
	rows, err = r.Candidates(ctx, "a", "", `"/api/notes"`, "", 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("stale trigram index: %+v %v", rows, err)
	}
	// Rebuilding the tree must not erase the independent content cache.
	if err := NewNoteRepository(db).ReplaceAll(nil); err != nil {
		t.Fatal(err)
	}
	rows, err = r.Candidates(ctx, "a", "", "", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Revision != "v2" {
		t.Fatalf("independent cache: %+v %v", rows, err)
	}
}

func TestSearchRepositoryPassScopePagingAndRecovery(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := NewSearchRepository(db)
	ctx := t.Context()
	for _, key := range []string{"a", "b"} {
		if _, err := r.EnsureRoot(ctx, key, "/"+key); err != nil {
			t.Fatal(err)
		}
	}
	pass, _ := r.BeginPass(ctx, "a")
	for _, path := range []string{"a.md", "b.md", "c.md"} {
		if _, err := r.Put(ctx, "a", path, "match", path, pass); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Put(ctx, "b", "a.md", "private other base", "b", 0); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishPass(ctx, "a", pass); err != nil {
		t.Fatal(err)
	}
	rows, err := r.Candidates(ctx, "a", "", "", "a.md", 1)
	if err != nil || len(rows) != 1 || rows[0].Path != "b.md" {
		t.Fatalf("page/scope: %+v %v", rows, err)
	}
	pass, _ = r.BeginPass(ctx, "a")
	state, _ := r.Root(ctx, "a")
	if state.Complete || !state.Initialized {
		t.Fatalf("partial state: %+v", state)
	}
	if _, err := r.Put(ctx, "a", "b.md", "match", "b.md", pass); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishPass(ctx, "a", pass); err != nil {
		t.Fatal(err)
	}
	rows, err = r.Candidates(ctx, "a", "", "", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Path != "b.md" {
		t.Fatalf("deleted paths: %+v %v", rows, err)
	}
	if err := r.Delete(ctx, "a", "b.md"); err != nil {
		t.Fatal(err)
	}
	rows, err = r.Candidates(ctx, "a", "", "", "", 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("delete %+v %v", rows, err)
	}
}

func TestSearchRepositoryRollbackAndPrune(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := NewSearchRepository(db)
	ctx := t.Context()
	for _, key := range []string{"a", "b"} {
		r.EnsureRoot(ctx, key, "/"+key)
		if _, err := r.Put(ctx, key, "one.md", "original marker", "v1", 0); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := r.Root(ctx, "a")
	if _, err := db.Exec(`CREATE TRIGGER fail_body AFTER UPDATE OF body ON search_documents BEGIN SELECT RAISE(FAIL,'index write failed'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Put(ctx, "a", "one.md", "new body", "v2", 0); err == nil {
		t.Fatal("write fault ignored")
	}
	after, _ := r.Root(ctx, "a")
	rows, err := r.Candidates(ctx, "a", `"marker"`, "", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Revision != "v1" || after.Revision != before.Revision {
		t.Fatalf("rollback: %+v %+v %+v %v", before, after, rows, err)
	}
	if err := r.RemoveRoots(ctx, []string{"/b"}); err != nil {
		t.Fatal(err)
	}
	rows, err = r.Candidates(ctx, "a", "", "", "", 10)
	if err != nil || len(rows) != 0 {
		t.Fatal("forgotten cache retained", err)
	}
	rows, err = r.Candidates(ctx, "b", `"marker"`, "", "", 10)
	if err != nil || len(rows) != 1 {
		t.Fatal("other cache damaged", err)
	}
}

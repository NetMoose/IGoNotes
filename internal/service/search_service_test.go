package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"IGoNotes/internal/model"
	"IGoNotes/internal/repository"
)

func searchFixture(t *testing.T) (*SearchService, *NoteService, string) {
	t.Helper()
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "one.md"), []byte("Настройка GET /api/notes"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	notes := NewNoteService(repository.NewNoteRepository(db), base, NewBaseOperationCoordinator())
	t.Cleanup(func() { notes.Close() })
	if err := notes.SyncFS(); err != nil {
		t.Fatal(err)
	}
	s := NewSearchService(notes, repository.NewSearchRepository(db), repository.NewClipImportRepository(db))
	t.Cleanup(func() { s.Close() })
	searchReady(t, s)
	return s, notes, base
}

func TestSearchServiceDirectoryRenameDelete(t *testing.T) {
	s, n, base := searchFixture(t)
	os.Mkdir(filepath.Join(base, "folder"), 0700)
	os.WriteFile(filepath.Join(base, "folder", "nested.md"), []byte("nestedmarker"), 0600)
	s.Refresh()
	st := searchReady(t, s)
	if err := n.RenameNode("folder", "moved"); err != nil {
		t.Fatal(err)
	}
	searchReady(t, s)
	p, err := s.Search(t.Context(), "nestedmarker", st.Scope, "", 50)
	if err != nil || len(p.Items) != 1 || p.Items[0].ID != "moved/nested.md" {
		t.Fatalf("directory rename: %+v %v", p, err)
	}
	if err := n.DeleteNode("moved"); err != nil {
		t.Fatal(err)
	}
	searchReady(t, s)
	p, err = s.Search(t.Context(), "nestedmarker", st.Scope, "", 50)
	if err != nil || len(p.Items) != 0 {
		t.Fatalf("directory delete: %+v %v", p, err)
	}
}

func TestSearchServiceSaveWinsOverStaleBackgroundRead(t *testing.T) {
	s, n, _ := searchFixture(t)
	read, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.afterRead = func(id string) {
		if id == "one.md" {
			once.Do(func() { close(read); <-resume })
		}
	}
	s.Refresh()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("reader never reached publication boundary")
	}
	if _, err := n.SaveNote(model.SaveNoteRequest{ID: "one.md", Content: "freshmarker"}); err != nil {
		close(resume)
		t.Fatal(err)
	}
	close(resume)
	st := searchReady(t, s)
	p, err := s.Search(t.Context(), "freshmarker", st.Scope, "", 50)
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("stale read won: %+v %v", p, err)
	}
}

func TestSearchServiceClipperReceiptUpdatesActiveSearch(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
	defer s.Close()
	st := searchReady(t, s)
	m := f.manifest(t, "active")
	m.Markdown = "clipsearchmarker"
	result, _, err := f.service.Import(t.Context(), m)
	if err != nil || result.Result == nil {
		t.Fatalf("import %+v %v", result, err)
	}
	p, err := s.Search(t.Context(), "clipsearchmarker", st.Scope, "", 50)
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("confirmed clip not indexed: %+v %v", p, err)
	}
}

func TestSearchServiceLocalGitPublicationDoesNotWaitForPush(t *testing.T) {
	s, n, base := searchFixture(t)
	st := searchReady(t, s)
	err := n.mutateActiveFilesystem(base, func(string) error { return os.WriteFile(filepath.Join(base, "one.md"), []byte("incomingmarker"), 0600) }, func() ([]string, error) { return []string{"one.md"}, nil })
	if err != nil {
		t.Fatal(err)
	}
	searchReady(t, s)
	// This boundary is before the caller's remote push, which may fail later.
	p, err := s.Search(t.Context(), "incomingmarker", st.Scope, "", 50)
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("local Git update: %+v %v", p, err)
	}
}

func TestSearchServiceCacheFailurePreservesSavedFile(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
	defer s.Close()
	st := searchReady(t, s)
	if _, err := f.db.Exec(`CREATE TRIGGER fail_search BEFORE INSERT ON search_documents BEGIN SELECT RAISE(FAIL,'search fault'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.notes.SaveNote(model.SaveNoteRequest{ID: "active.md", Content: "saveddespiteindexfailure"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(f.active, "active.md"))
	if err != nil || string(data) != "saveddespiteindexfailure" {
		t.Fatal("saved bytes lost", err)
	}
	if s.Status().State != "error" {
		t.Fatal("search failure hidden")
	}
	if _, err := s.Search(t.Context(), "active", st.Scope, "", 50); err == nil {
		t.Fatal("stale index served")
	}
	if _, err := f.db.Exec(`DROP TRIGGER fail_search`); err != nil {
		t.Fatal(err)
	}
	f.notes.SyncFS()
	searchReady(t, s)
	p, err := s.Search(t.Context(), "saveddespiteindexfailure", st.Scope, "", 50)
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("retry: %+v %v", p, err)
	}
}

func TestSearchServiceFiltersCandidatesBeforePageLimit(t *testing.T) {
	s, _, base := searchFixture(t)
	if err := os.Remove(filepath.Join(base, "one.md")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if err := os.WriteFile(filepath.Join(base, fmt.Sprintf("a-%02d.md", i)), []byte("чайка"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(base, "z-target.md"), []byte("настройка"), 0600)
	s.Refresh()
	st := searchReady(t, s)
	p, err := s.Search(t.Context(), "настройка", st.Scope, "", 1)
	if err != nil || len(p.Items) != 1 || p.Items[0].ID != "z-target.md" || p.HasMore {
		t.Fatalf("post-filter paging: %+v %v", p, err)
	}
}

func TestSearchServiceOverlappingDirectoryJobsRetainBothChanges(t *testing.T) {
	s, n, base := searchFixture(t)
	for _, dir := range []string{"alpha", "beta"} {
		os.Mkdir(filepath.Join(base, dir), 0700)
		os.WriteFile(filepath.Join(base, dir, "one.md"), []byte(dir+"marker"), 0600)
	}
	s.Refresh()
	st := searchReady(t, s)
	read, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.afterRead = func(id string) {
		if id == "movedalpha/one.md" {
			once.Do(func() { close(read); <-resume })
		}
	}
	if err := n.RenameNode("alpha", "movedalpha"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("first directory job did not read")
	}
	if err := n.RenameNode("beta", "movedbeta"); err != nil {
		close(resume)
		t.Fatal(err)
	}
	close(resume)
	searchReady(t, s)
	for _, dir := range []string{"alpha", "beta"} {
		p, err := s.Search(t.Context(), dir+"marker", st.Scope, "", 50)
		if err != nil || len(p.Items) != 1 || p.Items[0].ID != "moved"+dir+"/one.md" {
			t.Fatalf("lost %s change: %+v %v", dir, p, err)
		}
	}
}

func TestSearchServiceUnfinishedClipNotExposedByHashPass(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
	defer s.Close()
	st := searchReady(t, s)
	f.service.store = &hookedClipImportStore{ClipImportStore: f.store, transition: func(state repository.ClipImportState) error {
		if state == repository.ClipImportSucceeded {
			return errors.New("lost receipt")
		}
		return nil
	}}
	m := f.manifest(t, "active")
	m.Markdown = "unconfirmedmarker"
	status, _, err := f.service.Import(t.Context(), m)
	if err != nil || status.State != model.ClipperImportRecoveryRequired {
		t.Fatalf("seed: %+v %v", status, err)
	}
	s.Refresh()
	searchReady(t, s)
	p, err := s.Search(t.Context(), "unconfirmedmarker", st.Scope, "", 50)
	if err != nil || len(p.Items) != 0 {
		t.Fatalf("unfinished publication leaked: %+v %v", p, err)
	}
	if _, err := f.service.Abandon(t.Context(), m.ImportID); err != nil {
		t.Fatal(err)
	}
	searchReady(t, s)
	p, err = s.Search(t.Context(), "unconfirmedmarker", st.Scope, "", 50)
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("abandoned savedfile not recovered: %+v %v", p, err)
	}
}
func searchReady(t *testing.T, s *SearchService) SearchStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	return s.Status()
}
func TestSearchServiceHashRefreshTargetedSaveAndScope(t *testing.T) {
	s, n, base := searchFixture(t)
	st := searchReady(t, s)
	page, err := s.Search(t.Context(), `"/API/notes"`, st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "one.md" {
		t.Fatalf("search: %+v %v", page, err)
	}
	oldRevision := page.IndexRevision
	if _, err = n.SaveNote(model.SaveNoteRequest{ID: "one.md", Content: "новая запись"}); err != nil {
		t.Fatal(err)
	}
	page, err = s.Search(t.Context(), `"/api/notes"`, st.Scope, "", 50)
	if err != nil || len(page.Items) != 0 || page.IndexRevision == oldRevision {
		t.Fatalf("saved index: %+v %v", page, err)
	}
	info, _ := os.Stat(filepath.Join(base, "one.md"))
	if err := os.WriteFile(filepath.Join(base, "one.md"), []byte("другая строка"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(base, "one.md"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := n.SyncFS(); err != nil {
		t.Fatal(err)
	}
	searchReady(t, s)
	page, err = s.Search(t.Context(), "другая", st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("hash refresh: %+v %v", page, err)
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "secret.md"), []byte("private"), 0600)
	if err := n.SwitchBase(other); err != nil {
		t.Fatal(err)
	}
	newStatus := searchReady(t, s)
	if st.Scope == newStatus.Scope {
		t.Fatal("scope reused")
	}
	if _, err = s.Search(t.Context(), "private", st.Scope, "", 50); err == nil {
		t.Fatal("old scope accepted")
	}
	page, err = s.Search(t.Context(), "private", newStatus.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("new scope: %+v %v", page, err)
	}
}

func TestSearchServiceLocateLatestLiteralAndPaging(t *testing.T) {
	s, _, base := searchFixture(t)
	st := searchReady(t, s)
	for _, name := range []string{"two.md", "three.md"} {
		os.WriteFile(filepath.Join(base, name), []byte("GET /api/notes"), 0600)
	}
	s.Refresh()
	st = searchReady(t, s)
	p, err := s.Search(t.Context(), "GET", st.Scope, "", 1)
	if err != nil || !p.HasMore || len(p.Items) != 1 {
		t.Fatalf("page: %+v %v", p, err)
	}
	if err := os.WriteFile(filepath.Join(base, "one.md"), []byte("😀\r\nGET /api/notes"), 0600); err != nil {
		t.Fatal(err)
	}
	located, err := s.Locate(t.Context(), `"/api/notes"`, st.Scope, "one.md")
	if err != nil || located.FirstMatch.From != 8 {
		t.Fatalf("locate latest: %+v %v", located, err)
	}
	if _, err = s.Search(t.Context(), "GET", st.Scope, p.NextCursor, 1); err == nil {
		t.Fatal("stale cursor accepted")
	}
	if _, err = s.Locate(t.Context(), "GET", st.Scope, "../outside.md"); err == nil {
		t.Fatal("escape accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.Search(ctx, `"a"`, st.Scope, "", 50); err == nil {
		t.Fatal("canceled search succeeded")
	}
}

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"IGoNotes/internal/model"
	"IGoNotes/internal/repository"
)

func TestSearchLocateExcludesUnfinishedClip(t *testing.T) {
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
	id := m.Filename
	if m.Parent != "" {
		id = m.Parent + "/" + id
	}
	result, err := s.Locate(t.Context(), "unconfirmedmarker", st.Scope, id)
	var failure *SearchError
	if !errors.As(err, &failure) || failure.Code != "search_result_missing" {
		t.Fatalf("unfinished clip returned: %+v %v", result, err)
	}
	page, err := s.Search(t.Context(), "unconfirmedmarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("unfinished clip indexed: %+v %v", page, err)
	}
}

func TestSearchPrefixDeletePreservesConcurrentSave(t *testing.T) {
	s, n, base := searchFixture(t)
	if _, err := n.SaveNote(model.SaveNoteRequest{ID: "folder/a.md", Content: "beforemarker"}); err != nil {
		t.Fatal(err)
	}
	n.baseMu.Lock()
	if err := os.RemoveAll(filepath.Join(base, "folder")); err != nil {
		n.baseMu.Unlock()
		t.Fatal(err)
	}
	s.mu.Lock()
	root, err := n.baseRoot.OpenRoot(".")
	if err != nil {
		s.mu.Unlock()
		n.baseMu.Unlock()
		t.Fatal(err)
	}
	defer root.Close()
	j := &searchJob{root: root, ctx: t.Context(), key: s.key, scope: s.scope, generation: s.generation}
	s.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- s.deletePrefix(j, "folder") }()
	// Stop at the actual RLock after candidate paths have been read.
	deadline := time.Now().Add(5 * time.Second)
	reached := false
	for time.Now().Before(deadline) {
		buf := make([]byte, 1<<20)
		count := runtime.Stack(buf, true)
		for _, stack := range strings.Split(string(buf[:count]), "\n\n") {
			if strings.Contains(stack, "(*SearchService).deletePrefix") && strings.Contains(stack, "sync.(*RWMutex).RLock") {
				reached = true
				break
			}
		}
		if reached {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !reached {
		n.baseMu.Unlock()
		t.Fatal("worker never reached deletion boundary")
	}
	if err := os.MkdirAll(filepath.Join(base, "folder"), 0700); err != nil {
		n.baseMu.Unlock()
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "folder/a.md"), []byte("freshmarker"), 0600); err != nil {
		n.baseMu.Unlock()
		t.Fatal(err)
	}
	s.savedLocked("folder/a.md", "freshmarker")
	n.baseMu.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	st := searchReady(t, s)
	result, err := s.Search(t.Context(), "freshmarker", st.Scope, "", 50)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("fresh save removed by stale prefix-delete: %+v %v", result, err)
	}
}

func TestSearchMovedActiveRootReactivates(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
	defer s.Close()
	searchReady(t, s)
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(f.active, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := f.settings.UpdateBase("active", model.BaseUpdateRequest{Name: "active", Path: moved}); err != nil {
		t.Fatal(err)
	}
	st := searchReady(t, s)
	result, err := s.Search(t.Context(), "active", st.Scope, "", 50)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("same-root path change lost search: %+v %v", result, err)
	}
}

func TestSearchSwitchCancelsBlockedPassWithoutBlockingEditor(t *testing.T) {
	s, n, _ := searchFixture(t)
	old := searchReady(t, s)
	started, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.afterRead = func(id string) {
		if id == "one.md" {
			once.Do(func() { close(started); <-resume })
		}
	}
	s.Refresh()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not start")
	}
	defer func() {
		select {
		case <-resume:
		default:
			close(resume)
		}
	}()
	if _, err := s.Search(t.Context(), "Настройка", old.Scope, "", 50); err == nil {
		t.Fatal("partial index exposed")
	}
	if _, err := n.GetNote("one.md"); err != nil {
		t.Fatal("editor blocked", err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "new.md"), []byte("newbasemarker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := n.SwitchBase(other); err != nil {
		t.Fatal(err)
	}
	close(resume)
	current := searchReady(t, s)
	if current.Scope == old.Scope {
		t.Fatal("activation scope reused")
	}
	page, err := s.Search(t.Context(), "newbasemarker", current.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("new base: %+v %v", page, err)
	}
	if _, err := s.Search(t.Context(), "Настройка", old.Scope, "", 50); err == nil {
		t.Fatal("canceled epoch accepted")
	}
}

func TestSearchVisibilityAndMissingFileDuringRead(t *testing.T) {
	s, n, base := searchFixture(t)
	for _, id := range []string{".hidden.md", ".hidden/deep.md", "assets/asset.md", "visible.md"} {
		name := filepath.Join(base, filepath.FromSlash(id))
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("visibilitymarker"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("visibilitymarker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "linked.md")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	s.Refresh()
	st := searchReady(t, s)
	page, err := s.Search(t.Context(), "visibilitymarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 2 || page.Items[0].ID != ".hidden.md" || page.Items[1].ID != "visible.md" {
		t.Fatalf("visibility: %+v %v", page, err)
	}
	started, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.afterRead = func(id string) {
		if id == "visible.md" {
			once.Do(func() { close(started); <-resume })
		}
	}
	s.Refresh()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("read not reached")
	}
	defer func() {
		select {
		case <-resume:
		default:
			close(resume)
		}
	}()
	if err := n.DeleteNode("visible.md"); err != nil {
		t.Fatal(err)
	}
	close(resume)
	searchReady(t, s)
	page, err = s.Search(t.Context(), "visibilitymarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != ".hidden.md" {
		t.Fatalf("deleted read published: %+v %v", page, err)
	}
}

func TestSearchForgetAliasKeepsSharedCacheAndFiles(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
	defer s.Close()
	st := searchReady(t, s)
	if _, err := f.settings.AddBase(model.BaseMutationRequest{Mode: "connect", Name: "alias", Path: f.active}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.settings.ForgetBase("alias"); err != nil {
		t.Fatal(err)
	}
	page, err := s.Search(t.Context(), "active", st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("alias pruning removed active content: %+v %v", page, err)
	}
	if _, err := os.Stat(filepath.Join(f.active, "active.md")); err != nil {
		t.Fatal("forget removed source", err)
	}
	if _, err := f.settings.UpdateBase("active", model.BaseUpdateRequest{Name: "renamed", Path: f.active}); err != nil {
		t.Fatal(err)
	}
	if current := s.Status(); current.Scope != st.Scope || current.State != "ready" {
		t.Fatalf("display name changed physical scope: %+v", current)
	}
}

func TestSearchRestartReconcilesCanceledPass(t *testing.T) {
	s, n, base := searchFixture(t)
	started, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.afterRead = func(id string) {
		if id == "one.md" {
			once.Do(func() { close(started); <-resume })
		}
	}
	s.Refresh()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("pass not reached")
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	<-s.ctx.Done()
	close(resume)
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "one.md"), []byte("restartmarker"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened := NewSearchService(n, s.repo, s.imports)
	defer reopened.Close()
	st := searchReady(t, reopened)
	page, err := reopened.Search(t.Context(), "restartmarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("restart: %+v %v", page, err)
	}
}

func TestSearchClipperRecoveryReplayAndCacheFailure(t *testing.T) {
	for _, boundary := range []string{"receipt", "search"} {
		t.Run(boundary, func(t *testing.T) {
			f := newClipImportFixture(t)
			s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
			defer s.Close()
			st := searchReady(t, s)
			if boundary == "receipt" {
				f.service.store = &hookedClipImportStore{ClipImportStore: f.store, transition: func(state repository.ClipImportState) error {
					if state == repository.ClipImportSucceeded {
						return errors.New("lost receipt")
					}
					return nil
				}}
			} else {
				if _, err := f.db.Exec(`CREATE TRIGGER fail_search BEFORE INSERT ON search_documents BEGIN SELECT RAISE(FAIL,'search fault'); END`); err != nil {
					t.Fatal(err)
				}
			}
			m := f.manifest(t, "active")
			m.Markdown = "cliprecoverymarker"
			status, _, err := f.service.Import(t.Context(), m)
			if err != nil {
				t.Fatal(err)
			}
			if boundary == "receipt" {
				if status.State != model.ClipperImportRecoveryRequired {
					t.Fatal(status)
				}
				f.service.store = f.store
				if err := f.service.RecoverLocal(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else {
				if status.State != model.ClipperImportSucceeded || s.Status().State != "error" {
					t.Fatalf("receipt/cache: %+v %+v", status, s.Status())
				}
				if _, err := f.db.Exec(`DROP TRIGGER fail_search`); err != nil {
					t.Fatal(err)
				}
				s.Refresh()
				searchReady(t, s)
			}
			status, replay, err := f.service.Import(t.Context(), m)
			if err != nil || !replay || status.State != model.ClipperImportSucceeded {
				t.Fatalf("replay: %+v %v %v", status, replay, err)
			}
			page, err := s.Search(t.Context(), "cliprecoverymarker", st.Scope, "", 50)
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("recovered index: %+v %v", page, err)
			}
		})
	}
}

func TestSearchClipperInactiveBaseAppearsOnlyAfterSwitch(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
	defer s.Close()
	st := searchReady(t, s)
	m := f.manifest(t, "target")
	m.Markdown = "inactivemarker"
	if status, _, err := f.service.Import(t.Context(), m); err != nil || status.State != model.ClipperImportSucceeded {
		t.Fatalf("import: %+v %v", status, err)
	}
	page, err := s.Search(t.Context(), "inactivemarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("inactive leaked: %+v %v", page, err)
	}
	if _, err := f.settings.SwitchBase("target"); err != nil {
		t.Fatal(err)
	}
	st = searchReady(t, s)
	page, err = s.Search(t.Context(), "inactivemarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("switch: %+v %v", page, err)
	}
}

func TestSearchCancellationWhileWaitingForSQLiteDoesNotPoisonIndex(t *testing.T) {
	for _, locate := range []bool{false, true} {
		t.Run(fmt.Sprint("locate=", locate), func(t *testing.T) {
			f := newClipImportFixture(t)
			s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
			defer s.Close()
			st := searchReady(t, s)
			conn, err := f.db.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				if locate {
					_, err := s.Locate(ctx, "active", st.Scope, "active.md")
					done <- err
				} else {
					_, err := s.Search(ctx, "active", st.Scope, "", 50)
					done <- err
				}
			}()
			select {
			case err = <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
			case <-time.After(300 * time.Millisecond):
				conn.Close()
				<-done
				t.Fatal("request ignored deadline while waiting for SQLite")
			}
			conn.Close()
			if s.Status().State != "ready" {
				t.Fatal("client cancellation invalidated healthy index")
			}
		})
	}
}

func TestSearchAdmissionWaitIsCancelable(t *testing.T) {
	s, _, _ := searchFixture(t)
	st := searchReady(t, s)
	s.admission <- struct{}{}
	s.admission <- struct{}{}
	defer func() { <-s.admission; <-s.admission }()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := s.Search(ctx, "Настройка", st.Scope, "", 50); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestSearchReplacedRootAtSamePathGetsNewIdentity(t *testing.T) {
	s, n, base := searchFixture(t)
	old := searchReady(t, s)
	moved := filepath.Join(t.TempDir(), "old")
	if err := os.Rename(base, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "new.md"), []byte("replacementmarker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := n.SwitchBase(base); err != nil {
		t.Fatal(err)
	}
	st := searchReady(t, s)
	if old.Scope == st.Scope {
		t.Fatal("scope reused after physical replacement")
	}
	page, err := s.Search(t.Context(), "replacementmarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("replacement: %+v %v", page, err)
	}
	page, err = s.Search(t.Context(), "Настройка", st.Scope, "", 50)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("old root leaked: %+v %v", page, err)
	}
}

func TestSearchUnreadableFileFailsClosedAndRetries(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix file modes without root bypass")
	}
	s, _, base := searchFixture(t)
	name := filepath.Join(base, "locked.md")
	if err := os.WriteFile(name, []byte("unreadablemarker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(name, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(name, 0600)
	s.Refresh()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err == nil || s.Status().State != "error" {
		t.Fatalf("unreadable file silently skipped: %v", err)
	}
	if err := os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
	s.Refresh()
	st := searchReady(t, s)
	page, err := s.Search(t.Context(), "unreadablemarker", st.Scope, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("retry: %+v %v", page, err)
	}
}

func TestSearchLocatePublicationPoolCancelKeepsIndexReady(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), f.store)
	defer s.Close()
	st := searchReady(t, s)
	if err := os.WriteFile(filepath.Join(f.active, "active.md"), []byte(strings.Repeat("ordinary words ", 600000)+"finalmarker"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.Locate(ctx, "finalmarker", st.Scope, "active.md"); done <- err }()
	found := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		buf := make([]byte, 1<<20)
		count := runtime.Stack(buf, true)
		for _, stack := range strings.Split(string(buf[:count]), "\n\n") {
			if strings.Contains(stack, "(*SearchService).Locate") && (strings.Contains(stack, "readSearchDocument") || strings.Contains(stack, "search.Query.Find")) {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !found {
		t.Fatal("Locate did not enter file read/matcher")
	}
	conn, err := f.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	baseline := f.db.Stats().WaitCount
	deadline = time.Now().Add(5 * time.Second)
	for f.db.Stats().WaitCount == baseline && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if f.db.Stats().WaitCount == baseline {
		t.Fatal("Locate did not wait for publication DB connection")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Locate did not cancel pool wait")
	}
	conn.Close()
	if got := s.Status().State; got != "ready" {
		t.Fatalf("client cancel poisoned healthy index: %s", got)
	}
}

func TestSearchLocateMissingPoolCancelKeepsIndexReady(t *testing.T) {
	f := newClipImportFixture(t)
	s := NewSearchService(f.notes, repository.NewSearchRepository(f.db), nil)
	defer s.Close()
	st := searchReady(t, s)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.notes.baseMu.Lock()
	done := make(chan error, 1)
	go func() { _, err := s.Locate(ctx, "marker", st.Scope, "missing.md"); done <- err }()
	found := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		buf := make([]byte, 1<<20)
		count := runtime.Stack(buf, true)
		for _, stack := range strings.Split(string(buf[:count]), "\n\n") {
			if strings.Contains(stack, "(*SearchService).Locate") && strings.Contains(stack, "sync.(*RWMutex).RLock") {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !found {
		f.notes.baseMu.Unlock()
		t.Fatal("Locate did not finish snapshot and wait for base")
	}
	s.mu.Lock()
	conn, err := f.db.Conn(t.Context())
	if err != nil {
		s.mu.Unlock()
		f.notes.baseMu.Unlock()
		t.Fatal(err)
	}
	defer conn.Close()
	baseline := f.db.Stats().WaitCount
	f.notes.baseMu.Unlock()
	s.mu.Unlock()
	deadline = time.Now().Add(5 * time.Second)
	for f.db.Stats().WaitCount == baseline && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if f.db.Stats().WaitCount == baseline {
		t.Fatal("Locate did not wait for missing-file cleanup DB connection")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Locate did not cancel pool wait")
	}
	conn.Close()
	if got := s.Status().State; got != "ready" {
		t.Fatalf("client cancel of missing-file cleanup poisoned healthy index: %s", got)
	}
}

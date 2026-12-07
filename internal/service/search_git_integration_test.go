package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	gitcmd "IGoNotes/internal/git"
	"IGoNotes/internal/model"
	"IGoNotes/internal/repository"
)

// This uses actual native fetch/merge/indexing and a native rejected push. The
// runner only parks immediately before push so we can inspect search while the
// Git operation is still in flight, rather than after terminal publication.
func TestSearchGitIncomingChangesPublishedBeforeRejectedPush(t *testing.T) {
	requireClipNativeGit(t)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	root, remote, _ := readyManagerGitPair(t)
	runManagerGit(t, root, "config", "user.name", "Search Git Test")
	runManagerGit(t, root, "config", "user.email", "search@example.invalid")
	for _, name := range []string{"edit.md", "delete.md", "rename.md"} {
		writeTestNote(t, root, name, "oldmarker\n")
	}
	runManagerGit(t, root, "add", "--all")
	runManagerGit(t, root, "commit", "-m", "search seed")
	runManagerGit(t, root, "push", "origin", "main")
	head := runManagerGit(t, root, "rev-parse", "HEAD")
	runManagerGit(t, root, "update-ref", "refs/igonotes/remotes/main", head)
	peer := filepath.Join(t.TempDir(), "peer")
	runManagerGit(t, root, "clone", remote, peer)
	writeTestNote(t, peer, "create.md", "incomingmarker\n")
	writeTestNote(t, peer, "edit.md", "incomingmarker\n")
	runManagerGit(t, peer, "rm", "delete.md")
	runManagerGit(t, peer, "mv", "rename.md", "renamed.md")
	runManagerGit(t, peer, "add", "--all")
	runManagerGit(t, peer, "commit", "-m", "incoming create edit delete rename")
	runManagerGit(t, peer, "push", "origin", "main")
	incomingHead := runManagerGit(t, peer, "rev-parse", "HEAD")
	// A distinct local commit makes the final push transfer a ref update, ensuring
	// the server hook actually rejects it rather than reporting 'up to date'.
	writeTestNote(t, root, "local.txt", "local change\n")
	runManagerGit(t, root, "add", "local.txt")
	runManagerGit(t, root, "commit", "-m", "local work")
	if err := os.WriteFile(filepath.Join(remote, "hooks", "pre-receive"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	delegate := gitcmd.NewCommandRunner()
	runner := managerRunnerFunc(func(ctx context.Context, command gitcmd.Command) (gitcmd.Result, error) {
		if slices.Contains(command.Args, "push") {
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-release:
			case <-ctx.Done():
				return gitcmd.Result{}, ctx.Err()
			}
		}
		return delegate.Run(ctx, command)
	})
	client := gitcmd.NewClient(runner)
	base := configuredManagerBase("work", root)
	base.URL = remote
	f := newGitManagerFixture(t, []gitcmd.ConfiguredBase{base}, "work", runner, client, client)
	seedManagerTrust(t, f, base, head)
	if err := f.notes.SyncFS(); err != nil {
		t.Fatal(err)
	}
	search := NewSearchService(f.notes, repository.NewSearchRepository(f.db), repository.NewClipImportRepository(f.db))
	defer search.Close()
	st := searchReady(t, search)
	assertSearchGitIDs(t, search, st.Scope, "oldmarker", []string{"delete.md", "edit.md", "rename.md"})
	if _, _, err := f.manager.QueueSync(t.Context(), gitcmd.SyncRequest{Snapshot: base}); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		status, _, statusErr := f.statuses.Get(t.Context(), root)
		op, _, opErr := f.operations.LatestByPath(t.Context(), root)
		t.Fatalf("sync did not reach native push: status=%+v err=%v operation=%+v err=%v", status, statusErr, op, opErr)
	}
	op, found, err := f.operations.ActiveByPath(t.Context(), root)
	if err != nil || !found || op.Stage != gitcmd.StagePushing {
		t.Fatalf("push checkpoint: %+v %v %v", op, found, err)
	}
	for _, path := range []string{"create.md", "delete.md", "edit.md", "rename.md", "renamed.md"} {
		if !slices.Contains(op.ChangedPaths, path) {
			t.Fatalf("pre-push checkpoint lost %s: %+v", path, op)
		}
	}
	searchReady(t, search)
	assertSearchGitIDs(t, search, st.Scope, "incomingmarker", []string{"create.md", "edit.md"})
	assertSearchGitIDs(t, search, st.Scope, "oldmarker", []string{"renamed.md"})
	// No refresh or synthetic NoteService callback is invoked by this test.
	unblock()
	awaitGitLifecycle(t, "native rejected push terminal status", func() bool {
		status, found, err := f.statuses.Get(t.Context(), root)
		return err == nil && found && status.State == model.GitStateError
	})
	terminal, found, err := f.operations.LatestByPath(t.Context(), root)
	if err != nil || !found || terminal.State != gitcmd.OperationFailed || terminal.Error == nil {
		t.Fatalf("rejected push operation: %+v %v %v", terminal, found, err)
	}
	if got := runManagerGit(t, root, "--git-dir="+remote, "rev-parse", "main"); got != incomingHead {
		t.Fatalf("rejected push changed remote: got %s want %s", got, incomingHead)
	}
	assertSearchGitIDs(t, search, st.Scope, "incomingmarker", []string{"create.md", "edit.md"})
	assertSearchGitIDs(t, search, st.Scope, "oldmarker", []string{"renamed.md"})
}

func assertSearchGitIDs(t *testing.T, s *SearchService, scope, query string, want []string) {
	t.Helper()
	page, err := s.Search(t.Context(), query, scope, "", 50)
	if err != nil {
		t.Fatalf("search %q: %v (status %+v)", query, err, s.Status())
	}
	got := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		got = append(got, item.ID)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("search %q IDs=%v want %v", query, got, want)
	}
}

func TestSearchGitConflictCompleteAndAbort(t *testing.T) {
	for _, action := range []string{"complete", "abort", "recover-abort"} {
		t.Run(action, func(t *testing.T) {
			requireClipNativeGit(t)
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
			root, remote, head := readyManagerGitPair(t)
			runManagerGit(t, root, "config", "user.name", "Search Git Test")
			runManagerGit(t, root, "config", "user.email", "search@example.invalid")
			peer := filepath.Join(t.TempDir(), "peer")
			runManagerGit(t, root, "clone", remote, peer)
			writeTestNote(t, peer, "note.md", "remotemarker\n")
			writeTestNote(t, peer, "incoming.md", "onlyremotemarker\n")
			runManagerGit(t, peer, "add", "--all")
			runManagerGit(t, peer, "commit", "-m", "remote conflict")
			runManagerGit(t, peer, "push", "origin", "main")
			writeTestNote(t, root, "note.md", "localmarker\n")
			runManagerGit(t, root, "commit", "-am", "local conflict")
			base := configuredManagerBase("work", root)
			base.URL = remote
			runner := gitcmd.NewCommandRunner()
			client := gitcmd.NewClient(runner)
			f := newGitManagerFixture(t, []gitcmd.ConfiguredBase{base}, "work", runner, client, client)
			seedManagerTrust(t, f, base, head)
			if err := f.notes.SyncFS(); err != nil {
				t.Fatal(err)
			}
			search := NewSearchService(f.notes, repository.NewSearchRepository(f.db), repository.NewClipImportRepository(f.db))
			defer search.Close()
			st := searchReady(t, search)
			assertSearchGitIDs(t, search, st.Scope, "localmarker", []string{"note.md"})
			if _, _, err := f.manager.QueueSync(t.Context(), gitcmd.SyncRequest{Snapshot: base}); err != nil {
				t.Fatal(err)
			}
			if err := f.manager.Start(); err != nil {
				t.Fatal(err)
			}
			awaitGitLifecycle(t, "native content conflict", func() bool {
				status, found, err := f.statuses.Get(t.Context(), root)
				return err == nil && found && status.State == model.GitStateConflict
			})
			if _, err := search.Search(t.Context(), "localmarker", st.Scope, "", 50); err == nil {
				t.Fatal("search served an unresolved merge")
			}
			if action == "recover-abort" {
				// Recreate both lifecycle owners from durable conflict state;
				// cached pre-conflict text must stay unavailable after restart.
				if err := f.manager.Close(); err != nil {
					t.Fatal(err)
				}
				if err := search.Close(); err != nil {
					t.Fatal(err)
				}
				f.manager = NewGitManager(gitcmd.NewService(runner, client), f.statuses, f.operations, f.manager.prober, f.snapshots.get, f.notes, f.coordinator)
				t.Cleanup(func() { f.manager.Close() })
				if err := f.manager.RecoverLocal(t.Context(), []gitcmd.ConfiguredBase{base}); err != nil {
					t.Fatal(err)
				}
				search = NewSearchService(f.notes, repository.NewSearchRepository(f.db), repository.NewClipImportRepository(f.db))
				defer search.Close()
				st = search.Status()
				if _, err := search.Search(t.Context(), "localmarker", st.Scope, "", 50); err == nil {
					t.Fatal("recovered conflict served cached search")
				}
				if err := f.manager.Start(); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			var admitted gitcmd.Operation
			var err error
			if action != "complete" {
				admitted, _, err = f.manager.QueueConflictAbort(ctx, base.Name)
			} else {
				conflicts, listErr := f.manager.ListConflicts(ctx, base.Name)
				if listErr != nil || len(conflicts.Conflicts) != 1 {
					t.Fatalf("conflicts %+v %v", conflicts, listErr)
				}
				conflict := conflicts.Conflicts[0]
				content := "resolvedmarker\n"
				_, err = f.manager.ResolveConflict(ctx, model.GitConflictResolveRequest{Base: base.Name, OperationID: conflicts.OperationID, ConflictID: conflict.ID, Path: conflict.Path, Action: model.GitConflictManual, ResultPath: conflict.Path, Content: &content})
				if err != nil {
					t.Fatal(err)
				}
				// Resolution writes a file while MERGE_HEAD still exists; it must not make
				// the search corpus visible before conflict completion commits the result.
				if _, err := search.Search(t.Context(), "resolvedmarker", st.Scope, "", 50); err == nil {
					t.Fatal("resolved but uncompleted merge became searchable")
				}
				admitted, _, err = f.manager.QueueConflictComplete(ctx, base.Name)
			}
			if err != nil {
				t.Fatal(err)
			}
			awaitGitLifecycle(t, "native conflict operation terminal", func() bool {
				op, found, err := f.operations.LatestByPath(t.Context(), root)
				return err == nil && found && op.ID == admitted.ID && (op.State == gitcmd.OperationSucceeded || op.State == gitcmd.OperationFailed)
			})
			op, _, err := f.operations.LatestByPath(ctx, root)
			if err != nil || op.State != gitcmd.OperationSucceeded {
				t.Fatalf("conflict operation %+v %v", op, err)
			}
			searchReady(t, search)
			if action != "complete" {
				assertSearchGitIDs(t, search, st.Scope, "localmarker", []string{"note.md"})
				assertSearchGitIDs(t, search, st.Scope, "onlyremotemarker", []string{})
			} else {
				assertSearchGitIDs(t, search, st.Scope, "resolvedmarker", []string{"note.md"})
				assertSearchGitIDs(t, search, st.Scope, "onlyremotemarker", []string{"incoming.md"})
				assertSearchGitIDs(t, search, st.Scope, "localmarker", []string{})
			}
		})
	}
}

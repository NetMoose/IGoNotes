package service

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"IGoNotes/internal/model"
	"IGoNotes/internal/repository"
)

func TestWorkspaceRoundTripValidationAndBaseLifecycle(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := t.TempDir()
	notes := NewNoteService(repository.NewNoteRepository(db), base, NewBaseOperationCoordinator())
	defer notes.Close()
	store := repository.NewWorkspaceRepository(db)
	s := NewWorkspaceService(notes, store)
	first, err := s.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Workspace.Tabs) != 0 || first.Workspace.Version != 1 || first.BaseToken == "" {
		t.Fatalf("defaults: %+v", first)
	}
	snapshot := model.EmptyWorkspace()
	snapshot.Tabs = []model.WorkspaceTab{{ID: "n", Type: "note", Path: "one.md", Position: &model.WorkspacePosition{Mode: "edit", Anchor: 2}}}
	snapshot.ActiveTabID = "n"
	snapshot.LastOrdinaryNoteTabID = "n"
	if err := s.Put(t.Context(), first.BaseToken, snapshot); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(t.Context())
	if err != nil || got.Workspace.ActiveTabID != "n" {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	for _, bad := range []string{"../outside.md", "/absolute.md", "folder/../one.md", "assets/images/x.png"} {
		snapshot.Tabs[0].Path = bad
		if err := s.Put(t.Context(), first.BaseToken, snapshot); !errors.Is(err, ErrInvalidWorkspace) {
			t.Fatalf("accepted %q: %v", bad, err)
		}
	}
	snapshot.Tabs[0].Path = "one.md"
	snapshot.Tabs = append(snapshot.Tabs, snapshot.Tabs[0])
	if err := s.Put(t.Context(), first.BaseToken, snapshot); !errors.Is(err, ErrInvalidWorkspace) {
		t.Fatal("duplicate accepted", err)
	}
	got, _ = s.Get(t.Context())
	if len(got.Workspace.Tabs) != 1 {
		t.Fatal("invalid write changed snapshot")
	}
	other := t.TempDir()
	if err := notes.SwitchBase(other); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(t.Context(), first.BaseToken, model.EmptyWorkspace()); !errors.Is(err, ErrWorkspaceBaseChanged) {
		t.Fatal("stale token accepted", err)
	}
	next, _ := s.Get(t.Context())
	if len(next.Workspace.Tabs) != 0 {
		t.Fatal("bases mixed")
	}
	if err := notes.SwitchBase(base); err != nil {
		t.Fatal(err)
	}
	restored, _ := s.Get(t.Context())
	if len(restored.Workspace.Tabs) != 1 || restored.BaseToken == first.BaseToken {
		t.Fatal("return lost snapshot or reused token")
	}
	prefs, err := s.Preferences(t.Context())
	if err != nil || !prefs.WarningEnabled || prefs.WarningThreshold != 20 {
		t.Fatal(prefs, err)
	}
	if err := s.SavePreferences(t.Context(), model.WorkspacePreferences{WarningThreshold: 0}); !errors.Is(err, ErrInvalidWorkspace) {
		t.Fatal("zero threshold accepted")
	}
}

func TestWorkspaceSettingsRenamePathAndForget(t *testing.T) {
	for _, failSave := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "config failure"}[failSave], func(t *testing.T) {
			settings, config, _, _, other := newConflictSettingsService(t)
			db, err := repository.InitDB(filepath.Join(t.TempDir(), "db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			r := repository.NewWorkspaceRepository(db)
			settings.SetWorkspaceStore(r)
			snapshot := model.EmptyWorkspace()
			snapshot.Search.Query = "retained"
			if err := r.Write(t.Context(), other, snapshot); err != nil {
				t.Fatal(err)
			}
			if _, err := settings.UpdateBase("other", model.BaseUpdateRequest{Name: "renamed", Path: other}); err != nil {
				t.Fatal(err)
			}
			got, _ := r.Read(t.Context(), other)
			if got.Search.Query != "retained" {
				t.Fatal("rename lost state")
			}
			replacement := t.TempDir()
			if _, err := settings.UpdateBase("renamed", model.BaseUpdateRequest{Name: "renamed", Path: replacement}); err != nil {
				t.Fatal(err)
			}
			got, _ = r.Read(t.Context(), replacement)
			if len(got.Tabs) != 0 || got.Search.Query != "" {
				t.Fatal("path mixed snapshots")
			}
			if _, err := settings.UpdateBase("renamed", model.BaseUpdateRequest{Name: "renamed", Path: other}); err != nil {
				t.Fatal(err)
			}
			if failSave {
				config.saveErr = errors.New("save failure")
			}
			_, err = settings.ForgetBase("renamed")
			if (err != nil) != failSave {
				t.Fatal(err)
			}
			got, _ = r.Read(t.Context(), other)
			if failSave && got.Search.Query != "retained" {
				t.Fatal("failed forget lost snapshot")
			}
			if !failSave && got.Search.Query != "" {
				t.Fatal("forgotten snapshot retained")
			}
		})
	}
}

func TestWorkspaceValidation(t *testing.T) {
	good := func() model.Workspace {
		return model.Workspace{Version: 1, Tabs: []model.WorkspaceTab{{ID: "n", Type: "note", Path: "one.md"}, {ID: "s", Type: "search"}}, ActiveTabID: "n", LastOrdinaryNoteTabID: "n"}
	}
	cases := map[string]func(*model.Workspace){
		"version":     func(s *model.Workspace) { s.Version = 2 },
		"active":      func(s *model.Workspace) { s.ActiveTabID = "unknown" },
		"last search": func(s *model.Workspace) { s.LastOrdinaryNoteTabID = "s" },
		"last pinned": func(s *model.Workspace) { s.Tabs[0].Pinned = true },
		"duplicate path": func(s *model.Workspace) {
			s.Tabs = append(s.Tabs, model.WorkspaceTab{ID: "other", Type: "note", Path: "one.md"})
		},
		"duplicate search":  func(s *model.Workspace) { s.Tabs = append(s.Tabs, model.WorkspaceTab{ID: "other", Type: "search"}) },
		"search path":       func(s *model.Workspace) { s.Tabs[1].Path = "one.md" },
		"type":              func(s *model.Workspace) { s.Tabs[0].Type = "content" },
		"pinned group":      func(s *model.Workspace) { s.Tabs[1].Pinned = true },
		"negative position": func(s *model.Workspace) { s.Tabs[0].Position = &model.WorkspacePosition{Mode: "edit", Anchor: -1} },
		"invalid mode":      func(s *model.Workspace) { s.Tabs[0].Position = &model.WorkspacePosition{Mode: "html"} },
		"scroll":            func(s *model.Workspace) { s.Search.Scroll = -1 },
		"negative page":     func(s *model.Workspace) { s.Search.Page = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := good()
			mutate(&s)
			if !errors.Is(ValidateWorkspace(s), ErrInvalidWorkspace) {
				t.Fatal("accepted invalid snapshot")
			}
		})
	}
}

func TestWorkspaceCanonicalAliasesShareSnapshot(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(base, alias); err != nil {
		t.Skip(err)
	}
	notes := NewNoteService(repository.NewNoteRepository(db), alias, NewBaseOperationCoordinator())
	defer notes.Close()
	r := repository.NewWorkspaceRepository(db)
	s := NewWorkspaceService(notes, r)
	snapshot := model.EmptyWorkspace()
	snapshot.Search.Query = "shared"
	first, err := s.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(t.Context(), first.BaseToken, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := notes.SwitchBase(base); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(t.Context())
	if err != nil || got.Workspace.Search.Query != "shared" {
		t.Fatal("alias isolated", got, err)
	}
	settings := &SettingsService{workspaceStore: r}
	forgotten, _, err := settings.prepareForgottenWorkspaceLocked(model.Base{Path: alias}, model.Config{Bases: []model.Base{{Path: base}}})
	if err != nil || forgotten != "" {
		t.Fatal("alias removal deleted shared snapshot", forgotten, err)
	}
	retained, err := r.Read(t.Context(), base)
	if err != nil || retained.Search.Query != "shared" {
		t.Fatal(retained, err)
	}
}

func TestWorkspaceAcceptsNativeNoteNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("these filenames are native to POSIX")
	}
	for _, name := range []string{"Plan: 2026.md", "A: lecture.md", `Back\slash.md`, `C:\escape.md`, `C:escape.md`, `C:/escape.md`, `\\server\share\note.md`, "folder/Plan: 2026.md"} {
		clean, err := cleanRelativeNotePath(name, false)
		if err != nil || clean != name {
			t.Fatalf("fixture is not a canonical native note ID: %q %v", clean, err)
		}
		snapshot := model.EmptyWorkspace()
		snapshot.Tabs = []model.WorkspaceTab{{ID: "n", Type: "note", Path: name}}
		snapshot.ActiveTabID = "n"
		if err := ValidateWorkspace(snapshot); err != nil {
			t.Fatalf("native note %q cannot persist: %v", name, err)
		}
	}
}

func TestWorkspaceRejectsWindowsDriveAndUNCPaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows native path rules")
	}
	for _, name := range []string{`C:\escape.md`, `C:/escape.md`, `C:escape.md`, `\\server\share\note.md`, `A: lecture.md`, `folder\note.md`} {
		snapshot := model.EmptyWorkspace()
		snapshot.Tabs = []model.WorkspaceTab{{ID: "n", Type: "note", Path: name}}
		snapshot.ActiveTabID = "n"
		if err := ValidateWorkspace(snapshot); !errors.Is(err, ErrInvalidWorkspace) {
			t.Fatalf("noncanonical or nonlocal Windows path accepted: %q %v", name, err)
		}
	}
}

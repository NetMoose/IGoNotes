package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path"
	"strings"
	"unicode/utf8"

	"IGoNotes/internal/model"
)

const MaxWorkspaceBytes = 1 << 20

var ErrInvalidWorkspace = errors.New("invalid workspace snapshot")
var ErrWorkspaceBaseChanged = errors.New("workspace base changed")

type WorkspaceStore interface {
	Read(context.Context, string) (model.Workspace, error)
	Write(context.Context, string, model.Workspace) error
	Delete(context.Context, string) error
	Preferences(context.Context) (model.WorkspacePreferences, error)
	SavePreferences(context.Context, model.WorkspacePreferences) error
}
type WorkspaceService struct {
	notes *NoteService
	store WorkspaceStore
}

func NewWorkspaceService(notes *NoteService, store WorkspaceStore) *WorkspaceService {
	return &WorkspaceService{notes, store}
}
func (s *WorkspaceService) Get(ctx context.Context) (model.WorkspaceResponse, error) {
	s.notes.baseMu.RLock()
	defer s.notes.baseMu.RUnlock()
	if s.notes.baseErr != nil {
		return model.WorkspaceResponse{}, s.notes.baseErr
	}
	if s.notes.baseRoot == nil {
		return model.WorkspaceResponse{}, ErrSetupRequired
	}
	snapshot, err := s.store.Read(ctx, s.notes.conflictBasePath)
	if err == nil {
		if ValidateWorkspace(snapshot) != nil {
			err = errors.New("invalid stored workspace metadata")
		}
	}
	return model.WorkspaceResponse{BaseToken: s.notes.workspaceToken, Workspace: snapshot}, err
}
func (s *WorkspaceService) Put(ctx context.Context, token string, snapshot model.Workspace) error {
	if err := ValidateWorkspace(snapshot); err != nil {
		return err
	}
	s.notes.baseMu.RLock()
	defer s.notes.baseMu.RUnlock()
	if token == "" || token != s.notes.workspaceToken {
		return ErrWorkspaceBaseChanged
	}
	if s.notes.baseErr != nil {
		return s.notes.baseErr
	}
	if s.notes.baseRoot == nil {
		return ErrSetupRequired
	}
	return s.store.Write(ctx, s.notes.conflictBasePath, snapshot)
}
func (s *WorkspaceService) Preferences(ctx context.Context) (model.WorkspacePreferences, error) {
	return s.store.Preferences(ctx)
}
func (s *WorkspaceService) SavePreferences(ctx context.Context, p model.WorkspacePreferences) error {
	if p.WarningThreshold < 1 || p.WarningThreshold > 1000000 {
		return ErrInvalidWorkspace
	}
	return s.store.SavePreferences(ctx, p)
}
func ValidateWorkspace(s model.Workspace) error {
	if s.Version != 1 || s.Tabs == nil || len(s.Tabs) > 1000 || !validWorkspaceString(s.Search.Query, 4096) || s.Search.Page < 0 || s.Search.Page > 1000000 || !validWorkspaceScroll(s.Search.Scroll) {
		return ErrInvalidWorkspace
	}
	ids := map[string]model.WorkspaceTab{}
	paths := map[string]bool{}
	search := false
	ordinary := false
	for _, tab := range s.Tabs {
		if tab.ID == "" || !validWorkspaceString(tab.ID, 128) {
			return ErrInvalidWorkspace
		}
		if _, ok := ids[tab.ID]; ok {
			return ErrInvalidWorkspace
		}
		ids[tab.ID] = tab
		if tab.Pinned && ordinary {
			return ErrInvalidWorkspace
		}
		if !tab.Pinned {
			ordinary = true
		}
		switch tab.Type {
		case "note":
			if !validWorkspacePath(tab.Path) || paths[tab.Path] {
				return ErrInvalidWorkspace
			}
			paths[tab.Path] = true
			if p := tab.Position; p != nil {
				if p.Anchor < 0 || p.Anchor > math.MaxInt32 || p.Head < 0 || p.Head > math.MaxInt32 || !validWorkspaceScroll(p.SourceScroll) || !validWorkspaceScroll(p.PreviewScroll) || (p.Mode != "edit" && p.Mode != "preview") {
					return ErrInvalidWorkspace
				}
			}
		case "search":
			if search || tab.Path != "" || tab.Position != nil {
				return ErrInvalidWorkspace
			}
			search = true
		default:
			return ErrInvalidWorkspace
		}
	}
	if len(ids) > 0 {
		if _, ok := ids[s.ActiveTabID]; !ok {
			return ErrInvalidWorkspace
		}
	} else if s.ActiveTabID != "" {
		return ErrInvalidWorkspace
	}
	if s.LastOrdinaryNoteTabID != "" {
		tab, ok := ids[s.LastOrdinaryNoteTabID]
		if !ok || tab.Type != "note" || tab.Pinned {
			return ErrInvalidWorkspace
		}
	}
	raw, err := json.Marshal(s)
	if err != nil || len(raw) > MaxWorkspaceBytes {
		return ErrInvalidWorkspace
	}
	return nil
}
func validWorkspaceString(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
func validWorkspaceScroll(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1e9
}
func validWorkspacePath(p string) bool {
	if p == "" || !validWorkspaceString(p, 4096) || strings.HasPrefix(p, "/") || path.Clean(p) != p || !strings.EqualFold(path.Ext(p), ".md") {
		return false
	}
	// Use the same native path policy as note reads/writes. A colon or
	// backslash can be an ordinary filename character on Unix.
	canonical, err := cleanRelativeNotePath(p, false)
	if err != nil || canonical != p {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." || part == "." || part == "" {
			return false
		}
	}
	return true
}

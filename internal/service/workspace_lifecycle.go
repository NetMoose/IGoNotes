package service

import (
	"context"
	"path/filepath"

	"IGoNotes/internal/model"
)

// SetWorkspaceStore installs persistence during application construction.
func (s *SettingsService) SetWorkspaceStore(store WorkspaceStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspaceStore = store
}

// Forget only deletes UI metadata when the final configured alias is removed.
// Read first so a config-store failure can restore the prior snapshot.
func (s *SettingsService) prepareForgottenWorkspaceLocked(base model.Base, next model.Config) (string, model.Workspace, error) {
	if s.workspaceStore == nil {
		return "", model.Workspace{}, nil
	}
	root := workspaceConfiguredRoot(base.Path)
	for _, other := range next.Bases {
		if workspaceConfiguredRoot(other.Path) == root {
			return "", model.Workspace{}, nil
		}
	}
	previous, err := s.workspaceStore.Read(context.Background(), root)
	if err != nil {
		return "", model.Workspace{}, err
	}
	if err := s.workspaceStore.Delete(context.Background(), root); err != nil {
		return "", model.Workspace{}, err
	}
	return root, previous, nil
}
func workspaceConfiguredRoot(root string) string {
	if canonical, err := canonicalExistingDirectory(root); err == nil {
		return canonical
	}
	// Config paths were canonicalized on save; a missing directory must still be forgettable.
	return filepath.Clean(root)
}

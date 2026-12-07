package service

import (
	"errors"
	"os"
)

// MutateActiveFilesystem runs a controlled active-worktree mutation. The caller
// must hold BaseOperationCoordinator; callbacks and repositories must not call
// upward into service layers. Fetch and push remain outside this transaction.
func (s *NoteService) MutateActiveFilesystem(expectedPath string, mutate func(canonicalPath string) error) error {
	return s.mutateActiveFilesystem(expectedPath, mutate, nil)
}
func (s *NoteService) mutateActiveFilesystem(expectedPath string, mutate func(string) error, changedPaths func() ([]string, error)) error {
	if mutate == nil {
		return os.ErrInvalid
	}

	s.baseMu.Lock()
	defer s.baseMu.Unlock()
	if s.baseErr != nil {
		return s.baseErr
	}
	if s.basePath == "" {
		return os.ErrNotExist
	}

	matches, canonicalPath, err := s.baseIdentityLocked(expectedPath)
	if err != nil {
		return err
	}
	if !matches {
		return ErrRuntimePathChanged
	}

	// Deliberately bypass the ordinary conflict gate so resolution can repair the
	// worktree; reindex even after callback failure before readers resume.
	if s.search != nil {
		s.search.pauseLocked()
	}
	mutationErr := mutate(canonicalPath)
	indexErr := s.replaceIndexLocked()
	if indexErr != nil && s.baseErr == nil {
		indexErr = s.failClosedLocked(indexErr, nil)
	}
	if s.search != nil {
		var paths []string
		var pathsErr error
		if changedPaths != nil {
			paths, pathsErr = changedPaths()
		}
		s.search.gitFinishedLocked(paths, changedPaths == nil || pathsErr != nil || mutationErr != nil || indexErr != nil)
	}
	return errors.Join(mutationErr, indexErr)
}

package service

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"IGoNotes/internal/model"
)

var (
	// ErrAlreadyExists возвращается, если файл или папка с таким именем уже существует
	ErrAlreadyExists   = errors.New("file or directory already exists")
	ErrInvalidNotePath = errors.New("invalid note path")
)

type noteRepository interface {
	UpsertNode(id, title, path string, parentID *string, nodeType string) error
	GetAllNodes() ([]model.NoteNode, error)
	BeginReplaceAll([]model.NoteNode) (commit func() error, rollback func() error, operationErr error, rollbackErr error)
	DeleteNode(id string) error
}

type noteScanner func(*os.Root) ([]model.NoteNode, error)

type LockedFile struct {
	*os.File
	once   sync.Once
	unlock func()
}

func (f *LockedFile) Close() error {
	var err error
	f.once.Do(func() {
		err = f.File.Close()
		f.unlock()
	})
	return err
}

type NoteService struct {
	workspaceToken   string
	repo             noteRepository
	coordinator      *BaseOperationCoordinator
	basePath         string
	conflictBasePath string
	conflictBaseInfo fs.FileInfo
	baseRoot         *os.Root
	baseErr          error
	closeErr         error
	// Lock ordering is coordinator -> SettingsService.mu -> baseMu -> repository/SQLite.
	// Ordinary mutations only read the coordinator's lock-free conflict snapshot under baseMu.
	baseMu           sync.RWMutex
	initialSyncDone  chan struct{}
	initialSyncErr   error
	once             sync.Once
	scan             noteScanner
	openRoot         func(string) (*os.Root, error)
	beforeReadLock   func()
	beforeCreateLock func()
	beforeRename     func()
	search           *SearchService
}

// NewNoteService создает новый экземпляр NoteService
func NewNoteService(repo noteRepository, basePath string, coordinator *BaseOperationCoordinator) *NoteService {
	if coordinator == nil {
		panic("service.NewNoteService: nil BaseOperationCoordinator")
	}
	service := &NoteService{
		workspaceToken:  rand.Text(),
		repo:            repo,
		coordinator:     coordinator,
		basePath:        basePath,
		initialSyncDone: make(chan struct{}),
		scan:            scanNotes,
		openRoot:        openBaseRoot,
	}
	if basePath != "" {
		service.baseRoot, service.baseErr = openBaseRoot(basePath)
		if service.baseErr == nil {
			service.conflictBasePath, service.conflictBaseInfo, service.baseErr = canonicalPinnedRootIdentity(service.baseRoot, basePath)
			if service.baseErr != nil {
				service.closeErr = errors.Join(service.closeErr, service.baseRoot.Close())
				service.baseRoot = nil
			}
		}
	}
	return service
}

func (s *NoteService) GetBasePath() string {
	s.baseMu.RLock()
	defer s.baseMu.RUnlock()
	return s.basePath
}

// SyncFS сканирует файловую систему и обновляет SQLite
func (s *NoteService) SyncFS() error {
	s.baseMu.Lock()
	defer s.baseMu.Unlock()

	err := s.replaceIndexLocked()
	if s.search != nil && err == nil {
		s.search.refreshLocked()
	}
	if err != nil {
		s.once.Do(func() {
			s.initialSyncErr = err
			close(s.initialSyncDone)
		})
	}
	return err
}

func (s *NoteService) Close() error {
	s.baseMu.Lock()
	defer s.baseMu.Unlock()
	s.once.Do(func() { close(s.initialSyncDone) })

	if s.baseRoot == nil {
		err := s.closeErr
		s.closeErr = nil
		s.baseErr = os.ErrClosed
		return err
	}
	err := errors.Join(s.closeErr, s.baseRoot.Close())
	s.baseRoot = nil
	s.baseErr = os.ErrClosed
	s.closeErr = nil
	return err
}

func (s *NoteService) SwitchBase(target string) error {
	s.coordinator.Lock()
	defer s.coordinator.Unlock()
	s.baseMu.Lock()
	defer s.baseMu.Unlock()
	if errors.Is(s.baseErr, os.ErrClosed) || errors.Is(s.baseErr, ErrRollbackFailed) {
		return s.baseErr
	}

	candidate, operationErr, rollbackErr := s.prepareBaseSwitchLocked(target)
	if operationErr != nil {
		if rollbackErr != nil {
			return s.baseErr
		}
		return operationErr
	}
	if err := candidate.commit(); err != nil {
		rollbackErr := candidate.rollback()
		s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
		return s.failClosedLocked(
			fmt.Errorf("commit note index: %w", err),
			commitOutcomeError(rollbackErr),
		)
	}
	s.publishBaseSwitchLocked(candidate)
	return nil
}

func (s *NoteService) baseMatches(expectedPath string) (bool, error) {
	s.baseMu.RLock()
	defer s.baseMu.RUnlock()
	if s.baseErr != nil {
		return false, s.baseErr
	}
	matches, _, err := s.baseIdentityLocked(expectedPath)
	return matches, err
}

func (s *NoteService) persistConfig(expectedPath string, store ConfigStore, next *model.Config) (bool, error) {
	s.baseMu.Lock()
	defer s.baseMu.Unlock()
	if s.baseErr != nil {
		return false, s.baseErr
	}
	if store == nil || next == nil {
		return false, os.ErrInvalid
	}

	matches, canonicalExpected, err := s.baseIdentityLocked(expectedPath)
	if err != nil {
		return false, err
	}
	if !matches {
		return false, nil
	}
	if err := pinConfigCurrentBasePath(next, canonicalExpected); err != nil {
		return false, err
	}
	config := cloneConfig(*next)
	if err := store.Save(&config); err != nil {
		return true, err
	}
	pathChanged := s.conflictBasePath != canonicalExpected
	s.basePath = canonicalExpected
	s.conflictBasePath = canonicalExpected
	if pathChanged && s.search != nil {
		s.search.activateLocked()
	}
	return true, nil
}

func (s *NoteService) baseIdentityLocked(expectedPath string) (bool, string, error) {
	if expectedPath == "" {
		return s.baseRoot == nil, "", nil
	}
	canonicalExpected, err := canonicalExistingDirectory(expectedPath)
	if err != nil {
		return false, "", err
	}
	expectedRoot, err := openBaseRoot(canonicalExpected)
	if err != nil {
		return false, "", err
	}
	expectedInfo, expectedErr := expectedRoot.Stat(".")
	var pinnedInfo fs.FileInfo
	var pinnedErr error
	if s.baseRoot != nil {
		pinnedInfo, pinnedErr = s.baseRoot.Stat(".")
	}
	closeErr := expectedRoot.Close()
	if err := errors.Join(expectedErr, pinnedErr, closeErr); err != nil {
		return false, "", err
	}
	return s.baseRoot != nil && os.SameFile(expectedInfo, pinnedInfo), canonicalExpected, nil
}

func (s *NoteService) switchBaseTransaction(target string, store ConfigStore, next, previous *model.Config) (error, error) {
	s.baseMu.Lock()
	defer s.baseMu.Unlock()
	if errors.Is(s.baseErr, os.ErrClosed) || errors.Is(s.baseErr, ErrRollbackFailed) {
		return s.baseErr, nil
	}
	if store == nil || next == nil || previous == nil {
		return os.ErrInvalid, nil
	}

	candidate, operationErr, rollbackErr := s.prepareBaseSwitchLocked(target)
	if operationErr != nil {
		if rollbackErr != nil {
			return operationErr, rollbackErr
		}
		return fmt.Errorf("switch runtime base: %w", operationErr), nil
	}
	previousConfig := cloneConfig(*previous)
	if err := pinConfigCurrentBasePath(&previousConfig, s.conflictBasePath); err != nil {
		operationErr := fmt.Errorf("pin previous settings path: %w", err)
		if rollbackErr := candidate.rollback(); rollbackErr != nil {
			s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
			s.failClosedLocked(operationErr, fmt.Errorf("rollback note index: %w", rollbackErr))
			return operationErr, rollbackErr
		}
		s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
		return operationErr, nil
	}
	if err := pinConfigCurrentBasePath(next, candidate.conflictBasePath); err != nil {
		operationErr := fmt.Errorf("pin target settings path: %w", err)
		if rollbackErr := candidate.rollback(); rollbackErr != nil {
			s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
			s.failClosedLocked(operationErr, fmt.Errorf("rollback note index: %w", rollbackErr))
			return operationErr, rollbackErr
		}
		s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
		return operationErr, nil
	}
	config := cloneConfig(*next)
	if err := store.Save(&config); err != nil {
		operationErr := fmt.Errorf("save settings: %w", err)
		if rollbackErr := candidate.rollback(); rollbackErr != nil {
			s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
			s.failClosedLocked(operationErr, fmt.Errorf("rollback note index: %w", rollbackErr))
			return operationErr, rollbackErr
		}
		s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
		return operationErr, nil
	}
	if err := candidate.commit(); err != nil {
		operationErr := fmt.Errorf("commit note index: %w", err)
		rollbackErr := commitOutcomeError(candidate.rollback())
		s.closeErr = errors.Join(s.closeErr, closeRoot(candidate.root))
		if err := store.Save(&previousConfig); err != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("restore settings: %w", err))
		}
		s.failClosedLocked(operationErr, rollbackErr)
		return operationErr, rollbackErr
	}
	s.publishBaseSwitchLocked(candidate)
	return nil, nil
}

func pinConfigCurrentBasePath(config *model.Config, pinnedPath string) error {
	if config.CurrentBase == "" {
		return nil
	}
	index := baseIndex(config.Bases, config.CurrentBase)
	if index < 0 {
		return ErrBaseNotFound
	}
	config.Bases[index].Path = pinnedPath
	return nil
}

type baseSwitchCandidate struct {
	path             string
	conflictBasePath string
	conflictBaseInfo fs.FileInfo
	root             *os.Root
	commit           func() error
	rollback         func() error
}

func (s *NoteService) prepareBaseSwitchLocked(target string) (*baseSwitchCandidate, error, error) {
	cleanTarget := ""
	var candidate *os.Root
	if target != "" {
		cleanTarget = filepath.Clean(target)
		var err error
		candidate, err = s.openRoot(cleanTarget)
		if err != nil {
			return nil, err, nil
		}
	}
	conflictBasePath := ""
	var conflictBaseInfo fs.FileInfo
	if candidate != nil {
		var err error
		conflictBasePath, conflictBaseInfo, err = canonicalPinnedRootIdentity(candidate, cleanTarget)
		if err != nil {
			return nil, errors.Join(err, closeRoot(candidate)), nil
		}
	}
	nodes, err := s.scan(candidate)
	if err != nil {
		return nil, errors.Join(err, closeRoot(candidate)), nil
	}
	commit, rollback, operationErr, rollbackErr := s.repo.BeginReplaceAll(nodes)
	if operationErr != nil {
		operationErr = errors.Join(operationErr, closeRoot(candidate))
		if rollbackErr != nil {
			s.failClosedLocked(operationErr, fmt.Errorf("rollback note index preparation: %w", rollbackErr))
		}
		return nil, operationErr, rollbackErr
	}
	return &baseSwitchCandidate{
		path:             cleanTarget,
		conflictBasePath: conflictBasePath,
		conflictBaseInfo: conflictBaseInfo,
		root:             candidate,
		commit:           commit,
		rollback:         rollback,
	}, nil, nil
}

func (s *NoteService) publishBaseSwitchLocked(candidate *baseSwitchCandidate) {
	s.workspaceToken = rand.Text()
	oldRoot := s.baseRoot
	s.basePath = candidate.path
	s.conflictBasePath = candidate.conflictBasePath
	s.conflictBaseInfo = candidate.conflictBaseInfo
	s.baseRoot = candidate.root
	s.baseErr = nil
	// Publication has succeeded, so an old descriptor close error is deferred to Close.
	if oldRoot != nil {
		s.closeErr = errors.Join(s.closeErr, oldRoot.Close())
	}
	s.publishCompleteIndexLocked()
	if s.search != nil {
		s.search.activateLocked()
	}
}

func (s *NoteService) publishCompleteIndexLocked() {
	s.initialSyncErr = nil
	s.once.Do(func() { close(s.initialSyncDone) })
}

func (s *NoteService) failClosedLocked(operationErr, rollbackErr error) error {
	s.baseErr = errors.Join(ErrRollbackFailed, operationErr, rollbackErr)
	s.once.Do(func() { close(s.initialSyncDone) })
	return s.baseErr
}

func commitOutcomeError(rollbackErr error) error {
	unknown := errors.New("note index commit outcome is unknown")
	if rollbackErr == nil {
		return unknown
	}
	return errors.Join(unknown, fmt.Errorf("rollback after commit failure: %w", rollbackErr))
}

func closeRoot(root *os.Root) error {
	if root == nil {
		return nil
	}
	return root.Close()
}

func canonicalPinnedRootIdentity(root *os.Root, basePath string) (string, fs.FileInfo, error) {
	canonicalPath, err := canonicalExistingDirectory(basePath)
	if err != nil {
		return "", nil, err
	}
	pinnedInfo, pinnedErr := root.Stat(".")
	canonicalInfo, canonicalErr := os.Stat(canonicalPath)
	if err := errors.Join(pinnedErr, canonicalErr); err != nil {
		return "", nil, err
	}
	if !os.SameFile(pinnedInfo, canonicalInfo) {
		return "", nil, ErrRuntimePathChanged
	}
	return canonicalPath, pinnedInfo, nil
}

func (s *NoteService) checkMutationLocked() error {
	return s.coordinator.checkMutationForIdentity(s.conflictBasePath, s.conflictBaseInfo)
}

func (s *NoteService) replaceIndexLocked() error {
	if s.baseErr != nil {
		return s.baseErr
	}
	nodes, err := s.scan(s.baseRoot)
	if err != nil {
		return err
	}
	commit, rollback, operationErr, rollbackErr := s.repo.BeginReplaceAll(nodes)
	if operationErr != nil {
		if rollbackErr != nil {
			return s.failClosedLocked(operationErr, fmt.Errorf("rollback note index preparation: %w", rollbackErr))
		}
		return operationErr
	}
	if err := commit(); err != nil {
		return s.failClosedLocked(
			fmt.Errorf("commit note index: %w", err),
			commitOutcomeError(rollback()),
		)
	}
	s.publishCompleteIndexLocked()
	return nil
}

func scanNotes(root *os.Root) ([]model.NoteNode, error) {
	if root == nil {
		return nil, nil
	}

	var nodes []model.NoteNode
	err := fs.WalkDir(root.FS(), ".", func(walkPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Пропускаем скрытые папки (.git) и assets
		if walkPath != "." && entry.IsDir() && !noteDirectoryVisible(entry.Name()) {
			return fs.SkipDir
		}

		// Игнорируем сам корень
		if walkPath == "." {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		// Вычисляем относительный путь (он же ID)
		relPath := walkPath

		// Мы обрабатываем только папки и .md файлы
		isDir := entry.IsDir()
		if !isDir && !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			return nil
		}

		id := relPath
		title := entry.Name()
		if !isDir {
			title = strings.TrimSuffix(title, filepath.Ext(title)) // Убираем .md
		}

		nodeType := "file"
		if isDir {
			nodeType = "dir"
		}

		parentID := ""
		parentDir := path.Dir(relPath)
		if parentDir != "." && parentDir != "" {
			parentID = parentDir
		}

		nodes = append(nodes, model.NoteNode{
			ID:       id,
			Name:     title,
			Path:     relPath,
			ParentID: parentID,
			Type:     nodeType,
		})
		return nil
	})
	return nodes, err
}

// GetTree возвращает иерархическое дерево заметок
func (s *NoteService) GetTree() ([]model.NoteNode, error) {
	// Дожидаемся завершения первичной синхронизации
	<-s.initialSyncDone
	s.baseMu.RLock()
	defer s.baseMu.RUnlock()
	if s.baseErr != nil {
		return nil, s.baseErr
	}
	if s.initialSyncErr != nil {
		return nil, s.initialSyncErr
	}

	// Получаем плоский список из БД (без полного сканирования ФС)
	flatNodes, err := s.repo.GetAllNodes()
	if err != nil {
		return nil, err
	}

	// Строим дерево
	nodeMap := make(map[string][]model.NoteNode) // parentID -> list of children

	// Распределяем узлы по их родителям
	for i := range flatNodes {
		pID := flatNodes[i].ParentID
		nodeMap[pID] = append(nodeMap[pID], flatNodes[i])
	}

	// Рекурсивная функция сборки дерева
	var buildTree func(parentID string) []model.NoteNode
	buildTree = func(parentID string) []model.NoteNode {
		children := nodeMap[parentID]
		for i := range children {
			// Для каждого ребенка рекурсивно ищем его детей
			children[i].Children = buildTree(children[i].ID)
		}
		return children
	}

	finalRoot := buildTree("")

	return finalRoot, nil
}

// GetNoteContent читает содержимое заметки с диска
func (s *NoteService) GetNoteContent(id string) (string, error) {
	response, err := s.GetNote(id)
	if err != nil {
		return "", err
	}
	return response.Content, nil
}

// GetAbsoluteFilePath возвращает информационный полный путь, не являющийся безопасным дескриптором файла.
func (s *NoteService) GetAbsoluteFilePath(relPath string) (string, error) {
	cleanPath, err := cleanRelativeNotePath(relPath, false)
	if err != nil {
		return "", err
	}
	s.baseMu.RLock()
	defer s.baseMu.RUnlock()

	if s.baseErr != nil {
		return "", s.baseErr
	}
	if s.basePath == "" {
		return "", os.ErrNotExist
	}
	if _, err := s.baseRoot.Stat(rootPath(cleanPath)); err != nil {
		return "", normalizeRootError(err)
	}
	return filepath.Join(s.basePath, filepath.FromSlash(cleanPath)), nil
}

func (s *NoteService) OpenRawFile(relPath string) (*LockedFile, os.FileInfo, error) {
	cleanPath, err := cleanRelativeNotePath(relPath, false)
	if err != nil {
		return nil, nil, err
	}
	s.baseMu.RLock()
	if s.baseErr != nil {
		s.baseMu.RUnlock()
		return nil, nil, s.baseErr
	}
	if s.basePath == "" {
		s.baseMu.RUnlock()
		return nil, nil, os.ErrNotExist
	}
	file, err := s.baseRoot.Open(rootPath(cleanPath))
	if err != nil {
		s.baseMu.RUnlock()
		return nil, nil, normalizeRootError(err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		s.baseMu.RUnlock()
		return nil, nil, err
	}

	return &LockedFile{File: file, unlock: s.baseMu.RUnlock}, info, nil
}

func cleanRelativeNotePath(path string, allowEmpty bool) (string, error) {
	if path == "" {
		if allowEmpty {
			return "", nil
		}
		return "", ErrInvalidNotePath
	}
	if !filepath.IsLocal(path) {
		return "", ErrInvalidNotePath
	}

	cleanPath := filepath.Clean(path)
	if cleanPath == "." {
		return "", ErrInvalidNotePath
	}
	return filepath.ToSlash(cleanPath), nil
}

func rootPath(id string) string {
	return filepath.FromSlash(id)
}

func normalizeRootError(err error) error {
	if err == nil {
		return nil
	}
	if isRootEscapeError(err) {
		return fmt.Errorf("%w: %v", ErrInvalidNotePath, err)
	}
	return err
}

func ensureRootDir(root *os.Root, name string) error {
	rootName := rootPath(name)
	if info, err := root.Stat(rootName); err == nil {
		if info.IsDir() {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return normalizeRootError(err)
	}
	if err := root.MkdirAll(rootName, 0755); err != nil {
		if _, statErr := root.Stat(rootName); statErr != nil && isRootEscapeError(statErr) {
			return normalizeRootError(statErr)
		}
		return normalizeRootError(err)
	}
	return nil
}

func isRootEscapeError(err error) bool {
	if err == nil {
		return false
	}
	if err.Error() == "path escapes from parent" {
		return true
	}
	type singleUnwrapper interface{ Unwrap() error }
	if wrapped, ok := err.(singleUnwrapper); ok && isRootEscapeError(wrapped.Unwrap()) {
		return true
	}
	type multiUnwrapper interface{ Unwrap() []error }
	if wrapped, ok := err.(multiUnwrapper); ok {
		for _, nested := range wrapped.Unwrap() {
			if isRootEscapeError(nested) {
				return true
			}
		}
	}
	return false
}

// SaveNoteContent сохраняет содержимое заметки на диск
func (s *NoteService) SaveNoteContent(id string, content string) error {
	_, err := s.SaveNote(model.SaveNoteRequest{ID: id, Content: content})
	return err
}

// CreateNode создает новый файл или папку
func (s *NoteService) CreateNode(parentID, name, nodeType string) (*model.NoteNode, error) {
	cleanParentID, err := cleanRelativeNotePath(parentID, true)
	if err != nil {
		return nil, err
	}
	if s.beforeCreateLock != nil {
		s.beforeCreateLock()
	}
	s.baseMu.Lock()
	defer s.baseMu.Unlock()

	// Защита от выхода за пределы базы
	name = filepath.Base(name)

	if nodeType == "file" && !strings.HasSuffix(strings.ToLower(name), ".md") {
		name += ".md"
	}

	relPath := filepath.ToSlash(name)
	if cleanParentID != "" {
		relPath = path.Join(cleanParentID, filepath.ToSlash(name))
	}

	title := name
	if nodeType == "file" {
		title = strings.TrimSuffix(name, filepath.Ext(name))
	}

	node := &model.NoteNode{
		ID:       relPath,
		Name:     title,
		Type:     nodeType,
		Path:     relPath,
		ParentID: cleanParentID,
	}

	if s.baseErr != nil {
		return nil, s.baseErr
	}
	if s.basePath == "" {
		return nil, os.ErrNotExist
	}
	if err := s.checkMutationLocked(); err != nil {
		return nil, err
	}

	// Проверяем существование файла/папки
	if info, err := s.baseRoot.Stat(rootPath(relPath)); err == nil {
		// Объект уже существует. Возвращаем его данные и специальную ошибку.
		// Если это папка, а хотели создать файл (или наоборот), мы просто вернем как есть, UI разберется.
		if info.IsDir() {
			node.Type = "dir"
		} else {
			node.Type = "file"
		}
		return node, ErrAlreadyExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, normalizeRootError(err)
	}

	// Создаем физически
	parent := path.Dir(relPath)
	if err := ensureRootDir(s.baseRoot, parent); err != nil {
		return nil, err
	}
	if nodeType == "dir" {
		if err := s.baseRoot.Mkdir(rootPath(relPath), 0755); err != nil {
			if errors.Is(err, os.ErrExist) {
				return node, ErrAlreadyExists
			}
			return nil, normalizeRootError(err)
		}
	} else {
		file, err := s.baseRoot.OpenFile(rootPath(relPath), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				return node, ErrAlreadyExists
			}
			return nil, normalizeRootError(err)
		}
		_, writeErr := file.WriteString("# " + strings.TrimSuffix(name, ".md") + "\n")
		if closeErr := file.Close(); writeErr != nil || closeErr != nil {
			return nil, errors.Join(writeErr, closeErr)
		}
	}

	// Сохраняем в БД
	var pID *string
	if cleanParentID != "" {
		pID = &cleanParentID
	}

	if err := s.repo.UpsertNode(relPath, title, relPath, pID, nodeType); err != nil {
		return nil, err
	}

	if s.search != nil {
		s.search.pathsLocked(relPath)
	}
	return node, nil
}

// DeleteNode удаляет файл или папку
func (s *NoteService) DeleteNode(id string) error {
	cleanID, err := cleanRelativeNotePath(id, false)
	if err != nil {
		return err
	}
	s.baseMu.Lock()
	defer s.baseMu.Unlock()

	if s.baseErr != nil {
		return s.baseErr
	}
	if s.basePath == "" {
		return os.ErrInvalid
	}
	if err := s.checkMutationLocked(); err != nil {
		return err
	}
	if err := s.baseRoot.RemoveAll(rootPath(cleanID)); err != nil {
		return normalizeRootError(err)
	}

	err = s.repo.DeleteNode(cleanID)
	if s.search != nil {
		s.search.pathsLocked(cleanID)
	}
	return err
}

// RenameNode переименовывает файл или папку
func (s *NoteService) RenameNode(id, newName string) error {
	cleanID, err := cleanRelativeNotePath(id, false)
	if err != nil {
		return err
	}
	s.baseMu.Lock()
	defer s.baseMu.Unlock()

	if s.baseErr != nil {
		return s.baseErr
	}
	if s.basePath == "" || newName == "" {
		return os.ErrInvalid
	}
	if err := s.checkMutationLocked(); err != nil {
		return err
	}
	if _, err := s.baseRoot.Lstat(rootPath(cleanID)); err != nil {
		return normalizeRootError(err)
	}
	info, err := s.baseRoot.Stat(rootPath(cleanID))
	if err != nil {
		return normalizeRootError(err)
	}

	isDir := info.IsDir()

	// Защита от путей
	newName = filepath.Base(newName)

	if !isDir && !strings.HasSuffix(strings.ToLower(newName), ".md") {
		newName += ".md"
	}

	newPath := path.Join(path.Dir(cleanID), filepath.ToSlash(newName))
	if cleanID == newPath {
		return s.replaceIndexLocked()
	}
	if destinationEntry, err := s.baseRoot.Lstat(rootPath(newPath)); err == nil {
		if destinationEntry.Mode()&os.ModeSymlink != 0 {
			if _, err := s.baseRoot.Stat(rootPath(newPath)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return normalizeRootError(err)
			}
		}
		return ErrAlreadyExists
	} else if !os.IsNotExist(err) {
		return normalizeRootError(err)
	}
	parent, err := s.baseRoot.Open(rootPath(path.Dir(cleanID)))
	if err != nil {
		return normalizeRootError(err)
	}
	defer parent.Close()

	if s.beforeRename != nil {
		s.beforeRename()
	}

	if err := renameNoReplace(parent, path.Base(cleanID), path.Base(newPath)); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrAlreadyExists
		}
		return fmt.Errorf("rename %q to %q: %w", cleanID, newPath, err)
	}

	// Синхронизируем ФС с БД, чтобы обновились все пути (особенно важно для папок, т.к. пути детей меняются)
	err = s.replaceIndexLocked()
	if s.search != nil {
		s.search.pathsLocked(cleanID, newPath)
	}
	return err
}

// SaveAsset сохраняет загруженный файл в директорию assets/images и возвращает его относительный путь
func (s *NoteService) SaveAsset(file io.Reader, originalFilename string) (string, error) {
	s.baseMu.Lock()
	defer s.baseMu.Unlock()

	if s.baseErr != nil {
		return "", s.baseErr
	}
	if s.basePath == "" {
		return "", os.ErrNotExist
	}
	if err := s.checkMutationLocked(); err != nil {
		return "", err
	}
	assetsDir := path.Join("assets", "images")
	if err := ensureRootDir(s.baseRoot, assetsDir); err != nil {
		return "", err
	}

	ext := filepath.Ext(originalFilename)
	base := strings.TrimSuffix(filepath.Base(originalFilename), ext)

	// Если имя пустое (например, вставлено из буфера без имени), генерируем
	if base == "" || base == "image" {
		base = fmt.Sprintf("Pasted image %s", time.Now().Format("20060102150405"))
	}

	var filename string
	var outFile *os.File
	stamp := time.Now().Unix()
	for attempt := 0; ; attempt++ {
		switch attempt {
		case 0:
			filename = base + ext
		case 1:
			filename = fmt.Sprintf("%s_%d%s", base, stamp, ext)
		default:
			filename = fmt.Sprintf("%s_%d_%d%s", base, stamp, attempt, ext)
		}
		relPath := path.Join(assetsDir, filepath.ToSlash(filename))
		var err error
		outFile, err = s.baseRoot.OpenFile(rootPath(relPath), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", normalizeRootError(err)
		}
		break
	}

	_, writeErr := io.Copy(outFile, file)
	closeErr := outFile.Close()
	if writeErr != nil || closeErr != nil {
		return "", errors.Join(writeErr, closeErr)
	}

	// Возвращаем относительный путь
	return path.Join("assets", "images", filepath.ToSlash(filename)), nil
}

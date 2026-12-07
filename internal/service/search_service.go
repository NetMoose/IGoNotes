package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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
	"IGoNotes/internal/repository"
	searchquery "IGoNotes/internal/search"
)

type SearchError struct{ Code string }

var errSearchConflict = errors.New("search waiting for Git conflict")

func (e *SearchError) Error() string  { return e.Code }
func searchFailure(code string) error { return &SearchError{code} }

type SearchStatus struct {
	State         string `json:"state"`
	Scope         string `json:"scope"`
	IndexRevision string `json:"index_revision"`
	Message       string `json:"message,omitempty"`
}
type SearchItem struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Path       string              `json:"path"`
	Revision   string              `json:"revision"`
	Snippet    string              `json:"snippet"`
	Matches    []searchquery.Range `json:"matches"`
	FirstMatch searchquery.Range   `json:"first_match"`
}
type SearchPage struct {
	Scope         string       `json:"scope"`
	IndexRevision string       `json:"index_revision"`
	Items         []SearchItem `json:"items"`
	NextCursor    string       `json:"next_cursor"`
	HasMore       bool         `json:"has_more"`
}
type SearchLocation struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Content    string            `json:"content"`
	Revision   string            `json:"revision"`
	FirstMatch searchquery.Range `json:"first_match"`
}
type searchCursor struct{ Scope, Revision, Query, After string }
type searchJob struct {
	root                  *os.Root
	key, scope, canonical string
	full                  bool
	paths                 []string
	ctx                   context.Context
	generation            uint64
}

// SearchService owns one background worker. Application hooks are called under
// NoteService.baseMu; the worker takes that lock only to validate/publish one
// document. Never acquire baseMu while holding mu or a SQL transaction.
type SearchService struct {
	notes                      *NoteService
	repo                       *repository.SearchRepository
	imports                    *repository.ClipImportRepository
	ctx                        context.Context
	cancel                     context.CancelFunc
	wg                         sync.WaitGroup
	wake                       chan struct{}
	admission                  chan struct{}
	mu                         sync.Mutex
	key, scope, state, message string
	pass                       int64
	generation, mutation       uint64
	full                       bool
	job                        *searchJob
	running                    *searchJob
	workCancel                 context.CancelFunc
	changed                    chan struct{}
	// Per-instance scheduling seam used to exercise actual stale read interleavings.
	afterRead func(string)
}

func NewSearchService(notes *NoteService, repo *repository.SearchRepository, imports *repository.ClipImportRepository) *SearchService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &SearchService{notes: notes, repo: repo, imports: imports, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), admission: make(chan struct{}, 2), state: "preparing", changed: make(chan struct{})}
	notes.baseMu.Lock()
	notes.search = s
	s.activateLocked()
	notes.baseMu.Unlock()
	s.wg.Add(1)
	go s.run()
	return s
}
func (s *SearchService) Close() error {
	s.cancel()
	s.mu.Lock()
	if s.workCancel != nil {
		s.workCancel()
	}
	if s.job != nil {
		s.job.root.Close()
		s.job = nil
	}
	s.signalLocked()
	s.mu.Unlock()
	s.wg.Wait()
	return nil
}
func (s *SearchService) signalLocked() { close(s.changed); s.changed = make(chan struct{}) }
func (s *SearchService) failLocked() {
	if s.workCancel != nil {
		s.workCancel()
	}
	s.generation++
	s.state = "error"
	s.message = "Не удалось обновить поиск. Выполните обновление заметок для повтора."
	s.signalLocked()
}

func (s *SearchService) Status() SearchStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := SearchStatus{State: s.state, Scope: s.scope, Message: s.message}
	if s.key != "" {
		r, err := s.repo.Root(s.ctx, s.key)
		if err != nil {
			s.failLocked()
			v.State = s.state
			v.Message = s.message
		} else {
			v.IndexRevision = fmt.Sprint(r.Revision)
		}
	}
	return v
}
func (s *SearchService) WaitReady(ctx context.Context) error {
	for {
		s.mu.Lock()
		state, ch := s.state, s.changed
		s.mu.Unlock()
		if state == "ready" {
			return nil
		}
		if state == "error" {
			return searchFailure("search_index_error")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-ch:
		}
	}
}
func (s *SearchService) activateLocked() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.workCancel != nil {
		s.workCancel()
	}
	if s.job != nil {
		s.job.root.Close()
		s.job = nil
	}
	s.generation++
	s.mutation++
	s.scope = rand.Text()
	s.full = false
	s.key = ""
	s.pass = 0
	s.state = "preparing"
	s.message = ""
	if s.notes.baseRoot == nil || s.notes.baseErr != nil {
		s.signalLocked()
		return
	}
	f, err := s.notes.baseRoot.Open(".")
	if err != nil {
		s.failLocked()
		return
	}
	id, err := clipIdentity(f)
	f.Close()
	if err != nil {
		s.failLocked()
		return
	}
	s.key = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", s.notes.conflictBasePath, id.Device, id.File))))
	r, err := s.repo.EnsureRoot(s.ctx, s.key, s.notes.conflictBasePath)
	if err != nil {
		s.failLocked()
		return
	}
	s.pass = r.Pass
	if r.Initialized {
		s.state = "updating"
	}
	s.queueLocked(true, nil)
	s.signalLocked()
}
func (s *SearchService) queueLocked(full bool, paths []string) {
	full = full || s.full
	s.full = full
	if s.ctx.Err() != nil {
		return
	}
	if s.job != nil {
		full = full || s.job.full
		paths = append(paths, s.job.paths...)
		s.job.root.Close()
		s.job = nil
	}
	if s.workCancel != nil {
		s.workCancel()
	}
	// Superseded partial work must be retried along with the new paths.
	if s.running != nil && s.running.scope == s.scope {
		paths = append(paths, s.running.paths...)
	}
	root, err := s.notes.baseRoot.OpenRoot(".")
	if err != nil {
		s.failLocked()
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.workCancel = cancel
	s.generation++
	s.job = &searchJob{root: root, key: s.key, scope: s.scope, canonical: s.notes.conflictBasePath, full: full, paths: sortedManagerPaths(paths), ctx: ctx, generation: s.generation}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *SearchService) Refresh() {
	s.notes.baseMu.RLock()
	defer s.notes.baseMu.RUnlock()
	s.refreshLocked()
}

func (s *SearchService) pauseLocked() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.workCancel != nil {
		s.workCancel()
	}
	s.generation++
	s.mutation++
	if s.state == "preparing" || s.state == "error" {
		s.full = true
	}
	s.state = "updating"
	s.message = ""
	s.signalLocked()
}
func (s *SearchService) gitFinishedLocked(paths []string, unknown bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notes.baseErr != nil {
		s.failLocked()
		return
	}
	if s.key == "" {
		return
	}
	if s.notes.checkMutationLocked() != nil {
		s.message = "Поиск ожидает завершения Git-конфликта."
		s.signalLocked()
		return
	}
	s.queueLocked(unknown, paths)
	s.signalLocked()
}

func (n *NoteService) refreshSearchAtRoot(canonical string) {
	n.baseMu.RLock()
	defer n.baseMu.RUnlock()
	if n.search != nil && n.conflictBasePath == canonical {
		n.search.refreshLocked()
	}
}
func (s *SearchService) refreshLocked() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == "" || s.notes.baseRoot == nil {
		return
	}
	if s.state != "preparing" {
		s.state = "updating"
	}
	s.message = ""
	s.queueLocked(true, nil)
	s.signalLocked()
}

// savedLocked never changes the already established filesystem outcome.
func (s *SearchService) savedLocked(id, body string) {
	if !searchVisible(id) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mutation++
	if s.key == "" || s.ctx.Err() != nil {
		return
	}
	if _, err := s.repo.Put(s.ctx, s.key, id, body, noteRevision([]byte(body)), s.pass); err != nil {
		s.failLocked()
	}
}
func (s *SearchService) pathsLocked(paths ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mutation++
	if s.key == "" || s.notes.baseRoot == nil {
		return
	}
	// Direct files are one atomic change. A directory is a bounded background job.
	for _, id := range paths {
		info, err := s.notes.baseRoot.Lstat(rootPath(id))
		children, childrenErr := s.repo.HasChildren(s.ctx, s.key, id)
		if childrenErr != nil {
			s.failLocked()
			return
		}
		if err == nil && info.IsDir() || children {
			if s.state != "preparing" {
				s.state = "updating"
			}
			s.queueLocked(false, paths)
			s.signalLocked()
			return
		}
	}
	for _, id := range paths {
		if !searchVisible(id) {
			continue
		}
		body, err := readSearchDocument(s.ctx, s.notes.baseRoot, id)
		if errors.Is(err, os.ErrNotExist) {
			err = s.repo.Delete(s.ctx, s.key, id)
		} else if err == nil {
			_, err = s.repo.Put(s.ctx, s.key, id, body, noteRevision([]byte(body)), s.pass)
		}
		if err != nil {
			s.failLocked()
			return
		}
	}
}

func searchVisible(id string) bool {
	if id == "" || id == "." || strings.Contains(id, `\`) || strings.HasPrefix(id, "/") || path.Clean(id) != id || !strings.HasSuffix(strings.ToLower(id), ".md") {
		return false
	}
	parts := strings.Split(id, "/")
	for _, p := range parts[:len(parts)-1] {
		if p == ".." || !noteDirectoryVisible(p) {
			return false
		}
	}
	return true
}

// Pin each parent and refuse symlinks, including aliases into excluded dirs.
func readSearchDocument(ctx context.Context, root *os.Root, id string) (string, error) {
	if !searchVisible(id) {
		return "", ErrInvalidNotePath
	}
	parent, err := root.OpenRoot(".")
	if err != nil {
		return "", err
	}
	defer func() { parent.Close() }()
	parts := strings.Split(id, "/")
	for _, component := range parts[:len(parts)-1] {
		info, err := parent.Lstat(component)
		if err != nil {
			return "", err
		}
		child, err := openClipperFolder(parent, component, info)
		if err != nil {
			return "", err
		}
		parent.Close()
		parent = child
	}
	name := parts[len(parts)-1]
	before, err := parent.Lstat(name)
	if err != nil {
		return "", err
	}
	if !before.Mode().IsRegular() {
		return "", ErrInvalidNotePath
	}
	f, err := parent.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, opened) {
		return "", errClipFileChanged
	}
	data, err := io.ReadAll(clipContextReader{ctx, f})
	if err != nil {
		return "", err
	}
	after, err := parent.Lstat(name)
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return "", errClipFileChanged
	}
	return string(data), ctx.Err()
}
func (s *SearchService) currentLocked(j *searchJob) bool {
	return s.scope == j.scope && s.generation == j.generation && j.ctx.Err() == nil
}
func (s *SearchService) run() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		}
		s.mu.Lock()
		j := s.job
		s.job = nil
		s.running = j
		s.mu.Unlock()
		if j == nil {
			continue
		}
		err := s.process(j)
		j.root.Close()
		s.mu.Lock()
		s.running = nil
		if s.currentLocked(j) {
			if errors.Is(err, errSearchConflict) {
				s.state = "updating"
				s.message = "Поиск ожидает завершения Git-конфликта."
				s.signalLocked()
			} else if err != nil {
				s.failLocked()
			} else {
				s.state = "ready"
				s.full = false
				s.message = ""
				s.signalLocked()
			}
		}
		s.mu.Unlock()
	}
}
func (s *SearchService) process(j *searchJob) error {
	s.notes.baseMu.RLock()
	s.mu.Lock()
	if !s.currentLocked(j) {
		s.mu.Unlock()
		s.notes.baseMu.RUnlock()
		return context.Canceled
	}
	if err := s.notes.checkMutationLocked(); err != nil {
		s.mu.Unlock()
		s.notes.baseMu.RUnlock()
		return errSearchConflict
	}
	pass := s.pass
	var err error
	if j.full {
		pass, err = s.repo.BeginPass(j.ctx, j.key)
		if err == nil {
			s.pass = pass
		}
	}
	s.mu.Unlock()
	s.notes.baseMu.RUnlock()
	if err != nil {
		return err
	}
	blocked := map[string]bool{}
	if s.imports != nil {
		rows, err := s.imports.ListUnfinished(j.ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.BasePath == j.canonical {
				blocked[row.NotePath] = true
			}
		}
	}
	visit := func(id string, entry fs.DirEntry, walkErr error) error {
		if err := j.ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if id == "." {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			if !noteDirectoryVisible(entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !searchVisible(id) || blocked[id] {
			return nil
		}
		return s.indexRead(j, id, pass)
	}
	if j.full {
		err = fs.WalkDir(j.root.FS(), ".", visit)
	} else {
		for _, id := range j.paths {
			if id == "." || id == "" {
				return s.processFullAgain(j)
			}
			info, e := j.root.Lstat(rootPath(id))
			if errors.Is(e, os.ErrNotExist) {
				err = s.deletePrefix(j, id)
			} else if e != nil {
				err = e
			} else if info.IsDir() {
				err = fs.WalkDir(j.root.FS(), id, visit)
			} else if searchVisible(id) && !blocked[id] {
				err = s.indexRead(j, id, pass)
			}
			if err != nil {
				break
			}
		}
	}
	if err != nil {
		return err
	}
	if j.full {
		return s.repo.FinishPass(j.ctx, j.key, pass)
	}
	return nil
}
func (s *SearchService) processFullAgain(j *searchJob) error {
	copy := *j
	copy.full = true
	return s.process(&copy)
}
func (s *SearchService) indexRead(j *searchJob, id string, pass int64) error {
	for retry := 0; retry < 8; retry++ {
		s.mu.Lock()
		v := s.mutation
		s.mu.Unlock()
		body, err := readSearchDocument(j.ctx, j.root, id)
		if s.afterRead != nil {
			s.afterRead(id)
		}
		s.notes.baseMu.RLock()
		s.mu.Lock()
		if !s.currentLocked(j) {
			s.mu.Unlock()
			s.notes.baseMu.RUnlock()
			return context.Canceled
		}
		if v != s.mutation {
			s.mu.Unlock()
			s.notes.baseMu.RUnlock()
			continue
		}
		if s.imports != nil {
			blocked, e := s.imports.HasUnfinishedAt(j.ctx, j.canonical, id)
			if e != nil {
				err = e
			} else if blocked {
				err = s.repo.Delete(j.ctx, j.key, id)
				s.mu.Unlock()
				s.notes.baseMu.RUnlock()
				return err
			}
		}
		if errors.Is(err, os.ErrNotExist) {
			err = s.repo.Delete(j.ctx, j.key, id)
		} else if err == nil {
			_, err = s.repo.Put(j.ctx, j.key, id, body, noteRevision([]byte(body)), pass)
		}
		s.mu.Unlock()
		s.notes.baseMu.RUnlock()
		return err
	}
	return errClipFileChanged
}
func (s *SearchService) deletePrefix(j *searchJob, prefix string) error {
	after := ""
	for {
		docs, err := s.repo.Candidates(j.ctx, j.key, "", "", after, 16)
		if err != nil {
			return err
		}
		if len(docs) == 0 {
			return nil
		}
		for _, d := range docs {
			after = d.Path
			if d.Path != prefix && !strings.HasPrefix(d.Path, prefix+"/") {
				continue
			}
			// A save may recreate this path after the candidate snapshot. Re-read
			// with the same mutation checks as ordinary indexing before removal.
			s.mu.Lock()
			pass := s.pass
			s.mu.Unlock()
			err = s.indexRead(j, d.Path, pass)
			if err != nil {
				return err
			}
		}
	}
}

func (s *SearchService) snapshot(ctx context.Context, scope string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope == "" || scope != s.scope {
		return "", "", searchFailure("search_scope_changed")
	}
	if s.state != "ready" {
		return "", "", searchFailure("search_not_ready")
	}
	r, err := s.repo.Root(ctx, s.key)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		s.failLocked()
		return "", "", err
	}
	return s.key, fmt.Sprint(r.Revision), nil
}
func (s *SearchService) checkSnapshot(ctx context.Context, scope, revision string) error {
	_, rev, err := s.snapshot(ctx, scope)
	if err != nil {
		return err
	}
	if rev != revision {
		return searchFailure("search_cursor_stale")
	}
	return nil
}
func (s *SearchService) Search(ctx context.Context, input, scope, cursor string, limit int) (SearchPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return SearchPage{}, err
	}
	select {
	case s.admission <- struct{}{}:
		defer func() { <-s.admission }()
	case <-ctx.Done():
		return SearchPage{}, ctx.Err()
	}
	q, err := searchquery.Parse(input)
	if err != nil {
		return SearchPage{}, err
	}
	key, rev, err := s.snapshot(ctx, scope)
	if err != nil {
		return SearchPage{}, err
	}
	result := SearchPage{Scope: scope, IndexRevision: rev, Items: []SearchItem{}}
	if limit < 1 || limit > 100 {
		return result, searchFailure("search_invalid_query")
	}
	if len(q.Clauses) == 0 {
		return result, nil
	}
	after := ""
	queryHash := fmt.Sprintf("%x", sha256.Sum256([]byte(input)))
	if cursor != "" {
		var c searchCursor
		raw, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil || len(raw) > 8192 || json.Unmarshal(raw, &c) != nil || c.Scope != scope || c.Revision != rev || c.Query != queryHash {
			return result, searchFailure("search_cursor_stale")
		}
		after = c.After
	}
	words, trigrams := q.Candidates()
	for {
		docs, e := s.repo.Candidates(ctx, key, words, trigrams, after, 8)
		if e != nil {
			return result, e
		}
		if len(docs) == 0 {
			break
		}
		for _, d := range docs {
			match, ok, e := q.Find(ctx, d.Body)
			if e != nil {
				return result, e
			}
			after = d.Path
			if !ok {
				continue
			}
			if len(result.Items) == limit {
				result.HasMore = true
				last := result.Items[len(result.Items)-1].Path
				raw, _ := json.Marshal(searchCursor{scope, rev, queryHash, last})
				result.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
				if err = s.checkSnapshot(ctx, scope, rev); err != nil {
					return SearchPage{}, err
				}
				return result, nil
			}
			result.Items = append(result.Items, SearchItem{ID: d.Path, Name: strings.TrimSuffix(path.Base(d.Path), path.Ext(d.Path)), Path: d.Path, Revision: d.Revision, Snippet: match.Snippet, Matches: match.Highlights, FirstMatch: match.First})
		}
	}
	if err = s.checkSnapshot(ctx, scope, rev); err != nil {
		return SearchPage{}, err
	}
	return result, nil
}
func (s *SearchService) Locate(ctx context.Context, input, scope, id string) (SearchLocation, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return SearchLocation{}, err
	}
	select {
	case s.admission <- struct{}{}:
		defer func() { <-s.admission }()
	case <-ctx.Done():
		return SearchLocation{}, ctx.Err()
	}
	q, err := searchquery.Parse(input)
	if err != nil {
		return SearchLocation{}, err
	}
	if len(q.Clauses) == 0 || !searchVisible(id) {
		return SearchLocation{}, searchFailure("search_invalid_query")
	}
	if _, _, err = s.snapshot(ctx, scope); err != nil {
		return SearchLocation{}, err
	}
	s.notes.baseMu.RLock()
	defer s.notes.baseMu.RUnlock()
	if s.notes.baseErr != nil {
		return SearchLocation{}, s.notes.baseErr
	}
	if err = s.notes.checkMutationLocked(); err != nil {
		return SearchLocation{}, searchFailure("search_not_ready")
	}
	if s.imports != nil {
		blocked, err := s.imports.HasUnfinishedAt(ctx, s.notes.conflictBasePath, id)
		if err != nil {
			return SearchLocation{}, err
		}
		if blocked {
			return SearchLocation{}, searchFailure("search_result_missing")
		}
	}
	body, err := readSearchDocument(ctx, s.notes.baseRoot, id)
	if errors.Is(err, os.ErrNotExist) {
		s.mu.Lock()
		if scope == s.scope && s.state == "ready" {
			if e := s.repo.Delete(ctx, s.key, id); e != nil && ctx.Err() == nil {
				s.failLocked()
			}
		}
		s.mu.Unlock()
		if ctx.Err() != nil {
			return SearchLocation{}, ctx.Err()
		}
		return SearchLocation{}, searchFailure("search_result_missing")
	}
	if err != nil {
		return SearchLocation{}, err
	}
	m, ok, err := q.Find(ctx, body)
	if err != nil {
		return SearchLocation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope != s.scope {
		return SearchLocation{}, searchFailure("search_scope_changed")
	}
	if s.state != "ready" {
		return SearchLocation{}, searchFailure("search_not_ready")
	}
	revision := noteRevision([]byte(body))
	if _, err = s.repo.Put(ctx, s.key, id, body, revision, s.pass); err != nil {
		if ctx.Err() == nil {
			s.failLocked()
		}
		return SearchLocation{}, err
	}
	s.mutation++
	if !ok {
		return SearchLocation{}, searchFailure("search_result_changed")
	}
	return SearchLocation{ID: id, Name: strings.TrimSuffix(path.Base(id), path.Ext(id)), Content: body, Revision: revision, FirstMatch: m.First}, nil
}

func (n *NoteService) pruneSearch(config model.Config) {
	n.baseMu.RLock()
	search := n.search
	n.baseMu.RUnlock()
	if search == nil {
		return
	}
	allowed := make([]string, 0, len(config.Bases))
	for _, base := range config.Bases {
		canonical, err := filepath.EvalSymlinks(base.Path)
		if err != nil {
			canonical = filepath.Clean(base.Path)
		}
		allowed = append(allowed, canonical)
	}
	if err := search.repo.RemoveRoots(search.ctx, allowed); err != nil {
		search.mu.Lock()
		search.failLocked()
		search.mu.Unlock()
	}
}

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"time"

	"IGoNotes/internal/model"
	"IGoNotes/internal/repository"
	"IGoNotes/internal/searchfixture"
	"IGoNotes/internal/service"
)

func verifyFiles(ctx context.Context, corpus string, m searchfixture.Manifest) error {
	if err := directory(corpus); err != nil {
		return err
	}
	root, err := os.OpenRoot(corpus)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := os.ReadDir(corpus)
	if err != nil {
		return err
	}
	if len(entries) != len(m.Files) {
		return fmt.Errorf("corpus file count differs from manifest")
	}
	for _, f := range m.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !filepath.IsLocal(f.Path) || filepath.Clean(f.Path) != f.Path {
			return fmt.Errorf("unsafe manifest path")
		}
		data, err := root.ReadFile(f.Path)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(data)
		if int64(len(data)) != f.Bytes || hex.EncodeToString(hash[:]) != f.SHA256 {
			return fmt.Errorf("corpus hash differs from manifest: %s", f.Path)
		}
	}
	return nil
}

func measure(ctx context.Context, root string, iterations int) (r Report, err error) {
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if iterations < 10 {
		return r, fmt.Errorf("at least ten warm samples are required")
	}
	m, err := loadPrepared(root)
	if err != nil {
		return r, err
	}
	corpus := filepath.Join(root, "corpus")
	if err := verifyFiles(ctx, corpus, m); err != nil {
		return r, err
	}
	r = Report{SchemaVersion: 1, CreatedUTC: time.Now().UTC().Format(time.RFC3339), Corpus: m,
		CacheDefinition: "First-process call per query after startup hash/index pass; subsequent calls share SQLite and OS caches. Generator ran in a separate process. No OS page-cache flush or sudo; startup indexing and manifest verification already warm source pages. Warm samples time only first-page Search (limit 50), without validation or Locate.",
		ProposedTargets: "Review targets only, not hardware-independent SLA: ordinary word/literal >=3-character warm p95 <=200ms; main 5k search/index peak memory delta <=128MiB. Short literals and startup pass reported separately.",
		Notes:           []string{"Memory baseline is the local backend tree and SQLite before SearchService; browser/editor rendering is not included. Fixture manifest is retained in both baseline and peak.", "RSS is sampled, not an exact instantaneous high-water mark. Fallback Go heap is not RSS.", "Clipper-like batch calls the managed note save boundary; it does not measure HTTP import, HTML conversion or receipt processing. Git-like batch writes local sources then SyncFS; it does not measure git fetch/push.", "dbstat sizes are allocated btree pages (content table and FTS shadow tables), excluding WAL, freelist and other non-btree pages. Separate DB/WAL/SHM file sizes are also recorded."}}
	r.Notes = append(r.Notes,
		"Warm p50/p95 use nearest-rank percentiles, with every requested sample retained and no outliers discarded.",
		"full_pagination_ms includes independent page checks and Locate/source-range verification for every hit; it is not Search-only timing.",
		"Cancellation includes a precanceled request plus an attempted scan of the missing one-character literal ¤ canceled after a 1ms timer. A query completing before cancellation is explicitly reported.")
	runDir, err := os.MkdirTemp(root, "run-")
	if err != nil {
		return r, err
	}
	r.RunDirectory = runDir
	dbPath := filepath.Join(runDir, "metadata.db")
	start := time.Now()
	db, err := repository.InitDB(dbPath)
	if err != nil {
		return r, err
	}
	defer db.Close()
	notes := service.NewNoteService(repository.NewNoteRepository(db), corpus, service.NewBaseOperationCoordinator())
	defer notes.Close()
	if err := notes.SyncFS(); err != nil {
		return r, err
	}
	r.TreeSetupMS = milliseconds(start)
	r.Environment = environment(ctx, db)
	runtime.GC()
	sampler := startMemorySampler()
	defer func() { r.Memory = sampler.stop() }()
	start = time.Now()
	s := service.NewSearchService(notes, repository.NewSearchRepository(db), repository.NewClipImportRepository(db))
	defer s.Close()
	if err := s.WaitReady(ctx); err != nil {
		return r, err
	}
	r.StartupHashIndexMS = milliseconds(start)
	scope := s.Status().Scope
	for _, q := range m.Queries {
		qr := QueryReport{Query: q.Query, Kind: q.Kind, ExpectedDocuments: len(q.Matches)}
		start = time.Now()
		page, err := s.Search(ctx, q.Query, scope, "", 50)
		qr.FirstProcessMS = milliseconds(start)
		if err != nil {
			return r, fmt.Errorf("first query %q: %w", q.Query, err)
		}
		qr.FirstPageCount = len(page.Items)
		if err := checkPage(page, q.Matches[:min(50, len(q.Matches))], len(q.Matches) > 50); err != nil {
			return r, fmt.Errorf("first query %q: %w", q.Query, err)
		}
		for i := 0; i < iterations; i++ {
			start = time.Now()
			page, err = s.Search(ctx, q.Query, scope, "", 50)
			qr.WarmMS = append(qr.WarmMS, milliseconds(start))
			if err != nil {
				return r, fmt.Errorf("warm query %q: %w", q.Query, err)
			}
			if err := checkPage(page, q.Matches[:min(50, len(q.Matches))], len(q.Matches) > 50); err != nil {
				return r, err
			}
		}
		qr.WarmP50MS, qr.WarmP95MS = percentile(qr.WarmMS, .50), percentile(qr.WarmMS, .95)
		start = time.Now()
		if err := checkAll(ctx, s, q, scope); err != nil {
			return r, err
		}
		qr.FullPaginationMS = milliseconds(start)
		qr.OracleVerified = true
		r.Queries = append(r.Queries, qr)
	}
	oldRevision := s.Status().IndexRevision
	start = time.Now()
	s.Refresh()
	if err := s.WaitReady(ctx); err != nil {
		return r, err
	}
	r.UnchangedRefreshMS = milliseconds(start)
	r.UnchangedRevisionStable = s.Status().IndexRevision == oldRevision
	if !r.UnchangedRevisionStable {
		return r, fmt.Errorf("unchanged hash pass changed root revision")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	start = time.Now()
	_, cancelErr := s.Search(canceled, `"λ"`, scope, "", 50)
	r.CancellationMS = milliseconds(start)
	r.CancellationObserved = errors.Is(cancelErr, context.Canceled)
	if !r.CancellationObserved {
		return r, fmt.Errorf("precanceled query did not return context cancellation: %v", cancelErr)
	}
	if err := timedCancellation(ctx, s, scope, &r); err != nil {
		return r, err
	}
	r.DiskBeforeMutations = disk(ctx, db, dbPath)
	if err := mutationChecks(ctx, s, notes, corpus, m, &r); err != nil {
		return r, err
	}
	r.Disk = disk(ctx, db, dbPath)
	return r, nil
}

func timedCancellation(ctx context.Context, s *service.SearchService, scope string, r *Report) error {
	queryCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		// A missing one-character literal requires the fallback scan, rather
		// than ending immediately in an empty FTS candidate set.
		_, err := s.Search(queryCtx, `"¤"`, scope, "", 50)
		result <- err
	}()
	<-started
	timer := time.NewTimer(time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-result:
		if err != nil {
			return err
		}
		r.CompletedBeforeTimedCancel = true
	case <-timer.C:
		start := time.Now()
		cancel()
		err := <-result
		r.TimedCancellationMS = milliseconds(start)
		r.TimedCancellationObserved = errors.Is(err, context.Canceled)
		// Completion may race the cancellation request, especially on small
		// smoke corpora. Report that outcome rather than claiming a cancel.
		if err == nil {
			r.CompletedBeforeTimedCancel = true
			return nil
		}
		if !r.TimedCancellationObserved {
			return fmt.Errorf("timed cancellation failed: %w", err)
		}
	}
	return nil
}

func checkPage(page service.SearchPage, expected []searchfixture.ExpectedMatch, more bool) error {
	if len(page.Items) != len(expected) || page.HasMore != more || (more && page.NextCursor == "") {
		return fmt.Errorf("page shape differs from fixture: got %d/more=%v want %d/more=%v", len(page.Items), page.HasMore, len(expected), more)
	}
	for i, item := range page.Items {
		want := expected[i]
		if item.ID != want.Path || item.Path != want.Path || item.FirstMatch.From != want.UTF16Start || item.FirstMatch.To != want.UTF16End {
			return fmt.Errorf("fixture path/source range mismatch: got %s [%d,%d), want %s [%d,%d)", item.Path, item.FirstMatch.From, item.FirstMatch.To, want.Path, want.UTF16Start, want.UTF16End)
		}
	}
	return nil
}

func checkAll(ctx context.Context, s *service.SearchService, q searchfixture.ExpectedQuery, scope string) error {
	offset, cursor := 0, ""
	for {
		page, err := s.Search(ctx, q.Query, scope, cursor, 50)
		if err != nil {
			return fmt.Errorf("pagination %q: %w", q.Query, err)
		}
		end := min(offset+50, len(q.Matches))
		if err := checkPage(page, q.Matches[offset:end], end < len(q.Matches)); err != nil {
			return fmt.Errorf("pagination %q: %w", q.Query, err)
		}
		for _, want := range q.Matches[offset:end] {
			loc, err := s.Locate(ctx, q.Query, scope, want.Path)
			if err != nil {
				return err
			}
			if loc.ID != want.Path || loc.FirstMatch.From != want.UTF16Start || loc.FirstMatch.To != want.UTF16End || want.ByteStart < 0 || want.ByteEnd > len(loc.Content) || loc.Content[want.ByteStart:want.ByteEnd] != want.Text {
				return fmt.Errorf("locate differs from source oracle: %s", want.Path)
			}
		}
		offset = end
		if !page.HasMore {
			break
		}
		if page.NextCursor == cursor {
			return fmt.Errorf("pagination did not advance")
		}
		cursor = page.NextCursor
	}
	if offset != len(q.Matches) {
		return fmt.Errorf("pagination lost expected matches")
	}
	return nil
}

func mutationChecks(ctx context.Context, s *service.SearchService, n *service.NoteService, corpus string, m searchfixture.Manifest, r *Report) (err error) {
	count := min(20, len(m.Files))
	r.BatchCount = count
	originals := make(map[string]string, count)
	for _, file := range m.Files[:count] {
		data, e := os.ReadFile(filepath.Join(corpus, file.Path))
		if e != nil {
			return e
		}
		originals[file.Path] = string(data)
	}
	// Restore even when cancellation or a failed assertion interrupts the run.
	defer func() {
		for path, body := range originals {
			err = errors.Join(err, os.WriteFile(filepath.Join(corpus, path), []byte(body), 0600))
		}
	}()
	first := m.Files[0].Path
	before, e := strconv.ParseInt(s.Status().IndexRevision, 10, 64)
	if e != nil {
		return e
	}
	start := time.Now()
	if _, e = n.SaveNote(model.SaveNoteRequest{ID: first, Content: originals[first] + "\nbenchsaveunique\n"}); e != nil {
		return e
	}
	if e = s.WaitReady(ctx); e != nil {
		return e
	}
	r.SaveMS = milliseconds(start)
	after, e := strconv.ParseInt(s.Status().IndexRevision, 10, 64)
	if e != nil {
		return e
	}
	r.SaveRevisionDelta = after - before
	if r.SaveRevisionDelta != 1 {
		return fmt.Errorf("one save changed root revision by %d, want 1", r.SaveRevisionDelta)
	}
	if e = checkMutation(ctx, s, "benchsaveunique", []string{first}); e != nil {
		return e
	}
	paths := make([]string, 0, count)
	start = time.Now()
	for _, file := range m.Files[:count] {
		if e := ctx.Err(); e != nil {
			return e
		}
		if _, e = n.SaveNote(model.SaveNoteRequest{ID: file.Path, Content: originals[file.Path] + "\nbenchclipbatchunique\n"}); e != nil {
			return e
		}
		paths = append(paths, file.Path)
	}
	if e = s.WaitReady(ctx); e != nil {
		return e
	}
	r.ClipperLikeBatchMS = milliseconds(start)
	if e = checkMutation(ctx, s, "benchclipbatchunique", paths); e != nil {
		return e
	}
	start = time.Now()
	for _, file := range m.Files[:count] {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(corpus, file.Path), []byte(originals[file.Path]+"\nbenchgitbatchunique\n"), 0600); e != nil {
			return e
		}
	}
	if e = n.SyncFS(); e != nil {
		return e
	}
	if e = s.WaitReady(ctx); e != nil {
		return e
	}
	r.GitLikeBatchMS = milliseconds(start)
	return checkMutation(ctx, s, "benchgitbatchunique", paths)
}

func checkMutation(ctx context.Context, s *service.SearchService, query string, paths []string) error {
	page, err := s.Search(ctx, query, s.Status().Scope, "", 50)
	if err != nil {
		return err
	}
	if len(page.Items) != len(paths) || page.HasMore {
		return fmt.Errorf("mutation %q not reflected in index", query)
	}
	for i, item := range page.Items {
		if item.Path != paths[i] {
			return fmt.Errorf("mutation path mismatch")
		}
	}
	return nil
}

// percentile uses nearest rank and leaves the original timing order intact.
func percentile(samples []float64, p float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	return sorted[max(0, min(len(sorted)-1, int(math.Ceil(p*float64(len(sorted))))-1))]
}
func milliseconds(start time.Time) float64 {
	return float64(time.Since(start)) / float64(time.Millisecond)
}

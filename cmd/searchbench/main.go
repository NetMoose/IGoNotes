// searchbench measures disposable, prepared corpora in a separate process from
// their generator. It never loads application configuration or starts a server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"IGoNotes/internal/searchfixture"
)

type Environment struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	CPU          string `json:"cpu"`
	CPUs         int    `json:"logical_cpus"`
	RAMBytes     uint64 `json:"ram_bytes,omitempty"`
	Go           string `json:"go"`
	SQLite       string `json:"sqlite"`
	SQLiteDriver string `json:"sqlite_driver"`
}
type Memory struct {
	Source        string `json:"source"`
	BaselineBytes uint64 `json:"baseline_bytes"`
	PeakBytes     uint64 `json:"peak_bytes"`
	DeltaBytes    uint64 `json:"delta_bytes"`
	Method        string `json:"method"`
}
type Disk struct {
	DatabaseBytes   int64            `json:"database_bytes"`
	WALBytes        int64            `json:"wal_bytes"`
	SHMBytes        int64            `json:"shm_bytes"`
	DBStatAvailable bool             `json:"dbstat_available"`
	DBStatError     string           `json:"dbstat_error,omitempty"`
	ContentBytes    int64            `json:"content_btree_bytes"`
	WordBytes       int64            `json:"word_shadow_btree_bytes"`
	TrigramBytes    int64            `json:"trigram_shadow_btree_bytes"`
	Btrees          map[string]int64 `json:"btree_bytes,omitempty"`
}
type QueryReport struct {
	Query             string    `json:"query"`
	Kind              string    `json:"kind"`
	ExpectedDocuments int       `json:"expected_documents"`
	FirstProcessMS    float64   `json:"first_process_call_ms"`
	FirstPageCount    int       `json:"first_page_count"`
	WarmMS            []float64 `json:"warm_first_page_ms"`
	WarmP50MS         float64   `json:"warm_p50_ms"`
	WarmP95MS         float64   `json:"warm_p95_ms"`
	FullPaginationMS  float64   `json:"full_pagination_ms"`
	OracleVerified    bool      `json:"oracle_verified"`
}
type Report struct {
	SchemaVersion              int                    `json:"schema_version"`
	CreatedUTC                 string                 `json:"created_utc"`
	RunDirectory               string                 `json:"run_directory"`
	Environment                Environment            `json:"environment"`
	Corpus                     searchfixture.Manifest `json:"corpus"`
	CacheDefinition            string                 `json:"cache_definition"`
	ProposedTargets            string                 `json:"proposed_targets"`
	TreeSetupMS                float64                `json:"tree_setup_ms"`
	StartupHashIndexMS         float64                `json:"startup_hash_index_ms"`
	Queries                    []QueryReport          `json:"queries"`
	UnchangedRefreshMS         float64                `json:"unchanged_refresh_ms"`
	UnchangedRevisionStable    bool                   `json:"unchanged_revision_stable"`
	SaveMS                     float64                `json:"save_ms"`
	SaveRevisionDelta          int64                  `json:"save_revision_delta"`
	ClipperLikeBatchMS         float64                `json:"clipper_like_save_batch_ms"`
	GitLikeBatchMS             float64                `json:"git_like_external_batch_hash_ms"`
	BatchCount                 int                    `json:"batch_count"`
	CancellationMS             float64                `json:"precanceled_query_ms"`
	CancellationObserved       bool                   `json:"cancellation_observed"`
	TimedCancellationMS        float64                `json:"timed_cancel_completion_ms"`
	TimedCancellationObserved  bool                   `json:"timed_cancellation_observed"`
	CompletedBeforeTimedCancel bool                   `json:"completed_before_timed_cancel"`
	Memory                     Memory                 `json:"memory"`
	DiskBeforeMutations        Disk                   `json:"disk_before_mutations"`
	Disk                       Disk                   `json:"disk_after_mutation_checks"`
	Notes                      []string               `json:"notes"`
}
type prepared struct {
	Version  int                    `json:"searchbench_fixture_version"`
	Manifest searchfixture.Manifest `json:"manifest"`
}

func main() {
	prepareRoot := flag.String("prepare", "", "create corpus and manifest in an existing empty absolute directory")
	runRoot := flag.String("run", "", "measure a directory created by a separate --prepare process")
	count := flag.Int("count", 1000, "ordinary note count for --prepare (acceptance profiles: 1000 and 5000)")
	seed := flag.Int64("seed", 42, "deterministic preparation seed")
	large := flag.Bool("large", false, "add a separate 10 MiB source during preparation")
	iterations := flag.Int("iterations", 10, "warm samples per query, at least ten")
	output := flag.String("output", "", "new JSON report path outside corpus; default stdout")
	timeout := flag.Duration("timeout", 45*time.Minute, "overall preparation or measurement deadline")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	ctx, deadline := context.WithTimeout(ctx, *timeout)
	defer deadline()
	if err := execute(ctx, *prepareRoot, *runRoot, *count, *seed, *large, *iterations, *output, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "searchbench:", err)
		os.Exit(1)
	}
}

func execute(ctx context.Context, prepareRoot, runRoot string, count int, seed int64, large bool, iterations int, output string, stdout io.Writer) error {
	if (prepareRoot == "") == (runRoot == "") {
		return fmt.Errorf("select exactly one of --prepare and --run")
	}
	if prepareRoot != "" {
		if output != "" {
			return fmt.Errorf("--output applies only to --run")
		}
		if err := prepare(ctx, prepareRoot, count, seed, large); err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]any{"prepared": prepareRoot, "count": count, "large": large, "seed": seed})
	}
	if output != "" {
		if !filepath.IsAbs(output) {
			return fmt.Errorf("--output must be absolute")
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(output))
		if err != nil {
			return err
		}
		output = filepath.Join(parent, filepath.Base(output))
		corpus, err := filepath.EvalSymlinks(filepath.Join(runRoot, "corpus"))
		if err != nil {
			return err
		}
		if inside(corpus, output) {
			return fmt.Errorf("report must be outside corpus")
		}
		if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("report destination must not exist")
		}
	}
	r, err := measure(ctx, runRoot, iterations)
	if err != nil {
		return err
	}
	writer := stdout
	if output != "" {
		f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer f.Close()
		writer = f
	}
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")
	return encoder.Encode(r)
}

func directory(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("directory must be absolute")
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("directory must be real, not a symlink")
	}
	return nil
}

func prepare(ctx context.Context, root string, count int, seed int64, large bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := directory(root); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("preparation root must be empty")
	}
	if count <= 0 {
		return fmt.Errorf("count must be positive")
	}
	corpus := filepath.Join(root, "corpus")
	if err := os.Mkdir(corpus, 0700); err != nil {
		return err
	}
	m, err := searchfixture.Generate(ctx, corpus, count, seed, large)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(root, "manifest.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	encodeErr := json.NewEncoder(f).Encode(prepared{Version: 1, Manifest: m})
	return errors.Join(encodeErr, f.Close())
}

func loadPrepared(root string) (searchfixture.Manifest, error) {
	if err := directory(root); err != nil {
		return searchfixture.Manifest{}, err
	}
	path := filepath.Join(root, "manifest.json")
	st, err := os.Lstat(path)
	if err != nil {
		return searchfixture.Manifest{}, err
	}
	if !st.Mode().IsRegular() {
		return searchfixture.Manifest{}, fmt.Errorf("manifest must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return searchfixture.Manifest{}, err
	}
	defer f.Close()
	var p prepared
	if err := json.NewDecoder(f).Decode(&p); err != nil {
		return p.Manifest, err
	}
	if p.Version != 1 || p.Manifest.Count < 1 || len(p.Manifest.Files) != p.Manifest.Count || len(p.Manifest.Queries) == 0 {
		return p.Manifest, fmt.Errorf("invalid prepared fixture manifest")
	}
	return p.Manifest, nil
}

func inside(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

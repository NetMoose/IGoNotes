package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Catch a runner that times queries without checking the real service against
// the independent fixture manifest, or counts warmups as measured iterations.
func TestPreparedProfileMeasuresRealSearch(t *testing.T) {
	root := t.TempDir()
	if err := prepare(t.Context(), root, 60, 42, false); err != nil {
		t.Fatal(err)
	}
	r, err := measure(t.Context(), root, 10)
	if err != nil {
		t.Fatal(err)
	}
	if r.Corpus.Count != 60 || r.Corpus.TotalBytes == 0 || r.Environment.SQLite == "" {
		t.Fatalf("missing corpus/environment: %+v", r)
	}
	if len(r.Queries) != 6 {
		t.Fatalf("queries: %+v", r.Queries)
	}
	for _, q := range r.Queries {
		if !q.OracleVerified || len(q.WarmMS) != 10 || q.WarmP95MS < q.WarmP50MS {
			t.Fatalf("bad query measurement: %+v", q)
		}
	}
	if !r.UnchangedRevisionStable || !r.CancellationObserved || r.SaveRevisionDelta != 1 || r.Memory.PeakBytes < r.Memory.BaselineBytes {
		t.Fatalf("missing lifecycle checks: %+v", r)
	}
	if !r.TimedCancellationObserved && !r.CompletedBeforeTimedCancel {
		t.Fatal("missing timed cancellation attempt")
	}
	// Mutations must be restored so another subprocess can use the same corpus.
	if err := verifyFiles(t.Context(), filepath.Join(root, "corpus"), r.Corpus); err != nil {
		t.Fatalf("runner changed prepared sources: %v", err)
	}
}

func TestPrepareRejectsNonemptyAndCanceledRoots(t *testing.T) {
	root := t.TempDir()
	keep := filepath.Join(root, "keep")
	if err := os.WriteFile(keep, []byte("precious"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(t.Context(), root, 20, 42, false); err == nil {
		t.Fatal("accepted nonempty root")
	}
	data, err := os.ReadFile(keep)
	if err != nil || string(data) != "precious" {
		t.Fatal("changed existing data")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	root = t.TempDir()
	if err := prepare(ctx, root, 20, 42, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("canceled preparation wrote files")
	}
	if _, err := measure(ctx, root, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled measure: %v", err)
	}
}

func TestRunRejectsTamperedCorpusAndTooFewSamples(t *testing.T) {
	root := t.TempDir()
	if err := prepare(t.Context(), root, 2, 42, false); err != nil {
		t.Fatal(err)
	}
	if _, err := measure(t.Context(), root, 9); err == nil {
		t.Fatal("accepted fewer than ten warm samples")
	}
	if err := os.WriteFile(filepath.Join(root, "corpus", "note-000000.md"), []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := measure(t.Context(), root, 10); err == nil {
		t.Fatal("accepted corrupt fixture")
	}
}

func TestPercentileNearestRank(t *testing.T) {
	samples := []float64{10, 1, 3, 5, 9, 2, 7, 4, 8, 6}
	if percentile(samples, .50) != 5 || percentile(samples, .95) != 10 {
		t.Fatal("incorrect nearest-rank percentiles")
	}
	if samples[0] != 10 {
		t.Fatal("percentile mutated timing samples")
	}
}

func TestRunRejectsWrongExpectedSourceRange(t *testing.T) {
	root := t.TempDir()
	if err := prepare(t.Context(), root, 2, 42, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "manifest.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var p prepared
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	p.Manifest.Queries[0].Matches[0].UTF16Start++
	data, err = json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := measure(t.Context(), root, 10); err == nil {
		t.Fatal("timed incorrect results instead of rejecting independent oracle mismatch")
	}
}

func TestOutputMustBeOutsideCorpus(t *testing.T) {
	root := t.TempDir()
	if err := prepare(t.Context(), root, 2, 42, false); err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{filepath.Join(root, "corpus"), filepath.Join(t.TempDir(), "alias")} {
		if filepath.Base(parent) == "alias" {
			if err := os.Symlink(filepath.Join(root, "corpus"), parent); err != nil {
				continue
			}
		}
		if err := execute(t.Context(), "", root, 0, 0, false, 10, filepath.Join(parent, "report.json"), io.Discard); err == nil {
			t.Fatal("accepted output in corpus")
		}
	}
}

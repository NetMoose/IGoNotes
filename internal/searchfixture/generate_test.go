package searchfixture_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"IGoNotes/internal/searchfixture"
)

// Catch missing files, corrupt hashes, and offsets measured after newline or
// Unicode normalization rather than against the exact generated source.
func TestGenerateManifest(t *testing.T) {
	dir := t.TempDir()
	m, err := searchfixture.Generate(context.Background(), dir, 100, 42, false)
	if err != nil {
		t.Fatal(err)
	}
	if m.Count != 100 || m.Seed != 42 || m.SmallCount != 95 || m.MediumCount != 4 || m.LongCount != 1 {
		t.Fatalf("bad manifest counts: %+v", m)
	}
	var total, largest int64
	for _, f := range m.Files {
		data, err := os.ReadFile(filepath.Join(dir, f.Path))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != f.SHA256 || int64(len(data)) != f.Bytes {
			t.Fatalf("bad hash/size: %s", f.Path)
		}
		if !strings.Contains(string(data), "\r\n") || !strings.Contains(string(data), "😀") {
			t.Fatalf("missing source cases: %s", f.Path)
		}
		total += f.Bytes
		largest = max(largest, f.Bytes)
		switch f.Class {
		case "small":
			if f.Bytes < 2<<10 || f.Bytes > 8<<10 {
				t.Fatal(f)
			}
		case "medium":
			if f.Bytes < 64<<10 || f.Bytes > 256<<10 {
				t.Fatal(f)
			}
		case "long":
			if f.Bytes < 512<<10 || f.Bytes > 2<<20 {
				t.Fatal(f)
			}
		default:
			t.Fatalf("unknown class %q", f.Class)
		}
	}
	if m.TotalBytes != total || m.MaxBytes != largest {
		t.Fatal("incorrect byte totals")
	}
	queries := map[string]int{}
	for _, q := range m.Queries {
		queries[q.Query] = len(q.Matches)
		for _, match := range q.Matches {
			data, err := os.ReadFile(filepath.Join(dir, match.Path))
			if err != nil {
				t.Fatal(err)
			}
			if string(data[match.ByteStart:match.ByteEnd]) != match.Text {
				t.Fatalf("bad source offset: %+v", match)
			}
			if len(utf16.Encode([]rune(string(data[:match.ByteStart])))) != match.UTF16Start || len(utf16.Encode([]rune(string(data[:match.ByteEnd])))) != match.UTF16End {
				t.Fatalf("bad UTF16 offset: %+v", match)
			}
		}
	}
	if queries["маяк"] != 100 || queries[`"rare://fixture/anchor"`] != 1 || queries[`"§§"`] != 6 || queries[`"λ"`] != 10 || queries[`маяк "rare://fixture/anchor"`] != 1 {
		t.Fatalf("missing known queries: %v", queries)
	}
}

func TestGenerateDeterministic(t *testing.T) {
	a, err := searchfixture.Generate(context.Background(), t.TempDir(), 7, 42, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := searchfixture.Generate(context.Background(), t.TempDir(), 7, 42, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same seed produced different manifest")
	}
	c, err := searchfixture.Generate(context.Background(), t.TempDir(), 7, 43, false)
	if err != nil {
		t.Fatal(err)
	}
	if a.Files[0].SHA256 == c.Files[0].SHA256 {
		t.Fatal("seed did not affect corpus")
	}
}

func TestGenerateLargeNote(t *testing.T) {
	m, err := searchfixture.Generate(context.Background(), t.TempDir(), 1, 42, true)
	if err != nil {
		t.Fatal(err)
	}
	if m.Count != 2 || m.LargeCount != 1 || m.MaxBytes != 10<<20 {
		t.Fatalf("bad large profile: %+v", m)
	}
}

func TestGenerateRejectsUnsafeInput(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "keep.md")
	if err := os.WriteFile(file, []byte("precious"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := searchfixture.Generate(context.Background(), dir, 1, 1, false); err == nil {
		t.Fatal("accepted nonempty directory")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "precious" {
		t.Fatal("modified preexisting file")
	}
	for _, count := range []int{0, -1} {
		if _, err := searchfixture.Generate(context.Background(), t.TempDir(), count, 1, false); err == nil {
			t.Fatal("accepted invalid count")
		}
	}
	if _, err := searchfixture.Generate(context.Background(), "", 1, 1, false); err == nil {
		t.Fatal("accepted implicit current directory")
	}
	if _, err := searchfixture.Generate(context.Background(), ".", 1, 1, false); err == nil {
		t.Fatal("accepted relative directory")
	}
	t.Run("symlink", func(t *testing.T) {
		target := t.TempDir()
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if _, err := searchfixture.Generate(context.Background(), link, 1, 1, false); err == nil {
			t.Fatal("accepted symlink directory")
		}
		entries, err := os.ReadDir(target)
		if err != nil || len(entries) != 0 {
			t.Fatal("wrote through symlink")
		}
	})
}

func TestGenerateCanceledBeforeWrites(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if _, err := searchfixture.Generate(ctx, dir, 10, 1, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("canceled generation wrote files")
	}
}

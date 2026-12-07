// Package searchfixture creates disposable, deterministic Markdown search corpora.
package searchfixture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

type Manifest struct {
	Seed        int64           `json:"seed"`
	Count       int             `json:"count"`
	SmallCount  int             `json:"small_count"`
	MediumCount int             `json:"medium_count"`
	LongCount   int             `json:"long_count"`
	LargeCount  int             `json:"large_count"`
	TotalBytes  int64           `json:"total_bytes"`
	MaxBytes    int64           `json:"max_bytes"`
	Files       []File          `json:"files"`
	Queries     []ExpectedQuery `json:"queries"`
}

type File struct {
	Path   string `json:"path"`
	Class  string `json:"class"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type ExpectedQuery struct {
	Query   string          `json:"query"`
	Kind    string          `json:"kind"`
	Matches []ExpectedMatch `json:"matches"`
}

// ExpectedMatch is the first source occurrence for a document. Byte offsets
// address the original file; UTF16 offsets address the editor's source buffer.
type ExpectedMatch struct {
	Path       string `json:"path"`
	Text       string `json:"text"`
	ByteStart  int    `json:"byte_start"`
	ByteEnd    int    `json:"byte_end"`
	UTF16Start int    `json:"utf16_start"`
	UTF16End   int    `json:"utf16_end"`
}

// Generate writes count notes, plus one exactly 10 MiB note when large is true.
// The caller must supply an existing empty absolute directory (normally a new
// temporary directory). No application config, database or user data is read.
// Every complete block of 100 notes has 95 small, 4 medium and 1 long note;
// partial blocks start with small notes. Files are UTF-8 with mixed LF/CRLF.
// On error, partial output remains in this disposable directory for inspection;
// callers should remove the directory, rather than retrying into it.
//
// Expected query occurrences are recorded as their reserved markers are written,
// independently of the search parser/matcher. Matches are in path order.
func Generate(ctx context.Context, directory string, count int, seed int64, large bool) (Manifest, error) {
	if err := ctx.Err(); err != nil {
		return Manifest{}, err
	}
	if count <= 0 {
		return Manifest{}, fmt.Errorf("fixture count must be positive")
	}
	if directory == "" || !filepath.IsAbs(directory) {
		return Manifest{}, fmt.Errorf("fixture directory must be absolute")
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return Manifest{}, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Manifest{}, fmt.Errorf("fixture directory must be a real directory")
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return Manifest{}, err
	}
	if len(entries) != 0 {
		return Manifest{}, fmt.Errorf("fixture directory must be empty")
	}
	m := Manifest{Seed: seed, Queries: []ExpectedQuery{
		{Query: "маяк", Kind: "frequent_word", Matches: []ExpectedMatch{}},
		{Query: `"rare://fixture/anchor"`, Kind: "rare_literal", Matches: []ExpectedMatch{}},
		{Query: `"§§"`, Kind: "short_literal", Matches: []ExpectedMatch{}},
		{Query: `"λ"`, Kind: "short_literal", Matches: []ExpectedMatch{}},
		{Query: `маяк "rare://fixture/anchor"`, Kind: "mixed", Matches: []ExpectedMatch{}},
		{Query: "fixtureabsentword", Kind: "no_match", Matches: []ExpectedMatch{}},
	}}
	rng := rand.New(rand.NewSource(seed))
	n := count
	if large {
		n++
	}
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return Manifest{}, err
		}
		class, low, high := "small", 2<<10, 8<<10
		switch {
		case i == count:
			class, low, high = "large", 10<<20, 10<<20
			m.LargeCount++
		case i%100 == 99:
			class, low, high = "long", 512<<10, 2<<20
			m.LongCount++
		case i%100 >= 95:
			class, low, high = "medium", 64<<10, 256<<10
			m.MediumCount++
		default:
			m.SmallCount++
		}
		size := low + rng.Intn(high-low+1)
		path := fmt.Sprintf("note-%06d.md", i)
		var b strings.Builder
		b.Grow(size)
		fmt.Fprintf(&b, "---\r\ntitle: 'Материал %d'\r\ntags: [notes, пример]\r\n---\r\n# Research 😀\r\n", i)
		marker := func(text string) ExpectedMatch {
			start := b.Len()
			units := len(utf16.Encode([]rune(b.String())))
			b.WriteString(text)
			match := ExpectedMatch{Path: path, Text: text, ByteStart: start, ByteEnd: b.Len(), UTF16Start: units, UTF16End: units + len(utf16.Encode([]rune(text)))}
			b.WriteString("\r\n")
			return match
		}
		common := marker("маяк")
		m.Queries[0].Matches = append(m.Queries[0].Matches, common)
		if i%17 == 0 {
			m.Queries[2].Matches = append(m.Queries[2].Matches, marker("§§"))
		}
		if i%11 == 0 {
			m.Queries[3].Matches = append(m.Queries[3].Matches, marker("λ"))
		}
		// Keep the rare marker near the end of one source, requiring a full scan.
		suffix := ""
		if i == count-1 {
			suffix = "rare://fixture/anchor\r\n"
		}
		limit := size - len(suffix)
		// Guarantee every document contains each source feature, then vary the
		// remaining material and its order with the seeded random stream.
		for _, line := range paragraphs {
			b.WriteString(line)
		}
		for b.Len() < limit {
			if err := ctx.Err(); err != nil {
				return Manifest{}, err
			}
			line := paragraphs[rng.Intn(len(paragraphs))]
			// Randomized readable rows mix recurring prose with distinct metadata;
			// this is neither pure random noise nor identical copied documents.
			if rng.Intn(4) == 0 {
				line = fmt.Sprintf("Item %d-%08x: observation %d; проверка данных.\r\n", i, rng.Uint32(), rng.Intn(10000))
			}
			if len(line) > limit-b.Len() {
				b.WriteString(strings.Repeat(" ", limit-b.Len()))
				break
			}
			b.WriteString(line)
		}
		if suffix != "" {
			m.Queries[1].Matches = append(m.Queries[1].Matches, marker("rare://fixture/anchor"))
			m.Queries[4].Matches = append(m.Queries[4].Matches, common)
		}
		if err := ctx.Err(); err != nil {
			return Manifest{}, err
		}
		// O_EXCL ensures an unexpected preexisting destination is never replaced.
		f, err := os.OpenFile(filepath.Join(directory, path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return Manifest{}, err
		}
		_, writeErr := f.WriteString(b.String())
		closeErr := f.Close()
		if writeErr != nil {
			return Manifest{}, writeErr
		}
		if closeErr != nil {
			return Manifest{}, closeErr
		}
		hash := sha256.Sum256([]byte(b.String()))
		m.Files = append(m.Files, File{Path: path, Class: class, Bytes: int64(b.Len()), SHA256: hex.EncodeToString(hash[:])})
		m.TotalBytes += int64(b.Len())
		m.MaxBytes = max(m.MaxBytes, int64(b.Len()))
		m.Count++
	}
	return m, nil
}

var paragraphs = []string{
	"Заметки о путешествии: лес, озеро и вечерний свет. План маршрута обновляется по наблюдениям.\r\n",
	"The service stores a journal, validates input and tracks changes during background work.\n",
	"```go\nfunc square(n int) int { return n * n } // пример кода\n```\n",
	"- [ ] Проверить результат\r\n- [x] Record an experiment and compare measurements\r\n",
	"Reference: https://example.test/docs/search?q=notes&lang=ru#source\n",
	"| Metric | Значение |\n| --- | --- |\n| latency | 12 ms |\n",
	"Unicode pairs: Ё ё; Σ σ ς; I i İ ı; composed é and decomposed é; astral 𐐀 𐐨.\r\n",
	"--- !!! ... ::: /// \\ [ ] { } ( ) < > # + - = * _ ~ `\n",
	"## Наблюдения\nПовторяемый эксперимент помогает оценить точность поиска и время ответа.\n",
}

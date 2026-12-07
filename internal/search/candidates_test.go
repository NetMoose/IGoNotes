package search

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"unicode"

	_ "modernc.org/sqlite"
)

func TestCandidates(t *testing.T) {
	for _, tt := range []struct{ input, words, trigrams string }{
		{`OR cat`, `"OR" AND "cat"`, ``},
		{`кот "a\"b" "::"`, ``, `"a""b"`},
		{`"abc%_"`, ``, `"abc%_"`},
		{`"i" İstanbul`, ``, `"stanbul"`},
		{`café "Σσσ" "я"`, ``, `"caf"`},
		{`cat "café"`, `"cat"`, `"caf"`},
		{`база`, `"база"`, ``},
		{`настройка`, ``, `"йка"`},
	} {
		q, err := Parse(tt.input)
		if err != nil {
			t.Fatal(err)
		}
		w, tr := q.Candidates()
		if w != tt.words || tr != tt.trigrams {
			t.Errorf("%q got %q,%q want %q,%q", tt.input, w, tr, tt.words, tt.trigrams)
		}
	}
}

// Real FTS5 indexes exercise candidate implication rather than reimplementing
// their tokenization/folding in a test. Every full-scan hit must survive both
// candidate restrictions; final verification then removes their false positives.
func TestCandidatesDifferentialSQLite(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, statement := range []string{`CREATE VIRTUAL TABLE words USING fts5(body, tokenize='unicode61 remove_diacritics 0')`, `CREATE VIRTUAL TABLE trigrams USING fts5(body, tokenize='trigram')`} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	corpus := []string{"cat CAT concatenate cat-cat cat_cat", "😀\r\nКОТ котик ёлка ЕЛКА", "a\"b %_ :: OR NOT NEAR", "İ i I ı", "Σ σ ς", "café cafe\u0301 CAFÉ", "K K k ſ S s", "\ue000cat\ue000", "abc\x00def", "foo-bar", "\u1885cat", "cat\u1886", "cat\u19da", "<script>alert(1)</script>"}
	// All Unicode lowercase preimages of supported candidate alphabet characters
	// expose discrepancies even when the query itself contains only ASCII/Russian.
	alphabet := "abcdefghijklmnopqrstuvwxyzабвгдеёжзийклмнопрстуфхцчшщъыьэюя"
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r > 127 && strings.ContainsRune(alphabet, unicode.ToLower(fold(r))) {
			corpus = append(corpus, string(r), "a"+string(r)+"b", string(r)+"cat", "cat"+string(r))
		}
	}
	for i, body := range corpus {
		for _, table := range []string{"words", "trigrams"} {
			if _, err = db.Exec("INSERT INTO "+table+"(rowid,body) VALUES(?,?)", i+1, body); err != nil {
				t.Fatal(err)
			}
		}
	}
	queries := []string{`cat`, `кот`, `ёлка`, `елка`, `"::"`, `"%_"`, `"a\"b"`, `"foo-bar"`, `"<script>"`, `"abc"`, `"abc" "def"`, `OR NOT`, `"İ"`, `i`, `"Σ"`, `"café"`, `"\u0000"`, `"😀"`}
	for _, r := range alphabet {
		queries = append(queries, string(r), `"a`+string(r)+`b"`)
	}
	for _, input := range queries {
		t.Run(input, func(t *testing.T) {
			q, err := Parse(input)
			if err != nil {
				t.Fatal(err)
			}
			w, tr := q.Candidates()
			for i, body := range corpus {
				_, ok, err := q.Find(context.Background(), body)
				if err != nil {
					t.Fatal(err)
				}
				if !ok {
					continue
				}
				for _, filter := range []struct{ table, expression string }{{"words", w}, {"trigrams", tr}} {
					if filter.expression == "" {
						continue
					}
					var count int
					err = db.QueryRow(fmt.Sprintf("SELECT count(*) FROM %s WHERE rowid=? AND %s MATCH ?", filter.table, filter.table), i+1, filter.expression).Scan(&count)
					if err != nil || count != 1 {
						t.Fatalf("false negative: query=%q body=%q candidate=%q count=%d err=%v", input, body, filter.expression, count, err)
					}
				}
			}
		})
	}
}

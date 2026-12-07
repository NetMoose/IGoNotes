// Package search defines the query grammar and final source-text matcher.
package search

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrInvalidQuery = errors.New("invalid search query")

const (
	MaxQueryRunes = 4096
	MaxClauses    = 32
	snippetRunes  = 320
)

type Range struct {
	From int `json:"from"`
	To   int `json:"to"`
}
type Clause struct {
	Text    string
	Literal bool
}
type Query struct{ Clauses []Clause }
type Match struct {
	First      Range
	Snippet    string
	Highlights []Range
}

// Parse accepts words and quoted literal substrings. Punctuation outside quotes
// separates words; words such as OR are ordinary clauses, never FTS operators.
func Parse(input string) (Query, error) {
	if !utf8.ValidString(input) || utf8.RuneCountInString(input) > MaxQueryRunes {
		return Query{}, ErrInvalidQuery
	}
	runes := []rune(input)
	var q Query
	for i := 0; i < len(runes); {
		var clause Clause
		switch {
		case runes[i] == '"':
			i++
			var b strings.Builder
			closed := false
			for i < len(runes) {
				r := runes[i]
				i++
				if r == '"' {
					closed = true
					break
				}
				if r == '\\' && i < len(runes) && (runes[i] == '"' || runes[i] == '\\') {
					r = runes[i]
					i++
				}
				b.WriteRune(r)
			}
			if !closed || b.Len() == 0 {
				return Query{}, ErrInvalidQuery
			}
			clause = Clause{Text: b.String(), Literal: true}
		case wordRune(runes[i]):
			start := i
			for i < len(runes) && wordRune(runes[i]) {
				i++
			}
			clause.Text = string(runes[start:i])
		default:
			i++
			continue
		}
		q.Clauses = append(q.Clauses, clause)
		if len(q.Clauses) > MaxClauses {
			return Query{}, ErrInvalidQuery
		}
	}
	return q, nil
}

// unicode61's default token categories are letters, numbers and private use.
// Newer Unicode case/category differences only affect the final matcher; the
// candidate planner must conservatively avoid unproved FTS restrictions.
func wordRune(r rune) bool {
	// Unicode reclassified these Mongolian letters as marks after unicode61's
	// Unicode 6.1 tables. Preserve their historical token membership.
	return r == '\u1885' || r == '\u1886' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Co, r)
}

// Find verifies every clause and retains only its first occurrence. Source
// offsets are UTF-16 code units, including original CRLF characters. The only
// additional occurrences collected are in the bounded snippet.
func (q Query) Find(ctx context.Context, source string) (Match, bool, error) {
	if err := ctx.Err(); err != nil {
		return Match{}, false, err
	}
	if len(q.Clauses) == 0 {
		return Match{}, false, nil
	}
	text := []rune(source)
	firstStart, firstEnd := len(text), 0
	for _, clause := range q.Clauses {
		start, end, err := firstOccurrence(ctx, text, clause)
		if err != nil {
			return Match{}, false, err
		}
		if start < 0 {
			return Match{}, false, nil
		}
		if start < firstStart || (start == firstStart && end > firstEnd) {
			firstStart, firstEnd = start, end
		}
	}
	start := max(0, firstStart-80)
	end := min(len(text), start+snippetRunes)
	m := Match{First: Range{utf16Length(text[:firstStart]), utf16Length(text[:firstEnd])}, Snippet: string(text[start:end])}
	// Re-scan only the snippet. Include a small margin so a word cut at the
	// snippet edge is never mistaken for a full source word.
	occupied := make([]bool, end-start)
	for _, clause := range q.Clauses {
		err := occurrences(ctx, text[start:end], clause, func(a, b int) bool {
			if !clause.Literal && ((a == 0 && start > 0 && wordRune(text[start-1])) || (b == end-start && end < len(text) && wordRune(text[end]))) {
				return false
			}
			for i := a; i < b; i++ {
				occupied[i] = true
			}
			return false
		})
		if err != nil {
			return Match{}, false, err
		}
	}
	// A long literal may exceed the snippet. Highlight its visible portion.
	for i := firstStart; i < min(firstEnd, end); i++ {
		occupied[i-start] = true
	}
	for i := 0; i < len(occupied); {
		if !occupied[i] {
			i++
			continue
		}
		a := i
		for i < len(occupied) && occupied[i] {
			i++
		}
		m.Highlights = append(m.Highlights, Range{utf16Length(text[start : start+a]), utf16Length(text[start : start+i])})
	}
	return m, true, nil
}

func utf16Length(text []rune) int {
	n := len(text)
	for _, r := range text {
		if r > 0xffff {
			n++
		}
	}
	return n
}
func firstOccurrence(ctx context.Context, text []rune, clause Clause) (int, int, error) {
	start, end := -1, 0
	err := occurrences(ctx, text, clause, func(a, b int) bool { start, end = a, b; return true })
	return start, end, err
}

// occurrences uses linear KMP for literals, avoiding quadratic scans on long
// repetitive articles; words are checked only at complete token boundaries.
func occurrences(ctx context.Context, text []rune, clause Clause, visit func(int, int) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	needle := []rune(clause.Text)
	if len(needle) == 0 {
		return nil
	}
	for i := range needle {
		needle[i] = fold(needle[i])
	}
	if !clause.Literal {
		for i := 0; i < len(text); {
			if i&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			if !wordRune(text[i]) {
				i++
				continue
			}
			a := i
			equal := true
			for i < len(text) && wordRune(text[i]) {
				if i&1023 == 0 {
					if err := ctx.Err(); err != nil {
						return err
					}
				}
				if i-a >= len(needle) || fold(text[i]) != needle[i-a] {
					equal = false
				}
				i++
			}
			if equal && i-a == len(needle) && visit(a, i) {
				return nil
			}
		}
		return nil
	}
	prefix := make([]int, len(needle))
	for i, j := 1, 0; i < len(needle); i++ {
		for j > 0 && needle[i] != needle[j] {
			j = prefix[j-1]
		}
		if needle[i] == needle[j] {
			j++
		}
		prefix[i] = j
	}
	for i, j := 0, 0; i < len(text); i++ {
		if i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		r := fold(text[i])
		for j > 0 && r != needle[j] {
			j = prefix[j-1]
		}
		if r == needle[j] {
			j++
		}
		if j == len(needle) {
			if visit(i+1-j, i+1) {
				return nil
			}
			j = prefix[j-1]
		}
	}
	return nil
}

// Candidates returns internally quoted AND expressions for the word and
// trigram indexes. Empty expressions impose no restriction. Only the tested
// ASCII/basic Russian folding subset is accelerated. Historic Cyrillic case
// variants added after SQLite's Unicode tables require conservative fallback.
// A compatible stretch of at least three runes may still narrow candidates;
// final source matching always verifies the complete clause and boundaries.
func (q Query) Candidates() (words string, trigrams string) {
	var wordClauses, literalClauses []string
	quote := func(text string) string { return `"` + strings.ReplaceAll(text, `"`, `""`) + `"` }
	for _, clause := range q.Clauses {
		text := []rune(clause.Text)
		longestStart, longestEnd, runStart := 0, 0, 0
		for i, r := range text {
			if !candidateRune(r) {
				runStart = i + 1
				continue
			}
			if i+1-runStart > longestEnd-longestStart {
				longestStart, longestEnd = runStart, i+1
			}
		}
		if !clause.Literal && len(text) > 0 && longestEnd-longestStart == len(text) {
			wordClauses = append(wordClauses, quote(clause.Text))
			continue
		}
		if longestEnd-longestStart >= 3 {
			literalClauses = append(literalClauses, quote(string(text[longestStart:longestEnd])))
		}
	}
	return strings.Join(wordClauses, " AND "), strings.Join(literalClauses, " AND ")
}

func candidateRune(r rune) bool {
	if (r >= 32 && r <= 126) || (r >= 'А' && r <= 'я') || r == 'Ё' || r == 'ё' {
		return !strings.ContainsRune("вдостъ", unicode.ToLower(r))
	}
	return false
}

// fold selects one representative of Unicode simple case equivalence. Unlike
// lowercase alone this equates final sigma, long s and historical Cyrillic;
// it does not strip accents, normalize text or equate Turkish dotted I with i.
func fold(r rune) rune {
	representative := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		if next < representative {
			representative = next
		}
	}
	return representative
}

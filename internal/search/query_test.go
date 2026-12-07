package search

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		input string
		want  []Clause
	}{
		{"  ", nil}, {`foo-bar_% OR NOT NEAR`, []Clause{{"foo", false}, {"bar", false}, {"OR", false}, {"NOT", false}, {"NEAR", false}}},
		{`Привет "a  b" "::"`, []Clause{{"Привет", false}, {"a  b", true}, {"::", true}}},
		{`"a\"b\\c\n"`, []Clause{{"a\"b\\c\\n", true}}},
	} {
		t.Run(tt.input, func(t *testing.T) {
			q, err := Parse(tt.input)
			if err != nil || !reflect.DeepEqual(q.Clauses, tt.want) {
				t.Fatalf("got %#v, %v; want %#v", q, err, tt.want)
			}
		})
	}
	for _, input := range []string{`""`, `"abc`, strings.Repeat("я", 4097), strings.Repeat("a ", 33)} {
		if _, err := Parse(input); !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("%q: %v", input, err)
		}
	}
}

func TestFind(t *testing.T) {
	for _, tt := range []struct {
		query, body string
		ok          bool
		first       Range
	}{
		{"cat", "concatenate cat cats", true, Range{12, 15}},
		{"cat", "\u1885cat cat\u1886", false, Range{}},
		{"кот", "котик КОТ", true, Range{6, 9}},
		{"елка", "ёлка", false, Range{}},
		{`"cat"`, "concatenate", true, Range{3, 6}},
		{`"a  b"`, "a b", false, Range{}},
		{`"%_"`, "x%_y", true, Range{1, 3}},
		{`beta "alpha"`, "😀\r\nALPHA beta", true, Range{4, 9}},
		{`"a" "abc"`, "abc", true, Range{0, 3}},
		{`cat dog`, "cat", false, Range{}},
		{`cafe`, "café", false, Range{}},
		{"σ", "ς", true, Range{0, 1}},
		{"s", "ſ", true, Range{0, 1}},
		{"i", "İ", false, Range{}},
		{"в", "\u1c80", true, Range{0, 1}},
		{`"é"`, "e\u0301", false, Range{}},
		{`"x\ny"`, "x\ny", false, Range{}},
		{`"\n"`, "\\n", true, Range{0, 2}},
		{"", "anything", false, Range{}},
	} {
		t.Run(tt.query+tt.body, func(t *testing.T) {
			q, err := Parse(tt.query)
			if err != nil {
				t.Fatal(err)
			}
			m, ok, err := q.Find(context.Background(), tt.body)
			if err != nil || ok != tt.ok || (ok && m.First != tt.first) {
				t.Fatalf("got %+v,%v,%v; want %+v,%v", m, ok, err, tt.first, tt.ok)
			}
		})
	}
}

func TestSnippetBoundedAndPlain(t *testing.T) {
	q, _ := Parse(`"<script>"`)
	body := strings.Repeat("😀", 1000) + "<script>" + strings.Repeat("a", 10000)
	m, ok, err := q.Find(context.Background(), body)
	if err != nil || !ok {
		t.Fatalf("%v,%v", ok, err)
	}
	if len([]rune(m.Snippet)) > 320 || !strings.Contains(m.Snippet, "<script>") || len(m.Highlights) == 0 {
		t.Fatalf("bad snippet %+v", m)
	}
	if !reflect.DeepEqual(m.Highlights, []Range{{160, 168}}) {
		t.Fatalf("UTF-16 snippet highlights: %+v", m.Highlights)
	}
	if m.First != (Range{2000, 2008}) {
		t.Fatal(m.First)
	}
}

func TestFindCancellation(t *testing.T) {
	q, _ := Parse("absent")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := q.Find(ctx, strings.Repeat("word ", 100000))
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestParserLimitsInclusive(t *testing.T) {
	for _, input := range []string{strings.Repeat("я", MaxQueryRunes), strings.Repeat("a ", MaxClauses)} {
		if _, err := Parse(input); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRepeatedMatchesAndLongLiteralStayBounded(t *testing.T) {
	for _, query := range []string{`"a"`, `"` + strings.Repeat("a", 1000) + `"`} {
		q, err := Parse(query)
		if err != nil {
			t.Fatal(err)
		}
		m, ok, err := q.Find(context.Background(), strings.Repeat("a", 1000000))
		if err != nil || !ok || len([]rune(m.Snippet)) != snippetRunes || len(m.Highlights) != 1 {
			t.Fatalf("bounded match: %+v %v %v", m, ok, err)
		}
		if m.Highlights[0] != (Range{0, snippetRunes}) {
			t.Fatal(m.Highlights)
		}
	}
}

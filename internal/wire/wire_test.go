package wire

import (
	"strings"
	"testing"
)

// TestEscapeKeepsToTheCharsetAndReadsBack: each text, a query of spaces and runes or a doc id of folders, escapes to
// characters of Charset alone and reads back the same.
func TestEscapeKeepsToTheCharsetAndReadsBack(t *testing.T) {
	for _, s := range []string{"", "ui plugins", "docs/spec/ui-plugins-DRAFT-2026-12-02.md", "café §8 \"quoted\" & <b>",
		"a+b%c", "tab\there", "\x00\xff"} {
		e := Escape(s)
		for _, c := range e {
			if !strings.ContainsRune(Charset, c) {
				t.Errorf("Escape(%q) = %q holds %q, outside the charset", s, e, c)
			}
		}
		if back, ok := Unescape(e); !ok || back != s {
			t.Errorf("Unescape(Escape(%q)) = %q, %v", s, back, ok)
		}
	}
	for _, bad := range []string{"%", "%4", "%zz", "a b", "a;b", "a\nb"} {
		if _, ok := Unescape(bad); ok {
			t.Errorf("Unescape(%q) read a text that Escape cannot write", bad)
		}
	}
}

// TestALineHoldsADocAndItsLinks: a doc's line reads back as the same doc, and a tab or a line break in a field never
// splits it.
func TestALineHoldsADocAndItsLinks(t *testing.T) {
	d := Doc{ID: "r/a.md", Title: "A\ttitle\nwith breaks", Repo: "r", Kind: "spec", Status: "Status: draft", Changed: "2026-12-01",
		Links: []int{0, 35, 1295}}
	got, ok := ParseLine(d.Line())
	if !ok || got.ID != d.ID || got.Title != "A title with breaks" || len(got.Links) != 3 || got.Links[2] != 1295 {
		t.Fatalf("ParseLine(Line()) = %+v, %v", got, ok)
	}
	if _, ok := ParseLine("only\tthree\tfields"); ok {
		t.Error("a line of three fields parsed")
	}
	if _, ok := ParseLine("a\tb\tc\td\te\tf\tzz,-1"); ok {
		t.Error("a negative link parsed")
	}
}

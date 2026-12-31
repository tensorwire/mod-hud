// Package corpus writes a made-up tree of docs for the tests: several repos and kinds, links by path and by file name,
// headings, tables, code blocks, a log folder that the graph does not draw, and a few docs that test the bounds (a doc
// past the read's bound, a large table, a large code block and a long line). Each word of it is made up, so a test
// needs no real docs. The same n writes the same tree.
package corpus

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tensorwire/hud/internal/docs"
)

// root is one root of the corpus: its name, its repo, its folder below the corpus, and its kind.
type root struct {
	name, repo, dir, kind string
	graph                 bool
}

var roots = []root{
	{"alpha-spec", "alpha", "alpha/docs/spec", "spec", true},
	{"alpha-plans", "alpha", "alpha/docs/plans", "plan", true},
	{"alpha-logs", "alpha", "alpha/docs/sessions", "log", false},
	{"beta", "beta", "beta/design", "design", true},
	{"gamma", "gamma", "gamma/docs", "doc", true},
	{"delta", "delta", "delta/legal", "legal", true},
	{"eps", "eps", "eps/research", "research", true},
}

// Big names the docs that test the bounds. Each is in the root gamma.
const (
	BigDoc   = "gamma/big-notes.md"      // past wire.MaxText
	BigTable = "gamma/big-table.md"      // one table past a chunk
	BigCode  = "gamma/big-code.md"       // one code block past a chunk
	LongLine = "gamma/long-line.md"      // one line past a chunk
	Linked   = "gamma/linked-page.md"    // links by path, by name, to a part, out of the index, and to a file that is not Markdown
	Hidden   = "gamma/.hidden/secret.md" // in a hidden folder: never listed, never read
	LeftOut  = "gamma/vendor/lib.md"     // in a left-out folder: never listed, never read
)

// Write writes about n docs under dir, and answers the config that names their roots.
func Write(dir string, n int) (docs.Config, error) {
	var c docs.Config
	for _, r := range roots {
		if err := os.MkdirAll(filepath.Join(dir, r.dir), 0o755); err != nil {
			return c, err
		}
		g := r.graph
		c.Roots = append(c.Roots, docs.Root{Name: r.name, Repo: r.repo, Path: filepath.Join(dir, r.dir), Kind: r.kind, Graph: &g})
	}
	name := func(k int) (root, string) {
		r := roots[k%len(roots)]
		return r, fmt.Sprintf("topic-%04d.md", k)
	}
	for k := 0; k < n; k++ {
		r, file := name(k)
		var b strings.Builder
		fmt.Fprintf(&b, "# Topic %d of the %s repo\n\nStatus: a draft for review, number %d.\n\n", k, r.repo, k)
		for s := 1; s <= 3; s++ {
			fmt.Fprintf(&b, "## %d. Part %d\n\nThis part says what part %d of topic %d holds. ", s, s, s, k)
			for j := 1; j <= 3; j++ { // links by file name, which the index finds in any root
				_, other := name((k*7 + j*13 + s) % n)
				fmt.Fprintf(&b, "See %s. ", other)
			}
			b.WriteString("\n\n| Field | Value |\n|---|---|\n| one | 1 |\n| two | 2 |\n\n```\nsample line\n```\n\n")
		}
		if err := os.WriteFile(filepath.Join(dir, r.dir, file), []byte(b.String()), 0o644); err != nil {
			return c, err
		}
	}
	gamma := filepath.Join(dir, "gamma", "docs")
	big := func(id, text string) error { // id is a doc id of the root gamma
		return os.WriteFile(filepath.Join(gamma, filepath.FromSlash(strings.TrimPrefix(id, "gamma/"))), []byte(text), 0o644)
	}
	var notes strings.Builder
	notes.WriteString("# Big notes\n\n")
	for i := 0; notes.Len() < 400<<10; i++ {
		fmt.Fprintf(&notes, "## Note %d\n\nA long note with plain words, line %d of the big doc.\n\n", i, i)
	}
	var table strings.Builder
	table.WriteString("# A big table\n\n| Row | Words |\n|---|---|\n")
	for i := 0; table.Len() < 12<<10; i++ {
		fmt.Fprintf(&table, "| %d | the words of row %d |\n", i, i)
	}
	var code strings.Builder
	code.WriteString("# A big code block\n\n```go\n")
	for i := 0; code.Len() < 12<<10; i++ {
		fmt.Fprintf(&code, "x%d := %d // line %d\n", i, i, i)
	}
	code.WriteString("```\n\nAfter the code.\n")
	linked := "# A linked page\n\n" +
		"- [the first topic](topic-0004.md)\n" +
		"- [a spec by its path](../../alpha/docs/spec/topic-0000.md)\n" +
		"- [a part of a topic](topic-0011.md#part-2)\n" +
		"- [a doc by its name alone](topic-0001.md)\n" +
		"- [a file that is not markdown](notes.txt)\n" +
		"- [no such doc](missing-page.md)\n"
	for _, w := range []struct{ rel, text string }{
		{BigDoc, notes.String()}, {BigTable, table.String()}, {BigCode, code.String()},
		{LongLine, "# A long line\n\n" + strings.Repeat("é words ", 9000) + "\n"}, {Linked, linked},
	} {
		if err := big(w.rel, w.text); err != nil {
			return c, err
		}
	}
	// a hidden folder and a left-out folder, which the index never lists
	for _, id := range []string{Hidden, LeftOut} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(gamma, strings.TrimPrefix(id, "gamma/"))), 0o755); err != nil {
			return c, err
		}
		if err := big(id, "# Not listed\n"); err != nil {
			return c, err
		}
	}
	return c, nil
}

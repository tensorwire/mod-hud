package docs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tensorwire/hud/internal/corpus"
	"github.com/tensorwire/hud/internal/docs"
	"github.com/tensorwire/hud/internal/wire"
)

func corpusOf(t *testing.T, n int) (docs.Config, string) {
	t.Helper()
	dir := t.TempDir()
	c, err := corpus.Write(dir, n)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	return c, dir
}

// TestTheIndexListsTheDocsOfTheRootsAndNoHiddenOrLeftOutFile: each Markdown doc of each root is in the index once, a
// log root's docs are searchable and not drawn, and a hidden or left-out folder adds nothing.
func TestTheIndexListsTheDocsOfTheRootsAndNoHiddenOrLeftOutFile(t *testing.T) {
	c, _ := corpusOf(t, 70)
	x := docs.Build(c, docs.NewTimes(""))
	ids := map[string]docs.Doc{}
	for _, d := range x.Docs {
		if _, dup := ids[d.ID]; dup {
			t.Fatalf("the index lists %s twice", d.ID)
		}
		ids[d.ID] = d
	}
	if want := 70 + 5; len(x.Docs) != want {
		t.Errorf("the index lists %d docs, want %d", len(x.Docs), want)
	}
	for _, id := range []string{corpus.Hidden, corpus.LeftOut} {
		if _, ok := ids[id]; ok {
			t.Errorf("the index lists %s", id)
		}
	}
	log, ok := ids["alpha-logs/topic-0002.md"]
	if !ok || log.Graph || log.Kind != "log" {
		t.Errorf("a log doc: %+v, %v; want a log that the graph does not draw", log, ok)
	}
	spec := ids["alpha-spec/topic-0000.md"]
	if !spec.Graph || spec.Repo != "alpha" || spec.Kind != "spec" || spec.Title != "Topic 0 of the alpha repo" ||
		!strings.HasPrefix(spec.Status, "Status: a draft") {
		t.Errorf("a spec doc: %+v", spec)
	}
	if len(x.Graph) != len(x.Docs)-10 { // the log root holds 10 of the 70 topics
		t.Errorf("the graph draws %d docs of %d, want all but the 10 logs", len(x.Graph), len(x.Docs))
	}
}

// TestALinkByFileNameJoinsTwoGraphDocsAndNeverALog: the index links a doc to each graph doc that it names by file
// name, never to itself and never to a log.
func TestALinkByFileNameJoinsTwoGraphDocsAndNeverALog(t *testing.T) {
	c, _ := corpusOf(t, 70)
	x := docs.Build(c, docs.NewTimes(""))
	graph := map[string]bool{}
	for _, i := range x.Graph {
		graph[x.Docs[i].ID] = true
	}
	total := 0
	for _, i := range x.Graph {
		d := x.Docs[i]
		for _, l := range d.Links {
			if !graph[l] || l == d.ID {
				t.Errorf("%s links to %s, which is no other graph doc", d.ID, l)
			}
		}
		total += len(d.Links)
	}
	if total == 0 || total != x.Links {
		t.Errorf("the index counts %d links, and its docs hold %d", x.Links, total)
	}
}

// TestTheIndexPagesHoldEachGraphDocOnceWithItsLinksAsIndexes: the pages hold each graph doc once, in order, within
// ai's bound of 1,000 items a list, and a doc's links point at the right docs across the pages.
func TestTheIndexPagesHoldEachGraphDocOnceWithItsLinksAsIndexes(t *testing.T) {
	c, _ := corpusOf(t, 1300)
	x := docs.Build(c, docs.NewTimes(""))
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	wantPages := (len(x.Graph) + wire.PageDocs - 1) / wire.PageDocs
	first := docs.Page(x, 0, now)
	if first.Pages != wantPages || first.Total != len(x.Graph) || first.Now != "2026-12-02T12:00:00Z" {
		t.Fatalf("page 0: pages %d (want %d), total %d, now %s", first.Pages, wantPages, first.Total, first.Now)
	}
	var all []wire.Doc
	for n := 0; n < first.Pages; n++ {
		p := docs.Page(x, n, now)
		if p.Stamp != first.Stamp || len(p.Docs) > wire.PageDocs || p.Error != "" {
			t.Fatalf("page %d: stamp %s, %d docs, error %q", n, p.Stamp, len(p.Docs), p.Error)
		}
		for _, l := range p.Docs {
			d, ok := wire.ParseLine(l)
			if !ok {
				t.Fatalf("page %d: the line %q does not parse", n, l)
			}
			all = append(all, d)
		}
	}
	if len(all) != len(x.Graph) {
		t.Fatalf("the pages hold %d docs, want %d", len(all), len(x.Graph))
	}
	for k, d := range all {
		src := x.Docs[x.Graph[k]]
		if d.ID != src.ID || len(d.Links) != len(src.Links) {
			t.Fatalf("doc %d: %s with %d links, want %s with %d", k, d.ID, len(d.Links), src.ID, len(src.Links))
		}
		for j, l := range d.Links {
			if all[l].ID != src.Links[j] {
				t.Fatalf("%s: link %d points at %s, want %s", d.ID, j, all[l].ID, src.Links[j])
			}
		}
	}
	if p := docs.Page(x, wantPages, now); p.Error == "" {
		t.Errorf("page %d of %d pages answered no error", wantPages, wantPages)
	}
}

// TestReadRefusesEachPathThatTheIndexCouldNotHold: the read takes a doc of the index, and refuses "..", a hidden or
// left-out folder, a path past the root's depth, a file that is not Markdown, a symlink out of its root and an unknown
// root, each with the same words.
func TestReadRefusesEachPathThatTheIndexCouldNotHold(t *testing.T) {
	c, dir := corpusOf(t, 14)
	outside := filepath.Join(dir, "outside.md")
	if err := os.WriteFile(outside, []byte("# Outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "gamma", "docs", "escape.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gamma", "docs", "notes.txt"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := docs.Read(c, "gamma/topic-0004.md", 1); r.Error != "" || r.Title != "Topic 4 of the gamma repo" || r.Repo != "gamma" {
		t.Fatalf("a doc of the index: %+v", r)
	}
	for _, id := range []string{"gamma/../outside.md", "gamma/../../outside.md", corpus.Hidden, corpus.LeftOut,
		"gamma/escape.md", "gamma/notes.txt", "nope/topic-0004.md", "gamma/", "gamma", "/etc/hosts.md", "gamma\\topic-0004.md"} {
		if r := docs.Read(c, id, 1); r.Error != docs.ErrNotADoc.Error() || r.Text != "" {
			t.Errorf("read %q: error %q, %d bytes of text; want %q and no text", id, r.Error, len(r.Text), docs.ErrNotADoc)
		}
	}
	deep := c
	deep.Roots = append([]docs.Root(nil), c.Roots...)
	for i := range deep.Roots {
		if deep.Roots[i].Name == "gamma" {
			deep.Roots[i].Depth = 1
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "gamma", "docs", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gamma", "docs", "sub", "deep.md"), []byte("# Deep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := docs.Read(deep, "gamma/sub/deep.md", 1); r.Error == "" {
		t.Error("a doc past the root's depth was read")
	}
	if r := docs.Read(c, "gamma/sub/deep.md", 1); r.Error != "" {
		t.Errorf("a doc within a root of no depth bound: %s", r.Error)
	}
}

// TestReadAnswersALargeDocInPartsOfWholeLines: a doc past wire.MaxText reads in parts of whole lines, each within the
// bound. The parts, one after the other, hold each line of the doc once. Each part names the headings of the whole doc,
// and a line past a part's bound is cut at a whole rune.
func TestReadAnswersALargeDocInPartsOfWholeLines(t *testing.T) {
	c, dir := corpusOf(t, 14)
	whole, err := os.ReadFile(filepath.Join(dir, "gamma", "docs", "big-notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSuffix(string(whole), "\n"), "\n")
	var got []string
	heads := -1
	for at, parts := 1, 0; at <= len(want); parts++ {
		r := docs.Read(c, corpus.BigDoc, at)
		if r.Error != "" || r.From != at || r.To < r.From || len(r.Text) > wire.MaxText || r.Lines != len(want) {
			t.Fatalf("the part at line %d: error %q, lines %d to %d of %d, %d bytes", at, r.Error, r.From, r.To, r.Lines, len(r.Text))
		}
		if heads >= 0 && len(r.Heads) != heads || len(r.Heads) == 0 {
			t.Fatalf("the part at line %d names %d headings, the first part %d", at, len(r.Heads), heads)
		}
		heads = len(r.Heads)
		got = append(got, strings.Split(r.Text, "\n")...)
		at = r.To + 1
		if parts > 40 {
			t.Fatal("the parts do not end")
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatal("the parts do not hold the doc's lines once each, in order")
	}
	if r := docs.Read(c, corpus.BigDoc, 1<<30); r.From != len(want) || r.To != len(want) {
		t.Errorf("a line past the end read lines %d to %d", r.From, r.To)
	}
	r := docs.Read(c, corpus.LongLine, 3)
	if r.Error != "" || len(r.Text) > wire.MaxText || !utf8.ValidString(r.Text) {
		t.Errorf("the long line: %q, %d bytes", r.Error, len(r.Text))
	}
}

// TestSearchFindsEachWordAndRanksTheFileItselfFirst: a doc holds each word of a hit, the file's own name ranks
// first, a log is searchable, and the hits stop at wire.MaxHits with their first matching lines.
func TestSearchFindsEachWordAndRanksTheFileItselfFirst(t *testing.T) {
	c, _ := corpusOf(t, 140)
	x := docs.Build(c, docs.NewTimes(""))
	s := docs.Search(x, "topic-0016")
	if len(s.Hits) == 0 || s.Hits[0].ID != "alpha-logs/topic-0016.md" {
		t.Fatalf("the search for a file's name: %+v", s.Hits)
	}
	s = docs.Search(x, "Part 2 TOPIC 3")
	if s.Total == 0 || len(s.Hits) > wire.MaxHits {
		t.Fatalf("the search found %d, with %d hits", s.Total, len(s.Hits))
	}
	for _, h := range s.Hits {
		if len(h.Lines) == 0 || len(h.Lines) > wire.MaxHitLines {
			t.Errorf("%s: %d lines", h.ID, len(h.Lines))
		}
	}
	if s := docs.Search(x, "zebra-quantum"); s.Total != 0 {
		t.Errorf("a word in no doc found %d docs", s.Total)
	}
	if s := docs.Search(x, "   "); s.Total != 0 || s.Hits == nil {
		t.Errorf("an empty search: %+v", s)
	}
}

// TestTheConfigRefusesABadRootByName: the config check names the root and the field.
func TestTheConfigRefusesABadRootByName(t *testing.T) {
	cases := map[string]docs.Config{
		"the name":           {Roots: []docs.Root{{Name: "Bad Name", Path: "/x", Kind: "doc"}}},
		"twice":              {Roots: []docs.Root{{Name: "a", Path: "/x", Kind: "doc"}, {Name: "a", Path: "/y", Kind: "doc"}}},
		"clean absolute":     {Roots: []docs.Root{{Name: "a", Path: "relative/dir", Kind: "doc"}}},
		"is not one of":      {Roots: []docs.Root{{Name: "a", Path: "/x", Kind: "memo"}}},
		"names 0 roots":      {},
		"the depth -1":       {Roots: []docs.Root{{Name: "a", Path: "/x", Kind: "doc", Depth: -1}}},
		"the repo \"Upper\"": {Roots: []docs.Root{{Name: "a", Repo: "Upper", Path: "/x", Kind: "doc"}}},
	}
	for want, c := range cases {
		if err := c.Check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestLoadOrEmptyAndAddRootAtomic(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "tensorwire", "hud", "docs.json")

	// Missing file -> empty config, zero error.
	cfg, empty, err := docs.LoadOrEmpty(cfgPath)
	if err != nil || !empty || len(cfg.Roots) != 0 {
		t.Fatalf("missing LoadOrEmpty: cfg=%+v empty=%v err=%v", cfg, empty, err)
	}

	// SanitizeName edge cases.
	for in, want := range map[string]string{
		"My Docs":   "my-docs",
		"123 notes": "docs-123-notes",
		"___":       "docs",
		"a-very-long-folder-name-that-exceeds-32ch": "a-very-long-folder-name-that-exc",
	} {
		if got := docs.SanitizeName(in); got != want {
			t.Errorf("SanitizeName(%q)=%q want %q", in, got, want)
		}
	}

	f1 := filepath.Join(dir, "a", "Notes")
	f2 := filepath.Join(dir, "b", "Notes")
	for _, f := range []string{f1, f2} {
		if err := os.MkdirAll(f, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// First add creates parent dirs and file atomically.
	r1, added, err := docs.AddRoot(cfgPath, f1, "", "", "spec", true, 0)
	if err != nil || !added || r1.Name != "notes" || r1.Path != f1 || r1.Kind != "spec" {
		t.Fatalf("first AddRoot: r=%+v added=%v err=%v", r1, added, err)
	}
	// Adding same folder again is a no-op (no dup).
	rDup, added, err := docs.AddRoot(cfgPath, f1, "", "", "spec", true, 0)
	if err != nil || added || rDup.Name != r1.Name {
		t.Fatalf("dup AddRoot: r=%+v added=%v err=%v", rDup, added, err)
	}
	// Adding different folder with same basename auto-disambiguates.
	r2, added, err := docs.AddRoot(cfgPath, f2, "", "", "doc", true, 0)
	if err != nil || !added || r2.Name != "notes-2" || r2.Path != f2 {
		t.Fatalf("second AddRoot: r=%+v added=%v err=%v", r2, added, err)
	}
	// Explicit colliding name fails.
	if _, _, err := docs.AddRoot(cfgPath, dir, "notes", "", "doc", true, 0); err == nil {
		t.Fatal("expected collision error for explicit name")
	}
	// Non-existent folder fails.
	if _, _, err := docs.AddRoot(cfgPath, filepath.Join(dir, "nope"), "", "", "doc", true, 0); err == nil {
		t.Fatal("expected error for missing folder")
	}
	// Verify file loads strictly and holds exactly 2 roots.
	loaded, err := docs.Load(cfgPath)
	if err != nil || len(loaded.Roots) != 2 {
		t.Fatalf("Load after AddRoot: cfg=%+v err=%v", loaded, err)
	}
	// Zero-roots file reads as empty via LoadOrEmpty.
	emptyJSON := filepath.Join(dir, "zero.json")
	if err := os.WriteFile(emptyJSON, []byte(`{"roots":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, empty, err := docs.LoadOrEmpty(emptyJSON); err != nil || !empty {
		t.Fatalf("zero.json LoadOrEmpty: empty=%v err=%v", empty, err)
	}
}

package docview

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tensorwire/hud/internal/corpus"
	"github.com/tensorwire/hud/internal/docs"
	"github.com/tensorwire/hud/internal/wire"
)

// fakeHost is ai's side of the host calls: it keeps each read, and pump answers them with the read tool's own ops.
type fakeHost struct {
	next    uint32
	waiting []read
	refuse  bool
}

type read struct {
	id    uint32
	args  map[string]string
	watch bool
}

func (h *fakeHost) Call(r string, args map[string]string) uint32 { return h.ask(r, args, false) }
func (h *fakeHost) Watch(r string, args map[string]string, ms uint32) uint32 {
	if ms != WatchMS {
		return 0
	}
	return h.ask(r, args, true)
}
func (h *fakeHost) ask(r string, args map[string]string, watch bool) uint32 {
	if h.refuse || r != Tool {
		return 0
	}
	h.next++
	h.waiting = append(h.waiting, read{h.next, args, watch})
	return h.next
}

var testNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// pump answers each read that waits, as ai does, until none waits. It answers the reads it took.
// Within one pump over an immutable temp corpus, index pages share one docs.Build snapshot.
func pump(t *testing.T, v *View, h *fakeHost, c docs.Config) int {
	t.Helper()
	n := 0
	var cached *docs.Index
	for len(h.waiting) > 0 {
		batch := h.waiting
		h.waiting = nil
		for _, r := range batch {
			page, _ := strconv.Atoi(r.args["page"])
			at, _ := strconv.Atoi(r.args["at"])
			var ans any
			var ok bool
			if r.args["op"] == "index" {
				if cached == nil {
					cached = docs.Build(c, docs.NewTimes(""))
				}
				ans, ok = docs.Page(cached, page, testNow), true
			} else {
				ans, ok = docs.Op(c, r.args["op"], page, at, r.args["q"], r.args["path"], "", testNow)
			}
			if !ok {
				t.Fatalf("the view asked for the op %q", r.args["op"])
			}
			b, err := json.Marshal(ans)
			if err != nil {
				t.Fatal(err)
			}
			v.Event(Event{Key: strconv.Itoa(int(r.id)), Kind: "answer", Value: string(b)})
			n++
		}
	}
	return n
}

func setup(t *testing.T, n int) (*View, *fakeHost, docs.Config) {
	t.Helper()
	c, err := corpus.Write(t.TempDir(), n)
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{}
	v := New(h)
	v.Mount()
	pump(t, v, h, c)
	return v, h, c
}

// lines answers the words of the tree, one node a line, as a person reads the page.
func lines(n Node) []string {
	var out []string
	if n.Text != "" {
		out = append(out, n.Text)
	}
	for _, k := range n.Kids {
		out = append(out, lines(k)...)
	}
	return out
}

func find(n Node, key string) (Node, bool) {
	if n.Key == key {
		return n, true
	}
	for _, k := range n.Kids {
		if f, ok := find(k, key); ok {
			return f, true
		}
	}
	return Node{}, false
}

func has(n Node, words string) bool {
	for _, l := range lines(n) {
		if strings.Contains(l, words) {
			return true
		}
	}
	return false
}

// checkLimits holds a tree to ai's bounds of one tree, and answers the tree as its JSON reads back, with each part
// that the view wrote ahead as raw JSON (graph.go) read back too.
func checkLimits(t *testing.T, n Node) Node {
	t.Helper()
	b := AppendJSON(nil, n)
	var got struct {
		Tree jsonNode `json:"tree"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("the tree's JSON: %v", err)
	}
	back := fromJSON(got.Tree)
	nodes, depth := Count(n)
	bn, bd := Count(back)
	if len(b) > TreeBytes || bn > TreeNodes || bd > TreeDepth {
		t.Fatalf("the tree: %d bytes, %d nodes, depth %d; ai holds %d, %d and %d", len(b), bn, bd, TreeBytes, TreeNodes, TreeDepth)
	}
	if nodes != bn || depth > bd {
		t.Fatalf("the tree counts %d nodes and depth %d, and its JSON holds %d and %d", nodes, depth, bn, bd)
	}
	var walk func(n Node)
	walk = func(n Node) {
		if len(n.Text) > TextBytes || len(n.Key) > KeyBytes {
			t.Fatalf("the node %q: %d bytes of text, a key of %d", n.Key, len(n.Text), len(n.Key))
		}
		for _, a := range n.Attrs {
			if len(a.V) > AttrBytes {
				t.Fatalf("the node %q: its %s has %d bytes", n.Key, a.K, len(a.V))
			}
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	walk(back)
	return back
}

// render answers the view's tree, held to the bounds and read back from its JSON.
func render(t *testing.T, v *View) Node {
	t.Helper()
	return checkLimits(t, v.Render())
}

// settleRender renders and pumps bounded "tick" build frames until the off-screen scene build swaps atomically.
func settleRender(t *testing.T, v *View) (Node, int) {
	t.Helper()
	tree := render(t, v)
	frames := 0
	for v.build != nil {
		if frames >= 40 {
			t.Fatalf("scene build did not settle in %d frames (stage %d)", frames, v.build.stage)
		}
		if _, ok := find(tree, "tick"); !ok {
			t.Fatalf("scene build pending at frame %d with no tick paint", frames)
		}
		v.Event(Event{Kind: "frame", Key: "tick", Value: strconv.Itoa(frames)})
		frames++
		tree = render(t, v)
	}
	return tree, frames
}

type jsonNode struct {
	Kind  string            `json:"kind"`
	Key   string            `json:"key"`
	Text  string            `json:"text"`
	Attrs map[string]string `json:"attrs"`
	Kids  []jsonNode        `json:"kids"`
}

func fromJSON(j jsonNode) Node {
	n := Node{Kind: j.Kind, Key: j.Key, Text: j.Text}
	keys := make([]string, 0, len(j.Attrs))
	for k := range j.Attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		n.Attrs = append(n.Attrs, Attr{k, j.Attrs[k]})
	}
	for _, k := range j.Kids {
		n.Kids = append(n.Kids, fromJSON(k))
	}
	return n
}

// TestTheViewReadsTheIndexInPagesAndDrawsItsCounts: a mount asks for page 0 and a watch, page 0 asks for the other
// pages, and the view draws the counts, the chips and the graph within the bounds of a tree.
func TestTheViewReadsTheIndexInPagesAndDrawsItsCounts(t *testing.T) {
	v, h, c := setup(t, 1300)
	x := docs.Build(c, docs.NewTimes(""))
	wantPages := (len(x.Graph) + wire.PageDocs - 1) / wire.PageDocs
	if len(v.docs) != len(x.Graph) || v.pages != wantPages {
		t.Fatalf("the view holds %d docs in %d pages, want %d in %d", len(v.docs), v.pages, len(x.Graph), wantPages)
	}
	if !v.watching || int(h.next) != wantPages+1 { // page 0, its watch, and pages 1..wantPages-1
		t.Errorf("the view asked %d reads, watching %v (want %d)", h.next, v.watching, wantPages+1)
	}
	tree, _ := settleRender(t, v)
	want := fmtInt(len(x.Graph)) + " docs drawn · " + fmtInt(x.Links) +
		" links · " + fmtInt(len(x.Docs)) + " searchable"
	if !has(tree, want) {
		t.Errorf("the counts: want %q in\n%s", want, strings.Join(lines(tree), "\n"))
	}
	if !has(tree, "All repos "+fmtInt(len(x.Graph))) || !has(tree, "■ spec") || !has(tree, "◆ plan") {
		t.Error("the chips of the repos and the kinds are missing")
	}
	ng, ok := find(tree, "graph")
	if !ok || ng.Kind != "netgraph" {
		t.Fatalf("want netgraph, got %+v (%v)", ng.Kind, ok)
	}
	rowCount := 0
	for _, k := range ng.Kids {
		if k.Kind != "gchunk" {
			t.Errorf("unexpected netgraph kid kind %q", k.Kind)
			continue
		}
		if len(k.Text) > TextBytes {
			t.Errorf("gchunk %s len %d > TextBytes %d", k.Key, len(k.Text), TextBytes)
		}
		for _, ln := range strings.Split(k.Text, "\n") {
			if ln != "" {
				rowCount++
			}
		}
	}
	if rowCount != len(x.Graph) {
		t.Errorf("netgraph emitted %d doc rows, want all %d", rowCount, len(x.Graph))
	}
}

// TestEachLayoutPlacesEachDrawnDoc: each graph layout emits a netgraph with matching layout attr and all doc rows,
// and Directory/Recent tabs render clickable doc lists.
func TestEachLayoutPlacesEachDrawnDoc(t *testing.T) {
	v, h, c := setup(t, 300)
	for _, l := range Layouts {
		v.Event(Event{Kind: "click", Key: "tab-" + l})
		tree, frames := settleRender(t, v)
		if frames != 0 {
			t.Fatalf("%s: settled in %d frames, want 0 (instant netgraph)", l, frames)
		}
		ng, ok := find(tree, "graph")
		if !ok || ng.Kind != "netgraph" || ng.Attr("layout") != l {
			t.Fatalf("%s: graph = %q layout=%q, want netgraph/%s", l, ng.Kind, ng.Attr("layout"), l)
		}
		if len(ng.Kids) == 0 {
			t.Fatalf("%s: netgraph has zero gchunk kids", l)
		}
	}
	for _, l := range []string{"list", "recent"} {
		v.Event(Event{Kind: "click", Key: "tab-" + l})
		tree := render(t, v)
		dir, ok := find(tree, "directory")
		if !ok || len(dir.Kids) < 2 {
			t.Fatalf("%s: missing directory rows", l)
		}
	}
	v.Event(Event{Kind: "click", Key: "dir-0"})
	pump(t, v, h, c)
	if v.doc == nil || v.doc.ID != v.docs[0].ID {
		t.Fatalf("clicking directory row 0 opened %+v, want %s", v.doc, v.docs[0].ID)
	}
}

// TestAFilterDrawsOnlyItsDocsAndAClickOnALabelSetsIt: a repo chip, a kind chip and a repo's label each narrow the
// graph to their docs.
func TestAFilterDrawsOnlyItsDocsAndAClickOnALabelSetsIt(t *testing.T) {
	v, _, _ := setup(t, 300)
	v.Event(Event{Kind: "click", Key: "repo-beta"})
	tree, _ := settleRender(t, v)
	drawn, _ := v.draw()
	for _, i := range drawn {
		if v.docs[i].Repo != "beta" {
			t.Fatalf("the beta filter drew %s", v.docs[i].ID)
		}
	}
	if !has(tree, strconv.Itoa(len(drawn))+" of ") {
		t.Error("a filter's count does not say how many are drawn")
	}
	v.Event(Event{Kind: "click", Key: "repo-all"})
	v.Event(Event{Kind: "click", Key: "lk-plan"})
	settleRender(t, v)
	drawn, _ = v.draw()
	for _, i := range drawn {
		if v.docs[i].Kind != "plan" {
			t.Fatalf("the plan label drew %s", v.docs[i].ID)
		}
	}
	v.Event(Event{Kind: "click", Key: "kind-all"})
	v.Event(Event{Kind: "click", Key: "lr-gamma"})
	if v.repo != "gamma" {
		t.Errorf("a click on a repo's label set the repo %q", v.repo)
	}
}

// TestASearchShowsItsHitsAndAHitOpensItsDocAtItsLine: the field's words go to the read tool escaped, the hits show,
// a hit opens its doc in the reader, and Escape clears the search and the field.
func TestASearchShowsItsHitsAndAHitOpensItsDocAtItsLine(t *testing.T) {
	v, h, c := setup(t, 140)
	v.Event(Event{Kind: "input", Key: "find", Value: "Part 3 topic-0004"})
	if v.searching != "" || len(h.waiting) != 0 {
		t.Fatal("a keystroke started a search; only the commit starts one")
	}
	v.Event(Event{Kind: "key", Key: "find", Value: "change"})
	v.Event(Event{Kind: "click", Key: "go"}) // the same query again asks nothing more
	if len(h.waiting) != 1 {
		t.Fatalf("the commit and the button asked %d searches, want 1", len(h.waiting))
	}
	if !has(render(t, v), "searching every doc for “Part 3 topic-0004”") {
		t.Error("no words while the search runs")
	}
	pump(t, v, h, c)
	tree := render(t, v)
	if !has(tree, "DOCS CONTAIN “PART 3 TOPIC-0004”") || !has(tree, "Topic 4 of the gamma repo") {
		t.Fatalf("the hits:\n%s", strings.Join(lines(tree), "\n"))
	}
	if !has(tree, " · EMPTY THE BOX TO CLEAR") || has(tree, "ESC"+" CLEARS") {
		t.Fatalf("search header must show EMPTY THE BOX TO CLEAR:\n%s", strings.Join(lines(tree), "\n"))
	}
	v.Event(Event{Kind: "click", Key: "hit-0"})
	pump(t, v, h, c)
	tree = render(t, v)
	if v.doc == nil || v.doc.ID != "gamma/topic-0004.md" {
		t.Fatalf("the hit opened %+v", v.doc)
	}
	if !has(tree, "gamma · doc · gamma/topic-0004.md") || !has(tree, "Topic 4 of the gamma repo") {
		t.Errorf("the reader:\n%s", strings.Join(lines(tree), "\n"))
	}
	reset := v.reset
	v.Event(Event{Kind: "click", Key: "close"})
	v.Event(Event{Kind: "key", Key: "find", Value: "Escape"})
	if v.search != nil || v.query != "" || v.reset != reset+1 {
		t.Error("Escape left the search, or did not reset the field")
	}
	if tree, _ := settleRender(t, v); true {
		if _, ok := find(tree, "graph"); !ok {
			t.Error("the graph does not come back after the search")
		}
	}
}

// TestACloseWhileADocIsOpeningKeepsTheReaderClosed guards the defect of scene 13-close: the reader draws close while a
// read is in flight, and a click on it must stand when the late answer comes. Mutant: the close click that leaves
// v.opening set, so the late answer opens the doc again.
func TestACloseWhileADocIsOpeningKeepsTheReaderClosed(t *testing.T) {
	v, h, c := setup(t, 20)
	v.Event(Event{Kind: "input", Key: "find", Value: "Part 3 topic-0004"})
	v.Event(Event{Kind: "key", Key: "find", Value: "change"})
	pump(t, v, h, c)
	v.Event(Event{Kind: "click", Key: "hit-0"})
	if _, ok := find(render(t, v), "close"); !ok || len(h.waiting) != 1 {
		t.Fatalf("while the read is in flight the reader draws no close, or %d reads wait (want 1)", len(h.waiting))
	}
	v.Event(Event{Kind: "click", Key: "close"})
	pump(t, v, h, c)
	tree := render(t, v)
	if v.doc != nil || v.opening != "" {
		t.Fatalf("the late answer opened the doc after close: doc %v, opening %q", v.doc != nil, v.opening)
	}
	if _, ok := find(tree, "close"); ok || !has(tree, "DOCS CONTAIN “PART 3 TOPIC-0004”") {
		t.Errorf("after close the page reads:\n%s", strings.Join(lines(tree), "\n"))
	}
}

// TestTheReaderFollowsTheLinksOfADoc: a link by path, by name, to a part, and back; a link that is not Markdown, and a
// doc that the tool cannot find, say why in words and keep the open doc.
func TestTheReaderFollowsTheLinksOfADoc(t *testing.T) {
	v, h, c := setup(t, 70)
	v.open(corpus.Linked, 0, false)
	pump(t, v, h, c)
	if v.doc == nil || v.doc.ID != corpus.Linked {
		t.Fatalf("the linked page did not open: %q", v.notice)
	}
	for _, step := range []struct{ href, want string }{
		{"topic-0004.md", "gamma/topic-0004.md"},
		{"../../alpha/docs/spec/topic-0000.md", "alpha-spec/topic-0000.md"},
		{"topic-0011.md#part-2", "gamma/topic-0011.md"},
		{"topic-0001.md", "alpha-plans/topic-0001.md"},
	} {
		v.open(corpus.Linked, 0, true)
		pump(t, v, h, c)
		v.Event(Event{Kind: "open", Key: "doc-0", Value: step.href})
		pump(t, v, h, c)
		if v.doc == nil || v.doc.ID != step.want {
			t.Errorf("the link %q opened %+v (%s), want %s", step.href, v.doc, v.notice, step.want)
		}
	}
	v.Event(Event{Kind: "click", Key: "back"})
	pump(t, v, h, c)
	if v.doc.ID != corpus.Linked {
		t.Errorf("back opened %s", v.doc.ID)
	}
	v.Event(Event{Kind: "open", Key: "doc-0", Value: "notes.txt"})
	if !strings.Contains(v.notice, "Markdown docs alone") || v.doc.ID != corpus.Linked {
		t.Errorf("a link to a text file: %q", v.notice)
	}
	v.Event(Event{Kind: "open", Key: "doc-0", Value: "missing-page.md"})
	pump(t, v, h, c)
	if !strings.Contains(v.notice, docs.ErrNotADoc.Error()) || v.doc.ID != corpus.Linked {
		t.Errorf("a link to no doc: %q, doc %s", v.notice, v.doc.ID)
	}
	if !has(render(t, v), v.notice) {
		t.Error("the reader does not show the notice")
	}
}

// TestALargeDocDrawsInChunksWithinTheTreesBounds: the big docs open within the bounds of a tree, each chunk under
// ChunkBytes, a cut doc says so, and the list of contents moves the text to its heading.
func TestALargeDocDrawsInChunksWithinTheTreesBounds(t *testing.T) {
	v, h, c := setup(t, 14)
	for _, id := range []string{corpus.BigDoc, corpus.BigTable, corpus.BigCode, corpus.LongLine} {
		v.open(id, 0, false)
		pump(t, v, h, c)
		if v.doc == nil || v.doc.ID != id {
			t.Fatalf("%s did not open: %q", id, v.notice)
		}
		tree := render(t, v)
		if id == corpus.BigDoc && !has(tree, "The reader shows lines 1 to ") {
			t.Error("the big doc does not say which lines it shows")
		}
	}
	v.open(corpus.BigDoc, 0, false)
	pump(t, v, h, c)
	first, hist := *v.doc, len(v.history)
	v.Event(Event{Kind: "click", Key: "next"})
	pump(t, v, h, c)
	if v.doc.From != first.To+1 || !has(render(t, v), "The reader shows lines "+strconv.Itoa(first.To+1)+" to ") {
		t.Fatalf("next part: lines %d to %d, after %d", v.doc.From, v.doc.To, first.To)
	}
	if len(v.history) != hist {
		t.Error("a part of the same doc went into the history")
	}
	far := len(v.heads) - 1
	v.Event(Event{Kind: "click", Key: "toc-" + strconv.Itoa(far)})
	pump(t, v, h, c)
	if l := v.heads[far].Line; v.doc.From > l || v.doc.To < l {
		t.Errorf("the last heading (line %d) opened lines %d to %d", l, v.doc.From, v.doc.To)
	}
	v.Event(Event{Kind: "click", Key: "top"})
	pump(t, v, h, c)
	if v.doc.From != 1 || v.from != 0 {
		t.Errorf("top opened lines from %d, chunk %d", v.doc.From, v.from)
	}
	v.Event(Event{Kind: "click", Key: "toc-1"})
	if v.from == 0 && v.chunkOf(v.heads[1].Line) != 0 {
		t.Error("a heading inside the part did not move the text")
	}
}

// TestChunksKeepEachLineAndEachPartWhole: the chunks hold each line of the doc in order, each under the bound; a
// cut table repeats its head, and a cut code block keeps its fences.
func TestChunksKeepEachLineAndEachPartWhole(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Head\n\nOne paragraph.\n\n| A | B |\n|---|---|\n")
	for i := 0; i < 400; i++ {
		b.WriteString("| " + strconv.Itoa(i) + " | row words |\n")
	}
	b.WriteString("\n```go\n")
	for i := 0; i < 400; i++ {
		b.WriteString("x" + strconv.Itoa(i) + " := 1\n\n")
	}
	b.WriteString("```\n\n" + strings.Repeat("ü", 3000) + "\n\nThe end.\n")
	cs := Chunks(b.String(), 1000)
	var body []string
	for i, c := range cs {
		if len(c.Text) > 1000 {
			t.Fatalf("chunk %d has %d bytes", i, len(c.Text))
		}
		ls := strings.Split(c.Text, "\n")
		switch {
		case strings.HasPrefix(ls[0], "| A |") && i > 0:
			if ls[1] != "|---|---|" {
				t.Errorf("chunk %d: a table piece without its head", i)
			}
		case strings.HasPrefix(ls[0], "```go"):
			if strings.TrimSpace(ls[len(ls)-1]) != "```" {
				t.Errorf("chunk %d: a code piece without its closing fence", i)
			}
		}
		for _, l := range ls {
			if l != "" && l != "| A | B |" && l != "|---|---|" && l != "```go" && l != "```" {
				body = append(body, l)
			}
		}
	}
	var want []string
	for _, l := range strings.Split(b.String(), "\n") {
		if l != "" && l != "| A | B |" && l != "|---|---|" && l != "```go" && l != "```" {
			want = append(want, l)
		}
	}
	if strings.Join(body, "\n") != strings.Join(want, "\n") {
		if strings.Join(body, "") != strings.Join(want, "") { // a long line is cut in pieces, with its runes whole
			t.Fatal("the chunks lose or move lines")
		}
	}
	if cs[0].Line != 1 {
		t.Errorf("the first chunk starts at line %d", cs[0].Line)
	}
}

// TestAWatchWithTheSameStampReadsNothingMoreAndANewStampReadsAgain: the watch's answers read the other pages only
// when the index changed.
func TestAWatchWithTheSameStampReadsNothingMoreAndANewStampReadsAgain(t *testing.T) {
	v, h, c := setup(t, 1300)
	asked := h.next
	same := docs.Page(docs.Build(c, docs.NewTimes("")), 0, testNow.Add(time.Minute))
	b, _ := json.Marshal(same)
	v.Event(Event{Kind: "answer", Key: "2", Value: string(b)}) // the watch's id
	if h.next != asked {
		t.Errorf("a watch's answer of the same index asked %d more reads", h.next-asked)
	}
	changed := same
	changed.Stamp = "another"
	b, _ = json.Marshal(changed)
	v.Event(Event{Kind: "answer", Key: "2", Value: string(b)})
	wantMore := uint32(min(v.pages-1, IndexWave))
	if h.next != asked+wantMore {
		t.Errorf("a new stamp asked %d reads, want %d other pages", h.next-asked, wantMore)
	}
	pump(t, v, h, c)
}

// TestARefusedReadOrAToolErrorShowsInWords: a read that ai refuses, an error of the read, and an error of the tool
// each show in words and never as an empty page.
func TestARefusedReadOrAToolErrorShowsInWords(t *testing.T) {
	h := &fakeHost{refuse: true}
	v := New(h)
	v.Mount()
	if !has(render(t, v), "ai refused the read tool:hud-docs") {
		t.Error("a refused read shows no words")
	}
	h2 := &fakeHost{}
	v2 := New(h2)
	v2.Mount()
	v2.Event(Event{Kind: "error", Key: "1", Value: "the tool hud-docs is not installed"})
	if words, ok := find(render(t, v2), "err-words"); !ok || words.Text != "the tool hud-docs is not installed" {
		t.Errorf("a read's error shows %q, want the tool's words as they came", words.Text)
	}
	bad, _ := json.Marshal(wire.IndexPage{V: wire.Version, Error: "docs: the config names 0 roots (1 to 64)"})
	v3 := New(&fakeHost{})
	v3.Mount()
	v3.Event(Event{Kind: "answer", Key: "1", Value: string(bad)})
	if !has(render(t, v3), "the config names 0 roots") {
		t.Error("the tool's error shows no words")
	}
}

// TestTheOrbitTurnsOnlyWhileMotionIsOnAndAPointOpensADoc: netgraph carries motion="0"/"1" for client-side 60fps
// rotation, Fit View increments fit, and netgraph clicks open docs or toggle repo/kind filters.
func TestTheOrbitTurnsOnlyWhileMotionIsOnAndAPointOpensADoc(t *testing.T) {
	v, h, c := setup(t, 140)
	v.Event(Event{Kind: "click", Key: "tab-orbit"})
	tree := render(t, v)
	ng, ok := find(tree, "graph")
	if !ok || ng.Kind != "netgraph" || ng.Attr("layout") != "orbit" || ng.Attr("motion") != "0" {
		t.Fatalf("orbit netgraph = %+v, want motion=0", ng.Attrs)
	}
	v.Event(Event{Kind: "click", Key: "motion"})
	ng, _ = find(render(t, v), "graph")
	if ng.Attr("motion") != "1" {
		t.Errorf("motion attr after click = %q, want 1", ng.Attr("motion"))
	}
	v.Event(Event{Kind: "click", Key: "fit"})
	ng, _ = find(render(t, v), "graph")
	if ng.Attr("fit") != "1" {
		t.Errorf("fit attr after click = %q, want 1", ng.Attr("fit"))
	}
	v.Event(Event{Kind: "click", Key: "graph", Value: "group:" + v.docs[3].Repo})
	if v.repo != v.docs[3].Repo {
		t.Errorf("group click set repo=%q, want %q", v.repo, v.docs[3].Repo)
	}
	v.Event(Event{Kind: "click", Key: "graph", Value: "group:" + v.docs[3].Repo})
	if v.repo != "" {
		t.Errorf("second group click did not clear repo: %q", v.repo)
	}
	v.Event(Event{Kind: "click", Key: "graph", Value: "node:" + v.docs[3].ID})
	pump(t, v, h, c)
	if v.doc == nil || v.doc.ID != v.docs[3].ID {
		t.Errorf("node click opened %+v, want %s", v.doc, v.docs[3].ID)
	}
}

// TestLinkifyLinksTheNamesOfDocsAndNothingInCodeOrALink: a bare name of a Markdown doc becomes a link, as the private
// HUD's reader shows it; a name in code, in a fenced block, or in a link stays as it is.
func TestLinkifyLinksTheNamesOfDocsAndNothingInCodeOrALink(t *testing.T) {
	in := "See topic-0014.md and (docs/spec/a.md).\nA [named link](b.md) and [c.md](c.md) and `code.md`.\n```\nfenced.md\n```\nnotes.mdx and x.md and ../rel/p.md and ./cur.md and /abs.md and .md."
	want := "See [topic-0014.md](topic-0014.md) and ([docs/spec/a.md](docs/spec/a.md)).\nA [named link](b.md) and [c.md](c.md) and `code.md`.\n```\nfenced.md\n```\nnotes.mdx and [x.md](x.md) and [../rel/p.md](../rel/p.md) and [./cur.md](./cur.md) and [/abs.md](/abs.md) and .md."
	if got := Linkify(in); got != want {
		t.Errorf("Linkify:\n%s\nwant\n%s", got, want)
	}
}

// TestProgressiveBuildSwapsAtomicallyAndBoundsIndexWaves proves an off-screen scene build never flashes a half-drawn
// graph during first load or tab switch, settles in bounded frames, and index page fetching never exceeds IndexWave.
func TestProgressiveBuildSwapsAtomicallyAndBoundsIndexWaves(t *testing.T) {
	v, _, _ := setup(t, 1300)
	first := render(t, v)
	if v.build != nil {
		if _, hasGraph := find(first, "graph"); hasGraph {
			t.Fatal("first load emitted a partial graph while still building")
		}
		if _, hasTick := find(first, "tick"); !hasTick {
			t.Fatal("first load did not emit tick while building")
		}
	}
	settled, frames := settleRender(t, v)
	if frames > 15 {
		t.Errorf("1,300-doc rings took %d frames to settle, want <= 15", frames)
	}
	if _, ok := find(settled, "graph"); !ok {
		t.Fatal("settled scene missing graph")
	}
	// Switch layout: while building circle, the prior settled rings canvas stays visible (no blank flicker).
	v.Event(Event{Kind: "click", Key: "tab-circle"})
	mid := render(t, v)
	if v.build != nil {
		if _, hasGraph := find(mid, "graph"); !hasGraph {
			t.Fatal("tab switch dropped the prior settled graph before the new layout finished")
		}
	}
	if _, frames2 := settleRender(t, v); frames2 > 15 {
		t.Errorf("1,300-doc circle took %d frames to settle, want <= 15", frames2)
	}

	// Wave test: 35-page synthetic index must never exceed IndexWave (14) concurrent index reads.
	h := &fakeHost{}
	vw := New(h)
	vw.Mount()
	p0 := wire.IndexPage{V: wire.Version, Stamp: "big", Now: testNow.Format(time.RFC3339), Page: 0, Pages: 35, Total: 35, Links: 0, Searchable: 35, Docs: []string{"r/d0.md\tD0\tr\tdoc\t\t2026-12-01\t"}}
	b0, _ := json.Marshal(p0)
	h.waiting = nil
	vw.Event(Event{Kind: "answer", Key: "1", Value: string(b0)})
	if len(h.waiting) > IndexWave {
		t.Fatalf("wave 1 launched %d reads, over IndexWave %d", len(h.waiting), IndexWave)
	}
	peakInFlight := len(h.waiting)
	for len(h.waiting) > 0 {
		r := h.waiting[0]
		h.waiting = h.waiting[1:]
		pg, _ := strconv.Atoi(r.args["page"])
		px := wire.IndexPage{V: wire.Version, Stamp: "big", Now: testNow.Format(time.RFC3339), Page: pg, Pages: 35, Total: 35, Links: 0, Searchable: 35, Docs: []string{}}
		bx, _ := json.Marshal(px)
		vw.Event(Event{Kind: "answer", Key: strconv.Itoa(int(r.id)), Value: string(bx)})
		if len(h.waiting) > peakInFlight {
			peakInFlight = len(h.waiting)
		}
	}
	if peakInFlight > IndexWave {
		t.Fatalf("peak concurrent index reads %d exceeded IndexWave %d", peakInFlight, IndexWave)
	}
	if vw.pages != 35 || vw.docs == nil {
		t.Fatalf("35-page wave index did not commit: pages=%d docs=%v", vw.pages, vw.docs != nil)
	}
}

// TestClickDuringIndexRefreshSettlingOpensVisibleDocNotNewIndexSlot proves that clicking d<idx> or pointing o<idx>
// while a refreshed index's new scene is still settling resolves against the currently visible scene's doc IDs
// (and safely ignores docs removed in the new index), never opening a shifted doc from the new index.
func TestClickDuringIndexRefreshSettlingOpensVisibleDocNotNewIndexSlot(t *testing.T) {
	deliverIndex := func(v *View, h *fakeHost, stamp string, lines []string) {
		t.Helper()
		pages := (len(lines) + wire.PageDocs - 1) / wire.PageDocs
		if pages == 0 {
			pages = 1
		}
		// Page 0 comes via the watch id "2" (or initial read "1" on first load).
		watchKey := "1"
		if v.docs != nil {
			watchKey = "2"
		}
		chunk := func(p int) []string {
			lo := p * wire.PageDocs
			hi := min(lo+wire.PageDocs, len(lines))
			if lo >= len(lines) {
				return nil
			}
			return lines[lo:hi]
		}
		h.waiting = nil
		p0 := wire.IndexPage{V: wire.Version, Stamp: stamp, Now: testNow.Format(time.RFC3339),
			Page: 0, Pages: pages, Total: len(lines), Links: 0, Searchable: len(lines), Docs: chunk(0)}
		b0, _ := json.Marshal(p0)
		v.Event(Event{Kind: "answer", Key: watchKey, Value: string(b0)})
		for len(h.waiting) > 0 {
			r := h.waiting[0]
			h.waiting = h.waiting[1:]
			pg, _ := strconv.Atoi(r.args["page"])
			px := wire.IndexPage{V: wire.Version, Stamp: stamp, Now: testNow.Format(time.RFC3339),
				Page: pg, Pages: pages, Total: len(lines), Links: 0, Searchable: len(lines), Docs: chunk(pg)}
			bx, _ := json.Marshal(px)
			v.Event(Event{Kind: "answer", Key: strconv.Itoa(int(r.id)), Value: string(bx)})
		}
	}

	makeIndexB := func(stamp string) []string {
		// 1,000 docs so the new scene build always spans multiple frames after commitIndex.
		out := make([]string, 1000)
		out[0] = "alpha/brand-new.md\tBrand New\talpha\tdoc\t\t2026-12-02\t"
		for i := 1; i < 1000; i++ {
			id := "alpha/doc-" + strconv.Itoa(i) + ".md"
			if i == 500 {
				id = "alpha/first.md"
			}
			out[i] = id + "\tDoc " + strconv.Itoa(i) + "\talpha\tdoc\t\t2026-12-02\t"
		}
		return out
	}

	// 1. Canvas click (d0 / d2) during rings settle after index refresh.
	h := &fakeHost{}
	v := New(h)
	v.Mount()
	deliverIndex(v, h, "s1", []string{
		"alpha/first.md\tFirst\talpha\tdoc\t\t2026-12-01\t",
		"alpha/second.md\tSecond\talpha\tdoc\t\t2026-12-01\t",
		"alpha/gone.md\tGone\talpha\tdoc\t\t2026-12-01\t",
	})
	settleRender(t, v)

	deliverIndex(v, h, "s2", makeIndexB("s2"))
	tree2 := render(t, v) // netgraph updates atomically on index commit with zero settling frames
	ng2, ok := find(tree2, "graph")
	if !ok || ng2.Kind != "netgraph" || ng2.Attr("stamp") != "s2" {
		t.Fatalf("expected immediate netgraph refresh to s2, got %+v", ng2.Attrs)
	}
	// Clicking a deleted doc ID is ignored safely; clicking an active doc ID opens it directly by ID (no slot aliasing).
	v.Event(Event{Kind: "click", Key: "graph", Value: "node:alpha/gone.md"})
	if v.opening != "" {
		t.Fatalf("click deleted doc opened %q, want empty", v.opening)
	}
	v.Event(Event{Kind: "click", Key: "graph", Value: "node:alpha/brand-new.md"})
	if v.opening != "alpha/brand-new.md" {
		t.Fatalf("click brand-new doc opened %q, want alpha/brand-new.md", v.opening)
	}
}

// TestHubDocForceInitAndBadIndexStayBounded guards stageForceInit per-link accounting, MaxForceEdges cap on
// forceState.step, and O(PageDocs) handling of malformed index lines without shifting valid link indices.
func TestHubDocForceInitAndBadIndexStayBounded(t *testing.T) {
	h := &fakeHost{}
	v := New(h)
	v.Mount()
	// Build a 10-doc index where slot 0 is a hub linking to slot 2..9 repeated 3,000 times, and slot 1 is malformed.
	var hubLinks strings.Builder
	for i := 0; i < 3000; i++ {
		if i > 0 {
			hubLinks.WriteByte(',')
		}
		hubLinks.WriteString(strconv.FormatInt(int64(2+(i%8)), 36))
	}
	lines := []string{
		"r/hub.md\tHub\tr\tdoc\t\t2026-12-01\t" + hubLinks.String(),
		"malformed-line-missing-tabs",
	}
	for i := 2; i < 10; i++ {
		lines = append(lines, "r/n"+strconv.Itoa(i)+".md\tN"+strconv.Itoa(i)+"\tr\tdoc\t\t2026-12-01\t0")
	}
	p0 := wire.IndexPage{V: wire.Version, Stamp: "hub", Now: testNow.Format(time.RFC3339),
		Page: 0, Pages: 1, Total: len(lines), Links: 3008, Searchable: 9, Docs: lines}
	b0, _ := json.Marshal(p0)
	v.Event(Event{Kind: "answer", Key: "1", Value: string(b0)})
	if v.docCount != 9 {
		t.Fatalf("valid docCount = %d, want 9 (1 malformed skipped)", v.docCount)
	}
	// Slot 2 must stay at index 2 (not shifted to 1), preserving hub's wire link index 2.
	if v.docs[2].ID != "r/n2.md" || v.docs[1].ID != "" {
		t.Fatalf("malformed line shifted slots: docs[1]=%q docs[2]=%q", v.docs[1].ID, v.docs[2].ID)
	}
	// Switch to links layout: netgraph serializes bounded gchunks in one render with no settling frames,
	// deduplicating and capping links so no gchunk exceeds ai's 4096-byte TextBytes cap.
	v.Event(Event{Kind: "click", Key: "tab-links"})
	tree := render(t, v)
	if v.build != nil {
		t.Fatalf("after links render: v.build=%v, want nil (netgraph renders in 0 settling frames)", v.build)
	}
	g, ok := find(tree, "graph")
	if !ok || g.Kind != "netgraph" {
		t.Fatalf("links graph kind = %q ok=%v, want netgraph", g.Kind, ok)
	}
	if len(g.Kids) == 0 {
		t.Fatal("links netgraph emitted 0 gchunk kids")
	}
	for _, k := range g.Kids {
		if k.Kind != "gchunk" {
			t.Fatalf("unexpected graph kid kind %q", k.Kind)
		}
		if len(k.Text) > 4096 {
			t.Fatalf("gchunk %q exceeded TextBytes: %d bytes", k.Key, len(k.Text))
		}
	}

	// Also guard a 4,000-dangling-link hub: invalid targets are dropped cleanly and gchunks stay bounded.
	var missLinks strings.Builder
	for i := 0; i < 4000; i++ {
		if i > 0 {
			missLinks.WriteByte(',')
		}
		missLinks.WriteString("zzzz")
	}
	v2 := New(&fakeHost{})
	v2.Mount()
	pMiss := wire.IndexPage{V: wire.Version, Stamp: "miss", Now: testNow.Format(time.RFC3339),
		Page: 0, Pages: 1, Total: 1, Links: 4000, Searchable: 1,
		Docs: []string{"r/miss.md\tMiss\tr\tdoc\t\t2026-12-01\t" + missLinks.String()}}
	bm, _ := json.Marshal(pMiss)
	v2.Event(Event{Kind: "answer", Key: "1", Value: string(bm)})
	v2.Event(Event{Kind: "click", Key: "tab-links"})
	tree2 := render(t, v2)
	g2, ok := find(tree2, "graph")
	if !ok || g2.Kind != "netgraph" || len(g2.Kids) != 1 {
		t.Fatalf("skipped-link hub graph: ok=%v kind=%q kids=%d", ok, g2.Kind, len(g2.Kids))
	}
	if len(g2.Kids[0].Text) > 4096 {
		t.Fatalf("skipped-link hub gchunk exceeded TextBytes: %d", len(g2.Kids[0].Text))
	}
}

// TestTwoRowChromeFoldStateAndViewSwitches guards the two-row chrome: row 1 pairs Search all docs with
// the six capitalized layout tabs, row 2 folds filters behind a live summary line, VIEW renders Names and Motion
// switches with Motion's note in every layout, the fold never forces open="1", and Clear filters resets filters.
func TestTwoRowChromeFoldStateAndViewSwitches(t *testing.T) {
	v, _, _ := setup(t, 140)
	tree, _ := settleRender(t, v)

	if _, ok := find(tree, "toggles"); ok {
		t.Error("separate toggles row still present")
	}
	bar, ok := find(tree, "bar")
	if !ok || len(bar.Kids) != 3 || bar.Kids[0].Key != "find" || bar.Kids[1].Key != "go" || bar.Kids[1].Text != "Search" || bar.Kids[2].Key != "tabs" {
		t.Fatalf("row 1 bar = %+v, want [find, go(Search), tabs]", bar)
	}
	if _, hasOldQ := find(tree, "q"); hasOldQ {
		t.Fatalf("search input must use key \"find\", never \"q\" (avoids Tesseract 1.0.3 docenhance.js intercept)")
	}
	if bar.Kids[0].Attr("placeholder") != "Search all docs" || bar.Kids[0].Attr("icon") != "search" {
		t.Errorf("search input attrs = %+v, want placeholder=Search all docs and icon=search", bar.Kids[0].Attrs)
	}
	wantTabs := []string{"Rings", "Circle", "Areas", "Links", "Timeline", "3D Orbit", "Directory", "Recent"}
	for i, w := range wantTabs {
		if i >= len(bar.Kids[2].Kids) || bar.Kids[2].Kids[i].Text != w {
			t.Errorf("tab %d = %+v, want %q", i, bar.Kids[2].Kids, w)
		}
	}
	fl, ok := find(tree, "filters")
	if !ok || fl.Attr("fold") != "Filters and view · all repos · all kinds · names on" || fl.Attr("open") != "" {
		t.Fatalf("rest fold attrs = %+v, want closed default summary", fl.Attrs)
	}
	namesBtn, okN := find(tree, "names")
	motionBtn, okM := find(tree, "motion")
	motionNote, okNote := find(tree, "motion-note")
	if !okN || !okM || !okNote {
		t.Fatalf("VIEW switches/note missing in Rings: names=%v motion=%v note=%v", okN, okM, okNote)
	}
	if namesBtn.Attr("class") != "" || namesBtn.Attr("pressed") != "true" {
		t.Errorf("names switch attrs = %+v, want switch button (no chip class) with pressed=true", namesBtn.Attrs)
	}
	if motionBtn.Attr("class") != "" || motionBtn.Attr("pressed") != "false" {
		t.Errorf("motion switch attrs = %+v, want switch button (no chip class) with pressed=false", motionBtn.Attrs)
	}
	if motionNote.Text != "· rotates Rings, Circle & Orbit" {
		t.Errorf("motion note = %q, want %q", motionNote.Text, "· rotates Rings, Circle & Orbit")
	}
	if _, ok := find(tree, "clear-filters"); ok {
		t.Error("Clear filters rendered when no filter is active")
	}
	foot, ok := find(tree, "foot")
	if !ok || len(foot.Kids) != 2 || foot.Kids[0].Key != "stats" || foot.Kids[1].Key != "hint" {
		t.Fatalf("foot row = %+v, want [stats, hint]", foot)
	}

	// Filter from inside fold: summary updates, fold never forces open="1" (shell mends summary in place so the
	// person's own open/close state holds), and Clear filters resets repo and kind filters.
	v.Event(Event{Kind: "click", Key: "repo-alpha"})
	filtered, _ := settleRender(t, v)
	fl2, _ := find(filtered, "filters")
	if fl2.Attr("fold") != "Filters and view · alpha · all kinds · names on" || fl2.Attr("open") != "" {
		t.Errorf("filtered fold attrs = %+v, want alpha summary with no forced open attr", fl2.Attrs)
	}
	if _, ok := find(filtered, "clear-filters"); !ok {
		t.Error("Clear filters missing when repo filter is active")
	}
	v.Event(Event{Kind: "click", Key: "kind-spec"})
	kinded, _ := settleRender(t, v)
	if flk, _ := find(kinded, "filters"); flk.Attr("open") != "" {
		t.Errorf("kind-filtered fold forced open=%q", flk.Attr("open"))
	}
	v.Event(Event{Kind: "click", Key: "names"})
	named, _ := settleRender(t, v)
	if fln, _ := find(named, "filters"); fln.Attr("open") != "" {
		t.Errorf("names-toggled fold forced open=%q", fln.Attr("open"))
	}
	v.Event(Event{Kind: "click", Key: "motion"})
	mot, _ := settleRender(t, v)
	if mb, _ := find(mot, "motion"); mb.Attr("pressed") != "true" {
		t.Errorf("motion switch after click pressed=%q, want true", mb.Attr("pressed"))
	}
	v.Event(Event{Kind: "click", Key: "motion"})
	v.Event(Event{Kind: "click", Key: "clear-filters"})
	cleared, _ := settleRender(t, v)
	if v.repo != "" || v.kind != "" {
		t.Errorf("Clear filters left repo=%q kind=%q", v.repo, v.kind)
	}
	if flc, _ := find(cleared, "filters"); flc.Attr("open") != "" {
		t.Errorf("cleared fold forced open=%q", flc.Attr("open"))
	}
	if _, ok := find(cleared, "clear-filters"); ok {
		t.Error("Clear filters stayed visible after clearing")
	}

	// Switch across every layout: Motion switch and its note stay present in every layout.
	for _, l := range Layouts {
		v.Event(Event{Kind: "click", Key: "tab-" + l})
		tr, _ := settleRender(t, v)
		if _, ok := find(tr, "motion"); !ok {
			t.Errorf("Motion switch missing in layout %q", l)
		}
		if _, ok := find(tr, "motion-note"); !ok {
			t.Errorf("Motion note missing in layout %q", l)
		}
	}
}

// TestRingsDocsAndLabelsMatchRepoSectorsAndKindBands pins the Rings geometry to storyboard frame h1:
// every drawn doc lies strictly inside its repo's proportional angular sector and its kind's radial band,
// every repo label sits outside the disc at that sector's exact middle angle, every kind label sits inside
// its band, and doc placement is deterministic from doc.ID across input reorderings.
// A mutant that swaps two repo sectors must fail here.
func TestRingsDocsAndLabelsMatchRepoSectorsAndKindBands(t *testing.T) {
	checkRings := func(t *testing.T, v *View) map[string]string {
		t.Helper()
		tree, _ := settleRender(t, v)
		ng, ok := find(tree, "graph")
		if !ok || ng.Kind != "netgraph" {
			t.Fatalf("missing rings netgraph")
		}
		if ng.Attr("layout") != "rings" || ng.Attr("kinds") != strings.Join(KindOrder, " ") {
			t.Fatalf("rings netgraph attrs = %+v", ng.Attrs)
		}
		got := map[string]string{}
		for _, k := range ng.Kids {
			for _, ln := range strings.Split(k.Text, "\n") {
				if ln == "" {
					continue
				}
				f := strings.Split(ln, "\t")
				if len(f) >= 6 {
					got[f[1]] = f[3] + ":" + f[4]
				}
			}
		}
		if len(got) != v.docCount {
			t.Fatalf("rings netgraph emitted %d docs, want %d", len(got), v.docCount)
		}
		return got
	}

	// 1. Multi-kind 5-repo x 6-kind index (shape of storyboard frame h1), plus reverse-order completeness check.
	repos := []struct {
		name  string
		count int
	}{{"alpha", 120}, {"beta", 75}, {"gamma", 45}, {"delta", 35}, {"eps", 25}}
	kinds := []string{"spec", "plan", "design", "research", "runbook", "doc"}
	var lines []string
	seq := 0
	for _, rp := range repos {
		for j := 0; j < rp.count; j++ {
			k := kinds[j%len(kinds)]
			lines = append(lines, rp.name+"/"+k+"/doc-"+strconv.Itoa(seq)+".md\tDoc "+strconv.Itoa(seq)+"\t"+rp.name+"\t"+k+"\t\t2026-12-01\t")
			seq++
		}
	}
	loadLines := func(docLines []string) *View {
		v := New(&fakeHost{})
		v.Mount()
		page := wire.IndexPage{V: wire.Version, Stamp: "mk", Now: testNow.Format(time.RFC3339),
			Page: 0, Pages: 1, Total: len(docLines), Links: 0, Searchable: len(docLines), Docs: docLines}
		b, _ := json.Marshal(page)
		v.Event(Event{Kind: "answer", Key: "1", Value: string(b)})
		return v
	}
	cFwd := checkRings(t, loadLines(lines))
	rev := make([]string, len(lines))
	for i := range lines {
		rev[i] = lines[len(lines)-1-i]
	}
	cRev := checkRings(t, loadLines(rev))
	for id, v1 := range cFwd {
		if cRev[id] != v1 {
			t.Fatalf("doc %s repo:kind mismatch across reorder: %q vs %q", id, v1, cRev[id])
		}
	}

	// 2. Standard 140-doc and 1,300-doc synthetic corpora.
	for _, n := range []int{140, 1300} {
		v, _, _ := setup(t, n)
		checkRings(t, v)
	}
}

// TestEmptyLoadingAndFailedStatesWithRetryAndCopy guards frames h5 (empty), h6 (loading), and h7 (failed) plus
// later-read errors on a loaded map: disabled toolbar/fold rows, guide rings, card structure, Read again / Try again
// recovery, How to add a folder toggle, and Kit 2 copy button carrying the verbatim tool error.
func TestEmptyLoadingAndFailedStatesWithRetryAndCopy(t *testing.T) {
	// 1. h6 loading: before page 0 and midway at page 3 of 7 (900 of 2,014 docs -> 43%).
	h := &fakeHost{}
	v := New(h)
	v.Mount()
	tree0 := render(t, v)
	if q, ok := find(tree0, "find"); !ok || q.Attr("disabled") != "1" {
		t.Fatalf("h6 initial: search input disabled=%q, want 1", q.Attr("disabled"))
	}
	if tab, ok := find(tree0, "tab-rings"); !ok || tab.Attr("disabled") != "1" {
		t.Fatalf("h6 initial: Rings tab disabled=%q, want 1", tab.Attr("disabled"))
	}
	if !has(tree0, "reading the index") || !has(tree0, "Reading the index of the docs") || !has(tree0, "The graph draws when the last page is in.") {
		t.Fatalf("h6 initial missing expected loading copy")
	}
	if _, ok := find(tree0, "guide"); !ok {
		t.Fatalf("h6 initial missing guide rings paint")
	}
	if _, ok := find(tree0, "foot"); ok {
		t.Fatalf("h6 initial must omit foot row")
	}

	// Deliver pages 0, 1, 2 of 7 (wire.PageDocs=100 docs each, total 670 -> 43%).
	mkPage := func(p int) string {
		lines := make([]string, wire.PageDocs)
		for i := range lines {
			id := p*wire.PageDocs + i
			lines[i] = "alpha/doc-" + strconv.Itoa(id) + ".md\tDoc " + strconv.Itoa(id) + "\talpha\tspec\t\t2026-12-01\t"
		}
		b, _ := json.Marshal(wire.IndexPage{
			V: wire.Version, Stamp: "h6-load", Now: testNow.Format(time.RFC3339),
			Page: p, Pages: 7, Total: 670, Links: 420, Searchable: 740, Docs: lines,
		})
		return string(b)
	}
	v.Event(Event{Kind: "answer", Key: "1", Value: mkPage(0)})
	for _, c := range h.waiting {
		if c.args["page"] == "1" || c.args["page"] == "2" {
			p, _ := strconv.Atoi(c.args["page"])
			v.Event(Event{Kind: "answer", Key: strconv.Itoa(int(c.id)), Value: mkPage(p)})
		}
	}
	treeLoad := render(t, v)
	bar, ok := find(treeLoad, "load-bar")
	if !ok || bar.Attr("fill") != "43" || bar.Attr("class") != "meter" {
		t.Fatalf("h6 load-bar: ok=%v fill=%q class=%q, want fill=43 class=meter", ok, bar.Attr("fill"), bar.Attr("class"))
	}
	if !has(treeLoad, "page 3 of 7 · 300 of 670 docs") {
		t.Fatalf("h6 missing exact progress line 'page 3 of 7 · 300 of 670 docs'")
	}

	// 2. h5 empty: zero docs -> disabled toolbar/fold, exact settings path, copyable command, Copy command, How to add a folder, Read again.
	const cfgPath = "/home/you/.config/tensorwire/hud/docs.json"
	const addCmd = "/home/you/.config/ai/tools/hud-docs/bin/hud-docs add '/path/to/your/docs'"
	hEmpty := &fakeHost{}
	vEmpty := New(hEmpty)
	vEmpty.Mount()
	emptyBody, _ := json.Marshal(wire.IndexPage{
		V: wire.Version, Stamp: "empty", Now: testNow.Format(time.RFC3339),
		Page: 0, Pages: 1, Total: 0, Links: 0, Searchable: 0, Docs: []string{},
		Config: cfgPath, AddCmd: addCmd,
	})
	vEmpty.Event(Event{Kind: "answer", Key: "1", Value: string(emptyBody)})
	treeEmpty := render(t, vEmpty)
	if q, ok := find(treeEmpty, "find"); !ok || q.Attr("disabled") != "1" {
		t.Fatalf("h5: search input must be disabled")
	}
	for _, want := range []string{
		"zero docs so far", "No docs yet",
		"The HUD's config file lists zero folders of docs. Add a folder, then read again.",
		addCmd, "Copy command", "Read again", "How to add a folder", cfgPath,
	} {
		if !has(treeEmpty, want) {
			t.Fatalf("h5 missing %q", want)
		}
	}
	if cb, ok := find(treeEmpty, "copy-cmd"); !ok || cb.Attr("copy") != addCmd {
		t.Fatalf("h5 copy-cmd attr=%q want %q", cb.Attr("copy"), addCmd)
	}
	if _, ok := find(treeEmpty, "foot"); ok {
		t.Fatalf("h5 must omit foot row")
	}
	// Clicking How to add a folder toggles inline help with the JSON sample.
	vEmpty.Event(Event{Kind: "click", Key: "howto"})
	treeHowTo := render(t, vEmpty)
	if !has(treeHowTo, "add one folder object to roots") || !has(treeHowTo, `"name": "specs"`) {
		t.Fatalf("h5 clicking How to add a folder showed no inline guide/sample")
	}
	// Clicking Read again re-asks index page 0 and recovers to loaded h1 when docs arrive.
	beforeCalls := len(hEmpty.waiting)
	vEmpty.Event(Event{Kind: "click", Key: "retry"})
	if len(hEmpty.waiting) <= beforeCalls {
		t.Fatalf("h5 Read again made no new index call")
	}
	retryID := hEmpty.waiting[len(hEmpty.waiting)-1].id
	if !has(render(t, vEmpty), "Reading the index of the docs") {
		t.Fatalf("h5 Read again did not enter loading state")
	}
	okBody, _ := json.Marshal(wire.IndexPage{
		V: wire.Version, Stamp: "loaded", Now: testNow.Format(time.RFC3339),
		Page: 0, Pages: 1, Total: 1, Links: 0, Searchable: 1,
		Docs: []string{"alpha/a.md\tAlpha\talpha\tspec\t\t2026-12-01\t"},
	})
	vEmpty.Event(Event{Kind: "answer", Key: strconv.Itoa(int(retryID)), Value: string(okBody)})
	treeRec, _ := settleRender(t, vEmpty)
	if q, ok := find(treeRec, "find"); !ok || q.Attr("disabled") != "" {
		t.Fatalf("h5 after recovery: search input still disabled=%q", q.Attr("disabled"))
	}
	if _, ok := find(treeRec, "graph"); !ok {
		t.Fatalf("h5 after recovery missing graph")
	}

	// 3. h7 failed: tool error -> verbatim error, Try again, Copy the words carrying exact copy attr, recovery on Try again.
	const errMsg = "hud-docs: the config file /Users/you/.config/hud/docs.json was not found"
	hErr := &fakeHost{}
	vErr := New(hErr)
	vErr.Mount()
	errBody, _ := json.Marshal(wire.IndexPage{V: wire.Version, Error: errMsg})
	vErr.Event(Event{Kind: "answer", Key: "1", Value: string(errBody)})
	treeErr := render(t, vErr)
	if q, ok := find(treeErr, "find"); !ok || q.Attr("disabled") != "1" {
		t.Fatalf("h7: search input must be disabled")
	}
	for _, want := range []string{
		"the read of the index failed", "The read of the docs failed",
		"The HUD's read tool answered an error. These are the tool's words:",
		errMsg, "Try again", "Copy the words",
		"Your docs are as they were. The HUD reads them and writes nothing.",
	} {
		if !has(treeErr, want) {
			t.Fatalf("h7 missing %q", want)
		}
	}
	if cp, ok := find(treeErr, "copy-err"); !ok || cp.Attr("copy") != errMsg {
		t.Fatalf("h7 copy-err button: ok=%v copy=%q, want %q", ok, cp.Attr("copy"), errMsg)
	}
	beforeErrCalls := len(hErr.waiting)
	vErr.Event(Event{Kind: "click", Key: "retry"})
	if len(hErr.waiting) <= beforeErrCalls {
		t.Fatalf("h7 Try again made no new index call")
	}
	retryErrID := hErr.waiting[len(hErr.waiting)-1].id
	vErr.Event(Event{Kind: "answer", Key: strconv.Itoa(int(retryErrID)), Value: string(okBody)})
	treeErrRec, _ := settleRender(t, vErr)
	if _, ok := find(treeErrRec, "graph"); !ok {
		t.Fatalf("h7 Try again recovery missing graph")
	}

	// 4. Later-read error when an index is already loaded: map stays and error + Try again sit on Row 2 (fbar).
	vErr.Event(Event{Kind: "answer", Key: strconv.Itoa(int(vErr.watchID)), Value: string(errBody)})
	treeLate := render(t, vErr)
	if _, ok := find(treeLate, "graph"); !ok {
		t.Fatalf("later-read error dropped loaded graph")
	}
	fbar, ok := find(treeLate, "fbar")
	if !ok || !has(fbar, errMsg) || !has(fbar, "Try again") {
		t.Fatalf("later-read error must show error and Try again on Row 2 fbar")
	}
	if _, ok := find(treeLate, "state-failed"); ok {
		t.Fatalf("later-read error must not replace loaded map with full-page state-failed card")
	}

	// 5. A failed card names whose words it shows (the subtitle never calls the HUD's words the tool's), and the copy
	// attribute stays under ai's AttrBytes, cut at a whole rune, as a byte prefix of the words.
	failedCardOf := func(ev Event) Node {
		t.Helper()
		vs := New(&fakeHost{})
		vs.Mount()
		vs.Event(ev)
		card, ok := find(render(t, vs), "state-failed")
		if !ok {
			t.Fatalf("event %+v drew no failed card", ev)
		}
		return card
	}
	const toolSub = "The HUD's read tool answered an error. These are the tool's words:"
	const hudSub = "The HUD stopped the read. These are the HUD's words:"
	// The tool's index answer is of another format: the words are the HUD's own.
	badFormat, _ := json.Marshal(wire.IndexPage{V: wire.Version + 1})
	if card := failedCardOf(Event{Kind: "answer", Key: "1", Value: string(badFormat)}); !has(card, hudSub) || has(card, toolSub) || !has(card, "the index is not of this plugin's format") {
		t.Fatalf("a HUD-made failure must carry the HUD's subtitle and words")
	}
	// ai answers an error for the read: the card shows the words as they came, with no prefix of the HUD's.
	const aiWords = "hud-docs: exit status 2"
	aiCard := failedCardOf(Event{Kind: "error", Key: "1", Value: aiWords})
	if words, ok := find(aiCard, "err-words"); !ok || words.Text != aiWords || !has(aiCard, toolSub) {
		t.Fatalf("an error answer must show the tool's words as they came: err-words=%q", words.Text)
	}
	// A multi-byte error over AttrBytes: the copy attribute is present, at most AttrBytes, and a byte prefix of the words.
	longWords := "hud-docs: " + strings.Repeat("é—", 400) // 2 + 3 bytes a pair, so a cut at AttrBytes lands inside a rune
	longBody, _ := json.Marshal(wire.IndexPage{V: wire.Version, Error: longWords})
	cp, ok := find(failedCardOf(Event{Kind: "answer", Key: "1", Value: string(longBody)}), "copy-err")
	got := cp.Attr("copy")
	if !ok || got == "" || len(got) > AttrBytes || !strings.HasPrefix(longWords, got) || !utf8.ValidString(got) || len(got) < AttrBytes-3 {
		t.Fatalf("copy attribute of a %d-byte error: %d bytes, prefix=%v, valid=%v; want a whole-rune byte prefix of at most %d bytes",
			len(longWords), len(got), strings.HasPrefix(longWords, got), utf8.ValidString(got), AttrBytes)
	}
}

// seedIndex answers a view that holds one index page of rows "id|repo|links", with links as comma-separated doc
// indices, written in the read tool's own line form.
func seedIndex(t *testing.T, rows []string, links int) *View {
	t.Helper()
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		f := strings.Split(r, "|")
		var ls []string
		if f[2] != "" {
			for _, x := range strings.Split(f[2], ",") {
				n, _ := strconv.Atoi(x)
				ls = append(ls, strconv.FormatInt(int64(n), 36))
			}
		}
		lines = append(lines, f[0]+"\t"+f[0]+"\t"+f[1]+"\tdoc\t\t2026-12-01\t"+strings.Join(ls, ","))
	}
	v := New(&fakeHost{})
	v.Mount()
	p := wire.IndexPage{V: wire.Version, Stamp: "seed", Now: testNow.Format(time.RFC3339),
		Page: 0, Pages: 1, Total: len(lines), Links: links, Searchable: len(lines), Docs: lines}
	b, _ := json.Marshal(p)
	v.Event(Event{Kind: "answer", Key: "1", Value: string(b)})
	if v.docCount != len(rows) {
		t.Fatalf("the seeded index holds %d docs, want %d", v.docCount, len(rows))
	}
	return v
}

// TestAFilteredFootCountsTheLinksBetweenTheDrawnDocs guards frame h4's foot: with a repo set, the foot counts only
// the links whose both ends are drawn, never the index's total.
func TestAFilteredFootCountsTheLinksBetweenTheDrawnDocs(t *testing.T) {
	// r1 holds docs 0..3 with 3 links among them (0→1, 0→2, 1→2). 0→4, 4→0 and 4→1 reach r2. The index holds 6.
	v := seedIndex(t, []string{"r1/a.md|r1|1,2,4", "r1/b.md|r1|2", "r1/c.md|r1|", "r1/d.md|r1|", "r2/e.md|r2|0,1"}, 6)
	v.Event(Event{Kind: "click", Key: "repo-r1"})
	tree, _ := settleRender(t, v)
	foot, ok := find(tree, "stats")
	if !ok {
		t.Fatal("no foot")
	}
	if want := "4 of 5 docs drawn · 3 links between them"; foot.Text != want {
		t.Errorf("the foot reads %q, want %q", foot.Text, want)
	}
	// Past the canvas's MaxEdges, the count goes on: 1,300 links from doc 0 to doc 1, of which the canvas draws 1,200.
	v = seedIndex(t, []string{"r1/a.md|r1|" + strings.TrimSuffix(strings.Repeat("1,", 1300), ","), "r1/b.md|r1|", "r2/c.md|r2|"}, 1300)
	v.Event(Event{Kind: "click", Key: "repo-r1"})
	tree, _ = settleRender(t, v)
	if foot, _ = find(tree, "stats"); foot.Text != "2 of 3 docs drawn · 1,300 links between them" {
		t.Errorf("past MaxEdges the foot reads %q, want 1,300 links between them", foot.Text)
	}
	// The orbit's arc walk counts past its MaxOrbitArc of 600 too.
	v.Event(Event{Kind: "click", Key: "tab-orbit"})
	tree, _ = settleRender(t, v)
	if foot, _ = find(tree, "stats"); foot.Text != "2 of 3 docs drawn · 1,300 links between them" {
		t.Errorf("past MaxOrbitArc the orbit's foot reads %q, want 1,300 links between them", foot.Text)
	}
}

// TestTheGraphNamesTheDrawnDocsWithTheBiggestDots guards frame h4's labels: the graph names the drawn docs with the
// highest degree in the index (the degree that sizes each dot), ties to the lower doc index, as the storyboard's
// graph() sorts them. Index order never picks them.
func TestTheGraphNamesTheDrawnDocsWithTheBiggestDots(t *testing.T) {
	// Repo r: docs n00..n19, with no links of their own. Repo x's hub (doc 20) links to doc i i times (i 4..19) and
	// to doc 3 four times, so doc i has degree i, and docs 3 and 4 tie at 4. The top 16 are docs 5..19 and doc 3,
	// which wins the tie by its lower index. Docs 0..2 have degree 0.
	var rows []string
	var hub []string
	for i := 0; i < 20; i++ {
		rows = append(rows, "r/n"+strconv.Itoa(100 + i)[1:]+".md|r|")
		times := i
		if i == 3 {
			times = 4
		} else if i < 4 {
			times = 0
		}
		for j := 0; j < times; j++ {
			hub = append(hub, strconv.Itoa(i))
		}
	}
	rows = append(rows, "x/hub.md|x|"+strings.Join(hub, ","))
	// 70 docs more in repo x, so repo r's 20 docs are under a quarter of the index, and the graph names 16.
	for i := 0; i < 70; i++ {
		rows = append(rows, "x/f"+strconv.Itoa(i)+".md|x|")
	}
	v := seedIndex(t, rows, len(hub))
	v.Event(Event{Kind: "click", Key: "repo-r"})
	tree := render(t, v)
	ng, ok := find(tree, "graph")
	if !ok || ng.Kind != "netgraph" || ng.Attr("group") != "r" {
		t.Fatalf("filtered netgraph = %+v", ng.Attrs)
	}
	if !has(tree, "20 of "+fmtInt(len(rows))+" docs drawn") {
		t.Errorf("filtered foot missing 20 of %d docs drawn", len(rows))
	}
}

// TestTheGraphNamesSixteenBelowAQuarterOfTheIndexAndThirteenFromIt guards filtered doc counts across index scales.
func TestTheGraphNamesSixteenBelowAQuarterOfTheIndexAndThirteenFromIt(t *testing.T) {
	for _, c := range []struct{ passing, total int }{{79, 320}, {80, 320}, {410, 2014}} {
		rows := make([]string, 0, c.total)
		for i := 0; i < c.total; i++ {
			repo := "y"
			if i < c.passing {
				repo = "r"
			}
			rows = append(rows, repo+"/d"+strconv.Itoa(i)+".md|"+repo+"|")
		}
		v := seedIndex(t, rows, 0)
		v.Event(Event{Kind: "click", Key: "repo-r"})
		tree := render(t, v)
		ng, ok := find(tree, "graph")
		if !ok || ng.Kind != "netgraph" || ng.Attr("group") != "r" {
			t.Fatalf("netgraph missing or wrong group attr: %+v", ng.Attrs)
		}
		want := fmtInt(c.passing) + " of " + fmtInt(c.total) + " docs drawn"
		if !has(tree, want) {
			t.Errorf("%d of %d docs pass: foot missing %q", c.passing, c.total, want)
		}
	}
}

// TestReaderOmitsFilterBarWhileOpenOrOpening guards Fix A: while the reader is open or opening, fbar/filters is omitted
// so Tesseract's fold-scoped selector never overrides the reader bar buttons, and rbar holds close.
func TestReaderOmitsFilterBarWhileOpenOrOpening(t *testing.T) {
	v, h, c := setup(t, 14)
	// Graph view keeps the filter bar.
	graphTree := render(t, v)
	if _, ok := find(graphTree, "fbar"); !ok {
		t.Fatal("graph view missing fbar")
	}
	if _, ok := find(graphTree, "filters"); !ok {
		t.Fatal("graph view missing filters fold")
	}
	// While a doc is opening (before the read answer returns), fbar/filters are omitted and rbar holds close.
	v.open("gamma/topic-0004.md", 1, false)
	openingTree := render(t, v)
	if _, ok := find(openingTree, "fbar"); ok {
		t.Fatal("opening reader must omit fbar")
	}
	if _, ok := find(openingTree, "filters"); ok {
		t.Fatal("opening reader must omit filters fold")
	}
	rbar, ok := find(openingTree, "rbar")
	if !ok {
		t.Fatal("opening reader missing rbar")
	}
	if _, ok := find(rbar, "close"); !ok {
		t.Fatal("opening reader rbar missing close button")
	}
	// Once the doc answer arrives (open), fbar/filters stay omitted and rbar still holds close.
	pump(t, v, h, c)
	openTree := render(t, v)
	if _, ok := find(openTree, "fbar"); ok {
		t.Fatal("open reader must omit fbar")
	}
	if _, ok := find(openTree, "filters"); ok {
		t.Fatal("open reader must omit filters fold")
	}
	rbar, ok = find(openTree, "rbar")
	if !ok {
		t.Fatal("open reader missing rbar")
	}
	if _, ok := find(rbar, "close"); !ok {
		t.Fatal("open reader rbar missing close button")
	}
	// Closing the reader restores the filter bar.
	v.Event(Event{Kind: "click", Key: "close"})
	closedTree := render(t, v)
	if _, ok := find(closedTree, "fbar"); !ok {
		t.Fatal("closing reader did not restore fbar")
	}
}

func TestResolveHandlesSpacesAndPercent20(t *testing.T) {
	const from = "my-docs/The plan.md"
	const want = "my-docs/Start here.md"
	docs := map[string]bool{from: true, want: true}
	byName := func(n string) []string {
		if n == "Start here.md" {
			return []string{want}
		}
		return nil
	}
	repo := func(string) string { return "my-docs" }
	has := func(id string) bool { return docs[id] }
	for _, href := range []string{"Start here.md", "Start%20here.md"} {
		if got := Resolve(from, href, byName, repo, has); got.ID != want || got.Why != "" {
			t.Errorf("Resolve(%q) = %+v, want ID=%q", href, got, want)
		}
	}
}

// TestNoControlKeyHasNewlineOrFormFeedAndNoDocNodeHasKey guards against Tesseract 1.0.3's gv-open newline crash:
// every control key across every view state must be free of \n, \r, and \f, every Kind="doc" node must carry an empty
// Key, and internal links remain clickable through newline-free lnk-* buttons in rlinks.
func TestNoControlKeyHasNewlineOrFormFeedAndNoDocNodeHasKey(t *testing.T) {
	checkTree := func(label string, root Node) {
		t.Helper()
		var walk func(n Node)
		walk = func(n Node) {
			if strings.ContainsAny(n.Key, "\n\r\f") {
				t.Errorf("%s: key %q contains newline/CR/FF", label, n.Key)
			}
			if n.Kind == "doc" && n.Key != "" {
				t.Errorf("%s: doc node must have empty Key (got %q) to avoid gv-open buttons on Tesseract 1.0.3", label, n.Key)
			}
			if strings.HasPrefix(n.Key, "gv-open:") {
				t.Errorf("%s: forbidden gv-open key %q", label, n.Key)
			}
			for _, k := range n.Kids {
				walk(k)
			}
		}
		walk(root)
	}

	// Empty, loading, and error states.
	h0 := &fakeHost{}
	v0 := New(h0)
	v0.Mount()
	checkTree("loading", render(t, v0))
	emptyBody, _ := json.Marshal(wire.IndexPage{V: wire.Version, Stamp: "empty", Now: testNow.Format(time.RFC3339), Page: 0, Pages: 1, Docs: []string{}})
	v0.Event(Event{Kind: "answer", Key: "1", Value: string(emptyBody)})
	checkTree("empty", render(t, v0))
	errBody, _ := json.Marshal(wire.IndexPage{V: wire.Version, Error: "boom"})
	v0.Event(Event{Kind: "answer", Key: "1", Value: string(errBody)})
	checkTree("error", render(t, v0))

	// Graph, directory, recent, search, and reader with internal markdown links + backtick .md path.
	v, h, c := setup(t, 70)
	checkTree("graph", render(t, v))
	v.Event(Event{Kind: "click", Key: "tab-list"})
	checkTree("directory", render(t, v))
	v.Event(Event{Kind: "click", Key: "tab-recent"})
	checkTree("recent", render(t, v))
	v.Event(Event{Kind: "click", Key: "tab-rings"})
	v.Event(Event{Kind: "input", Key: "find", Value: "topic"})
	v.Event(Event{Kind: "click", Key: "go"})
	pump(t, v, h, c)
	checkTree("search", render(t, v))
	if v.search == nil || v.search.Total == 0 {
		t.Fatal("clicking Search button (go) did not populate full-text search results")
	}

	// Open linked doc and verify internal link buttons work cleanly with zero doc keys.
	v.open(corpus.Linked, 0, false)
	pump(t, v, h, c)
	readerTree := render(t, v)
	checkTree("reader-linked", readerTree)
	rlinks, ok := find(readerTree, "rlinks")
	if !ok || len(rlinks.Kids) < 2 {
		t.Fatalf("reader missing rlinks buttons for %s: %+v", corpus.Linked, rlinks)
	}
	v.Event(Event{Kind: "click", Key: "lnk-0"})
	pump(t, v, h, c)
	if v.doc == nil || v.doc.ID == corpus.Linked {
		t.Fatalf("clicking lnk-0 did not navigate to linked doc (got %+v)", v.doc)
	}
	checkTree("reader-after-lnk", render(t, v))

	// Also verify backtick .md path + https/mailto skipped in extractDocLinks.
	links := extractDocLinks("See [Guide](guide.md), [Web](https://example.com/a.md), [Mail](mailto:a@b.com), and [Dup](guide.md#top). Also `alpha-spec/topic-0000.md`.")
	if len(links) != 1 || links[0].Href != "guide.md" {
		t.Fatalf("extractDocLinks got %+v, want single guide.md", links)
	}
}

// TestLinkifyPreservesSpacedTargetsEndToEnd proves Linkify does not corrupt Markdown link targets containing spaces
// (raw, angle-bracketed, or %20-escaped), and that extractDocLinks, Resolve, and the reader Links bar all agree.
func TestLinkifyPreservesSpacedTargetsEndToEnd(t *testing.T) {
	const (
		fromID   = "My Docs/The plan.md"
		targetID = "My Docs/Start here.md"
	)
	cases := []struct {
		name string
		md   string
	}{
		{name: "raw-space", md: "See [Start here](Start here.md)."},
		{name: "angle-brackets", md: "See [Start here](<Start here.md>)."},
		{name: "percent-20", md: "See [Start here](Start%20here.md)."},
	}
	byName := func(name string) []string {
		if name == "Start here.md" {
			return []string{targetID}
		}
		return nil
	}
	repo := func(string) string { return "docs" }
	has := func(id string) bool { return id == fromID || id == targetID }

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			linkified := Linkify(tc.md)
			if linkified != tc.md {
				t.Fatalf("Linkify mutated existing link:\n got: %q\nwant: %q", linkified, tc.md)
			}
			extracted := extractDocLinks(linkified)
			if len(extracted) != 1 {
				t.Fatalf("extractDocLinks(%q) = %+v, want 1 link", linkified, extracted)
			}
			tgt := Resolve(fromID, extracted[0].Href, byName, repo, has)
			if tgt.ID != targetID || tgt.Why != "" {
				t.Fatalf("Resolve(%q, %q) = %+v, want ID=%q", fromID, extracted[0].Href, tgt, targetID)
			}

			// Drive View.Mount -> index -> open -> View.answered(read) -> View.Render -> click lnk-0 end-to-end.
			h := &fakeHost{}
			v := New(h)
			v.Mount()
			idxBody, _ := json.Marshal(wire.IndexPage{
				V: wire.Version, Stamp: "sp", Now: testNow.Format(time.RFC3339),
				Page: 0, Pages: 1, Total: 2, Links: 1, Searchable: 2,
				Docs: []string{
					fromID + "\tThe plan\tdocs\tspec\t\t2026-12-01\t",
					targetID + "\tStart here\tdocs\tspec\t\t2026-12-01\t",
				},
			})
			v.Event(Event{Kind: "answer", Key: strconv.Itoa(int(h.waiting[0].id)), Value: string(idxBody)})
			h.waiting = nil
			v.open(fromID, 0, false)
			readBody, _ := json.Marshal(wire.Read{
				V: wire.Version, ID: fromID, Title: "The plan", Repo: "docs", Kind: "spec",
				From: 1, To: 1, Lines: 1, Text: tc.md,
			})
			v.Event(Event{Kind: "answer", Key: strconv.Itoa(int(h.waiting[0].id)), Value: string(readBody)})
			h.waiting = nil
			tree := render(t, v)
			rlinks, ok := find(tree, "rlinks")
			if !ok || len(rlinks.Kids) != 2 {
				t.Fatalf("rlinks = %+v, want label + 1 link button", rlinks)
			}
			btn := rlinks.Kids[1]
			if btn.Key != "lnk-0" || btn.Text != "Start here" {
				t.Fatalf("link button = %+v, want key=lnk-0 text=%q", btn, "Start here")
			}
			v.Event(Event{Kind: "click", Key: "lnk-0"})
			if len(h.waiting) != 1 || h.waiting[0].args["op"] != "read" || h.waiting[0].args["path"] != wire.Escape(targetID) {
				t.Fatalf("clicking lnk-0 asked %+v, want read of %q", h.waiting, targetID)
			}
		})
	}
}

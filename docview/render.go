package docview

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// The marks of the kinds on their chips, as the HUD web page's legend draws them.
var kindMark = map[string]string{"spec": "■", "plan": "◆"}

// shapeOf is a kind's shape on the canvas: a spec is a square, a plan is round, and each other kind is a circle.
func shapeOf(kind string) string {
	switch kind {
	case "spec":
		return "rect"
	case "plan":
		return "round"
	}
	return "circle"
}

// tones are the tones of the repos, in the order of their counts. The UI kit names five tones, and the view keeps err
// for the errors, so the repos take the other four in turn.
var tones = []string{"accent", "ok", "warn", "muted"}

func text(key, s string, attrs ...Attr) Node {
	return Node{Kind: "text", Key: key, Text: clip(s), Attrs: attrs}
}

func cls(c string) Attr { return Attr{"class", c} }

// clip holds a node's text below ai's bound, at a whole rune.
func clip(s string) string {
	if len(s) <= TextBytes {
		return s
	}
	n := TextBytes - len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// clipBytes is the longest prefix of s of at most n bytes that ends at a whole rune. ai drops an attribute over
// AttrBytes, so a copy attribute holds a byte prefix of its words, with no mark added.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// short is s with at most n runes.
func short(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// docShortName returns a compact display name for a hub doc callout label on the graph.
func docShortName(id string) string {
	name := id[strings.LastIndexByte(id, '/')+1:]
	name = strings.TrimSuffix(name, ".md")
	return short(name, 26)
}

// fmtInt formats a non-negative integer with thousands separators (e.g. 2,014).
func fmtInt(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 || n < 0 {
		return s
	}
	var out [24]byte
	pos := len(out)
	digits := 0
	for i := len(s) - 1; i >= 0; i-- {
		if digits > 0 && digits%3 == 0 {
			pos--
			out[pos] = ','
		}
		pos--
		out[pos] = s[i]
		digits++
	}
	return string(out[pos:])
}

// draw returns the currently settled drawn docs and their places. When a scene is still building, callers receive the
// last settled scene until the off-screen build swaps atomically.
func (v *View) draw() ([]int, placed) {
	return v.drawn, v.place
}

// tickRow is a small paint that asks ai for continuation frames while an off-screen build or links force settle runs.
func tickRow(msg string) Node {
	return Node{Kind: "row", Key: "settling", Kids: []Node{
		{Kind: "paint", Key: "tick", Attrs: []Attr{{"w", "12"}, {"h", "12"}, {"view", "-6 -6 12 12"}, {"frames", strconv.Itoa(BuildFrames)}},
			Kids: []Node{{Kind: "op", Key: "dot", Attrs: []Attr{{"do", "circle"}, {"x", "0"}, {"y", "0"}, {"r", "3"}, {"fill", "1"}, {"tone", "accent"}}}}},
		text("settle", msg, cls("small muted")),
	}}
}

// filterSummary is the compact state shown on the "Filters and view" fold line.
func (v *View) filterSummary() string {
	repo := "all repos"
	if v.repo != "" {
		repo = v.repo
	}
	kind := "all kinds"
	if v.kind != "" {
		kind = v.kind
	}
	names := "names on"
	if !v.names {
		names = "names off"
	}
	s := repo + " · " + kind + " · " + names
	if v.motion {
		s += " · motion on"
	}
	return s
}

// Render answers the view's tree.
func (v *View) Render() Node {
	root := Node{Kind: "col", Key: "root"}

	// failedWords are the words of a failed first read, and toolWords says whether they are the read tool's own words
	// (as the tool answered them) or the HUD's.
	failedWords, toolWords := "", false
	switch {
	case v.refusedRead != "" && v.docs == nil:
		failedWords = v.refusedRead
	case v.toolErr != "" && v.docs == nil:
		failedWords, toolWords = v.toolErr, true
	case v.indexErr != "" && v.docs == nil:
		failedWords = v.indexErr
	}
	inRoomState := failedWords != "" || v.docs == nil || v.docCount == 0

	// Row 1 (H1, H5): search field and the six capitalized layout tabs in one toolbar row.
	// Disabled while the room shows an empty (h5), loading (h6) or failed (h7) state card.
	searchAttrs := []Attr{{"placeholder", "Search all docs"}, {"icon", "search"},
		{"commit", "1"}, {"value", v.query}, {"reset", strconv.Itoa(v.reset)}, {"label", "Search all docs"}}
	if inRoomState {
		searchAttrs = append(searchAttrs, Attr{"disabled", "1"})
	}
	// Use key "find" instead of "q" so Tesseract 1.0.3 docenhance.js does not intercept Enter on hud.q.
	search := Node{Kind: "input", Key: "find", Attrs: searchAttrs}
	goAttrs := []Attr{}
	if inRoomState {
		goAttrs = append(goAttrs, Attr{"disabled", "1"})
	}
	goBtn := Node{Kind: "button", Key: "go", Text: "Search", Attrs: goAttrs}
	tabs := Node{Kind: "row", Key: "tabs", Attrs: []Attr{{"tabs", "1"}}}
	for _, l := range AllTabs {
		on := "off"
		if l == v.layout {
			on = "on"
		}
		ta := []Attr{{"tab", on}}
		if inRoomState {
			ta = append(ta, Attr{"disabled", "1"})
		}
		tabs.Kids = append(tabs.Kids, Node{Kind: "button", Key: "tab-" + l, Text: TabLabel(l), Attrs: ta})
	}
	bar := Node{Kind: "row", Key: "bar", Kids: []Node{search, goBtn, tabs}}
	root.Kids = append(root.Kids, bar)

	switch {
	case failedWords != "":
		root.Kids = append(root.Kids, disabledFoldBar("the read of the index failed"), stateRoom(v.failedCard(failedWords, toolWords)))
		return root
	case v.docs == nil:
		root.Kids = append(root.Kids, disabledFoldBar("reading the index"), stateRoom(v.loadingCard()))
		return root
	case v.docCount == 0:
		root.Kids = append(root.Kids, disabledFoldBar("zero docs so far"), stateRoom(v.emptyCard()))
		return root
	}

	showingReader := v.doc != nil || v.opening != ""
	showingSearch := !showingReader && (v.searching != "" || v.search != nil || v.searchErr != "")
	showingList := !showingReader && !showingSearch && isListTab(v.layout)
	showingGraph := !showingReader && !showingSearch && !showingList

	// Row 2 (H2, H5): collapsible "Filters and view" fold stating the live filter/view state, plus Clear filters when filtered.
	// When an index is already loaded and a later read fails, the map stays and the error sits on this row (h7).
	// Omit the fold while the reader is open or opening so Tesseract's fold-scoped selector never dims the reader bar buttons.
	if !showingReader {
		root.Kids = append(root.Kids, v.filterBar())
	}

	switch {
	case showingReader:
		root.Kids = append(root.Kids, v.reader())
	case showingSearch:
		root.Kids = append(root.Kids, v.results())
	case showingList:
		root.Kids = append(root.Kids, v.directoryView(v.layout == "recent"))
	default:
		root.Kids = append(root.Kids, v.netgraphNode())
	}

	// Quiet foot row under the graph: counts on the left, interaction hint on the right.
	if showingGraph {
		root.Kids = append(root.Kids, v.footRow())
	}
	return root
}

// filterBar is row 2: the "Filters and view" fold holding repo chips, kind chips, and view switches (Names and Motion
// with its Orbit note), with a Clear filters action beside the fold when a filter is active. The fold never sends
// open="1"; Tesseract's shell mends the summary in place so the person's own open and close state holds across re-renders.
func (v *View) filterBar() Node {
	fold := Node{Kind: "col", Key: "filters", Attrs: []Attr{{"fold", "Filters and view · " + v.filterSummary()}}, Kids: v.filterKids()}
	row := Node{Kind: "row", Key: "fbar", Kids: []Node{fold}}
	if v.indexErr != "" {
		row.Kids = append(row.Kids, text("err", v.indexErr, cls("small err")), Node{Kind: "button", Key: "retry", Text: "Try again"})
	}
	if v.repo != "" || v.kind != "" {
		row.Kids = append(row.Kids, Node{Kind: "button", Key: "clear-filters", Text: "Clear filters"})
	}
	return row
}

// guideKinds are the six ring kinds drawn as the quiet backdrop under the empty, loading and failed cards (h5, h6, h7).
var guideKinds = []string{"spec", "plan", "design", "research", "runbook", "doc"}

// emptyConfigSample shows the four fields (name, repo, path, kind) of one folder in the HUD config file (docs/PLUGIN.md §4).
const emptyConfigSample = "{\"roots\": [\n  {\"name\": \"specs\", \"repo\": \"product\",\n   \"path\": \"/Users/you/src/product/docs/spec\", \"kind\": \"spec\"}\n]}"

// disabledFoldBar is row 2 when the room holds no graph yet (h5, h6, h7): dimmed and non-interactive.
func disabledFoldBar(summary string) Node {
	return Node{Kind: "row", Key: "fbar", Attrs: []Attr{cls("muted")}, Kids: []Node{
		{Kind: "icon", Key: "fchev", Attrs: []Attr{{"name", "chevron-right"}}},
		text("flabel", "Filters and view"),
		text("fsum", summary, cls("muted")),
	}}
}

// guidePaint draws the concentric kind rings and their labels as a quiet guide backdrop (h5, h6, h7).
func guidePaint() Node {
	const (
		w   = 1280.0
		h   = 626.0
		cx  = 640.0
		cy  = 315.0
		rad = 269.0
	)
	kids := make([]Node, 0, len(guideKinds)*2)
	for i, k := range guideKinds {
		r := rad * (0.14 + 0.86*float64(i+1)/float64(len(guideKinds)))
		rs := strconv.FormatFloat(r, 'f', 1, 64)
		ly := strconv.FormatFloat(cy-r+12, 'f', 1, 64)
		kids = append(kids,
			Node{Kind: "op", Key: "gr-" + k, Attrs: []Attr{{"do", "circle"}, {"x", "640"}, {"y", "315"}, {"r", rs}, {"stroke", "1"}, {"tone", "muted"}}},
			Node{Kind: "op", Key: "gl-" + k, Text: strings.ToUpper(k), Attrs: []Attr{{"do", "text"}, {"x", "640"}, {"y", ly}, {"anchor", "middle"}, {"size", "10"}, {"tone", "muted"}}},
		)
	}
	return Node{Kind: "paint", Key: "guide", Attrs: []Attr{{"w", "1280"}, {"h", "626"}, {"view", "0 0 1280 626"}}, Kids: kids}
}

// stateRoom pairs the concentric guide rings backdrop with one centered state card (h5, h6, h7).
func stateRoom(card Node) Node {
	return Node{Kind: "col", Key: "room", Kids: []Node{guidePaint(), card}}
}

// emptyCard draws frame h5: zero folders or zero docs on first run, with one copyable command, the exact settings file
// path, Copy command, Read again, and optional inline JSON format instructions.
func (v *View) emptyCard() Node {
	cmd := v.addCmd
	if cmd == "" {
		cmd = "hud-docs add '/path/to/your/docs'"
	}
	cfg := v.configPath
	if cfg == "" {
		cfg = "the config file that you named at install"
	}
	kids := []Node{
		{Kind: "icon", Key: "empty-ic", Attrs: []Attr{{"name", "folder"}}},
		text("empty-head", "No docs yet", Attr{"role", "head"}),
		text("empty-sub", "The HUD's config file lists zero folders of docs. Add a folder, then read again.", cls("muted")),
		text("empty-sample", cmd, Attr{"pre", "1"}, cls("mono")),
		{Kind: "row", Key: "empty-acts", Kids: []Node{
			{Kind: "button", Key: "retry", Text: "Read again", Attrs: []Attr{cls("accent")}},
			{Kind: "button", Key: "copy-cmd", Text: "Copy command", Attrs: []Attr{{"copy", clipBytes(cmd, AttrBytes)}}},
			{Kind: "button", Key: "howto", Text: "How to add a folder", Attrs: []Attr{cls("muted")}}, // the frame's quiet button
		}},
	}
	if v.showHowTo {
		kids = append(kids,
			text("howto-body", "Run the command above in a terminal (macOS, Linux, or Windows), replacing the quoted placeholder with your docs folder path (keep quotes around paths with spaces, for example 'C:\\Users\\You\\My Docs' in PowerShell or '/path/to/My Docs' in bash/zsh). Or add one folder object to roots in the settings file below with name, repo, an absolute path, and kind (spec, plan, design, legal, research, runbook, doc, or log), then click Read again.", cls("small muted")),
			text("howto-sample", emptyConfigSample, Attr{"pre", "1"}, cls("mono")),
		)
	}
	kids = append(kids, Node{Kind: "row", Key: "empty-cfg", Kids: []Node{
		{Kind: "icon", Key: "cfg-ic", Attrs: []Attr{{"name", "folder"}}},
		text("cfg-note", cfg, cls("small muted mono")),
	}})
	return Node{Kind: "col", Key: "state-empty", Attrs: []Attr{cls("card")}, Kids: kids}
}

// loadingCard draws frame h6: reading the paged index with a progress bar and page/doc counts.
func (v *View) loadingCard() Node {
	pct := 8
	countWords := "reading page 1 of the index…"
	if v.idx != nil && v.idx.pages > 0 {
		pct = (v.idx.gotCount*100 + v.idx.pages/2) / v.idx.pages
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		countWords = "page " + strconv.Itoa(v.idx.gotCount) + " of " + strconv.Itoa(v.idx.pages) +
			" · " + fmtInt(v.idx.validCount) + " of " + fmtInt(v.idx.total) + " docs"
	}
	return Node{Kind: "col", Key: "state-loading", Attrs: []Attr{cls("card")}, Kids: []Node{
		text("load-head", "Reading the index of the docs", Attr{"role", "head"}),
		{Kind: "col", Key: "load-bar", Attrs: []Attr{cls("meter"), {"fill", strconv.Itoa(pct)}}},
		text("load-count", countWords, cls("small muted mono")),
		text("load-hint", "The graph draws when the last page is in.", cls("small muted")),
	}}
}

// failedCard draws frame h7: the error words as they are, Try again, and a Kit 2 copy button. tool says whether the words
// are the read tool's own; else they are the HUD's, and the line above them says so.
func (v *View) failedCard(errWords string, tool bool) Node {
	sub := "The HUD stopped the read. These are the HUD's words:"
	if tool {
		sub = "The HUD's read tool answered an error. These are the tool's words:"
	}
	dot := Node{Kind: "paint", Key: "err-dot", Attrs: []Attr{{"w", "10"}, {"h", "10"}, {"view", "0 0 10 10"}},
		// the failed mark is a square of 8 in the frame, as the shell's own err mark is; a circle is the ok mark's shape
		Kids: []Node{{Kind: "op", Key: "dot", Attrs: []Attr{{"do", "rect"}, {"x", "1"}, {"y", "1"}, {"w", "8"}, {"h", "8"}, {"fill", "1"}, {"tone", "err"}}}}}
	return Node{Kind: "col", Key: "state-failed", Attrs: []Attr{cls("card")}, Kids: []Node{
		dot,
		text("err-head", "The read of the docs failed", Attr{"role", "head"}),
		text("err-sub", sub, cls("muted")),
		text("err-words", errWords, Attr{"pre", "1"}, cls("mono")),
		{Kind: "row", Key: "err-acts", Kids: []Node{
			{Kind: "button", Key: "retry", Text: "Try again", Attrs: []Attr{cls("accent")}},
			{Kind: "button", Key: "copy-err", Text: "Copy the words", Attrs: []Attr{{"copy", clipBytes(errWords, AttrBytes)}}},
		}},
		text("err-safe", "Your docs are as they were. The HUD reads them and writes nothing.", cls("small muted")),
	}}
}

// filterKids are the three rows inside the "Filters and view" fold: Repo chips, Kind chips, and View switches.
// Built from precomputed per-index maps in O(repos + kinds), never scanning v.docs.
func (v *View) filterKids() []Node {
	chip := func(key, words string, on bool) Node {
		return Node{Kind: "button", Key: key, Text: words, Attrs: []Attr{cls("chip"), {"pressed", strconv.FormatBool(on)}}}
	}
	sw := func(key, words string, on bool) Node {
		return Node{Kind: "button", Key: key, Text: words, Attrs: []Attr{{"pressed", strconv.FormatBool(on)}}}
	}
	rrow := Node{Kind: "row", Key: "repos", Kids: []Node{
		text("rlabel", "Repo", cls("small muted")),
		chip("repo-all", "All repos "+fmtInt(v.docCount), v.repo == ""),
	}}
	for _, r := range v.repos {
		rrow.Kids = append(rrow.Kids, chip("repo-"+r, r+" "+fmtInt(v.repoCount[r]), v.repo == r))
	}
	krow := Node{Kind: "row", Key: "kinds", Kids: []Node{
		text("klabel", "Kind", cls("small muted")),
		chip("kind-all", "All kinds", v.kind == ""),
	}}
	for _, k := range KindOrder {
		if v.kindCount[k] == 0 {
			continue
		}
		mark := kindMark[k]
		if mark == "" {
			mark = "●"
		}
		krow.Kids = append(krow.Kids, chip("kind-"+k, mark+" "+k+" "+fmtInt(v.kindCount[k]), v.kind == k))
	}
	vrow := Node{Kind: "row", Key: "view", Kids: []Node{
		text("vlabel", "View", cls("small muted")),
		sw("names", "Names", v.names),
		sw("motion", "Motion", v.motion),
		Node{Kind: "button", Key: "fit", Text: "Fit View"},
		text("motion-note", "· rotates Rings, Circle & Orbit", cls("small muted")),
	}}
	return []Node{rrow, krow, vrow}
}

// footRow is the single quiet status line under the graph: drawn and link counts left, interaction hint right.
func (v *View) footRow() Node {
	vis, between := v.visibleCounts()
	filtered := v.repo != "" || v.kind != ""
	var stats string
	if filtered || vis < v.total {
		stats = fmtInt(vis) + " of " + fmtInt(v.total) + " docs drawn"
	} else {
		stats = fmtInt(vis) + " docs drawn"
	}
	if filtered {
		stats += " · " + fmtInt(between) + " links between them"
	} else {
		stats += " · " + fmtInt(v.links) + " links · " + fmtInt(v.searchable) + " searchable"
	}
	hint := "Click a doc to read · hover spotlights links · drag pans · scroll zooms"
	if v.layout == "orbit" {
		hint = "Click a doc to read · drag rotates sphere · shift-drag pans · scroll zooms"
	} else if filtered {
		hint = "Click a repo pill or ring label to toggle filter · hover spotlights links"
	}
	return Node{Kind: "row", Key: "foot", Kids: []Node{
		text("stats", stats, cls("small muted")),
		text("hint", hint, cls("small muted")),
	}}
}

// results is the search's answer: its count and its hits, each with its first matching lines.
func (v *View) results() Node {
	box := Node{Kind: "col", Key: "results"}
	switch {
	case v.searching != "":
		box.Kids = append(box.Kids, text("rhead", "searching every doc for “"+short(v.searching, 80)+"”…", cls("muted")))
		return box
	case v.searchErr != "":
		box.Kids = append(box.Kids, text("rhead", v.searchErr, cls("err")))
		return box
	}
	s := v.search
	head := strings.ToUpper(strconv.Itoa(s.Total) + " docs contain “" + short(s.Q, 80) + "”")
	if s.Total > len(s.Hits) {
		head += " · BEST " + strconv.Itoa(len(s.Hits)) + " SHOWN"
	}
	box.Kids = append(box.Kids, text("rhead", head+" · EMPTY THE BOX TO CLEAR", cls("small muted")))
	if len(s.Hits) == 0 {
		box.Kids = append(box.Kids, text("none", "No doc holds each word of the search.", cls("muted")))
	}
	for i, h := range s.Hits {
		card := Node{Kind: "col", Kids: []Node{
			text("", short(h.Title, 160)),
			text("", h.Repo+" · "+h.Kind+" · "+h.ID, cls("small muted")),
		}}
		for _, l := range h.Lines {
			n, t, _ := strings.Cut(l, "\t")
			card.Kids = append(card.Kids, text("", n+"  "+t, cls("mono small")))
		}
		box.Kids = append(box.Kids, Node{Kind: "row", Key: "hit-" + strconv.Itoa(i), Attrs: []Attr{{"click", "1"}, cls("card")},
			Kids: []Node{card}})
	}
	return box
}

// reader is the open doc: its path, its buttons, its list of contents, and its text from the chunk that the person
// picked.
func (v *View) reader() Node {
	box := Node{Kind: "col", Key: "reader", Attrs: []Attr{cls("card")}}
	bar := Node{Kind: "row", Key: "rbar"}
	switch {
	case v.doc != nil:
		bar.Kids = append(bar.Kids, text("rpath", v.doc.Repo+" · "+v.doc.Kind+" · "+v.doc.ID, cls("mono small muted")))
	default:
		bar.Kids = append(bar.Kids, text("rpath", v.opening, cls("mono small muted")))
	}
	if len(v.history) > 0 {
		bar.Kids = append(bar.Kids, Node{Kind: "button", Key: "back", Text: "back"})
	}
	if v.from > 0 || v.doc != nil && v.doc.From > 1 {
		bar.Kids = append(bar.Kids, Node{Kind: "button", Key: "top", Text: "top"})
	}
	bar.Kids = append(bar.Kids, Node{Kind: "button", Key: "close", Text: "close"})
	box.Kids = append(box.Kids, bar)
	if v.notice != "" {
		box.Kids = append(box.Kids, Node{Kind: "row", Key: "notice", Kids: []Node{
			text("nwords", v.notice, cls("warn")), {Kind: "button", Key: "dismiss", Text: "Dismiss"}}})
	}
	if v.opening != "" {
		box.Kids = append(box.Kids, text("ropening", "opening "+v.opening+"…", cls("muted")))
	}
	if v.doc == nil {
		return box
	}
	if len(v.docLinks) > 0 {
		lrow := Node{Kind: "row", Key: "rlinks", Kids: []Node{
			text("rlinks-lbl", "Links", cls("small muted")),
		}}
		for i, l := range v.docLinks {
			lrow.Kids = append(lrow.Kids, Node{Kind: "button", Key: "lnk-" + strconv.Itoa(i), Text: l.Label,
				Attrs: []Attr{cls("chip"), {"title", clipBytes(l.Href, AttrBytes)}}})
		}
		box.Kids = append(box.Kids, lrow)
	}
	if v.doc.From > 1 { // the first part shows the doc's own heading
		box.Kids = append(box.Kids, text("rtitle", v.doc.Title, Attr{"role", "title"}))
	}
	whole := v.doc.From <= 1 && v.doc.To >= v.doc.Lines
	if !whole {
		box.Kids = append(box.Kids, text("rpart", "The reader shows lines "+strconv.Itoa(v.doc.From)+" to "+strconv.Itoa(v.doc.To)+
			" of "+strconv.Itoa(v.doc.Lines)+". The list of contents and next part move through the rest.", cls("small muted")))
	}
	body := Node{Kind: "row", Key: "rbody"}
	if len(v.heads) > 1 {
		toc := Node{Kind: "col", Key: "toc", Attrs: []Attr{{"wide", "only"}}}
		for i, h := range v.heads {
			if i >= MaxContents {
				break
			}
			toc.Kids = append(toc.Kids, Node{Kind: "button", Key: "toc-" + strconv.Itoa(i),
				Text: strings.Repeat("  ", h.Level-1) + short(h.Text, 48)})
		}
		body.Kids = append(body.Kids, toc)
	}
	text := Node{Kind: "col", Key: "rtext", Attrs: []Attr{{"fill", "1"}}}
	if v.from > 0 && v.from < len(v.chunks) {
		text.Kids = append(text.Kids, Node{Kind: "text", Key: "rfrom", Text: "from line " + strconv.Itoa(v.chunks[v.from].Line), Attrs: []Attr{cls("small muted")}})
	}
	for i := v.from; i < len(v.chunks); i++ {
		// Keep Key empty on doc nodes so Tesseract 1.0.3 does not emit gv-open: buttons with literal newlines in data-key.
		text.Kids = append(text.Kids, Node{Kind: "doc", Key: "", Text: v.chunks[i].Text})
	}
	if v.doc.To < v.doc.Lines {
		text.Kids = append(text.Kids, Node{Kind: "button", Key: "next", Text: "next part", Attrs: []Attr{{"title", "from line " + strconv.Itoa(v.doc.To+1)}}})
	}
	body.Kids = append(body.Kids, text)
	box.Kids = append(box.Kids, body)
	return box
}

// Package docview is the Docs view of the HUD plugin: the state of one viewer's view, its events, its layouts, and the
// tree that it draws with UI kit 2. It is plain Go with no system calls, so its tests run on any machine. The module
// (package module) runs it under ai's mod guards and links its host calls.
//
// The view looks like the HUD web page's Docs view: the tabs of the six layouts, a full-text search, the counts, the
// chips of the repos and the kinds, the graph of the docs and their links, and a reader that follows the links of a
// doc. The data comes from the read tool hud-docs (cmd/hud-docs), through the host calls call and watch.
package docview

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tensorwire/hud/internal/wire"
)

// Tool is the read that the view asks: the read tool hud-docs, as the plugin's definition grants it.
const Tool = "tool:hud-docs"

// WatchMS is the period of the index's watch: ai's longest, 5 minutes.
const WatchMS = 300000

// The bounds of a draw and per-hook work, below ai's 5,000 nodes, 512 KiB tree, 16 in-flight reads, and 100 ms hook cap.
const (
	MaxDrawn      = 800  // the docs that the graph draws
	MaxEdges      = 1200 // the links that the canvas draws
	MaxForceEdges = 1200 // total spring links stored and stepped per force round
	MaxOrbitArc   = 600  // the links that the orbit draws
	MaxHistory    = 20   // the docs that "back" goes through
	MaxContents   = 200  // the headings of the reader's list of contents
	OrbitFrames   = 10   // the orbit's frames a second, while motion is on
	BuildFrames   = 30   // continuation frames a second while a scene builds or settles (ai's FramesMax)
	IndexWave     = 14   // max concurrent index page reads in flight (leaves room for watch + user read)
	HookWork      = 800  // deterministic work units per scene-build hook
)

// The docs that the graph names: those with the most links among the drawn docs (graph.go hubLabels).
const (
	HubLabelsFew  = 16  // when the filters pass fewer than HubFrameKeep/HubFrameDocs of the index's docs
	HubLabelsMany = 13  // when the filters pass that share of the index's docs or more
	HubFrameKeep  = 80  // the storyboard's sample count where the names drop from 16 to 13
	HubFrameDocs  = 320 // the storyboard's sample count for the whole index
)

// Host is the host calls that the view uses. Each answers the read's id, or 0 when ai refused the read.
type Host interface {
	Call(read string, args map[string]string) uint32
	Watch(read string, args map[string]string, everyMS uint32) uint32
}

// Event is one event of the view: a kind of the UI kit, the key of its node, and its value.
type Event struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// asked is what a read in flight is for.
type asked struct {
	op   string // index, search or read
	page int    // index: the page
	q    string // search: the query
	id   string // read: the doc
	line int    // read: the line to show first
	back bool   // read: a step back, which adds no history
}

// idxBuild collects pages of a new index stamp incrementally in O(PageDocs) per page, swapping atomically on the last
// page so no single hook pays O(TotalDocs).
type idxBuild struct {
	stamp      string
	pages      int
	nextPage   int
	inFlight   int
	gotCount   int
	got        []bool
	docs       []wire.Doc
	docIDs     []string
	validCount int
	byID       map[string]int
	byName     map[string][]int
	deg        []int
	repoCount  map[string]int
	kindCount  map[string]int
	total      int
	links      int
	searchable int
}

// View is one viewer's Docs view.
type View struct {
	host    Host
	pending map[uint32]asked

	// the live index
	stamp       string
	pages       int
	idx         *idxBuild // in-progress index build for a new stamp
	docs        []wire.Doc
	docIDs      []string // doc IDs for the current index (positional wire indices)
	docCount    int      // count of valid docs in the current index
	byID        map[string]int
	byName      map[string][]int
	deg         []int
	total       int
	links       int
	searchable  int
	now         time.Time
	indexErr    string
	toolErr     string // the read tool's own words of a failed index read; empty when indexErr holds the HUD's words
	watching    bool
	watchID     uint32
	reading     bool // a read of the index is in flight
	refusedRead string
	showHowTo   bool   // h5 empty card: inline folder-config guide toggle
	configPath  string // settings file path reported by hud-docs
	addCmd      string // copyable add-folder command reported by hud-docs

	// per-index repo/kind metadata and lazy per-doc JSON fragments
	repos         []string
	repoCount     map[string]int
	kindCount     map[string]int
	repoTone      map[string]string
	repoToneBytes map[string][]byte
	frag          [][]byte

	// what the person picked
	layout string
	repo   string
	kind   string
	names  bool
	motion bool
	turn   float64 // the orbit's turn

	// the search
	query     string
	reset     int // the field's reset, raised to clear it
	search    *wire.Search
	searching string // the query in flight, or ""
	searchErr string

	// the reader
	doc      *wire.Read
	chunks   []Chunk
	heads    []Heading
	docLinks []docLink
	from     int // the first chunk shown
	history  []string
	opening  string // the doc in flight, or ""
	notice   string // the reader's last refusal in words
	readLine int

	// kit 6 netgraph cached chunks and filtered count cache
	ngChunks     []Node
	ngDrawn      int
	fitSeq       int
	statsStamp   string
	statsRepo    string
	statsKind    string
	statsDocs    int
	statsBetween int

	// the settled scene and off-screen bounded builder (kept for legacy canvas helpers/tests)
	readyKey       string
	readyLayout    string
	sceneDocIDs    []string // doc IDs matching the currently displayed graphRaw/orbitRaw
	visCount       int
	drawn          []int
	between        int // the links whose both ends are among the drawn docs
	place          placed
	force          *forceState // the links layout while it settles
	settle         int         // its rounds that are left
	graphRaw       Node
	edgesTail      []byte // cached edges+labels suffix for links re-emits
	edgesTailNodes int
	orbitSt        *orbitState
	orbitRaw       Node
	orbitMotion    bool
	build          *sceneBuild
}

// New is a view that reads through host.
func New(host Host) *View {
	return &View{host: host, pending: map[uint32]asked{}, layout: "rings", names: true}
}

func (v *View) ask(a asked, args map[string]string, watch bool) bool {
	full := map[string]string{"op": a.op, "page": "0", "at": "1", "q": "-", "path": "-"}
	for k, x := range args {
		full[k] = x
	}
	var id uint32
	if watch {
		id = v.host.Watch(Tool, full, WatchMS)
		if id != 0 {
			v.watchID = id
		}
	} else {
		id = v.host.Call(Tool, full)
	}
	if id == 0 {
		v.refusedRead = "ai refused the read " + Tool + " (" + a.op + "): turn the tool on for this plugin"
		return false
	}
	v.pending[id] = a
	return true
}

// Mount starts the view: the first page of the index, and a watch of it. A view that is mounted again keeps its state.
func (v *View) Mount() {
	if v.docs == nil && !v.reading {
		v.reading = v.ask(asked{op: "index"}, nil, false)
	}
	if !v.watching {
		v.watching = v.ask(asked{op: "index"}, nil, true)
	}
}

// Event takes one event of the person or of ai.
func (v *View) Event(e Event) {
	switch e.Kind {
	case "answer", "error":
		id, err := strconv.ParseUint(e.Key, 10, 32)
		if err != nil {
			return
		}
		a, ok := v.pending[uint32(id)]
		if !ok && v.watching && (e.Kind == "answer" || (e.Kind == "error" && uint32(id) == v.watchID)) {
			a, ok = asked{op: "index"}, true // a watch's later answer or error comes under the watch's id
		}
		if !ok {
			return
		}
		delete(v.pending, uint32(id))
		if e.Kind == "error" {
			v.failed(a, e.Value)
			return
		}
		v.answered(a, e.Value)
	case "click":
		v.clickEvent(e.Key, e.Value)
	case "input":
		if e.Key == "find" {
			v.query = e.Value
			if strings.TrimSpace(e.Value) == "" {
				v.search, v.searching, v.searchErr = nil, "", ""
			}
		}
	case "key":
		switch {
		case e.Key != "find":
		case e.Value == "Escape":
			v.clearSearch()
		case e.Value == "change" || e.Value == "Enter": // the field's commit: the person pressed Enter, or left it
			v.find(v.query)
		}
	case "open":
		v.follow(e.Value)
	case "point":
		if strings.HasPrefix(e.Key, "o") {
			if i, err := strconv.Atoi(e.Key[1:]); err == nil {
				v.openSceneDoc(i)
			}
		}
	case "frame":
		switch {
		case v.build != nil && e.Key == "tick":
			v.stepBuild()
		case v.layout == "links" && v.force != nil && v.settle > 0 && v.build == nil:
			v.settle = v.force.step(ForcePerFrame, v.place.pts)
			v.startReemitNodes()
		case v.layout == "orbit" && v.motion && v.orbitSt != nil && (e.Key == "orbit" || v.build == nil):
			v.turn += orbitSpin
			v.orbitSt.project(v.turn)
			v.orbitRaw.raw = nil
		}
	}
}

func (v *View) failed(a asked, words string) {
	switch a.op {
	case "index":
		v.reading = false
		v.idx = nil
		v.indexErr = "the index could not be read: " + words
		v.toolErr = words
	case "search":
		if a.q == v.searching {
			v.searching, v.searchErr = "", "the search failed: "+words
		}
	case "read":
		if a.id == v.opening {
			v.opening, v.notice = "", "the doc could not be read: "+words
		}
	}
}

func (v *View) answered(a asked, body string) {
	switch a.op {
	case "index":
		v.indexPage(a.page, body)
	case "search":
		var s wire.Search
		if err := json.Unmarshal([]byte(body), &s); err != nil || s.V != wire.Version {
			v.failed(a, "its answer is not of this plugin's format")
			return
		}
		if a.q != v.searching {
			return // a later query is in flight
		}
		v.searching = ""
		if s.Error != "" {
			v.searchErr = s.Error
			return
		}
		v.search, v.searchErr = &s, ""
	case "read":
		var r wire.Read
		if err := json.Unmarshal([]byte(body), &r); err != nil || r.V != wire.Version {
			v.failed(a, "its answer is not of this plugin's format")
			return
		}
		if a.id != v.opening {
			return
		}
		v.opening = ""
		if r.Error != "" {
			v.notice = r.Error + ": " + a.id
			return
		}
		if v.doc != nil && !a.back && v.doc.ID != r.ID {
			v.history = append(v.history, v.doc.ID)
			if len(v.history) > MaxHistory {
				v.history = v.history[1:]
			}
		}
		v.doc, v.notice = &r, ""
		linkified := Linkify(r.Text)
		v.chunks, v.heads = Chunks(linkified, ChunkBytes), parseHeads(r.Heads)
		v.docLinks = extractDocLinks(linkified)
		for i := range v.chunks {
			v.chunks[i].Line += r.From - 1
		}
		v.from = v.chunkOf(a.line)
	}
}

// askIndexWave launches index page reads up to IndexWave in flight, keeping total reads under ai's 16-read cap.
func (v *View) askIndexWave() {
	b := v.idx
	if b == nil {
		return
	}
	for b.inFlight < IndexWave && b.nextPage < b.pages && b.nextPage < wire.MaxPages {
		n := b.nextPage
		b.nextPage++
		if v.ask(asked{op: "index", page: n}, map[string]string{"page": strconv.Itoa(n)}, false) {
			b.inFlight++
		} else {
			break
		}
	}
}

// indexPage takes one page of the index in O(PageDocs) work. A page of a new stamp starts an incremental idxBuild and
// requests remaining pages in bounded waves. The final page swaps the completed index in O(1).
func (v *View) indexPage(page int, body string) {
	var p wire.IndexPage
	if err := json.Unmarshal([]byte(body), &p); err != nil || p.V != wire.Version {
		v.reading, v.idx, v.indexErr, v.toolErr = false, nil, "the index is not of this plugin's format", ""
		return
	}
	if p.Error != "" {
		v.reading, v.idx, v.indexErr, v.toolErr = false, nil, p.Error, p.Error
		return
	}
	if t, err := time.Parse(time.RFC3339, p.Now); err == nil {
		v.now = t
	}
	if p.Config != "" {
		v.configPath = p.Config
	}
	if p.AddCmd != "" {
		v.addCmd = p.AddCmd
	}
	if p.Stamp == v.stamp && v.docs != nil {
		return // the index did not change
	}
	if v.idx == nil || p.Stamp != v.idx.stamp {
		if p.Page != 0 {
			return // a page of an older or unstarted index: page 0 starts it again
		}
		if p.Pages < 1 || p.Pages > wire.MaxPages {
			v.reading, v.idx, v.indexErr, v.toolErr = false, nil, "the index has too many pages", ""
			return
		}
		n := max(p.Total, len(p.Docs))
		if maxCap := wire.MaxPages * wire.PageDocs; n > maxCap {
			n = maxCap
		}
		v.idx = &idxBuild{
			stamp:     p.Stamp,
			pages:     p.Pages,
			nextPage:  1,
			got:       make([]bool, p.Pages),
			docs:      make([]wire.Doc, n),
			docIDs:    make([]string, n),
			byID:      make(map[string]int, n),
			byName:    make(map[string][]int),
			deg:       make([]int, n),
			repoCount: map[string]int{},
			kindCount: map[string]int{},
		}
		v.askIndexWave()
		v.reading = p.Pages > 1
	} else if p.Page > 0 {
		if v.idx.inFlight > 0 {
			v.idx.inFlight--
		}
		v.askIndexWave()
	}

	b := v.idx
	if p.Page < 0 || p.Page >= b.pages || b.got[p.Page] {
		return
	}
	b.total, b.links, b.searchable = p.Total, p.Links, p.Searchable
	v.indexErr, v.toolErr = "", ""

	base := p.Page * wire.PageDocs
	if need := base + len(p.Docs); need > len(b.docs) {
		grownDocs := make([]wire.Doc, need)
		copy(grownDocs, b.docs)
		b.docs = grownDocs
		grownIDs := make([]string, need)
		copy(grownIDs, b.docIDs)
		b.docIDs = grownIDs
		grownDeg := make([]int, need)
		copy(grownDeg, b.deg)
		b.deg = grownDeg
	}
	for j, l := range p.Docs {
		d, ok := wire.ParseLine(l)
		if !ok {
			// Leave the malformed slot empty (ID == "") so valid docs keep their positional wire indices
			// without needing an O(all docs) compaction pass in a single answer hook.
			continue
		}
		idx := base + j
		b.docs[idx] = d
		b.docIDs[idx] = d.ID
		b.validCount++
		b.byID[d.ID] = idx
		name := d.ID[strings.LastIndexByte(d.ID, '/')+1:]
		b.byName[name] = append(b.byName[name], idx)
		b.repoCount[d.Repo]++
		b.kindCount[d.Kind]++
		for _, link := range d.Links {
			if link >= 0 && link < len(b.deg) {
				b.deg[idx]++
				b.deg[link]++
			}
		}
	}
	b.got[p.Page] = true
	b.gotCount++
	if b.gotCount < b.pages {
		return
	}
	v.commitIndex(b)
}

func (v *View) commitIndex(b *idxBuild) {
	v.stamp = b.stamp
	v.pages = b.pages
	v.docs = b.docs
	v.docIDs = b.docIDs
	v.docCount = b.validCount
	v.byID = b.byID
	v.byName = b.byName
	v.deg = b.deg
	v.repoCount = b.repoCount
	v.kindCount = b.kindCount
	v.total = b.total
	v.links = b.links
	v.searchable = b.searchable
	v.idx = nil
	v.reading = false

	repos := make([]string, 0, len(v.repoCount))
	for r := range v.repoCount {
		repos = append(repos, r)
	}
	sort.Slice(repos, func(a, c int) bool {
		if v.repoCount[repos[a]] != v.repoCount[repos[c]] {
			return v.repoCount[repos[a]] > v.repoCount[repos[c]]
		}
		return repos[a] < repos[c]
	})
	v.repos = repos
	v.repoTone = make(map[string]string, len(repos))
	v.repoToneBytes = make(map[string][]byte, len(repos))
	for i, r := range repos {
		t := tones[i%len(tones)]
		v.repoTone[r] = t
		v.repoToneBytes[r] = []byte(t)
	}
	v.frag = make([][]byte, len(v.docs))
	v.buildNetGraphChunks()
	v.statsStamp = ""
	v.readyKey = ""
	v.build = nil
	v.force = nil
	v.settle = 0
}

// openSceneDoc resolves a clicked canvas (d<idx>) or orbit (o<idx>) node index against the doc IDs of the
// currently displayed scene so a click during an index refresh's settling frames never opens a wrong doc.
func (v *View) openSceneDoc(idx int) {
	if idx < 0 || idx >= len(v.sceneDocIDs) {
		return
	}
	id := v.sceneDocIDs[idx]
	if id == "" {
		return
	}
	if _, ok := v.byID[id]; !ok {
		return
	}
	v.open(id, 0, false)
}

func (v *View) clickEvent(key, val string) {
	if key == "graph" && val != "" {
		switch {
		case strings.HasPrefix(val, "node:"):
			id := strings.TrimPrefix(val, "node:")
			if _, ok := v.byID[id]; ok {
				v.open(id, 0, false)
			}
			return
		case strings.HasPrefix(val, "group:"):
			g := strings.TrimPrefix(val, "group:")
			if v.repo == g {
				v.repo = ""
			} else {
				v.repo = g
			}
			return
		case strings.HasPrefix(val, "kind:"):
			k := strings.TrimPrefix(val, "kind:")
			if v.kind == k {
				v.kind = ""
			} else {
				v.kind = k
			}
			return
		}
	}
	v.click(key)
}

func (v *View) click(key string) {
	switch {
	case strings.HasPrefix(key, "tab-"):
		v.layout = strings.TrimPrefix(key, "tab-")
		v.doc, v.search = nil, nil
	case key == "fit":
		v.fitSeq++
	case key == "go":
		v.find(v.query)
	case key == "names":
		v.names = !v.names
	case key == "motion":
		v.motion = !v.motion
	case key == "clear-filters":
		v.repo, v.kind = "", ""
	case key == "repo-all":
		v.repo = ""
	case strings.HasPrefix(key, "repo-"):
		r := strings.TrimPrefix(key, "repo-")
		if v.repo == r {
			v.repo = ""
		} else {
			v.repo = r
		}
	case key == "kind-all":
		v.kind = ""
	case strings.HasPrefix(key, "kind-"):
		k := strings.TrimPrefix(key, "kind-")
		if v.kind == k {
			v.kind = ""
		} else {
			v.kind = k
		}
	case strings.HasPrefix(key, "dir-"):
		if i, err := strconv.Atoi(key[4:]); err == nil && i >= 0 && i < len(v.docs) && v.docs[i].ID != "" {
			v.open(v.docs[i].ID, 0, false)
		}
	case strings.HasPrefix(key, "lr-"): // a repo's label on the graph
		v.repo = strings.TrimPrefix(key, "lr-")
	case strings.HasPrefix(key, "lk-"): // a kind's label on the rings
		v.kind = strings.TrimPrefix(key, "lk-")
	case strings.HasPrefix(key, "ld-"): // a top-hub doc callout label on the graph
		if i, err := strconv.Atoi(key[3:]); err == nil {
			v.openSceneDoc(i)
		}
	case strings.HasPrefix(key, "d"):
		if i, err := strconv.Atoi(key[1:]); err == nil {
			v.openSceneDoc(i)
		}
	case strings.HasPrefix(key, "hit-"):
		if i, err := strconv.Atoi(key[4:]); err == nil && v.search != nil && i >= 0 && i < len(v.search.Hits) {
			h := v.search.Hits[i]
			line := 0
			if len(h.Lines) > 0 {
				n, _, _ := strings.Cut(h.Lines[0], "\t")
				line, _ = strconv.Atoi(n)
			}
			v.open(h.ID, line, false)
		}
	case key == "close":
		v.doc, v.docLinks, v.history, v.notice = nil, nil, nil, ""
		v.opening = "" // a read in flight is dropped, so its late answer opens nothing
	case strings.HasPrefix(key, "lnk-"):
		if i, err := strconv.Atoi(key[4:]); err == nil && i >= 0 && i < len(v.docLinks) {
			v.follow(v.docLinks[i].Href)
		}
	case key == "back":
		if n := len(v.history); n > 0 {
			id := v.history[n-1]
			v.history = v.history[:n-1]
			v.open(id, 0, true)
		}
	case key == "top":
		if v.doc != nil && v.doc.From > 1 {
			v.open(v.doc.ID, 1, true)
		}
		v.from = 0
	case key == "next":
		if v.doc != nil && v.doc.To < v.doc.Lines {
			v.open(v.doc.ID, v.doc.To+1, true)
		}
	case key == "dismiss":
		v.notice = ""
	case key == "retry":
		v.retryIndex()
	case key == "howto":
		v.showHowTo = !v.showHowTo
	case strings.HasPrefix(key, "toc-"):
		if i, err := strconv.Atoi(key[4:]); err == nil && i >= 0 && i < len(v.heads) && v.doc != nil {
			if l := v.heads[i].Line; l >= v.doc.From && l <= v.doc.To {
				v.from = v.chunkOf(l)
			} else {
				v.open(v.doc.ID, l, true)
			}
		}
	}
}

// open asks for the doc id, to show from its line.
func (v *View) open(id string, line int, back bool) {
	at := strconv.Itoa(max(line, 1))
	if v.ask(asked{op: "read", id: id, line: line, back: back}, map[string]string{"path": wire.Escape(id), "at": at}, false) {
		v.opening, v.notice, v.readLine = id, "", line
	}
}

// retryIndex asks the read tool for page 0 of the index again (h5 Read again, h7 Try again, and later-read recovery).
// When the page currently holds zero docs (h5 empty or h7 failed), it resets to loading so the person sees fresh progress;
// when an index is already loaded, it keeps the map on screen while retrying.
func (v *View) retryIndex() {
	v.indexErr, v.toolErr = "", ""
	v.refusedRead = ""
	v.idx = nil
	v.showHowTo = false
	if v.docs != nil && v.docCount == 0 {
		v.docs = nil
		v.stamp = ""
	}
	for id, a := range v.pending {
		if a.op == "index" && id != v.watchID {
			delete(v.pending, id)
		}
	}
	v.reading = v.ask(asked{op: "index"}, nil, false)
	if !v.watching {
		v.watching = v.ask(asked{op: "index"}, nil, true)
	}
}

// follow opens the doc that a link of the open doc names, or says why it cannot.
func (v *View) follow(href string) {
	if v.doc == nil {
		return
	}
	t := Resolve(v.doc.ID, href, func(name string) []string {
		var ids []string
		for _, i := range v.byName[name] {
			ids = append(ids, v.docs[i].ID)
		}
		return ids
	}, func(id string) string {
		if i, ok := v.byID[id]; ok {
			return v.docs[i].Repo
		}
		if id == v.doc.ID {
			return v.doc.Repo
		}
		return ""
	}, func(id string) bool { _, ok := v.byID[id]; return ok })
	if t.ID == "" {
		v.notice = t.Why
		return
	}
	if t.ID == v.doc.ID {
		v.from = 0
		return
	}
	v.open(t.ID, 0, false)
}

// chunkOf is the chunk that holds the line, or 0.
func (v *View) chunkOf(line int) int {
	at := 0
	for i, c := range v.chunks {
		if c.Line <= line {
			at = i
		}
	}
	return at
}

// find starts a search for q, or clears the search when q is empty. A search for the query in flight, or for the
// query that the hits show, asks nothing again.
func (v *View) find(q string) {
	v.query = q
	if q == v.searching || v.search != nil && q == v.search.Q && v.searchErr == "" {
		return
	}
	if strings.TrimSpace(q) == "" {
		v.search, v.searching, v.searchErr = nil, "", ""
		return
	}
	if len(q) > 200 {
		q = q[:200]
	}
	if v.ask(asked{op: "search", q: q}, map[string]string{"q": wire.Escape(q)}, false) {
		v.searching, v.searchErr, v.doc = q, "", nil
	}
}

func (v *View) clearSearch() {
	v.query, v.search, v.searching, v.searchErr = "", nil, "", ""
	v.reset++
}

// parseHeads reads the headings of a read's answer. A heading that does not parse is left out.
func parseHeads(hs []string) []Heading {
	var out []Heading
	for _, h := range hs {
		f := strings.SplitN(h, "\t", 3)
		if len(f) != 3 {
			continue
		}
		lv, err1 := strconv.Atoi(f[0])
		ln, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || lv < 1 || lv > 3 {
			continue
		}
		out = append(out, Heading{Level: lv, Text: f[2], Line: ln})
	}
	return out
}

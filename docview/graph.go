package docview

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The graph is the largest part of the tree: a node for each drawn doc and an edge for each link. A module's hook has
// at most 100 ms, and a Go module runs many times slower than the same code on the machine. So the graph builds its
// JSON off-screen in bounded slices across frames, builds each doc's fixed JSON fragment lazily when drawn, and swaps
// the finished canvas atomically so the viewer never sees a half-laid graph.

// docFrag returns doc i's fixed JSON suffix (shape, tone, label and closing braces), building and caching it lazily on
// first draw so undrawn docs cost zero work.
func (v *View) docFrag(i int) []byte {
	if i >= 0 && i < len(v.frag) && v.frag[i] != nil {
		return v.frag[i]
	}
	d := v.docs[i]
	t := short(d.Title, 120) + " · " + d.Repo + " · " + d.Kind
	if d.Status != "" {
		t += " · " + short(d.Status, 80)
	}
	tone := v.repoTone[d.Repo]
	if tone == "" {
		tone = "muted"
	}
	b := make([]byte, 0, len(t)+48)
	b = append(b, `","shape":"`...)
	b = append(b, shapeOf(d.Kind)...)
	b = append(b, `","tone":"`...)
	b = append(b, tone...)
	b = append(b, `","title":`...)
	b = appendString(b, t)
	b = append(b, "}}"...)
	if i >= 0 && i < len(v.frag) {
		v.frag[i] = b
	}
	return b
}

// size is a doc's side on the 2,400-unit graph: larger with more links, scaling cleanly down to 5-13 px on screen.
func (v *View) size(i int) float64 { return 2 * (5 + math.Min(8, math.Sqrt(float64(v.deg[i]))*1.05)) }

// orbitSize is a doc's diameter on the 760-unit 3d orbit paint.
func (v *View) orbitSize(i int) float64 {
	return 2 * (2 + math.Min(5, math.Sqrt(float64(v.deg[i]))*0.55))
}

// appendNum appends a layout's number as whole units.
func appendNum(b []byte, f float64) []byte {
	return strconv.AppendInt(b, int64(math.Round(f)), 10)
}

// appendTenth appends a positive number rounded to 0.1 without strconv.AppendFloat overhead.
func appendTenth(b []byte, f float64) []byte {
	t := int64(math.Round(f * 10))
	if t < 0 {
		t = 0
	}
	b = strconv.AppendInt(b, t/10, 10)
	if rem := t % 10; rem != 0 {
		b = append(b, '.', byte('0'+rem))
	}
	return b
}

// orbitState holds pre-indexed dense slices for the 3d orbit so each spin frame projects and emits with zero map
// lookups, zero linear tone scans and hoisted trigonometry.
type orbitState struct {
	ids   []int
	p3    [][3]float64
	arcs  [][2]int
	tones [][]byte
	halfR []float64
	proj  []pt
	order []int
	buf   []byte
}

func (o *orbitState) project(turn float64) {
	ct, st := math.Cos(orbitTilt), math.Sin(orbitTilt)
	ca, sa := math.Cos(turn), math.Sin(turn)
	for k, p := range o.p3 {
		x, y, z := p[0], p[1], p[2]
		x1 := x*ca + z*sa
		z1 := -x*sa + z*ca
		y2 := y*ct - z1*st
		z2 := y*st + z1*ct
		s := 2.6 / (2.6 + z2)
		o.proj[k] = pt{x: x1 * orbitR * s, y: y2 * orbitR * s, z: z2, s: s}
		o.order[k] = k
	}
	proj := o.proj
	sort.SliceStable(o.order, func(a, b int) bool { return proj[o.order[a]].z > proj[o.order[b]].z })
}

func (o *orbitState) emit(motion bool) Node {
	need := 80*len(o.ids) + 90*len(o.arcs) + 512
	if cap(o.buf) < need {
		o.buf = make([]byte, 0, need)
	}
	b := o.buf[:0]
	b = append(b, `{"kind":"paint","key":"orbit","attrs":{"w":"760","h":"760","view":"-380 -380 760 760","title":"the docs on a sphere: click a doc to read it"`...)
	if motion {
		b = append(b, `,"frames":"`...)
		b = strconv.AppendInt(b, OrbitFrames, 10)
		b = append(b, '"')
	}
	b = append(b, `},"kids":[{"kind":"op","key":"ring","attrs":{"do":"ellipse","x":"0","y":"0","rx":"`...)
	b = appendNum(b, orbitR*1.18)
	b = append(b, `","ry":"`...)
	b = appendNum(b, orbitR*1.18*math.Sin(orbitTilt)+8)
	b = append(b, `","tone":"muted","stroke":"1"}},{"kind":"group","key":"arcs","kids":[`...)
	nodes, depth := 3, 2
	if len(o.arcs) > 0 {
		depth = 3
	}
	for idx, arc := range o.arcs {
		if idx > 0 {
			b = append(b, ',')
		}
		p, q := o.proj[arc[0]], o.proj[arc[1]]
		b = append(b, `{"kind":"op","attrs":{"do":"line","x1":"`...)
		b = appendNum(b, p.x)
		b = append(b, `","y1":"`...)
		b = appendNum(b, p.y)
		b = append(b, `","x2":"`...)
		b = appendNum(b, q.x)
		b = append(b, `","y2":"`...)
		b = appendNum(b, q.y)
		b = append(b, `","tone":"muted","stroke":"0.4"}}`...)
	}
	nodes += len(o.arcs)
	b = append(b, "]}"...)
	for _, k := range o.order {
		p := o.proj[k]
		r := math.Max(1.2, o.halfR[k]*p.s)
		b = append(b, `,{"kind":"op","key":"o`...)
		b = strconv.AppendInt(b, int64(o.ids[k]), 10)
		b = append(b, `","attrs":{"do":"circle","x":"`...)
		b = appendNum(b, p.x)
		b = append(b, `","y":"`...)
		b = appendNum(b, p.y)
		b = append(b, `","r":"`...)
		b = appendTenth(b, r)
		b = append(b, `","fill":"1","tone":"`...)
		b = append(b, o.tones[k]...)
		b = append(b, `"}}`...)
		nodes++
	}
	b = append(b, "]}"...)
	o.buf = b
	return Node{Kind: "paint", Key: "orbit", raw: b, rawNodes: nodes, rawDepth: depth}
}

// buildStage is the current bounded stage of an off-screen scene build.
type buildStage int

const (
	stageScan buildStage = iota
	stageOrder
	stagePlace
	stageForceInit
	stageEmitNodes
	stageEmitEdges
	stageOrbitPrep
	stageOrbitEmit
	stageDone
)

// sceneBuild builds a canvas or orbit off-screen in bounded work slices per hook, swapping the finished scene into
// View atomically so the person never sees a half-laid or flickering graph.
type sceneBuild struct {
	key        string
	layout     string
	repo       string
	kind       string
	names      bool
	reemitOnly bool

	stage buildStage

	// stageScan: incremental filter + bounded min-heap of top MaxDrawn docs
	scanPos  int
	visCount int
	heap     []int

	// stageOrder / stagePlace
	drawn          []int
	list           []int
	slot           []int
	pts            []pt
	p3             [][3]float64
	labels         []label
	drawnRepoCount map[string]int
	drawnKindCount map[string]int
	plan           placePlan
	placePos       int

	// stageForceInit (links)
	force         *forceState
	forcePos      int
	forceDocInit  bool
	forceLinkPos  int
	forceChecks   int
	forceNbrTotal int

	// between counts the links whose both ends are drawn. The edge or orbit-arc walk counts them as it goes. With a
	// repo or a kind set, the walk goes on past its draw cap, so the count is whole: the foot of frame h4 reads it.
	between int

	// docIDs snapshot of the index being built (swapped atomically into v.sceneDocIDs on commit)
	docIDs []string

	// stageEmitNodes / stageEmitEdges
	buf             []byte
	nodes           int
	firstKid        bool
	emitPos         int
	edgesStart      int
	edgesStartNodes int
	edgeDocPos      int
	edgeLinkPos     int
	edgeCount       int
	edgeChecks      int

	// stageOrbitPrep / stageOrbitEmit
	orbitArcs   [][2]int
	orbitTones  [][]byte
	orbitHalfR  []float64
	orbitDocPos int
	orbitLnkPos int
	orbitChecks int
	orbitSt     *orbitState
}

func (v *View) sceneKey() string {
	return v.stamp + "|" + v.layout + "|" + v.repo + "|" + v.kind + "|" + strconv.FormatBool(v.names)
}

func (v *View) startSceneBuild(key string) {
	v.build = &sceneBuild{
		key:    key,
		layout: v.layout,
		repo:   v.repo,
		kind:   v.kind,
		names:  v.names,
		docIDs: v.docIDs,
		stage:  stageScan,
	}
}

// startReemitNodes rebuilds only the canvas doc nodes after a links force step, appending the cached edges and labels.
func (v *View) startReemitNodes() {
	b := &sceneBuild{
		key:        v.readyKey,
		layout:     "links",
		repo:       v.repo,
		kind:       v.kind,
		names:      v.names,
		reemitOnly: true,
		stage:      stageEmitNodes,
		drawn:      v.drawn,
		pts:        v.place.pts,
		slot:       v.place.slot,
		labels:     v.place.labels,
		visCount:   v.visCount,
	}
	b.initCanvasBuf(len(v.drawn)*96 + len(v.edgesTail) + 256)
	v.build = b
}

func (b *sceneBuild) initCanvasBuf(capHint int) {
	b.buf = make([]byte, 0, capHint)
	b.buf = append(b.buf, `{"kind":"canvas","key":"graph","attrs":{"view":"0 0 2400 1240","label":"The docs and the links between them","empty":"No doc passes the filters."},"kids":[`...)
	b.nodes = 1
	b.firstKid = true
}

// betterDoc matches sort.SliceStable(deg desc, Changed desc, index asc).
func (v *View) betterDoc(a, c int) bool {
	if v.deg[a] != v.deg[c] {
		return v.deg[a] > v.deg[c]
	}
	ca, cc := v.docs[a].Changed, v.docs[c].Changed
	if ca != cc {
		return ca > cc
	}
	return a < c
}

// heapPush maintains a min-heap of size <= MaxDrawn with the WORST kept doc at heap[0].
func (v *View) heapPush(h []int, idx int) []int {
	if len(h) < MaxDrawn {
		h = append(h, idx)
		for c := len(h) - 1; c > 0; {
			p := (c - 1) / 2
			if v.betterDoc(h[c], h[p]) { // c is better than p; worst stays at root
				break
			}
			h[c], h[p] = h[p], h[c]
			c = p
		}
		return h
	}
	if !v.betterDoc(idx, h[0]) {
		return h
	}
	h[0] = idx
	n := len(h)
	for p := 0; ; {
		l, r := 2*p+1, 2*p+2
		worst := p
		if l < n && !v.betterDoc(h[l], h[worst]) {
			worst = l
		}
		if r < n && !v.betterDoc(h[r], h[worst]) {
			worst = r
		}
		if worst == p {
			break
		}
		h[p], h[worst] = h[worst], h[p]
		p = worst
	}
	return h
}

// hubLabels is the count of drawn docs that the graph names, from the count of docs that pass the filters and the
// count of docs in the index. It shows 16 names when the filters pass fewer than 80/320 of the index's docs, else 13.
// For example, a full index of 2,014 docs names 13 hubs, and a filtered subset of 410 of 2,014 docs names 16.
func hubLabels(passing, total int) int {
	if passing*HubFrameDocs < HubFrameKeep*total {
		return HubLabelsFew
	}
	return HubLabelsMany
}

// topHubs answers the drawn slots of the hubLabels docs with the highest degree (v.deg, the degree that sizes each
// dot), best first, ties to the lower doc index. It is the storyboard's own rank, mod-interfaces-2026-12-03.html
// line 692: `keep.slice().sort((a, b) => DOCS[b].deg - DOCS[a].deg || a - b)`, so the graph names its biggest dots.
// One pass over the drawn docs with a bounded insertion into a list of at most HubLabelsFew:
// O(drawn × HubLabelsFew), no recursion.
func (b *sceneBuild) topHubs(v *View) []int {
	n := hubLabels(b.visCount, v.docCount)
	better := func(a, c int) bool {
		da, dc := b.drawn[a], b.drawn[c]
		if v.deg[da] != v.deg[dc] {
			return v.deg[da] > v.deg[dc]
		}
		return da < dc
	}
	top := make([]int, 0, min(len(b.drawn), n))
	for k := range b.drawn {
		if len(top) == n && !better(k, top[len(top)-1]) {
			continue
		}
		if len(top) < n {
			top = append(top, k)
		} else {
			top[len(top)-1] = k
		}
		for j := len(top) - 1; j > 0 && better(top[j], top[j-1]); j-- {
			top[j], top[j-1] = top[j-1], top[j]
		}
	}
	return top
}

// stepBuild advances v.build by at most HookWork deterministic units, committing atomically when finished.
func (v *View) stepBuild() {
	b := v.build
	if b == nil {
		return
	}
	budget := HookWork
	used := 0
	for b.stage != stageDone && budget > 0 {
		switch b.stage {
		case stageScan:
			for b.scanPos < len(v.docs) && budget > 0 {
				i := b.scanPos
				b.scanPos++
				budget--
				used++
				d := v.docs[i]
				if d.ID == "" || (b.repo != "" && d.Repo != b.repo) || (b.kind != "" && d.Kind != b.kind) {
					continue
				}
				b.visCount++
				b.heap = v.heapPush(b.heap, i)
			}
			if b.scanPos >= len(v.docs) {
				b.drawn = b.heap
				b.heap = nil
				b.stage = stageOrder
			}

		case stageOrder:
			cost := max(len(b.drawn)/2, 1)
			if used > 0 && cost > budget {
				return
			}
			sort.Ints(b.drawn)
			b.drawnRepoCount = map[string]int{}
			b.drawnKindCount = map[string]int{}
			b.slot = make([]int, len(v.docs))
			for k, i := range b.drawn {
				b.slot[i] = k + 1
				d := v.docs[i]
				b.drawnRepoCount[d.Repo]++
				b.drawnKindCount[d.Kind]++
			}
			ord := orderByCount(b.drawnRepoCount)
			b.list = sortLayoutOrder(v.docs, b.drawn, ord)
			if b.layout == "orbit" {
				b.p3 = make([][3]float64, len(b.drawn))
			} else {
				b.pts = make([]pt, len(b.drawn))
			}
			b.plan, b.labels = initPlacePlan(b.layout, v.docs, b.list, ord, b.drawnRepoCount, v.now)
			budget -= cost
			used += cost
			b.stage = stagePlace

		case stagePlace:
			maxDocs := budget / 2
			if maxDocs < 1 {
				if used > 0 {
					return
				}
				maxDocs = 1
			}
			n, done := b.plan.stepPlace(b.layout, v.docs, b.list, b.slot, b.pts, b.p3, &b.placePos, maxDocs)
			cost := max(n*2, 1)
			budget -= cost
			used += cost
			if done {
				switch b.layout {
				case "links":
					b.force = newForceState(len(b.drawn))
					b.stage = stageForceInit
				case "orbit":
					b.orbitTones = make([][]byte, len(b.drawn))
					b.orbitHalfR = make([]float64, len(b.drawn))
					b.stage = stageOrbitPrep
				default:
					b.initCanvasBuf(96*len(b.drawn) + 80*MaxEdges)
					b.stage = stageEmitNodes
				}
			}

		case stageForceInit:
			for b.forcePos < len(b.drawn) && budget > 0 {
				k := b.forcePos
				docIdx := b.drawn[k]
				if !b.forceDocInit {
					p := b.pts[k]
					j := float64((docIdx*7919)%97)/97 - .5
					x, y := p.x+j*20, p.y-j*20
					b.force.bs[k] = body{i: docIdx, x: x, y: y}
					b.pts[k] = pt{x: x, y: y}
					b.forceDocInit = true
					budget -= 2
					used += 2
				}
				if b.forceNbrTotal >= MaxForceEdges {
					b.forcePos++
					b.forceDocInit = false
					b.forceLinkPos = 0
					continue
				}
				links := v.docs[docIdx].Links
				for b.forceLinkPos < len(links) && b.forceNbrTotal < MaxForceEdges && budget > 0 {
					l := links[b.forceLinkPos]
					b.forceLinkPos++
					if l >= 0 && l < len(b.slot) && b.slot[l] > 0 {
						b.force.bs[k].neighbours = append(b.force.bs[k].neighbours, b.slot[l]-1)
						b.forceNbrTotal++
						budget--
						used++
					} else {
						b.forceChecks++
						if b.forceChecks&3 == 0 {
							budget--
							used++
						}
					}
				}
				if b.forceLinkPos >= len(links) || b.forceNbrTotal >= MaxForceEdges {
					b.forcePos++
					b.forceDocInit = false
					b.forceLinkPos = 0
				}
			}
			if b.forcePos >= len(b.drawn) {
				b.initCanvasBuf(96*len(b.drawn) + 80*MaxEdges)
				b.stage = stageEmitNodes
			}

		case stageEmitNodes:
			for b.emitPos < len(b.drawn) && budget > 0 {
				k := b.emitPos
				docIdx := b.drawn[k]
				p, w := b.pts[k], v.size(docIdx)
				if !b.firstKid {
					b.buf = append(b.buf, ',')
				}
				b.firstKid = false
				b.nodes++
				b.buf = append(b.buf, `{"kind":"node","key":"d`...)
				b.buf = strconv.AppendInt(b.buf, int64(docIdx), 10)
				b.buf = append(b.buf, `","attrs":{"x":"`...)
				b.buf = appendNum(b.buf, p.x-w/2)
				b.buf = append(b.buf, `","y":"`...)
				b.buf = appendNum(b.buf, p.y-w/2)
				b.buf = append(b.buf, `","w":"`...)
				b.buf = appendNum(b.buf, w)
				b.buf = append(b.buf, `","h":"`...)
				b.buf = appendNum(b.buf, w)
				b.buf = append(b.buf, v.docFrag(docIdx)...)
				b.emitPos++
				budget -= 2
				used += 2
			}
			if b.emitPos >= len(b.drawn) {
				if b.reemitOnly {
					b.buf = append(b.buf, v.edgesTail...)
					b.nodes += v.edgesTailNodes
					d := 1
					if b.nodes > 1 {
						d = 2
					}
					v.graphRaw = Node{Kind: "canvas", Key: "graph", raw: b.buf, rawNodes: b.nodes, rawDepth: d}
					b.stage = stageDone
					v.build = nil
					return
				}
				b.edgesStart = len(b.buf)
				b.edgesStartNodes = b.nodes
				b.stage = stageEmitEdges
			}

		case stageEmitEdges:
			route := "straight"
			if b.layout == "circle" {
				route = "curve"
			}
			counting := b.repo != "" || b.kind != ""
			for b.edgeDocPos < len(b.drawn) && (b.edgeCount < MaxEdges || counting) && budget > 0 {
				docIdx := b.drawn[b.edgeDocPos]
				links := v.docs[docIdx].Links
				if b.edgeLinkPos >= len(links) {
					b.edgeDocPos++
					b.edgeLinkPos = 0
					continue
				}
				l := links[b.edgeLinkPos]
				b.edgeLinkPos++
				hit := l >= 0 && l < len(b.slot) && b.slot[l] > 0
				if hit {
					b.between++
				}
				if hit && b.edgeCount < MaxEdges {
					if !b.firstKid {
						b.buf = append(b.buf, ',')
					}
					b.firstKid = false
					b.nodes++
					b.buf = append(b.buf, `{"kind":"edge","key":"e`...)
					b.buf = strconv.AppendInt(b.buf, int64(b.edgeCount), 10)
					b.buf = append(b.buf, `","attrs":{"from":"d`...)
					b.buf = strconv.AppendInt(b.buf, int64(docIdx), 10)
					b.buf = append(b.buf, `","to":"d`...)
					b.buf = strconv.AppendInt(b.buf, int64(l), 10)
					b.buf = append(b.buf, `","route":"`...)
					b.buf = append(b.buf, route...)
					b.buf = append(b.buf, `"}}`...)
					b.edgeCount++
					budget--
					used++
				} else {
					b.edgeChecks++
					if b.edgeChecks&3 == 0 {
						budget--
						used++
					}
				}
			}
			if b.edgeDocPos >= len(b.drawn) || (b.edgeCount >= MaxEdges && !counting) {
				if b.names {
					for k, l := range b.labels {
						key, words := "lb-"+strconv.Itoa(k), strings.ToUpper(l.text)
						switch l.filter {
						case "repo":
							key = "lr-" + l.value
							words += " " + fmtInt(b.drawnRepoCount[l.value])
						case "kind":
							key = "lk-" + l.value
						}
						w := float64(utf8.RuneCountInString(words))*14 + 32
						lx := math.Max(16, math.Min(CanvasW-w-16, l.x-w/2))
						ly := math.Max(12, math.Min(CanvasH-40, l.y-17))
						if !b.firstKid {
							b.buf = append(b.buf, ',')
						}
						b.firstKid = false
						b.nodes++
						b.buf = appendNode(b.buf, Node{Kind: "node", Key: key, Attrs: []Attr{
							{"x", num(lx)}, {"y", num(ly)},
							{"w", num(w)}, {"h", "34"}, {"shape", "text"}, {"tone", "muted"}, {"label", words},
						}})
					}
					if b.layout != "timeline" {
						// Name the hubLabels drawn docs with the most links among the drawn docs, as frame h4 names its
						// hubs: each one labelled, never swapped for a lower doc where two labels meet.
						for _, k := range b.topHubs(v) {
							docIdx := b.drawn[k]
							p := b.pts[k]
							name := docShortName(v.docs[docIdx].ID)
							w := float64(utf8.RuneCountInString(name))*14 + 32
							lx := math.Max(16, math.Min(CanvasW-w-16, p.x+v.size(docIdx)/2+4))
							ly := math.Max(12, math.Min(CanvasH-40, p.y-17))
							if !b.firstKid {
								b.buf = append(b.buf, ',')
							}
							b.firstKid = false
							b.nodes++
							b.buf = appendNode(b.buf, Node{Kind: "node", Key: "ld-" + strconv.Itoa(docIdx), Attrs: []Attr{
								{"x", num(lx)}, {"y", num(ly)},
								{"w", num(w)}, {"h", "34"}, {"shape", "text"}, {"label", name}, {"title", v.docs[docIdx].Title},
							}})
						}
					}
				}
				b.buf = append(b.buf, "]}"...)
				var tail []byte
				var tailNodes int
				if b.layout == "links" {
					tail = append([]byte(nil), b.buf[b.edgesStart:]...)
					tailNodes = b.nodes - b.edgesStartNodes
				}
				v.drawn = b.drawn
				v.between = b.between
				v.place = placed{pts: b.pts, slot: b.slot, labels: b.labels}
				v.visCount = b.visCount
				v.sceneDocIDs = b.docIDs
				d := 1
				if b.nodes > 1 {
					d = 2
				}
				v.graphRaw = Node{Kind: "canvas", Key: "graph", raw: b.buf, rawNodes: b.nodes, rawDepth: d}
				v.edgesTail, v.edgesTailNodes = tail, tailNodes
				v.readyKey = b.key
				v.readyLayout = b.layout
				if b.layout == "links" {
					v.force = b.force
					v.settle = b.force.left
				} else {
					v.force = nil
					v.settle = 0
				}
				b.stage = stageDone
				v.build = nil
				return
			}

		case stageOrbitPrep:
			for b.orbitDocPos < len(b.drawn) && budget > 0 {
				k := b.orbitDocPos
				docIdx := b.drawn[k]
				if b.orbitLnkPos == 0 {
					tone := v.repoToneBytes[v.docs[docIdx].Repo]
					if tone == nil {
						tone = []byte("muted")
					}
					b.orbitTones[k] = tone
					b.orbitHalfR[k] = v.orbitSize(docIdx) / 2
					budget--
					used++
				}
				counting := b.repo != "" || b.kind != ""
				if len(b.orbitArcs) >= MaxOrbitArc && !counting {
					b.orbitDocPos++
					b.orbitLnkPos = 0
					continue
				}
				links := v.docs[docIdx].Links
				for b.orbitLnkPos < len(links) && (len(b.orbitArcs) < MaxOrbitArc || counting) && budget > 0 {
					l := links[b.orbitLnkPos]
					b.orbitLnkPos++
					hit := l >= 0 && l < len(b.slot) && b.slot[l] > 0
					if hit {
						b.between++
					}
					if hit && len(b.orbitArcs) < MaxOrbitArc {
						b.orbitArcs = append(b.orbitArcs, [2]int{k, b.slot[l] - 1})
						budget--
						used++
					} else {
						b.orbitChecks++
						if b.orbitChecks&3 == 0 {
							budget--
							used++
						}
					}
				}
				if b.orbitLnkPos >= len(links) || (len(b.orbitArcs) >= MaxOrbitArc && !counting) {
					b.orbitDocPos++
					b.orbitLnkPos = 0
				}
			}
			if b.orbitDocPos >= len(b.drawn) {
				b.orbitSt = &orbitState{
					ids:   b.drawn,
					p3:    b.p3,
					arcs:  b.orbitArcs,
					tones: b.orbitTones,
					halfR: b.orbitHalfR,
					proj:  make([]pt, len(b.drawn)),
					order: make([]int, len(b.drawn)),
				}
				b.stage = stageOrbitEmit
			}

		case stageOrbitEmit:
			cost := max(len(b.drawn)/2+len(b.orbitArcs)/2, 1)
			if used > 0 && cost > budget {
				return
			}
			b.orbitSt.project(v.turn)
			raw := b.orbitSt.emit(v.motion)
			v.drawn = b.drawn
			v.between = b.between
			v.place = placed{slot: b.slot}
			v.visCount = b.visCount
			v.sceneDocIDs = b.docIDs
			v.orbitSt = b.orbitSt
			v.orbitRaw = raw
			v.orbitMotion = v.motion
			v.readyKey = b.key
			v.readyLayout = "orbit"
			v.force = nil
			v.settle = 0
			b.stage = stageDone
			v.build = nil
			return
		}
	}
}

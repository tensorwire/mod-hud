package docview

import (
	"math"
	"sort"
	"time"

	"github.com/tensorwire/hud/internal/wire"
)

// CanvasW and CanvasH define the positive centered 2,400-unit canvas coordinate space so Tesseract's fit-only-down
// canvas scales every layout smoothly to fill any viewport size without negative-coordinate clipping.
const (
	CanvasW  = 2400.0
	CanvasH  = 1240.0
	CanvasCX = CanvasW / 2
	CanvasCY = CanvasH / 2
)

// The layouts of the Docs view, in the order of their tabs. They are the HUD web page's layouts of its docs graph.
var Layouts = []string{"rings", "circle", "areas", "links", "timeline", "orbit"}

// LayoutLabel is the words of a layout's tab.
func LayoutLabel(l string) string {
	switch l {
	case "rings":
		return "Rings"
	case "circle":
		return "Circle"
	case "areas":
		return "Areas"
	case "links":
		return "Links"
	case "timeline":
		return "Timeline"
	case "orbit":
		return "Orbit"
	}
	return l
}

// KindOrder is the order of the kinds: the rings, inside out, and the chips.
var KindOrder = []string{"spec", "plan", "design", "legal", "research", "runbook", "doc", "log"}

// pt is one doc's place. z is its depth in the orbit (larger is farther), and s its scale there.
type pt struct{ x, y, z, s float64 }

// label is a group's words at a place of the layout: a repo or a kind, and the filter that a click on it sets.
type label struct {
	text, filter, value string
	x, y                float64
}

// placed is a layout's answer: dense positions indexed by drawn slot (0..len(drawn)-1), a doc-index-to-slot table
// (slot[docIdx] = k+1 for drawn docs, 0 otherwise), and the group labels.
type placed struct {
	pts    []pt
	slot   []int
	labels []label
}

// point answers the place of doc index i, if drawn.
func (p placed) point(i int) (pt, bool) {
	if i < 0 || i >= len(p.slot) {
		return pt{}, false
	}
	k := p.slot[i]
	if k <= 0 || k > len(p.pts) {
		return pt{}, false
	}
	return p.pts[k-1], true
}

// order is the order of the repos for the rings and the areas: the largest, then the smallest, then the next largest,
// and so on, so a large wedge stands between two small ones.
func orderByCount(count map[string]int) []string {
	repos := make([]string, 0, len(count))
	for r := range count {
		repos = append(repos, r)
	}
	sort.Slice(repos, func(a, b int) bool {
		if count[repos[a]] != count[repos[b]] {
			return count[repos[a]] > count[repos[b]]
		}
		return repos[a] < repos[b]
	})
	var out []string
	for len(repos) > 0 {
		out, repos = append(out, repos[0]), repos[1:]
		if len(repos) > 0 {
			out, repos = append(out, repos[len(repos)-1]), repos[:len(repos)-1]
		}
	}
	return out
}

func kindIdx(k string) int {
	for i, x := range KindOrder {
		if x == k {
			return i
		}
	}
	return len(KindOrder)
}

// sortLayoutOrder sorts drawn into layout order (repo rank, kind rank, id) using precomputed integer keys.
func sortLayoutOrder(docs []wire.Doc, drawn []int, ord []string) []int {
	repoRank := make(map[string]uint16, len(ord))
	for i, r := range ord {
		repoRank[r] = uint16(i)
	}
	type item struct {
		idx  int
		repo uint16
		kind uint16
	}
	items := make([]item, len(drawn))
	for k, i := range drawn {
		d := docs[i]
		items[k] = item{idx: i, repo: repoRank[d.Repo], kind: uint16(kindIdx(d.Kind))}
	}
	sort.Slice(items, func(a, b int) bool {
		if items[a].repo != items[b].repo {
			return items[a].repo < items[b].repo
		}
		if items[a].kind != items[b].kind {
			return items[a].kind < items[b].kind
		}
		return docs[items[a].idx].ID < docs[items[b].idx].ID
	})
	out := make([]int, len(items))
	for k, it := range items {
		out[k] = it.idx
	}
	return out
}

// civilDays returns days since 1970-01-01 (Howard Hinnant's algorithm) for YYYY-MM-DD, avoiding time.Parse in WASM.
func parseYMDUnix(s string) (int64, bool) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return 0, false
	}
	y := int(s[0]-'0')*1000 + int(s[1]-'0')*100 + int(s[2]-'0')*10 + int(s[3]-'0')
	m := int(s[5]-'0')*10 + int(s[6]-'0')
	d := int(s[8]-'0')*10 + int(s[9]-'0')
	for _, p := range []int{0, 1, 2, 3, 5, 6, 8, 9} {
		if s[p] < '0' || s[p] > '9' {
			return 0, false
		}
	}
	if m < 1 || m > 12 || d < 1 || d > 31 {
		return 0, false
	}
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 {
		era = (y - 399) / 400
	}
	yoe := y - era*400
	mp := m - 3
	if m <= 2 {
		mp = m + 9
	}
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	days := int64(era*146097 + doe - 719468)
	return days * 86400, true
}

// placePlan holds small O(numRepos) precomputed state so each layout places at most a bounded slice of docs per hook.
type placePlan struct {
	// areas / links: per-repo center, spiral spacing, and running index within each repo
	repoIdx map[string]int
	areaCX  []float64
	areaCY  []float64
	areaBig []float64
	areaJ   []int

	// timeline
	fromUnix int64
	tlCol    []int

	// rings: precomputed (docIdx, angle, radius) steps grouped by kind and repo
	ringSteps []ringRun
	ringIdx   int
	ringJ     int
}

const (
	ringRMax     = 530.0
	ringRFrac0   = 0.14
	ringRFrac1   = 1.00
	ringLabelGap = 42.0
)

// ringsScatter maps a doc's ID deterministically to two independent values (u, v) in [0, 1) using FNV-1a 64-bit
// followed by a SplitMix64 finalizer (zero rand, stable across filter changes and input orderings).
func ringsScatter(id string) (u, v float64) {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(id); i++ {
		h ^= uint64(id[i])
		h *= 1099511628211
	}
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	const denom = float64(uint64(1) << 32)
	return float64(uint32(h)) / denom, float64(uint32(h>>32)) / denom
}

type ringRun struct {
	sub    []int
	r0, r1 float64
	s, e   float64
}

func initPlacePlan(l string, docs []wire.Doc, list []int, ord []string, repoCount map[string]int, now time.Time) (placePlan, []label) {
	var pp placePlan
	var labels []label
	switch l {
	case "circle":
		const R = 500.0
		if len(list) == 0 {
			return pp, labels
		}
		first := make(map[string]int, len(ord))
		cnt := make(map[string]int, len(ord))
		for k, i := range list {
			r := docs[i].Repo
			if _, ok := first[r]; !ok {
				first[r] = k
			}
			cnt[r]++
		}
		for _, r := range ord {
			n := cnt[r]
			if n == 0 {
				continue
			}
			a := -math.Pi/2 + 2*math.Pi*(float64(first[r])+float64(n)/2)/float64(len(list))
			labels = append(labels, label{text: r, filter: "repo", value: r, x: CanvasCX + math.Cos(a)*(R+56), y: CanvasCY + math.Sin(a)*(R+56)})
		}
	case "areas", "links":
		const rx, ry = 620.0, 320.0
		pp.repoIdx = make(map[string]int, len(ord))
		pp.areaCX = make([]float64, len(ord))
		pp.areaCY = make([]float64, len(ord))
		pp.areaBig = make([]float64, len(ord))
		pp.areaJ = make([]int, len(ord))
		for k, r := range ord {
			pp.repoIdx[r] = k
			var cx, cy float64
			if len(ord) <= 1 {
				cx, cy = CanvasCX, CanvasCY
			} else {
				a := -math.Pi/2 + 2*math.Pi*float64(k)/float64(len(ord))
				cx, cy = CanvasCX+math.Cos(a)*rx, CanvasCY+math.Sin(a)*ry
			}
			n := repoCount[r]
			big := 14.0
			switch {
			case n > 300:
				big = 9.8
			case n > 100:
				big = 11.6
			}
			pp.areaCX[k], pp.areaCY[k], pp.areaBig[k] = cx, cy, big
			if l == "areas" {
				ly := math.Max(44, cy-big*math.Sqrt(float64(n+3))-36)
				labels = append(labels, label{text: r, filter: "repo", value: r, x: cx, y: ly})
			}
		}
	case "timeline":
		const X0, X1, days = 140.0, 2260.0, 120
		from := now.Add(-days * 24 * time.Hour)
		pp.fromUnix = from.Unix()
		pp.tlCol = make([]int, 128)
		labels = append(labels,
			label{text: "docs by last change · 120 days", x: X0 + 220, y: 64},
			label{text: from.Format("02.01"), x: X0 + 40, y: 104},
			label{text: now.Format("02.01"), x: X1 - 40, y: 104})
	case "orbit":
		// no extra labels or setup
	default: // rings
		total := float64(max(len(list), 1))
		repoIdx := make(map[string]int, len(ord))
		type span struct{ s, e float64 }
		sector := make([]span, len(ord))
		a0 := -math.Pi / 2
		for k, r := range ord {
			repoIdx[r] = k
			w := 2 * math.Pi * float64(repoCount[r]) / total
			sector[k] = span{a0, a0 + w}
			a0 += w
		}
		// Bucket list into [kind][repo] in a single O(len(list)) pass.
		docFallback := kindIdx("doc")
		buckets := make([][][]int, len(KindOrder))
		kindTotals := make([]int, len(KindOrder))
		for _, i := range list {
			ki := kindIdx(docs[i].Kind)
			if ki >= len(KindOrder) {
				ki = docFallback
			}
			ri := repoIdx[docs[i].Repo]
			if buckets[ki] == nil {
				buckets[ki] = make([][]int, len(ord))
			}
			buckets[ki][ri] = append(buckets[ki][ri], i)
			kindTotals[ki]++
		}
		activeKinds := 0
		for ki := range KindOrder {
			if kindTotals[ki] > 0 {
				activeKinds++
			}
		}
		activeIdx := 0
		for ki, kind := range KindOrder {
			if kindTotals[ki] == 0 {
				continue
			}
			r0 := ringRMax * (ringRFrac0 + (ringRFrac1-ringRFrac0)*float64(activeIdx)/float64(activeKinds))
			r1 := ringRMax * (ringRFrac0 + (ringRFrac1-ringRFrac0)*float64(activeIdx+1)/float64(activeKinds))
			activeIdx++
			labels = append(labels, label{text: kind, filter: "kind", value: kind, x: CanvasCX, y: CanvasCY - (r0+r1)/2})
			for ri := range ord {
				sub := buckets[ki][ri]
				if len(sub) == 0 {
					continue
				}
				pp.ringSteps = append(pp.ringSteps, ringRun{
					sub: sub,
					r0:  r0,
					r1:  r1,
					s:   sector[ri].s,
					e:   sector[ri].e,
				})
			}
		}
		for ri, repo := range ord {
			m := (sector[ri].s + sector[ri].e) / 2
			rLab := ringRMax + ringLabelGap
			labels = append(labels, label{text: repo, filter: "repo", value: repo, x: CanvasCX + math.Cos(m)*rLab, y: CanvasCY + math.Sin(m)*rLab})
		}
	}
	return pp, labels
}

// stepPlace places at most maxDocs docs into pts (or p3 for orbit), returning docs placed and whether placement finished.
func (pp *placePlan) stepPlace(l string, docs []wire.Doc, list []int, slot []int, pts []pt, p3 [][3]float64, pos *int, maxDocs int) (placed int, done bool) {
	if maxDocs < 1 {
		maxDocs = 1
	}
	switch l {
	case "circle":
		const R = 500.0
		n := float64(len(list))
		for *pos < len(list) && placed < maxDocs {
			k := *pos
			a := -math.Pi/2 + 2*math.Pi*float64(k)/n
			pts[slot[list[k]]-1] = pt{x: CanvasCX + math.Cos(a)*R, y: CanvasCY + math.Sin(a)*R}
			*pos++
			placed++
		}
		return placed, *pos >= len(list)
	case "areas", "links":
		for *pos < len(list) && placed < maxDocs {
			i := list[*pos]
			rk := pp.repoIdx[docs[i].Repo]
			j := pp.areaJ[rk]
			pp.areaJ[rk] = j + 1
			rr := pp.areaBig[rk] * math.Sqrt(float64(j+3))
			t := float64(j+3) * 2.39996
			x := math.Max(48, math.Min(CanvasW-48, pp.areaCX[rk]+math.Cos(t)*rr))
			y := math.Max(48, math.Min(CanvasH-48, pp.areaCY[rk]+math.Sin(t)*rr))
			pts[slot[i]-1] = pt{x: x, y: y}
			*pos++
			placed++
		}
		return placed, *pos >= len(list)
	case "timeline":
		const X0, X1, days, perDay = 140.0, 2260.0, 120, 2
		for *pos < len(list) && placed < maxDocs {
			i := list[*pos]
			ts, ok := parseYMDUnix(docs[i].Changed)
			if !ok || ts < pp.fromUnix {
				ts = pp.fromUnix
			}
			day := int((ts - pp.fromUnix) / (86400 * perDay))
			if day < 0 {
				day = 0
			}
			if day >= len(pp.tlCol) {
				grown := make([]int, day+16)
				copy(grown, pp.tlCol)
				pp.tlCol = grown
			}
			pp.tlCol[day]++
			k := pp.tlCol[day]
			x := X0 + (X1-X0)*(float64(day)+.5)/(days/perDay) + float64((k-1)%3)*10 - 10
			y := 152.0 + float64((k-1)/3)*14.0
			x = math.Max(48, math.Min(CanvasW-48, x))
			y = math.Max(48, math.Min(CanvasH-48, y))
			pts[slot[i]-1] = pt{x: x, y: y}
			*pos++
			placed++
		}
		return placed, *pos >= len(list)
	case "orbit":
		n := float64(len(list))
		for *pos < len(list) && placed < maxDocs {
			k := *pos
			y := 1 - 2*(float64(k)+.5)/n
			r := math.Sqrt(1 - y*y)
			t := float64(k) * 2.39996
			p3[slot[list[k]]-1] = [3]float64{math.Cos(t) * r, y, math.Sin(t) * r}
			*pos++
			placed++
		}
		return placed, *pos >= len(list)
	default: // rings
		for pp.ringIdx < len(pp.ringSteps) && placed < maxDocs {
			run := &pp.ringSteps[pp.ringIdx]
			n := len(run.sub)
			if pp.ringJ >= n {
				pp.ringIdx++
				pp.ringJ = 0
				continue
			}
			for pp.ringJ < n && placed < maxDocs {
				docIdx := run.sub[pp.ringJ]
				u, v := ringsScatter(docs[docIdx].ID)
				r := run.r0 + (run.r1-run.r0)*(0.10+0.80*v)
				ang := run.s + (run.e-run.s)*(0.03+0.94*u)
				pts[slot[docIdx]-1] = pt{x: CanvasCX + math.Cos(ang)*r, y: CanvasCY + math.Sin(ang)*r}
				pp.ringJ++
				placed++
			}
		}
		return placed, pp.ringIdx >= len(pp.ringSteps)
	}
}

// ForceRounds is the rounds of the links layout. ForcePerFrame is the rounds of one frame: each round runs over a
// fixed-size collision grid with zero heap allocations so a frame stays well inside the hook's 100 ms deadline.
const (
	ForceRounds   = 60
	ForcePerFrame = 2
)

// forceGridBuckets is a power-of-two open-chaining bucket count for the spatial grid, avoiding Go map overhead in WASM.
const forceGridBuckets = 1024

// forceState is the links layout as it settles: each link pulls its two docs together and near docs push apart, as
// the HUD web page's links layout does. The push reaches only the docs in the same and the next cells of a grid, so a
// round is O(drawn) and not O(drawn²).
type forceState struct {
	bs   []body
	left int
	head [forceGridBuckets]int32
	next []int32
}

type body struct {
	i          int
	x, y       float64
	vx, vy     float64
	cx, cy     int
	neighbours []int
}

func newForceState(n int) *forceState {
	return &forceState{
		bs:   make([]body, n),
		left: ForceRounds,
		next: make([]int32, n),
	}
}

func forceBucket(cx, cy int) int {
	h := uint32(cx)*73856093 ^ uint32(cy)*19349663
	return int(h & (forceGridBuckets - 1))
}

// step runs at most n rounds, writes the places into pts (indexed by body slot), and answers the rounds left.
// Both the 3x3 spatial-grid repulsion checks per body and total spring-neighbour iterations per round are bounded
// by construction so coincident nodes or high-degree hubs never exceed a single hook's budget.
func (f *forceState) step(n int, pts []pt) int {
	const cell, push, pull, rest, damp = 48.0, 240.0, 0.02, 64.0, 0.85
	const maxPushChecks = 24
	bs := f.bs
	for ; n > 0 && f.left > 0; n, f.left = n-1, f.left-1 {
		for i := range f.head {
			f.head[i] = -1
		}
		for k := range bs {
			cx := int(math.Floor(bs[k].x / cell))
			cy := int(math.Floor(bs[k].y / cell))
			bs[k].cx, bs[k].cy = cx, cy
			bkt := forceBucket(cx, cy)
			f.next[k] = f.head[bkt]
			f.head[bkt] = int32(k)
		}
		edgeWork := 0
		for k := range bs {
			b := &bs[k]
			cx, cy := b.cx, b.cy
			checks := 0
			for dx := -1; dx <= 1 && checks < maxPushChecks; dx++ {
				for dy := -1; dy <= 1 && checks < maxPushChecks; dy++ {
					tx, ty := cx+dx, cy+dy
					for o := f.head[forceBucket(tx, ty)]; o >= 0 && checks < maxPushChecks; o = f.next[o] {
						oi := int(o)
						if oi == k || bs[oi].cx != tx || bs[oi].cy != ty {
							continue
						}
						checks++
						ox, oy := b.x-bs[oi].x, b.y-bs[oi].y
						d2 := ox*ox + oy*oy + 0.01
						if d2 < cell*cell {
							g := push / d2
							b.vx += ox * g
							b.vy += oy * g
						}
					}
				}
			}
			for _, o := range b.neighbours {
				if edgeWork >= MaxForceEdges {
					break
				}
				edgeWork++
				ox, oy := bs[o].x-b.x, bs[o].y-b.y
				d := math.Sqrt(ox*ox + oy*oy + 0.01)
				g := pull * (d - rest) / d
				b.vx += ox * g
				b.vy += oy * g
			}
			b.vx -= (b.x - CanvasCX) * 0.0008 // a weak pull to the middle keeps the groups on one screen
			b.vy -= (b.y - CanvasCY) * 0.0008
		}
		for k := range bs {
			b := &bs[k]
			b.vx, b.vy = b.vx*damp, b.vy*damp
			b.vx = math.Max(-40, math.Min(40, b.vx))
			b.vy = math.Max(-40, math.Min(40, b.vy))
			b.x = math.Max(48, math.Min(CanvasW-48, b.x+b.vx))
			b.y = math.Max(48, math.Min(CanvasH-48, b.y+b.vy))
		}
	}
	for k := range bs {
		pts[k] = pt{x: bs[k].x, y: bs[k].y}
	}
	return f.left
}

// The orbit's look, as the HUD web page's CFG block holds it.
const (
	orbitTilt = 0.38
	orbitR    = 300.0
	orbitSpin = 0.021 // a frame's turn, at OrbitFrames frames a second
)

package docview

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ngChunkMaxBytes = 3800      // safely below ai's 4096-byte TextBytes cap per gchunk leaf
	ngTotalMaxBytes = 420 << 10 // safely below ai's 512 KiB TreeBytes cap including chrome & JSON framing
)

// AllTabs are every tab shown on the HUD toolbar: the 6 interactive 2D/3D canvas graph layouts plus Directory and Recent.
var AllTabs = []string{"rings", "circle", "areas", "links", "timeline", "orbit", "list", "recent"}

// TabLabel is the display label of any toolbar tab.
func TabLabel(l string) string {
	switch l {
	case "orbit":
		return "3D Orbit"
	case "list":
		return "Directory"
	case "recent":
		return "Recent"
	default:
		return LayoutLabel(l)
	}
}

func isListTab(l string) bool {
	return l == "list" || l == "recent"
}

func ngClean(s string) string {
	if !strings.ContainsAny(s, "\t\r\n") {
		return s
	}
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)
}

// buildNetGraphChunks serializes all indexed docs and links into bounded UTF-8 gchunk leaves once per index stamp.
// Row format: idx\tid\ttitle\tgroup\tkind\tchanged\t\tlinks(base36 comma-separated).
func (v *View) buildNetGraphChunks() {
	v.ngChunks = nil
	v.ngDrawn = 0
	if len(v.docs) == 0 {
		return
	}
	// If the full corpus would exceed ngTotalMaxBytes, prioritize highest-degree docs first so hubs always fit.
	order := make([]int, 0, v.docCount)
	for i := range v.docs {
		if v.docs[i].ID != "" {
			order = append(order, i)
		}
	}
	var chunks []Node
	var cur []byte
	var row []byte
	totalBytes := 0
	flush := func() {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Node{
			Kind: "gchunk",
			Key:  "gc" + strconv.Itoa(len(chunks)),
			Text: string(cur),
		})
		cur = cur[:0]
	}
	for _, i := range order {
		d := v.docs[i]
		row = row[:0]
		row = strconv.AppendInt(row, int64(i), 10)
		row = append(row, '\t')
		row = append(row, ngClean(d.ID)...)
		row = append(row, '\t')
		row = append(row, ngClean(short(d.Title, 110))...)
		row = append(row, '\t')
		row = append(row, ngClean(d.Repo)...)
		row = append(row, '\t')
		row = append(row, ngClean(d.Kind)...)
		row = append(row, '\t')
		row = append(row, ngClean(d.Changed)...)
		row = append(row, '\t', '\t')
		first := true
		const maxRowLinks = 256
		nLinks := 0
		var seen map[int]struct{}
		if len(d.Links) > 1 {
			seen = make(map[int]struct{}, min(len(d.Links), maxRowLinks))
		}
		for _, to := range d.Links {
			if to < 0 || to >= len(v.docs) || to == i || v.docs[to].ID == "" {
				continue
			}
			if seen != nil {
				if _, dup := seen[to]; dup {
					continue
				}
				seen[to] = struct{}{}
			}
			if nLinks >= maxRowLinks || len(row) >= ngChunkMaxBytes-16 {
				break
			}
			if !first {
				row = append(row, ',')
			}
			first = false
			row = strconv.AppendInt(row, int64(to), 36)
			nLinks++
		}
		if len(row) > ngChunkMaxBytes {
			cut := ngChunkMaxBytes
			for cut > 0 && (row[cut]&0xc0) == 0x80 {
				cut--
			}
			row = row[:cut]
		}
		need := len(row)
		if len(cur) > 0 {
			need++
		}
		if totalBytes+need > ngTotalMaxBytes {
			break
		}
		if len(cur) > 0 && len(cur)+need > ngChunkMaxBytes {
			flush()
			need = len(row)
		}
		if len(cur) > 0 {
			cur = append(cur, '\n')
		}
		cur = append(cur, row...)
		totalBytes += need
		v.ngDrawn++
	}
	flush()
	v.ngChunks = chunks
}

func (v *View) visibleCounts() (docs, between int) {
	if v.repo == "" && v.kind == "" {
		return v.ngDrawn, v.links
	}
	if v.statsStamp == v.stamp && v.statsRepo == v.repo && v.statsKind == v.kind {
		return v.statsDocs, v.statsBetween
	}
	in := make([]bool, len(v.docs))
	for i, d := range v.docs {
		if d.ID == "" {
			continue
		}
		if (v.repo == "" || d.Repo == v.repo) && (v.kind == "" || d.Kind == v.kind) {
			in[i] = true
			docs++
		}
	}
	for i, d := range v.docs {
		if !in[i] {
			continue
		}
		for _, to := range d.Links {
			if to >= 0 && to < len(in) && in[to] {
				between++
			}
		}
	}
	v.statsStamp, v.statsRepo, v.statsKind = v.stamp, v.repo, v.kind
	v.statsDocs, v.statsBetween = docs, between
	return docs, between
}

func (v *View) netgraphNode() Node {
	layout := v.layout
	if isListTab(layout) {
		layout = "rings"
	}
	names := "0"
	if v.names {
		names = "1"
	}
	motion := "0"
	if v.motion {
		motion = "1"
	}
	nowStr := ""
	if !v.now.IsZero() {
		nowStr = v.now.UTC().Format(time.RFC3339)
	}
	return Node{
		Kind: "netgraph",
		Key:  "graph",
		Attrs: []Attr{
			{"layout", layout},
			{"stamp", v.stamp},
			{"group", v.repo},
			{"kind", v.kind},
			{"kinds", strings.Join(KindOrder, " ")},
			{"names", names},
			{"motion", motion},
			{"fit", strconv.Itoa(v.fitSeq)},
			{"now", nowStr},
			{"label", "The docs and the links between them"},
			{"empty", "No doc passes the filters."},
		},
		Kids: v.ngChunks,
	}
}

// directoryView renders the Directory or Recently Changed clickable doc table, honoring active repo/kind filters.
func (v *View) directoryView(recent bool) Node {
	const maxRows = 160
	idxs := make([]int, 0, min(v.docCount, 256))
	for i, d := range v.docs {
		if d.ID == "" {
			continue
		}
		if (v.repo == "" || d.Repo == v.repo) && (v.kind == "" || d.Kind == v.kind) {
			idxs = append(idxs, i)
		}
	}
	if recent {
		sort.Slice(idxs, func(a, b int) bool {
			da, db := v.docs[idxs[a]], v.docs[idxs[b]]
			if da.Changed != db.Changed {
				return da.Changed > db.Changed
			}
			return da.ID < db.ID
		})
	} else {
		sort.Slice(idxs, func(a, b int) bool {
			da, db := v.docs[idxs[a]], v.docs[idxs[b]]
			if da.Repo != db.Repo {
				return da.Repo < db.Repo
			}
			if da.Kind != db.Kind {
				return da.Kind < db.Kind
			}
			return da.ID < db.ID
		})
	}
	box := Node{Kind: "col", Key: "directory"}
	title := "DIRECTORY"
	if recent {
		title = "RECENTLY CHANGED"
	}
	shown := min(len(idxs), maxRows)
	head := title + " · " + fmtInt(len(idxs)) + " DOCS"
	if len(idxs) > shown {
		head += " · FIRST " + fmtInt(shown) + " SHOWN · FILTER BY REPO OR KIND"
	}
	box.Kids = append(box.Kids, text("dhead", head, cls("small muted")))
	if len(idxs) == 0 {
		box.Kids = append(box.Kids, text("dnone", "No doc passes the filters.", cls("muted")))
		return box
	}
	for _, idx := range idxs[:shown] {
		d := v.docs[idx]
		meta := d.Repo + " · " + d.Kind + " · " + d.Changed + " · " + strconv.Itoa(v.deg[idx]) + " links · " + d.ID
		card := Node{Kind: "col", Kids: []Node{
			text("", short(d.Title, 140)),
			text("", meta, cls("small muted mono")),
		}}
		box.Kids = append(box.Kids, Node{
			Kind:  "row",
			Key:   "dir-" + strconv.Itoa(idx),
			Attrs: []Attr{{"click", "1"}, cls("card")},
			Kids:  []Node{card},
		})
	}
	return box
}

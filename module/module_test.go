//go:build !wasip1

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"github.com/tensorwire/hud/docview"
	"github.com/tensorwire/hud/internal/corpus"
	"github.com/tensorwire/hud/internal/docs"
)

// The bounds that ai's mod guards hold a module to (ai harness/agentui/limits.go and module.go).
// Hook timeouts stay at 30s (a hang guard only, never a sub-10s wall-clock assertion on a shared host).
// Compute cost per hook is bounded deterministically by counting guest WASM function calls through
// wazero's experimental.FunctionListener.
//
// Derivation of maxHookCalls: ai's HookDueMax is 100 ms. On a 2010-era x86_64 host without listener
// overhead, JSON-heavy answer hooks (16 KiB doc part and 100-doc index pages) run at ~520 ns per guest
// call (41.4 ms for 83,501 calls; 31.2 ms for 59,654 calls), search answers run at ~349 ns per guest
// call (49.1 ms for 140,724 calls, the peak hook), and sliced scene-build ticks run at ~200 ns per
// guest call (26.1 ms for 130,778 calls). 100 ms / 520 ns/call = 192,307 calls, rounded down to 190,000
// so no hook can grow past HookDueMax on that hardware class (~26% headroom over today's 140,724 peak).
//
// Named limit: a flat call-free loop inside a single function makes zero guest function calls and does
// not increment this counter; only the test timeout catches a call-free spin.
const (
	memoryPages  = 512              // 32 MiB of memory
	hookDue      = 30 * time.Second // hang guard only
	initDue      = 30 * time.Second // _initialize hang guard
	inputBytes   = 512 << 10        // one hook's input
	callBytes    = 4096             // one host call's request
	maxInFlight  = 16               // ai's bound on reads in flight per view
	maxHookCalls = 190_000          // derived from 100 ms HookDueMax / 520 ns per guest call (peak today: 140,724)
)

// callCounter counts guest WASM function calls via wazero's experimental.FunctionListener.
type callCounter struct {
	n atomic.Int64
}

func (c *callCounter) NewFunctionListener(def api.FunctionDefinition) experimental.FunctionListener {
	if def.GoFunction() != nil {
		return nil // count guest WASM functions only, not host imports
	}
	return c
}

func (c *callCounter) Before(context.Context, api.Module, api.FunctionDefinition, []uint64, experimental.StackIterator) {
	c.n.Add(1)
}

func (c *callCounter) After(context.Context, api.Module, api.FunctionDefinition, []uint64) {}
func (c *callCounter) Abort(context.Context, api.Module, api.FunctionDefinition, error)    {}

// buildModule builds this folder for wasip1 as a reactor, as the stage command does, and answers its bytes.
func buildModule(t *testing.T) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "mod.wasm")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-buildmode=c-shared", "-trimpath", "-o", out, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOWORK=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the module: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type req struct {
	id    uint32
	read  string
	args  map[string]string
	every uint32
}

// guard runs the module as ai does: wazero with the memory bound, WASI with no socket, and the "ai" host calls call
// and watch, which the manifest names. Each hook enforces ai's input, output, memory, in-flight read and guest-call bounds.
type guard struct {
	t           *testing.T
	ctx         context.Context
	rt          wazero.Runtime
	inbuf       api.Function
	view        api.Function
	mem         api.Memory
	counter     *callCounter
	next        uint32
	waiting     []req
	maxInFlight int
	indexPages  int
	peakCalls   int64
	peakOp      string
	index       *docs.Index // the one index of the guard's corpus, built at its first index read
}

// wasmHost holds one compiled wazero runtime and module shared across sub-instances in a test
// so the 3.9 MiB WASM binary compiles once instead of twice.
type wasmHost struct {
	ctx      context.Context
	rt       wazero.Runtime
	compiled wazero.CompiledModule
	counter  *callCounter
	active   *guard
	seq      int
}

func compileHost(t *testing.T, wasm []byte) *wasmHost {
	t.Helper()
	counter := &callCounter{}
	ctx := experimental.WithFunctionListenerFactory(context.Background(), counter)
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(memoryPages).WithCloseOnContextDone(true))
	t.Cleanup(func() { rt.Close(ctx) })
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
	// The compile of the 3.9 MiB module is most of the package's time on one core, so it uses every core of the test.
	compiled, err := rt.CompileModule(experimental.WithCompilationWorkers(ctx, runtime.GOMAXPROCS(0)), wasm)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range compiled.ImportedFunctions() {
		mod, name, _ := f.Import()
		switch {
		case mod == "ai" && (name == "call" || name == "watch"):
		case mod == wasi_snapshot_preview1.ModuleName && !strings.HasPrefix(name, "sock_"):
		default:
			t.Fatalf("the module imports %s.%s, which ai refuses for a manifest of the host calls call and watch", mod, name)
		}
	}
	h := &wasmHost{ctx: ctx, rt: rt, compiled: compiled, counter: counter}
	ask := func(m api.Module, p, n, every uint32) uint32 {
		g := h.active
		if g == nil || n > callBytes {
			return 0
		}
		b, ok := m.Memory().Read(p, n)
		if !ok {
			return 0
		}
		var r struct {
			Read string            `json:"read"`
			Args map[string]string `json:"args"`
		}
		if json.Unmarshal(b, &r) != nil || r.Read != docview.Tool || len(r.Args) > 16 {
			return 0
		}
		g.next++
		g.waiting = append(g.waiting, req{g.next, r.Read, r.Args, every})
		if len(g.waiting) > g.maxInFlight {
			g.maxInFlight = len(g.waiting)
		}
		return g.next
	}
	b := rt.NewHostModuleBuilder("ai")
	b.NewFunctionBuilder().WithFunc(func(_ context.Context, m api.Module, p, n uint32) uint32 { return ask(m, p, n, 0) }).Export("call")
	b.NewFunctionBuilder().WithFunc(func(_ context.Context, m api.Module, p, n, ms uint32) uint32 {
		if ms < 1000 || ms > 300000 {
			return 0
		}
		return ask(m, p, n, ms)
	}).Export("watch")
	if _, err := b.Instantiate(ctx); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *wasmHost) start(t *testing.T) *guard {
	t.Helper()
	h.seq++
	g := &guard{t: t, ctx: h.ctx, rt: h.rt, counter: h.counter}
	h.active = g
	inst, err := h.rt.InstantiateModule(h.ctx, h.compiled, wazero.NewModuleConfig().WithName(fmt.Sprintf("hud-%d", h.seq)).WithStartFunctions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { inst.Close(h.ctx) })
	if f := inst.ExportedFunction("_initialize"); f != nil {
		ictx, cancel := context.WithTimeout(h.ctx, initDue)
		_, err := f.Call(ictx)
		cancel()
		if err != nil {
			t.Fatalf("_initialize: %v", err)
		}
	}
	g.inbuf, g.view, g.mem = inst.ExportedFunction("inbuf"), inst.ExportedFunction("view"), inst.Memory()
	if g.inbuf == nil || g.view == nil {
		t.Fatal("the module exports no inbuf or view")
	}
	return g
}

// hook runs one call of the view hook under the hang guard and checks its deterministic guest-call budget.
func (g *guard) hook(op string, ev *docview.Event) []byte {
	g.t.Helper()
	in := map[string]any{"op": op, "view": "docs"}
	if ev != nil {
		in["event"] = ev
	}
	b, _ := json.Marshal(in)
	if len(b) > inputBytes {
		g.t.Fatalf("a hook input of %d bytes, past ai's bound", len(b))
	}
	res, err := g.inbuf.Call(g.ctx)
	if err != nil {
		g.t.Fatal(err)
	}
	p, capn := uint32(res[0]>>32), uint32(res[0])
	if uint32(len(b)) > capn || !g.mem.Write(p, b) {
		g.t.Fatalf("the input buffer holds %d bytes, and the hook needs %d", capn, len(b))
	}
	ctx, cancel := context.WithTimeout(g.ctx, hookDue)
	before := g.counter.n.Load()
	res, err = g.view.Call(ctx, uint64(len(b)))
	used := g.counter.n.Load() - before
	cancel()
	if err != nil {
		g.t.Fatalf("the %s hook failed: %v", op, err)
	}
	label := op
	if ev != nil {
		label += " " + ev.Kind
	}
	if used > g.peakCalls {
		g.peakCalls, g.peakOp = used, label
	}
	if used > maxHookCalls {
		g.t.Errorf("the %s hook made %d guest calls, over budget %d", label, used, maxHookCalls)
	}
	op2, on := uint32(res[0]>>32), uint32(res[0])
	if on > docview.TreeBytes {
		g.t.Fatalf("the %s hook answered %d bytes", op, on)
	}
	out, ok := g.mem.Read(op2, on)
	if !ok {
		g.t.Fatal("the hook answered a range outside its memory")
	}
	return append([]byte(nil), out...)
}

// pump answers each read that waits with the read tool's own op, as ai's session does, until none waits.
// A guard pumps one corpus that never changes, so it builds the index once and answers every index page from it.
func (g *guard) pump(c docs.Config) {
	g.t.Helper()
	now := time.Now()
	for len(g.waiting) > 0 {
		if len(g.waiting) > maxInFlight {
			g.t.Fatalf("reads in flight %d exceeds ai's bound %d", len(g.waiting), maxInFlight)
		}
		batch := g.waiting
		g.waiting = nil
		for _, r := range batch {
			var ans any
			var ok bool
			if r.args["op"] == "index" {
				if r.every == 0 {
					g.indexPages++
				}
				if g.index == nil {
					g.index = docs.Build(c, docs.NewTimes(""))
				}
				page, _ := strconv.Atoi(r.args["page"])
				ans, ok = docs.Page(g.index, page, now), true
			} else {
				page, _ := strconv.Atoi(r.args["page"])
				at, _ := strconv.Atoi(r.args["at"])
				ans, ok = docs.Op(c, r.args["op"], page, at, r.args["q"], r.args["path"], "", now)
			}
			if !ok {
				g.t.Fatalf("the module asked the op %q", r.args["op"])
			}
			b, _ := json.Marshal(ans)
			g.hook("event", &docview.Event{Key: strconv.Itoa(int(r.id)), Kind: "answer", Value: string(b)})
		}
	}
}

type treeNode struct {
	Kind  string            `json:"kind"`
	Key   string            `json:"key"`
	Text  string            `json:"text"`
	Attrs map[string]string `json:"attrs"`
	Kids  []treeNode        `json:"kids"`
}

type treeResp struct {
	Tree treeNode `json:"tree"`
}

type treeMetrics struct {
	nodes      int
	depth      int
	docNodes   int
	edges      int
	orbitDocs  int
	orbitLines int
	drawing    bool
}

func walkTree(n treeNode, depth int, m *treeMetrics) {
	m.nodes++
	if depth > m.depth {
		m.depth = depth
	}
	switch n.Kind {
	case "gchunk":
		for _, ln := range strings.Split(n.Text, "\n") {
			if ln != "" {
				m.docNodes++
				if f := strings.Split(ln, "\t"); len(f) >= 8 && f[7] != "" {
					m.edges += strings.Count(f[7], ",") + 1
				}
			}
		}
	case "op":
		if n.Attrs["do"] == "line" {
			m.orbitLines++
		}
		if strings.HasPrefix(n.Key, "o") && len(n.Key) > 1 && n.Key[1] >= '0' && n.Key[1] <= '9' {
			m.orbitDocs++
		}
	case "text":
		if n.Key == "settle" && strings.HasPrefix(n.Text, "drawing ") {
			m.drawing = true
		}
	}
	for _, k := range n.Kids {
		walkTree(k, depth+1, m)
	}
}

func (g *guard) settleRender() (string, treeMetrics, int) {
	g.t.Helper()
	out, m := g.render()
	frames := 0
	for m.drawing {
		if frames >= 40 {
			g.t.Fatalf("scene build did not settle in %d frames", frames)
		}
		g.hook("event", &docview.Event{Kind: "frame", Key: "tick", Value: strconv.Itoa(frames)})
		frames++
		out, m = g.render()
	}
	return out, m, frames
}

func (g *guard) render() (string, treeMetrics) {
	g.t.Helper()
	b := g.hook("render", nil)
	var x treeResp
	if err := json.Unmarshal(b, &x); err != nil || x.Tree.Kind != "col" {
		g.t.Fatalf("render answered no tree: %v\n%.300s", err, b)
	}
	var m treeMetrics
	walkTree(x.Tree, 1, &m)
	if m.nodes > docview.TreeNodes {
		g.t.Errorf("render tree has %d nodes, over ai's bound %d", m.nodes, docview.TreeNodes)
	}
	if m.depth > docview.TreeDepth {
		g.t.Errorf("render tree has depth %d, over ai's bound %d", m.depth, docview.TreeDepth)
	}
	return string(b), m
}

// writeDenseEdgeCorpus creates 60 small docs where each doc links to 30 others (1,800 directed edges).
// Even without MaxEdges, 60 docs + 1,800 edges fit well inside TreeBytes (512 KiB) and TreeNodes (5,000),
// so a regression dropping MaxEdges trips the edges cap directly rather than TreeBytes.
func writeDenseEdgeCorpus(t *testing.T) docs.Config {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "dense")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const nDocs = 60
	const linksPerDoc = 30
	for i := 0; i < nDocs; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "# Dense %02d\n\n", i)
		for j := 1; j <= linksPerDoc; j++ {
			target := (i + j) % nDocs
			fmt.Fprintf(&b, "See [d%02d](d%02d.md).\n", target, target)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("d%02d.md", i)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	graph := true
	return docs.Config{
		Roots: []docs.Root{{Name: "dense", Repo: "dense", Path: dir, Kind: "doc", Graph: &graph}},
	}
}

// TestTheModuleKeepsAisDeadlineAndBoundsOnALargeIndex: the module, built as ai builds it, runs under ai's guards on a
// 1,000-doc index (857 graph docs, the least round count past MaxDrawn=800, spanning multiple pages) and on a 60-doc dense-edge corpus (1,800 links, where
// MaxEdges=1200 trips well below TreeBytes). Asserts deterministic compute and output bounds on every hook (guest
// WASM function calls via experimental.FunctionListener, tree bytes/nodes/depth, MaxDrawn, MaxEdges, MaxOrbitArc,
// paged index reads, and reads in flight) instead of a sub-10s wall-clock threshold.
func TestTheModuleKeepsAisDeadlineAndBoundsOnALargeIndex(t *testing.T) {
	wasm := buildModule(t)
	host := compileHost(t, wasm)

	// Dense-edge case runs first: 60 docs x 30 links = 1,800 directed edges (~145 KiB uncapped, well
	// below TreeBytes=512 KiB and TreeNodes=5,000), so dropping MaxEdges trips the edges assertion
	// directly before TreeBytes on the larger corpus can fail.
	denseCfg := writeDenseEdgeCorpus(t)
	gd := host.start(t)
	gd.hook("mount", nil)
	gd.pump(denseCfg)
	_, dm, _ := gd.settleRender()
	if dm.docNodes != 60 {
		t.Errorf("dense-edge graph emitted %d doc rows, want 60", dm.docNodes)
	}
	if dm.edges < 1800 {
		t.Errorf("dense-edge graph emitted %d links, want >= 1800 (uncapped netgraph)", dm.edges)
	}
	t.Logf("dense-edge peak hook guest calls: %d (%s), budget %d", gd.peakCalls, gd.peakOp, maxHookCalls)

	// 6 of the corpus's 7 roots are graph roots (857 topic docs + 5 bound-test docs in gamma = 862); all emit in 0 frames.
	c, err := corpus.Write(t.TempDir(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	g := host.start(t)
	g.hook("mount", nil)
	if len(g.waiting) != 2 || g.waiting[1].every != docview.WatchMS {
		t.Fatalf("the mount asked %+v, want page 0 and its watch", g.waiting)
	}
	g.pump(c)
	if g.indexPages < 4 {
		t.Errorf("loaded 1000 docs in %d index pages, want paged reads (>= 4 pages)", g.indexPages)
	}
	out, first, settleFrames := g.settleRender()
	if !strings.Contains(out, "docs drawn") {
		t.Fatalf("the first render shows no counts: %.400s", out)
	}
	const wantCorpusGraphDocs = 862
	if first.docNodes != wantCorpusGraphDocs {
		t.Errorf("unfiltered 1000-doc netgraph emitted %d doc rows, want all %d", first.docNodes, wantCorpusGraphDocs)
	}
	if settleFrames != 0 {
		t.Errorf("1000-doc initial rings took %d frames to settle, want 0", settleFrames)
	}
	t.Logf("1000-doc initial rings settled in %d frames", settleFrames)
	for _, l := range docview.Layouts {
		g.hook("event", &docview.Event{Kind: "click", Key: "tab-" + l})
		_, lm, lf := g.settleRender()
		t.Logf("layout %s settled in %d frames", l, lf)
		if lf != 0 {
			t.Errorf("layout %s took %d frames to settle, want 0", l, lf)
		}
		if lm.docNodes != wantCorpusGraphDocs {
			t.Errorf("layout %s emitted %d docs, want all %d", l, lm.docNodes, wantCorpusGraphDocs)
		}
	}
	g.hook("event", &docview.Event{Kind: "click", Key: "motion"})
	g.render()
	g.hook("event", &docview.Event{Kind: "input", Key: "find", Value: "part topic"})
	g.hook("event", &docview.Event{Kind: "key", Key: "find", Value: "change"})
	g.pump(c)
	if out, _ := g.render(); !strings.Contains(out, "DOCS CONTAIN") {
		t.Fatalf("the search shows no hits: %.400s", out)
	}
	g.hook("event", &docview.Event{Kind: "key", Key: "find", Value: "Escape"})
	g.hook("event", &docview.Event{Kind: "click", Key: "tab-rings"})
	g.hook("event", &docview.Event{Kind: "click", Key: "graph", Value: "node:alpha/topic-0005.md"})
	g.pump(c)
	g.render()
	// the large doc: its id goes through the escaped path, and its 300 KiB come back through the hook's input
	g.hook("event", &docview.Event{Kind: "click", Key: "close"})
	g.hook("event", &docview.Event{Kind: "input", Key: "find", Value: "big notes"})
	g.hook("event", &docview.Event{Kind: "key", Key: "find", Value: "Enter"})
	g.pump(c)
	g.render()
	g.hook("event", &docview.Event{Kind: "click", Key: "hit-0"})
	g.pump(c)
	if out, _ := g.render(); !strings.Contains(out, "The reader shows lines 1 to ") {
		t.Fatalf("the big doc does not show: %.400s", out)
	}
	g.hook("event", &docview.Event{Kind: "click", Key: "next"})
	g.pump(c)
	g.render()
	if g.maxInFlight > maxInFlight {
		t.Errorf("peak in-flight reads %d exceeds ai's bound %d", g.maxInFlight, maxInFlight)
	}
	t.Logf("large-index peak hook guest calls: %d (%s), budget %d", g.peakCalls, g.peakOp, maxHookCalls)
}

// TestAMountAfterUnmountResetsTheFilterAndNeverPanicsOnAnEventWithNoMount guards module/main.go's view hook: ai
// reuses one compiled module instance across a page's own mount/unmount cycles, so a session's filter and reader
// state must not leak into the next session's mount. It also guards that an "event" or "render" hook with no mount
// yet allocates its own view instead of dereferencing a nil v. Mutant: change "mount" back to v.Mount() on the
// module's one package-level v (drop the reassignment to docview.New(host{})): the first mount still passes, but
// the second mount after unmount keeps the "beta" filter from the first session.
func TestAMountAfterUnmountResetsTheFilterAndNeverPanicsOnAnEventWithNoMount(t *testing.T) {
	wasm := buildModule(t)
	host := compileHost(t, wasm)
	c, err := corpus.Write(t.TempDir(), 60)
	if err != nil {
		t.Fatal(err)
	}
	g := host.start(t)

	// An event or a render before any mount: no nil-v panic, and it allocates its own view (a tree comes back).
	g.hook("event", &docview.Event{Kind: "click", Key: "repo-beta"})
	if out, _ := g.render(); !strings.Contains(out, `"tree":{"kind":"col"`) {
		t.Fatalf("a render with no mount did not allocate a fresh view: %.300s", out)
	}

	g.hook("unmount", nil)
	g.hook("mount", nil)
	g.pump(c)
	if out, _ := g.render(); !strings.Contains(out, `"fold":"Filters and view · all repos · all kinds · names on"`) {
		t.Fatalf("the first real mount's filter fold is not the default: %.300s", out)
	}
	g.hook("event", &docview.Event{Kind: "click", Key: "repo-beta"})
	if out, _ := g.render(); !strings.Contains(out, `"fold":"Filters and view · beta · all kinds · names on"`) {
		t.Fatalf("the click did not set the repo filter to beta: %.300s", out)
	}

	g.hook("unmount", nil)
	g.hook("mount", nil)
	g.pump(c)
	if out, _ := g.render(); !strings.Contains(out, `"fold":"Filters and view · all repos · all kinds · names on"`) {
		t.Fatalf("a mount after unmount still carries the earlier session's filter: %.300s", out)
	}
}

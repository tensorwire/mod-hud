//go:build wasip1

// Command module is the HUD plugin's module: the Docs view (package docview) under ai's mod guards. ai builds it from
// this folder for wasip1 as a reactor (-buildmode=c-shared), loads it in wazero, and calls its two exports:
//
//   - inbuf answers the place and the size of the buffer that ai writes each hook's input into;
//   - view is the one hook: it takes the input's length, and answers the place and the length of its output.
//
// The input is {"op": "mount" | "event" | "render" | "unmount", "view", "args", "event"}. Only render answers bytes: the
// tree, as {"tree": ...}. The module links two host calls of ai, call and watch, which its manifest names, and reads
// only the read tool tool:hud-docs, which the manifest's reads name.
package main

import (
	"encoding/json"
	"unsafe"

	"github.com/tensorwire/hud/docview"
)

// in is the hook's input buffer. ai bounds a hook's input at 512 KiB, because an answer event carries a read's answer.
var (
	in  [1 << 20]byte
	out []byte
	v   *docview.View
)

//go:wasmimport ai call
func aiCall(p, n uint32) uint32

//go:wasmimport ai watch
func aiWatch(p, n, ms uint32) uint32

// host links the view's reads to ai's host calls.
type host struct{}

func request(read string, args map[string]string) []byte {
	b, _ := json.Marshal(map[string]any{"read": read, "args": args})
	return b
}

func (host) Call(read string, args map[string]string) uint32 {
	b := request(read, args)
	return aiCall(uint32(uintptr(unsafe.Pointer(&b[0]))), uint32(len(b)))
}

func (host) Watch(read string, args map[string]string, ms uint32) uint32 {
	b := request(read, args)
	return aiWatch(uint32(uintptr(unsafe.Pointer(&b[0]))), uint32(len(b)), ms)
}

//go:wasmexport inbuf
func inbuf() uint64 {
	return uint64(uintptr(unsafe.Pointer(&in[0])))<<32 | uint64(len(in))
}

type input struct {
	Op    string            `json:"op"`
	View  string            `json:"view"`
	Event *docview.Event    `json:"event"`
	Args  map[string]string `json:"args"`
}

//go:wasmexport view
func view(n uint32) uint64 {
	out = out[:0]
	res, recovered := runWithRecover(func() []byte {
		var x input
		if n > uint32(len(in)) || json.Unmarshal(in[:n], &x) != nil {
			return nil
		}
		switch x.Op {
		case "mount":
			v = docview.New(host{})
			v.Mount()
		case "event":
			if v != nil && x.Event != nil {
				v.Event(*x.Event)
			}
		case "render":
			if v == nil {
				v = docview.New(host{})
				v.Mount()
			}
			return docview.AppendJSON(out, v.Render())
		case "unmount":
			v = nil
			return nil
		}
		return nil
	})
	if recovered || len(res) == 0 {
		out = out[:0]
		return 0
	}
	out = res
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

func main() {}

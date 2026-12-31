package docview

import (
	"strconv"
	"unicode/utf8"
)

// Node is one node of the tree that the module answers: a kind of the UI kit, its key, its text, its attributes and
// its kids. The attributes keep their order, so the same state writes the same bytes.
type Node struct {
	Kind  string
	Key   string
	Text  string
	Attrs []Attr
	Kids  []Node

	raw                []byte // the node as JSON, written ahead (graph.go); Kids are then empty
	rawNodes, rawDepth int
}

// Attr is one attribute of a node.
type Attr struct{ K, V string }

// Attr answers the value of the attribute k, or "".
func (n Node) Attr(k string) string {
	for _, a := range n.Attrs {
		if a.K == k {
			return a.V
		}
	}
	return ""
}

// The limits of one tree, as ai's check holds them (ai harness/agentui/limits.go). A tree past one is refused or cut,
// so the module holds itself below each one.
const (
	TreeBytes = 512 << 10
	TreeNodes = 5000
	TreeDepth = 32
	TextBytes = 4096
	AttrBytes = 1024
	KeyBytes  = 128
)

// Count answers the nodes of the tree n and its depth.
func Count(n Node) (nodes, depth int) {
	if n.raw != nil {
		return n.rawNodes, n.rawDepth
	}
	nodes, depth = 1, 1
	for _, k := range n.Kids {
		kn, kd := Count(k)
		nodes += kn
		depth = max(depth, kd+1)
	}
	return
}

// AppendJSON appends the answer of the hook's op render, {"tree": n}, to b. It writes the JSON by hand, because the
// hook has at most 100 ms and encoding/json is slow in a module.
func AppendJSON(b []byte, n Node) []byte {
	b = append(b, `{"tree":`...)
	b = appendNode(b, n)
	return append(b, '}')
}

func appendNode(b []byte, n Node) []byte {
	if n.raw != nil {
		return append(b, n.raw...)
	}
	b = append(b, `{"kind":`...)
	b = appendString(b, n.Kind)
	if n.Key != "" {
		b = append(b, `,"key":`...)
		b = appendString(b, n.Key)
	}
	if n.Text != "" {
		b = append(b, `,"text":`...)
		b = appendString(b, n.Text)
	}
	if len(n.Attrs) > 0 {
		b = append(b, `,"attrs":{`...)
		for i, a := range n.Attrs {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendString(b, a.K)
			b = append(b, ':')
			b = appendString(b, a.V)
		}
		b = append(b, '}')
	}
	if len(n.Kids) > 0 {
		b = append(b, `,"kids":[`...)
		for i, k := range n.Kids {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendNode(b, k)
		}
		b = append(b, ']')
	}
	return append(b, '}')
}

// appendString appends s as a JSON string. A byte that is not UTF-8 becomes U+FFFD, as encoding/json writes it.
// Clean ASCII runs are copied in spans rather than byte by byte.
func appendString(b []byte, s string) []byte {
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != '\\' {
				i++
				continue
			}
			if start < i {
				b = append(b, s[start:i]...)
			}
			switch {
			case c == '"' || c == '\\':
				b = append(b, '\\', c)
			case c == '\n':
				b = append(b, '\\', 'n')
			case c == '\r':
				b = append(b, '\\', 'r')
			case c == '\t':
				b = append(b, '\\', 't')
			default:
				b = append(b, '\\', 'u', '0', '0', "0123456789abcdef"[c>>4], "0123456789abcdef"[c&15])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			if start < i {
				b = append(b, s[start:i]...)
			}
			b = append(b, `\ufffd`...)
			i += size
			start = i
		case r == '\u2028' || r == '\u2029':
			if start < i {
				b = append(b, s[start:i]...)
			}
			b = append(b, `\u202`...)
			b = append(b, "89"[r-'\u2028'])
			i += size
			start = i
		default:
			i += size
		}
	}
	if start < len(s) {
		b = append(b, s[start:]...)
	}
	return append(b, '"')
}

// num writes a number of a layout as a short text: whole units, which the canvas draws as its own units.
func num(f float64) string { return strconv.FormatInt(int64(f+copySign(0.5, f)), 10) }

func copySign(a, f float64) float64 {
	if f < 0 {
		return -a
	}
	return a
}

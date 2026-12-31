package docs

import (
	"time"

	"github.com/tensorwire/hud/internal/wire"
)

// Ops are the ops of the read tool, as its template's choice names them.
var Ops = []string{"index", "search", "read"}

// Op runs one op of the read tool on the config c and answers its answer: a wire.IndexPage, a wire.Search or a
// wire.Read. page, at, q and path are the op's inputs in the escaped form of wire.Escape, where "-" is an input that is
// not used. cache is the folder of the git times' cache, or "". ok is false for an op outside Ops.
func Op(c Config, op string, page, at int, q, path, cache string, now time.Time) (ans any, ok bool) {
	switch op {
	case "index":
		return Page(BuildCached(c, cache), page, now), true
	case "search":
		text, ok := unescape(q)
		if !ok {
			return wire.Search{V: wire.Version, Hits: []wire.Hit{}, Error: "the query is not in the escaped form"}, true
		}
		return Search(BuildCached(c, cache), text), true
	case "read":
		id, ok := unescape(path)
		if !ok || id == "" {
			return wire.Read{V: wire.Version, Error: "the doc id is not in the escaped form"}, true
		}
		return Read(c, id, at), true
	}
	return nil, false
}

// unescape reads an input in the form of wire.Escape. "-" is an input that is not used, so it reads as "".
func unescape(s string) (string, bool) {
	if s == "-" {
		return "", true
	}
	return wire.Unescape(s)
}

package docs

import (
	"fmt"
	"time"

	"github.com/tensorwire/hud/internal/wire"
)

// Page answers page n of the index's graph docs, wire.PageDocs docs a page. A doc's links name the indexes of the graph
// docs in the whole index, so the module joins the pages back into one list. now is the tool's time, which the module
// uses for the timeline. A page past the last one, or an index past wire.MaxPages pages, answers an error in words.
func Page(x *Index, n int, now time.Time) wire.IndexPage {
	pages := max(1, (len(x.Graph)+wire.PageDocs-1)/wire.PageDocs)
	p := wire.IndexPage{V: wire.Version, Stamp: x.Stamp(), Now: now.UTC().Format(time.RFC3339), Page: n, Pages: pages,
		Total: len(x.Graph), Links: x.Links, Searchable: len(x.Docs), Docs: []string{}}
	switch {
	case pages > wire.MaxPages:
		p.Error = fmt.Sprintf("the graph holds %d docs, and the index answers at most %d; name fewer roots, or set graph false on a root", len(x.Graph), wire.MaxPages*wire.PageDocs)
		return p
	case n < 0 || n >= pages:
		p.Error = fmt.Sprintf("the index has pages 0 to %d, and the read asked for page %d", pages-1, n)
		return p
	}
	at := make(map[string]int, len(x.Graph))
	for k, i := range x.Graph {
		at[x.Docs[i].ID] = k
	}
	for k := n * wire.PageDocs; k < len(x.Graph) && k < (n+1)*wire.PageDocs; k++ {
		d := x.Docs[x.Graph[k]]
		w := wire.Doc{ID: d.ID, Title: Cut(d.Title, 200), Repo: d.Repo, Kind: d.Kind, Status: d.Status, Changed: d.Changed.UTC().Format("2006-01-02")}
		for _, l := range d.Links {
			if j, ok := at[l]; ok {
				w.Links = append(w.Links, j)
			}
		}
		p.Docs = append(p.Docs, w.Line())
	}
	return p
}

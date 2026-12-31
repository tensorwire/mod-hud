package docs

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tensorwire/hud/internal/wire"
)

// MaxQuery bounds the bytes of a query that search reads.
const MaxQuery = 200

// Search reads each doc of the index, logs included, for the query q. Each word of q must be in the doc's text, title
// or path, whatever the case. The hits rank by a file name match first, then the title, then the path, then how often
// the words are in the text. Each hit carries its first matching lines. O(the bytes of the docs).
func Search(x *Index, q string) wire.Search {
	q = strings.ToLower(strings.TrimSpace(q))
	if len(q) > MaxQuery {
		q = Cut(q, MaxQuery)
	}
	ans := wire.Search{V: wire.Version, Q: q, Hits: []wire.Hit{}}
	words := strings.Fields(q)
	if len(words) == 0 {
		return ans
	}
	type scored struct {
		hit   wire.Hit
		score int
	}
	var res []scored
	for _, d := range x.Docs {
		var text string
		if d.Size <= MaxSearchBytes {
			if b, err := os.ReadFile(d.real); err == nil && utf8.Valid(b) {
				text = string(b)
			}
		}
		lower := strings.ToLower(text)
		lid, ltitle, lbase := strings.ToLower(d.ID), strings.ToLower(d.Title), strings.ToLower(filepath.Base(d.ID))
		score, ok := 0, true
		for _, w := range words {
			n := strings.Count(lower, w)
			inPath, inTitle := strings.Contains(lid, w), strings.Contains(ltitle, w)
			if n == 0 && !inPath && !inTitle {
				ok = false
				break
			}
			score += min(n, 50)
			if inTitle {
				score += 200
			}
			if strings.Contains(lbase, w) {
				score += 400
			} else if inPath {
				score += 60
			}
		}
		if !ok {
			continue
		}
		if q == lbase || q == strings.TrimSuffix(lbase, ".md") || strings.HasSuffix(lid, "/"+q) {
			score += 100000 // the file itself
		}
		h := wire.Hit{ID: d.ID, Title: d.Title, Repo: d.Repo, Kind: d.Kind, Lines: []string{}}
		for i, l := range strings.Split(text, "\n") {
			ll := strings.ToLower(l)
			for _, w := range words {
				if k := strings.Index(ll, w); k >= 0 {
					t := strings.TrimSpace(l)
					if len(t) > 220 {
						k = strings.Index(strings.ToLower(t), w)
						from := max(0, k-80)
						for from > 0 && !utf8.RuneStart(t[from]) {
							from--
						}
						t = "…" + Cut(t[from:], 200)
					}
					h.Lines = append(h.Lines, strconv.Itoa(i+1)+"\t"+strings.ReplaceAll(t, "\t", " "))
					break
				}
			}
			if len(h.Lines) >= wire.MaxHitLines {
				break
			}
		}
		res = append(res, scored{h, score})
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].score > res[j].score })
	ans.Total = len(res)
	for i := 0; i < len(res) && i < wire.MaxHits; i++ {
		ans.Hits = append(ans.Hits, res[i].hit)
	}
	return ans
}

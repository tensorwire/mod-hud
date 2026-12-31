package docs

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Doc is one doc of the index.
type Doc struct {
	ID      string // the root's name, a slash, and the path below the root
	Title   string
	Repo    string
	Kind    string
	Status  string
	Changed time.Time
	Size    int64
	Graph   bool     // the graph draws it; a doc of a root with graph false is found by search alone
	Links   []string // the ids of the graph docs that it names, sorted
	real    string   // the real path, through each symlink
}

// Index is each doc under the roots of a config.
type Index struct {
	Docs  []Doc // sorted by id
	Graph []int // the indexes in Docs of the docs that the graph draws, in id order
	Links int   // the links between graph docs
}

// MaxLinks bounds the docs that one doc links to, as the HUD web page does.
const MaxLinks = 40

// MaxSearchBytes is the largest doc that search reads. A larger doc is found by its name and title alone.
const MaxSearchBytes = 4 << 20

var (
	mdNameRE  = regexp.MustCompile(`[A-Za-z0-9_.\-]+\.md\b`)
	mdLinkRE  = regexp.MustCompile(`(?i)\]\((?:<([^>\n]+\.md)(?:[#?][^>\n]*)?>|([^)#?\n]+\.md)(?:[#?][^)\n]*)?)\)`)
	docStatRE = regexp.MustCompile(`(?i)^(?:>\s*)?\**(status|draft|not reviewed)`)
)

// kindFor is a doc's kind: the root's kind, or a spec, plan or runbook by its file name.
func kindFor(name, kind string) string {
	u := strings.ToUpper(name)
	switch {
	case (kind == "design" || kind == "doc") && strings.Contains(u, "SPEC"):
		return "spec"
	case kind == "doc" && (strings.Contains(u, "PLAN") || strings.Contains(u, "ROADMAP")):
		return "plan"
	case kind == "doc" && strings.HasPrefix(u, "RUNBOOK"):
		return "runbook"
	}
	return kind
}

// Build walks each root of c and answers the index. A root that does not exist adds no docs. A hidden folder, and the
// folders node_modules, vendor and third_party, are left out. times dates each doc.
func Build(c Config, times *Times) *Index {
	seen := map[string]bool{}
	var docs []Doc
	for _, r := range c.Roots {
		top, err := filepath.EvalSymlinks(r.Path)
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(top, p)
			depth := strings.Count(rel, string(filepath.Separator))
			if d.IsDir() {
				n := d.Name()
				if p != top && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "third_party" ||
					(r.Depth > 0 && depth >= r.Depth)) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") || strings.HasPrefix(d.Name(), ".") ||
				(r.Depth > 0 && depth >= r.Depth) || !d.Type().IsRegular() || seen[p] {
				return nil
			}
			seen[p] = true
			info, err := d.Info()
			if err != nil {
				return nil
			}
			title, status := head(p)
			if title == "" {
				title = strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
			}
			docs = append(docs, Doc{ID: r.Name + "/" + filepath.ToSlash(rel), Title: title, Repo: r.RepoOf(),
				Kind: kindFor(d.Name(), r.Kind), Status: status, Changed: times.Of(p, info.ModTime()), Size: info.Size(),
				Graph: r.Draws(), real: p})
			return nil
		})
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].ID < docs[j].ID })
	idx := &Index{Docs: docs}
	byName := map[string][]int{}
	for i, d := range docs {
		if d.Graph {
			idx.Graph = append(idx.Graph, i)
			byName[filepath.Base(d.real)] = append(byName[filepath.Base(d.real)], i)
		}
	}
	for _, i := range idx.Graph {
		b, err := os.ReadFile(docs[i].real)
		if err != nil {
			continue
		}
		set := map[string]bool{}
		addCandidate := func(name string) {
			cand := byName[name]
			if len(cand) == 0 {
				return
			}
			pick := cand[0]
			for _, c := range cand { // a doc of the same repo first
				if docs[c].Repo == docs[i].Repo {
					pick = c
					break
				}
			}
			if pick != i && !set[docs[pick].ID] && len(set) < MaxLinks {
				set[docs[pick].ID] = true
			}
		}
		text := string(b)
		for _, sm := range mdLinkRE.FindAllStringSubmatch(text, -1) {
			raw := sm[1]
			if raw == "" {
				raw = sm[2]
			}
			raw = strings.TrimSpace(raw)
			if strings.Contains(raw, "://") || strings.HasPrefix(strings.ToLower(raw), "mailto:") {
				continue
			}
			if unesc, err := url.PathUnescape(raw); err == nil {
				raw = unesc
			}
			addCandidate(path.Base(strings.ReplaceAll(raw, "\\", "/")))
		}
		for _, m := range mdNameRE.FindAllString(text, -1) {
			addCandidate(m)
		}
		for id := range set {
			docs[i].Links = append(docs[i].Links, id)
		}
		sort.Strings(docs[i].Links)
		idx.Links += len(docs[i].Links)
	}
	return idx
}

// Stamp is a short digest of the graph docs, their days and their links. It changes when the drawn index changes.
func (x *Index) Stamp() string {
	h := sha256.New()
	for _, i := range x.Graph {
		d := x.Docs[i]
		h.Write([]byte(d.ID + "\x00" + d.Title + "\x00" + d.Changed.Format("2006-01-02") + "\x00" + strings.Join(d.Links, "\x01") + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// head answers a doc's first "# " heading and its status line, from the first 4 KiB.
func head(p string) (title, status string) {
	f, err := os.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	for i, l := range strings.Split(string(buf[:n]), "\n") {
		t := strings.TrimSpace(l)
		if title == "" && strings.HasPrefix(t, "# ") {
			title = strings.TrimSpace(strings.TrimPrefix(t, "# "))
		}
		if status == "" && i < 16 && docStatRE.MatchString(t) {
			status = strings.TrimSpace(strings.NewReplacer("**", "", "> ", "").Replace(t))
			status = Cut(status, 140)
		}
		if title != "" && status != "" {
			break
		}
	}
	return
}

// Cut answers s with at most n bytes: when s is longer, its first whole runes and an ellipsis.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n -= len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:max(n, 0)] + "…"
}

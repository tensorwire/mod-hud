package docs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tensorwire/hud/internal/wire"
)

// MaxFile is the largest doc that read opens, as the HUD web page's reader does.
const MaxFile = 2 << 20

// ErrNotADoc is the answer for an id that names no doc that the index could hold.
var ErrNotADoc = errors.New("no doc of the index has this id")

// Resolve answers the real path of the doc id: a markdown file under a root of c, which the index could list. It
// refuses a hidden part, a left-out folder, a part "..", a path past the root's depth, a file that is not regular, a
// file past MaxFile, and a symlink that leads out of the root.
func Resolve(c Config, id string) (string, Root, error) {
	r, rel, ok := c.root(id)
	if !ok || !strings.HasSuffix(strings.ToLower(rel), ".md") || strings.Contains(rel, "\\") {
		return "", r, ErrNotADoc
	}
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if !partOK(p) {
			return "", r, ErrNotADoc
		}
	}
	if r.Depth > 0 && len(parts)-1 >= r.Depth {
		return "", r, ErrNotADoc
	}
	top, err := filepath.EvalSymlinks(r.Path)
	if err != nil {
		return "", r, ErrNotADoc
	}
	real, err := filepath.EvalSymlinks(filepath.Join(top, filepath.FromSlash(rel)))
	if err != nil {
		return "", r, ErrNotADoc
	}
	in, err := filepath.Rel(top, real)
	if err != nil || in == ".." || strings.HasPrefix(in, ".."+string(filepath.Separator)) || filepath.IsAbs(in) {
		return "", r, ErrNotADoc
	}
	for _, p := range strings.Split(filepath.ToSlash(in), "/") {
		if !partOK(p) {
			return "", r, ErrNotADoc
		}
	}
	st, err := os.Stat(real)
	if err != nil || !st.Mode().IsRegular() || st.Size() > MaxFile || !strings.HasSuffix(strings.ToLower(real), ".md") {
		return "", r, ErrNotADoc
	}
	return real, r, nil
}

// partOK reports whether one part of a path may be read: not empty, not hidden, not "..", and not a left-out folder.
func partOK(p string) bool {
	return p != "" && !strings.HasPrefix(p, ".") && p != "node_modules" && p != "vendor" && p != "third_party"
}

// Read answers one part of the doc id: whole lines from the line at (1 is the first), at most wire.MaxText bytes, and
// the headings of the whole doc. A line past the doc's end reads its last line. A single line past wire.MaxText is cut
// at a whole rune. A doc that is not UTF-8 text is refused in words.
func Read(c Config, id string, at int) wire.Read {
	ans := wire.Read{V: wire.Version, ID: id, Heads: []string{}}
	real, r, err := Resolve(c, id)
	if err != nil {
		ans.Error = err.Error()
		return ans
	}
	f, err := os.Open(real)
	if err != nil {
		ans.Error = "the doc cannot be opened"
		return ans
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil || len(b) > MaxFile {
		ans.Error = "the doc cannot be read"
		return ans
	}
	if !utf8.Valid(b) {
		ans.Error = "the doc is not UTF-8 text"
		return ans
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	ans.Size, ans.Lines = int64(len(b)), len(lines)
	at = min(max(at, 1), len(lines))
	var part strings.Builder
	end := at - 1
	for end < len(lines) {
		l := lines[end]
		if part.Len() > 0 && part.Len()+1+len(l) > wire.MaxText {
			break
		}
		if part.Len() == 0 && len(l) > wire.MaxText {
			l = Cut(l, wire.MaxText)
		}
		if part.Len() > 0 {
			part.WriteByte('\n')
		}
		part.WriteString(l)
		end++
	}
	ans.Text, ans.From, ans.To = part.String(), at, end
	for _, h := range headings(lines) {
		if len(ans.Heads) >= wire.MaxHeads {
			break
		}
		ans.Heads = append(ans.Heads, strconv.Itoa(h.level)+"\t"+strconv.Itoa(h.line)+"\t"+Cut(h.text, 160))
	}
	name := id[strings.LastIndexByte(id, '/')+1:]
	ans.Title, _ = head(real)
	if ans.Title == "" {
		ans.Title = strings.TrimSuffix(name, filepath.Ext(name))
	}
	ans.Repo, ans.Kind = r.RepoOf(), kindFor(name, r.Kind)
	return ans
}

type heading struct {
	level, line int
	text        string
}

// headings answers the headings of levels 1 to 3 of a doc's lines, outside its fenced code blocks.
func headings(lines []string) []heading {
	var out []heading
	fence := ""
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			continue
		}
		lv := 0
		for lv < len(t) && lv < 4 && t[lv] == '#' {
			lv++
		}
		if lv >= 1 && lv <= 3 && len(t) > lv && t[lv] == ' ' {
			if h := strings.TrimSpace(strings.Trim(strings.TrimSpace(t[lv:]), "#")); h != "" {
				out = append(out, heading{lv, i + 1, strings.ReplaceAll(h, "\t", " ")})
			}
		}
	}
	return out
}

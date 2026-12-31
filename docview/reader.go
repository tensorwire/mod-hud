package docview

import (
	"path"
	"strings"
	"unicode/utf8"
)

// ChunkBytes is the most bytes of one doc node's text. ai cuts a node's text at TextBytes, so a doc's text goes into
// the tree as several doc nodes, each a whole Markdown part where it can be.
const ChunkBytes = 3800

// Chunk is one doc node's text, and the line of the doc where it starts (1 is the first line).
type Chunk struct {
	Text string
	Line int
}

// block is a run of lines that stays whole where it can: a paragraph, a list, a table, or a fenced code block.
type block struct {
	lines []string
	line  int
	fence string // the fence of a code block ("```" or "~~~"), or ""
	table bool
}

// blocks parts text into blocks at blank lines. A fenced code block is one block, blank lines and all.
func blocks(text string) []block {
	var out []block
	var cur *block
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if cur != nil && cur.fence != "" {
			cur.lines = append(cur.lines, l)
			if strings.HasPrefix(t, cur.fence) && len(cur.lines) > 1 {
				out, cur = append(out, *cur), nil
			}
			continue
		}
		if f := fenceOf(t); f != "" {
			if cur != nil {
				out = append(out, *cur)
			}
			cur = &block{lines: []string{l}, line: i + 1, fence: f}
			continue
		}
		if t == "" {
			if cur != nil {
				out, cur = append(out, *cur), nil
			}
			continue
		}
		if cur == nil {
			cur = &block{line: i + 1, table: strings.HasPrefix(t, "|")}
		}
		cur.lines = append(cur.lines, l)
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

func fenceOf(t string) string {
	switch {
	case strings.HasPrefix(t, "```"):
		return "```"
	case strings.HasPrefix(t, "~~~"):
		return "~~~"
	}
	return ""
}

// Chunks parts a doc's Markdown into chunks of at most max bytes. Whole blocks share a chunk while they fit. A block
// that is larger than max is cut at its lines: a code block's pieces each get the fence again, and a table's pieces
// each get its head again, so each piece draws as the same kind of part. A line that is larger than max is cut at
// whole runes. O(the text's length).
func Chunks(text string, max int) []Chunk {
	var out []Chunk
	var cur strings.Builder
	start := 0
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, Chunk{Text: cur.String(), Line: start})
			cur.Reset()
		}
	}
	add := func(s string, line int) { // s fits in max
		if cur.Len() > 0 && cur.Len()+2+len(s) > max {
			flush()
		}
		if cur.Len() == 0 {
			start = line
		} else {
			cur.WriteString("\n\n")
		}
		cur.WriteString(s)
	}
	for _, b := range blocks(text) {
		whole := strings.Join(b.lines, "\n")
		if len(whole) <= max {
			add(whole, b.line)
			continue
		}
		for _, p := range pieces(b, max) {
			add(p.Text, p.Line)
		}
	}
	flush()
	return out
}

// pieces cuts a block that is larger than max into pieces of at most max bytes.
func pieces(b block, max int) []Chunk {
	var head, tail []string // a table's head, or a code block's fences, which each piece repeats
	body, line := b.lines, b.line
	switch {
	case b.fence != "":
		head, body, line = b.lines[:1], b.lines[1:], b.line+1
		if n := len(body); n > 0 && strings.HasPrefix(strings.TrimSpace(body[n-1]), b.fence) {
			body = body[:n-1]
		}
		tail = []string{b.fence}
	case b.table && len(b.lines) > 2:
		head, body, line = b.lines[:2], b.lines[2:], b.line+2
	}
	room := max - len(strings.Join(append(append([]string{}, head...), tail...), "\n")) - 2
	if room < 64 { // a head that fills the room: the piece then goes without it
		head, tail, room = nil, nil, max
	}
	var out []Chunk
	var lines []string
	size, first := 0, line
	flush := func() {
		if len(lines) > 0 {
			all := append(append(append([]string{}, head...), lines...), tail...)
			out = append(out, Chunk{Text: strings.Join(all, "\n"), Line: first})
			lines, size = nil, 0
		}
	}
	for i, l := range body {
		for len(l) > room { // one line past the room: cut it at whole runes
			n := room
			for n > 0 && !utf8.RuneStart(l[n]) {
				n--
			}
			flush()
			first = line + i
			lines, size = []string{l[:n]}, n
			flush()
			l = l[n:]
		}
		if size+len(l)+1 > room {
			flush()
		}
		if len(lines) == 0 {
			first = line + i
		}
		lines, size = append(lines, l), size+len(l)+1
	}
	flush()
	return out
}

// Heading is one heading of a doc, for the reader's list of contents: the read tool finds them in the whole doc.
type Heading struct {
	Level int
	Text  string
	Line  int
}

// Target is where a link of a doc leads, in the terms of the index: the doc id that it names, or why the reader cannot
// open it.
type Target struct {
	ID  string
	Why string
}

// Resolve answers the doc that the link href of the doc from leads to. A relative link resolves from the folder of
// from. A link with no folder, or one that leaves the root, finds a doc of the index by its file name, one of the same
// repo first (byName: file name → the index's docs, repo: a doc's repo). A link to a part of a doc (#part) opens the
// doc. A link that is not to a Markdown file is not opened.
func Resolve(from, href string, byName func(name string) []string, repo func(id string) string, has func(id string) bool) Target {
	href, _, _ = strings.Cut(href, "#")
	href, _, _ = strings.Cut(href, "?")
	if href == "" {
		return Target{ID: from}
	}
	if strings.Contains(href, "://") || strings.HasPrefix(href, "mailto:") {
		return Target{Why: "the reader opens docs of the index alone: " + href}
	}
	if !strings.HasSuffix(strings.ToLower(href), ".md") {
		return Target{Why: "the reader opens Markdown docs alone: " + href}
	}
	if strings.Contains(href, "%20") {
		href = strings.ReplaceAll(href, "%20", " ")
	}
	root, _, _ := strings.Cut(from, "/")
	if !strings.HasPrefix(href, "/") {
		id := path.Clean(path.Join(path.Dir(from), href))
		if strings.HasPrefix(id, root+"/") && has(id) {
			return Target{ID: id}
		}
	}
	name := path.Base(href)
	cands := byName(name)
	if len(cands) == 0 {
		if !strings.HasPrefix(href, "/") {
			if id := path.Clean(path.Join(path.Dir(from), href)); strings.HasPrefix(id, root+"/") {
				return Target{ID: id} // not drawn in the graph, but the read tool may still find it
			}
		}
		return Target{Why: "no doc of the index has the name " + name}
	}
	// the longest match of the link's folders first, then the same repo
	best, bestScore := cands[0], -1
	for _, c := range cands {
		score := 0
		if strings.HasSuffix(c, strings.TrimPrefix(href, "/")) {
			score += 100
		}
		if repo(c) == repo(from) {
			score += 10
		}
		if score > bestScore {
			best, bestScore = c, score
		}
	}
	return Target{ID: best}
}

// Linkify makes each name of a Markdown doc in the text a link to it, as the HUD web page's reader does, so the reader
// follows the names that the graph's links come from. A name in code, in a fenced block, or in a link already stays
// as it is. Uses a linear byte scan (O(len(text))) so large doc parts never pay regex overhead inside WASM.
func Linkify(text string) string {
	lines := strings.Split(text, "\n")
	fence := ""
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if f := fenceOf(t); f != "" {
			fence = f
			continue
		}
		if !strings.Contains(l, ".md") {
			continue
		}
		parts := strings.Split(l, "`") // an odd part stands in code
		for k := 0; k < len(parts); k += 2 {
			parts[k] = linkPart(parts[k])
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}

func isSpaceOrLParen(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' || c == '('
}

func isWordByte(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

func isPathByte(c byte) bool {
	return isWordByte(c) || c == '.' || c == '/' || c == '-'
}

func findLinkTargetEnd(s string, start int) int {
	if start < len(s) && s[start] == '<' {
		gt := strings.IndexByte(s[start+1:], '>')
		if gt < 0 {
			return -1
		}
		j := start + 1 + gt + 1
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j < len(s) && s[j] == ')' {
			return j
		}
		return -1
	}
	depth := 1
	for j := start; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func linkPart(s string) string {
	if !strings.Contains(s, ".md") {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		// Skip the entire target of an existing Markdown link ](...) so targets with spaces are not re-linkified.
		if s[i] == ']' && i+1 < len(s) && s[i+1] == '(' {
			if j := findLinkTargetEnd(s, i+2); j >= 0 {
				i = j + 1
				continue
			}
		}
		if i > 0 && !isSpaceOrLParen(s[i-1]) {
			i++
			continue
		}
		p := i
		switch {
		case s[p] == '/':
			p++
		case p+1 < len(s) && s[p] == '.' && s[p+1] == '/':
			p += 2
		case p+2 < len(s) && s[p] == '.' && s[p+1] == '.' && s[p+2] == '/':
			p += 3
		}
		if p >= len(s) || !isWordByte(s[p]) {
			i++
			continue
		}
		q := p + 1
		for q < len(s) && isPathByte(s[q]) {
			q++
		}
		end := -1
		for k := q; k >= p+4; k-- {
			if s[k-3] == '.' && s[k-2] == 'm' && s[k-1] == 'd' && (k == len(s) || !isWordByte(s[k])) {
				end = k
				break
			}
		}
		if end < 0 {
			i = q
			continue
		}
		b.WriteString(s[last:i])
		b.WriteByte('[')
		b.WriteString(s[i:end])
		b.WriteString("](")
		b.WriteString(s[i:end])
		b.WriteByte(')')
		last = end
		i = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// MaxDocLinks bounds the clickable internal link buttons rendered in the reader's Links row.
const MaxDocLinks = 24

// docLink is one deduped internal Markdown link extracted from the open doc.
type docLink struct {
	Label string
	Href  string
}

// extractDocLinks collects deduped internal .md links from linkified Markdown text (skipping fenced code blocks,
// external schemes like http/https/mailto, and fragment-only links). All keys built from the slice are index-based
// ("lnk-0", ...) so control keys never hold newlines or raw link text.
func extractDocLinks(text string) []docLink {
	var out []docLink
	seen := map[string]bool{}
	fence := ""
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if f := fenceOf(t); f != "" {
			fence = f
			continue
		}
		for i := 0; i < len(line) && len(out) < MaxDocLinks; {
			lb := strings.IndexByte(line[i:], '[')
			if lb < 0 {
				break
			}
			lb += i
			rb := strings.Index(line[lb+1:], "](")
			if rb < 0 {
				break
			}
			rb += lb + 1
			// Skip inline code spans before '](' if the '[' was inside text with nested '['.
			if next := strings.IndexByte(line[lb+1:rb], '['); next >= 0 {
				i = lb + 1 + next
				continue
			}
			closeP := strings.IndexByte(line[rb+2:], ')')
			if closeP < 0 {
				break
			}
			closeP += rb + 2
			label := strings.TrimSpace(line[lb+1 : rb])
			raw := strings.TrimSpace(line[rb+2 : closeP])
			i = closeP + 1
			if strings.HasPrefix(raw, "<") && strings.HasSuffix(raw, ">") {
				raw = strings.TrimSpace(raw[1 : len(raw)-1])
			}
			if raw == "" || strings.HasPrefix(raw, "#") {
				continue
			}
			low := strings.ToLower(raw)
			if strings.Contains(low, "://") || strings.HasPrefix(low, "mailto:") {
				continue
			}
			clean, _, _ := strings.Cut(raw, "#")
			clean, _, _ = strings.Cut(clean, "?")
			if !strings.HasSuffix(strings.ToLower(clean), ".md") {
				continue
			}
			key := strings.ReplaceAll(clean, "%20", " ")
			if seen[key] {
				continue
			}
			seen[key] = true
			if label == "" {
				label = path.Base(key)
			}
			label = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(label)
			out = append(out, docLink{Label: short(label, 40), Href: raw})
		}
	}
	return out
}

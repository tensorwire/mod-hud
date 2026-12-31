// Package wire is the format between the read tool hud-docs and the plugin's module. The tool writes it, and the module
// reads it. Both sides import this package, so the two sides cannot drift apart.
//
// ai sets the bounds of a read's answer: 512 KiB, and 1,000 items in each list. A module's hook has at most 100 ms, so
// the module must parse an answer quickly. So the index comes in pages of PageDocs docs, and each doc is one line of
// tab-separated fields, not a JSON object. A tool's text input takes a closed set of characters, so a query and a doc
// id go to the tool in the form of Escape.
package wire

import (
	"strconv"
	"strings"
)

// Version is the version of this format. Each answer carries it, and a reader refuses another version in words.
const Version = 1

// PageDocs is the most docs that one index page holds. It stays well below ai's bound of 1,000 items in a list so a
// Go module parses each page well inside its 100 ms hook deadline even on slower CPUs.
const PageDocs = 100

// MaxPages bounds the pages of one index (4,500 graph docs at PageDocs = 100). The module requests pages in waves of at
// most 14 so in-flight reads stay below ai's 16-read bound (leaving room for the watch and a search or doc read).
const MaxPages = 45

// MaxHits is the most hits that one search answers, and MaxHitLines the most lines of one hit.
const (
	MaxHits     = 60
	MaxHitLines = 4
)

// MaxText is the most bytes of a doc's text that one read answers: one part of the doc, in whole lines. A read names
// the line that its part starts at, so the reader moves through a large doc part by part. Keeping each part at 16 KiB
// bounds JSON decode, link scanning and chunking well inside the 100 ms hook deadline even on slower CPUs.
const MaxText = 16 << 10

// MaxHeads is the most headings of a doc that a read answers, matching the reader's MaxContents list bound.
const MaxHeads = 200

// MaxLine is the largest line number that a read takes: a doc of the most bytes that the tool opens (2 MiB) holds no
// more lines.
const MaxLine = 2 << 20

// Doc is one doc of the index, as the module draws it.
type Doc struct {
	ID      string // the root's name, a slash, and the path below the root
	Title   string
	Repo    string // the group that the filters and the layouts use
	Kind    string // spec, plan, design, legal, research, runbook, doc or log
	Status  string // the status line near the top of the doc, or ""
	Changed string // the day of the last change, as YYYY-MM-DD
	Links   []int  // the indexes, in the whole index, of the docs that this doc names
}

// Line is one doc as one line of an index page.
func (d Doc) Line() string {
	ls := make([]string, len(d.Links))
	for i, l := range d.Links {
		ls[i] = strconv.FormatInt(int64(l), 36)
	}
	return strings.Join([]string{clean(d.ID), clean(d.Title), clean(d.Repo), clean(d.Kind), clean(d.Status), clean(d.Changed),
		strings.Join(ls, ",")}, "\t")
}

// ParseLine reads one line of an index page. A line with fewer fields, or a link that is not a number, is refused.
func ParseLine(s string) (Doc, bool) {
	f := strings.Split(s, "\t")
	if len(f) != 7 || f[0] == "" {
		return Doc{}, false
	}
	d := Doc{ID: f[0], Title: f[1], Repo: f[2], Kind: f[3], Status: f[4], Changed: f[5]}
	if f[6] != "" {
		for _, x := range strings.Split(f[6], ",") {
			n, err := strconv.ParseInt(x, 36, 32)
			if err != nil || n < 0 {
				return Doc{}, false
			}
			d.Links = append(d.Links, int(n))
		}
	}
	return d, true
}

// clean puts a space in place of each tab and line break, so that a field never splits a line.
func clean(s string) string {
	if !strings.ContainsAny(s, "\t\r\n") {
		return s
	}
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)
}

// IndexPage is the answer of the op index: one page of the docs that the graph draws, and the counts of the index.
type IndexPage struct {
	V          int      `json:"v"`
	Stamp      string   `json:"stamp"` // the same on each page of one index; a new stamp means that the index changed
	Now        string   `json:"now"`   // the tool's time, RFC 3339: a module has no clock of its own
	Page       int      `json:"page"`
	Pages      int      `json:"pages"`
	Total      int      `json:"total"`             // the docs that the graph draws
	Links      int      `json:"links"`             // the links between them
	Searchable int      `json:"searchable"`        // the docs that a search reads, logs included
	Docs       []string `json:"docs"`              // Doc.Line of each doc of this page
	Config     string   `json:"config,omitempty"`  // absolute path of the settings file
	AddCmd     string   `json:"add_cmd,omitempty"` // copyable command to add a folder of docs
	Error      string   `json:"error,omitempty"`
}

// Hit is one doc that a search found, with its first matching lines.
type Hit struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Repo  string   `json:"repo"`
	Kind  string   `json:"kind"`
	Lines []string `json:"lines"` // each is the line number, a tab, and the line's text
}

// Search is the answer of the op search.
type Search struct {
	V     int    `json:"v"`
	Q     string `json:"q"`
	Total int    `json:"total"` // the docs that hold every word, before the cut to MaxHits
	Hits  []Hit  `json:"hits"`
	Error string `json:"error,omitempty"`
}

// Read is the answer of the op read: one part of a doc's text, in whole lines, and the headings of the whole doc.
type Read struct {
	V     int      `json:"v"`
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Repo  string   `json:"repo"`
	Kind  string   `json:"kind"`
	Text  string   `json:"text"`  // the lines From to To
	From  int      `json:"from"`  // the first line of Text (1 is the doc's first line)
	To    int      `json:"to"`    // the last line of Text
	Lines int      `json:"lines"` // the lines of the whole doc
	Size  int64    `json:"size"`  // the bytes of the whole doc
	Heads []string `json:"heads"` // the headings of levels 1 to 3: the level, a tab, the line, a tab, and the words
	Error string   `json:"error,omitempty"`
}

// The characters that Escape keeps as they are. Each other byte becomes %XX, and a space becomes +. The read tool's
// template gives its text inputs exactly the set Charset.
const (
	keep    = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./"
	Charset = keep + "%+"
)

// Escape writes s in Charset alone. Unescape reads it back.
func Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case strings.IndexByte(keep, c) >= 0:
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte("0123456789ABCDEF"[c>>4])
			b.WriteByte("0123456789ABCDEF"[c&15])
		}
	}
	return b.String()
}

// Unescape reads a text that Escape wrote. A character outside Charset, or a bad %XX, is refused.
func Unescape(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '+':
			b.WriteByte(' ')
		case c == '%':
			if i+2 >= len(s) {
				return "", false
			}
			hi, lo := unhex(s[i+1]), unhex(s[i+2])
			if hi < 0 || lo < 0 {
				return "", false
			}
			b.WriteByte(byte(hi<<4 | lo))
			i += 2
		case strings.IndexByte(keep, c) >= 0:
			b.WriteByte(c)
		default:
			return "", false
		}
	}
	return b.String(), true
}

func unhex(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

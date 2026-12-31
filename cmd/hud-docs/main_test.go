package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tensorwire/hud/internal/corpus"
	"github.com/tensorwire/hud/internal/wire"
)

// TestTheProgramAnswersEachOpAsTheTemplateRunsIt: the program takes the argv that the tool's template builds, with "-"
// for each input that is not used, and answers each op in the wire format. An op's error is an answer with exit 0, and
// a bad flag exits 2.
func TestTheProgramAnswersEachOpAsTheTemplateRunsIt(t *testing.T) {
	dir := t.TempDir()
	c, err := corpus.Write(filepath.Join(dir, "corpus"), 14)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "corpus.json")
	b, _ := json.Marshal(c)
	if err := os.WriteFile(cfg, b, 0o644); err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) }
	call := func(op, page, at, q, path string) (int, string) {
		var out, errb bytes.Buffer
		code := run([]string{"-config", cfg, "-cache", filepath.Join(dir, "cache"), "-op", op, "-page", page, "-at", at, "-q", q, "-path", path}, &out, &errb, now)
		return code, out.String()
	}
	code, out := call("index", "0", "1", "-", "-")
	var p wire.IndexPage
	if code != 0 || json.Unmarshal([]byte(out), &p) != nil || p.V != wire.Version || p.Total == 0 || p.Now != "2026-12-02T00:00:00Z" {
		t.Fatalf("index: %d %.200s", code, out)
	}
	code, out = call("search", "0", "1", wire.Escape("topic 4"), "-")
	var s wire.Search
	if code != 0 || json.Unmarshal([]byte(out), &s) != nil || s.Q != "topic 4" || s.Total == 0 {
		t.Fatalf("search: %d %.200s", code, out)
	}
	code, out = call("read", "0", "1", "-", wire.Escape("gamma/topic-0004.md"))
	var r wire.Read
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.Error != "" || !strings.Contains(r.Text, "Topic 4") {
		t.Fatalf("read: %d %.200s", code, out)
	}
	if code, out = call("read", "0", "1", "-", "a b"); code != 0 || !strings.Contains(out, "not in the escaped form") {
		t.Errorf("a doc id outside the charset: %d %.200s", code, out)
	}
	if code, _ = call("write", "0", "1", "-", "-"); code != 2 {
		t.Errorf("an unknown op exited %d", code)
	}
	var errb bytes.Buffer
	missingCfg := filepath.Join(dir, "missing", "hud", "docs.json")
	var outEmpty bytes.Buffer
	if code := run([]string{"-config", missingCfg, "-op", "index"}, &outEmpty, &errb, now); code != 0 {
		t.Fatalf("missing config index exited %d: %s", code, errb.String())
	}
	var ep wire.IndexPage
	if err := json.Unmarshal(outEmpty.Bytes(), &ep); err != nil || ep.Error != "" || ep.Total != 0 || ep.Pages != 1 || ep.Docs == nil || len(ep.Docs) != 0 || ep.Config != missingCfg || !strings.Contains(ep.AddCmd, " add ") || !strings.Contains(ep.AddCmd, missingCfg) {
		t.Fatalf("missing config empty index: %+v err=%v raw=%s", ep, err, outEmpty.String())
	}
	var outSearch bytes.Buffer
	if code := run([]string{"-config", missingCfg, "-op", "search", "-q", "alpha"}, &outSearch, &errb, now); code != 0 || !strings.Contains(outSearch.String(), `"hits":[]`) {
		t.Fatalf("missing config search: %d %s", code, outSearch.String())
	}
	var outRead bytes.Buffer
	if code := run([]string{"-config", missingCfg, "-op", "read", "-path", "a/b.md"}, &outRead, &errb, now); code != 0 || !strings.Contains(outRead.String(), `"error":"no docs are configured yet"`) {
		t.Fatalf("missing config read: %d %s", code, outRead.String())
	}
	// A corrupt existing config still returns an error object with exit 0.
	badCfg := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badCfg, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	var outBad bytes.Buffer
	if code := run([]string{"-config", badCfg, "-op", "index"}, &outBad, &errb, now); code != 0 || !strings.Contains(outBad.String(), `"error"`) {
		t.Errorf("bad config: %d %s", code, outBad.String())
	}
}

func TestAddCreatesAndDedupsConfigAndDefaultPathsWork(t *testing.T) {
	dir := t.TempDir()
	cfgHome := filepath.Join(dir, "cfg")
	cacheHome := filepath.Join(dir, "cache")
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	t.Setenv("HOME", dir)

	docsDir := filepath.Join(dir, "My Notes")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "hello.md"), []byte("# Hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := func() time.Time { return time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC) }
	// Explicit temp config so test behaves identically on macOS (UserConfigDir ignores XDG_CONFIG_HOME).
	cfg := filepath.Join(dir, "nested", "tensorwire", "hud", "docs.json")
	var out, errb bytes.Buffer
	if code := run([]string{"add", "-config", cfg, "-kind", "spec", docsDir}, &out, &errb, now); code != 0 || !strings.Contains(out.String(), "added my-notes") {
		t.Fatalf("first add: %d out=%q err=%q", code, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"add", "-config", cfg, "-kind", "spec", docsDir}, &out, &errb, now); code != 0 || !strings.Contains(out.String(), "already configured") {
		t.Fatalf("dup add: %d out=%q err=%q", code, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"-config", cfg, "-op", "index", "-page", "0"}, &out, &errb, now); code != 0 {
		t.Fatalf("index after add: %d %s", code, errb.String())
	}
	var p wire.IndexPage
	if err := json.Unmarshal(out.Bytes(), &p); err != nil || p.Error != "" || p.Total != 1 || p.Config != cfg {
		t.Fatalf("index after add: %+v err=%v raw=%s", p, err, out.String())
	}
}

func TestFormatAddCmdForOS(t *testing.T) {
	cases := []struct {
		name      string
		goos      string
		exe       string
		cfg       string
		customCfg bool
		want      string
	}{
		{
			name: "windows path with spaces",
			goos: "windows",
			exe:  `C:\Users\Jane Doe\.config\ai\tools\hud-docs\bin\hud-docs.exe`,
			want: `& 'C:\Users\Jane Doe\.config\ai\tools\hud-docs\bin\hud-docs.exe' add <folder>`,
		},
		{
			name:      "windows path with apostrophe and space and custom config",
			goos:      "windows",
			exe:       `C:\Users\O'Brien Jr\tools\hud-docs.exe`,
			cfg:       `C:\Users\O'Brien Jr\cfg\docs.json`,
			customCfg: true,
			want:      `& 'C:\Users\O''Brien Jr\tools\hud-docs.exe' add -config 'C:\Users\O''Brien Jr\cfg\docs.json' <folder>`,
		},
		{
			name: "posix path without spaces",
			goos: "linux",
			exe:  "/opt/hud/bin/hud-docs",
			want: "/opt/hud/bin/hud-docs add <folder>",
		},
		{
			name: "posix path with spaces",
			goos: "darwin",
			exe:  "/Applications/Tensorwire App/hud-docs",
			want: "'/Applications/Tensorwire App/hud-docs' add <folder>",
		},
		{
			name:      "posix path with apostrophe and custom config",
			goos:      "linux",
			exe:       "/home/o'brien/bin/hud-docs",
			cfg:       "/home/o'brien/docs.json",
			customCfg: true,
			want:      `'/home/o'\''brien/bin/hud-docs' add -config '/home/o'\''brien/docs.json' <folder>`,
		},
	}
	for _, tc := range cases {
		if got := formatAddCmdForOS(tc.goos, tc.exe, tc.cfg, tc.customCfg); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

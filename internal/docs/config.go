// Package docs is the docs index of the read tool hud-docs: the docs under the roots of a config file, their titles,
// kinds and last changes, the docs that each one names, a full-text search, and a safe read of one doc.
//
// The docs stay where they are. This package only lists them and reads them. It does what the HUD web page's collector
// and server do for its Docs view. The roots come from the person's config file, and nothing here names a machine.
package docs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// DefaultConfigPath returns the OS-standard settings file path for hud-docs:
// os.UserConfigDir()/tensorwire/hud/docs.json.
func DefaultConfigPath() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("docs: cannot determine user config dir: %w", err)
	}
	return filepath.Join(d, "tensorwire", "hud", "docs.json"), nil
}

// DefaultCacheDir returns the OS-standard cache directory for hud-docs:
// os.UserCacheDir()/tensorwire/hud, or "" if unavailable.
func DefaultCacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "tensorwire", "hud")
}

// Config is the read tool's config file: the folders that hold the docs.
type Config struct {
	Roots []Root `json:"roots"`
}

// Root is one folder of docs.
type Root struct {
	Name  string `json:"name"`            // unique in the config: the first part of each doc id
	Repo  string `json:"repo"`            // the group that the filters and the layouts use; "" is Name
	Path  string `json:"path"`            // an absolute folder
	Kind  string `json:"kind"`            // the kind of its docs (Kinds); a file name can make a doc a spec, plan or runbook
	Graph *bool  `json:"graph,omitempty"` // false: search reads its docs, and the graph does not draw them; absent is true
	Depth int    `json:"depth,omitempty"` // the most folders below the root; 0 is no bound
}

// Kinds are the kinds of a doc, in the order of the rings.
var Kinds = []string{"spec", "plan", "design", "legal", "research", "runbook", "doc", "log"}

// MaxRoots bounds the roots of one config.
const MaxRoots = 64

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Draws reports whether the graph draws the root's docs.
func (r Root) Draws() bool { return r.Graph == nil || *r.Graph }

// RepoOf is the root's group.
func (r Root) RepoOf() string {
	if r.Repo != "" {
		return r.Repo
	}
	return r.Name
}

// Load reads and checks the config file at path. An unknown field is refused, so a typing slip shows at once.
func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("docs: %s: %w", path, err)
	}
	return c, c.Check()
}

// LoadOrEmpty reads and checks the config file at path. When the file does not exist or lists zero roots, it returns
// an empty Config with empty=true and err=nil so the viewer opens cleanly on its empty state.
func LoadOrEmpty(path string) (cfg Config, empty bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, true, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, false, fmt.Errorf("docs: %s: %w", path, err)
	}
	if len(c.Roots) == 0 {
		return c, true, nil
	}
	if err := c.Check(); err != nil {
		return Config{}, false, err
	}
	return c, false, nil
}

// SanitizeName turns a folder basename into a valid root name matching nameRE.
func SanitizeName(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "docs"
	}
	if s[0] < 'a' || s[0] > 'z' {
		s = "docs-" + s
	}
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	if s == "" {
		return "docs"
	}
	return s
}

func uniqueName(base string, existing map[string]bool) string {
	if !existing[base] {
		return base
	}
	for i := 2; i < 1000; i++ {
		suf := "-" + strconv.Itoa(i)
		head := base
		if len(head)+len(suf) > 32 {
			head = strings.TrimRight(head[:32-len(suf)], "-")
		}
		cand := head + suf
		if !existing[cand] {
			return cand
		}
	}
	return base
}

// AddRoot appends folder to the config file at cfgPath, creating the parent directory and file atomically if missing.
// If a root with the same clean absolute path is already listed, it returns (existing, false, nil) without writing.
func AddRoot(cfgPath, folder, name, repo, kind string, graph bool, depth int) (root Root, added bool, err error) {
	if strings.TrimSpace(folder) == "" {
		return Root{}, false, errors.New("docs: folder path is required")
	}
	absFolder, err := filepath.Abs(folder)
	if err != nil {
		return Root{}, false, fmt.Errorf("docs: %w", err)
	}
	absFolder = filepath.Clean(absFolder)
	info, err := os.Stat(absFolder)
	if err != nil {
		return Root{}, false, fmt.Errorf("docs: %w", err)
	}
	if !info.IsDir() {
		return Root{}, false, fmt.Errorf("docs: %s is not a folder", absFolder)
	}
	if kind == "" {
		kind = "doc"
	}
	if !known(kind) {
		return Root{}, false, fmt.Errorf("docs: the kind %q is not one of %s", kind, strings.Join(Kinds, ", "))
	}
	if depth < 0 {
		return Root{}, false, fmt.Errorf("docs: the depth %d is below 0", depth)
	}
	if repo != "" && !nameRE.MatchString(repo) {
		return Root{}, false, fmt.Errorf("docs: the repo %q: a lowercase letter, then letters, digits and -, at most 32", repo)
	}
	cfg, _, err := LoadOrEmpty(cfgPath)
	if err != nil {
		return Root{}, false, err
	}
	existing := make(map[string]bool, len(cfg.Roots))
	for _, r := range cfg.Roots {
		existing[r.Name] = true
		if r.Path == absFolder {
			return r, false, nil
		}
	}
	if name == "" {
		name = uniqueName(SanitizeName(filepath.Base(absFolder)), existing)
	} else {
		if !nameRE.MatchString(name) {
			return Root{}, false, fmt.Errorf("docs: the name %q: a lowercase letter, then letters, digits and -, at most 32", name)
		}
		if existing[name] {
			return Root{}, false, fmt.Errorf("docs: the name %q is already in %s", name, cfgPath)
		}
	}
	if len(cfg.Roots) >= MaxRoots {
		return Root{}, false, fmt.Errorf("docs: %s already lists %d roots (max %d)", cfgPath, len(cfg.Roots), MaxRoots)
	}
	r := Root{Name: name, Repo: repo, Path: absFolder, Kind: kind, Depth: depth}
	if !graph {
		f := false
		r.Graph = &f
	}
	cfg.Roots = append(cfg.Roots, r)
	if err := cfg.Check(); err != nil {
		return Root{}, false, err
	}
	if err := writeConfigAtomic(cfgPath, cfg); err != nil {
		return Root{}, false, err
	}
	return r, true, nil
}

func writeConfigAtomic(path string, cfg Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("docs: create config dir %s: %w", dir, err)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(dir, ".docs-*.tmp")
	if err != nil {
		return fmt.Errorf("docs: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// Check refuses a config that the index cannot use, and names the root.
func (c Config) Check() error {
	if len(c.Roots) == 0 || len(c.Roots) > MaxRoots {
		return fmt.Errorf("docs: the config names %d roots (1 to %d)", len(c.Roots), MaxRoots)
	}
	seen := map[string]bool{}
	for i, r := range c.Roots {
		at := fmt.Sprintf("docs: roots[%d]", i)
		switch {
		case !nameRE.MatchString(r.Name):
			return fmt.Errorf("%s: the name %q: a lowercase letter, then letters, digits and -, at most 32", at, r.Name)
		case seen[r.Name]:
			return fmt.Errorf("%s: the name %q is in the config twice", at, r.Name)
		case r.Repo != "" && !nameRE.MatchString(r.Repo):
			return fmt.Errorf("%s: the repo %q: a lowercase letter, then letters, digits and -, at most 32", at, r.Repo)
		case !filepath.IsAbs(r.Path) || filepath.Clean(r.Path) != r.Path:
			return fmt.Errorf("%s: the path %q must be a clean absolute folder", at, r.Path)
		case !known(r.Kind):
			return fmt.Errorf("%s: the kind %q is not one of %s", at, r.Kind, strings.Join(Kinds, ", "))
		case r.Depth < 0:
			return fmt.Errorf("%s: the depth %d is below 0", at, r.Depth)
		}
		seen[r.Name] = true
	}
	return nil
}

func known(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// root is the root that a doc id names, and the path below it.
func (c Config) root(id string) (Root, string, bool) {
	name, rel, ok := strings.Cut(id, "/")
	if !ok || rel == "" {
		return Root{}, "", false
	}
	for _, r := range c.Roots {
		if r.Name == name {
			return r, rel, true
		}
	}
	return Root{}, "", false
}

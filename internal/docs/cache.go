package docs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const indexCacheVersion = 1

type cachedDoc struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Repo    string    `json:"repo"`
	Kind    string    `json:"kind"`
	Status  string    `json:"status,omitempty"`
	Changed time.Time `json:"changed"`
	Size    int64     `json:"size"`
	Graph   bool      `json:"graph"`
	Links   []string  `json:"links,omitempty"`
	Real    string    `json:"real"`
}

type cachedIndex struct {
	Version int         `json:"v"`
	Sig     string      `json:"sig"`
	Docs    []cachedDoc `json:"docs"`
	Graph   []int       `json:"graph"`
	Links   int         `json:"links"`
}

// BuildCached returns the docs index for c using a disk cache under cache when non-empty.
// The cache key hashes the config and every markdown file's path, size, and mtime under the roots,
// so any added, removed, or edited markdown file invalidates the cache immediately while repeat
// calls (such as parallel index pages) avoid re-reading thousands of files and running git log.
func BuildCached(c Config, cache string) *Index {
	if cache == "" {
		return Build(c, NewTimes(""))
	}
	cfgHash := configDigest(c)
	sig := rootsFingerprint(c)
	cacheFile := filepath.Join(cache, "index-v"+strconv.Itoa(indexCacheVersion)+"-"+cfgHash+".json")
	if idx := readCachedIndex(cacheFile, sig); idx != nil {
		return idx
	}
	idx := Build(c, NewTimes(cache))
	writeCachedIndex(cacheFile, sig, idx)
	return idx
}

func configDigest(c Config) string {
	b, _ := json.Marshal(c)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:8])
}

func rootsFingerprint(c Config) string {
	h := sha256.New()
	cfgBytes, _ := json.Marshal(c)
	h.Write(cfgBytes)
	h.Write([]byte{'\n'})
	seenDirs := map[string]bool{}
	var entries []string
	for _, r := range c.Roots {
		top, err := filepath.EvalSymlinks(r.Path)
		if err != nil {
			entries = append(entries, "miss:"+r.Name)
			continue
		}
		if !seenDirs[top] {
			seenDirs[top] = true
			writeGitHeadStamp(h, top)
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
				(r.Depth > 0 && depth >= r.Depth) || !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			entries = append(entries, r.Name+"/"+filepath.ToSlash(rel)+"\t"+
				strconv.FormatInt(info.Size(), 10)+"\t"+
				strconv.FormatInt(info.ModTime().UnixNano(), 10))
			return nil
		})
	}
	sort.Strings(entries)
	for _, e := range entries {
		h.Write([]byte(e))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// writeGitHeadStamp mixes the nearest .git/HEAD (and its pointed ref) mtime/contents into h without spawning git.
func writeGitHeadStamp(h interface{ Write([]byte) (int, error) }, dir string) {
	cur := dir
	for i := 0; i < 8; i++ {
		gitPath := filepath.Join(cur, ".git")
		fi, err := os.Stat(gitPath)
		if err == nil {
			gitDir := gitPath
			if !fi.IsDir() {
				if raw, err := os.ReadFile(gitPath); err == nil {
					if rel, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:"); ok {
						rel = strings.TrimSpace(rel)
						if !filepath.IsAbs(rel) {
							rel = filepath.Join(cur, rel)
						}
						gitDir = rel
					}
				}
			}
			headPath := filepath.Join(gitDir, "HEAD")
			if headBytes, err := os.ReadFile(headPath); err == nil {
				s := strings.TrimSpace(string(headBytes))
				_, _ = h.Write([]byte("git:" + cur + ":" + s + "\n"))
				if ref, ok := strings.CutPrefix(s, "ref:"); ok {
					refPath := filepath.Join(gitDir, strings.TrimSpace(ref))
					if rb, err := os.ReadFile(refPath); err == nil {
						_, _ = h.Write(rb)
					}
				}
			}
			return
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return
		}
		cur = parent
	}
}

func readCachedIndex(path, sig string) *Index {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ci cachedIndex
	if err := json.Unmarshal(b, &ci); err != nil || ci.Version != indexCacheVersion || ci.Sig != sig {
		return nil
	}
	docs := make([]Doc, len(ci.Docs))
	for i, d := range ci.Docs {
		docs[i] = Doc{
			ID:      d.ID,
			Title:   d.Title,
			Repo:    d.Repo,
			Kind:    d.Kind,
			Status:  d.Status,
			Changed: d.Changed,
			Size:    d.Size,
			Graph:   d.Graph,
			Links:   d.Links,
			real:    d.Real,
		}
	}
	return &Index{Docs: docs, Graph: ci.Graph, Links: ci.Links}
}

func writeCachedIndex(path, sig string, idx *Index) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	ci := cachedIndex{
		Version: indexCacheVersion,
		Sig:     sig,
		Docs:    make([]cachedDoc, len(idx.Docs)),
		Graph:   idx.Graph,
		Links:   idx.Links,
	}
	for i, d := range idx.Docs {
		ci.Docs[i] = cachedDoc{
			ID:      d.ID,
			Title:   d.Title,
			Repo:    d.Repo,
			Kind:    d.Kind,
			Status:  d.Status,
			Changed: d.Changed,
			Size:    d.Size,
			Graph:   d.Graph,
			Links:   d.Links,
			Real:    d.real,
		}
	}
	b, err := json.Marshal(ci)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".index-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	_ = os.Rename(tmpName, path)
}

package docs

// When a doc last changed: the time of the last commit that touched it, from git. A file's own mtime is the time of
// its checkout, so a fresh clone would date every doc "today". A file with edits that are not committed, or a file
// that git does not track, keeps its mtime: that edit is newer than each commit.
//
// One `git log --name-only` for each repository gives the last commit of each file. With a cache folder, its answer is
// kept there under the repository's HEAD, so a later run that sees no new commit runs no git log.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Times answers when a file last changed.
type Times struct {
	cache string                // the cache folder, or "" for no cache
	repos map[string]*repoTimes // repository top → its times
	tops  map[string]string     // folder → its repository top ("" when it has none)
}

type repoTimes struct {
	Head  string           `json:"head"`
	Times map[string]int64 `json:"times"` // path below the top → Unix seconds of the last commit
	dirty map[string]bool  // the paths below the top with edits that are not committed, or that git does not track
}

// NewTimes answers file times, with the cache folder cache ("" keeps no cache).
func NewTimes(cache string) *Times {
	return &Times{cache: cache, repos: map[string]*repoTimes{}, tops: map[string]string{}}
}

// Of answers when the file at the real path p last changed, with mtime as the fallback.
func (t *Times) Of(p string, mtime time.Time) time.Time {
	dir := filepath.Dir(p)
	top, ok := t.tops[dir]
	if !ok {
		top = git(dir, "rev-parse", "--show-toplevel")
		if real, err := filepath.EvalSymlinks(top); err == nil {
			top = real
		}
		t.tops[dir] = top
	}
	if top == "" {
		return mtime
	}
	rt := t.repo(top)
	rel, err := filepath.Rel(top, p)
	if err != nil || rt == nil || rt.dirty[filepath.ToSlash(rel)] {
		return mtime
	}
	if s, ok := rt.Times[filepath.ToSlash(rel)]; ok {
		return time.Unix(s, 0).UTC()
	}
	return mtime
}

func (t *Times) repo(top string) *repoTimes {
	if rt, ok := t.repos[top]; ok {
		return rt
	}
	head := git(top, "rev-parse", "HEAD")
	if head == "" {
		t.repos[top] = nil
		return nil
	}
	rt := &repoTimes{}
	file := ""
	if t.cache != "" {
		sum := sha256.Sum256([]byte(top))
		file = filepath.Join(t.cache, "gittimes", hex.EncodeToString(sum[:8])+".json")
	}
	b, err := os.ReadFile(file)
	if file == "" || err != nil || json.Unmarshal(b, rt) != nil || rt.Head != head {
		rt = &repoTimes{Head: head, Times: parseLog(git(top, "-c", "core.quotePath=false", "log", "--format=%x00%ct", "--name-only", "HEAD"))}
		if b, err := json.Marshal(rt); err == nil && file != "" {
			if os.MkdirAll(filepath.Dir(file), 0o755) == nil {
				_ = os.WriteFile(file, b, 0o644) // a cache: a failed write costs one more git log next time
			}
		}
	}
	rt.dirty = map[string]bool{}
	changed := git(top, "-c", "core.quotePath=false", "diff", "--name-only", "HEAD") + "\n" +
		git(top, "-c", "core.quotePath=false", "ls-files", "--others", "--exclude-standard")
	for _, l := range strings.Split(changed, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			rt.dirty[l] = true
		}
	}
	t.repos[top] = rt
	return rt
}

// parseLog reads `git log --format=%x00%ct --name-only`: each commit is a NUL, its time, and then its paths. The log is
// newest first, so the first time of a path is its last change.
func parseLog(out string) map[string]int64 {
	times := map[string]int64{}
	for _, block := range strings.Split(out, "\x00") {
		lines := strings.Split(block, "\n")
		if len(lines) == 0 {
			continue
		}
		s, err := strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64)
		if err != nil {
			continue
		}
		for _, p := range lines[1:] {
			if p = strings.TrimSpace(p); p != "" {
				if _, seen := times[p]; !seen {
					times[p] = s
				}
			}
		}
	}
	return times
}

// git runs git in dir and answers its output without the last line break, or "" when it fails.
func git(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(out), "\n")
}

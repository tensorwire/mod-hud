package docs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestBuildCachedHitsAndInvalidates verifies BuildCached serves repeat calls from disk cache identically to Build,
// and immediately invalidates when a markdown file is added or modified.
// Mutant: ignore sig check in readCachedIndex (the added file b.md would never appear).
func TestBuildCachedHitsAndInvalidates(t *testing.T) {
	dir := t.TempDir()
	cache := t.TempDir()
	aPath := filepath.Join(dir, "a.md")
	if err := os.WriteFile(aPath, []byte("# Alpha\n\nSee b.md.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Roots: []Root{{Name: "docs", Repo: "app", Path: dir, Kind: "doc"}}}

	idx1 := BuildCached(cfg, cache)
	if len(idx1.Docs) != 1 || idx1.Docs[0].Title != "Alpha" {
		t.Fatalf("first BuildCached = %+v", idx1.Docs)
	}
	idx2 := BuildCached(cfg, cache)
	if len(idx2.Docs) != 1 || idx2.Stamp() != idx1.Stamp() || idx2.Docs[0].real == "" {
		t.Fatalf("cached BuildCached mismatch: %+v", idx2.Docs)
	}
	if s := Search(idx2, "Alpha"); s.Total != 1 {
		t.Fatalf("Search on cached index = %+v, want 1 hit", s)
	}

	bPath := filepath.Join(dir, "b.md")
	if err := os.WriteFile(bPath, []byte("# Beta\n\nLinks back to a.md.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(bPath, future, future)

	idx3 := BuildCached(cfg, cache)
	if len(idx3.Docs) != 2 || idx3.Links != 2 {
		t.Fatalf("after adding b.md: docs=%d links=%d, want 2 and 2", len(idx3.Docs), idx3.Links)
	}
}

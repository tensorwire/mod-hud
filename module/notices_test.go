package main

// notices_test.go guards notices.go's embedded texts without the wasip1 build tag, so it runs under a plain
// `go test`. It reads each file straight off disk and checks it against the sum that notices/SOURCES.md records,
// which catches a corrupted or wrongly-pinned copy before it ever reaches mod.wasm.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

func TestNoticesMatchTheirRecordedSums(t *testing.T) {
	want := map[string]string{
		"notices/TinyGo-LICENSE":        "4cb7d99a97ebd57584ea8398898c4b0bbbcb39662330712b43153efdad308766",
		"notices/Go-LICENSE":            "911f8f5782931320f5b8d1160a76365b83aea6447ee6c04fa6d5591467db9dad",
		"notices/wasi-libc-LICENSE":     "673f577e363e80e0058bd78214683f045d1d0c63930969a87f01a1d87d7cf1d6",
		"notices/wasi-libc-LICENSE-MIT": "23f18e03dc49df91622fe2a76176497404e46ced8a715d9d2b67a7446571cca3",
		"notices/musl-COPYRIGHT":        "f9bc4423732350eb0b3f7ed7e91d530298476f8fec0c6c427a1c04ade22655af",
		"notices/cloudlibc-LICENSE":     "c8b789cf5a746611e6300a0cc7750dbf92b61912a709d04e639245f7290656d0",
	}
	for path, sum := range want {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		got := sha256.Sum256(b)
		if hex.EncodeToString(got[:]) != sum {
			t.Errorf("%s: sha256 %x, want %s", path, got, sum)
		}
	}
}

// LICENSE here is a build-time copy of the repository's own root LICENSE (notices.go's comment says why): the two
// must never drift apart, so this checks them byte for byte rather than trusting the copy once made.
func TestModuleLICENSEMatchesTheRepositoryRoot(t *testing.T) {
	root, err := os.ReadFile("../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	here, err := os.ReadFile("LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if string(root) != string(here) {
		t.Error("module/LICENSE has drifted from the repository's root LICENSE")
	}
}

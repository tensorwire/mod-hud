package hud

import (
	"os"
	"strings"
	"testing"
)

// TestModuleMatchesGoMod: the Module constant and the module line of go.mod name the same import path.
func TestModuleMatchesGoMod(t *testing.T) {
	b, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	if want := "module " + Module; first != want {
		t.Fatalf("go.mod starts with %q, want %q", first, want)
	}
}

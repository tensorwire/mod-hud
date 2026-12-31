package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheStageBuildsTheReadToolAlone: standalone staging builds the host bare binary, fills its template with no
// baked config/cache paths and no unfilled tokens, writes no plugin/ folder, and prints the ai pack/install lines.
func TestTheStageBuildsTheReadToolAlone(t *testing.T) {
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{"-src", "../..", "-out", out, "-host-only"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("hud-stage exited %d: %s", code, stderr.String())
	}
	sum := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	var tpl struct {
		Program, SHA256 string
		Argv            []string
	}
	b, err := os.ReadFile(filepath.Join(out, "tool", "tool.yaml"))
	if err != nil || json.Unmarshal(b, &tpl) != nil {
		t.Fatalf("the template: %v", err)
	}
	if bytes.Contains(b, []byte("{stage-")) {
		t.Errorf("tool/tool.yaml holds a token of the stage")
	}
	program := filepath.Join(out, "bin", "hud-docs")
	if tpl.Program != program || tpl.SHA256 != sum(program) {
		t.Errorf("the template's program: %s %s", tpl.Program, tpl.SHA256)
	}
	argv := strings.Join(tpl.Argv, " ")
	if strings.Contains(argv, "-config") || strings.Contains(argv, "-cache") {
		t.Errorf("standalone tool template must not bake -config or -cache: %s", argv)
	}
	if _, err := os.Stat(filepath.Join(out, "plugin")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("hud-stage wrote plugin/ (%v); ai pages pack reads plugin/hud from git", err)
	}
	msg := stdout.String()
	if !strings.Contains(msg, "ai pages pack from=") || !strings.Contains(msg, "ai pages interface name=hud on=1") {
		t.Errorf("stdout missing page-mod pack/install lines:\n%s", msg)
	}
	if strings.Contains(msg, "hud.json") || strings.Contains(msg, "agents interface") {
		t.Errorf("stdout still mentions agent form:\n%s", msg)
	}
}

// TestFillRefusesATokenThatIsLeft: a file whose token has no value is refused by the token's name.
func TestFillRefusesATokenThatIsLeft(t *testing.T) {
	if _, err := fill([]byte(`{"a": "{stage-x}"}`), nil); err == nil || !strings.Contains(err.Error(), "{stage-x}") {
		t.Errorf("fill: %v", err)
	}
	if b, err := fill([]byte(`{"a": "{stage-x}"}`), map[string]string{"{stage-x}": `q"uote`}); err != nil || string(b) != `{"a": "q\"uote"}` {
		t.Errorf("fill: %s, %v", b, err)
	}
}

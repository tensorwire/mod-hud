package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNoticesFilesMatchSources(t *testing.T) {
	rootLic, err := os.ReadFile("../../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	hereLic, err := os.ReadFile("LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rootLic, hereLic) {
		t.Error("cmd/hud-docs/LICENSE has drifted from repository root LICENSE")
	}
	modGoLic, err := os.ReadFile("../../module/notices/Go-LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	hereGoLic, err := os.ReadFile("Go-LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(modGoLic, hereGoLic) {
		t.Error("cmd/hud-docs/Go-LICENSE has drifted from module/notices/Go-LICENSE")
	}
}

func TestNoticesFlagPrintsMITAndGoAndNoUnusedDeps(t *testing.T) {
	var out, errb bytes.Buffer
	now := func() time.Time { return time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC) }
	if code := run([]string{"-notices"}, &out, &errb, now); code != 0 {
		t.Fatalf("-notices exited %d: %s", code, errb.String())
	}
	s := out.String()
	for _, want := range []string{"hud-docs (MIT)", ownLicense, "Go 1.26.6 standard library and runtime (BSD-3-Clause)", goLicense} {
		if !strings.Contains(s, want) {
			t.Errorf("-notices output missing %q", want)
		}
	}
	for _, forbid := range []string{"wazero", "golang.org/x/sys"} {
		if strings.Contains(s, forbid) {
			t.Errorf("-notices output must not mention %q", forbid)
		}
	}
}

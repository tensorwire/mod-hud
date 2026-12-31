package hud

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tensorwire/hud/docview"
	"github.com/tensorwire/hud/internal/docs"
	"github.com/tensorwire/hud/internal/wire"
)

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// TestTheToolTemplateTakesWhatTheModuleSends: the read tool's template takes each input that the module sends, in the
// bounds of the wire format: the ops, the pages of the index, the lines of a doc, and the escaped query and doc id. Its
// output holds the largest answer.
func TestTheToolTemplateTakesWhatTheModuleSends(t *testing.T) {
	var tpl struct {
		Name      string   `json:"name"`
		Acting    bool     `json:"acting"`
		Argv      []string `json:"argv"`
		OutputCap int      `json:"output_cap"`
		Inputs    map[string]struct {
			Type    string   `json:"type"`
			Options []string `json:"options"`
			Min     *int     `json:"min"`
			Max     *int     `json:"max"`
			Charset string   `json:"charset"`
			MaxLen  int      `json:"max_len"`
		} `json:"inputs"`
	}
	readJSON(t, "tools/hud-docs/tool.json", &tpl)
	if "tool:"+tpl.Name != docview.Tool || tpl.Acting {
		t.Fatalf("the template is %q, acting %v; the module reads %s, which only reads", tpl.Name, tpl.Acting, docview.Tool)
	}
	in := tpl.Inputs
	if !slices.Equal(in["op"].Options, docs.Ops) {
		t.Errorf("the ops: %q, want %q", in["op"].Options, docs.Ops)
	}
	if p := in["page"]; p.Max == nil || *p.Max != wire.MaxPages-1 {
		t.Errorf("the page's max: want %d", wire.MaxPages-1)
	}
	if a := in["at"]; a.Max == nil || *a.Max != wire.MaxLine {
		t.Errorf("the line's max: want %d", wire.MaxLine)
	}
	for _, k := range []string{"q", "path"} {
		if in[k].Charset != wire.Charset || in[k].MaxLen < 3*200 {
			t.Errorf("the input %s: charset %q, max_len %d; want %q and room for 200 escaped bytes", k, in[k].Charset, in[k].MaxLen, wire.Charset)
		}
	}
	for k := range in {
		if !slices.Contains(tpl.Argv, "{"+k+"}") {
			t.Errorf("the input %s fills no argv slot", k)
		}
	}
	if tpl.OutputCap < 512<<10 {
		t.Errorf("the output cap %d is below ai's bound of a read, 512 KiB", tpl.OutputCap)
	}
}

// TestThePageHeadManifestAndSamplesAgree: the HUD ships in the page-mod form (no plugin/hud.json, no place field in
// ui/mod.json). page.json and ui/mod.json agree on name, version and reads, each declared view ships a bounded static
// sample tree under ui/samples/, and ui/scenes.json remains intact.
func TestThePageHeadManifestAndSamplesAgree(t *testing.T) {
	if _, err := os.Stat("plugin/hud.json"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("plugin/hud.json must not exist in the page-mod form (err=%v)", err)
	}
	var head struct {
		Name    string   `json:"name"`
		Title   string   `json:"title"`
		Version string   `json:"version"`
		Icon    string   `json:"icon"`
		Summary string   `json:"summary"`
		Tools   []string `json:"tools"`
	}
	readJSON(t, "plugin/hud/page.json", &head)
	if head.Name != "hud" || head.Title != "HUD" || head.Version != "0.1.5" || head.Summary == "" || !slices.Equal(head.Tools, []string{docview.Tool}) {
		t.Errorf("page.json: %+v", head)
	}
	var rawMod map[string]any
	readJSON(t, "plugin/hud/ui/mod.json", &rawMod)
	if _, hasPlace := rawMod["place"]; hasPlace {
		t.Errorf("plugin/hud/ui/mod.json must not declare place")
	}
	var m struct {
		Name      string   `json:"name"`
		Version   string   `json:"version"`
		HostCalls []string `json:"host_calls"`
		Reads     []string `json:"reads"`
		Kit       int      `json:"kit"`
		Contract  int      `json:"contract"`
		Deadline  int      `json:"deadline_ms"`
		Views     []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"views"`
		Source struct {
			Repo, Commit, Dir string
		} `json:"source"`
	}
	readJSON(t, "plugin/hud/ui/mod.json", &m)
	if m.Name != head.Name || m.Version != head.Version || !slices.Equal(m.Reads, head.Tools) ||
		!slices.Equal(m.HostCalls, []string{"call", "watch"}) || m.Kit != 6 || m.Contract < 4 ||
		m.Deadline != 100 || m.Source.Dir != "module" || len(m.Views) != 1 || m.Views[0].ID != "docs" {
		t.Errorf("ui/mod.json: %+v", m)
	}
	for _, v := range m.Views {
		samplePath := filepath.Join("plugin", "hud", "ui", "samples", v.ID+".json")
		sb, err := os.ReadFile(samplePath)
		if err != nil {
			t.Fatalf("missing static sample %s: %v", samplePath, err)
		}
		if len(sb) == 0 || len(sb) > docview.TreeBytes {
			t.Errorf("%s: size %d out of bounds (1..%d)", samplePath, len(sb), docview.TreeBytes)
		}
		var tree struct {
			Kind string `json:"kind"`
			Kids []any  `json:"kids"`
		}
		if err := json.Unmarshal(sb, &tree); err != nil || tree.Kind != "col" || len(tree.Kids) == 0 {
			t.Errorf("%s: invalid Kit 2 root tree (kind=%q kids=%d err=%v)", samplePath, tree.Kind, len(tree.Kids), err)
		}
		if !strings.Contains(string(sb), `"netgraph"`) {
			t.Errorf("%s: sample preview missing netgraph", samplePath)
		}
	}
	b, err := os.ReadFile("plugin/hud/ui/scenes.json")
	if err != nil || !strings.Contains(string(b), `"name": "01-open"`) {
		t.Errorf("the scenes: %v", err)
	}
}

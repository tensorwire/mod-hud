// Command hud-stage stages the HUD read tool: it cross-compiles the read tool's program for darwin/arm64, linux/amd64,
// and windows/amd64, fills its template, and with -ai packs the multi-OS tool package. It installs nothing and writes no
// page folder, because ai pages pack builds the HUD's page module straight from git. The person installs at a terminal,
// because each install asks for the person's typed confirmation. The last lines of its output name the commands.
//
//	hud-stage -out <folder> [-ai <ai binary>] [-version <x.y.z>] [-tinygo <bin> -binaryen <dir> -goroot <dir>]
//	hud-stage -out <folder> -config <file> [-cache <folder>] [-ai <ai binary>] [-version <x.y.z>]
//	hud-stage -out <folder> -corpus <n> [-ai <ai binary>]
//
// When -config and -corpus are omitted, the staged tool template uses no baked builder paths; hud-docs resolves
// os.UserConfigDir()/tensorwire/hud/docs.json and os.UserCacheDir()/tensorwire/hud at run time.
//
// The output folder holds:
//
//	bin/darwin-arm64/hud-docs            the read tool's program for macOS arm64
//	bin/linux-amd64/hud-docs             the read tool's program for Linux amd64
//	bin/windows-amd64/hud-docs           the read tool's program for Windows amd64 (bare name; ai appends .exe on install)
//	bin/hud-docs                         copy of the host target binary
//	tool/tool.yaml                       the read tool's template
//	tool/tool.wasm                       the read tool's module (with -ai and no -tinygo)
//	hud-docs-<version>.tar               the tool package (with -ai)
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tensorwire/hud/internal/corpus"
	"github.com/tensorwire/hud/internal/docs"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// targetPlatforms lists every OS/arch bundled into the customer tool package.
var targetPlatforms = []struct {
	os, arch string
}{
	{"darwin", "arm64"},
	{"linux", "amd64"},
	{"windows", "amd64"},
}

// The tokens of the read tool's template that the stage fills.
const (
	tokProgram = "{stage-program}"
	tokSum     = "{stage-program-sha256}"
	tokConfig  = "{stage-config}"
	tokCache   = "{stage-cache}"
)

type opts struct {
	src, out, config, cache, ai, version, repo, commit string
	tinygo, binaryen, goroot                           string
	corpus                                             int
	singleOS                                           bool
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hud-stage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o opts
	fs.StringVar(&o.src, "src", ".", "the checkout of this repo")
	fs.StringVar(&o.out, "out", "", "the output folder, an absolute path (required)")
	fs.StringVar(&o.config, "config", "", "optional config file (legacy local staging; omit for standalone customer package)")
	fs.IntVar(&o.corpus, "corpus", 0, "optional made-up tree of this many docs (or -config)")
	fs.StringVar(&o.cache, "cache", "", "optional cache folder (default empty in standalone mode, <out>/cache with -config/-corpus)")
	fs.StringVar(&o.ai, "ai", "", "the ai binary: generate the tool's module and pack the tool package")
	fs.StringVar(&o.version, "version", "0.1.5", "the version of the tool package")
	fs.StringVar(&o.tinygo, "tinygo", "", "optional pinned TinyGo binary passed to ai tool bundle")
	fs.StringVar(&o.binaryen, "binaryen", "", "optional binaryen bin directory passed to ai tool bundle")
	fs.StringVar(&o.goroot, "goroot", "", "optional Go root passed to ai tool bundle with -tinygo")
	fs.StringVar(&o.repo, "repo", "", "optional source repository recorded in the tool package")
	fs.StringVar(&o.commit, "commit", "", "optional source commit recorded in the tool package")
	fs.BoolVar(&o.singleOS, "host-only", false, "build only the host OS/arch binary instead of all 3 platforms")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := stage(o, stdout); err != nil {
		fmt.Fprintln(stderr, "hud-stage:", err)
		return 1
	}
	return 0
}

func stage(o opts, stdout io.Writer) error {
	switch {
	case !filepath.IsAbs(o.out):
		return errors.New("-out must be an absolute folder")
	case o.config != "" && o.corpus != 0:
		return errors.New("name -config or -corpus, and not both")
	case o.config != "" && !filepath.IsAbs(o.config):
		return errors.New("-config must be an absolute path")
	case o.cache != "" && !filepath.IsAbs(o.cache):
		return errors.New("-cache must be an absolute folder")
	case o.corpus < 0:
		return errors.New("-corpus must be above 0")
	case (o.tinygo != "") != (o.binaryen != ""):
		return errors.New("-tinygo and -binaryen go together")
	}
	src, err := filepath.Abs(o.src)
	if err != nil {
		return err
	}
	if b, err := os.ReadFile(filepath.Join(src, "go.mod")); err != nil || !bytes.HasPrefix(b, []byte("module github.com/tensorwire/hud\n")) {
		return fmt.Errorf("-src %s is no checkout of github.com/tensorwire/hud", src)
	}
	if (o.config != "" || o.corpus > 0) && o.cache == "" {
		o.cache = filepath.Join(o.out, "cache")
	}
	for _, d := range []string{"bin", "tool"} {
		if err := os.MkdirAll(filepath.Join(o.out, d), 0o755); err != nil {
			return err
		}
	}
	if o.cache != "" {
		if err := os.MkdirAll(o.cache, 0o755); err != nil {
			return err
		}
	}
	if o.corpus > 0 {
		dir := filepath.Join(o.out, "corpus")
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		c, err := corpus.Write(dir, o.corpus)
		if err != nil {
			return err
		}
		o.config = filepath.Join(o.out, "corpus.json")
		if err := writeJSON(o.config, c); err != nil {
			return err
		}
	}
	if o.config != "" {
		if _, err := docs.Load(o.config); err != nil {
			return err
		}
	}

	// Build bare hud-docs binaries (ai toolpkg appends .exe on Windows install).
	programs := map[string]string{}
	if o.singleOS {
		variant := runtime.GOOS + "-" + runtime.GOARCH
		binPath := filepath.Join(o.out, "bin", variant, "hud-docs")
		if err := goBuild(src, "./cmd/hud-docs", binPath, o.goroot, []string{"GOOS=" + runtime.GOOS, "GOARCH=" + runtime.GOARCH}); err != nil {
			return err
		}
		programs[variant] = binPath
	} else {
		for _, t := range targetPlatforms {
			variant := t.os + "-" + t.arch
			binPath := filepath.Join(o.out, "bin", variant, "hud-docs")
			if err := goBuild(src, "./cmd/hud-docs", binPath, o.goroot, []string{"GOOS=" + t.os, "GOARCH=" + t.arch}); err != nil {
				return err
			}
			programs[variant] = binPath
		}
	}
	hostVariant := runtime.GOOS + "-" + runtime.GOARCH
	hostSrc, ok := programs[hostVariant]
	if !ok {
		return fmt.Errorf("host platform %s is not in staged targets", hostVariant)
	}
	program := filepath.Join(o.out, "bin", "hud-docs")
	if err := copyFile(hostSrc, program, 0o755); err != nil {
		return err
	}
	sum, err := fileSum(program)
	if err != nil {
		return err
	}
	tpl, err := os.ReadFile(filepath.Join(src, "tools", "hud-docs", "tool.json"))
	if err != nil {
		return err
	}
	vals := map[string]string{tokProgram: program, tokSum: sum}
	if o.config != "" {
		vals[tokConfig] = o.config
	}
	if o.cache != "" {
		vals[tokCache] = o.cache
	}
	tpl, err = fill(tpl, vals)
	if err != nil {
		return fmt.Errorf("the tool's template: %w", err)
	}
	template := filepath.Join(o.out, "tool", "tool.yaml") // a JSON template is YAML too
	if err := os.WriteFile(template, tpl, 0o644); err != nil {
		return err
	}

	tar := ""
	if o.ai != "" {
		if tar, err = pack(o, template, programs); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "staged the HUD read tool in %s\n", o.out)
	for _, t := range targetPlatforms {
		v := t.os + "-" + t.arch
		if p, ok := programs[v]; ok {
			s, _ := fileSum(p)
			if len(s) > 12 {
				s = s[:12]
			}
			fmt.Fprintf(stdout, "  %s: %s (sha256 %s)\n", v, p, s)
		}
	}
	if o.config != "" {
		fmt.Fprintf(stdout, "  config %s\n", o.config)
	} else {
		fmt.Fprintln(stdout, "  config default (os.UserConfigDir()/tensorwire/hud/docs.json)")
	}
	fmt.Fprintln(stdout, "install, at a terminal, with the HOME of the ai daemon:")
	if tar != "" {
		fmt.Fprintf(stdout, "  ai tool import -from %s\n", tar)
	} else {
		fmt.Fprintln(stdout, "  (run hud-stage with -ai to pack the read tool, then ai tool import -from <its tar>)")
	}
	fmt.Fprintf(stdout, "  ai pages pack from=%s out=%s version=%s\n",
		filepath.Join(src, "plugin", "hud"), filepath.Join(o.out, "hud-"+o.version+".tar"), o.version)
	fmt.Fprintf(stdout, "  ai pages install from=%s\n", filepath.Join(o.out, "hud-"+o.version+".tar"))
	fmt.Fprintf(stdout, "  ai pages interface name=hud on=1\n")
	return nil
}

// pack generates the read tool's module with ai from the template (or passes -tinygo/-binaryen/-goroot directly to ai
// tool bundle) and packs all staged OS/arch binaries into one strict tool package tar.
func pack(o opts, template string, programs map[string]string) (string, error) {
	tar := filepath.Join(o.out, "hud-docs-"+o.version+".tar")
	if err := os.Remove(tar); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	args := []string{"tool", "bundle", "-template", template, "-version", o.version, "-out", tar}
	if o.repo != "" && o.commit != "" {
		args = append(args, "-repo", o.repo, "-commit", o.commit)
	}
	if o.tinygo != "" {
		goroot := o.goroot
		if goroot == "" {
			goroot = runtime.GOROOT()
		}
		args = append(args, "-tinygo", o.tinygo, "-binaryen", o.binaryen, "-goroot", goroot)
	} else {
		gen := filepath.Join(o.out, "tool", "src")
		if err := os.MkdirAll(gen, 0o755); err != nil {
			return "", err
		}
		var code, errb bytes.Buffer
		cmd := exec.Command(o.ai, "tool", "generate", "-template", template)
		cmd.Stdout, cmd.Stderr = &code, &errb
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("ai tool generate: %v: %s", err, strings.TrimSpace(errb.String()))
		}
		if err := os.WriteFile(filepath.Join(gen, "main.go"), code.Bytes(), 0o644); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(gen, "go.mod"), []byte("module hudtool\n\ngo 1.26\n"), 0o644); err != nil {
			return "", err
		}
		wasm := filepath.Join(o.out, "tool", "tool.wasm")
		if err := goBuild(gen, ".", wasm, o.goroot, []string{"GOOS=wasip1", "GOARCH=wasm"}); err != nil {
			return "", err
		}
		args = append(args, "-wasm", wasm)
	}
	for _, t := range targetPlatforms {
		v := t.os + "-" + t.arch
		if p, ok := programs[v]; ok {
			args = append(args, "-program", v+"="+p)
		}
	}
	if o.singleOS {
		v := runtime.GOOS + "-" + runtime.GOARCH
		if p, ok := programs[v]; ok && !slicesContainsTarget(v) {
			args = append(args, "-program", v+"="+p)
		}
	}
	cmd := exec.Command(o.ai, args...)
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ai tool bundle: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return tar, nil
}

func slicesContainsTarget(variant string) bool {
	for _, t := range targetPlatforms {
		if t.os+"-"+t.arch == variant {
			return true
		}
	}
	return false
}

// fill puts each token's value in b, and refuses a file that still holds a token of the stage after it.
func fill(b []byte, vals map[string]string) ([]byte, error) {
	for k, v := range vals {
		q, _ := json.Marshal(v)
		b = bytes.ReplaceAll(b, []byte(k), q[1:len(q)-1]) // each token stands in a JSON string
	}
	if i := bytes.Index(b, []byte("{stage-")); i >= 0 {
		end := bytes.IndexByte(b[i:], '}')
		return nil, fmt.Errorf("the token %s is not filled", b[i:i+max(end+1, 7)])
	}
	return b, nil
}

// goBuild builds the package pkg in dir into out using goroot (when non-empty), runtime.GOROOT(), or go on PATH
// (handles -trimpath builds of hud-stage where runtime.GOROOT() is empty). With env GOOS=wasip1, it builds a reactor,
// as ai loads a module.
func goBuild(dir, pkg, out, goroot string, env []string) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	goBin := ""
	switch {
	case goroot != "":
		goBin = filepath.Join(goroot, "bin", "go")
	case runtime.GOROOT() != "":
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
	default:
		p, err := exec.LookPath("go")
		if err != nil {
			return fmt.Errorf("go binary not found (pass -goroot or put go on PATH): %w", err)
		}
		goBin = p
	}
	args := []string{"build", "-trimpath", "-o", out}
	for _, e := range env {
		if e == "GOOS=wasip1" {
			args = append(args, "-buildmode=c-shared")
		}
	}
	cmd := exec.Command(goBin, append(args, pkg)...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=-mod=mod"), env...)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build %s in %s: %v\n%s", pkg, dir, err, b)
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, mode)
}

func fileSum(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

func writeJSON(p string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(b, '\n'), 0o644)
}

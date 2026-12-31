// Command hud-docs is the program of the read tool hud-docs: the data of the HUD plugin's Docs view. ai runs it as the
// person, through the tool's template (tools/hud-docs/tool.json), for each read of the plugin's module. It only reads.
//
// It answers one op as one JSON object on stdout, in the format of internal/wire:
//
//	hud-docs [-config <file>] [-cache <folder>] -op index -page <n>
//	hud-docs [-config <file>] [-cache <folder>] -op search -q <query>
//	hud-docs [-config <file>] -op read -path <doc id> -at <line>
//
// A person at a terminal can also add a folder of docs without an editor:
//
//	hud-docs add [-config <file>] [-name <name>] [-repo <repo>] [-kind <kind>] [-no-graph] [-depth <n>] <folder>
//
// When -config is omitted, it defaults to os.UserConfigDir()/tensorwire/hud/docs.json. When -cache is omitted, it
// defaults to os.UserCacheDir()/tensorwire/hud. When the config file does not exist yet or lists zero folders, -op index
// returns a valid 0-doc empty index (exit 0) carrying the settings path and a copyable add command.
//
// The query and the doc id come in the escaped form of wire.Escape, because a tool's text input takes a closed set of
// characters. "-" is an input that is not used. The config file names the folders of docs (internal/docs.Config). An
// error of an op is an answer with the field error, and exit 0, so the module shows the words. A bad flag exits 2.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/tensorwire/hud/internal/docs"
	"github.com/tensorwire/hud/internal/wire"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, time.Now))
}

// run is the program with its args, its outputs and its clock, so a test runs it in the process. It answers the exit
// code.
func run(args []string, stdout, stderr io.Writer, now func() time.Time) int {
	if len(args) > 0 && args[0] == "add" {
		return runAdd(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("hud-docs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	config := fs.String("config", "", "the config file: the folders of docs (default os.UserConfigDir()/tensorwire/hud/docs.json)")
	cache := fs.String("cache", "", "a folder for the cache of git times (default os.UserCacheDir()/tensorwire/hud)")
	op := fs.String("op", "", "index, search or read")
	page := fs.Int("page", 0, "the page of the index (op index)")
	at := fs.Int("at", 1, "the line that the part starts at (op read)")
	q := fs.String("q", "-", "the query, escaped (op search)")
	path := fs.String("path", "-", "the doc id, escaped (op read)")
	notices := fs.Bool("notices", false, "print third-party licence notices and exit 0")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *notices {
		writeNotices(stdout)
		return 0
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "hud-docs: the program takes no positional args (use \"hud-docs add <folder>\" to add a folder)")
		return 2
	}
	defCfg, defCfgErr := docs.DefaultConfigPath()
	cfgPath := *config
	if cfgPath == "" {
		if defCfgErr != nil {
			enc := json.NewEncoder(stdout)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(map[string]any{"v": wire.Version, "error": defCfgErr.Error()})
			return 0
		}
		cfgPath = defCfg
	}
	cacheDir := *cache
	if cacheDir == "" {
		cacheDir = docs.DefaultCacheDir()
	}
	useCustomCfg := *config != "" && (defCfgErr != nil || cfgPath != defCfg)
	cmdText := formatAddCmd(exePath(), cfgPath, useCustomCfg)

	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	cfg, empty, err := docs.LoadOrEmpty(cfgPath)
	if err != nil {
		_ = enc.Encode(map[string]any{"v": wire.Version, "error": err.Error()})
		return 0
	}
	if empty {
		switch *op {
		case "index":
			if *page != 0 {
				_ = enc.Encode(wire.IndexPage{
					V: wire.Version, Stamp: "empty", Now: now().UTC().Format(time.RFC3339),
					Page: *page, Pages: 1, Total: 0, Links: 0, Searchable: 0, Docs: []string{},
					Config: cfgPath, AddCmd: cmdText,
					Error: fmt.Sprintf("the index has pages 0 to 0, and the read asked for page %d", *page),
				})
				return 0
			}
			_ = enc.Encode(wire.IndexPage{
				V: wire.Version, Stamp: "empty", Now: now().UTC().Format(time.RFC3339),
				Page: 0, Pages: 1, Total: 0, Links: 0, Searchable: 0, Docs: []string{},
				Config: cfgPath, AddCmd: cmdText,
			})
			return 0
		case "search":
			text := ""
			if *q != "-" {
				var ok bool
				if text, ok = wire.Unescape(*q); !ok {
					_ = enc.Encode(wire.Search{V: wire.Version, Hits: []wire.Hit{}, Error: "the query is not in the escaped form"})
					return 0
				}
			}
			_ = enc.Encode(wire.Search{V: wire.Version, Q: text, Total: 0, Hits: []wire.Hit{}})
			return 0
		case "read":
			_ = enc.Encode(wire.Read{V: wire.Version, Error: "no docs are configured yet"})
			return 0
		default:
			fmt.Fprintf(stderr, "hud-docs: -op %q: index, search or read\n", *op)
			return 2
		}
	}
	ans, ok := docs.Op(cfg, *op, *page, *at, *q, *path, cacheDir, now())
	if !ok {
		fmt.Fprintf(stderr, "hud-docs: -op %q: index, search or read\n", *op)
		return 2
	}
	if p, isPage := ans.(wire.IndexPage); isPage && *page == 0 {
		p.Config = cfgPath
		p.AddCmd = cmdText
		ans = p
	}
	_ = enc.Encode(ans)
	return 0
}

func runAdd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hud-docs add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	config := fs.String("config", "", "the config file (default os.UserConfigDir()/tensorwire/hud/docs.json)")
	name := fs.String("name", "", "root name (default derived from folder name)")
	repo := fs.String("repo", "", "repo group name (default same as name)")
	kind := fs.String("kind", "doc", "doc kind: "+strings.Join(docs.Kinds, ", "))
	noGraph := fs.Bool("no-graph", false, "search docs without drawing them on the graph")
	depth := fs.Int("depth", 0, "maximum folder depth below the root (0 is unlimited)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: hud-docs add [-config <file>] [-name <name>] [-repo <repo>] [-kind <kind>] [-no-graph] [-depth <n>] <folder>")
		return 2
	}
	cfgPath := *config
	if cfgPath == "" {
		var err error
		if cfgPath, err = docs.DefaultConfigPath(); err != nil {
			fmt.Fprintln(stderr, "hud-docs add:", err)
			return 1
		}
	}
	root, added, err := docs.AddRoot(cfgPath, fs.Arg(0), *name, *repo, *kind, !*noGraph, *depth)
	if err != nil {
		fmt.Fprintln(stderr, "hud-docs add:", err)
		return 1
	}
	if !added {
		fmt.Fprintf(stdout, "already configured in %s: %s (%s)\n", cfgPath, root.Name, root.Path)
		return 0
	}
	fmt.Fprintf(stdout, "added %s (%s, kind=%s) to %s\n", root.Name, root.Path, root.Kind, cfgPath)
	return 0
}

func exePath() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		if runtime.GOOS == "windows" {
			return "hud-docs.exe"
		}
		return "hud-docs"
	}
	return exe
}

func formatAddCmd(exe, cfgPath string, customCfg bool) string {
	return formatAddCmdForOS(runtime.GOOS, exe, cfgPath, customCfg)
}

func formatAddCmdForOS(goos, exe, cfgPath string, customCfg bool) string {
	if goos == "windows" {
		parts := []string{"& " + quotePS(exe), "add"}
		if customCfg {
			parts = append(parts, "-config", quotePS(cfgPath))
		}
		parts = append(parts, `'C:\path\to\your\docs'`)
		return strings.Join(parts, " ")
	}
	parts := []string{quotePOSIX(exe), "add"}
	if customCfg {
		parts = append(parts, "-config", quotePOSIX(cfgPath))
	}
	parts = append(parts, `'/path/to/your/docs'`)
	return strings.Join(parts, " ")
}

func quotePS(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func quotePOSIX(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t'\"\\$&;|<>()?*[]{}!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

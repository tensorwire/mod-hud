# The HUD plugin: how it is built, and the pattern for each Tesseract page mod

This file says how the HUD's Docs view runs as a Tesseract page mod. A new page mod follows the same pattern. Tesseract
and ai take no change of their code for a page mod. The page mod brings its head, manifest, module, static samples,
tools and scenes as files.

## 1. The parts

A page mod is a standalone page package (`plugin/hud/`), and a tool package for each program that it needs. It names no
agent, no model and no budget.

```mermaid
flowchart LR
  subgraph PKG[the page mod: plugin/hud/]
    HEAD[page.json: the page head]
    MAN[ui/mod.json: the manifest]
    SMP[ui/samples/docs.json: the static preview]
    MOD[ui/mod.wasm: the module, built from module/]
    SC[ui/scenes.json: the scenes]
  end
  subgraph TOOL[the read tool: tools/hud-docs]
    TPL[tool.json: the template]
    PRG[hud-docs: the program, from cmd/hud-docs]
  end
  MOD -->|host calls call and watch| AI[ai: the mod guards]
  AI -->|tool:hud-docs| PRG
  PRG -->|reads| DOCS[the folders of docs in the config file]
  AI -->|a tree of UI kit 6| T[Tesseract: Sessions bar, the tab HUD]
```

| Part | Where | What it does |
|---|---|---|
| The page head | `plugin/hud/page.json` | It names the page mod, its tab title `HUD`, its version and its read tool (`tool:hud-docs`). |
| The manifest | `plugin/hud/ui/mod.json` | It names the hook `view`, the host calls `call` and `watch`, the read `tool:hud-docs`, UI kit 6 and contract 4. |
| The static sample | `plugin/hud/ui/samples/docs.json` | A static preview tree that the Mod Store draws before install, with zero module code run. |
| The module | `module/` | Go built for `wasip1` as a reactor. It exports `inbuf` and `view`, and it imports only `ai.call` and `ai.watch`. |
| The view | `docview/` | Plain Go: the state of one viewer, its events, its layouts and its tree. Its tests run on each machine. |
| The read tool | `tools/hud-docs/tool.json` | The template of a user tool that only reads. ai checks each input against it and builds the argv itself. |
| The program | `cmd/hud-docs/` | It reads the folders of docs and answers one op as JSON: a page of the index, a search, or a part of a doc. |
| The format | `internal/wire/` | The answers of the tool. The module and the program import the same package. |
| The scenes | `plugin/hud/ui/scenes.json` | Tesseract's tier 3 runner reads them, and drives the page mod in a browser. |
| The stage | `cmd/hud-stage/` | It builds the read tool's program and fills its template for this machine. |

## 2. The rules that each plugin keeps

- **No code of the plugin runs in the page.** The module runs in ai under the mod guards, and it answers trees of the UI
  kit. Tesseract draws each tree with its own parts.
- **The module has no network, no files and no clock.** Its data comes from its reads, and each read is a tool of its
  page head. A tool's program runs as the person, so the program reads the person's files.
- **Hold the module to ai's bounds.** One hook has at most 100 ms. One tree holds at most 5,000 nodes and 512 KiB, with a
  depth of 32. A node holds 4 KiB of text, and an attribute 1 KiB. One read answers at most 512 KiB and 1,000 items in a list.
  One view waits on 16 reads at most.
- **A Go module runs many times slower than the same code on the machine.** So the HUD module:
  - reads the index in pages of 100 docs, at most 45 pages,
  - reads a large doc in parts of 16 KiB,
  - writes the rows of its graph once for each new index, and keeps them while nothing changes,
  - leaves the layout and the motion of the graph to Tesseract.
- **Test the module under the guards.** `module/module_test.go` builds the module as ai builds it. It runs the module in wazero
  with ai's memory bound and deadline. It fails when one hook makes more function calls than its budget allows.
- **A tool's text input takes a closed set of characters.** The module escapes a query and a doc id with
  `wire.Escape`, and the program reads them back with `wire.Unescape`. A test holds the template's charset equal to
  `wire.Charset`.
- **Each tool op answers its error as words.** The module shows the words, and never an empty page.

## 3. The Docs view

The view has these parts.

| Part | How it works |
|---|---|
| The tabs Rings, Circle, Areas, Links, Timeline and 3D Orbit | Each is a layout of one `netgraph` node. Its `gchunk` leaves hold one row for each doc, and Tesseract draws them. |
| The tabs Directory and Recent | Two lists of the docs that pass the filters, at most 160 rows. Recent puts the last changed docs first. |
| The chips of the repos and the kinds, with their counts | Two rows of buttons. A click on a repo's or a kind's label on the graph sets the same filter. |
| The full-text search | Type in the search box (`key: "find"`), then press Enter or click `Search` (`key: "go"`) to run `hud-docs -op search` (best 60 hits, each with matching lines opening at that line). The `find` key avoids the Tesseract `1.0.3` `hud.q` Enter intercept. |
| The reader | The doc's Markdown as `doc` parts, with back, top, close, a list of contents, and next part for a large doc. |
| A link in a doc | On Tesseract `1.0.3`, links inside the text are plain words and only the `Links` bar opens docs. The `Links` bar shows the first 24 links of the part on screen, and omits doc names inside code marks. |

The graph takes at most 4,500 docs. With more, the read tool answers an error that names the two ways out: fewer roots,
or `graph` false on a root. The rows of the graph hold at most 420 KiB. Past that, the graph leaves out the docs at the end
of the index. The line under the graph says how many docs it draws.

Search reads the text of a doc of up to 4 MiB, and finds a larger one by its name and title. The reader opens a doc of up
to 2 MiB.

## 4. Stage and install

Most people install HUD from the Mod Store. These lines are for your own build. Run them from the repo root, on the
machine that runs ai. Use absolute paths.

```sh
go run ./cmd/hud-stage -out <folder> -config <config file> -ai <ai binary>
ai tool import -from <folder>/hud-docs-0.1.5.tar
ai pages install from=<the HUD checkout>/plugin/hud tinygo=<pinned tinygo> binaryen=<its bin folder> goroot=<Go root>
ai pages interface name=hud on=1
```

- The import of an unsigned tool package asks the person to type `hud-docs@0.1.5 unsigned` at a terminal.
- `ai pages install` builds the module straight from the git checkout's `module/` folder and installs the page mod off.
- `ai pages interface name=hud on=1` asks the person to type `yes`.
- Then Tesseract shows the tab `HUD` on the Sessions side.

The config file names the folders of docs:

```json
{"roots": [
  {"name": "specs", "repo": "product", "path": "/home/me/src/product/docs/spec", "kind": "spec"},
  {"name": "notes", "repo": "product", "path": "/home/me/src/product/docs/sessions", "kind": "log", "graph": false},
  {"name": "readme", "repo": "product", "path": "/home/me/src/product", "kind": "doc", "depth": 1}
]}
```

| Field | What it holds |
|---|---|
| `name` | The first part of each doc's id. It is unique in the file. |
| `repo` | The group of the chips and the layouts. Several roots can share one repo. |
| `path` | An absolute folder. |
| `kind` | One of `spec`, `plan`, `design`, `legal`, `research`, `runbook`, `doc` and `log`. A file name with SPEC, PLAN, ROADMAP or RUNBOOK makes a doc a spec, a plan or a runbook. |
| `graph` | `false`: search reads the docs of the root, and the graph does not draw them. |
| `depth` | The most folders below the root. 0 is no bound. |

## 5. Prove a change

- `go vet ./... && go test ./...` runs each test, the module under the guards too.
- `go run ./cmd/hud-stage -out <folder> -corpus 140 -ai <ai binary>` stages the read tool on a made-up tree of docs. The
  scenes read that tree.
- Tesseract's tier 3 runner drives the scenes on the page mod in a browser. Its rig must hold the read tool first,
  because the runner installs the interface alone.

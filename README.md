# HUD: a map of your docs, for Tensorwire Tesseract

HUD is a page mod for [Tensorwire Tesseract](https://tensorwire.ai). It shows the Markdown files of your folders as a
graph, with the links between them. It also gives you a full-text search and a reader.

HUD reads your docs and never changes them. They stay on your computer, and HUD sends them nowhere.

HUD reads them with its own read tool, `hud-docs`. Your agents in ai can use that tool too. The text that an agent reads
goes to the model that the agent runs on.

## Install

In Tesseract, open the Mod Store and install **HUD**. The read tool `hud-docs` comes with it. A new mod is off, so turn
HUD on in the Library, under Mods.

## Add your docs

The empty page of HUD shows one command with a copy button. Run it in a terminal, replacing the quoted placeholder
path (`'C:\path\to\your\docs'` on Windows, `'/path/to/your/docs'` on macOS and Linux) with your docs folder path.
Keep quotes around paths with spaces, for example `'C:\Users\You\My Docs'` in PowerShell or `'/path/to/My Docs'` in
bash or zsh. Then click **Read again**. To add another folder later, run the same command with that folder. The page
shows the new docs within five minutes.

HUD keeps the list of your folders in one settings file. The empty page shows where the file is.
[docs/PLUGIN.md](docs/PLUGIN.md) names each field of it.

## What the page does

- Six views of the graph: Rings, Circle, Areas, Links, Timeline and 3D Orbit.
- Two lists of your docs: Directory, and Recent with the last changed docs first.
- Filters for your repos and for the kinds of docs, such as specs, plans and runbooks.
- Full-text search: press Enter or click **Search** beside the search box.
- A reader with a list of contents and a **Links** bar for opening linked docs in the reader.

The graph takes up to 4,500 docs. With more, the page asks you to name fewer folders, or to keep a folder out of the
graph. Search still finds the docs of a folder that is out of the graph. The reader opens docs of up to 2 MiB.

## Source

| Path | What |
|---|---|
| `docs/PLUGIN.md` | How the page mod is built, its rules, and how to build and install your own copy. |
| `plugin/hud/` | The page package: the page head, the manifest, the preview and the test scenes. |
| `module/` | The module that ai runs under its mod guards. |
| `docview/` | The Docs view: its state, its events, its layouts and its tree. |
| `tools/hud-docs/` | The template of the read tool. |
| `cmd/hud-docs/` | The read tool's program: the index, the search and the text of a doc. |
| `cmd/hud-stage/` | It builds the read tool from this source. |
| `internal/` | The docs index, the format of the tool's answers, and a made-up tree of docs for the tests. |

HUD is also an example. A page mod of your own can follow the same pattern.

## License

MIT. Copyright (c) 2026 Tensorwire LLC. See [LICENSE](LICENSE).

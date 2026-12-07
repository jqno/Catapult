# Contributing to Catapult

This guide is for contributors and agents working on Catapult. It covers the repository layout, build and test commands, coding conventions, and how to add a source.

## Repository layout

Catapult is one binary built from three packages:

- `package main` (repository root) — entry points, registry wiring, the kitty window and the fzf UI.
- `catapult/core` — the shared surface everything uses: `Item`/`Source`, the row helpers, config, logging, and the fs/ini utilities.
- `catapult/plugin` — the sources: apps, emoji, firefox_bookmarks.

| File | Owns |
|---|---|
| `main.go` | Mode dispatch (`gui`, `__run`, `bench`); the compile-time `registry`; `appName` |
| `gui.go` | The no-argument entry point: dependency checks and re-exec into kitty. Window geometry constants. `kittyArgv`, `rcSocketPath`, `depError`, `notifyBestEffort` |
| `focus.go` | Focus-loss dismissal for the dedicated window: polls `kitty @ ls` over the spawned instance's private remote-control socket and aborts the UI (Esc-equivalent) when the window loses focus |
| `ui.go` | The streaming fzf invocation (`runUI`, `fzfArgs`), the selection dispatch, and the TTY probe |
| `bench.go` | The `bench` subcommand |
| `core/item.go` | `Item`, the `Source` interface, the payload charset, `EmitRow` |
| `core/rows.go` | Shared row helpers (`Sanitize`, `Pad`, `Fit`, `Dim`, `NameColumn`, `IconGlyph`, `FormatDisplay`) and the terminal-width probe |
| `core/config.go` | Flat `key = value` parser with generic accessors (`String`, `Bool`, `Int`), the global `Cfg`, and the defaults map. Unknown keys logged, not fatal |
| `core/log.go` | Always-on file logging with source-tagged loggers (`SourceLog(id)`). 1 MB tail truncation. `CATAPULT_DEBUG=1` mirrors to stderr |
| `core/util.go` | Shared filesystem and INI helpers (`FileExists`, `CacheRoot`, `ParseIni`) |
| `core/action.go` | Shared side-effecting actions: `CopyToClipboard` (wl-copy/xclip/xsel, OSC 52 fallback), `OpenURL`/`OpenProgram` (named browser program, incl. `flatpak run`), `DetachedCmd` |
| `plugin/apps.go` | `.desktop` scan (§3.1), entry filtering (§3.2), `Exec` parsing (§3.3), launch |
| `plugin/chrome_bookmarks.go` | Chromium/Brave/Chrome bookmarks: variant table, native + Flatpak profile resolution, `Bookmarks` JSON read (live, no cache), launch |
| `plugin/emoji.go` | `unicode-emoji` + `cldr-emoji-annotation` parsing, cached TSV, clipboard (native helper, OSC 52 fallback) |
| `plugin/firefox_bookmarks.go` | Firefox bookmarks: profile resolution, `places.sqlite` copy-on-change cache, query |
| `*_test.go` | Golden tests per source, contract test, dependency tests, fzf integration |

## Build and test

```
CGO_ENABLED=0 go build
CGO_ENABLED=0 go test ./...
CGO_ENABLED=0 go vet ./...
```

`CGO_ENABLED=0` is mandatory — the binary must be static. The build is pinned to Go ≥ 1.21; do not raise the `go` directive in `go.mod` beyond 1.21 without sign-off.

The only non-stdlib dependencies are `golang.org/x/sys/unix` (TIOCGWINSZ / termios) and `modernc.org/sqlite` (pure-Go SQLite, keeps `CGO_ENABLED=0`). Anything else is a design change requiring sign-off.

External run-time binaries are `fzf` and `kitty` only; `notify-send` is optional and best-effort, as are the clipboard helpers `wl-copy`/`xclip`/`xsel` (the emoji source prefers one when present and falls back to OSC 52) and `flatpak` plus the browser binaries the bookmark sources resolve on PATH (Chromium/Brave/Chrome, and Firefox). Do not add a run-time dependency.

## Coding conventions

### Shared row helpers, not per-source ANSI

Sources never format ANSI themselves. Compose the display field with the helpers in `core/rows.go`:

- `core.Sanitize(s)` — strip tabs, newlines, and CR from a display field.
- `core.Pad(s, width)` — right-pad to a rune-count width.
- `core.Fit(s, width)` — fit a name into the column: pad when short, truncate with a trailing `…` when long.
- `core.Dim(s)` — wrap in SGR 2.
- `core.Color(s, r, g, b)` — wrap in a 24-bit foreground color (SGR 38;2); used to tint source glyphs (the yellow app icon; the Firefox and Chrome brand icons), not for per-source ad-hoc ANSI.
- `core.NameColumn(glyphCols)` — the shared name-field width that puts the `·` separator on the 50% column of fzf's result area (the terminal midpoint less fzf's 4-column left chrome: border plus pointer gutter), given the leading glyph's display width (1 for a text glyph, 2 for an emoji). Every source uses this instead of its own block's longest name, so the separator aligns across sources and never drifts off-screen.
- `core.IconGlyph(glyph, cols)` — pad a one-cell glyph (text or Nerd Font) into the two-cell leading column the emoji source's double-width glyphs occupy, so names and the `·` separator line up across sources. Pair it with `NameColumn(2)`, not `NameColumn(cols)`. A two-cell glyph is returned unchanged.
- `core.FormatDisplay(glyph, name, desc, width)` — the canonical row shape: glyph + space + fitted name + dimmed `· description`. A row with no description has no separator to align, so it keeps the full (untruncated) name.

This keeps the visual language consistent when a source is added.

### The payload charset contract

`Item.Payload` (field 3 of the row) must match `^[A-Za-z0-9._%:+-]+$`. This is enforced by `core.EmitRow`, which logs and drops any row whose payload violates it. The contract keeps a payload from carrying the tabs and newlines that would corrupt the tab-delimited row, and keeps field 3 a single opaque token. A source that needs richer data encodes it inside its own payload and decodes it in its own `Run` — never by widening the charset or the `Item` shape.

The bookmark sources are the worked example: their payload is a URL, but URLs contain `/`, `?`, `&`, `#` and other characters outside the charset. Firefox and Chrome bookmarks percent-encode every non-alphanumeric byte into the payload (fully reversible) and decode in `Run`.

### Source-scoped logging

Use `core.SourceLog(id)` to obtain a logger tagged with the source ID. New sources log errors without touching log configuration or the truncation policy. Source failures never abort the launch: log, emit no rows for that source, continue (§D7).

### Shared actions live in core

Sources never reimplement OS integration. Put text on the clipboard with `core.CopyToClipboard(sl, text)` — it prefers `wl-copy` on Wayland and `xclip`/`xsel` on X11, falling back to OSC 52 when no helper is installed. Open a web page with `core.OpenURL(sl, program, url)` — it runs the named browser program (e.g. `firefox`), detached. When the command needs arguments (`flatpak run <app-id> <url>`), use `core.OpenProgram(sl, program, args...)`. Both take the caller's `core.SourceLog(id)` logger, are best-effort, and never abort the launcher. `core.DetachedCmd` is the shared spawn helper for anything else that must outlive the launcher. A source that copies or opens should call these instead of adding its own copy.

### Config keys are namespaced

A new source declares its own keys (`<id>.enabled`, `<id>.locale`, …) and adds their defaults to `configDefaults` in `core/config.go`. The parser never grows a per-source case — `core.Cfg.String`/`Bool`/`Int` read any namespaced key.

## Adding a source

1. New file `plugin/<id>.go` with a constructor returning something satisfying `core.Source`.
2. `Stream` emits pre-sorted rows via `core.FormatDisplay`/`core.IconGlyph`/`core.NameColumn`/`core.Dim`/`core.Sanitize`. Payload matches the charset above.
3. `Run` performs the action in-process; use the shared actions in `core/action.go` (`CopyToClipboard`, `OpenURL`/`OpenProgram`) where they fit, and log failures via `core.SourceLog(id)` and `core.LogErr`.
4. Add the constructor to `registry` in `main.go`'s `init()`, plus its `<id>.enabled` default in `core/config.go`'s `configDefaults`.
5. Add a golden test in `plugin/*_test.go`. The contract test (see below) picks the source up automatically.

**Deliberately not built:** runtime plugin discovery on disk, a config schema, a subprocess protocol, hot-reload of sources. The registry is a compile-time list because a handful of sources does not justify more.

## Tests

- **Golden tests** (`plugin/golden_test.go`) assert the exact `source \t display \t payload` row format per source, against hand-written fixtures.
- **Source contract test** (`contract_test.go`, in `package main`) runs over `registry` and asserts, for every source: valid ID, charset-safe payload, no tabs/newlines in `Display`, and deterministic ordering across two runs. A new source is covered without new test code.
- **Dependency tests** build a `PATH` sandbox in `t.TempDir()` and verify fzf-absent → 127, kitty-absent-no-TTY → 127, kitty-absent-with-TTY → inline, and `bench` succeeds with neither binary.
- **fzf integration** (`fzf_test.go`) drives `fzf --filter` with synthetic rows so no TTY is needed.

Run the lot with `CGO_ENABLED=0 go test ./...`.

## `bench`

`catapult bench` prints per-source row count and stream time. It does not require fzf or kitty, so it runs on CI machines and bare containers. Use it to check that a change has not regressed the §12 performance targets.

# Catapult

A keyboard launcher for Linux. Press one hotkey, a small kitty window appears with a fuzzy-searchable list, type a few letters, hit Enter, and the thing you picked happens: an app starts, an emoji lands on the clipboard, a bookmark opens in the browser. Escape closes it and nothing happens.

There is exactly one runtime artifact: a static Go binary. No daemon, no cache files to install, no plugin directory, no language runtime at run time.

## Requirements

Catapult needs two external binaries at run time:

| Binary | Install | Role |
|---|---|---|
| [`fzf`](https://github.com/junegunn/fzf) | `sudo dnf install fzf` | Owns the list, matching, and keyboard handling |
| [`kitty`](https://github.com/kovidgoyal/kitty) | `sudo dnf install kitty` | Hosts the launcher window |

Version floors: fzf ≥ 0.59, kitty ≥ 0.19.3.

The **emoji** source additionally needs two Fedora data packages (data only — no
binaries), which Catapult does not bundle:

| Package | Provides | Install |
|---|---|---|
| `unicode-emoji` | `emoji-test.txt` — the emoji list, names and codepoints | `sudo dnf install unicode-emoji` |
| `cldr-emoji-annotation` | CLDR annotations — the searchable keywords | `sudo dnf install cldr-emoji-annotation` |

Install both at once:

```
sudo dnf install unicode-emoji cldr-emoji-annotation
```

If either package is missing, the emoji source logs the reason and emits no rows; apps and the bookmark sources are unaffected.

If kitty is absent but Catapult is launched from a terminal, it runs the UI inline in the current terminal. If fzf is absent, or kitty is absent on a hotkey launch (no TTY), Catapult logs the cause, sends a desktop notification if `notify-send` is present, and exits 127.

`notify-send` is optional and best-effort; it is never a hard dependency. The same is true of the clipboard helpers `wl-copy` (Wayland) and `xclip`/`xsel` (X11): the emoji source prefers one when present and otherwise falls back to OSC 52.

Go ≥ 1.21 is build-time only.

## Build and install

```
CGO_ENABLED=0 go build
```

Put the resulting binary on your PATH, e.g.:

```
install -Dm755 catapult ~/.local/bin/catapult
```

The binary is fully static (`CGO_ENABLED=0`) and starts in a few milliseconds.

## Hotkey setup

Set up a GNOME custom shortcut (Settings → Keyboard → View and Customize Shortcuts → Custom Shortcuts). The **command** field is the binary's absolute path, with **no arguments and no wrapper script**:

```
/home/<you>/.local/bin/catapult
```

Catapult detects whether it is already inside kitty and, when it is not, re-execs itself into a new kitty window with the right flags. The window opens at a fixed small size — about ten search results — and the window manager centers it. Closing the window is the launcher exiting; it also closes as soon as it loses focus, exactly as if you had pressed Escape. There is nothing else to configure for the window.

## Config

A flat `key = value` file at `$XDG_CONFIG_HOME/catapult/config` (default `~/.config/catapult/config`). A missing file means all defaults. Keys are namespaced by source ID; unknown keys are logged, not fatal.

| Key | Default | Meaning |
|---|---|---|
| `apps.enabled` | `true` | Show the apps source |
| `chrome_bookmarks.enabled` | `true` | Show the Chrome/Chromium/Brave bookmarks source |
| `chrome_bookmarks.browser` | `chromium` | Which Chromium-family browser to read: `chromium`, `brave`, or `chrome` |
| `chrome_bookmarks.binary` | *(empty)* | Executable used to open a bookmark. Empty auto-detects the browser's common names on PATH (Chromium: `chromium`, `chromium-browser`; Brave: `brave-browser`, `brave`; Chrome: `google-chrome`, `google-chrome-stable`), then falls back to `flatpak run`. Set it to pin a differently named executable. |
| `chrome_bookmarks.profile` | `auto` | Profile name to read; `auto` picks the last-used / `Default` / first profile that has bookmarks |
| `emoji.enabled` | `true` | Show the emoji source |
| `emoji.locale` | `en` | CLDR keyword language (does not affect desktop entries) |
| `firefox_bookmarks.enabled` | `true` | Show the Firefox bookmarks source |
| `firefox_bookmarks.profile` | `default` | Firefox profile name to read (falls back to the active profile if the named one has no database) |
| `firefox_bookmarks.browser` | `firefox` | Browser binary used to open a selected bookmark (resolved on PATH) |
| `log.level` | `error` | One of `error`, `warn`, `info`, `debug` |
| `snippets.enabled` | `true` | Show the snippets source |
| `snippets.<label>` | *(none)* | Define a snippet: `<label>` is the name shown on the left, the value is the text shown on the right and copied |

Example:

```
apps.enabled = true
chrome_bookmarks.browser = brave
emoji.locale = en
firefox_bookmarks.profile = default
firefox_bookmarks.browser = firefox
log.level = info
snippets.email = jane@example.com
snippets.address = 123 Main Street, Springfield
```

Window geometry is **not** configurable — it is fixed in the binary so the hotkey path has one source of truth.

## Cache and log locations

Catapult writes a few cache files so subsequent launches are fast. None need to be installed or maintained by hand.

| Path | Contents |
|---|---|
| `$XDG_CACHE_HOME/catapult/emoji.tsv` *(default `~/.cache/catapult/`)* | Parsed emoji data, keyed on the source files' size+mtime |
| `$XDG_CACHE_HOME/catapult/places.sqlite` | Copy of Firefox's `places.sqlite` (never queried live) |
| `$XDG_CACHE_HOME/catapult/stat.json` | Freshness record for the places copy |
| `$XDG_STATE_HOME/catapult/catapult.log` *(default `~/.cache/catapult/catapult.log`)* | Always-on log, truncated at 1 MB keeping the newest |

Set `CATAPULT_DEBUG=1` to mirror the log to stderr and force `log.level=debug`.

## Sources

### Apps

Scans `.desktop` files under `$XDG_DATA_HOME/applications`, each `$XDG_DATA_DIRS/applications`, the Flatpak and Snap export dirs, and `/usr/share/pixmaps`. Entries are filtered per the Desktop Entry Specification 1.5: `Type=Application` only, `Hidden` and `NoDisplay` skipped, `OnlyShowIn`/`NotShowIn` matched against `$XDG_CURRENT_DESKTOP`, `TryExec` resolved. Localized keys (`Name[nl]`, etc.) are ignored — only the unlocalized values are read.

`Exec` is parsed in two stages (string unescape, then quoting split) and field codes are expanded: `%f`/`%F`/`%u`/`%U` removed (the launcher opens no files), `%i` expands to `--icon <name>`, `%c` to the name, `%k` to the desktop file path, deprecated codes dropped, `%%` to a literal `%`. An unrecognised field code makes the entry invalid.

Apps are cached nothing: a full rescan is the freshness mechanism, so a newly installed app appears on the next invocation. `Terminal=true` apps spawn in a new kitty window.

### Emoji

Reads Unicode's `emoji-test.txt` (fully-qualified sequences only) from the Fedora package `unicode-emoji`, and CLDR keyword annotations from `cldr-emoji-annotation` (see [Requirements](#requirements) for the install command). If either package is missing, this source fails gracefully (logs the reason and emits no rows; the launcher still works). The parsed dataset is cached as `emoji.tsv`, rebuilt only when the source files change.

Selecting an emoji writes it to the clipboard. A native clipboard helper is used when one is on PATH — `wl-copy` on Wayland, `xclip`/`xsel` on X11 — because some terminals (GNOME Terminal/VTE among them) do not honour OSC 52. If no helper is installed, Catapult falls back to OSC 52 to `/dev/tty`, which kitty and foot implement. The helpers are optional and best-effort; the emoji source works without them.

### Firefox bookmarks

Reads Firefox bookmarks from a **copy** of `places.sqlite` (never the live database). The Firefox profile is resolved from `$XDG_CONFIG_HOME/mozilla/firefox` (default `~/.config/mozilla/firefox`) first, then the legacy `~/.mozilla/firefox`; within a location the profile named by `firefox_bookmarks.profile` is preferred, then the one Firefox marks `Default=1`, and only profiles that actually contain a `places.sqlite` are considered.

On each launch it stats the source `places.sqlite`, `-wal`, and `-shm`; if anything changed, it copies all three to a temp file, verifies the bookmark query works, then atomically renames over the cache copy. A torn copy falls back to the previous good copy and leaves the stat record untouched so the next launch retries.

The folder path is shown dimmed beside each bookmark. Selecting one opens the URL in Firefox — explicitly, via the binary named by `firefox_bookmarks.browser` (default `firefox`), not the system's default handler.

### Chrome bookmarks

Reads bookmarks from a Chromium-family browser — Chromium, Brave, or Chrome — chosen with `chrome_bookmarks.browser`. They all store bookmarks the same way: a JSON file named `Bookmarks` inside each profile directory, so one source reads any of them. Only the profile base directory and the launch command differ.

Both a native and a **Flatpak** install are detected. The profile base is looked up under the native location (`$XDG_CONFIG_HOME/chromium`, `$XDG_CONFIG_HOME/BraveSoftware/Brave-Browser`, or `$XDG_CONFIG_HOME/google-chrome`) and then the Flatpak sandbox (`~/.var/app/<app-id>/config/<subdir>`, e.g. `~/.var/app/org.chromium.Chromium/config/chromium`). Within a base the profile named by `chrome_bookmarks.profile` is preferred, then the one in `Local State`'s `profile.last_used`, then `Default`, then `Profile N`; only profiles that actually contain a `Bookmarks` file are considered.

Unlike Firefox's `places.sqlite`, the file is read live — it is a small JSON document Chromium rewrites atomically, so there is no lock to work around and no cache copy to keep. If the live file is missing or mid-write, `Bookmarks.bak` is used instead.

Selecting a bookmark opens the URL in the browser that holds the profile: the native binary when one of its common names is on PATH (Chromium `chromium` / `chromium-browser`, Brave `brave-browser` / `brave`, Chrome `google-chrome` / `google-chrome-stable`), otherwise `flatpak run <app-id> <url>` (so `flatpak` must be on PATH for a Flatpak install).

If your browser's executable has an unusual name, pin it in the config file at `$XDG_CONFIG_HOME/catapult/config` (default `~/.config/catapult/config`; create it if it does not exist):

```
chrome_bookmarks.binary = chromium-browser
```

`chrome_bookmarks.binary` overrides the launch program entirely. To check what the source actually did, read the log at `$XDG_STATE_HOME/catapult/catapult.log` (default `~/.cache/catapult/catapult.log`) — a launch that fails to find its browser is logged there.

### Snippets

Serves text snippets you define by hand in the config file, one per line:

```
snippets.email = jane@example.com
snippets.address = 123 Main Street, Springfield
```

The label (after `snippets.`) is the name shown on the left. The value (right of the `=`) is the text shown dimmed on the right and copied to the clipboard when the row is selected. There is no external state and no cache: the snippets are already in memory, so the source is instant.

Labels are free-form. A label or value that is empty is skipped, and `enabled` is reserved for the on/off toggle. Selecting a snippet writes its value to the clipboard using the same helper chain as the emoji source.

Each source leads with a Nerd Font glyph: a yellow application icon (󱓟) for apps, a green note icon (󱦹) for snippets, and brand-colored icons for the bookmarks (Firefox `` / Chrome ``). These glyphs are cosmetic only. Without a Nerd Font the icons fall back to whatever the terminal substitutes — nothing else changes.

## Writing a source

There is no runtime plugin system: no plugin directory, no subprocess protocol, no on-disk discovery, no hot-reload. A "plugin" is a source — a Go file in `plugin/` compiled into the one binary. Adding one means implementing the `core.Source` interface and registering it.

### The interface

Every source implements `core.Source` (defined in `core/item.go`):

```go
type Source interface {
	ID() string
	Stream(ctx context.Context, emit func(Item) error) error
	Run(ctx context.Context, payload string) error
}
```

- `ID()` returns the source's short, stable identifier (e.g. `"apps"`). It namespaces the source's config keys and tags its rows and logs.
- `Stream` produces the rows. It sorts internally before emitting, then calls `emit` once per row and returns when done. A source that fails to gather its data logs the reason via `core.SourceLog(id)` and returns `nil` with no rows — a broken source must never abort the launch.
- `Run` performs the action for a row that was selected, decoding whatever the source put in the payload.

`Item` is one row:

```go
type Item struct {
	Source  string // source ID
	Display string // pre-formatted, ANSI allowed, tabs/newlines stripped
	Payload string // charset-safe token; decoded by the owning source
}
```

### The row format

Rows are tab-delimited `source \t display \t payload`. Build the display field with the shared helpers in `core/rows.go` rather than formatting ANSI yourself, so the separator aligns across sources:

- `core.Sanitize` strips tabs, newlines and CR.
- `core.Color(s, r, g, b)` wraps a glyph in a 24-bit foreground color (used to tint the Firefox and Chrome icons).
- `core.FormatDisplay(glyph, name, desc, width)` builds the canonical `glyph name · description` shape (the `·` tail is dimmed).
- `core.NameColumn(glyphCols)` supplies the shared name width (1 for a text glyph, 2 for an emoji).
- `core.IconGlyph(glyph, cols)` pads a one-cell glyph into the two-cell leading column the emoji source uses, so names and the `·` separator line up across sources. Pair it with `NameColumn(2)`.

The payload must match `^[A-Za-z0-9._%:+-]+$` (`core.PayloadCharset`), enforced by `core.EmitRow`, which logs and drops a violating row. If your data contains anything outside that charset — a URL, a file path, a JSON blob — encode it into the payload and decode it in `Run`. The Firefox bookmarks source is the worked example: it percent-encodes every non-alphanumeric byte of a URL (fully reversible) and decodes in `Run`.

### Checklist

1. Add `plugin/<id>.go` with a constructor returning something satisfying `core.Source`.
2. `Stream` emits pre-sorted rows via `core.FormatDisplay` / `core.NameColumn` / `core.Sanitize`; the payload stays inside `core.PayloadCharset`.
3. `Run` performs the action in-process. Use the shared actions in `core/action.go` where they fit — `core.CopyToClipboard` and `core.OpenURL` (which opens a URL with a named browser program) — and log failures through `core.SourceLog(id)`.
4. Register the constructor in `init()` in `main.go` (display order), and add its `<id>.enabled` default to `configDefaults` in `core/config.go`. Source keys are namespaced by ID; the config parser stays generic — a source that owns a free-form namespace of keys (like `snippets.<label>`) declares its prefix in `knownKeyPrefix` and reads the entries back with `core.Cfg.Prefix`, rather than enumerating them in the defaults map.
5. Add a golden test in `plugin/<id>_test.go`. The source contract test (`contract_test.go`) picks the new source up automatically and asserts a valid ID, a charset-safe payload, no tabs/newlines in `Display`, and deterministic ordering across two runs.

Build-time dependencies are restricted: the only non-stdlib imports are `golang.org/x/sys/unix` and `modernc.org/sqlite`, and the only run-time binaries are `fzf` and `kitty` (with `notify-send` and the clipboard helpers optional). Adding another dependency is a design change, not a plugin concern.

## `bench` subcommand

```
catapult bench
```

Prints the per-source row count and stream time, so performance regressions are measurable. `bench` does not require fzf or kitty.

## Known deviations and limitations

- **`DBusActivatable=true`** — the spec says implementations should ignore `Exec` and use D-Bus. Catapult always launches `Exec` to avoid a D-Bus dependency. Single-instance apps may take a different activation path than a desktop menu would. This is logged at debug level when it applies.
- **Linux only in v1** — no macOS build targets, no `open -a` branches.
- **Inline UI outside kitty** — running the binary in `foot`, `gnome-terminal`, or a tmux pane gives the same list in the current terminal. Emoji clipboard uses `wl-copy`/`xclip`/`xsel` when one is installed, and otherwise falls back to OSC 52 (honoured by kitty and foot; not by GNOME Terminal) and fails silently if neither is available.
- **Desktop-entry localization is not supported** — only the unlocalized `Name`, `Comment`, `GenericName`, and `Keywords` are read. `$LANG`, `$LC_MESSAGES`, and `$LC_ALL` are not inspected.

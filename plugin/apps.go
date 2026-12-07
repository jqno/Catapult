package plugin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"catapult/core"
)

// Apps scans .desktop files, parses Exec, and launches applications.
// It caches nothing: a full rescan is the freshness mechanism (§7.1).
type Apps struct{}

func NewApps() *Apps { return &Apps{} }

func (a *Apps) ID() string { return "apps" }

// appEntry is a parsed, filtered .desktop entry kept in memory.
type appEntry struct {
	id              string
	name            string
	genericName     string
	comment         string
	icon            string   // Icon= value (name or absolute path); may be empty
	keywords        string   // comma-joined, unlocalized
	pathKey         string   // Path= working directory; may be empty
	argv            []string // parsed Exec argv, field codes expanded
	terminal        bool
	dbusActivatable bool
	desktopPath     string
}

func (a *Apps) Stream(ctx context.Context, emit func(core.Item) error) error {
	entries := scanApps()
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].name) < strings.ToLower(entries[j].name)
	})
	// Shared name column: every source places the "·" separator at the same
	// terminal midpoint rather than at its own block's longest name.
	w := core.NameColumn(2)
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		desc := e.comment
		if desc == "" {
			desc = e.genericName
		}
		if e.keywords != "" {
			if desc != "" {
				desc += " · " + e.keywords
			} else {
				desc = e.keywords
			}
		}
		disp := core.FormatDisplay(core.IconGlyph(appGlyph, 1), e.name, desc, w)
		if err := emit(core.Item{Source: a.ID(), Display: disp, Payload: e.id}); err != nil {
			return err
		}
	}
	return nil
}

// appGlyph is the Nerd Font application icon 󱓟 (U+F14DF, single-width),
// tinted yellow.
var appGlyph = core.Color("\U000F14DF", 0xFF, 0xD7, 0x00)

func (a *Apps) Run(ctx context.Context, payload string) error {
	entries := scanApps()
	for i := range entries {
		if entries[i].id == payload {
			return launchApp(&entries[i])
		}
	}
	return core.LogErr(core.SourceLog(a.ID()), "launch", "unknown app id: "+payload)
}

func launchApp(e *appEntry) error {
	sl := core.SourceLog("apps")
	if e.dbusActivatable {
		sl.Debugf("dbus-activatable entry %s launched via Exec (deviation §3.3)", e.id)
	}
	argv := e.argv
	if len(argv) == 0 {
		return core.LogErr(sl, "launch", "empty Exec", e.id)
	}
	if e.terminal {
		// D1: Terminal=true spawns in a new kitty window.
		full := append([]string{"-e"}, argv...)
		cmd := core.DetachedCmd("kitty", full...)
		if err := cmd.Start(); err != nil {
			return core.LogErr(sl, "launch", err.Error(), "kitty", strings.Join(argv, " "))
		}
		go cmd.Wait()
		return nil
	}
	cmd := core.DetachedCmd(argv[0], argv[1:]...)
	if e.pathKey != "" {
		if abs, err := filepath.Abs(e.pathKey); err == nil {
			cmd.Dir = abs
		}
	}
	// Detach: stdin closed so the app cannot grab the launcher's input.
	if err := cmd.Start(); err != nil {
		return core.LogErr(sl, "launch", err.Error(), e.id, strings.Join(argv, " "))
	}
	go cmd.Wait()
	return nil
}

// ---------- .desktop scan (§3.1) ----------

// dataDirs returns the applications/ search dirs in precedence order, deduped
// by absolute path. Order: XDG_DATA_HOME, XDG_DATA_DIRS, Flatpak, Snap.
func dataDirs() []string {
	home, _ := os.UserHomeDir()
	var dirs []string
	add := func(p string) {
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		for _, d := range dirs {
			if d == p {
				return
			}
		}
		dirs = append(dirs, p)
	}

	xh := os.Getenv("XDG_DATA_HOME")
	if xh == "" {
		xh = filepath.Join(home, ".local", "share")
	}
	add(filepath.Join(xh, "applications"))

	xd := os.Getenv("XDG_DATA_DIRS")
	if xd == "" {
		xd = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(xd, ":") {
		add(filepath.Join(d, "applications"))
	}
	// Flatpak + Snap exports.
	for _, d := range extraDataDirs() {
		add(d)
	}
	return dirs
}

// extraDataDirs returns the Flatpak and Snap applications dirs. Extracted as a
// var so tests can suppress system dirs that exist on the host.
var extraDataDirs = func() []string {
	home, _ := os.UserHomeDir()
	return []string{
		"/var/lib/flatpak/exports/share/applications",
		filepath.Join(home, ".local", "share", "flatpak", "exports", "share", "applications"),
		"/var/lib/snapd/desktop/applications",
	}
}

func scanApps() []appEntry {
	dirs := dataDirs()
	seenPath := make(map[string]bool)
	seenID := make(map[string]bool)
	var entries []appEntry
	for _, d := range dirs {
		files, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
		for _, de := range files {
			if de.IsDir() || !strings.HasSuffix(de.Name(), ".desktop") {
				continue
			}
			full := filepath.Join(d, de.Name())
			if seenPath[full] {
				continue
			}
			seenPath[full] = true
			id := desktopID(full, d)
			if id == "" || seenID[id] {
				continue
			}
			e, ok := parseDesktopFile(full, id)
			if !ok {
				continue
			}
			seenID[id] = true
			entries = append(entries, e)
		}
	}
	return entries
}

// desktopID makes the path relative to its applications dir and replaces / with -.
// dataDirs() only yields applications/ subdirs, so every file under one is
// inside an applications/ subdirectory of a data dir and thus has an ID.
func desktopID(full, appsDir string) string {
	rel, err := filepath.Rel(appsDir, full)
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(filepath.ToSlash(rel), "/", "-")
}

// ---------- .desktop parsing (§3.2, §3.3) ----------

func parseDesktopFile(path, id string) (appEntry, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return appEntry{}, false
	}
	kv, ok := parseDesktopGroup(data)
	if !ok {
		return appEntry{}, false
	}
	get := func(key string) string { return kv[key] }

	if t := get("Type"); t != "Application" {
		return appEntry{}, false
	}
	if get("Hidden") == "true" {
		return appEntry{}, false
	}
	if get("NoDisplay") == "true" {
		return appEntry{}, false
	}
	if !showInCurrentDesktop(get("OnlyShowIn"), get("NotShowIn")) {
		return appEntry{}, false
	}
	if te := get("TryExec"); te != "" && !resolvesExecutable(te) {
		return appEntry{}, false
	}

	name := get("Name")
	if name == "" {
		return appEntry{}, false
	}

	argv, ok := parseExec(get("Exec"), name, get("Icon"), path)
	if !ok {
		return appEntry{}, false
	}

	e := appEntry{
		id:              id,
		name:            name,
		genericName:     get("GenericName"),
		comment:         get("Comment"),
		icon:            get("Icon"),
		keywords:        get("Keywords"),
		pathKey:         get("Path"),
		argv:            argv,
		terminal:        get("Terminal") == "true",
		dbusActivatable: get("DBusActivatable") == "true",
		desktopPath:     path,
	}
	return e, true
}

// parseDesktopGroup reads the [Desktop Entry] group into a map. Localized keys
// (Key[locale]) are discarded — unlocalized values only (§3.2).
func parseDesktopGroup(data []byte) (map[string]string, bool) {
	m := make(map[string]string)
	inGroup := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			inGroup = t == "[Desktop Entry]"
			continue
		}
		if !inGroup {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		// Discard localized variants: Key[locale].
		if strings.IndexByte(key, '[') >= 0 {
			continue
		}
		m[key] = strings.TrimSpace(line[eq+1:])
	}
	return m, true
}

func showInCurrentDesktop(only, notIn string) bool {
	desk := os.Getenv("XDG_CURRENT_DESKTOP")
	if desk == "" {
		// No desktop info: show unless OnlyShowIn is present.
		return only == ""
	}
	current := strings.Split(desk, ":")
	has := func(list string) bool {
		if list == "" {
			return false
		}
		for _, c := range current {
			for _, x := range strings.Split(list, ";") {
				if x != "" && x == c {
					return true
				}
			}
		}
		return false
	}
	if has(notIn) {
		return false
	}
	if only != "" && !has(only) {
		return false
	}
	return true
}

func resolvesExecutable(s string) bool {
	if strings.Contains(s, "/") {
		fi, err := os.Stat(s)
		return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
	}
	_, err := exec.LookPath(s)
	return err == nil
}

// ---------- Exec parsing (§3.3) ----------

// unescapeString implements stage 1: \\ \s \n \t \r run before quoting.
func unescapeString(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '\\':
				b.WriteByte('\\')
				i++
			case 's':
				b.WriteByte(' ')
				i++
			case 'n':
				b.WriteByte('\n')
				i++
			case 't':
				b.WriteByte('\t')
				i++
			case 'r':
				b.WriteByte('\r')
				i++
			default:
				b.WriteByte(s[i])
			}
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// token is a split Exec argument with its quoted state.
type token struct {
	text   string
	quoted bool
}

// splitExec splits on unquoted spaces, undoing quoting (stage 2). A token's
// `quoted` flag is true if it contained any double-quoted section.
func splitExec(s string) []token {
	var toks []token
	var cur strings.Builder
	inQuote := false
	inToken := false
	wasQuoted := false
	flush := func() {
		if inToken {
			toks = append(toks, token{text: cur.String(), quoted: wasQuoted})
			cur.Reset()
			inToken = false
			wasQuoted = false
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"' && !inQuote:
			inQuote = true
			wasQuoted = true
			inToken = true
			i++
		case c == '"' && inQuote:
			inQuote = false
			i++
		case c == '\\' && inQuote && i+1 < len(s):
			// Inside quotes, \ escapes " ` $ \ only.
			switch s[i+1] {
			case '"', '`', '$', '\\':
				cur.WriteByte(s[i+1])
				inToken = true
				i += 2
			default:
				cur.WriteByte(c)
				i++
			}
		case (c == ' ' || c == '\t') && !inQuote:
			flush()
			i++
		default:
			cur.WriteByte(c)
			inToken = true
			i++
		}
	}
	flush()
	return toks
}

// parseExec runs both stages and expands field codes. Returns ok=false if any
// rule is violated (entry should be skipped).
func parseExec(raw, name, icon, desktopPath string) ([]string, bool) {
	if raw == "" {
		return nil, false
	}
	unescaped := unescapeString(raw)
	toks := splitExec(unescaped)

	var argv []string
	multiCodes := 0 // count of %f/%u/%F/%U; at most one
	for _, t := range toks {
		// %i, %F, %U must be an argument on their own.
		switch t.text {
		case "%i":
			if t.quoted {
				return nil, false
			}
			if icon != "" {
				argv = append(argv, "--icon", icon)
			}
			continue
		case "%F", "%U":
			if t.quoted {
				return nil, false
			}
			continue
		}
		expanded, ok := expandFieldCodes(t.text, name, desktopPath)
		if !ok {
			return nil, false
		}
		// Track file/url field codes; they may appear embedded (e.g. "file:%f").
		// Count occurrences to enforce at-most-one.
		if strings.Contains(t.text, "%f") || strings.Contains(t.text, "%u") ||
			strings.Contains(t.text, "%F") || strings.Contains(t.text, "%U") {
			multiCodes++
		}
		if multiCodes > 1 {
			return nil, false
		}
		// Field codes must not appear inside a quoted argument.
		if t.quoted && containsFieldCode(t.text) {
			return nil, false
		}
		if expanded != "" {
			argv = append(argv, expanded)
		}
	}
	return argv, true
}

func containsFieldCode(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		if i+1 < len(s) {
			switch s[i+1] {
			case 'f', 'F', 'u', 'U', 'i', 'c', 'k', 'd', 'D', 'n', 'N', 'v', 'm':
				return true
			}
		}
	}
	return false
}

// expandFieldCodes expands codes in a single token. Returns ("", ok=false) on
// an unrecognised field code. Empty results are dropped by the caller.
func expandFieldCodes(s, name, desktopPath string) (string, bool) {
	var b strings.Builder
	i := 0
	for i < len(s) {
		if s[i] != '%' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 >= len(s) {
			return "", false // trailing % is invalid
		}
		code := s[i+1]
		switch code {
		case 'f', 'F', 'u', 'U':
			// Removed: launcher opens no files.
		case 'd', 'D', 'n', 'N', 'v', 'm':
			// Deprecated: remove and ignore.
		case 'i':
			// Handled as a standalone argument upstream; embedded %i is invalid.
			return "", false
		case 'c':
			b.WriteString(name)
		case 'k':
			b.WriteString(desktopPath)
		case '%':
			b.WriteByte('%')
		default:
			return "", false
		}
		i += 2
	}
	return b.String(), true
}

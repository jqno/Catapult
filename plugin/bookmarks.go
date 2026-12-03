package plugin

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"catapult/core"

	_ "modernc.org/sqlite"
)

// Bookmarks reads Firefox bookmarks from a cached copy of places.sqlite
// (never the live DB).
type Bookmarks struct{}

func NewBookmarks() *Bookmarks { return &Bookmarks{} }

func (b *Bookmarks) ID() string { return "bookmarks" }

type bookmarkRow struct {
	title  string
	url    string
	folder string
}

func (b *Bookmarks) Stream(ctx context.Context, emit func(core.Item) error) error {
	sl := core.SourceLog(b.ID())
	rows, err := loadBookmarks()
	if err != nil {
		sl.Errorf("load: %v", err)
		return nil
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].title < rows[j].title })

	w := core.NameColumn(1)
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !validBookmarkURL(r.url) {
			continue // only http(s) URLs; keeps payloads charset-safe after encoding
		}
		disp := core.FormatDisplay(bookmarkGlyph, r.title, r.folder, w)
		if err := emit(core.Item{Source: b.ID(), Display: disp, Payload: encodeURL(r.url)}); err != nil {
			return err
		}
	}
	return nil
}

const bookmarkGlyph = "›"

func (b *Bookmarks) Run(ctx context.Context, payload string) error {
	// D2: open the URL with xdg-open. Payload is the percent-encoded URL.
	return openURL(decodeURL(payload))
}

func openURL(url string) error {
	p, err := exec.LookPath("xdg-open")
	if err != nil {
		return core.LogErr(core.SourceLog("bookmarks"), "open", "xdg-open not on PATH", url)
	}
	cmd := detachedCmd(p, url)
	if err := cmd.Start(); err != nil {
		return core.LogErr(core.SourceLog("bookmarks"), "open", err.Error(), url)
	}
	go cmd.Wait()
	return nil
}

// detachedCmd builds a process detached from the launcher (new session, no stdin).
func detachedCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

// ---------- profile resolution ----------

// firefoxDirs returns the Firefox profile base directories in priority order.
// XDG-aware setups (and newer Firefox) keep profiles under
// ~/.config/mozilla/firefox; the legacy location is ~/.mozilla/firefox. The
// CATAPULT_FIREFOX_DIR override points at a synthetic profile for tests.
func firefoxDirs() []string {
	if d := os.Getenv("CATAPULT_FIREFOX_DIR"); d != "" {
		return []string{d}
	}
	var dirs []string
	if base, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(base, "mozilla", "firefox"))
	}
	home, _ := os.UserHomeDir()
	dirs = append(dirs, filepath.Join(home, ".mozilla", "firefox"))
	return dirs
}

// resolveProfileDir finds a profile directory, trying each candidate base dir
// in priority order (config first, then legacy). Within a base it prefers the
// configured profile name, then the Default=1 entry, then the first profile.
func resolveProfileDir() (string, error) {
	var firstErr error
	for _, base := range firefoxDirs() {
		dir, err := resolveProfileDirIn(base)
		if err == nil {
			return dir, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("no firefox profile found")
	}
	return "", firstErr
}

func resolveProfileDirIn(base string) (string, error) {
	want := core.Cfg.String("bookmarks.profile", "default")
	iniPath := filepath.Join(base, "profiles.ini")
	data, err := os.ReadFile(iniPath)
	if err != nil {
		// No profiles.ini: fall back to a single-profile layout.
		return globProfile(base, want)
	}
	sections := core.ParseIni(string(data))

	// Collect [ProfileN] sections in numeric order.
	type prof struct {
		name, path string
		relative   bool
		isDefault  bool
	}
	var profiles []prof
	for name, sec := range sections {
		if !strings.HasPrefix(name, "Profile") {
			continue
		}
		p := prof{name: sec["Name"], path: sec["Path"], relative: sec["IsRelative"] == "1", isDefault: sec["Default"] == "1"}
		profiles = append(profiles, p)
	}
	sort.Slice(profiles, func(i, j int) bool {
		return profileIdx(profiles[i].name, sections) < profileIdx(profiles[j].name, sections)
	})

	pick := func(p prof) (string, error) {
		dir := p.path
		if p.relative {
			dir = filepath.Join(base, dir)
		}
		return dir, nil
	}

	// Preference order: the configured name, then the entry Firefox marks
	// Default=1, then the rest in numeric order.
	pref := make([]prof, 0, len(profiles))
	seen := map[int]bool{}
	add := func(i int) {
		if !seen[i] {
			seen[i] = true
			pref = append(pref, profiles[i])
		}
	}
	for i, p := range profiles {
		if want != "" && p.name == want {
			add(i)
		}
	}
	for i, p := range profiles {
		if p.isDefault {
			add(i)
		}
	}
	for i := range profiles {
		add(i)
	}

	// A stale profiles.ini entry (such as an old empty "default" profile) can
	// sit beside the active one. Pick the first preferred profile that really
	// holds a bookmarks database, so the empty entry cannot shadow it.
	for _, p := range pref {
		dir, err := pick(p)
		if err == nil && core.FileExists(filepath.Join(dir, "places.sqlite")) {
			return dir, nil
		}
	}
	// No listed profile has a database; scan the base dir and let the caller
	// try the next base directory if this one is empty.
	return globProfile(base, want)
}

// profileIdx returns the numeric suffix of the section name for ordering.
func profileIdx(name string, sections map[string]map[string]string) int {
	for sec := range sections {
		if strings.HasPrefix(sec, "Profile") {
			if sections[sec]["Name"] == name {
				n := 0
				for _, c := range sec[len("Profile"):] {
					if c >= '0' && c <= '9' {
						n = n*10 + int(c-'0')
					}
				}
				return n
			}
		}
	}
	return 1 << 30
}

// globProfile handles missing profiles.ini: take the dir whose name matches or
// the first containing places.sqlite.
func globProfile(base, want string) (string, error) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return "", fmt.Errorf("no firefox profile: %w", err)
	}
	var fallback string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(base, e.Name())
		if !core.FileExists(filepath.Join(dir, "places.sqlite")) {
			continue // not a real profile; an empty name-match must not win
		}
		if want != "" && strings.Contains(e.Name(), want) {
			return dir, nil // name match that actually has a database
		}
		if fallback == "" {
			fallback = dir
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	// No database anywhere: still honour a name match so the caller can report
	// the missing profile rather than a generic "nothing found".
	for _, e := range entries {
		if e.IsDir() && want != "" && strings.Contains(e.Name(), want) {
			return filepath.Join(base, e.Name()), nil
		}
	}
	return "", fmt.Errorf("no firefox profile found under %s", base)
}

// ---------- cache + query (§7.3) ----------

func placesCachePath() string { return filepath.Join(core.CacheRoot(), "places.sqlite") }
func placesStatPath() string  { return filepath.Join(core.CacheRoot(), "stat.json") }

// placesKey is the freshness key: size+mtime of the source places.sqlite and
// its -wal/-shm companions.
func placesKey(profileDir string) string {
	var b strings.Builder
	for _, name := range []string{"places.sqlite", "places.sqlite-wal", "places.sqlite-shm"} {
		p := filepath.Join(profileDir, name)
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "%s|%d|%d\n", name, fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}

// ensurePlacesCache returns a queryable cached copy path. On a changed source
// it copies to a temp file, verifies the bookmark SELECT on it, and only then
// promotes it (rename + stat record). On verification failure it discards the
// temp and falls back to the previous copy (§7.3 torn-copy recovery).
func ensurePlacesCache(profileDir string) (string, error) {
	src := filepath.Join(profileDir, "places.sqlite")
	if !core.FileExists(src) {
		return "", fmt.Errorf("places.sqlite not found in %s", profileDir)
	}
	key := placesKey(profileDir)
	cached := placesCachePath()

	// Hit: cached copy matches the recorded key.
	if stored, _ := os.ReadFile(placesStatPath()); strings.TrimSpace(string(stored)) == key && core.FileExists(cached) {
		return cached, nil
	}

	if err := os.MkdirAll(core.CacheRoot(), 0o755); err != nil {
		return "", err
	}
	// Copy all three companions that exist to a temp name.
	tmp := cached + ".tmp"
	if err := copyFile(src, tmp); err != nil {
		return cachedFallback(cached, err)
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if core.FileExists(src + suf) {
			_ = copyFile(src+suf, tmp+suf)
		} else {
			_ = os.Remove(tmp + suf)
		}
	}

	// Verify the bookmark SELECT works on the temp copy before promoting.
	if _, err := queryBookmarks(tmp); err != nil {
		_ = os.Remove(tmp)
		_ = os.Remove(tmp + "-wal")
		_ = os.Remove(tmp + "-shm")
		// Torn copy: fall back to previous copy, leave stat record untouched.
		if core.FileExists(cached) {
			return cached, nil
		}
		return "", err
	}

	// Promote: rename all companions atomically over the cache copies.
	for _, suf := range []string{"", "-wal", "-shm"} {
		if core.FileExists(tmp + suf) {
			_ = os.Rename(tmp+suf, cached+suf)
		} else {
			_ = os.Remove(cached + suf)
		}
	}
	_ = os.WriteFile(placesStatPath(), []byte(key), 0o644)
	return cached, nil
}

func cachedFallback(cached string, reason error) (string, error) {
	if core.FileExists(cached) {
		return cached, nil
	}
	return "", reason
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func loadBookmarks() ([]bookmarkRow, error) {
	profileDir, err := resolveProfileDir()
	if err != nil {
		return nil, err
	}
	dbPath, err := ensurePlacesCache(profileDir)
	if err != nil {
		return nil, err
	}
	return queryBookmarks(dbPath)
}

func queryBookmarks(dbPath string) ([]bookmarkRow, error) {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout=2000")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// Folder path is assembled in-process from the folder map (deterministic
	// ordering); the spec's recursive CTE is realised by the parent walk below.
	folders, err := loadFolders(db)
	if err != nil {
		return nil, err
	}

	rows, err := db.Query(`
		SELECT b.title, p.url, b.parent
		FROM moz_bookmarks b
		JOIN moz_places p ON b.fk = p.id
		WHERE b.type = 1 AND p.hidden = 0 AND b.title != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []bookmarkRow
	for rows.Next() {
		var title, url string
		var parent int64
		if err := rows.Scan(&title, &url, &parent); err != nil {
			return nil, err
		}
		out = append(out, bookmarkRow{
			title:  title,
			url:    url,
			folder: folderPath(folders, parent),
		})
	}
	return out, rows.Err()
}

func loadFolders(db *sql.DB) (map[int64]struct {
	title  string
	parent int64
}, error) {
	rows, err := db.Query(`SELECT id, parent, title FROM moz_bookmarks WHERE type = 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]struct {
		title  string
		parent int64
	}{}
	for rows.Next() {
		var id, parent int64
		var title string
		if err := rows.Scan(&id, &parent, &title); err != nil {
			return nil, err
		}
		m[id] = struct {
			title  string
			parent int64
		}{title, parent}
	}
	return m, rows.Err()
}

// folderPath walks the parent chain from id up to the root, joining titles
// with " / ", root-first.
func folderPath(folders map[int64]struct {
	title  string
	parent int64
}, id int64) string {
	var parts []string
	visited := map[int64]bool{}
	for id != 0 && !visited[id] {
		visited[id] = true
		f, ok := folders[id]
		if !ok {
			break
		}
		if f.title != "" {
			parts = append([]string{f.title}, parts...)
		}
		id = f.parent
	}
	return strings.Join(parts, " / ")
}

// ---------- URL payload encoding ----------
//
// The bookmark payload is a URL, but URLs contain '/', '?', '&', '#' and other
// characters outside the §4.1 charset. We percent-encode every non-alphanumeric
// byte into the payload (fully reversible) so it stays charset-safe and free of
// the tabs and newlines that would corrupt the tab-delimited row. Run decodes
// it back to the real URL.

func encodeURL(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0F])
	}
	return b.String()
}

func decodeURL(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '%' && i+2 < len(s) {
			hi := hexVal(s[i+1])
			lo := hexVal(s[i+2])
			if hi >= 0 && lo >= 0 {
				b.WriteByte(byte(hi*16 + lo))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// validBookmarkURL keeps only http(s) URLs so xdg-open receives a real target.
func validBookmarkURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

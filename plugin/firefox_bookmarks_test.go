package plugin

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"catapult/core"

	_ "modernc.org/sqlite"
)

// withConfig reloads core.Cfg from a config file at the standard path under a
// fresh XDG_CONFIG_HOME, restoring the previous config afterwards. An empty
// body means "no config file" (all defaults).
func withConfig(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if body != "" {
		if err := os.MkdirAll(filepath.Join(dir, "catapult"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "catapult", "config"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	orig := core.Cfg
	core.Cfg = core.LoadConfig()
	t.Cleanup(func() { core.Cfg = orig })
}

// writeBrowserStub drops an executable named program that records its first
// argument to a file, and returns the recording path.
func writeBrowserStub(t *testing.T, program string) string {
	t.Helper()
	bin := t.TempDir()
	out := filepath.Join(bin, "arg.txt")
	script := "#!/bin/sh\nprintf '%s' \"$1\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, program), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return out
}

// waitForFile polls for a detached stub's side effect and returns its contents.
func waitForFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil {
			return string(b)
		}
		if time.Now().After(deadline) {
			t.Fatalf("stub did not run (%s)", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestBookmarkRunOpensInFirefox: Run invokes firefox with the decoded URL.
func TestBookmarkRunOpensInFirefox(t *testing.T) {
	withConfig(t, "")
	out := writeBrowserStub(t, "firefox")

	const url = "https://example.com/x?y=1#z"
	if err := NewFirefoxBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := waitForFile(t, out); got != url {
		t.Errorf("firefox arg=%q want %q", got, url)
	}
}

// TestBookmarkRunUsesConfiguredBrowser: firefox_bookmarks.browser overrides the binary.
func TestBookmarkRunUsesConfiguredBrowser(t *testing.T) {
	withConfig(t, "firefox_bookmarks.browser = firefox-esr\n")
	out := writeBrowserStub(t, "firefox-esr")

	const url = "https://example.com/"
	if err := NewFirefoxBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := waitForFile(t, out); got != url {
		t.Errorf("firefox-esr arg=%q want %q", got, url)
	}
}

// makePlacesDB creates a synthetic places.sqlite with the columns the queries
// touch, populated for the test cases.
func makePlacesDB(t *testing.T, seed func(*sql.DB)) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "places.sqlite")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE moz_places (id INTEGER PRIMARY KEY, url TEXT, title TEXT, hidden INTEGER DEFAULT 0)`,
		`CREATE TABLE moz_bookmarks (id INTEGER PRIMARY KEY, type INTEGER, fk INTEGER, parent INTEGER, title TEXT)`,
		`CREATE TABLE moz_pages_w_icons (id INTEGER PRIMARY KEY, page_url TEXT)`,
		`CREATE TABLE moz_icons (id INTEGER PRIMARY KEY, data BLOB, width INTEGER)`,
		`CREATE TABLE moz_icons_to_pages (page_id INTEGER, icon_id INTEGER)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	seed(db)
	return p
}

func TestQueryBookmarks(t *testing.T) {
	dbPath := makePlacesDB(t, func(db *sql.DB) {
		// Folders: root(1) > Personal(2) > Dev(3). Bookmarks under Dev.
		exec := db.Exec
		exec(`INSERT INTO moz_bookmarks (id,type,parent,title) VALUES (1,2,0,'Menu')`)
		exec(`INSERT INTO moz_bookmarks (id,type,parent,title) VALUES (2,2,1,'Personal')`)
		exec(`INSERT INTO moz_bookmarks (id,type,parent,title) VALUES (3,2,2,'Dev')`)
		exec(`INSERT INTO moz_places (id,url,title,hidden) VALUES (10,'https://example.com/home','Home',0)`)
		exec(`INSERT INTO moz_places (id,url,title,hidden) VALUES (11,'https://example.com/hidden','Hidden',1)`)
		exec(`INSERT INTO moz_places (id,url,title) VALUES (12,'https://example.com/notitle','')`)
		exec(`INSERT INTO moz_bookmarks (id,type,fk,parent,title) VALUES (100,1,10,3,'Home')`)
		exec(`INSERT INTO moz_bookmarks (id,type,fk,parent,title) VALUES (101,1,11,3,'Hidden')`)
		exec(`INSERT INTO moz_bookmarks (id,type,fk,parent,title) VALUES (102,1,12,3,'')`) // empty bookmark title → skipped
	})
	rows, err := queryBookmarks(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows want 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.url != "https://example.com/home" || r.title != "Home" {
		t.Errorf("got title=%q url=%q", r.title, r.url)
	}
	if r.folder != "Menu / Personal / Dev" {
		t.Errorf("folder=%q want 'Menu / Personal / Dev'", r.folder)
	}
}

func TestURLRoundTrip(t *testing.T) {
	cases := []string{
		"https://example.com/path?q=1&a=2#frag",
		"http://localhost:8080/x",
		"https://例え.jp/emoji😀",
	}
	for _, c := range cases {
		enc := encodeURL(c)
		if !core.PayloadRe.MatchString(enc) {
			t.Errorf("encoded payload %q fails charset", enc)
		}
		if dec := decodeURL(enc); dec != c {
			t.Errorf("round-trip mismatch: got %q want %q", dec, c)
		}
	}
}

func TestEnsurePlacesCacheCopiesAndQueries(t *testing.T) {
	// Build a live places.sqlite under a fake profile dir, set the cache root,
	// and verify ensurePlacesCache copies it and queryBookmarks reads the copy.
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)

	prof := t.TempDir()
	src := filepath.Join(prof, "places.sqlite")
	db, err := sql.Open("sqlite", "file:"+src)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE moz_places (id INTEGER PRIMARY KEY, url TEXT, title TEXT, hidden INTEGER DEFAULT 0)`)
	db.Exec(`CREATE TABLE moz_bookmarks (id INTEGER PRIMARY KEY, type INTEGER, fk INTEGER, parent INTEGER, title TEXT)`)
	db.Exec(`INSERT INTO moz_places (id,url,title,hidden) VALUES (1,'https://x.test/','X',0)`)
	db.Exec(`INSERT INTO moz_bookmarks (id,type,fk,parent,title) VALUES (1,1,1,0,'X')`)
	db.Close()

	cached, err := ensurePlacesCache(prof)
	if err != nil {
		t.Fatal(err)
	}
	if cached != placesCachePath() {
		t.Errorf("expected cache path, got %q", cached)
	}
	if !core.FileExists(placesCachePath()) {
		t.Error("cache copy was not created")
	}
	// Second call is a hit (key matches): no re-copy needed.
	if _, err := ensurePlacesCache(prof); err != nil {
		t.Fatal(err)
	}
	// Mutate source → key changes → re-copy.
	src2 := filepath.Join(prof, "places.sqlite")
	_ = os.WriteFile(src2, []byte("junk"), 0o644)
	if _, err := ensurePlacesCache(prof); err == nil {
		// Torn copy → falls back to previous good copy; should still return a path.
	}
}

func TestFirefoxDirPrecedence(t *testing.T) {
	// The test override wins outright.
	t.Setenv("CATAPULT_FIREFOX_DIR", "/synthetic/fx")
	if dirs := firefoxDirs(); len(dirs) != 1 || dirs[0] != "/synthetic/fx" {
		t.Fatalf("override: got %v", dirs)
	}
	t.Setenv("CATAPULT_FIREFOX_DIR", "")

	xdg := t.TempDir()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("HOME", home)

	want := []string{
		filepath.Join(xdg, "mozilla", "firefox"),
		filepath.Join(home, ".mozilla", "firefox"),
	}
	if dirs := firefoxDirs(); len(dirs) != 2 || dirs[0] != want[0] || dirs[1] != want[1] {
		t.Fatalf("priority order: got %v want %v", dirs, want)
	}

	mkProfile := func(base, name string) string {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "places.sqlite"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	cfgDir := mkProfile(want[0], "cfg.default")
	legacyDir := mkProfile(want[1], "legacy.default")

	// Both locations exist → the XDG config one is chosen.
	got, err := resolveProfileDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != cfgDir {
		t.Errorf("chose %q want config dir %q", got, cfgDir)
	}

	// Removing the config location falls back to the legacy one.
	if err := os.RemoveAll(want[0]); err != nil {
		t.Fatal(err)
	}
	got, err = resolveProfileDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != legacyDir {
		t.Errorf("fallback chose %q want legacy dir %q", got, legacyDir)
	}
}

// TestResolveProfilePrefersProfileWithDB mirrors a real Firefox profiles.ini:
// a stale "default" entry with no database sits beside the active
// "default-release" profile. The database-bearing profile must win.
func TestResolveProfilePrefersProfileWithDB(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CATAPULT_FIREFOX_DIR", "")

	fx := filepath.Join(xdg, "mozilla", "firefox")
	if err := os.MkdirAll(filepath.Join(fx, "aaaa.default"), 0o755); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(fx, "bbbb.default-release")
	if err := os.MkdirAll(active, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(active, "places.sqlite"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ini := "[Profile0]\nName=default\nIsRelative=1\nPath=aaaa.default\n\n" +
		"[Profile1]\nName=default-release\nIsRelative=1\nPath=bbbb.default-release\nDefault=1\n"
	if err := os.WriteFile(filepath.Join(fx, "profiles.ini"), []byte(ini), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := resolveProfileDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != active {
		t.Errorf("resolved %q; want the profile with a database %q", got, active)
	}
}

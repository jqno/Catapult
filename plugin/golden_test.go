package plugin

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"catapult/core"

	_ "modernc.org/sqlite"
)

// Golden output tests per source (§12): assert the exact
// `source \t display \t payload` row format produced by each source's Stream.

// ---- apps golden ----

func TestAppsGoldenRows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_DATA_DIRS", "/nonexistent")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "catapult"))
	origExtra := extraDataDirs
	extraDataDirs = func() []string { return nil }
	defer func() { extraDataDirs = origExtra }()
	defer withTermWidth(t, 80)()

	// Two apps with known names so padding and sorting are deterministic.
	writeDesktop(t, home, "alpha.desktop",
		"[Desktop Entry]\nType=Application\nName=Alpha\nComment=First app\nExec=alpha\n")
	writeDesktop(t, home, "beta.desktop",
		"[Desktop Entry]\nType=Application\nName=Beta\nGenericName=Second\nExec=beta --foo\n")

	rows := streamRowsSilent(t, NewApps())
	if len(rows) != 2 {
		t.Fatalf("got %d rows want 2", len(rows))
	}
	// Sorted alphabetically: Alpha, Beta. Shared midpoint column at 80 cols,
	// less fzf chrome, with a single-width glyph in the two-cell icon slot:
	// 80/2 - 4 - 2 - 1 = 33.
	if rows[0].Source != "apps" || rows[0].Payload != "alpha.desktop" {
		t.Errorf("row0: source=%q payload=%q", rows[0].Source, rows[0].Payload)
	}
	if rows[1].Source != "apps" || rows[1].Payload != "beta.desktop" {
		t.Errorf("row1: source=%q payload=%q", rows[1].Source, rows[1].Payload)
	}
	wantAlpha := core.IconGlyph(appGlyph, 1) + " " + core.Pad("Alpha", core.NameColumn(2)) + core.Dim("· First app")
	wantBeta := core.IconGlyph(appGlyph, 1) + " " + core.Pad("Beta", core.NameColumn(2)) + core.Dim("· Second")
	if rows[0].Display != wantAlpha {
		t.Errorf("alpha display:\ngot  %q\nwant %q", rows[0].Display, wantAlpha)
	}
	if rows[1].Display != wantBeta {
		t.Errorf("beta display:\ngot  %q\nwant %q", rows[1].Display, wantBeta)
	}
}

// ---- emoji golden ----

func TestEmojiGoldenRows(t *testing.T) {
	testPath := writeFixture(t, "emoji-test.txt", emojiTestFixture)
	cldrPath := writeFixture(t, "en.xml", cldrFixture)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "catapult"))

	// parseEmojiData returns file order; Stream sorts by lowercase name.
	rows, err := parseEmojiData(testPath, cldrPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows want 3", len(rows))
	}
	// Sorted by name: "family...", "grinning face", "grinning face with big eyes".
	byName := make([]emojiRow, len(rows))
	copy(byName, rows)
	for i := 0; i < len(byName); i++ {
		for j := i + 1; j < len(byName); j++ {
			if strings.ToLower(byName[j].name) < strings.ToLower(byName[i].name) {
				byName[i], byName[j] = byName[j], byName[i]
			}
		}
	}
	for _, r := range byName {
		if !core.PayloadRe.MatchString(r.payload) {
			t.Errorf("payload %q fails charset", r.payload)
		}
	}
	if byName[0].name != "family: man, woman, boy" {
		t.Errorf("row0 name=%q", byName[0].name)
	}
	if byName[0].payload != "1F468-200D-1F469-200D-1F466" {
		t.Errorf("row0 payload=%q", byName[0].payload)
	}
}

// ---- firefox bookmarks golden ----

func TestFirefoxBookmarksGoldenRows(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "catapult"))
	defer withTermWidth(t, 80)()
	// Synthetic profile under a fake firefox dir.
	firefoxDir := t.TempDir()
	profDir := filepath.Join(firefoxDir, "test.default")
	os.MkdirAll(profDir, 0o755)
	t.Setenv("CATAPULT_FIREFOX_DIR", firefoxDir)

	src := filepath.Join(profDir, "places.sqlite")
	db, err := sql.Open("sqlite", "file:"+src)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE moz_places (id INTEGER PRIMARY KEY, url TEXT, title TEXT, hidden INTEGER DEFAULT 0)`,
		`CREATE TABLE moz_bookmarks (id INTEGER PRIMARY KEY, type INTEGER, fk INTEGER, parent INTEGER, title TEXT)`,
		`CREATE TABLE moz_pages_w_icons (id INTEGER PRIMARY KEY, page_url TEXT)`,
		`CREATE TABLE moz_icons (id INTEGER PRIMARY KEY, data BLOB, width INTEGER)`,
		`CREATE TABLE moz_icons_to_pages (page_id INTEGER, icon_id INTEGER)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`INSERT INTO moz_bookmarks (id,type,parent,title) VALUES (1,2,0,'Menu')`)
	db.Exec(`INSERT INTO moz_bookmarks (id,type,parent,title) VALUES (2,2,1,'Tools')`)
	db.Exec(`INSERT INTO moz_places (id,url,title,hidden) VALUES (10,'https://example.com/a','Site A',0)`)
	db.Exec(`INSERT INTO moz_places (id,url,title,hidden) VALUES (11,'https://example.com/b','Site B',0)`)
	db.Exec(`INSERT INTO moz_bookmarks (id,type,fk,parent,title) VALUES (100,1,10,2,'Site A')`)
	db.Exec(`INSERT INTO moz_bookmarks (id,type,fk,parent,title) VALUES (101,1,11,2,'Site B')`)
	db.Close()

	rows := streamRowsSilent(t, NewFirefoxBookmarks())
	if len(rows) != 2 {
		t.Fatalf("got %d rows want 2: %+v", len(rows), rows)
	}
	// Sorted by title: "Site A", "Site B". Shared midpoint column at 80 cols,
	// less fzf chrome, with the glyph in the two-cell icon slot:
	// 80/2 - 4 - 2 - 1 = 33.
	if rows[0].Source != "firefox_bookmarks" {
		t.Errorf("row0 source=%q", rows[0].Source)
	}
	wantA := core.IconGlyph(bookmarkGlyph, 1) + " " + core.Pad("Site A", core.NameColumn(2)) + core.Dim("· Menu / Tools")
	if rows[0].Display != wantA {
		t.Errorf("Site A display:\ngot  %q\nwant %q", rows[0].Display, wantA)
	}
	// Payload is the percent-encoded URL; charset-safe, round-trips to the URL.
	if dec := decodeURL(rows[0].Payload); dec != "https://example.com/a" {
		t.Errorf("row0 payload decodes to %q", dec)
	}
	if !core.PayloadRe.MatchString(rows[0].Payload) {
		t.Errorf("row0 payload %q fails charset", rows[0].Payload)
	}
}

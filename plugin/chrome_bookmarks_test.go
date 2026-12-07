package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"catapult/core"
)

// stubArgs drops an executable named for each name; each writes its argv (one
// argument per line) to a shared file and the stub dir becomes PATH. Returns
// the recording path.
func stubArgs(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + out + "\n"
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return out
}

// writeChromeProfile lays down a profile dir with a Bookmarks file under base.
func writeChromeProfile(t *testing.T, base, profile, bookmarks string) string {
	t.Helper()
	dir := filepath.Join(base, profile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if bookmarks != "" {
		if err := os.WriteFile(filepath.Join(dir, "Bookmarks"), []byte(bookmarks), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const chromeFixture = `{
  "roots": {
    "bookmark_bar": {
      "type": "folder", "name": "Bookmarks bar",
      "children": [
        {"type": "url", "name": "Site A", "url": "https://example.com/a"},
        {"type": "folder", "name": "Dev", "children": [
          {"type": "url", "name": "Go", "url": "https://go.dev/"}
        ]}
      ]
    },
    "other": {
      "type": "folder", "name": "Other bookmarks",
      "children": [
        {"type": "url", "name": "Site B", "url": "https://example.com/b"}
      ]
    }
  }
}`

// TestChromeBookmarksGoldenRows pins the row format: the root folder is not
// shown, nested folders form the dimmed path, and the payload round-trips.
func TestChromeBookmarksGoldenRows(t *testing.T) {
	withConfig(t, "")
	defer withTermWidth(t, 80)()

	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	writeChromeProfile(t, base, "Default", chromeFixture)

	rows := streamRowsSilent(t, NewChromeBookmarks())
	if len(rows) != 3 {
		t.Fatalf("got %d rows want 3: %+v", len(rows), rows)
	}
	// Sorted by title: Go, Site A, Site B.
	if rows[0].Source != "chrome_bookmarks" {
		t.Errorf("row0 source=%q", rows[0].Source)
	}
	w := core.NameColumn(2)
	wantGo := core.IconGlyph(chromeBookmarkGlyph, 1) + " " + core.Pad("Go", w) + core.Dim("· Dev")
	if rows[0].Display != wantGo {
		t.Errorf("Go display:\ngot  %q\nwant %q", rows[0].Display, wantGo)
	}
	// A direct child of a root has no folder tail, so its full name is kept.
	wantA := core.IconGlyph(chromeBookmarkGlyph, 1) + " " + "Site A"
	if rows[1].Display != wantA {
		t.Errorf("Site A display:\ngot  %q\nwant %q", rows[1].Display, wantA)
	}
	if dec := decodeURL(rows[0].Payload); dec != "https://go.dev/" {
		t.Errorf("row0 payload decodes to %q", dec)
	}
	if !core.PayloadRe.MatchString(rows[0].Payload) {
		t.Errorf("row0 payload %q fails charset", rows[0].Payload)
	}
}

// TestChromeProfileResolutionHonoursLastUsed: Local State's profile.last_used
// decides which profile wins over numeric order.
func TestChromeProfileResolutionHonoursLastUsed(t *testing.T) {
	withConfig(t, "")
	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	writeChromeProfile(t, base, "Default", "") // stale, no Bookmarks
	_ = writeChromeProfile(t, base, "Profile 1", "{}")
	p2 := writeChromeProfile(t, base, "Profile 2", "{}")
	if err := os.WriteFile(filepath.Join(base, "Local State"), []byte(`{"profile":{"last_used":"Profile 2"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := resolveChromeProfileIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if got != p2 {
		t.Errorf("last_used: got %q want %q", got, p2)
	}
}

// TestChromeProfileResolutionDefaultsToDefault: with no hint, Default wins, then
// Profile N. A Default without a Bookmarks file must be skipped.
func TestChromeProfileResolutionDefaultsToDefault(t *testing.T) {
	withConfig(t, "")
	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	writeChromeProfile(t, base, "Default", "")
	def := writeChromeProfile(t, base, "Default", "{}") // now has Bookmarks
	_ = writeChromeProfile(t, base, "Profile 1", "{}")

	got, err := resolveChromeProfileIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if got != def {
		t.Errorf("got %q want Default %q", got, def)
	}
}

// TestChromeProfileConfiguredName: chrome_bookmarks.profile overrides the scan.
func TestChromeProfileConfiguredName(t *testing.T) {
	withConfig(t, "chrome_bookmarks.profile = Profile 3\n")
	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	_ = writeChromeProfile(t, base, "Default", "{}")
	p3 := writeChromeProfile(t, base, "Profile 3", "{}")

	got, err := resolveChromeProfileIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if got != p3 {
		t.Errorf("got %q want configured %q", got, p3)
	}
}

// TestChromeBookmarksBakFallback: a missing live Bookmarks file falls back to
// Bookmarks.bak.
func TestChromeBookmarksBakFallback(t *testing.T) {
	withConfig(t, "")
	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	prof := filepath.Join(base, "Default")
	if err := os.MkdirAll(prof, 0o755); err != nil {
		t.Fatal(err)
	}
	bak := `{"roots":{"bookmark_bar":{"type":"folder","children":[{"type":"url","name":"A","url":"https://a.test/"}]}}}`
	if err := os.WriteFile(filepath.Join(prof, "Bookmarks.bak"), []byte(bak), 0o644); err != nil {
		t.Fatal(err)
	}

	rows := streamRowsSilent(t, NewChromeBookmarks())
	if len(rows) != 1 {
		t.Fatalf("got %d rows want 1: %+v", len(rows), rows)
	}
	if dec := decodeURL(rows[0].Payload); dec != "https://a.test/" {
		t.Errorf("payload decodes to %q", dec)
	}
}

// TestChromeRunNative: a native install launches its binary with the URL.
func TestChromeRunNative(t *testing.T) {
	withConfig(t, "")
	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	writeChromeProfile(t, base, "Default", "{}")
	out := writeBrowserStub(t, "chromium") // records $1

	const url = "https://example.com/x?y=1#z"
	if err := NewChromeBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := waitForFile(t, out); got != url {
		t.Errorf("chromium arg=%q want %q", got, url)
	}
}

// TestChromeRunChromiumBrowserBinary: Fedora packages Chromium as
// "chromium-browser", so that name must be tried as well.
func TestChromeRunChromiumBrowserBinary(t *testing.T) {
	withConfig(t, "")
	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	writeChromeProfile(t, base, "Default", "{}")
	out := writeBrowserStub(t, "chromium-browser") // records $1

	const url = "https://example.com/fedora"
	if err := NewChromeBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := waitForFile(t, out); got != url {
		t.Errorf("chromium-browser arg=%q want %q", got, url)
	}
}

// TestChromeRunBinaryOverride: chrome_bookmarks.binary wins over everything.
func TestChromeRunBinaryOverride(t *testing.T) {
	withConfig(t, "chrome_bookmarks.binary = my-chrome\n")
	base := t.TempDir()
	t.Setenv("CATAPULT_CHROME_DIR", base)
	writeChromeProfile(t, base, "Default", "{}")
	out := writeBrowserStub(t, "my-chrome")

	const url = "https://example.com/"
	if err := NewChromeBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := waitForFile(t, out); got != url {
		t.Errorf("my-chrome arg=%q want %q", got, url)
	}
}

// TestChromeRunFlatpak: when the profile lives under a Flatpak sandbox and no
// native binary is on PATH, the URL opens via `flatpak run <app-id> <url>`.
func TestChromeRunFlatpak(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prof := filepath.Join(home, ".var", "app", "org.chromium.Chromium", "config", "chromium", "Default")
	if err := os.MkdirAll(prof, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prof, "Bookmarks"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	withConfig(t, "")             // native XDG base is empty; browser defaults to chromium
	out := stubArgs(t, "flatpak") // only flatpak on PATH

	const url = "https://example.com/flat"
	if err := NewChromeBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := "run\norg.chromium.Chromium\n" + url
	if got := strings.TrimSpace(waitForFile(t, out)); got != want {
		t.Errorf("flatpak args=%q want %q", got, want)
	}
}

// TestChromeRunPrefersNativeBase: when both a native and a Flatpak profile
// exist, the native base (listed first) is read and its binary is launched.
func TestChromeRunPrefersNativeBase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fprof := filepath.Join(home, ".var", "app", "com.brave.Browser", "config", "BraveSoftware", "Brave-Browser", "Default")
	if err := os.MkdirAll(fprof, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fprof, "Bookmarks"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	withConfig(t, "chrome_bookmarks.browser = brave\n")
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg) // native base for brave
	writeChromeProfile(t, xdg, filepath.Join("BraveSoftware", "Brave-Browser", "Default"), "{}")
	out := stubArgs(t, "brave-browser", "flatpak")

	const url = "https://example.com/native"
	if err := NewChromeBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// Native launch passes just the URL (one line); flatpak would pass three.
	if got := strings.TrimSpace(waitForFile(t, out)); got != url {
		t.Errorf("args=%q want native URL %q", got, url)
	}
}

// TestChromeRunFlatpakWhenNoProfile: with no resolvable profile but a bare
// Flatpak browser, Run falls back to `flatpak run`.
func TestChromeRunFlatpakWhenNoProfile(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no ~/.var/app sandbox either
	withConfig(t, "")             // native XDG base is empty; browser defaults to chromium
	out := stubArgs(t, "flatpak")

	const url = "https://example.com/x"
	if err := NewChromeBookmarks().Run(context.Background(), encodeURL(url)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := "run\norg.chromium.Chromium\n" + url
	if got := strings.TrimSpace(waitForFile(t, out)); got != want {
		t.Errorf("flatpak args=%q want %q", got, want)
	}
}

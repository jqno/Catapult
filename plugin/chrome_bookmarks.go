package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"catapult/core"
)

// ChromeBookmarks reads bookmarks from a Chromium-family browser (Chromium,
// Brave, or Chrome). All of them store bookmarks as a JSON file named
// "Bookmarks" inside each profile directory, so one source reads any of them;
// only the profile base directory and the launch command differ, selected by
// chrome_bookmarks.browser. A native or Flatpak install is found automatically.
//
// Unlike Firefox's places.sqlite, the file is read live: it is a small JSON
// document that Chromium rewrites atomically (temp file + rename), so there is
// no lock to work around and no copy-cache to keep.
type ChromeBookmarks struct{}

func NewChromeBookmarks() *ChromeBookmarks { return &ChromeBookmarks{} }

func (b *ChromeBookmarks) ID() string { return "chrome_bookmarks" }

// chromeBookmarkGlyph is the nf-fa-chrome brand icon (Nerd Fonts, single-width),
// tinted the Chromium/Chrome blue.
var chromeBookmarkGlyph = core.Color("\uf268", 0x42, 0x85, 0xF4)

// chromeVariant describes one Chromium-family browser: where it keeps profiles
// natively, the executables to launch, and its Flatpak application ID. The
// executable name varies by packaging (Fedora ships Chromium as
// "chromium-browser"), so bins lists every common name in preference order.
type chromeVariant struct {
	subdir  string   // native profile base, relative to $XDG_CONFIG_HOME
	bins    []string // native executable names, resolved on PATH in order
	flatpak string   // Flatpak application ID
}

var chromeVariants = map[string]chromeVariant{
	"chromium": {subdir: "chromium", bins: []string{"chromium", "chromium-browser"}, flatpak: "org.chromium.Chromium"},
	"brave":    {subdir: "BraveSoftware/Brave-Browser", bins: []string{"brave-browser", "brave"}, flatpak: "com.brave.Browser"},
	"chrome":   {subdir: "google-chrome", bins: []string{"google-chrome", "google-chrome-stable"}, flatpak: "com.google.Chrome"},
}

// chromeVariantFor returns the browser named by chrome_bookmarks.browser,
// falling back to chromium for an unknown value.
func chromeVariantFor(sl *core.Logger) chromeVariant {
	name := core.Cfg.String("chrome_bookmarks.browser", "chromium")
	if v, ok := chromeVariants[name]; ok {
		return v
	}
	sl.Warnf("unknown chrome_bookmarks.browser %q; using chromium", name)
	return chromeVariants["chromium"]
}

func (b *ChromeBookmarks) Stream(ctx context.Context, emit func(core.Item) error) error {
	sl := core.SourceLog(b.ID())
	rows, err := loadChromeBookmarks(sl)
	if err != nil {
		sl.Errorf("load: %v", err)
		return nil // never abort the launch
	}
	// Order deterministically: title, then URL as a tie-break for equal titles.
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].title != rows[j].title {
			return rows[i].title < rows[j].title
		}
		return rows[i].url < rows[j].url
	})

	w := core.NameColumn(2)
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !validBookmarkURL(r.url) {
			continue // only http(s) URLs; keeps payloads charset-safe after encoding
		}
		disp := core.FormatDisplay(core.IconGlyph(chromeBookmarkGlyph, 1), r.title, r.folder, w)
		if err := emit(core.Item{Source: b.ID(), Display: disp, Payload: encodeURL(r.url)}); err != nil {
			return err
		}
	}
	return nil
}

func (b *ChromeBookmarks) Run(ctx context.Context, payload string) error {
	sl := core.SourceLog(b.ID())
	url := decodeURL(payload)

	// An explicit executable override always wins.
	if bin := core.Cfg.String("chrome_bookmarks.binary", ""); bin != "" {
		return core.OpenURL(sl, bin, url)
	}

	v := chromeVariantFor(sl)

	// Launch the install that holds the profile we read: a Flatpak profile means
	// the Flatpak app. Otherwise try the native executables in turn (the exact
	// name varies by packaging), falling back to Flatpak when none is on PATH.
	if _, base, err := resolveChromeProfile(sl); err == nil && base.flatpak {
		return core.OpenProgram(sl, "flatpak", "run", v.flatpak, url)
	}
	for _, bin := range v.bins {
		if _, err := exec.LookPath(bin); err == nil {
			return core.OpenURL(sl, bin, url)
		}
	}
	return core.OpenProgram(sl, "flatpak", "run", v.flatpak, url)
}

// ---------- profile resolution ----------

// chromeBase is a candidate profile base directory plus how it was found.
type chromeBase struct {
	dir     string
	flatpak bool // lives under a Flatpak app's sandbox
}

// chromeBases returns the candidate profile base directories for v, most
// preferred first: the CATAPULT_CHROME_DIR test override, the native install
// ($XDG_CONFIG_HOME/<subdir>), then the Flatpak install
// (~/.var/app/<id>/config/<subdir>).
func chromeBases(v chromeVariant) []chromeBase {
	if d := os.Getenv("CATAPULT_CHROME_DIR"); d != "" {
		return []chromeBase{{dir: d}}
	}
	var bases []chromeBase
	if base, err := os.UserConfigDir(); err == nil {
		bases = append(bases, chromeBase{dir: filepath.Join(base, v.subdir)})
	}
	if home, err := os.UserHomeDir(); err == nil {
		bases = append(bases, chromeBase{
			dir:     filepath.Join(home, ".var", "app", v.flatpak, "config", v.subdir),
			flatpak: true,
		})
	}
	return bases
}

// resolveChromeProfile finds the profile directory that holds a Bookmarks file,
// trying each candidate base in order. It returns the directory and the base it
// came from (so Run can launch the matching install).
func resolveChromeProfile(sl *core.Logger) (string, chromeBase, error) {
	var firstErr error
	for _, base := range chromeBases(chromeVariantFor(sl)) {
		dir, err := resolveChromeProfileIn(base.dir)
		if err == nil {
			return dir, base, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("no chrome profile found")
	}
	return "", chromeBase{}, firstErr
}

// resolveChromeProfileIn picks a profile directory under base. Candidates, in
// order, are the configured profile name, the profile in Local State's
// "last_used", "Default", then the remaining profile dirs; the first that
// actually holds a Bookmarks file wins.
func resolveChromeProfileIn(base string) (string, error) {
	want := core.Cfg.String("chrome_bookmarks.profile", "auto")

	var candidates []string
	if want != "" && !strings.EqualFold(want, "auto") {
		candidates = append(candidates, filepath.Join(base, want))
	}
	if last := chromeLastUsed(base); last != "" {
		candidates = append(candidates, filepath.Join(base, last))
	}

	entries, _ := os.ReadDir(base)
	var profiles []string
	for _, e := range entries {
		if e.IsDir() {
			profiles = append(profiles, e.Name())
		}
	}
	sort.Slice(profiles, func(i, j int) bool {
		ri, ni := chromeProfileRank(profiles[i])
		rj, nj := chromeProfileRank(profiles[j])
		if ri != rj {
			return ri < rj
		}
		return ni < nj
	})
	for _, p := range profiles {
		candidates = append(candidates, filepath.Join(base, p))
	}

	seen := map[string]bool{}
	for _, dir := range candidates {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if chromeHasBookmarks(dir) {
			return dir, nil
		}
	}
	return "", fmt.Errorf("no chrome profile with Bookmarks under %s", base)
}

// chromeProfileRank orders profile dirs: "Default" first, then "Profile N" in
// numeric order, then anything else by name.
func chromeProfileRank(name string) (int, string) {
	if name == "Default" {
		return 0, ""
	}
	if rest, ok := strings.CutPrefix(name, "Profile "); ok {
		if n, err := strconv.Atoi(rest); err == nil {
			return 1 + n, ""
		}
	}
	return 1 << 30, name
}

// chromeHasBookmarks reports whether dir looks like a real Chromium profile.
func chromeHasBookmarks(dir string) bool {
	return core.FileExists(filepath.Join(dir, "Bookmarks")) ||
		core.FileExists(filepath.Join(dir, "Bookmarks.bak"))
}

// chromeLastUsed reads the "profile.last_used" hint from a base's Local State.
func chromeLastUsed(base string) string {
	data, err := os.ReadFile(filepath.Join(base, "Local State"))
	if err != nil {
		return ""
	}
	var ls struct {
		Profile struct {
			LastUsed string `json:"last_used"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(data, &ls); err != nil {
		return ""
	}
	return ls.Profile.LastUsed
}

// ---------- reading ----------

// chromeNode is one node in the Bookmarks tree: a folder (with children) or a
// url. Other fields (id, date_added, guid, …) are ignored.
type chromeNode struct {
	Type     string       `json:"type"`
	Name     string       `json:"name"`
	URL      string       `json:"url"`
	Children []chromeNode `json:"children"`
}

type chromeBookmarksFile struct {
	Roots map[string]chromeNode `json:"roots"`
}

func loadChromeBookmarks(sl *core.Logger) ([]bookmarkRow, error) {
	profileDir, _, err := resolveChromeProfile(sl)
	if err != nil {
		return nil, err
	}
	return readChromeBookmarks(profileDir)
}

// readChromeBookmarks parses the Bookmarks file in profileDir (falling back to
// the on-disk Bookmarks.bak) and flattens the tree into rows.
func readChromeBookmarks(profileDir string) ([]bookmarkRow, error) {
	data, err := os.ReadFile(filepath.Join(profileDir, "Bookmarks"))
	if err != nil {
		// Chromium keeps a backup beside the live file; use it if the live one
		// is absent or mid-write.
		if data, err = os.ReadFile(filepath.Join(profileDir, "Bookmarks.bak")); err != nil {
			return nil, err
		}
	}
	var f chromeBookmarksFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse Bookmarks: %w", err)
	}

	// Walk every root (bookmark_bar, other, synced, …) in a stable order. The
	// root itself is a folder whose name ("Bookmarks bar", …) is not shown; only
	// folders nested below it contribute to the folder path.
	roots := make([]string, 0, len(f.Roots))
	for k := range f.Roots {
		roots = append(roots, k)
	}
	sort.Strings(roots)

	var rows []bookmarkRow
	for _, k := range roots {
		collectChromeBookmarks(f.Roots[k], nil, &rows)
	}
	return rows, nil
}

// collectChromeBookmarks appends the url descendants of node, threading the
// nested folder path (root-excluded) through path.
func collectChromeBookmarks(node chromeNode, path []string, out *[]bookmarkRow) {
	for _, c := range node.Children {
		switch c.Type {
		case "folder":
			collectChromeBookmarks(c, append(path, c.Name), out)
		case "url":
			*out = append(*out, bookmarkRow{
				title:  c.Name,
				url:    c.URL,
				folder: strings.Join(path, " / "),
			})
		}
	}
}

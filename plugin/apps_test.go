package plugin

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseExec(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		icon   string
		want   []string
		ok     bool
	}{
		{"plain", `firefox %u`, "firefox-icon", []string{"firefox"}, true},
		{"remove F", `eog %F`, "", []string{"eog"}, true},
		{"remove U", `x %U`, "", []string{"x"}, true},
		{"percent", `echo %%`, "", []string{"echo", "%"}, true},
		{"i expands with icon", `x %i`, "ff", []string{"x", "--icon", "ff"}, true},
		{"i expands without icon", `x %i`, "", []string{"x"}, true},
		{"c expands to name", `x %c`, "", []string{"x", "Firefox"}, true},
		{"k expands to path", `x %k`, "", []string{"x", "/p/foo.desktop"}, true},
		{"deprecated removed", `x %d %D %n %N %v %m`, "", []string{"x"}, true},
		{"unknown field code invalid", `x %z`, "", nil, false},
		{"trailing percent invalid", `x %`, "", nil, false},
		{"quoted with escapes", `"a b" "c\"d"`, "", []string{"a b", `c"d`}, true},
		{"backslash dollar in quotes", `x "\\$"`, "", []string{"x", "$"}, true},
		{"four backslashes in quotes", `x "\\\\"`, "", []string{"x", `\`}, true},
		{"two file codes invalid", `x %f %u`, "", nil, false},
		{"field code in quoted arg invalid", `x "%f"`, "", nil, false},
		{"embedded f in token", `x file:%f`, "", []string{"x", "file:"}, true},
		{"i embedded invalid", `x foo%i`, "", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseExec(c.raw, "Firefox", c.icon, "/p/foo.desktop")
			if ok != c.ok {
				t.Fatalf("ok=%v want %v (got %v)", ok, c.ok, got)
			}
			if c.ok && !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v want %v", got, c.want)
			}
		})
	}
}

func TestUnescapeString(t *testing.T) {
	cases := map[string]string{
		`a\sb`:      "a b",
		`a\\b`:       `a\b`,
		`a\nb`:      "a\nb",
		`a\tb`:      "a\tb",
		`a\rb`:      "a\rb",
		`plain`:     "plain",
		`\unknown`: `\unknown`,
	}
	for in, want := range cases {
		if got := unescapeString(in); got != want {
			t.Errorf("unescape(%q)=%q want %q", in, got, want)
		}
	}
}

// writeDesktop writes a .desktop file under an applications/ dir rooted at home
// and returns the home dir (to set as XDG_DATA_HOME).
func writeDesktop(t *testing.T, home, rel, body string) {
	t.Helper()
	p := filepath.Join(home, ".local", "share", "applications", rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanAppsFiltering(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_DATA_DIRS", "")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")

	writeDesktop(t, home, "plain.desktop", "[Desktop Entry]\nType=Application\nName=Plain\nExec=plain\n")
	writeDesktop(t, home, "hidden.desktop", "[Desktop Entry]\nType=Application\nName=Hidden\nHidden=true\nExec=hidden\n")
	writeDesktop(t, home, "nodisplay.desktop", "[Desktop Entry]\nType=Application\nName=ND\nNoDisplay=true\nExec=nd\n")
	writeDesktop(t, home, "onlyshow-miss.desktop", "[Desktop Entry]\nType=Application\nName=OnlyMiss\nOnlyShowIn=KDE;\nExec=om\n")
	writeDesktop(t, home, "onlyshow-hit.desktop", "[Desktop Entry]\nType=Application\nName=OnlyHit\nOnlyShowIn=GNOME;\nExec=oh\n")
	writeDesktop(t, home, "notshow.desktop", "[Desktop Entry]\nType=Application\nName=NotShow\nNotShowIn=GNOME;\nExec=ns\n")
	writeDesktop(t, home, "type-link.desktop", "[Desktop Entry]\nType=Link\nName=Link\n")
	writeDesktop(t, home, "tryexec-missing.desktop", "[Desktop Entry]\nType=Application\nName=TE\nTryExec=does-not-exist-xyz\nExec=te\n")
	writeDesktop(t, home, "terminal.desktop", "[Desktop Entry]\nType=Application\nName=Term\nTerminal=true\nExec=term\n")
	writeDesktop(t, home, "path.desktop", "[Desktop Entry]\nType=Application\nName=Path\nPath=/tmp\nExec=path %f\n")
	writeDesktop(t, home, "localized.desktop",
		"[Desktop Entry]\nType=Application\nName=English\nName[nl]=Nederlands\nComment=Eng\nComment[nl]=Ned\nExec=loc\n")

	entries := scanApps()
	got := map[string]bool{}
	for _, e := range entries {
		got[e.id] = true
	}
	for _, want := range []string{"plain.desktop", "onlyshow-hit.desktop", "terminal.desktop", "path.desktop", "localized.desktop"} {
		if !got[want] {
			t.Errorf("missing %s", want)
		}
	}
	for _, notWant := range []string{"hidden.desktop", "nodisplay.desktop", "onlyshow-miss.desktop", "notshow.desktop", "type-link.desktop", "tryexec-missing.desktop"} {
		if got[notWant] {
			t.Errorf("should have skipped %s", notWant)
		}
	}
	// Localized keys ignored: Name stays "English", Comment "Eng".
	for _, e := range entries {
		if e.id == "localized.desktop" {
			if e.name != "English" || e.comment != "Eng" {
				t.Errorf("localized entry got name=%q comment=%q", e.name, e.comment)
			}
		}
	}
}

func TestScanAppsDuplicateIDPrecedence(t *testing.T) {
	// Two data dirs each with applications/foo.desktop: the first in order wins.
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir1, "share"))
	t.Setenv("XDG_DATA_DIRS", dir2)
	t.Setenv("XDG_CURRENT_DESKTOP", "")

	mk := func(root, body string) {
		p := filepath.Join(root, "applications", "foo.desktop")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	mk(filepath.Join(dir1, "share"), "[Desktop Entry]\nType=Application\nName=First\nExec=first\n")
	mk(dir2, "[Desktop Entry]\nType=Application\nName=Second\nExec=second\n")

	entries := scanApps()
	var names []string
	for _, e := range entries {
		if e.id == "foo.desktop" {
			names = append(names, e.name)
		}
	}
	if len(names) != 1 || names[0] != "First" {
		t.Errorf("precedence: got %v want [First]", names)
	}
}

func TestDesktopIDNested(t *testing.T) {
	got := desktopID("/usr/share/applications/foo/bar.desktop", "/usr/share/applications")
	if got != "foo-bar.desktop" {
		t.Errorf("got %q want foo-bar.desktop", got)
	}
}

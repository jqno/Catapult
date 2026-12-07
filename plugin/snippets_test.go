package plugin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"catapult/core"
)

// withSnippets installs a config file with the given snippets.<label> values
// and reloads core.Cfg, restoring the previous config afterwards. Keys are
// written in the supplied order, but the source sorts, so order does not matter.
func withSnippets(t *testing.T, entries [][2]string) {
	t.Helper()
	cfgHome := t.TempDir()
	dir := filepath.Join(cfgHome, "catapult")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var body string
	for _, e := range entries {
		body += "snippets." + e[0] + " = " + e[1] + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	orig := core.Cfg
	core.Cfg = core.LoadConfig()
	t.Cleanup(func() { core.Cfg = orig })
}

func TestSnippetsGoldenRows(t *testing.T) {
	defer withTermWidth(t, 80)()
	withSnippets(t, [][2]string{
		{"email", "user@example.com"},
		{"address", "123 Main St"},
	})

	rows := streamRowsSilent(t, NewSnippets())
	if len(rows) != 2 {
		t.Fatalf("got %d rows want 2: %+v", len(rows), rows)
	}
	// Sorted by label: "address", "email". Shared midpoint column at 80 cols,
	// less fzf chrome, with the glyph in the two-cell icon slot:
	// 80/2 - 4 - 2 - 1 = 33.
	wantAddr := core.IconGlyph(snippetGlyph, 1) + " " + core.Pad("address", core.NameColumn(2)) + core.Dim("· 123 Main St")
	wantEmail := core.IconGlyph(snippetGlyph, 1) + " " + core.Pad("email", core.NameColumn(2)) + core.Dim("· user@example.com")
	if rows[0].Source != "snippets" || rows[0].Display != wantAddr {
		t.Errorf("row0:\ngot  %q\nwant %q", rows[0].Display, wantAddr)
	}
	if rows[1].Source != "snippets" || rows[1].Display != wantEmail {
		t.Errorf("row1:\ngot  %q\nwant %q", rows[1].Display, wantEmail)
	}
	// The payload is the percent-encoded value and round-trips to it.
	if got := decodeURL(rows[1].Payload); got != "user@example.com" {
		t.Errorf("row1 payload decodes to %q", got)
	}
	if !core.PayloadRe.MatchString(rows[1].Payload) {
		t.Errorf("row1 payload %q fails charset", rows[1].Payload)
	}
}

// TestSnippetsValueWithCharsetHostileChars: a snippet value may contain spaces,
// slashes and even newlines; the display is sanitised and the payload still
// passes the charset after encoding.
func TestSnippetsValueWithCharsetHostileChars(t *testing.T) {
	withSnippets(t, [][2]string{
		{"sig", "Best regards,\\nJane"},
	})
	rows := streamRowsSilent(t, NewSnippets())
	if len(rows) != 1 {
		t.Fatalf("got %d rows want 1", len(rows))
	}
	if got := decodeURL(rows[0].Payload); got != "Best regards,\\nJane" {
		t.Errorf("payload decodes to %q", got)
	}
	if !core.PayloadRe.MatchString(rows[0].Payload) {
		t.Errorf("payload %q fails charset", rows[0].Payload)
	}
}

// TestSnippetsSkipsReservedAndEmpty: the enabled toggle and empty values are
// not rendered as rows.
func TestSnippetsSkipsReservedAndEmpty(t *testing.T) {
	withSnippets(t, [][2]string{
		{"enabled", "true"},
		{"empty", ""},
		{"real", "value"},
	})
	rows := streamRowsSilent(t, NewSnippets())
	if len(rows) != 1 {
		t.Fatalf("got %d rows want 1: %+v", len(rows), rows)
	}
	if got := decodeURL(rows[0].Payload); got != "value" {
		t.Errorf("row0 payload decodes to %q want value", got)
	}
}

// TestSnippetsRunCopiesValue: Run puts the decoded value on the clipboard.
func TestSnippetsRunCopiesValue(t *testing.T) {
	withSnippets(t, [][2]string{{"email", "user@example.com"}})
	rows := streamRowsSilent(t, NewSnippets())
	if len(rows) != 1 {
		t.Fatalf("got %d rows want 1", len(rows))
	}
	readClip := copyCapture(t)
	if err := NewSnippets().Run(context.Background(), rows[0].Payload); err != nil {
		t.Fatal(err)
	}
	if got := readClip(); got != "user@example.com" {
		t.Errorf("clipboard=%q want user@example.com", got)
	}
}

// copyCapture installs a wl-copy stub that writes stdin to a file and returns a
// function that reads that file back. It mirrors the emoji source's clipboard
// test: on Wayland the native helper is preferred over OSC 52.
func copyCapture(t *testing.T) func() string {
	t.Helper()
	bin := t.TempDir()
	clip := filepath.Join(bin, "clipboard.txt")
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("cat not available")
	}
	script := "#!/bin/sh\nexec " + cat + " > " + clip + "\n"
	if err := os.WriteFile(filepath.Join(bin, "wl-copy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	t.Setenv("DISPLAY", "")

	return func() string {
		b, err := os.ReadFile(clip)
		if err != nil {
			t.Fatalf("clipboard stub did not run: %v", err)
		}
		return string(b)
	}
}


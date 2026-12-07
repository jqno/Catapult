package main

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"catapult/core"
)

// TestFzfFilterIntegration drives fzf with --filter (no tty) using the exact
// flag set from fzfArgs, verifying the delimiter/with-nth/ansi plumbing.
func TestFzfFilterIntegration(t *testing.T) {
	fzfPath, err := exec.LookPath("fzf")
	if err != nil {
		t.Skip("fzf not installed")
	}
	// Three synthetic rows mimicking the real format (§6).
	lines := strings.Join([]string{
		"apps\t" + core.Pad("Firefox", 12) + core.Dim("· Browse the web") + "\torg.mozilla.firefox.desktop",
		"apps\t" + core.Pad("Terminal", 12) + core.Dim("· Use the command line") + "\tterminal.desktop",
		"emoji\t" + core.Pad("😄 grinning face", 16) + core.Dim("· smile") + "\t1F600",
	}, "\n") + "\n"

	// Reproduce the matching-relevant flags from fzfArgs.
	cmd := exec.Command(fzfPath,
		"--ansi", "--delimiter=\t", "--with-nth=2", "--no-multi",
		"--tiebreak=begin,index", "--filter=fire",
	)
	cmd.Stdin = strings.NewReader(lines)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("fzf --filter failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "org.mozilla.firefox.desktop") {
		t.Errorf("expected firefox match; got:\n%s", got)
	}
	if strings.Contains(got, "terminal.desktop") {
		t.Errorf("terminal should not match 'fire'; got:\n%s", got)
	}
}

// TestFzfArgsNoHscroll: a long description must truncate at the tail rather
// than horizontally scroll the leading glyph (emoji) out of view.
func TestFzfArgsNoHscroll(t *testing.T) {
	found := false
	for _, a := range fzfArgs() {
		if a == "--no-hscroll" {
			found = true
			break
		}
	}
	if !found {
		t.Error("fzfArgs must include --no-hscroll so long descriptions do not hide the leading glyph")
	}
}

// TestFzfFilterPrefersNameMatch: a query that appears in both a name and
// another row's description scores equally in fzf, so the tiebreak decides.
// --tiebreak=begin must rank the name match first even though the source
// emits entries alphabetically, putting the description match first.
func TestFzfFilterPrefersNameMatch(t *testing.T) {
	fzfPath, err := exec.LookPath("fzf")
	if err != nil {
		t.Skip("fzf not installed")
	}
	// Alphabetical order, as the apps source emits it: the description match
	// (Bottles) precedes the name match (Software) in the stream.
	lines := strings.Join([]string{
		"apps\t" + core.FormatDisplay("›", "Bottles", "Run Windows Software on Linux", 12) + "\tbottles.desktop",
		"apps\t" + core.FormatDisplay("›", "Software", "Visualizador de documentos", 12) + "\tsoftware.desktop",
	}, "\n") + "\n"

	// Drive the real flag set so the test fails if the tiebreak regresses.
	args := append(fzfArgs(), "--filter=Software")
	cmd := exec.Command(fzfPath, args...)
	cmd.Stdin = strings.NewReader(lines)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("fzf --filter failed: %v", err)
	}
	got := out.String()
	nameIdx := strings.Index(got, "software.desktop")
	descIdx := strings.Index(got, "bottles.desktop")
	if nameIdx < 0 || descIdx < 0 {
		t.Fatalf("expected both rows; got:\n%s", got)
	}
	if nameIdx > descIdx {
		t.Errorf("name match (Software) should outrank description match (Bottles); got:\n%s", got)
	}
}

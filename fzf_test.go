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
		"--tiebreak=index", "--filter=fire",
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

package core

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stubTTY captures the OSC 52 fallback instead of writing to a real terminal.
func stubTTY(t *testing.T) *string {
	t.Helper()
	orig := writeTTYFn
	got := new(string)
	writeTTYFn = func(s string) error { *got = s; return nil }
	t.Cleanup(func() { writeTTYFn = orig })
	return got
}

func TestClipboardCandidates(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	t.Setenv("DISPLAY", ":0")
	got := clipboardCandidates()
	want := []string{"wl-copy", "xclip", "xsel"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i][0] != want[i] {
			t.Errorf("candidate[%d]=%q want %q", i, got[i][0], want[i])
		}
	}

	t.Setenv("WAYLAND_DISPLAY", "")
	if got := clipboardCandidates(); len(got) != 2 || got[0][0] != "xclip" || got[1][0] != "xsel" {
		t.Errorf("X11 candidates=%v want xclip,xsel", got)
	}

	t.Setenv("DISPLAY", "")
	if got := clipboardCandidates(); len(got) != 0 {
		t.Errorf("no-session candidates=%v want none", got)
	}
}

func TestCopyToClipboardPrefersNativeHelper(t *testing.T) {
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

	tty := stubTTY(t)
	CopyToClipboard(SourceLog("test"), "😀")

	got, err := os.ReadFile(clip)
	if err != nil {
		t.Fatalf("wl-copy stub did not run: %v", err)
	}
	if string(got) != "😀" {
		t.Errorf("clipboard=%q want 😀", got)
	}
	if *tty != "" {
		t.Errorf("OSC 52 used despite wl-copy on PATH: %q", *tty)
	}
}

func TestCopyToClipboardFallsBackToOSC52(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no wl-copy/xclip/xsel
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")

	tty := stubTTY(t)
	CopyToClipboard(SourceLog("test"), "😀")

	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("😀")) + "\x1b\\"
	if *tty != want {
		t.Errorf("osc=%q want %q", *tty, want)
	}
}

func TestDetachedCmdSetsid(t *testing.T) {
	cmd := DetachedCmd("true")
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Errorf("DetachedCmd must start a new session: %+v", cmd.SysProcAttr)
	}
}

func TestOpenURL(t *testing.T) {
	bin := t.TempDir()
	out := filepath.Join(bin, "arg.txt")
	script := "#!/bin/sh\nprintf '%s' \"$1\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, "firefox"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	if err := OpenURL(SourceLog("test"), "firefox", "https://example.com/x?y=1"); err != nil {
		t.Fatalf("OpenURL: %v", err)
	}
	// The helper is detached, so poll briefly for its side effect.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if b, err := os.ReadFile(out); err == nil {
			if string(b) != "https://example.com/x?y=1" {
				t.Errorf("firefox arg=%q", b)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("firefox stub did not run")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestOpenURLMissingHelper: a missing program is logged, never fatal (§D7).
func TestOpenURLMissingHelper(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := OpenURL(SourceLog("test"), "firefox", "https://example.com"); err != nil {
		t.Errorf("missing firefox must not error: %v", err)
	}
}

// TestOpenProgram: the args form runs the program with every argument, one per
// line (the `flatpak run <app-id> <url>` shape).
func TestOpenProgram(t *testing.T) {
	bin := t.TempDir()
	out := filepath.Join(bin, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, "flatpak"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	if err := OpenProgram(SourceLog("test"), "flatpak", "run", "org.chromium.Chromium", "https://example.com"); err != nil {
		t.Fatalf("OpenProgram: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if b, err := os.ReadFile(out); err == nil {
			want := "run\norg.chromium.Chromium\nhttps://example.com"
			if got := strings.TrimSpace(string(b)); got != want {
				t.Errorf("flatpak args=%q want %q", got, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("flatpak stub did not run")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

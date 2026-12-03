package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"catapult/core"
)

// TestSourceContract runs over the registry and asserts, for every source:
// valid ID, charset-safe payload, no tabs/newlines in Display, and
// deterministic ordering across two runs (§12). New sources are covered
// without new test code.
func TestSourceContract(t *testing.T) {
	for _, s := range registry {
		t.Run(s.ID(), func(t *testing.T) {
			r1 := streamRows(t, s)
			r2 := streamRows(t, s)
			if !reflect.DeepEqual(r1, r2) {
				t.Errorf("Stream ordering non-deterministic across runs")
			}
			for _, it := range r1 {
				if it.Source != s.ID() {
					t.Errorf("row source=%q want %q", it.Source, s.ID())
				}
				if !core.PayloadRe.MatchString(it.Payload) {
					t.Errorf("payload %q violates charset %s", it.Payload, core.PayloadCharset)
				}
				if strings.ContainsAny(it.Display, "\t\n\r") {
					t.Errorf("Display contains tab/newline: %q", it.Display)
				}
			}
		})
	}
}

func streamRows(t *testing.T, s core.Source) []core.Item {
	t.Helper()
	// Use a fresh cache dir so sources don't collide on shared cache files.
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	var rows []core.Item
	if err := s.Stream(context.Background(), func(it core.Item) error {
		rows = append(rows, it)
		return nil
	}); err != nil {
		t.Fatalf("Stream %s: %v", s.ID(), err)
	}
	return rows
}

// TestKittyArgv verifies the constant flag list (§11.2) and __run child target.
func TestKittyArgv(t *testing.T) {
	const sock = "/run/user/1000/catapult-1.sock"
	// Full argv: argv[0] must be the kitty binary path (syscall.Exec does not
	// add it), and __run must be the child target.
	full := kittyExecArgv("/usr/bin/kitty", "/path/to/catapult", sock)
	if full[0] != "/usr/bin/kitty" {
		t.Errorf("argv[0] = %q, want /usr/bin/kitty", full[0])
	}
	if full[len(full)-1] != "__run" {
		t.Errorf("last arg = %q, want __run", full[len(full)-1])
	}
	if full[len(full)-2] != "/path/to/catapult" {
		t.Errorf("child path = %q, want /path/to/catapult", full[len(full)-2])
	}

	argv := kittyArgv("/path/to/catapult", sock)
	want := []string{"--class", appName, "-e", "/path/to/catapult", "__run"}
	for _, w := range want {
		if !contains(argv, w) {
			t.Errorf("argv missing %q: %v", w, argv)
		}
	}
	if !contains(argv, "initial_window_width="+winWidth) ||
		!contains(argv, "initial_window_height="+winHeight) ||
		!contains(argv, "background_opacity="+winOpacity) ||
		!contains(argv, "confirm_os_window_close=0") {
		t.Errorf("argv missing window constants: %v", argv)
	}
	// Without remember_window_size=no, kitty ignores initial_window_* and
	// reuses the last window size, so the launcher fills the screen.
	if !contains(argv, "remember_window_size=no") {
		t.Errorf("argv missing remember_window_size=no: %v", argv)
	}
	// No remembered position, so the window manager can place (center) it.
	if !contains(argv, "remember_window_position=no") {
		t.Errorf("argv missing remember_window_position=no: %v", argv)
	}
	// Remote control on the private socket lets the focus watcher query focus.
	if !contains(argv, "allow_remote_control=socket-only") {
		t.Errorf("argv missing allow_remote_control=socket-only: %v", argv)
	}
	if !contains(argv, "listen_on=unix:"+sock) {
		t.Errorf("argv missing listen_on=unix:%s: %v", sock, argv)
	}
	// Without a socket, remote control must not be enabled at all.
	for _, a := range kittyArgv("/path/to/catapult", "") {
		if strings.HasPrefix(a, "allow_remote_control=") || strings.HasPrefix(a, "listen_on=") {
			t.Errorf("empty sock must not enable remote control: %q", a)
		}
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// TestRunBenchNoDeps: bench must run without fzf or kitty (§11.3).
func TestRunBenchNoDeps(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // neither fzf nor kitty on PATH
	if err := runBench(); err != nil {
		t.Errorf("runBench with no deps: %v", err)
	}
}

// TestDepErrorLogsAndExits127: a missing dependency logs and returns exit 127.
func TestDepErrorLogsAndExits127(t *testing.T) {
	err := depError("fzf", assertErr("not found"))
	ec, ok := err.(*exitCodeErr)
	if !ok || ec.code != 127 {
		t.Fatalf("got %v want exit 127", err)
	}
}

type assertErr string

func (a assertErr) Error() string { return string(a) }

// ---- gui dependency tests over a PATH sandbox (§12) ----

func writeStub(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// stub fzf drains stdin and exits 0 with no selection → runUI exits 130.
const stubFzf = "#!/bin/sh\ncat >/dev/null 2>&1\nexit 0\n"

// quietStdout swaps os.Stdout for a temp file and returns a restore func.
func quietStdout(t *testing.T) func() {
	t.Helper()
	f, err := os.CreateTemp("", "catapult-stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = f
	return func() {
		os.Stdout = orig
		f.Close()
		os.Remove(f.Name())
	}
}

func TestGUI_fzfAbsent_Exit127(t *testing.T) {
	sandbox := t.TempDir()
	t.Setenv("PATH", sandbox)
	t.Setenv("KITTY_WINDOW_ID", "")
	err := gui()
	ec, ok := err.(*exitCodeErr)
	if !ok || ec.code != 127 {
		t.Fatalf("got %v want exit 127", err)
	}
}

func TestGUI_kittyAbsentNoTTY_Exit127(t *testing.T) {
	sandbox := t.TempDir()
	writeStub(t, sandbox, "fzf", stubFzf)
	t.Setenv("PATH", sandbox)
	t.Setenv("KITTY_WINDOW_ID", "")
	restore := quietStdout(t)
	defer restore()
	origTTY := isTTYFn
	isTTYFn = func(*os.File) bool { return false }
	defer func() { isTTYFn = origTTY }()
	err := gui()
	ec, ok := err.(*exitCodeErr)
	if !ok || ec.code != 127 {
		t.Fatalf("got %v want exit 127 (kitty absent, no TTY)", err)
	}
}

func TestGUI_kittyAbsentTTY_RunsInline(t *testing.T) {
	sandbox := t.TempDir()
	writeStub(t, sandbox, "fzf", stubFzf)
	t.Setenv("PATH", sandbox)
	t.Setenv("KITTY_WINDOW_ID", "")
	restore := quietStdout(t)
	defer restore()
	origTTY := isTTYFn
	isTTYFn = func(*os.File) bool { return true }
	defer func() { isTTYFn = origTTY }()
	err := gui()
	// runUI reached; stub fzf exits 0 with no selection → abort (130).
	ec, ok := err.(*exitCodeErr)
	if !ok {
		t.Fatalf("got %T %v, want *exitCodeErr", err, err)
	}
	if ec.code == 127 {
		t.Errorf("should not hit dep path when inline TTY is available; got 127")
	}
}

// TestRunUI_recursionGuard: __run dispatches to runUI, never to the gui spawn
// branch. Verified by the dispatch table in main: __run → runUI.
func TestRunUI_recursionGuard(t *testing.T) {
	sandbox := t.TempDir()
	writeStub(t, sandbox, "fzf", stubFzf)
	t.Setenv("PATH", sandbox)
	t.Setenv("KITTY_WINDOW_ID", "1") // inside kitty → runUI directly, no spawn
	restore := quietStdout(t)
	defer restore()
	err := runUI()
	if err == nil {
		return // stub exited; acceptable
	}
	// 130 (no selection) is the expected non-spawn outcome.
	if _, ok := err.(*exitCodeErr); !ok {
		t.Errorf("expected exitCodeErr, got %T %v", err, err)
	}
}

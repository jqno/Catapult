package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"catapult/core"
)

// Window geometry is constant (§D6): one source of truth for the hotkey path.
//
// winHeight is the number of result rows we want on screen (10, §5) plus
// fzf's chrome: the rounded border (2 lines) and the prompt and info line
// (2 lines). fzf runs at --height=100%, so the window height is what caps the
// visible result list. fzf itself is the authority here — its own --min-height
// default derives the same 10 + 4 = 14 for this flag set.
const (
	winWidth   = "80c"
	winHeight  = "14c"
	winOpacity = "0.92"
)

// gui is the no-argument entry point: dependency checks, then re-exec into
// kitty (or run inline if already inside a tty). See §11.2.
func gui() error {
	// 1. fzf is mandatory.
	if _, err := exec.LookPath("fzf"); err != nil {
		return depError("fzf", err)
	}
	// 2. Already inside kitty: run the UI directly.
	if os.Getenv("KITTY_WINDOW_ID") != "" {
		return runUI()
	}
	// 3. kitty is optional: degrade to inline UI if there is a TTY.
	kitty, err := exec.LookPath("kitty")
	if err != nil {
		if isTTYFn(os.Stdout) {
			core.LogWarnf("kitty not found; running inline")
			return runUI()
		}
		return depError("kitty", err)
	}
	// 4. Absolute self path. os.Executable() reads /proc/self/exe on Linux,
	// which can fail or return a stale path if the binary was replaced after
	// the process started. Fall back to a PATH lookup as a last resort.
	self, err := os.Executable()
	if err != nil || !core.FileExists(self) {
		if p, e := exec.LookPath(appName); e == nil {
			self = p
		} else if err != nil {
			return err
		} else {
			return fmt.Errorf("self path %q does not exist and %s not on PATH", self, appName)
		}
	}
	core.LogDebugf("gui: self path = %s", self)
	// 5/6. exec kitty with __run; replace the process (no zombie, no extra PID).
	// syscall.Exec needs argv[0] to be the program name; unlike exec.Command it
	// does not add it for us.
	//
	// The dedicated window listens on a private remote-control socket so the
	// focus watcher can ask kitty whether the window is focused (focus.go); the
	// marker env tells __run this is that kind of launch.
	sock := rcSocketPath()
	_ = os.Remove(sock) // clear a stale socket left by a recycled PID
	env := append(os.Environ(), dedicatedEnv+"=1")
	return syscall.Exec(kitty, kittyExecArgv(kitty, self, sock), env)
}

// isTTYFn is overridable for tests (gui's only TTY probe).
var isTTYFn = isTTY

// kittyExecArgv is the full argv for syscall.Exec: argv[0] must be the kitty
// binary path, since syscall.Exec (unlike exec.Command) does not add it.
func kittyExecArgv(kitty, self, sock string) []string {
	return append([]string{kitty}, kittyArgv(self, sock)...)
}

// kittyArgv builds the constant kitty flag list (§D6, §11.2), excluding argv[0].
// Extracted so the argv can be asserted without invoking syscall.Exec.
//
// sock is the private remote-control socket the focus watcher polls (focus.go);
// when non-empty it enables socket-only remote control on this instance and
// makes kitty export KITTY_LISTEN_ON to the child.
func kittyArgv(self, sock string) []string {
	argv := []string{
		"--class", appName,
		"-o", "background_opacity=" + winOpacity,
		// Honor the fixed geometry below. kitty remembers the previous
		// window's size by default (remember_window_size=yes), which overrides
		// initial_window_* — that is why a hotkey launch used to fill the
		// screen after any kitty window had been resized.
		"-o", "remember_window_size=no",
		// Let the window manager place the window (GNOME centers new windows);
		// remembering a position would pin it wherever the last launch sat.
		"-o", "remember_window_position=no",
		"-o", "initial_window_width=" + winWidth,
		"-o", "initial_window_height=" + winHeight,
		"-o", "confirm_os_window_close=0",
	}
	if sock != "" {
		argv = append(argv,
			"-o", "allow_remote_control=socket-only",
			"-o", "listen_on=unix:"+sock,
		)
	}
	return append(argv, "-e", self, "__run")
}

// rcSocketPath is the private unix socket this instance listens on for remote
// control. It sits in the per-user runtime dir so only this user can reach it,
// and carries the PID (syscall.Exec keeps it, so it is the kitty PID too) to
// keep concurrent launches apart.
func rcSocketPath() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d.sock", appName, os.Getpid()))
}

// depError logs a missing dependency, notifies best-effort, and exits 127 (§11.3).
func depError(name string, err error) error {
	core.LogErrorf("missing dependency: %s (%v); install it and retry (sudo dnf install %s)", name, err, name)
	notifyBestEffort("catapult needs "+name, "It is not on PATH.")
	return exitCode(127)
}

// notifyBestEffort calls notify-send if present; never a hard dependency, never
// blocks. Its own failure is debug-level only.
func notifyBestEffort(summary, body string) {
	p, err := exec.LookPath("notify-send")
	if err != nil {
		core.LogDebugf("notify-send absent; skipping notification: %s", summary)
		return
	}
	cmd := exec.Command(p, summary, body)
	if err := cmd.Start(); err != nil {
		core.LogDebugf("notify-send start: %v", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

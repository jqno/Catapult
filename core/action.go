package core

import (
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// This file holds the side-effecting actions a source performs after the user
// picks a row: putting text on the clipboard and opening a URL in the user's
// browser. They live in core so every source — and every source added later —
// shares one implementation, one set of fallbacks, and one logging shape.
//
// Both actions are best-effort. They log against the caller's source logger and
// never abort the launcher (§D7): a missing helper degrades, it does not fail.

// ---------- clipboard ----------

// CopyToClipboard writes text to the system clipboard. A native clipboard
// helper is preferred when one is on PATH because some terminals do not honour
// OSC 52 (GNOME Terminal/VTE among them), which silently loses the copy:
//
//   - wl-copy on Wayland
//   - xclip, then xsel, on X11
//   - OSC 52 to /dev/tty as the dependency-free fallback (kitty, foot, …)
//
// The helpers are optional and best-effort, like notify-send. sl is the calling
// source's logger (SourceLog(id)).
func CopyToClipboard(sl *Logger, text string) {
	for _, c := range clipboardCandidates() {
		p, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(p, c[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err != nil {
			sl.Debugf("clipboard: %s failed: %v", c[0], err)
			continue
		}
		sl.Debugf("clipboard: wrote via %s", c[0])
		return
	}
	sl.Debugf("clipboard: no native helper on PATH; using OSC 52")
	b64 := base64.StdEncoding.EncodeToString([]byte(text))
	osc := "\x1b]52;c;" + b64 + "\x1b\\"
	if err := writeTTYFn(osc); err != nil {
		// Best-effort fallback: stdout (useful inline where /dev/tty is absent).
		_, _ = os.Stdout.WriteString(osc)
	}
}

// clipboardCandidates lists native clipboard helpers to try, in preference
// order, based on the session.
func clipboardCandidates() [][]string {
	var c [][]string
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		c = append(c, []string{"wl-copy"})
	}
	if os.Getenv("DISPLAY") != "" {
		c = append(c,
			[]string{"xclip", "-selection", "clipboard"},
			[]string{"xsel", "--clipboard", "--input"},
		)
	}
	return c
}

// writeTTYFn writes an escape sequence to the controlling tty. It is a var so
// tests can capture the OSC 52 fallback without a real terminal.
var writeTTYFn = func(s string) error {
	f, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(s)
	return err
}

// ---------- opening URLs ----------

// OpenURL opens url with program (e.g. "firefox"), in a process detached from
// the launcher. It is the action for sources that emit web pages; a source that
// knows which browser it wants passes it explicitly rather than relying on the
// system's default handler. sl is the calling source's logger (SourceLog(id)).
func OpenURL(sl *Logger, program, url string) error {
	return OpenProgram(sl, program, url)
}

// OpenProgram runs program with args, in a process detached from the launcher.
// It is the shared spawn for opening with a named program; OpenURL is the
// common case, and the args form covers commands that need arguments such as
// `flatpak run <app-id> <url>`. sl is the calling source's logger
// (SourceLog(id)).
func OpenProgram(sl *Logger, program string, args ...string) error {
	p, err := exec.LookPath(program)
	if err != nil {
		return LogErr(sl, "open", program+" not on PATH", args...)
	}
	cmd := DetachedCmd(p, args...)
	if err := cmd.Start(); err != nil {
		return LogErr(sl, "open", err.Error(), args...)
	}
	go cmd.Wait()
	return nil
}

// DetachedCmd builds a process detached from the launcher: a new session, so it
// survives the launcher exiting and never shares its process group or terminal.
func DetachedCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

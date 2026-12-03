package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"time"

	"catapult/core"
)

// dedicatedEnv marks the __run child of a kitty window catapult spawned itself,
// as opposed to the "run the binary inside kitty" development path. Only the
// former is dismissed when it loses focus.
const dedicatedEnv = "CATAPULT_DEDICATED"

// focusPollInterval is how often we ask kitty whether our window is focused.
// It is a var so tests can run the watcher without real delay.
var focusPollInterval = 200 * time.Millisecond

// focusProbeTimeout bounds a single `kitty @ ls` probe.
const focusProbeTimeout = time.Second

// kittyWindowFocusedFn is overridable in tests (the sole remote-control probe).
var kittyWindowFocusedFn = kittyWindowFocused

// startFocusWatcher dismisses the dedicated window as if the user pressed Esc
// when it loses focus: it aborts fzf, which exits 130 and closes the window.
// It is a no-op unless this process is the child of a catapult-spawned window.
func startFocusWatcher(ctx context.Context, cmd *exec.Cmd) {
	if os.Getenv(dedicatedEnv) != "1" {
		return
	}
	self, err := strconv.Atoi(os.Getenv("KITTY_WINDOW_ID"))
	if err != nil {
		core.LogDebugf("focus: no KITTY_WINDOW_ID; not watching focus")
		return
	}
	go watchFocus(ctx, cmd, self)
}

// watchFocus polls kitty until the window has been focused at least once and
// then loses focus, at which point it interrupts fzf. It waits for the first
// focused observation so a slow window-mapper cannot abort the launch before
// the window is even up.
func watchFocus(ctx context.Context, cmd *exec.Cmd, self int) {
	t := time.NewTicker(focusPollInterval)
	defer t.Stop()
	armed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		focused, ok := kittyWindowFocusedFn(self)
		if !ok {
			continue // kitty unreachable or output unparseable; keep trying
		}
		if !armed {
			armed = focused
			continue
		}
		if !focused {
			core.LogDebugf("focus: window lost focus; aborting")
			_ = cmd.Process.Signal(os.Interrupt)
			return
		}
	}
}

// kittyWindowFocused reports whether the OS window containing kitty window id
// self currently has keyboard focus. ok is false when the state cannot be
// determined (kitty absent, remote control unreachable, malformed output), so
// the caller can keep polling rather than mistaking an error for a loss.
func kittyWindowFocused(self int) (focused, ok bool) {
	kittyPath, err := exec.LookPath("kitty")
	if err != nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), focusProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, kittyPath, "@", "ls").Output()
	if err != nil {
		return false, false
	}
	return focusFromLS(out, self)
}

// focusFromLS parses `kitty @ ls` JSON and reports whether the OS window that
// contains kitty window self is focused. Our window is located by its id so the
// answer stays correct even if the instance has more than one OS window.
func focusFromLS(data []byte, self int) (focused, ok bool) {
	var windows []struct {
		IsFocused bool `json:"is_focused"`
		Tabs      []struct {
			Windows []struct {
				ID int `json:"id"`
			} `json:"windows"`
		} `json:"tabs"`
	}
	if err := json.Unmarshal(data, &windows); err != nil {
		return false, false
	}
	for _, w := range windows {
		for _, tab := range w.Tabs {
			for _, win := range tab.Windows {
				if win.ID == self {
					return w.IsFocused, true
				}
			}
		}
	}
	return false, false
}

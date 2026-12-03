package main

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestFocusFromLS(t *testing.T) {
	// Two OS windows; our window (id 2) sits in the second, which is unfocused.
	data := []byte(`[
	  {"id": 1, "is_focused": true,  "tabs": [{"windows": [{"id": 1}]}]},
	  {"id": 2, "is_focused": false, "tabs": [{"windows": [{"id": 2}, {"id": 3}]}]}
	]`)

	if got, ok := focusFromLS(data, 1); !ok || !got {
		t.Errorf("focusFromLS(id=1) = %v,%v want true,true", got, ok)
	}
	if got, ok := focusFromLS(data, 2); !ok || got {
		t.Errorf("focusFromLS(id=2) = %v,%v want false,true", got, ok)
	}
	// A sibling window reports its OS window's focus, not its own absence.
	if got, ok := focusFromLS(data, 3); !ok || got {
		t.Errorf("focusFromLS(id=3) = %v,%v want false,true", got, ok)
	}
	if _, ok := focusFromLS(data, 99); ok {
		t.Errorf("unknown window id must return ok=false")
	}
	if _, ok := focusFromLS([]byte("not json"), 1); ok {
		t.Errorf("malformed json must return ok=false")
	}
}

// TestWatchFocusAbortsOnLoss drives the watcher with a stubbed probe and a real
// child process, asserting it (a) does not abort before the window has been
// focused, and (b) interrupts the child once focus is lost.
func TestWatchFocusAbortsOnLoss(t *testing.T) {
	oldInterval := focusPollInterval
	focusPollInterval = time.Millisecond
	defer func() { focusPollInterval = oldInterval }()

	calls := 0
	oldProbe := kittyWindowFocusedFn
	kittyWindowFocusedFn = func(int) (bool, bool) {
		calls++
		switch {
		case calls == 1:
			return false, true // initial not-yet-focused: must not abort
		case calls == 2:
			return true, true // focused: arm
		default:
			return false, true // lost focus: abort
		}
	}
	defer func() { kittyWindowFocusedFn = oldProbe }()

	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go watchFocus(ctx, cmd, 1)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
		// Child was interrupted and exited: success.
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("watchFocus did not abort the process on focus loss")
	}
}

// TestWatchFocusNoopWithoutDedicated confirms the watcher stays out of the
// inline/development path (no CATAPULT_DEDICATED marker).
func TestWatchFocusNoopWithoutDedicated(t *testing.T) {
	t.Setenv(dedicatedEnv, "")
	oldProbe := kittyWindowFocusedFn
	probed := false
	kittyWindowFocusedFn = func(int) (bool, bool) {
		probed = true
		return false, true
	}
	defer func() { kittyWindowFocusedFn = oldProbe }()

	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()

	startFocusWatcher(context.Background(), cmd)
	time.Sleep(20 * time.Millisecond)
	if probed {
		t.Errorf("watcher probed focus without %s=1", dedicatedEnv)
	}
}

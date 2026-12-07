package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"catapult/core"

	"golang.org/x/sys/unix"
)

// ---- Streaming UI (§5) ----

// runUI starts fzf over a pipe, streams rows from every enabled source, and
// dispatches the selected row's action in-process.
func runUI() error {
	enabled := buildRegistry()
	if len(enabled) == 0 {
		return fmt.Errorf("no sources enabled")
	}

	fzfPath, err := exec.LookPath("fzf")
	if err != nil {
		return depError("fzf", err)
	}

	rd, wr, err := os.Pipe()
	if err != nil {
		return err
	}

	cmd := exec.Command(fzfPath, fzfArgs()...)
	cmd.Stdin = rd
	outR, outW, err := os.Pipe()
	if err != nil {
		rd.Close()
		wr.Close()
		return err
	}
	cmd.Stdout = outW
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		rd.Close()
		wr.Close()
		outR.Close()
		outW.Close()
		return fmt.Errorf("start fzf: %w", err)
	}
	// fzf owns rd now; close our copy so EOF propagates when writers finish.
	rd.Close()
	// outW is inherited by fzf; close our copy so outR sees EOF on fzf exit.
	outW.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Dismiss the dedicated window (as if Esc) when it loses focus.
	startFocusWatcher(ctx, cmd)

	// Stream every source concurrently, but flush each source's rows as one
	// contiguous block in registry order, so the display order is deterministic
	// (apps stay on top) even though sources finish at different speeds. Each
	// source sorts its own block before emitting, so blocks never reshuffle
	// internally; a block simply waits for any earlier one to finish.
	blocks := make([]chan bytes.Buffer, len(enabled))
	for i, s := range enabled {
		blocks[i] = make(chan bytes.Buffer, 1)
		go func(i int, s core.Source) {
			var buf bytes.Buffer
			sl := core.SourceLog(s.ID())
			if err := s.Stream(ctx, func(it core.Item) error {
				return core.EmitRow(&buf, it)
			}); err != nil && !isPipe(err) {
				sl.Errorf("stream: %v", err)
			}
			blocks[i] <- buf
		}(i, s)
	}
	go func() {
		defer wr.Close()
		for i := range enabled {
			buf := <-blocks[i]
			if _, err := wr.Write(buf.Bytes()); err != nil {
				return
			}
		}
	}()

	// Capture the selection (empty on abort/EOF).
	selCh := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(outR)
		outR.Close()
		selCh <- strings.TrimRight(string(b), "\n")
	}()

	waitErr := cmd.Wait()
	sel := <-selCh

	if waitErr != nil {
		// fzf returns 130 on Esc/abort — that is a normal close, not an error.
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			if exitErr.ExitCode() == 130 {
				return exitCode(130)
			}
			core.LogErrorf("fzf exited %d: %v", exitErr.ExitCode(), waitErr)
			return exitCode(exitErr.ExitCode())
		}
		return waitErr
	}

	if sel == "" {
		return exitCode(130) // EOF / no selection
	}

	return dispatchSelection(ctx, sel)
}

// dispatchSelection splits the chosen line and runs the owning source's action.
func dispatchSelection(ctx context.Context, sel string) error {
	fields := strings.SplitN(sel, "\t", 3)
	if len(fields) < 3 {
		core.LogErrorf("malformed selection: %q", sel)
		return nil
	}
	srcID, payload := fields[0], fields[2]
	s := findSource(srcID)
	if s == nil {
		core.LogErrorf("unknown source in selection: %q", srcID)
		return nil
	}
	sl := core.SourceLog(srcID)
	if err := s.Run(ctx, payload); err != nil {
		sl.Errorf("run: %v", err)
		return exitCode(1)
	}
	return nil
}

func isPipe(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "broken pipe") ||
		strings.Contains(err.Error(), "file already closed") ||
		err == io.ErrClosedPipe)
}

// fzfArgs builds the fzf flag list per §5.
func fzfArgs() []string {
	return []string{
		"--ansi",
		"--delimiter=\t",
		"--with-nth=2",
		"--no-multi",
		// fzf's horizontal scroll is on by default. A long description would
		// then scroll the leading glyph (the emoji, or an icon) out of view,
		// so truncate the tail instead and keep the glyph pinned left.
		"--no-hscroll",
		// A query that matches both a name and a description scores equally
		// (both sit at a word boundary), and the tiebreak decides. "begin"
		// prefers the match closer to the start of the line — the name, which
		// always precedes the "·" description — so a name match outranks an
		// equal-scoring description match. "index" stays last so ties on
		// position keep the sources' stable order.
		"--tiebreak=begin,index",
		"--layout=reverse",
		// Fill the kitty window. The window is sized in gui.go so that this
		// shows at most ten result rows (height minus the border, prompt and
		// info line); a taller window would show more.
		"--height=100%",
		"--border=rounded",
		"--border-label= catapult ",
		"--highlight-line",
		"--color=alt-bg:#1c1f26,hl:#7aa2f7,hl+:bold:#7aa2f7,pointer:#7aa2f7,prompt:#7aa2f7,info:#565f89,border:#3b4261",
		"--bind=esc:abort",
	}
}

// isTTY reports whether f is a terminal.
func isTTY(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

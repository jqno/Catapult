package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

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

	// Stream every source concurrently into the pipe. Each source sorts its
	// own block before emitting, so blocks never reshuffle internally.
	var wg sync.WaitGroup
	sw := &streamWriter{w: wr}
	for _, s := range enabled {
		wg.Add(1)
		go func(s core.Source) {
			defer wg.Done()
			sl := core.SourceLog(s.ID())
			if err := s.Stream(ctx, func(it core.Item) error {
				return sw.emit(it)
			}); err != nil && !isPipe(err) {
				sl.Errorf("stream: %v", err)
			}
		}(s)
	}
	go func() {
		wg.Wait()
		wr.Close()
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

// streamWriter serialises emits from concurrent sources into one pipe.
type streamWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *streamWriter) emit(it core.Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return core.EmitRow(s.w, it)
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

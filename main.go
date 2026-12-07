package main

import (
	"fmt"
	"os"

	"catapult/core"
	"catapult/plugin"
)

const appName = "catapult"

// registry is the compile-time list of sources in display order.
// Adding a source is one constructor here plus its <id>.enabled default.
var registry []core.Source

func init() {
	// Config and log level are loaded by core's init so sources work even when
	// main() hasn't run (e.g. in tests). main() re-loads and opens the log file.
	// Display order. Because blocks are flushed in this order, the fastest
	// sources (apps, the bookmarks, snippets) come first and the slow one
	// (emoji, which parses a large dataset) is last, so ordering never delays
	// them. Snippets are in-memory and instant.
	registry = []core.Source{
		plugin.NewApps(),
		plugin.NewChromeBookmarks(),
		plugin.NewFirefoxBookmarks(),
		plugin.NewSnippets(),
		plugin.NewEmoji(),
	}
}

func buildRegistry() []core.Source {
	var regs []core.Source
	for _, s := range registry {
		if core.Cfg.Bool(s.ID()+".enabled", true) {
			regs = append(regs, s)
		}
	}
	return regs
}

// findSource resolves an ID to its Source; nil if absent.
func findSource(id string) core.Source {
	for _, s := range registry {
		if s.ID() == id {
			return s
		}
	}
	return nil
}

func main() {
	core.Cfg = core.LoadConfig()
	core.SetLogLevel()
	if err := core.LogInit(); err != nil {
		// Logging is best-effort; surface to stderr only in debug mode.
		if os.Getenv("CATAPULT_DEBUG") == "1" {
			fmt.Fprintln(os.Stderr, "log init:", err)
		}
	}

	mode := "gui"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}

	var err error
	switch mode {
	case "gui", "":
		err = gui()
	case "__run":
		err = runUI()
	case "bench":
		err = runBench()
	default:
		fmt.Fprintf(os.Stderr, "unknown mode: %s\n", mode)
		os.Exit(2)
	}

	if err != nil {
		if ec, ok := err.(*exitCodeErr); ok {
			os.Exit(ec.code)
		}
		core.LogErrorf("%v", err)
		os.Exit(1)
	}
}

// exitCodeErr lets a caller request a specific exit status without a message
// (the message has already been logged/notified).
type exitCodeErr struct{ code int }

func exitCode(code int) error { return &exitCodeErr{code: code} }

func (e *exitCodeErr) Error() string { return fmt.Sprintf("exit %d", e.code) }

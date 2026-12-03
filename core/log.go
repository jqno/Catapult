package core

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Log destination: $XDG_STATE_HOME/catapult/catapult.log, falling back to
// ~/.cache/catapult/catapult.log. Truncated to 1 MB keeping the newest bytes.
// Mirrored to stderr when CATAPULT_DEBUG=1.

const maxLogSize = 1 << 20 // 1 MB

const (
	lvlError = 1
	lvlWarn  = 2
	lvlInfo  = 3
	lvlDebug = 4
)

var (
	logMu    sync.Mutex
	logFile  *os.File
	logW     io.Writer = io.Discard
	logLevel int       = lvlError
)

// SetLogLevel reads "log.level" from config. CATAPULT_DEBUG=1 forces debug.
func SetLogLevel() {
	if os.Getenv("CATAPULT_DEBUG") == "1" {
		logLevel = lvlDebug
		return
	}
	switch strings.ToLower(Cfg.String("log.level", "error")) {
	case "warn":
		logLevel = lvlWarn
	case "info":
		logLevel = lvlInfo
	case "debug":
		logLevel = lvlDebug
	default:
		logLevel = lvlError
	}
}

// Logger is a source-tagged logger. The zero id is the core launcher.
type Logger struct{ id string }

var mainLog = &Logger{}

// SourceLog returns a logger tagged with the source ID.
func SourceLog(id string) *Logger { return &Logger{id: id} }

// LogInit opens the log file for append, truncating the tail first.
func LogInit() error {
	dir := stateDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(dir, "catapult.log")
	if err := truncateTail(p, maxLogSize); err != nil && !os.IsNotExist(err) {
		// Non-fatal: we still try to open for append.
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	logMu.Lock()
	logFile = f
	w := io.Writer(f)
	if os.Getenv("CATAPULT_DEBUG") == "1" {
		w = io.MultiWriter(f, os.Stderr)
	}
	logW = w
	logMu.Unlock()
	return nil
}

// truncateTail keeps only the last n bytes of the file, so the newest entries
// survive. If the file is small or absent it is left untouched.
func truncateTail(p string, n int64) error {
	fi, err := os.Stat(p)
	if err != nil {
		return err
	}
	if fi.Size() <= n {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	// Start at the first newline after the cut point so we keep whole lines.
	cut := int64(len(data)) - n
	for cut < int64(len(data)) && data[cut] != '\n' {
		cut++
	}
	if cut < int64(len(data)) {
		cut++ // skip the partial line's newline
	}
	return os.WriteFile(p, data[cut:], 0o644)
}

func stateDir() string {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "catapult")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".cache", "catapult")
}

func (l *Logger) Errorf(f string, a ...any) { l.write(lvlError, "ERROR", f, a...) }
func (l *Logger) Warnf(f string, a ...any)  { l.write(lvlWarn, "WARN", f, a...) }
func (l *Logger) Infof(f string, a ...any)  { l.write(lvlInfo, "INFO", f, a...) }
func (l *Logger) Debugf(f string, a ...any) { l.write(lvlDebug, "DEBUG", f, a...) }

// LogErr logs an error and returns nil so a single source failure never aborts
// the launch (§D7).
func LogErr(l *Logger, op, msg string, argv ...string) error {
	l.Errorf("%s: %s; %s", op, msg, strings.Join(argv, " "))
	return nil
}

// Package-level conveniences for the core launcher's own logging.
func LogErrorf(f string, a ...any) { mainLog.Errorf(f, a...) }
func LogWarnf(f string, a ...any)  { mainLog.Warnf(f, a...) }
func LogInfof(f string, a ...any)  { mainLog.Infof(f, a...) }
func LogDebugf(f string, a ...any) { mainLog.Debugf(f, a...) }

func (l *Logger) write(level int, tag, format string, args ...any) {
	if level > logLevel {
		return
	}
	ts := time.Now().Format("2006-01-02 15:04:05.000")
	msg := fmt.Sprintf(format, args...)
	src := l.id
	if src == "" {
		src = "core"
	}
	line := fmt.Sprintf("%s %s [%s] %s\n", ts, tag, src, msg)
	logMu.Lock()
	_, _ = io.WriteString(logW, line)
	logMu.Unlock()
}

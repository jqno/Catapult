package core

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// ---- Shared row helpers. Sources compose these; none formats ANSI itself so
// the visual language stays consistent when a source is added. ----

// Sanitize strips tabs, newlines and CR from a display field so the
// tab-delimited row format cannot be corrupted.
func Sanitize(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

// Pad right-pads s with spaces to width (rune-count based). Names shorter than
// width are padded; longer ones are returned unchanged.
func Pad(s string, width int) string {
	n := 0
	for range s {
		n++
	}
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

// Dim wraps s in SGR 2 (dim) and resets.
func Dim(s string) string { return "\x1b[2m" + s + "\x1b[0m" }

// Color wraps s in a 24-bit foreground color (SGR 38;2;r;g;b) and resets, so a
// source can tint its glyph (e.g. a brand-colored icon) without writing raw
// ANSI itself. r, g, b are 0–255.
func Color(s string, r, g, b int) string {
	return "\x1b[38;2;" + strconv.Itoa(r) + ";" + strconv.Itoa(g) + ";" + strconv.Itoa(b) + "m" + s + "\x1b[0m"
}

// Fit fits s into a width-rune name column: short names are right-padded by
// Pad, longer ones are truncated with a trailing ellipsis. Truncation keeps the
// "·" separator on the shared column instead of letting a long name push it
// off-screen.
func Fit(s string, width int) string {
	if width < 1 {
		width = 1
	}
	r := []rune(s)
	if len(r) <= width {
		return Pad(s, width)
	}
	if width == 1 {
		return "…"
	}
	return string(r[:width-1]) + "…"
}

// DefaultTermWidth is the fallback when the terminal size cannot be read.
const DefaultTermWidth = 80

// TermWidthFn is overridable in tests (the sole terminal-size probe).
var TermWidthFn = TermWidth

// TermWidth returns the terminal width in columns: the stdout winsize when
// stdout is a terminal, else $COLUMNS, else DefaultTermWidth.
func TermWidth() int {
	if os.Stdout != nil {
		if ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ); err == nil && ws.Col > 0 {
			return int(ws.Col)
		}
	}
	if c := os.Getenv("COLUMNS"); c != "" {
		if n, err := strconv.Atoi(c); err == nil && n > 0 {
			return n
		}
	}
	return DefaultTermWidth
}

// FzfChromeCols is the width fzf consumes to the left of a result row: the
// rounded border (one column each side) plus the pointer/marker gutter. It is
// subtracted from the terminal midpoint so the "·" separator is centred in the
// result list rather than in the raw terminal.
const FzfChromeCols = 4

// NameColumn is the shared name-field width every source pads and truncates to
// so the dimmed "·" separator lands on the midpoint column of fzf's result list
// (50% of the terminal, less fzf's left chrome).
// glyphCols is the display width of the leading glyph — the emoji source's
// glyphs are double-width — and the extra column is the space FormatDisplay
// writes between glyph and name.
func NameColumn(glyphCols int) int {
	w := TermWidthFn()/2 - FzfChromeCols - glyphCols - 1
	if w < 1 {
		w = 1
	}
	return w
}

// IconGlyph pads a single-width glyph with one trailing space so text and Nerd
// Font glyphs fill the same two-cell leading column the emoji source's
// double-width glyphs occupy. cols is the glyph's display width (1 for text and
// Nerd Font glyphs, 2 for emoji); a two-cell glyph is returned unchanged. Pair
// it with NameColumn(2) — not NameColumn(cols) — so both the start of the name
// and the dimmed "·" separator line up across every source. FormatDisplay adds
// the separating space, so a single-width glyph ends up followed by two spaces.
func IconGlyph(glyph string, cols int) string {
	if cols >= 2 {
		return glyph
	}
	return glyph + " "
}

// FormatDisplay builds the display field: glyph + fitted name + dimmed
// "· description". When desc is empty there is no separator to align, so the
// full name is written instead of a fitted one, and no dimmed tail is added.
func FormatDisplay(glyph, name, desc string, width int) string {
	var b strings.Builder
	if glyph != "" {
		b.WriteString(glyph)
		b.WriteByte(' ')
	}
	if desc == "" {
		b.WriteString(name)
		return b.String()
	}
	b.WriteString(Fit(name, width))
	b.WriteString(Dim("· " + desc))
	return b.String()
}

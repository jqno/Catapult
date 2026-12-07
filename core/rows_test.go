package core

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// withTermWidth pins the terminal width for a test and returns a restore func.
func withTermWidth(t *testing.T, cols int) func() {
	t.Helper()
	orig := TermWidthFn
	TermWidthFn = func() int { return cols }
	return func() { TermWidthFn = orig }
}

func TestNameColumn(t *testing.T) {
	defer withTermWidth(t, 80)()
	// 80/2 - fzf chrome - glyph - space.
	if got, want := NameColumn(1), 34; got != want {
		t.Errorf("NameColumn(1) = %d, want %d", got, want)
	}
	// A double-width emoji glyph takes one more column, so one less for the name.
	if got, want := NameColumn(2), 33; got != want {
		t.Errorf("NameColumn(2) = %d, want %d", got, want)
	}
}

func TestNameColumnNeverNegative(t *testing.T) {
	defer withTermWidth(t, 2)()
	if got := NameColumn(2); got != 1 {
		t.Errorf("NameColumn(2) at 2 cols = %d, want 1", got)
	}
}

func TestFit(t *testing.T) {
	cases := []struct {
		in    string
		width int
		want  string
	}{
		{"Alpha", 8, "Alpha   "},      // padded
		{"Alpha", 5, "Alpha"},         // exact
		{"abcdef", 5, "abcd…"},        // truncated with ellipsis
		{"abcdef", 1, "…"},            // degenerate width
		{"héllo wörld", 7, "héllo …"}, // rune-based, not byte-based
		{"", 3, "   "},                // empty padded
	}
	for _, c := range cases {
		if got := Fit(c.in, c.width); got != c.want {
			t.Errorf("Fit(%q, %d) = %q, want %q", c.in, c.width, got, c.want)
		}
	}
}

var sgrRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// TestColor wraps s in a 24-bit foreground SGR and resets.
func TestColor(t *testing.T) {
	got := Color("x", 0x42, 0x85, 0xF4)
	want := "\x1b[38;2;66;133;244mx\x1b[0m"
	if got != want {
		t.Errorf("Color = %q, want %q", got, want)
	}
}

// TestIconGlyphPadsSingleWidth: a one-cell glyph gains a trailing space so it
// fills the same two-cell slot as an emoji; a two-cell glyph passes through.
func TestIconGlyphPadsSingleWidth(t *testing.T) {
	if got := IconGlyph("›", 1); got != "› " {
		t.Errorf("IconGlyph(1) = %q, want %q", got, "› ")
	}
	if got := IconGlyph("😄", 2); got != "😄" {
		t.Errorf("IconGlyph(2) = %q, want the glyph unchanged", got)
	}
}

// TestIconGlyphAlignsWithEmoji: a single-width glyph padded into the two-cell
// slot puts its name and "·" separator on the same terminal column as an emoji.
func TestIconGlyphAlignsWithEmoji(t *testing.T) {
	defer withTermWidth(t, 80)()
	const want = 80/2 - FzfChromeCols

	// Text glyph: "› " is two one-cell runes, so rune index equals cell index.
	text := sgrRe.ReplaceAllString(FormatDisplay(IconGlyph("›", 1), "Name", "desc", NameColumn(2)), "")
	if i := strings.IndexRune(text, '·'); i < 0 {
		t.Fatalf("no separator in %q", text)
	} else if got := utf8.RuneCountInString(text[:i]); got != want {
		t.Errorf("text separator at cell %d, want %d (%q)", got, want, text)
	}

	// Emoji glyph: one rune but two cells, so add one to the rune index.
	emoji := sgrRe.ReplaceAllString(FormatDisplay("😄", "Name", "desc", NameColumn(2)), "")
	if i := strings.IndexRune(emoji, '·'); i < 0 {
		t.Fatalf("no separator in %q", emoji)
	} else if got := utf8.RuneCountInString(emoji[:i]) + 1; got != want {
		t.Errorf("emoji separator at cell %d, want %d (%q)", got, want, emoji)
	}
}

// TestFormatDisplayNoDescKeepsFullName: a row without a description has no
// separator to align, so its name must not be truncated.
func TestFormatDisplayNoDescKeepsFullName(t *testing.T) {
	defer withTermWidth(t, 20)()
	long := "a very long name that exceeds the column"
	if got := FormatDisplay("›", long, "", NameColumn(1)); got != "› "+long {
		t.Errorf("got %q, want %q", got, "› "+long)
	}
}

// TestDisplaySeparatorAligned verifies every source places the "·" separator on
// the same terminal column for the same terminal width, despite the emoji
// glyphs rendering double-width. The text glyphs match the apps and
// firefox_bookmarks sources; their values are irrelevant to alignment.
func TestDisplaySeparatorAligned(t *testing.T) {
	defer withTermWidth(t, 80)()
	cases := []struct {
		glyph     string
		glyphCols int
		name      string
		desc      string
	}{
		{"›", 1, "Firefox", "Browse the web"},
		{"›", 1, "Site A", "Menu / Tools"},
		{"😄", 2, "grinning face", "smile, happy"},
	}
	const want = 80/2 - FzfChromeCols
	for _, c := range cases {
		disp := FormatDisplay(c.glyph, c.name, c.desc, NameColumn(c.glyphCols))
		plain := sgrRe.ReplaceAllString(disp, "")
		byteIdx := strings.IndexRune(plain, '·')
		if byteIdx < 0 {
			t.Fatalf("%s: display %q has no separator", c.name, disp)
		}
		// Rune index equals cell index for the ASCII name; the double-width
		// emoji glyph shifts the render one cell further right.
		cells := utf8.RuneCountInString(plain[:byteIdx])
		if c.glyphCols == 2 {
			cells++
		}
		if cells != want {
			t.Errorf("%s: separator at cell %d, want %d (%q)", c.name, cells, want, disp)
		}
	}
}

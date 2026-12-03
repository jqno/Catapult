package plugin

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const emojiTestFixture = `# group: Smileys & Emotion
# subgroup: face-smiling
1F600                                                  ; fully-qualified # 😀 E0.6 grinning face
1F603                                                  ; fully-qualified # 😃 E0.6 grinning face with big eyes
1F468 200D 1F469 200D 1F466                            ; fully-qualified # 👨‍👩‍👦 E11.0 family: man, woman, boy
1F600                                                  ; minimally-qualified # 😀 E0.6 grinning face
# skipped comment
`

const cldrFixture = `<?xml version="1.0"?>
<annotations>
<annotation cp="😀" type="tts">grinning face</annotation>
<annotation cp="😀">smile, happy, joy</annotation>
<annotation cp="👨‍👩‍👦" type="tts">family: man, woman, boy</annotation>
<annotation cp="👨‍👩‍👦">family, parents, child</annotation>
</annotations>`

func writeFixture(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseEmojiData(t *testing.T) {
	testPath := writeFixture(t, "emoji-test.txt", emojiTestFixture)
	cldrPath := writeFixture(t, "en.xml", cldrFixture)
	rows, err := parseEmojiData(testPath, cldrPath)
	if err != nil {
		t.Fatal(err)
	}
	// Three fully-qualified entries; the minimally-qualified duplicate is dropped.
	if len(rows) != 3 {
		t.Fatalf("got %d rows want 3: %+v", len(rows), rows)
	}
	byPayload := map[string]emojiRow{}
	for _, r := range rows {
		byPayload[r.payload] = r
	}
	g, ok := byPayload["1F600"]
	if !ok {
		t.Fatal("missing 1F600")
	}
	if g.name != "grinning face" {
		t.Errorf("name=%q want 'grinning face'", g.name)
	}
	if g.glyph != "😀" {
		t.Errorf("glyph=%q want 😀", g.glyph)
	}
	if g.keywords != "smile, happy, joy" {
		t.Errorf("keywords=%q want 'smile, happy, joy'", g.keywords)
	}
	// Multi-codepoint payload joined with '-' and glyph matches CLDR cp.
	fam, ok := byPayload["1F468-200D-1F469-200D-1F466"]
	if !ok {
		t.Fatal("missing family payload")
	}
	if fam.glyph != "👨\u200d👩\u200d👦" {
		t.Errorf("family glyph mismatch: %q", fam.glyph)
	}
}

func TestDecodePayloadToGlyph(t *testing.T) {
	cases := map[string]string{
		"1F600":                  "😀",
		"1F468-200D-1F469":       "👨\u200d👩",
		"0041-0042":              "AB",
	}
	for p, want := range cases {
		got, ok := decodePayloadToGlyph(p)
		if !ok || got != want {
			t.Errorf("decodePayload(%q)=%q ok=%v want %q", p, got, ok, want)
		}
	}
	if _, ok := decodePayloadToGlyph("nothex"); ok {
		t.Error("expected decode failure for non-hex")
	}
}

func TestEmojiCacheRoundTrip(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "catapult"))
	rows := []emojiRow{
		{payload: "1F600", glyph: "😀", name: "grinning face", keywords: "smile"},
		{payload: "1F603", glyph: "😃", name: "big eyes", keywords: "happy"},
	}
	key := "test-key"
	if err := writeEmojiCache(key, rows); err != nil {
		t.Fatal(err)
	}
	got, ok := readEmojiCache(key)
	if !ok {
		t.Fatal("cache miss")
	}
	if len(got) != len(rows) {
		t.Fatalf("got %d rows want %d", len(got), len(rows))
	}
	if got[0].name != "grinning face" {
		t.Errorf("first row name=%q", got[0].name)
	}
	// Stale key → miss.
	if _, ok := readEmojiCache("different-key"); ok {
		t.Error("expected cache miss on stale key")
	}
}

// TestRunCopiesViaWaylandClipboard: on Wayland the emoji is handed to wl-copy
// rather than OSC 52, since GNOME/VTE terminals ignore the escape sequence.
func TestRunCopiesViaWaylandClipboard(t *testing.T) {
	bin := t.TempDir()
	clip := filepath.Join(bin, "clipboard.txt")
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("cat not available")
	}
	script := "#!/bin/sh\nexec " + cat + " > " + clip + "\n"
	if err := os.WriteFile(filepath.Join(bin, "wl-copy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	t.Setenv("DISPLAY", "")

	// If a native helper runs, writeTTYFn must not be consulted.
	orig := writeTTYFn
	writeTTYFn = func(string) error { t.Error("OSC 52 used despite wl-copy on PATH"); return nil }
	defer func() { writeTTYFn = orig }()

	if err := NewEmoji().Run(context.Background(), "1F600"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(clip)
	if err != nil {
		t.Fatalf("wl-copy stub did not run: %v", err)
	}
	if string(got) != "😀" {
		t.Errorf("clipboard=%q want 😀", got)
	}
}

// TestRunFallsBackToOSC52: with no native helper available, the emoji is
// written as an OSC 52 sequence (the dependency-free path).
func TestRunFallsBackToOSC52(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no wl-copy/xclip/xsel
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")

	orig := writeTTYFn
	defer func() { writeTTYFn = orig }()
	var got string
	writeTTYFn = func(s string) error { got = s; return nil }

	if err := NewEmoji().Run(context.Background(), "1F600"); err != nil {
		t.Fatal(err)
	}
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("😀")) + "\x1b\\"
	if got != want {
		t.Errorf("osc=%q want %q", got, want)
	}
}

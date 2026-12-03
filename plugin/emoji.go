package plugin

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"catapult/core"
)

// Emoji serves emoji from Fedora's unicode-emoji + cldr-emoji-annotation
// packages (§7.2). On miss it fails this source only, logging both package names.
type Emoji struct{}

func NewEmoji() *Emoji { return &Emoji{} }

func (e *Emoji) ID() string { return "emoji" }

type emojiRow struct {
	payload  string // codepoint sequence, e.g. "1F600" or "1F468-200D-1F469"
	glyph    string
	name     string
	keywords string
}

func (e *Emoji) Stream(ctx context.Context, emit func(core.Item) error) error {
	sl := core.SourceLog(e.ID())
	rows, err := loadEmoji()
	if err != nil {
		sl.Errorf("load: %v (needs unicode-emoji and cldr-emoji-annotation)", err)
		return nil // never abort the launch
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })

	// Emoji glyphs render double-width, so the name column is one narrower to
	// keep the "·" separator on the same terminal column as every other source.
	w := core.NameColumn(2)
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		disp := core.FormatDisplay(r.glyph, r.name, r.keywords, w)
		if err := emit(core.Item{Source: e.ID(), Display: disp, Payload: r.payload}); err != nil {
			return err
		}
	}
	return nil
}

func (e *Emoji) Run(ctx context.Context, payload string) error {
	glyph, ok := decodePayloadToGlyph(payload)
	if !ok {
		return core.LogErr(core.SourceLog(e.ID()), "copy", "bad payload: "+payload)
	}
	copyToClipboard(core.SourceLog(e.ID()), glyph)
	return nil
}

// clipboardCandidates lists native clipboard helpers to try, in preference
// order, based on the session. wl-copy is the Wayland-native path; xclip and
// xsel cover X11. These are optional best-effort helpers, like notify-send:
// when none is installed we still fall back to OSC 52.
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

// copyToClipboard writes text to the system clipboard. A native helper is
// preferred when one is on PATH because some terminals do not honour OSC 52
// (GNOME Terminal/VTE among them), which silently loses the copy. OSC 52 to
// /dev/tty is the dependency-free fallback (kitty, foot and friends).
func copyToClipboard(sl *core.Logger, text string) {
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

// ---------- payload/glyph helpers ----------

// decodePayloadToGlyph turns "1F600" or "1F468-200D-1F469" into its UTF-8 string.
func decodePayloadToGlyph(payload string) (string, bool) {
	var b strings.Builder
	for _, hex := range strings.Split(payload, "-") {
		cp, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return "", false
		}
		b.WriteRune(rune(cp))
	}
	return b.String(), true
}

// writeTTYFn writes a terminal escape sequence to the controlling tty. It is a
// var so tests can capture the OSC 52 fallback without a real terminal.
var writeTTYFn = writeToTTY

func writeToTTY(s string) error {
	f, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(s)
	return err
}

// ---------- data loading + cache ----------

// Candidate paths (S2): Fedora package layouts. emoji-test.txt lives in
// unicode-emoji; CLDR annotations in cldr-emoji-annotation.
func emojiTestPath() string {
	for _, p := range []string{
		"/usr/share/unicode/emoji/emoji-test.txt",
		"/usr/share/unicode/emoji-test.txt",
	} {
		if core.FileExists(p) {
			return p
		}
	}
	// Glob fallback for package-versioned dirs.
	m, _ := filepath.Glob("/usr/share/unicode/emoji*/emoji-test.txt")
	if len(m) > 0 {
		return m[0]
	}
	return ""
}

func cldrPath(locale string) string {
	candidates := []string{
		filepath.Join("/usr/share/unicode/cldr/common/annotations", locale+".xml"),
		filepath.Join("/usr/share/unicode/cldr/common/annotations", "en.xml"),
	}
	for _, p := range candidates {
		if core.FileExists(p) {
			return p
		}
	}
	return ""
}

func loadEmoji() ([]emojiRow, error) {
	testPath := emojiTestPath()
	cldrPath := cldrPath(core.Cfg.String("emoji.locale", "en"))
	if testPath == "" || cldrPath == "" {
		return nil, fmt.Errorf("missing data files (test=%q cldr=%q)", testPath, cldrPath)
	}

	key := emojiCacheKey(testPath, cldrPath)
	if cached, ok := readEmojiCache(key); ok {
		return cached, nil
	}
	rows, err := parseEmojiData(testPath, cldrPath)
	if err != nil {
		return nil, err
	}
	_ = writeEmojiCache(key, rows)
	return rows, nil
}

func emojiCacheKey(paths ...string) string {
	var b strings.Builder
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "%s|%d|%d\n", p, fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}

func emojiCacheFile() string { return filepath.Join(core.CacheRoot(), "emoji.tsv") }

func readEmojiCache(key string) ([]emojiRow, bool) {
	data, err := os.ReadFile(emojiCacheFile())
	if err != nil {
		return nil, false
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "#") {
		return nil, false
	}
	if strings.TrimPrefix(lines[0], "#") != key {
		return nil, false
	}
	var rows []emojiRow
	for _, l := range lines[1:] {
		if l == "" {
			continue
		}
		f := strings.SplitN(l, "\t", 4)
		if len(f) < 4 {
			continue
		}
		rows = append(rows, emojiRow{payload: f[0], glyph: f[1], name: f[2], keywords: f[3]})
	}
	return rows, true
}

func writeEmojiCache(key string, rows []emojiRow) error {
	if err := os.MkdirAll(filepath.Dir(emojiCacheFile()), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("#" + key + "\n")
	for _, r := range rows {
		// Sanitize: names/keywords carry no tabs or newlines by spec, but be safe.
		b.WriteString(strings.ReplaceAll(r.payload, "\t", " "))
		b.WriteByte('\t')
		b.WriteString(strings.ReplaceAll(r.glyph, "\t", " "))
		b.WriteByte('\t')
		b.WriteString(strings.ReplaceAll(r.name, "\t", " "))
		b.WriteByte('\t')
		b.WriteString(strings.ReplaceAll(r.keywords, "\t", " "))
		b.WriteByte('\n')
	}
	return os.WriteFile(emojiCacheFile(), []byte(b.String()), 0o644)
}

// ---------- parsing ----------

var emojiLineRe = regexp.MustCompile(`^([0-9A-Fa-f ]+?)\s*;\s*(\S+)\s*#\s*\S+\s+(.*)$`)

func parseEmojiData(testPath, cldrPath string) ([]emojiRow, error) {
	kws, err := parseCldrKeywords(cldrPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(testPath)
	if err != nil {
		return nil, err
	}
	var rows []emojiRow
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := emojiLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if m[2] != "fully-qualified" {
			continue
		}
		cps := strings.Fields(m[1])
		var hex []string
		var b strings.Builder
		for _, h := range cps {
			cp, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				hex = nil
				break
			}
			hex = append(hex, strings.ToUpper(h))
			b.WriteRune(rune(cp))
		}
		if hex == nil {
			continue
		}
		glyph := b.String()
		// Strip the leading version token (e.g. "E0.6", "E11.0") from the name.
		name := strings.TrimSpace(m[3])
		if sp := strings.IndexByte(name, ' '); sp > 0 {
			first := name[:sp]
			if len(first) >= 2 && first[0] == 'E' && first[1] >= '0' && first[1] <= '9' {
				name = strings.TrimSpace(name[sp+1:])
			}
		}
		// CLDR keywords keyed by glyph; fall back to empty.
		k := kws[glyph]
		rows = append(rows, emojiRow{
			payload:  strings.Join(hex, "-"),
			glyph:    glyph,
			name:     name,
			keywords: k,
		})
	}
	return rows, nil
}

type cldrAnnotation struct {
	Cp   string `xml:"cp,attr"`
	Type string `xml:"type,attr"`
	Val  string `xml:",chardata"`
}

// parseCldrKeywords returns glyph → comma-joined keywords. type="tts" (the
// name) is skipped since names come from emoji-test.
func parseCldrKeywords(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := xml.NewDecoder(f)
	kws := map[string]string{}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "annotation" {
			continue
		}
		var a cldrAnnotation
		if err := dec.DecodeElement(&a, &se); err != nil {
			continue
		}
		if a.Cp == "" || a.Type == "tts" {
			continue
		}
		val := strings.TrimSpace(a.Val)
		if val == "" {
			continue
		}
		// Merge multiple non-tts annotations for the same cp.
		if existing, ok := kws[a.Cp]; ok {
			kws[a.Cp] = existing + ", " + val
		} else {
			kws[a.Cp] = val
		}
	}
	return kws, nil
}

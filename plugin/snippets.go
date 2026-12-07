package plugin

import (
	"context"
	"sort"

	"catapult/core"
)

// Snippets serves text snippets defined by hand in the config file, one per
// `snippets.<label> = <value>` line. The label is the name shown on the left;
// the value is the text shown dimmed on the right and copied to the clipboard
// when the row is chosen.
//
// There is no external state and no cache: the values are already in memory, so
// Stream is pure and instant.
type Snippets struct{}

func NewSnippets() *Snippets { return &Snippets{} }

func (s *Snippets) ID() string { return "snippets" }

// snippetGlyph is the Nerd Font "note" icon 󱦹 (U+F19B9, single-width), tinted
// green.
var snippetGlyph = core.Color("\U000F19B9", 0x1C, 0xAF, 0x55)

// snippet is one config-defined row.
type snippet struct {
	label string // config key suffix; the name shown left
	value string // the text shown dimmed right and copied on selection
}

// loadSnippets reads every `snippets.<label>` key. Entries with an empty label
// or value are skipped (an empty value has nothing to copy). The bare
// `snippets.enabled` toggle is excluded: its suffix "enabled" is the only
// reserved label.
func loadSnippets() []snippet {
	entries := core.Cfg.Prefix("snippets.")
	out := make([]snippet, 0, len(entries))
	for label, value := range entries {
		if label == "enabled" || label == "" || value == "" {
			continue
		}
		out = append(out, snippet{label: label, value: value})
	}
	// Deterministic order: by label, then by value as a tie-break.
	sort.Slice(out, func(i, j int) bool {
		if out[i].label != out[j].label {
			return out[i].label < out[j].label
		}
		return out[i].value < out[j].value
	})
	return out
}

func (s *Snippets) Stream(ctx context.Context, emit func(core.Item) error) error {
	rows := loadSnippets()

	w := core.NameColumn(2)
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The label is the name (left); the value is the dimmed description
		// (right), which is also what the user searches on.
		disp := core.FormatDisplay(core.IconGlyph(snippetGlyph, 1), r.label, core.Sanitize(r.value), w)
		if err := emit(core.Item{Source: s.ID(), Display: disp, Payload: encodeURL(r.value)}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Snippets) Run(ctx context.Context, payload string) error {
	core.CopyToClipboard(core.SourceLog(s.ID()), decodeURL(payload))
	return nil
}

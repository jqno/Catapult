package plugin

import (
	"context"
	"testing"

	"catapult/core"
)

// withTermWidth pins the terminal width for a test and returns a restore func.
func withTermWidth(t *testing.T, cols int) func() {
	t.Helper()
	orig := core.TermWidthFn
	core.TermWidthFn = func() int { return cols }
	return func() { core.TermWidthFn = orig }
}

// streamRowsSilent runs Stream without surfacing source-load errors (sources
// log and return nil on failure per §D7).
func streamRowsSilent(t *testing.T, s core.Source) []core.Item {
	t.Helper()
	var rows []core.Item
	if err := s.Stream(context.Background(), func(it core.Item) error {
		rows = append(rows, it)
		return nil
	}); err != nil {
		t.Fatalf("Stream %s: %v", s.ID(), err)
	}
	return rows
}

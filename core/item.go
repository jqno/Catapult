package core

import (
	"context"
	"fmt"
	"io"
	"regexp"
)

// Item is one row in the launcher list. Payload must match PayloadCharset,
// which keeps tabs and newlines out of the tab-delimited row.
type Item struct {
	Source  string // source ID
	Display string // pre-formatted, ANSI allowed, tabs/newlines stripped
	Payload string // charset-safe token; decoded by the owning source
}

// PayloadCharset restricts Item.Payload. Enforced by EmitRow.
const PayloadCharset = "^[A-Za-z0-9._%:+-]+$"

// PayloadRe is the compiled PayloadCharset, shared with the contract test.
var PayloadRe = regexp.MustCompile(PayloadCharset)

// Source emits rows independently and runs its own action in-process.
type Source interface {
	ID() string
	Stream(ctx context.Context, emit func(Item) error) error // sorts internally before emitting
	Run(ctx context.Context, payload string) error
}

// EmitRow validates the payload charset and writes one tab-delimited row. A
// malformed payload is a source bug: logged and skipped, never sanitised.
func EmitRow(w io.Writer, it Item) error {
	if !PayloadRe.MatchString(it.Payload) {
		LogErrorf("source %s: payload %q violates charset %s; row dropped", it.Source, it.Payload, PayloadCharset)
		return nil
	}
	_, err := fmt.Fprintf(w, "%s\t%s\t%s\n", it.Source, it.Display, it.Payload)
	return err
}

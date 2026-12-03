package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"catapult/core"
)

// runBench measures the §13 targets. Sources that need external state (Firefox
// profile, emoji packages) degrade gracefully and report "n/a".
func runBench() error {
	enabled := buildRegistry()
	for _, s := range enabled {
		t0 := time.Now()
		var n int
		if err := s.Stream(context.Background(), func(core.Item) error { n++; return nil }); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", s.ID(), err)
			continue
		}
		fmt.Printf("%-12s %6d rows  %8.2f ms\n", s.ID(), n, float64(time.Since(t0).Microseconds())/1000)
	}
	return nil
}

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"
)

// BenchmarkHook measures what an agent waits for: the start of the hook
// command, its question to the edge, and its answer.
func BenchmarkHook(b *testing.B) {
	running, stopped := newMachine(b), newMachine(b)
	running.run(b, io.Discard)
	measure := func(name string, m machine, events ...string) {
		b.Run(name, func(b *testing.B) {
			var took []time.Duration
			for i := range b.N + 10 {
				start := time.Now()
				for _, event := range events {
					changes := command(fmt.Sprintf("cat notes%d.txt", i))
					hook := m.command(context.Background(), "hook", "claude_code")
					hook.Stdin = bytes.NewReader(message(b, event, changes))
					if out, err := hook.CombinedOutput(); err != nil || m.files == running.files && len(out) > 0 {
						b.Fatalf("%s, %v", out, err)
					}
				}
				if i >= 10 { // the first ones are slower
					took = append(took, time.Since(start))
				}
			}
			slices.Sort(took)
			at := func(share float64) float64 {
				return float64(took[int(share*float64(len(took)-1))].Microseconds()) / 1000
			}
			b.ReportMetric(at(0.5), "ms-half")
			b.ReportMetric(at(0.95), "ms-95%")
			b.ReportMetric(at(0.99), "ms-99%")
			b.ReportMetric(0, "ns/op")
		})
	}
	measure("before", running, "pre_bash")
	measure("after", running, "post_bash")
	measure("one-tool-call", running, "pre_bash", "post_bash")
	measure("before-without-the-edge", stopped, "pre_bash")
}

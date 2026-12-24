// Package interrupt turns Ctrl+C into a cancelled context, except while an
// interactive program such as a text editor runs in the foreground.
//
// The terminal sends Ctrl+C to every process in the foreground group: to the
// editor and to dexter. Editors use Ctrl+C themselves (vim cancels a pending
// command with it), so while one runs dexter must not treat it as "cancel".
package interrupt

import (
	"context"
	"os"
	"os/signal"
	"sync/atomic"
)

var paused atomic.Int32

// Context returns a context cancelled by Ctrl+C, unless it arrives during
// Paused. Call stop to release the signal handler.
func Context(parent context.Context) (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancel(parent)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	go func() {
		for {
			select {
			case <-ch:
				if paused.Load() == 0 {
					cancel()
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return ctx, func() {
		signal.Stop(ch)
		cancel()
	}
}

// Paused runs fn while Ctrl+C does not cancel the context.
func Paused(fn func() error) error {
	paused.Add(1)
	defer paused.Add(-1)
	return fn()
}

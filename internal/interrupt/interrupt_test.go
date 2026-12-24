package interrupt

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestCtrlCIsIgnoredWhilePaused(t *testing.T) {
	ctx, stop := Context(context.Background())
	defer stop()

	_ = Paused(func() error {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		time.Sleep(100 * time.Millisecond)
		return nil
	})
	if ctx.Err() != nil {
		t.Fatal("Ctrl+C while paused cancelled the context")
	}

	_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Ctrl+C did not cancel the context")
	}
}

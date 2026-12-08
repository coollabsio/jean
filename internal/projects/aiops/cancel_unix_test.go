//go:build unix

package aiops

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

// Cancelling a review kills only the CLI. A child that holds its output pipes
// must not block the cancel.
func TestCancelledReviewDoesNotWaitForAChildHoldingThePipes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := commandWithContext(ctx, exec.Command("sh", "-c", "sleep 30 & wait"))
	done := make(chan procResult, 1)
	go func() {
		res, _ := runProcess(cmd, "")
		done <- res
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case res := <-done:
		if res.ok {
			t.Fatalf("a cancelled review must not be ok: %+v", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel hung on a pipe held by the CLI's child")
	}
}

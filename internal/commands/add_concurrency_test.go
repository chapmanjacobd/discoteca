package commands

import (
	"context"
	"testing"
)

func TestMonitorConcurrencyCancellationDoesNotCloseCompletionSignal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	monitorDone := make(chan struct{})
	(&AddCmd{}).monitorConcurrency(ctx, &processState{}, func() {}, monitorDone)

	select {
	case <-monitorDone:
		t.Fatal("monitor closed completion signal")
	default:
	}
}

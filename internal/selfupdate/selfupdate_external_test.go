package selfupdate_test

import (
	"context"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/selfupdate"
)

func TestMaybeUpdateReturnsFalseWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if selfupdate.MaybeUpdate(ctx) {
		t.Fatal("MaybeUpdate returned true for a canceled context")
	}
}

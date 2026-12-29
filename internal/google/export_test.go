package google

import (
	"context"
	"time"
)

// NoPauses lets tests try again at once.
func NoPauses(a *Account) {
	a.pause = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
}

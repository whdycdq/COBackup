//go:build !linux

package scheduler

import (
	"context"
	"time"
)

func waitUntilRealtime(ctx context.Context, target time.Time, wakeupCh <-chan struct{}) {
	waitDur := time.Until(target)
	if waitDur <= 0 {
		return
	}
	timer := time.NewTimer(waitDur)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-wakeupCh:
	case <-timer.C:
	}
}

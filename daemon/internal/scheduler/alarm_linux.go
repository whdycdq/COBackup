//go:build linux

package scheduler

import (
	"context"
	"syscall"
	"time"
	"unsafe"
)

const (
	clockRealtime      = 0
	clockRealtimeAlarm = 8 // Linux CLOCK_REALTIME_ALARM: wakes SoC out of suspend-to-RAM
	tfdCloexec         = 0x80000
	tfdTimerAbstime    = 1
)

type itimerspec struct {
	Interval syscall.Timespec
	Value    syscall.Timespec
}

// waitUntilRealtime blocks until target (or wakeupCh / ctx cancellation) using
// Linux CLOCK_REALTIME_ALARM timerfd so Android deep sleep / suspend-to-RAM
// still wakes up backupd right on schedule.
func waitUntilRealtime(ctx context.Context, target time.Time, wakeupCh <-chan struct{}) {
	waitDur := time.Until(target)
	if waitDur <= 0 {
		return
	}

	// Try CLOCK_REALTIME_ALARM first (requires CAP_WAKE_ALARM / uid=0); fallback to CLOCK_REALTIME
	fd, _, errno := syscall.Syscall(syscall.SYS_TIMERFD_CREATE, uintptr(clockRealtimeAlarm), uintptr(tfdCloexec), 0)
	if errno != 0 {
		fd, _, errno = syscall.Syscall(syscall.SYS_TIMERFD_CREATE, uintptr(clockRealtime), uintptr(tfdCloexec), 0)
		if errno != 0 {
			// Final fallback: regular Go timer
			timer := time.NewTimer(waitDur)
			defer timer.Stop()
			select {
			case <-ctx.Done():
			case <-wakeupCh:
			case <-timer.C:
			}
			return
		}
	}
	tfd := int(fd)
	defer syscall.Close(tfd)

	spec := itimerspec{
		Value: syscall.Timespec{
			Sec:  target.Unix(),
			Nsec: int64(target.Nanosecond()),
		},
	}
	_, _, errno = syscall.Syscall6(
		syscall.SYS_TIMERFD_SETTIME,
		uintptr(tfd),
		uintptr(tfdTimerAbstime),
		uintptr(unsafe.Pointer(&spec)),
		0, 0, 0,
	)
	if errno != 0 {
		timer := time.NewTimer(waitDur)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-wakeupCh:
		case <-timer.C:
		}
		return
	}

	done := make(chan struct{})
	go func() {
		var buf [8]byte
		_, _ = syscall.Read(tfd, buf[:])
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		// Disarm & close fd to unblock reader goroutine cleanly
		var zero itimerspec
		_, _, _ = syscall.Syscall6(syscall.SYS_TIMERFD_SETTIME, uintptr(tfd), 0, uintptr(unsafe.Pointer(&zero)), 0, 0, 0)
	case <-wakeupCh:
		var zero itimerspec
		_, _, _ = syscall.Syscall6(syscall.SYS_TIMERFD_SETTIME, uintptr(tfd), 0, uintptr(unsafe.Pointer(&zero)), 0, 0, 0)
	}
}

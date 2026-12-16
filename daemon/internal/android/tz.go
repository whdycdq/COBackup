package android

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // Embed full IANA timezone database for Android static builds
)

var (
	tzMu         sync.RWMutex
	lastTZName   string
)

// SyncSystemTimezone reads Android's persist.sys.timezone (e.g. "Asia/Shanghai")
// and sets time.Local using Go's embedded tzdata, falling back to `date +%z` offset if needed.
func SyncSystemTimezone(ctx context.Context) string {
	tzProp, _, err := RunOutput(ctx, 3*time.Second, false, "getprop", "persist.sys.timezone")
	tzName := strings.TrimSpace(tzProp)
	if err == nil && tzName != "" {
		tzMu.RLock()
		unchanged := tzName == lastTZName
		tzMu.RUnlock()
		if unchanged {
			return tzName
		}
		if loc, lerr := time.LoadLocation(tzName); lerr == nil {
			time.Local = loc
			tzMu.Lock()
			lastTZName = tzName
			tzMu.Unlock()
			return tzName
		}
	}

	// Fallback: parse numeric offset from `date +%z` (e.g. "+0800" or "-0500")
	offOut, _, err := RunOutput(ctx, 3*time.Second, false, "date", "+%z")
	offStr := strings.TrimSpace(offOut)
	if err == nil && len(offStr) == 5 && (offStr[0] == '+' || offStr[0] == '-') {
		hrs, e1 := strconv.Atoi(offStr[1:3])
		mins, e2 := strconv.Atoi(offStr[3:5])
		if e1 == nil && e2 == nil {
			secs := hrs*3600 + mins*60
			if offStr[0] == '-' {
				secs = -secs
			}
			label := "UTC" + offStr
			time.Local = time.FixedZone(label, secs)
			tzMu.Lock()
			lastTZName = label
			tzMu.Unlock()
			return label
		}
	}

	return time.Local.String()
}

func CurrentTimezone() string {
	tzMu.RLock()
	defer tzMu.RUnlock()
	if lastTZName != "" {
		return lastTZName
	}
	return time.Local.String()
}

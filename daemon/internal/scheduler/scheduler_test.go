package scheduler

import (
	"testing"
	"time"
	_ "time/tzdata"

	"cobackup/daemon/internal/model"
)

func TestSchedulerOccurrencesLocalTZ(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	sc := model.Schedule{
		ID:      "sch_1",
		Enabled: true,
		Hour:    3,
		Minute:  30,
	}

	// 1. At 03:32 CST, mostRecentOccurrence must be today 03:30 CST (within 15m grace window!)
	now := time.Date(2026, 12, 17, 3, 32, 0, 0, loc)
	due, ok := mostRecentOccurrence(sc, now)
	if !ok {
		t.Fatalf("expected occurrence")
	}
	if due.Hour() != 3 || due.Minute() != 30 || due.Day() != 17 {
		t.Fatalf("unexpected due time: %v", due)
	}
	if now.Sub(due) != 2*time.Minute {
		t.Fatalf("expected age 2m, got %v", now.Sub(due))
	}

	// 2. Next occurrence at 03:32 CST must be tomorrow 03:30 CST
	nxt, ok := nextOccurrence(sc, now)
	if !ok || nxt.Day() != 18 || nxt.Hour() != 3 || nxt.Minute() != 30 {
		t.Fatalf("unexpected next occurrence: %v (ok=%v)", nxt, ok)
	}

	// 3. Midnight boundary: schedule at 23:55, now is 00:05 next day -> age = 10m (caught by grace window!)
	lateSc := model.Schedule{ID: "sch_2", Enabled: true, Hour: 23, Minute: 55}
	afterMidnight := time.Date(2026, 12, 17, 0, 5, 0, 0, loc)
	due2, ok2 := mostRecentOccurrence(lateSc, afterMidnight)
	if !ok2 || afterMidnight.Sub(due2) != 10*time.Minute {
		t.Fatalf("expected 10m age across midnight, got due=%v ok=%v", due2, ok2)
	}
}

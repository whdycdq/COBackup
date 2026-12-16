package scheduler

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"cobackup/daemon/internal/android"
	"cobackup/daemon/internal/engine"
	"cobackup/daemon/internal/model"
	"cobackup/daemon/internal/store"
)

const missedGraceWindow = 15 * time.Minute

// Scheduler runs recurring backup schedules aligned to Android's system local timezone
// and uses CLOCK_REALTIME_ALARM timerfd on Linux/Android so jobs fire reliably even
// when the device is in deep sleep (Doze / suspend-to-RAM).
type Scheduler struct {
	store  *store.Store
	engine *engine.Engine

	mu        sync.Mutex
	firedSlot map[string]string // scheduleID -> "YYYY-MM-DD HH:MM"
	ctx       context.Context
	cancel    context.CancelFunc
	wakeupCh  chan struct{}
}

func New(st *store.Store, eng *engine.Engine) *Scheduler {
	ctx, cancel := context.WithCancel(context.Background())
	return &Scheduler{
		store:     st,
		engine:    eng,
		firedSlot: make(map[string]string),
		ctx:       ctx,
		cancel:    cancel,
		wakeupCh:  make(chan struct{}, 1),
	}
}

func (s *Scheduler) Start() {
	go s.loop()
}

func (s *Scheduler) Stop() {
	s.cancel()
}

// NotifyChanged wakes the scheduler loop immediately so newly created/edited schedules
// recompute their next RTC wakeup alarm without waiting.
func (s *Scheduler) NotifyChanged() {
	select {
	case s.wakeupCh <- struct{}{}:
	default:
	}
}

func (s *Scheduler) loop() {
	for {
		if s.ctx.Err() != nil {
			return
		}
		// Keep time.Local synced with Android persist.sys.timezone
		android.SyncSystemTimezone(s.ctx)

		now := time.Now()
		nextWake := s.evaluateAndNextWake(now)

		// Cap individual sleep at 5 minutes so timezone changes or wall-clock NTP jumps are caught quickly,
		// while still waking up on exact second via CLOCK_REALTIME_ALARM if a schedule is sooner.
		maxWake := now.Add(5 * time.Minute)
		if nextWake.IsZero() || nextWake.After(maxWake) {
			nextWake = maxWake
		}
		if nextWake.Before(now.Add(2 * time.Second)) {
			nextWake = now.Add(2 * time.Second)
		}

		waitUntilRealtime(s.ctx, nextWake, s.wakeupCh)
	}
}

func (s *Scheduler) evaluateAndNextWake(now time.Time) time.Time {
	schedules, err := s.store.ListSchedules()
	if err != nil || len(schedules) == 0 {
		return time.Time{}
	}

	var earliest time.Time
	for _, sc := range schedules {
		if !sc.Enabled {
			continue
		}

		// Check if scheduled occurrence today (or just before midnight) falls inside [now - 15m, now]
		if dueTime, ok := mostRecentOccurrence(sc, now); ok {
			age := now.Sub(dueTime)
			if age >= 0 && age <= missedGraceWindow {
				slot := dueTime.Format("2006-01-02 15:04")
				if !s.alreadyFired(sc, slot) {
					s.markFired(sc.ID, slot)
					log.Printf("[scheduler] firing schedule %s (%s) for local slot %s (now=%s, tz=%s)",
						sc.ID, sc.Name, slot, now.Format(time.RFC3339), android.CurrentTimezone())
					go s.TriggerSchedule(sc.ID, false)
				}
			}
		}

		if nxt, ok := nextOccurrence(sc, now); ok {
			if earliest.IsZero() || nxt.Before(earliest) {
				earliest = nxt
			}
		}
	}
	return earliest
}

func (s *Scheduler) alreadyFired(sc model.Schedule, slot string) bool {
	s.mu.Lock()
	if s.firedSlot[sc.ID] == slot {
		s.mu.Unlock()
		return true
	}
	s.mu.Unlock()

	// Also check persisted LastRunAt so daemon restarts within the 15m window won't double-fire
	if sc.LastRunAt != nil {
		lastLocal := sc.LastRunAt.In(time.Local)
		if slotTime, err := time.ParseInLocation("2006-01-02 15:04", slot, time.Local); err == nil {
			if !lastLocal.Before(slotTime) {
				return true
			}
		}
	}
	return false
}

func (s *Scheduler) markFired(id, slot string) {
	s.mu.Lock()
	s.firedSlot[id] = slot
	s.mu.Unlock()
}

// mostRecentOccurrence returns the latest scheduled wall-clock occurrence <= now (checking today and yesterday).
func mostRecentOccurrence(sc model.Schedule, now time.Time) (time.Time, bool) {
	loc := now.Location()
	for dayOffset := 0; dayOffset >= -1; dayOffset-- {
		d := now.AddDate(0, 0, dayOffset)
		cand := time.Date(d.Year(), d.Month(), d.Day(), sc.Hour, sc.Minute, 0, 0, loc)
		if cand.After(now) {
			continue
		}
		if len(sc.DaysOfWeek) > 0 && !containsInt(sc.DaysOfWeek, int(cand.Weekday())) {
			continue
		}
		return cand, true
	}
	return time.Time{}, false
}

// nextOccurrence returns the earliest strictly future scheduled occurrence > now.
func nextOccurrence(sc model.Schedule, now time.Time) (time.Time, bool) {
	loc := now.Location()
	for dayOffset := 0; dayOffset <= 7; dayOffset++ {
		d := now.AddDate(0, 0, dayOffset)
		cand := time.Date(d.Year(), d.Month(), d.Day(), sc.Hour, sc.Minute, 0, 0, loc)
		if !cand.After(now) {
			continue
		}
		if len(sc.DaysOfWeek) > 0 && !containsInt(sc.DaysOfWeek, int(cand.Weekday())) {
			continue
		}
		return cand, true
	}
	return time.Time{}, false
}

// TriggerSchedule evaluates gates (unless force=true) and submits a backup job for the schedule.
func (s *Scheduler) TriggerSchedule(scheduleID string, force bool) (string, error) {
	sc, err := s.store.GetSchedule(scheduleID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cfg := s.store.GetConfig()
	now := time.Now()

	if !force {
		if s.engine.IsBusy() {
			s.recordOutcome(sc, now, "skipped", "已有任务正在运行")
			return "", fmt.Errorf("engine busy")
		}
		dev := android.GetDeviceStatus(ctx, cfg.DefaultUserID)
		if !dev.CEUnlocked {
			s.recordOutcome(sc, now, "deferred", "设备重启后尚未首次解锁 CE 分区")
			return "", fmt.Errorf("CE not unlocked")
		}
		if sc.RequireWifi && !dev.WifiConnected {
			s.recordOutcome(sc, now, "skipped", "未连接 Wi-Fi")
			return "", fmt.Errorf("wifi required")
		}
		if len(sc.AllowedSSIDs) > 0 && !matchSSID(dev.WifiSSID, sc.AllowedSSIDs) {
			s.recordOutcome(sc, now, "skipped", fmt.Sprintf("当前 Wi-Fi (%s) 不在允许列表中", dev.WifiSSID))
			return "", fmt.Errorf("ssid mismatch")
		}
		if sc.RequireCharging && !dev.Charging {
			s.recordOutcome(sc, now, "skipped", "当前未在充电")
			return "", fmt.Errorf("charging required")
		}
		if sc.MinBattery > 0 && dev.BatteryLevel < sc.MinBattery {
			s.recordOutcome(sc, now, "skipped", fmt.Sprintf("当前电量 %d%% 低于设定阈值 %d%%", dev.BatteryLevel, sc.MinBattery))
			return "", fmt.Errorf("battery below threshold")
		}
	}

	pkgs, err := s.resolvePackages(ctx, sc, cfg.DefaultUserID)
	if err != nil {
		s.recordOutcome(sc, now, "failed", err.Error())
		return "", err
	}
	if len(pkgs) == 0 {
		s.recordOutcome(sc, now, "skipped", "没有符合条件的应用可备份")
		return "", fmt.Errorf("no packages matched")
	}

	exclCache := sc.ExcludeCache
	opID, err := s.engine.StartBackup(model.BackupRequest{
		RepoID:          sc.RepoID,
		Packages:        pkgs,
		IncludeAPK:      sc.IncludeAPK,
		IncludeExternal: sc.IncludeExternal,
		ExcludeCache:    &exclCache,
		KeepLast:        sc.KeepLast,
		AutoPrune:       sc.AutoPrune,
		Trigger:         "schedule:" + sc.ID,
	})
	if err != nil {
		s.recordOutcome(sc, now, "failed", err.Error())
		return "", err
	}
	s.recordOutcome(sc, now, "started", fmt.Sprintf("已启动任务 %s（%d 个应用）", opID, len(pkgs)))
	log.Printf("[scheduler] started schedule %s (%s) -> job %s (%d apps)", sc.ID, sc.Name, opID, len(pkgs))
	return opID, nil
}

func (s *Scheduler) resolvePackages(ctx context.Context, sc model.Schedule, userID int) ([]string, error) {
	switch sc.Scope {
	case "include":
		return sc.Packages, nil
	case "exclude":
		all, err := android.ListUserPackages(ctx, userID)
		if err != nil {
			return nil, err
		}
		excl := make(map[string]bool, len(sc.Packages))
		for _, p := range sc.Packages {
			excl[p] = true
		}
		out := make([]string, 0, len(all))
		for _, p := range all {
			if !excl[p] {
				out = append(out, p)
			}
		}
		return out, nil
	default: // "all_user"
		return android.ListUserPackages(ctx, userID)
	}
}

func (s *Scheduler) recordOutcome(sc model.Schedule, at time.Time, status, msg string) {
	sc.LastRunAt = &at
	sc.LastStatus = status
	sc.LastMessage = msg
	_ = s.store.UpsertSchedule(sc)
}

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func matchSSID(current string, allowed []string) bool {
	if current == "" {
		return false
	}
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(current)) {
			return true
		}
	}
	return false
}

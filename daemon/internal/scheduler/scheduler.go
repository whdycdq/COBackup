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

// Scheduler checks configured recurring backup schedules every 30 seconds and enforces
// CE unlock, Wi-Fi, SSID, charging, and minimum battery gates before starting jobs.
type Scheduler struct {
	store  *store.Store
	engine *engine.Engine

	mu        sync.Mutex
	firedSlot map[string]string // scheduleID -> "YYYY-MM-DD HH:MM"
	stopCh    chan struct{}
}

func New(st *store.Store, eng *engine.Engine) *Scheduler {
	return &Scheduler{
		store:     st,
		engine:    eng,
		firedSlot: make(map[string]string),
		stopCh:    make(chan struct{}),
	}
}

func (s *Scheduler) Start() {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case now := <-ticker.C:
				s.tick(now)
			}
		}
	}()
}

func (s *Scheduler) Stop() {
	select {
	case <-s.stopCh:
	default:
		close(s.stopCh)
	}
}

func (s *Scheduler) tick(now time.Time) {
	schedules, err := s.store.ListSchedules()
	if err != nil || len(schedules) == 0 {
		return
	}
	slot := now.Format("2006-01-02 15:04")
	dow := int(now.Weekday()) // 0=Sun..6=Sat

	for _, sc := range schedules {
		if !sc.Enabled {
			continue
		}
		if sc.Hour != now.Hour() || sc.Minute != now.Minute() {
			continue
		}
		if len(sc.DaysOfWeek) > 0 && !containsInt(sc.DaysOfWeek, dow) {
			continue
		}
		s.mu.Lock()
		already := s.firedSlot[sc.ID] == slot
		if !already {
			s.firedSlot[sc.ID] = slot
		}
		s.mu.Unlock()
		if already {
			continue
		}

		go s.TriggerSchedule(sc.ID, false)
	}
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

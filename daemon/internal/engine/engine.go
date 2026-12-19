package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cobackup/daemon/internal/android"
	"cobackup/daemon/internal/dbdelta"
	"cobackup/daemon/internal/model"
	"cobackup/daemon/internal/restic"
	"cobackup/daemon/internal/store"
)

var ErrJobAlreadyRunning = errors.New("another backup/restore job is already running")

// Engine coordinates serialized backup and restore jobs with WakeLock protection and SSE progress streaming.
type Engine struct {
	store    *store.Store
	restic   *restic.Client
	wakeLock *android.WakeLock

	mu          sync.RWMutex
	activeJob   *model.JobState
	activeCancel context.CancelFunc
	lastJob     *model.JobState

	subMu sync.Mutex
	subs  map[chan model.SSEEvent]struct{}
}

func New(st *store.Store, rc *restic.Client, wl *android.WakeLock) *Engine {
	return &Engine{
		store:    st,
		restic:   rc,
		wakeLock: wl,
		subs:     make(map[chan model.SSEEvent]struct{}),
	}
}

func (e *Engine) Subscribe() (chan model.SSEEvent, func()) {
	ch := make(chan model.SSEEvent, 64)
	e.subMu.Lock()
	e.subs[ch] = struct{}{}
	e.subMu.Unlock()

	// Send current snapshot immediately if there is an active or recent job
	if job := e.CurrentOrLastJob(); job != nil {
		select {
		case ch <- model.SSEEvent{Type: "snapshot", Timestamp: time.Now(), Job: job}:
		default:
		}
	}

	return ch, func() {
		e.subMu.Lock()
		delete(e.subs, ch)
		e.subMu.Unlock()
	}
}

func (e *Engine) broadcast(ev model.SSEEvent) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	e.subMu.Lock()
	defer e.subMu.Unlock()
	for ch := range e.subs {
		select {
		case ch <- ev:
		default:
			// Drop oldest event for slow consumer
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

func (e *Engine) logEvent(level, msg string) {
	e.broadcast(model.SSEEvent{
		Type:      "log",
		Timestamp: time.Now(),
		Level:     level,
		Message:   msg,
	})
}

func (e *Engine) CurrentJob() *model.JobState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.activeJob == nil {
		return nil
	}
	cp := *e.activeJob
	cp.Results = append([]model.AppJobResult(nil), e.activeJob.Results...)
	return &cp
}

func (e *Engine) CurrentOrLastJob() *model.JobState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	src := e.activeJob
	if src == nil {
		src = e.lastJob
	}
	if src == nil {
		return nil
	}
	cp := *src
	cp.Results = append([]model.AppJobResult(nil), src.Results...)
	return &cp
}

func (e *Engine) IsBusy() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeJob != nil
}

func (e *Engine) CancelJob(opID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.activeJob == nil {
		return false
	}
	if opID != "" && opID != "current" && e.activeJob.OpID != opID {
		return false
	}
	if e.activeCancel != nil {
		e.activeCancel()
		return true
	}
	return false
}

// StartBackup validates the request and starts a background backup job.
func (e *Engine) StartBackup(req model.BackupRequest) (string, error) {
	if req.RepoID == "" {
		return "", fmt.Errorf("repoId is required")
	}
	if len(req.Packages) == 0 {
		return "", fmt.Errorf("packages list is empty")
	}
	repo, err := e.store.GetRepo(req.RepoID)
	if err != nil {
		return "", fmt.Errorf("repo not found: %w", err)
	}
	sec, err := e.store.GetRepoSecrets(req.RepoID)
	if err != nil {
		return "", fmt.Errorf("repo credentials unavailable (is device unlocked?): %w", err)
	}

	e.mu.Lock()
	if e.activeJob != nil {
		e.mu.Unlock()
		return "", ErrJobAlreadyRunning
	}
	opID := store.NewID("bkp")
	ctx, cancel := context.WithCancel(context.Background())
	trigger := req.Trigger
	if trigger == "" {
		trigger = "manual"
	}
	job := &model.JobState{
		OpID:       opID,
		Kind:       "backup",
		RepoID:     req.RepoID,
		Status:     "running",
		Phase:      "preparing",
		TotalCount: len(req.Packages),
		StartedAt:  time.Now(),
		Trigger:    trigger,
		Results:    make([]model.AppJobResult, 0, len(req.Packages)),
	}
	e.activeJob = job
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runBackup(ctx, opID, repo, sec, req)
	return opID, nil
}

func (e *Engine) runBackup(ctx context.Context, opID string, repo model.Repo, sec model.RepoSecrets, req model.BackupRequest) {
	cfg := e.store.GetConfig()
	userID := cfg.DefaultUserID
	if req.UserID != nil {
		userID = *req.UserID
	}
	excludeCache := cfg.ExcludeCache
	if req.ExcludeCache != nil {
		excludeCache = *req.ExcludeCache
	}
	verifyAfterBatch := cfg.VerifyAfterBatch
	if req.VerifyAfterBatch != nil {
		verifyAfterBatch = *req.VerifyAfterBatch
	}

	// Acquire kernel WakeLock for the entire job; always release via defer.
	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	e.logEvent("info", fmt.Sprintf("开始备份任务 %s（共 %d 个应用 -> %s）", opID, len(req.Packages), repo.Name))
	e.emitProgress()

	// Check CE storage unlocked
	if !android.IsCEUnlocked(ctx, userID) {
		e.finishJob("failed", fmt.Sprintf("用户 %d 的 CE 分区尚未解锁，跳过备份", userID))
		return
	}

	// Detect active VPN owner once so we never kill active VPN during upload
	hasVPN, vpnPkg := android.DetectActiveVPN(ctx)
	if hasVPN && vpnPkg != "" {
		e.logEvent("info", fmt.Sprintf("检测到活跃 VPN (%s)，备份该应用时将跳过 force-stop", vpnPkg))
	}

	// Pre-index latest snapshot & known Chinese label per package, plus all existing snapshot IDs
	// (so 4 KiB SQLite page-delta only references base snapshots confirmed to exist in the repo).
	latestSnapByPkg := make(map[string]string)
	latestLabelByPkg := make(map[string]string)
	repoSnapSet := make(map[string]bool)
	if snaps, err := e.restic.ListSnapshots(ctx, repo, sec, ""); err == nil {
		for _, s := range snaps {
			repoSnapSet[s.ID] = true
			if s.ShortID != "" {
				repoSnapSet[s.ShortID] = true
			}
			if s.Kind == "app" && s.PackageName != "" {
				if _, exists := latestSnapByPkg[s.PackageName]; !exists {
					latestSnapByPkg[s.PackageName] = s.ID
				}
				if s.AppLabel != "" && latestLabelByPkg[s.PackageName] == "" {
					latestLabelByPkg[s.PackageName] = s.AppLabel
				}
			}
		}
		if len(latestSnapByPkg) > 0 {
			e.logEvent("info", fmt.Sprintf("已加载 %d 个应用的历史基线快照，将按应用自动增量备份", len(latestSnapByPkg)))
		}
	}

	excludes := []string{}
	if excludeCache {
		excludes = append(excludes, smartCacheExcludes...)
	}
	excludes = append(excludes, cfg.ExtraExcludes...)

	// Clear any stale dead-PID locks once before starting the batch (live locks are never touched;
	// restic --retry-lock 3m will cleanly wait for any active prune/delete/other-device lock).
	_ = e.restic.Unlock(ctx, repo, sec, false)

	total := len(req.Packages)
	for i, pkg := range req.Packages {
		if ctx.Err() != nil {
			break
		}
		appStart := time.Now()
		label := pkg
		if req.AppLabels != nil && req.AppLabels[pkg] != "" {
			label = req.AppLabels[pkg]
		} else if known := latestLabelByPkg[pkg]; known != "" {
			label = known
		}

		e.updateJob(func(j *model.JobState) {
			j.CurrentIndex = i + 1
			j.CurrentPkg = pkg
			j.CurrentLabel = label
			j.Phase = "quiescing"
			j.AppPercent = 0
			j.SpeedBps = 0
			j.BytesDone = 0
			j.BytesTotal = 0
			j.ETASeconds = 0
			j.OverallPercent = float64(i) / float64(total)
		})

		// 1. Quiesce app safely
		_, qReason := android.QuiesceApp(ctx, pkg, userID, vpnPkg)
		e.logEvent("info", fmt.Sprintf("[%d/%d] %s (%s): %s", i+1, total, label, pkg, qReason))

		// 2. Collect metadata & paths
		meta := android.CollectAppMetadata(ctx, pkg, label, userID)
		paths := make([]string, 0, 8)
		hasAPK := false
		if req.IncludeAPK {
			for _, apk := range meta.APKFiles {
				if android.PathExistsInInitNS(ctx, apk) {
					paths = append(paths, apk)
					hasAPK = true
				}
			}
		}

		userCE := fmt.Sprintf("/data/user/%d/%s", userID, pkg)
		userDE := fmt.Sprintf("/data/user_de/%d/%s", userID, pkg)
		if android.PathExistsInInitNS(ctx, userCE) {
			paths = append(paths, userCE)
		}
		if android.PathExistsInInitNS(ctx, userDE) {
			paths = append(paths, userDE)
		}

		hasExt := false
		if req.IncludeExternal {
			extData := fmt.Sprintf("/data/media/%d/Android/data/%s", userID, pkg)
			extObb := fmt.Sprintf("/data/media/%d/Android/obb/%s", userID, pkg)
			extMedia := fmt.Sprintf("/data/media/%d/Android/media/%s", userID, pkg)
			if android.PathExistsInInitNS(ctx, extData) {
				paths = append(paths, extData)
				meta.HasExternalData = true
				hasExt = true
			}
			if android.PathExistsInInitNS(ctx, extObb) {
				paths = append(paths, extObb)
				meta.HasExternalObb = true
				hasExt = true
			}
			if android.PathExistsInInitNS(ctx, extMedia) {
				paths = append(paths, extMedia)
				meta.HasExternalMedia = true
				hasExt = true
			}
		}

		// 2.5. Compute 4 KiB page-level differential deltas for large SQLite DBs (>= 32 MiB)
		// to eliminate restic's 1 MiB chunk amplification on encrypted DBs (QQ nt_msg.db, WeChat EnMicroMsg.db).
		appExcludes := append([]string(nil), excludes...)
		deltaPlan := e.prepareAppDBDeltas(repo.ID, pkg, []string{userCE, userDE}, excludeCache, repoSnapSet)
		if len(deltaPlan.Records) > 0 {
			meta.DBDeltas = deltaPlan.Records
			appExcludes = append(appExcludes, deltaPlan.ExcludeDBPaths...)
			paths = append(paths, deltaPlan.TempDeltaFiles...)
			e.logEvent("info", fmt.Sprintf("  %s: 已启用 4KiB 页级增量 (%d 个大库，共变化 %s / 原始 %s)",
				label, len(deltaPlan.Records), formatBytes(uint64(deltaPlan.TotalDeltaBytes)), formatBytes(uint64(deltaPlan.TotalOrigBytes))))
		}

		// Write meta/<pkg>.json and include in snapshot
		metaPath := filepath.Join(e.store.MetaDir(), pkg+".json")
		if b, err := json.MarshalIndent(meta, "", "  "); err == nil {
			if err := os.WriteFile(metaPath, b, 0o600); err == nil {
				paths = append(paths, metaPath)
			}
		}

		if len(paths) == 0 {
			deltaPlan.CleanupTempFiles()
			e.recordAppResult(model.AppJobResult{
				PackageName: pkg,
				AppLabel:    label,
				Status:      "skipped",
				DurationMs:  time.Since(appStart).Milliseconds(),
				Message:     "未找到可备份的路径",
			})
			continue
		}

		// 3. Build tags & run restic backup --json
		tags := []string{
			"cobackup",
			"pkg:" + pkg,
			"user:" + strconv.Itoa(userID),
			"apk:" + boolBit(hasAPK),
			"ext:" + boolBit(hasExt),
		}
		if len(deltaPlan.Records) > 0 {
			tags = append(tags, "dbdelta:1")
			for baseID := range deltaPlan.ReferencedBaseIDs {
				tags = append(tags, "dbbase:"+baseID)
			}
		}
		if meta.VersionName != "" {
			tags = append(tags, "ver:"+sanitizeTag(meta.VersionName))
		}
		if meta.VersionCode > 0 {
			tags = append(tags, "vcode:"+strconv.FormatInt(meta.VersionCode, 10))
		}
		if label != "" && label != pkg {
			tags = append(tags, "label:"+sanitizeTag(label))
		}

		e.updateJob(func(j *model.JobState) {
			j.Phase = "backing_up"
		})

		summary, err := e.restic.Backup(ctx, repo, sec, restic.BackupOptions{
			Parent:   latestSnapByPkg[pkg],
			Tags:     tags,
			Excludes: appExcludes,
			Paths:    paths,
		}, func(up restic.ProgressUpdate) {
			e.updateJob(func(j *model.JobState) {
				j.AppPercent = up.PercentDone
				j.OverallPercent = (float64(i) + up.PercentDone) / float64(total)
				j.SpeedBps = up.SpeedBps
				j.BytesDone = up.BytesDone
				j.BytesTotal = up.TotalBytes
				j.ETASeconds = int64(up.SecondsRemaining)
			})
		})
		deltaPlan.CleanupTempFiles()

		if ctx.Err() != nil {
			e.recordAppResult(model.AppJobResult{
				PackageName: pkg,
				AppLabel:    label,
				Status:      "cancelled",
				DurationMs:  time.Since(appStart).Milliseconds(),
				Message:     "任务已取消",
			})
			break
		}

		if err != nil {
			e.logEvent("error", fmt.Sprintf("备份失败 %s: %v", pkg, err))
			e.recordAppResult(model.AppJobResult{
				PackageName: pkg,
				AppLabel:    label,
				Status:      "failed",
				DurationMs:  time.Since(appStart).Milliseconds(),
				Message:     err.Error(),
			})
			continue
		}

		// Commit local 4 KiB page-hash indexes for newly baselined DBs and bump delta counters.
		if summary.SnapshotID != "" {
			repoSnapSet[summary.SnapshotID] = true
			latestSnapByPkg[pkg] = summary.SnapshotID
			for _, idxP := range deltaPlan.UsedIndexPaths {
				_ = dbdelta.IncrementIndexDeltaCount(idxP)
			}
			for _, nb := range deltaPlan.PendingNewBases {
				if _, berr := dbdelta.BuildIndex(nb.DBPath, summary.SnapshotID, nb.IdxPath, dbdelta.DefaultPageSize); berr != nil {
					e.logEvent("warn", fmt.Sprintf("生成页级索引失败 %s: %v", filepath.Base(nb.DBPath), berr))
				} else {
					e.logEvent("info", fmt.Sprintf("  已为 %s 建立 4KiB 基准页索引（下次将启用页级增量）", filepath.Base(nb.DBPath)))
				}
			}
		}

		status := "ok"
		addedBytes := summary.EffectiveDataAdded()
		msg := fmt.Sprintf("快照 %s（实增 %s）", shortID(summary.SnapshotID), formatBytes(addedBytes))
		if len(deltaPlan.Records) > 0 {
			msg += fmt.Sprintf(" · DB页级增量 %d 库", len(deltaPlan.Records))
		}
		if summary.HadReadWarnings {
			status = "warn"
			msg = summary.WarningMessage
			e.logEvent("warn", fmt.Sprintf("备份完成（有警告）%s: %s", pkg, msg))
		} else {
			e.logEvent("info", fmt.Sprintf("备份完成 %s: %s", pkg, msg))
		}

		e.recordAppResult(model.AppJobResult{
			PackageName: pkg,
			AppLabel:    label,
			Status:      status,
			SnapshotID:  summary.SnapshotID,
			DataAdded:   addedBytes,
			TotalBytes:  summary.TotalBytesProcessed,
			DurationMs:  time.Since(appStart).Milliseconds(),
			Message:     msg,
		})
	}

	if ctx.Err() != nil {
		e.finishJob("cancelled", "用户取消了备份任务")
		return
	}

	// 4. Optional post-batch single check (NEVER per-app!)
	if verifyAfterBatch {
		e.updateJob(func(j *model.JobState) {
			j.Phase = "verifying"
			j.CurrentPkg = ""
			j.CurrentLabel = "仓库完整性校验"
		})
		e.logEvent("info", "执行批次结束后仓库校验 (restic check)...")
		if err := e.restic.Check(ctx, repo, sec); err != nil {
			e.logEvent("warn", fmt.Sprintf("仓库校验发现异常: %v", err))
		} else {
			e.logEvent("info", "仓库校验通过")
		}
	}

	// 5. Optional retention policy
	if req.KeepLast > 0 {
		e.updateJob(func(j *model.JobState) {
			j.Phase = "pruning"
			j.CurrentPkg = ""
			j.CurrentLabel = fmt.Sprintf("清理旧快照 (保留最近 %d 份)", req.KeepLast)
		})
		if out, err := e.restic.Forget(ctx, repo, sec, req.KeepLast, req.AutoPrune); err != nil {
			e.logEvent("warn", fmt.Sprintf("快照清理失败: %v", err))
		} else if out != "" {
			e.logEvent("info", "快照清理完成: "+out)
		}
	}

	finalStatus := "completed"
	cur := e.CurrentJob()
	if cur != nil {
		if cur.Failed > 0 && cur.Succeeded == 0 && cur.Warnings == 0 {
			finalStatus = "failed"
		} else if cur.Failed > 0 || cur.Warnings > 0 {
			finalStatus = "completed_with_warnings"
		}
	}
	e.finishJob(finalStatus, "")

	if cfg.NotifyOnComplete && cur != nil {
		android.PostNotification(context.Background(), "cobackup_done",
			"COBackup 备份完成",
			fmt.Sprintf("成功 %d / 警告 %d / 失败 %d（共 %d）", cur.Succeeded, cur.Warnings, cur.Failed, cur.TotalCount))
	}
}

// StartRestore validates the request and starts a background restore job.
func (e *Engine) StartRestore(req model.RestoreRequest) (string, error) {
	if req.RepoID == "" {
		return "", fmt.Errorf("repoId is required")
	}
	if len(req.Items) == 0 {
		return "", fmt.Errorf("restore items list is empty")
	}
	repo, err := e.store.GetRepo(req.RepoID)
	if err != nil {
		return "", fmt.Errorf("repo not found: %w", err)
	}
	sec, err := e.store.GetRepoSecrets(req.RepoID)
	if err != nil {
		return "", fmt.Errorf("repo credentials unavailable: %w", err)
	}

	e.mu.Lock()
	if e.activeJob != nil {
		e.mu.Unlock()
		return "", ErrJobAlreadyRunning
	}
	opID := store.NewID("rst")
	ctx, cancel := context.WithCancel(context.Background())
	job := &model.JobState{
		OpID:       opID,
		Kind:       "restore",
		RepoID:     req.RepoID,
		Status:     "running",
		Phase:      "preparing",
		TotalCount: len(req.Items),
		StartedAt:  time.Now(),
		Trigger:    "manual",
		Results:    make([]model.AppJobResult, 0, len(req.Items)),
	}
	e.activeJob = job
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runRestore(ctx, opID, repo, sec, req)
	return opID, nil
}

func (e *Engine) runRestore(ctx context.Context, opID string, repo model.Repo, sec model.RepoSecrets, req model.RestoreRequest) {
	cfg := e.store.GetConfig()
	preserveInstaller := cfg.PreserveInstaller
	if req.PreserveInstaller != nil {
		preserveInstaller = *req.PreserveInstaller
	}

	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	opStageRoot := filepath.Join(e.store.StageDir(), opID)
	defer os.RemoveAll(opStageRoot)

	e.logEvent("info", fmt.Sprintf("开始恢复任务 %s（共 %d 项）", opID, len(req.Items)))
	e.emitProgress()

	_, vpnPkg := android.DetectActiveVPN(ctx)
	total := len(req.Items)

	for i, item := range req.Items {
		if ctx.Err() != nil {
			break
		}
		appStart := time.Now()
		userID := cfg.DefaultUserID
		if item.UserID != nil {
			userID = *item.UserID
		}
		mode := item.Mode
		if mode == "" {
			mode = model.RestoreModeFull
		}
		pkg := item.PackageName

		e.updateJob(func(j *model.JobState) {
			j.CurrentIndex = i + 1
			j.CurrentPkg = pkg
			j.CurrentLabel = pkg
			j.Phase = "restoring"
			j.AppPercent = 0
			j.SpeedBps = 0
			j.OverallPercent = float64(i) / float64(total)
		})

		stageDir := filepath.Join(opStageRoot, fmt.Sprintf("%03d_%s", i, pkg))
		e.logEvent("info", fmt.Sprintf("[%d/%d] 正在拉取快照 %s (%s)", i+1, total, shortID(item.SnapshotID), pkg))

		err := e.restic.Restore(ctx, repo, sec, item.SnapshotID, stageDir, func(up restic.ProgressUpdate) {
			e.updateJob(func(j *model.JobState) {
				j.AppPercent = up.PercentDone
				j.OverallPercent = (float64(i) + up.PercentDone*0.7) / float64(total)
				j.SpeedBps = up.SpeedBps
				j.BytesDone = up.BytesDone
				j.BytesTotal = up.TotalBytes
			})
		})
		if err != nil {
			_ = os.RemoveAll(stageDir)
			e.logEvent("error", fmt.Sprintf("拉取快照失败 %s: %v", pkg, err))
			e.recordAppResult(model.AppJobResult{
				PackageName: pkg,
				Status:      "failed",
				SnapshotID:  item.SnapshotID,
				DurationMs:  time.Since(appStart).Milliseconds(),
				Message:     err.Error(),
			})
			continue
		}

		// Load metadata JSON if present
		meta, hasMeta := loadStagedMetadata(stageDir, pkg)
		if hasMeta && meta.PackageName != "" && pkg == "" {
			pkg = meta.PackageName
		}
		label := pkg
		if hasMeta && meta.AppLabel != "" {
			label = meta.AppLabel
		}
		e.updateJob(func(j *model.JobState) {
			j.CurrentPkg = pkg
			j.CurrentLabel = label
		})

		var warnings []string

		// Step 2: Install APKs (full or apk_only)
		if mode == model.RestoreModeFull || mode == model.RestoreModeAPKOnly {
			e.updateJob(func(j *model.JobState) { j.Phase = "installing" })
			apks := findStagedAPKs(stageDir, meta.APKFiles)
			if len(apks) > 0 {
				installer := ""
				if preserveInstaller {
					installer = meta.Installer
				}
				e.logEvent("info", fmt.Sprintf("正在安装 %s（共 %d 个 APK 文件）...", label, len(apks)))
				if err := android.InstallSplitApks(ctx, fmt.Sprintf("%s_%d", opID, i), apks, installer, userID); err != nil {
					_ = os.RemoveAll(stageDir)
					e.logEvent("error", fmt.Sprintf("安装 APK 失败 %s: %v", pkg, err))
					e.recordAppResult(model.AppJobResult{
						PackageName: pkg,
						AppLabel:    label,
						Status:      "failed",
						SnapshotID:  item.SnapshotID,
						DurationMs:  time.Since(appStart).Milliseconds(),
						Message:     "安装 APK 失败: " + err.Error(),
					})
					continue
				}
			} else if mode == model.RestoreModeAPKOnly {
				_ = os.RemoveAll(stageDir)
				e.recordAppResult(model.AppJobResult{
					PackageName: pkg,
					AppLabel:    label,
					Status:      "failed",
					SnapshotID:  item.SnapshotID,
					DurationMs:  time.Since(appStart).Milliseconds(),
					Message:     "该快照中未包含 APK 文件",
				})
				continue
			} else {
				warnings = append(warnings, "快照不含 APK，跳过安装仅恢复数据")
			}
		}

		// Step 3-5: Restore data + ownership + framework metadata (full or data_only)
		if mode == model.RestoreModeFull || mode == model.RestoreModeDataOnly {
			e.updateJob(func(j *model.JobState) { j.Phase = "fixing_perms" })

			own, err := android.WaitForDataDir(ctx, pkg, userID, 12*time.Second)
			if err != nil {
				_ = os.RemoveAll(stageDir)
				e.logEvent("error", fmt.Sprintf("目标应用数据目录未就绪 %s: %v", pkg, err))
				e.recordAppResult(model.AppJobResult{
					PackageName: pkg,
					AppLabel:    label,
					Status:      "failed",
					SnapshotID:  item.SnapshotID,
					DurationMs:  time.Since(appStart).Milliseconds(),
					Message:     "应用未安装或数据目录未就绪: " + err.Error(),
				})
				continue
			}

			// Step 2.9: Reconstruct any 4 KiB page-delta SQLite databases BEFORE touching live app data!
			if hasMeta && len(meta.DBDeltas) > 0 {
				e.logEvent("info", fmt.Sprintf("正在还原 %s 的 %d 个 4KiB 页级增量数据库并校验 SHA-256...", label, len(meta.DBDeltas)))
				if err := e.reconstructDBDeltas(ctx, repo, sec, stageDir, meta.DBDeltas); err != nil {
					_ = os.RemoveAll(stageDir)
					e.logEvent("error", fmt.Sprintf("页级增量数据库还原失败 %s: %v", pkg, err))
					e.recordAppResult(model.AppJobResult{
						PackageName: pkg,
						AppLabel:    label,
						Status:      "failed",
						SnapshotID:  item.SnapshotID,
						DurationMs:  time.Since(appStart).Milliseconds(),
						Message:     "数据库页级增量还原失败: " + err.Error(),
					})
					continue
				}
			}

			// Quiesce target app before overwriting data
			android.QuiesceApp(ctx, pkg, userID, vpnPkg)

			srcUserID := userID
			if hasMeta {
				srcUserID = meta.UserID
			}

			// Internal CE data
			srcCE := filepath.Join(stageDir, "data", "user", strconv.Itoa(srcUserID), pkg)
			dstCE := fmt.Sprintf("/data/user/%d/%s", userID, pkg)
			if err := android.SyncRestoreDir(ctx, srcCE, dstCE, true); err != nil {
				warnings = append(warnings, "CE数据恢复异常: "+err.Error())
			}
			if err := android.FixInternalOwnership(ctx, dstCE, own); err != nil {
				warnings = append(warnings, "CE权限修复异常: "+err.Error())
			}

			// Internal DE data
			srcDE := filepath.Join(stageDir, "data", "user_de", strconv.Itoa(srcUserID), pkg)
			dstDE := fmt.Sprintf("/data/user_de/%d/%s", userID, pkg)
			if android.PathExistsInInitNS(ctx, srcDE) {
				if err := android.SyncRestoreDir(ctx, srcDE, dstDE, false); err != nil {
					warnings = append(warnings, "DE数据恢复异常: "+err.Error())
				}
				if err := android.FixInternalOwnership(ctx, dstDE, own); err != nil {
					warnings = append(warnings, "DE权限修复异常: "+err.Error())
				}
			}

			// External data/obb/media
			for _, kind := range []string{"data", "obb", "media"} {
				srcExt := filepath.Join(stageDir, "data", "media", strconv.Itoa(srcUserID), "Android", kind, pkg)
				dstExt := fmt.Sprintf("/data/media/%d/Android/%s/%s", userID, kind, pkg)
				if android.PathExistsInInitNS(ctx, srcExt) {
					if err := android.SyncRestoreDir(ctx, srcExt, dstExt, false); err != nil {
						warnings = append(warnings, fmt.Sprintf("外部 %s 恢复异常: %v", kind, err))
					} else {
						android.FixExternalOwnership(ctx, kind, dstExt, own.UID)
					}
				}
			}

			// Restore framework metadata (permissions, AppOps, Doze, Notification/Accessibility)
			if hasMeta {
				metaWarns := android.RestoreAppMetadata(ctx, meta, userID, own.UID)
				if len(metaWarns) > 0 {
					e.logEvent("warn", fmt.Sprintf("%s 权限还原有 %d 项提示（非致命）", label, len(metaWarns)))
				}
			}
		}

		// Clean per-app staging immediately to save storage space
		_ = os.RemoveAll(stageDir)

		status := "ok"
		msg := "恢复成功"
		if len(warnings) > 0 {
			status = "warn"
			msg = strings.Join(warnings, "; ")
		}
		e.logEvent("info", fmt.Sprintf("恢复完成 %s: %s", label, msg))
		e.recordAppResult(model.AppJobResult{
			PackageName: pkg,
			AppLabel:    label,
			Status:      status,
			SnapshotID:  item.SnapshotID,
			DurationMs:  time.Since(appStart).Milliseconds(),
			Message:     msg,
		})
	}

	if ctx.Err() != nil {
		e.finishJob("cancelled", "用户取消了恢复任务")
		return
	}

	finalStatus := "completed"
	cur := e.CurrentJob()
	if cur != nil {
		if cur.Failed > 0 && cur.Succeeded == 0 && cur.Warnings == 0 {
			finalStatus = "failed"
		} else if cur.Failed > 0 || cur.Warnings > 0 {
			finalStatus = "completed_with_warnings"
		}
	}
	e.finishJob(finalStatus, "")
}

func (e *Engine) updateJob(fn func(*model.JobState)) {
	e.mu.Lock()
	if e.activeJob == nil {
		e.mu.Unlock()
		return
	}
	fn(e.activeJob)
	cp := *e.activeJob
	cp.Results = append([]model.AppJobResult(nil), e.activeJob.Results...)
	e.mu.Unlock()

	e.broadcast(model.SSEEvent{
		Type:      "progress",
		Timestamp: time.Now(),
		Job:       &cp,
	})
}

func (e *Engine) emitProgress() {
	if job := e.CurrentJob(); job != nil {
		e.broadcast(model.SSEEvent{
			Type:      "progress",
			Timestamp: time.Now(),
			Job:       job,
		})
	}
}

func (e *Engine) recordAppResult(res model.AppJobResult) {
	e.updateJob(func(j *model.JobState) {
		j.Results = append(j.Results, res)
		switch res.Status {
		case "ok":
			j.Succeeded++
		case "warn":
			j.Warnings++
		case "failed":
			j.Failed++
		case "skipped":
			j.Skipped++
		}
		if j.TotalCount > 0 {
			j.OverallPercent = float64(len(j.Results)) / float64(j.TotalCount)
		}
	})
}

func (e *Engine) finishJob(status, errMsg string) {
	now := time.Now()
	e.mu.Lock()
	if e.activeJob == nil {
		e.mu.Unlock()
		return
	}
	e.activeJob.Status = status
	e.activeJob.Phase = "done"
	e.activeJob.EndedAt = &now
	e.activeJob.Error = errMsg
	if status == "completed" || status == "completed_with_warnings" {
		e.activeJob.OverallPercent = 1.0
	}
	finished := *e.activeJob
	finished.Results = append([]model.AppJobResult(nil), e.activeJob.Results...)
	e.lastJob = &finished
	e.activeJob = nil
	e.activeCancel = nil
	e.mu.Unlock()

	_ = e.store.AppendAudit(model.AuditRecord{
		OpID:      finished.OpID,
		Kind:      finished.Kind,
		RepoID:    finished.RepoID,
		Trigger:   finished.Trigger,
		Status:    finished.Status,
		StartedAt: finished.StartedAt,
		EndedAt:   now,
		Total:     finished.TotalCount,
		Succeeded: finished.Succeeded,
		Warnings:  finished.Warnings,
		Failed:    finished.Failed,
		Skipped:   finished.Skipped,
		Error:     finished.Error,
		Results:   finished.Results,
	})

	e.broadcast(model.SSEEvent{
		Type:      "job_finished",
		Timestamp: now,
		Job:       &finished,
	})
}

func loadStagedMetadata(stageDir, pkg string) (model.AppMetadata, bool) {
	var meta model.AppMetadata
	var foundPath string
	targetName := pkg + ".json"
	_ = filepath.WalkDir(stageDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) == "meta" && (d.Name() == targetName || (pkg == "" && strings.HasSuffix(d.Name(), ".json"))) {
			foundPath = path
			return filepath.SkipAll
		}
		return nil
	})
	if foundPath == "" {
		return meta, false
	}
	raw, err := os.ReadFile(foundPath)
	if err != nil {
		return meta, false
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return meta, false
	}
	return meta, true
}

func findStagedAPKs(stageDir string, recorded []string) []string {
	seen := make(map[string]bool)
	var apks []string
	for _, orig := range recorded {
		rel := strings.TrimPrefix(orig, "/")
		cand := filepath.Join(stageDir, rel)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			seen[cand] = true
			apks = append(apks, cand)
		}
	}
	if len(apks) > 0 {
		return apks
	}
	// Fallback walk under stageDir/data/app
	appRoot := filepath.Join(stageDir, "data", "app")
	_ = filepath.WalkDir(appRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".apk") && !seen[path] {
			seen[path] = true
			apks = append(apks, path)
		}
		return nil
	})
	return apks
}

func boolBit(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func sanitizeTag(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "_")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	if len(s) > 48 {
		s = s[:48]
	}
	return s
}

func formatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cobackup/daemon/internal/android"
	"cobackup/daemon/internal/model"
	"cobackup/daemon/internal/restic"
	"cobackup/daemon/internal/store"
)

// StartModuleBackup launches a background job to back up selected KernelSU/Magisk modules.
func (e *Engine) StartModuleBackup(req model.ModuleBackupRequest) (string, error) {
	if req.RepoID == "" {
		return "", fmt.Errorf("repoId is required")
	}
	if len(req.ModuleIDs) == 0 {
		return "", fmt.Errorf("moduleIds list is empty")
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
	opID := store.NewID("modbkp")
	ctx, cancel := context.WithCancel(context.Background())
	trigger := req.Trigger
	if trigger == "" {
		trigger = "manual"
	}
	e.activeJob = &model.JobState{
		OpID:       opID,
		Kind:       "backup_modules",
		RepoID:     req.RepoID,
		Status:     "running",
		Phase:      "preparing",
		TotalCount: len(req.ModuleIDs),
		StartedAt:  time.Now(),
		Trigger:    trigger,
		Results:    make([]model.AppJobResult, 0, len(req.ModuleIDs)),
	}
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runModuleBackup(ctx, opID, repo, sec, req)
	return opID, nil
}

func (e *Engine) runModuleBackup(ctx context.Context, opID string, repo model.Repo, sec model.RepoSecrets, req model.ModuleBackupRequest) {
	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	e.logEvent("info", fmt.Sprintf("开始备份 KernelSU 模块 %s（共 %d 个 -> %s）", opID, len(req.ModuleIDs), repo.Name))
	e.emitProgress()

	installed, _ := android.ListKsuModules(ctx)
	byID := make(map[string]model.KsuModuleInfo, len(installed))
	for _, m := range installed {
		byID[m.ID] = m
	}

	total := len(req.ModuleIDs)
	for i, modID := range req.ModuleIDs {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		modInfo, ok := byID[modID]
		modPath := filepath.Join(android.KsuModulesDir, modID)
		label := modID
		if ok {
			modPath = modInfo.Path
			label = modInfo.Name
		}

		e.updateJob(func(j *model.JobState) {
			j.CurrentIndex = i + 1
			j.CurrentPkg = modID
			j.CurrentLabel = label
			j.Phase = "backing_up"
			j.AppPercent = 0
			j.SpeedBps = 0
			j.OverallPercent = float64(i) / float64(total)
		})

		if !android.PathExistsInInitNS(ctx, modPath) {
			e.recordAppResult(model.AppJobResult{
				PackageName: modID,
				AppLabel:    label,
				Status:      "skipped",
				DurationMs:  time.Since(start).Milliseconds(),
				Message:     "模块目录不存在",
			})
			continue
		}

		companions := android.DiscoverModuleCompanionPaths(modID, modPath)
		paths := append([]string{modPath}, companions...)
		meta := model.KsuModuleMetadata{
			ID:             modID,
			Name:           label,
			Version:        modInfo.Version,
			VersionCode:    modInfo.VersionCode,
			Author:         modInfo.Author,
			Description:    modInfo.Description,
			Enabled:        modInfo.Enabled,
			CompanionPaths: companions,
			BackupTime:     time.Now().UTC(),
		}
		metaPath := filepath.Join(e.store.MetaDir(), "module_"+modID+".json")
		if b, err := json.MarshalIndent(meta, "", "  "); err == nil {
			if err := os.WriteFile(metaPath, b, 0o600); err == nil {
				paths = append(paths, metaPath)
			}
		}

		tags := []string{
			"cobackup",
			"kind:module",
			"mod:" + modID,
			"label:" + sanitizeTag(label),
		}
		if modInfo.Version != "" {
			tags = append(tags, "ver:"+sanitizeTag(modInfo.Version))
		}

		summary, err := e.restic.Backup(ctx, repo, sec, restic.BackupOptions{
			Tags:  tags,
			Paths: paths,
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

		if ctx.Err() != nil {
			break
		}
		if err != nil {
			e.logEvent("error", fmt.Sprintf("模块备份失败 %s: %v", modID, err))
			e.recordAppResult(model.AppJobResult{
				PackageName: modID,
				AppLabel:    label,
				Status:      "failed",
				DurationMs:  time.Since(start).Milliseconds(),
				Message:     err.Error(),
			})
			continue
		}
		extraInfo := ""
		if len(companions) > 0 {
			extraInfo = fmt.Sprintf("（含 %d 个伴随路径: %s）", len(companions), strings.Join(companions, ", "))
		}
		addedBytes := summary.EffectiveDataAdded()
		e.logEvent("info", fmt.Sprintf("模块备份完成 %s (%s)%s", label, shortID(summary.SnapshotID), extraInfo))
		e.recordAppResult(model.AppJobResult{
			PackageName: modID,
			AppLabel:    label,
			Status:      "ok",
			SnapshotID:  summary.SnapshotID,
			DataAdded:   addedBytes,
			TotalBytes:  summary.TotalBytesProcessed,
			DurationMs:  time.Since(start).Milliseconds(),
			Message:     fmt.Sprintf("快照 %s（实增 %s）%s", shortID(summary.SnapshotID), formatBytes(addedBytes), extraInfo),
		})
	}

	e.finalizeGenericJob(ctx)
}

// StartModuleRestore restores KernelSU/Magisk module snapshots back to /data/adb/modules (or modules_update).
func (e *Engine) StartModuleRestore(req model.ModuleRestoreRequest) (string, error) {
	if req.RepoID == "" || len(req.Items) == 0 {
		return "", fmt.Errorf("repoId and items are required")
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
	opID := store.NewID("modrst")
	ctx, cancel := context.WithCancel(context.Background())
	e.activeJob = &model.JobState{
		OpID:       opID,
		Kind:       "restore_modules",
		RepoID:     req.RepoID,
		Status:     "running",
		Phase:      "restoring",
		TotalCount: len(req.Items),
		StartedAt:  time.Now(),
		Trigger:    "manual",
		Results:    make([]model.AppJobResult, 0, len(req.Items)),
	}
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runModuleRestore(ctx, opID, repo, sec, req)
	return opID, nil
}

func (e *Engine) runModuleRestore(ctx context.Context, opID string, repo model.Repo, sec model.RepoSecrets, req model.ModuleRestoreRequest) {
	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	stageRoot := filepath.Join(e.store.StageDir(), opID)
	defer os.RemoveAll(stageRoot)

	e.logEvent("info", fmt.Sprintf("开始恢复 KernelSU 模块 %s（共 %d 个）", opID, len(req.Items)))
	e.emitProgress()

	total := len(req.Items)
	for i, item := range req.Items {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		modID := item.ModuleID
		e.updateJob(func(j *model.JobState) {
			j.CurrentIndex = i + 1
			j.CurrentPkg = modID
			j.CurrentLabel = modID
			j.Phase = "restoring"
			j.OverallPercent = float64(i) / float64(total)
		})

		stageDir := filepath.Join(stageRoot, fmt.Sprintf("%03d_%s", i, modID))
		err := e.restic.Restore(ctx, repo, sec, item.SnapshotID, stageDir, func(up restic.ProgressUpdate) {
			e.updateJob(func(j *model.JobState) {
				j.AppPercent = up.PercentDone
				j.OverallPercent = (float64(i) + up.PercentDone*0.8) / float64(total)
				j.SpeedBps = up.SpeedBps
				j.BytesDone = up.BytesDone
				j.BytesTotal = up.TotalBytes
			})
		})
		if err != nil {
			_ = os.RemoveAll(stageDir)
			e.recordAppResult(model.AppJobResult{
				PackageName: modID,
				Status:      "failed",
				SnapshotID:  item.SnapshotID,
				DurationMs:  time.Since(start).Milliseconds(),
				Message:     err.Error(),
			})
			continue
		}

		e.updateJob(func(j *model.JobState) { j.Phase = "fixing_perms" })
		label, restoredCompanions, rollbackPath, warnings, err := restoreSingleModule(ctx, opID, stageDir, modID, item.StageOnly)
		_ = os.RemoveAll(stageDir)
		if err != nil {
			e.logEvent("error", fmt.Sprintf("恢复模块失败 %s: %v", modID, err))
			e.recordAppResult(model.AppJobResult{
				PackageName: modID,
				AppLabel:    label,
				Status:      "failed",
				SnapshotID:  item.SnapshotID,
				DurationMs:  time.Since(start).Milliseconds(),
				Message:     err.Error(),
			})
			continue
		}
		if rollbackPath != "" {
			e.logEvent("info", fmt.Sprintf("已为 %s 创建还原前回滚包: %s", label, rollbackPath))
		}
		st := "ok"
		msg := "模块已恢复，重启设备后生效"
		if len(restoredCompanions) > 0 {
			msg = fmt.Sprintf("模块及 %d 个伴随路径已恢复，重启生效", len(restoredCompanions))
		}
		if len(warnings) > 0 {
			st = "warn"
			msg = strings.Join(warnings, "; ")
			e.logEvent("warn", fmt.Sprintf("模块 %s 恢复完成但有警告: %s", label, msg))
		} else {
			e.logEvent("info", fmt.Sprintf("模块 %s 恢复完成（重启生效）", label))
		}
		e.recordAppResult(model.AppJobResult{
			PackageName: modID,
			AppLabel:    label,
			Status:      st,
			SnapshotID:  item.SnapshotID,
			DurationMs:  time.Since(start).Milliseconds(),
			Message:     msg,
		})
	}

	e.finalizeGenericJob(ctx)
}

// StartFileBackup backs up arbitrary storage directories/files as an incremental Restic snapshot.
func (e *Engine) StartFileBackup(req model.FileBackupRequest) (string, error) {
	if req.RepoID == "" {
		return "", fmt.Errorf("repoId is required")
	}
	if len(req.Paths) == 0 {
		return "", fmt.Errorf("paths list is empty")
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
	opID := store.NewID("filbkp")
	ctx, cancel := context.WithCancel(context.Background())
	label := strings.TrimSpace(req.Name)
	if label == "" {
		label = filepath.Base(req.Paths[0])
	}
	trigger := req.Trigger
	if trigger == "" {
		trigger = "manual"
	}
	e.activeJob = &model.JobState{
		OpID:         opID,
		Kind:         "backup_files",
		RepoID:       req.RepoID,
		Status:       "running",
		Phase:        "preparing",
		CurrentIndex: 1,
		TotalCount:   1,
		CurrentLabel: label,
		StartedAt:    time.Now(),
		Trigger:      trigger,
		Results:      make([]model.AppJobResult, 0, 1),
	}
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runFileBackup(ctx, opID, label, repo, sec, req)
	return opID, nil
}

func (e *Engine) runFileBackup(ctx context.Context, opID, label string, repo model.Repo, sec model.RepoSecrets, req model.FileBackupRequest) {
	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	start := time.Now()
	e.logEvent("info", fmt.Sprintf("开始备份存储文件「%s」（%d 条路径 -> %s）", label, len(req.Paths), repo.Name))
	e.emitProgress()

	var validPaths []string
	for _, raw := range req.Paths {
		p := android.NormalizeStoragePath(raw)
		if p != "" && android.PathExistsInInitNS(ctx, p) {
			validPaths = append(validPaths, p)
		}
	}
	if len(validPaths) == 0 {
		e.recordAppResult(model.AppJobResult{
			PackageName: label,
			AppLabel:    label,
			Status:      "failed",
			DurationMs:  time.Since(start).Milliseconds(),
			Message:     "所选路径在设备上均不存在",
		})
		e.finishJob("failed", "所选路径在设备上均不存在")
		return
	}

	filesetID := req.FileSetID
	if filesetID == "" {
		filesetID = sanitizeTag(label)
	}
	tags := []string{
		"cobackup",
		"kind:files",
		"fileset:" + filesetID,
		"label:" + sanitizeTag(label),
	}

	e.updateJob(func(j *model.JobState) {
		j.Phase = "backing_up"
		j.CurrentPkg = strings.Join(validPaths, ", ")
	})

	summary, err := e.restic.Backup(ctx, repo, sec, restic.BackupOptions{
		Tags:     tags,
		Excludes: req.Excludes,
		Paths:    validPaths,
	}, func(up restic.ProgressUpdate) {
		e.updateJob(func(j *model.JobState) {
			j.AppPercent = up.PercentDone
			j.OverallPercent = up.PercentDone
			j.SpeedBps = up.SpeedBps
			j.BytesDone = up.BytesDone
			j.BytesTotal = up.TotalBytes
			j.ETASeconds = int64(up.SecondsRemaining)
		})
	})

	if ctx.Err() != nil {
		e.finishJob("cancelled", "用户取消了文件备份")
		return
	}
	if err != nil {
		e.logEvent("error", fmt.Sprintf("文件备份失败: %v", err))
		e.recordAppResult(model.AppJobResult{
			PackageName: label,
			AppLabel:    label,
			Status:      "failed",
			DurationMs:  time.Since(start).Milliseconds(),
			Message:     err.Error(),
		})
		e.finishJob("failed", err.Error())
		return
	}

	status := "ok"
	addedBytes := summary.EffectiveDataAdded()
	msg := fmt.Sprintf("快照 %s（实增 %s）", shortID(summary.SnapshotID), formatBytes(addedBytes))
	if summary.HadReadWarnings {
		status = "warn"
		msg = summary.WarningMessage
	}
	e.logEvent("info", fmt.Sprintf("存储文件备份完成「%s」: %s", label, msg))
	e.recordAppResult(model.AppJobResult{
		PackageName: label,
		AppLabel:    label,
		Status:      status,
		SnapshotID:  summary.SnapshotID,
		DataAdded:   addedBytes,
		TotalBytes:  summary.TotalBytesProcessed,
		DurationMs:  time.Since(start).Milliseconds(),
		Message:     msg,
	})
	e.finalizeGenericJob(ctx)
}

// StartFileRestore restores a storage files snapshot either to its original paths or a custom targetDir.
func (e *Engine) StartFileRestore(req model.FileRestoreRequest) (string, error) {
	if req.RepoID == "" || req.SnapshotID == "" {
		return "", fmt.Errorf("repoId and snapshotId are required")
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
	opID := store.NewID("filrst")
	ctx, cancel := context.WithCancel(context.Background())
	label := req.Label
	if label == "" {
		label = "文件快照 " + shortID(req.SnapshotID)
	}
	e.activeJob = &model.JobState{
		OpID:         opID,
		Kind:         "restore_files",
		RepoID:       req.RepoID,
		Status:       "running",
		Phase:        "restoring",
		CurrentIndex: 1,
		TotalCount:   1,
		CurrentLabel: label,
		StartedAt:    time.Now(),
		Trigger:      "manual",
		Results:      make([]model.AppJobResult, 0, 1),
	}
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runFileRestore(ctx, opID, label, repo, sec, req)
	return opID, nil
}

func (e *Engine) runFileRestore(ctx context.Context, opID, label string, repo model.Repo, sec model.RepoSecrets, req model.FileRestoreRequest) {
	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	start := time.Now()
	target := strings.TrimSpace(req.TargetDir)
	inPlace := target == "" || target == "/"
	if inPlace {
		target = "/"
	} else {
		target = android.NormalizeStoragePath(target)
	}

	e.logEvent("info", fmt.Sprintf("开始恢复文件快照 %s -> %s", shortID(req.SnapshotID), target))
	e.emitProgress()

	err := e.restic.Restore(ctx, repo, sec, req.SnapshotID, target, func(up restic.ProgressUpdate) {
		e.updateJob(func(j *model.JobState) {
			j.AppPercent = up.PercentDone
			j.OverallPercent = up.PercentDone
			j.SpeedBps = up.SpeedBps
			j.BytesDone = up.BytesDone
			j.BytesTotal = up.TotalBytes
		})
	})

	if ctx.Err() != nil {
		e.finishJob("cancelled", "用户取消了文件恢复")
		return
	}
	if err != nil {
		e.logEvent("error", fmt.Sprintf("文件恢复失败: %v", err))
		e.recordAppResult(model.AppJobResult{
			PackageName: label,
			AppLabel:    label,
			Status:      "failed",
			SnapshotID:  req.SnapshotID,
			DurationMs:  time.Since(start).Milliseconds(),
			Message:     err.Error(),
		})
		e.finishJob("failed", err.Error())
		return
	}

	e.updateJob(func(j *model.JobState) { j.Phase = "fixing_perms" })
	if !inPlace {
		android.FixMediaStorageOwnership(ctx, target)
	} else {
		// Best effort fix ownership for restored media paths
		if snaps, err2 := e.restic.ListSnapshots(ctx, repo, sec, ""); err2 == nil {
			for _, s := range snaps {
				if s.ID == req.SnapshotID || strings.HasPrefix(s.ID, req.SnapshotID) {
					for _, p := range s.Paths {
						android.FixMediaStorageOwnership(ctx, p)
					}
					break
				}
			}
		}
	}

	e.logEvent("info", fmt.Sprintf("文件恢复完成「%s」-> %s", label, target))
	e.recordAppResult(model.AppJobResult{
		PackageName: label,
		AppLabel:    label,
		Status:      "ok",
		SnapshotID:  req.SnapshotID,
		DurationMs:  time.Since(start).Milliseconds(),
		Message:     "已恢复至 " + target,
	})
	e.finalizeGenericJob(ctx)
}

func (e *Engine) finalizeGenericJob(ctx context.Context) {
	if ctx.Err() != nil {
		e.finishJob("cancelled", "用户取消了任务")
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

// StartBatchRestore restores mixed apps, KernelSU modules, and storage file snapshots in one WakeLock-protected job.
func (e *Engine) StartBatchRestore(req model.BatchRestoreRequest) (string, error) {
	total := len(req.AppItems) + len(req.ModuleItems) + len(req.FileItems)
	if req.RepoID == "" || total == 0 {
		return "", fmt.Errorf("repoId and at least one restore item are required")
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
	opID := store.NewID("brst")
	ctx, cancel := context.WithCancel(context.Background())
	e.activeJob = &model.JobState{
		OpID:       opID,
		Kind:       "restore",
		RepoID:     req.RepoID,
		Status:     "running",
		Phase:      "restoring",
		TotalCount: total,
		StartedAt:  time.Now(),
		Trigger:    "manual",
		Results:    make([]model.AppJobResult, 0, total),
	}
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runBatchRestore(ctx, opID, repo, sec, req, total)
	return opID, nil
}

func (e *Engine) runBatchRestore(ctx context.Context, opID string, repo model.Repo, sec model.RepoSecrets, req model.BatchRestoreRequest, total int) {
	cfg := e.store.GetConfig()
	preserveInstaller := cfg.PreserveInstaller
	if req.PreserveInstaller != nil {
		preserveInstaller = *req.PreserveInstaller
	}

	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	stageRoot := filepath.Join(e.store.StageDir(), opID)
	defer os.RemoveAll(stageRoot)

	e.logEvent("info", fmt.Sprintf("开始批量恢复任务 %s（应用 %d / 模块 %d / 文件 %d）", opID, len(req.AppItems), len(req.ModuleItems), len(req.FileItems)))
	e.emitProgress()

	_, vpnPkg := android.DetectActiveVPN(ctx)
	idx := 0

	// 1. Restore Apps
	for _, item := range req.AppItems {
		if ctx.Err() != nil {
			break
		}
		curIdx := idx
		idx++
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
			j.CurrentIndex = curIdx + 1
			j.CurrentPkg = pkg
			j.CurrentLabel = pkg
			j.Phase = "restoring"
			j.OverallPercent = float64(curIdx) / float64(total)
		})

		stageDir := filepath.Join(stageRoot, fmt.Sprintf("app_%03d_%s", curIdx, pkg))
		err := e.restic.Restore(ctx, repo, sec, item.SnapshotID, stageDir, func(up restic.ProgressUpdate) {
			e.updateJob(func(j *model.JobState) {
				j.AppPercent = up.PercentDone
				j.OverallPercent = (float64(curIdx) + up.PercentDone*0.7) / float64(total)
				j.SpeedBps = up.SpeedBps
				j.BytesDone = up.BytesDone
				j.BytesTotal = up.TotalBytes
			})
		})
		if err != nil {
			_ = os.RemoveAll(stageDir)
			e.recordAppResult(model.AppJobResult{PackageName: pkg, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(appStart).Milliseconds(), Message: err.Error()})
			continue
		}

		meta, hasMeta := loadStagedMetadata(stageDir, pkg)
		if hasMeta && meta.PackageName != "" && pkg == "" {
			pkg = meta.PackageName
		}
		label := pkg
		if hasMeta && meta.AppLabel != "" {
			label = meta.AppLabel
		}
		var warnings []string

		if mode == model.RestoreModeFull || mode == model.RestoreModeAPKOnly {
			e.updateJob(func(j *model.JobState) { j.Phase = "installing"; j.CurrentLabel = label })
			apks := findStagedAPKs(stageDir, meta.APKFiles)
			if len(apks) > 0 {
				installer := ""
				if preserveInstaller {
					installer = meta.Installer
				}
				if err := android.InstallSplitApks(ctx, fmt.Sprintf("%s_%d", opID, curIdx), apks, installer, userID); err != nil {
					_ = os.RemoveAll(stageDir)
					e.recordAppResult(model.AppJobResult{PackageName: pkg, AppLabel: label, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(appStart).Milliseconds(), Message: "安装 APK 失败: " + err.Error()})
					continue
				}
			} else if mode == model.RestoreModeAPKOnly {
				_ = os.RemoveAll(stageDir)
				e.recordAppResult(model.AppJobResult{PackageName: pkg, AppLabel: label, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(appStart).Milliseconds(), Message: "快照不含 APK"})
				continue
			} else {
				warnings = append(warnings, "快照不含 APK，跳过安装")
			}
		}

		if mode == model.RestoreModeFull || mode == model.RestoreModeDataOnly {
			e.updateJob(func(j *model.JobState) { j.Phase = "fixing_perms"; j.CurrentLabel = label })
			own, err := android.WaitForDataDir(ctx, pkg, userID, 12*time.Second)
			if err != nil {
				_ = os.RemoveAll(stageDir)
				e.recordAppResult(model.AppJobResult{PackageName: pkg, AppLabel: label, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(appStart).Milliseconds(), Message: "数据目录未就绪: " + err.Error()})
				continue
			}
			if hasMeta && len(meta.DBDeltas) > 0 {
				e.logEvent("info", fmt.Sprintf("正在还原 %s 的 %d 个 4KiB 页级增量数据库并校验 SHA-256...", label, len(meta.DBDeltas)))
				if err := e.reconstructDBDeltas(ctx, repo, sec, stageDir, meta.DBDeltas); err != nil {
					_ = os.RemoveAll(stageDir)
					e.recordAppResult(model.AppJobResult{PackageName: pkg, AppLabel: label, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(appStart).Milliseconds(), Message: "数据库页级增量还原失败: " + err.Error()})
					continue
				}
			}
			android.QuiesceApp(ctx, pkg, userID, vpnPkg)
			srcUserID := userID
			if hasMeta {
				srcUserID = meta.UserID
			}
			srcCE := filepath.Join(stageDir, "data", "user", fmt.Sprintf("%d", srcUserID), pkg)
			dstCE := fmt.Sprintf("/data/user/%d/%s", userID, pkg)
			if err := android.SyncRestoreDir(ctx, srcCE, dstCE, true); err != nil {
				warnings = append(warnings, "CE数据异常: "+err.Error())
			}
			_ = android.FixInternalOwnership(ctx, dstCE, own)
			srcDE := filepath.Join(stageDir, "data", "user_de", fmt.Sprintf("%d", srcUserID), pkg)
			dstDE := fmt.Sprintf("/data/user_de/%d/%s", userID, pkg)
			if android.PathExistsInInitNS(ctx, srcDE) {
				_ = android.SyncRestoreDir(ctx, srcDE, dstDE, false)
				_ = android.FixInternalOwnership(ctx, dstDE, own)
			}
			for _, kind := range []string{"data", "obb", "media"} {
				srcExt := filepath.Join(stageDir, "data", "media", fmt.Sprintf("%d", srcUserID), "Android", kind, pkg)
				dstExt := fmt.Sprintf("/data/media/%d/Android/%s/%s", userID, kind, pkg)
				if android.PathExistsInInitNS(ctx, srcExt) {
					if err := android.SyncRestoreDir(ctx, srcExt, dstExt, false); err == nil {
						android.FixExternalOwnership(ctx, kind, dstExt, own.UID)
					}
				}
			}
			if hasMeta {
				_ = android.RestoreAppMetadata(ctx, meta, userID, own.UID)
			}
		}

		_ = os.RemoveAll(stageDir)
		st := "ok"
		msg := "恢复成功"
		if len(warnings) > 0 {
			st = "warn"
			msg = strings.Join(warnings, "; ")
		}
		e.recordAppResult(model.AppJobResult{PackageName: pkg, AppLabel: label, Status: st, SnapshotID: item.SnapshotID, DurationMs: time.Since(appStart).Milliseconds(), Message: msg})
	}

	// 2. Restore KernelSU Modules
	for _, item := range req.ModuleItems {
		if ctx.Err() != nil {
			break
		}
		curIdx := idx
		idx++
		start := time.Now()
		modID := item.ModuleID
		e.updateJob(func(j *model.JobState) {
			j.CurrentIndex = curIdx + 1
			j.CurrentPkg = modID
			j.CurrentLabel = "模块: " + modID
			j.Phase = "restoring"
			j.OverallPercent = float64(curIdx) / float64(total)
		})
		stageDir := filepath.Join(stageRoot, fmt.Sprintf("mod_%03d_%s", curIdx, modID))
		err := e.restic.Restore(ctx, repo, sec, item.SnapshotID, stageDir, func(up restic.ProgressUpdate) {
			e.updateJob(func(j *model.JobState) {
				j.AppPercent = up.PercentDone
				j.OverallPercent = (float64(curIdx) + up.PercentDone*0.8) / float64(total)
				j.SpeedBps = up.SpeedBps
			})
		})
		if err != nil {
			_ = os.RemoveAll(stageDir)
			e.recordAppResult(model.AppJobResult{PackageName: modID, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: err.Error()})
			continue
		}
		label, restoredCompanions, rollbackPath, warnings, err := restoreSingleModule(ctx, opID, stageDir, modID, item.StageOnly)
		_ = os.RemoveAll(stageDir)
		if err != nil {
			e.recordAppResult(model.AppJobResult{PackageName: modID, AppLabel: label, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: err.Error()})
			continue
		}
		if rollbackPath != "" {
			e.logEvent("info", fmt.Sprintf("已为 %s 创建还原前回滚包: %s", label, rollbackPath))
		}
		st := "ok"
		msg := "模块已恢复（重启生效）"
		if len(restoredCompanions) > 0 {
			msg = fmt.Sprintf("模块及 %d 个伴随路径已恢复（重启生效）", len(restoredCompanions))
		}
		if len(warnings) > 0 {
			st = "warn"
			msg = strings.Join(warnings, "; ")
		}
		e.recordAppResult(model.AppJobResult{PackageName: modID, AppLabel: label, Status: st, SnapshotID: item.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: msg})
	}

	// 3. Restore Storage File Snapshots
	for _, item := range req.FileItems {
		if ctx.Err() != nil {
			break
		}
		curIdx := idx
		idx++
		start := time.Now()
		label := item.Label
		if label == "" {
			label = "文件 " + shortID(item.SnapshotID)
		}
		target := strings.TrimSpace(item.TargetDir)
		inPlace := target == "" || target == "/"
		if inPlace {
			target = "/"
		} else {
			target = android.NormalizeStoragePath(target)
		}
		e.updateJob(func(j *model.JobState) {
			j.CurrentIndex = curIdx + 1
			j.CurrentPkg = target
			j.CurrentLabel = label
			j.Phase = "restoring"
			j.OverallPercent = float64(curIdx) / float64(total)
		})
		err := e.restic.Restore(ctx, repo, sec, item.SnapshotID, target, func(up restic.ProgressUpdate) {
			e.updateJob(func(j *model.JobState) {
				j.AppPercent = up.PercentDone
				j.OverallPercent = (float64(curIdx) + up.PercentDone*0.9) / float64(total)
				j.SpeedBps = up.SpeedBps
			})
		})
		if err != nil {
			e.recordAppResult(model.AppJobResult{PackageName: label, AppLabel: label, Status: "failed", SnapshotID: item.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: err.Error()})
			continue
		}
		if !inPlace {
			android.FixMediaStorageOwnership(ctx, target)
		}
		e.recordAppResult(model.AppJobResult{PackageName: label, AppLabel: label, Status: "ok", SnapshotID: item.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: "已恢复至 " + target})
	}

	e.finalizeGenericJob(ctx)
}


func loadStagedModuleMetadata(stageDir, modID string) (model.KsuModuleMetadata, bool) {
	var meta model.KsuModuleMetadata
	var found string
	targetName := "module_" + modID + ".json"
	_ = filepath.WalkDir(stageDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) == "meta" && d.Name() == targetName {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if found == "" {
		return meta, false
	}
	raw, err := os.ReadFile(found)
	if err != nil || json.Unmarshal(raw, &meta) != nil {
		return meta, false
	}
	return meta, true
}

func restoreSingleModule(ctx context.Context, opID, stageDir, modID string, stageOnly bool) (string, []string, string, []string, error) {
	srcMod := filepath.Join(stageDir, "data", "adb", "modules", modID)
	if !android.PathExistsInInitNS(ctx, srcMod) {
		return modID, nil, "", nil, fmt.Errorf("快照中未找到模块目录: %s", srcMod)
	}
	meta, hasMeta := loadStagedModuleMetadata(stageDir, modID)
	label := modID
	if hasMeta && meta.Name != "" {
		label = meta.Name
	}
	targetDir := filepath.Join(android.KsuModulesDir, modID)
	if stageOnly {
		targetDir = filepath.Join(android.KsuModulesUpdateDir, modID)
	}

	// Mandatory rollback archive of existing live paths BEFORE any destructive overwrite
	rollbackTargets := []string{targetDir}
	if hasMeta {
		for _, cp := range meta.CompanionPaths {
			if norm := android.NormalizeAdbCompanionPath(cp); norm != "" {
				rollbackTargets = append(rollbackTargets, norm)
			}
		}
	}
	rollbackPath, rbErr := android.CreateAdbRollbackArchive(ctx, opID+"_"+modID, rollbackTargets)
	if rbErr != nil {
		return label, nil, "", nil, rbErr
	}

	if err := android.RestoreKsuModule(ctx, srcMod, modID, stageOnly); err != nil {
		return label, nil, rollbackPath, nil, err
	}
	var restored []string
	var warnings []string
	if hasMeta && len(meta.CompanionPaths) > 0 {
		restored, warnings = android.RestoreModuleCompanionPaths(ctx, stageDir, meta.CompanionPaths)
	}
	// Warn if scripts in the restored module reference companion /data/adb/... paths that are still missing
	// (e.g. snapshot created by an older version before companion path backup was added).
	var missing []string
	for _, ref := range android.FindScriptReferencedModuleCompanionPaths(targetDir) {
		// Skip alternative ksu/service.d if /data/adb/service.d/<same> already exists
		if strings.HasPrefix(ref, "/data/adb/ksu/service.d/") {
			alt := "/data/adb/service.d/" + filepath.Base(ref)
			if android.PathExistsInInitNS(ctx, alt) {
				continue
			}
		}
		if !android.PathExistsInInitNS(ctx, ref) {
			missing = append(missing, ref)
		}
	}
	if len(missing) > 0 {
		warnings = append(warnings, fmt.Sprintf("缺少外部数据/脚本: %s（旧快照未包含，请用新版重新备份或重刷该模块）", strings.Join(missing, ", ")))
	}
	return label, restored, rollbackPath, warnings, nil
}

// StartAdbEnvBackup backs up the entire /data/adb Root environment (modules, companion dirs, service.d scripts)
// excluding COBackup's own volatile state, preserving exact per-file SELinux contexts and xattrs via restic.
func (e *Engine) StartAdbEnvBackup(req model.AdbEnvBackupRequest) (string, error) {
	if req.RepoID == "" {
		return "", fmt.Errorf("repoId is required")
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
	opID := store.NewID("adbbkp")
	ctx, cancel := context.WithCancel(context.Background())
	label := strings.TrimSpace(req.Label)
	if label == "" {
		label = "Root 环境 (/data/adb)"
	}
	trigger := req.Trigger
	if trigger == "" {
		trigger = "manual"
	}
	e.activeJob = &model.JobState{
		OpID:         opID,
		Kind:         "backup_adb",
		RepoID:       req.RepoID,
		Status:       "running",
		Phase:        "backing_up",
		CurrentIndex: 1,
		TotalCount:   1,
		CurrentLabel: label,
		StartedAt:    time.Now(),
		Trigger:      trigger,
		Results:      make([]model.AppJobResult, 0, 1),
	}
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runAdbEnvBackup(ctx, opID, label, repo, sec)
	return opID, nil
}

func (e *Engine) runAdbEnvBackup(ctx context.Context, opID, label string, repo model.Repo, sec model.RepoSecrets) {
	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	start := time.Now()
	e.logEvent("info", fmt.Sprintf("开始整备 Root 环境 /data/adb (%s -> %s)", opID, repo.Name))
	e.emitProgress()

	excludes := []string{
		"/data/adb/cobackup/staging",
		"/data/adb/cobackup/logs",
		"/data/adb/cobackup/cache",
		"/data/adb/cobackup/run",
		"/data/adb/modules_update",
		"*.lock",
		"lock",
	}
	tags := []string{
		"cobackup",
		"kind:adb",
		"label:" + sanitizeTag(label),
	}
	summary, err := e.restic.Backup(ctx, repo, sec, restic.BackupOptions{
		Tags:     tags,
		Excludes: excludes,
		Paths:    []string{"/data/adb"},
	}, func(up restic.ProgressUpdate) {
		e.updateJob(func(j *model.JobState) {
			j.AppPercent = up.PercentDone
			j.OverallPercent = up.PercentDone
			j.SpeedBps = up.SpeedBps
			j.BytesDone = up.BytesDone
			j.BytesTotal = up.TotalBytes
			j.ETASeconds = int64(up.SecondsRemaining)
		})
	})
	if ctx.Err() != nil {
		e.finishJob("cancelled", "用户取消了 Root 环境备份")
		return
	}
	if err != nil {
		e.logEvent("error", fmt.Sprintf("Root 环境备份失败: %v", err))
		e.recordAppResult(model.AppJobResult{PackageName: "/data/adb", AppLabel: label, Status: "failed", DurationMs: time.Since(start).Milliseconds(), Message: err.Error()})
		e.finishJob("failed", err.Error())
		return
	}
	addedBytes := summary.EffectiveDataAdded()
	msg := fmt.Sprintf("快照 %s（实增 %s）", shortID(summary.SnapshotID), formatBytes(addedBytes))
	e.logEvent("info", fmt.Sprintf("Root 环境 /data/adb 备份完成: %s", msg))
	e.recordAppResult(model.AppJobResult{
		PackageName: "/data/adb",
		AppLabel:    label,
		Status:      "ok",
		SnapshotID:  summary.SnapshotID,
		DataAdded:   addedBytes,
		TotalBytes:  summary.TotalBytesProcessed,
		DurationMs:  time.Since(start).Milliseconds(),
		Message:     msg,
	})
	e.finalizeGenericJob(ctx)
}

// StartAdbEnvRestore overlays a /data/adb snapshot back onto the live /data/adb tree after taking
// a mandatory rollback archive of every target path that will be overwritten.
func (e *Engine) StartAdbEnvRestore(req model.AdbEnvRestoreRequest) (string, error) {
	if req.RepoID == "" || req.SnapshotID == "" {
		return "", fmt.Errorf("repoId and snapshotId are required")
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
	opID := store.NewID("adbrst")
	ctx, cancel := context.WithCancel(context.Background())
	e.activeJob = &model.JobState{
		OpID:         opID,
		Kind:         "restore_adb",
		RepoID:       req.RepoID,
		Status:       "running",
		Phase:        "restoring",
		CurrentIndex: 1,
		TotalCount:   1,
		CurrentLabel: "Root 环境 (/data/adb)",
		StartedAt:    time.Now(),
		Trigger:      "manual",
		Results:      make([]model.AppJobResult, 0, 1),
	}
	e.activeCancel = cancel
	e.mu.Unlock()

	go e.runAdbEnvRestore(ctx, opID, repo, sec, req)
	return opID, nil
}

func (e *Engine) runAdbEnvRestore(ctx context.Context, opID string, repo model.Repo, sec model.RepoSecrets, req model.AdbEnvRestoreRequest) {
	_ = e.wakeLock.Acquire()
	defer e.wakeLock.Release()

	start := time.Now()
	stageDir := filepath.Join(e.store.StageDir(), opID)
	defer os.RemoveAll(stageDir)

	e.logEvent("info", fmt.Sprintf("开始还原 Root 环境 /data/adb (快照 %s)", shortID(req.SnapshotID)))
	e.emitProgress()

	err := e.restic.Restore(ctx, repo, sec, req.SnapshotID, stageDir, func(up restic.ProgressUpdate) {
		e.updateJob(func(j *model.JobState) {
			j.AppPercent = up.PercentDone
			j.OverallPercent = up.PercentDone * 0.7
			j.SpeedBps = up.SpeedBps
			j.BytesDone = up.BytesDone
			j.BytesTotal = up.TotalBytes
		})
	})
	if ctx.Err() != nil {
		e.finishJob("cancelled", "用户取消了 Root 环境还原")
		return
	}
	if err != nil {
		e.logEvent("error", fmt.Sprintf("Root 环境解压失败: %v", err))
		e.recordAppResult(model.AppJobResult{PackageName: "/data/adb", AppLabel: "Root 环境 (/data/adb)", Status: "failed", SnapshotID: req.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: err.Error()})
		e.finishJob("failed", err.Error())
		return
	}

	e.updateJob(func(j *model.JobState) { j.Phase = "fixing_perms"; j.OverallPercent = 0.8 })
	targets := android.PlanAdbEnvRestoreTargets(stageDir)
	if len(targets) == 0 {
		msg := "快照中无可还原的 /data/adb 模块或数据目录"
		e.recordAppResult(model.AppJobResult{PackageName: "/data/adb", AppLabel: "Root 环境 (/data/adb)", Status: "failed", SnapshotID: req.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: msg})
		e.finishJob("failed", msg)
		return
	}
	rollbackPath, rbErr := android.CreateAdbRollbackArchive(ctx, opID, targets)
	if rbErr != nil {
		e.logEvent("error", rbErr.Error())
		e.recordAppResult(model.AppJobResult{PackageName: "/data/adb", AppLabel: "Root 环境 (/data/adb)", Status: "failed", SnapshotID: req.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: rbErr.Error()})
		e.finishJob("failed", rbErr.Error())
		return
	}
	if rollbackPath != "" {
		e.logEvent("info", fmt.Sprintf("已生成还原前回滚包: %s", rollbackPath))
	}

	restored, warnings, err := android.RestoreAdbEnvTree(ctx, stageDir)
	if err != nil {
		e.logEvent("error", fmt.Sprintf("Root 环境还原失败: %v", err))
		e.recordAppResult(model.AppJobResult{PackageName: "/data/adb", AppLabel: "Root 环境 (/data/adb)", Status: "failed", SnapshotID: req.SnapshotID, DurationMs: time.Since(start).Milliseconds(), Message: err.Error()})
		e.finishJob("failed", err.Error())
		return
	}
	st := "ok"
	msg := fmt.Sprintf("已还原 %d 项（重启生效）", len(restored))
	if rollbackPath != "" {
		msg += fmt.Sprintf("，回滚包: %s", filepath.Base(rollbackPath))
	}
	if len(warnings) > 0 {
		st = "warn"
		msg = msg + "；警告: " + strings.Join(warnings, "; ")
		e.logEvent("warn", msg)
	} else {
		e.logEvent("info", "Root 环境还原完成: "+msg)
	}
	e.recordAppResult(model.AppJobResult{
		PackageName: "/data/adb",
		AppLabel:    "Root 环境 (/data/adb)",
		Status:      st,
		SnapshotID:  req.SnapshotID,
		DurationMs:  time.Since(start).Milliseconds(),
		Message:     msg,
	})
	e.finalizeGenericJob(ctx)
}

package engine

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"cobackup/daemon/internal/dbdelta"
	"cobackup/daemon/internal/model"
)

// smartCacheExcludes are safe, high-churn caches, rolling logs, downloaded installer APKs,
// and telemetry DBs excluded whenever excludeCache is enabled. Never excludes chat DBs,
// user media, cookies, or login tokens.
var smartCacheExcludes = []string{
	// Standard Android cache & no_backup
	"**/cache/**",
	"**/code_cache/**",
	"**/no_backup/**",
	// WebView / Chromium / XWeb uppercase & disk caches
	"**/Cache/**",
	"**/Code Cache/**",
	"**/GPUCache/**",
	"**/CacheStorage/**",
	"**/HTTP Cache/**",
	"**/ShaderCache/**",
	"**/GrShaderCache/**",
	"**/diskcache/**",
	"**/image_cache/**",
	"**/video_cache/**",
	// Rolling debug logs & temp staging dirs
	"**/xlog/**",
	"**/ijk_logs/**",
	"**/app_blog_v3/**",
	"**/ilinklog/**",
	"**/c2c_temp/**",
	"**/tmp/**",
	"**/temp/**",
	"*.log",
	// In-app downloaded installer APKs & regenerable plugin ART/dex caches
	"**/files/apks/**",
	"**/oat/**",
	// Telemetry / crash / APM databases
	"**/beacon_db_*",
	"**/bugly_db_*",
	"**/APMStorageDatabase*",
}

var skipWalkDirsWhenExcludeCache = map[string]bool{
	"cache":         true,
	"code_cache":    true,
	"no_backup":     true,
	"Cache":         true,
	"Code Cache":    true,
	"GPUCache":      true,
	"CacheStorage":  true,
	"HTTP Cache":    true,
	"ShaderCache":   true,
	"GrShaderCache": true,
	"diskcache":     true,
	"image_cache":   true,
	"video_cache":   true,
	"xlog":          true,
	"ijk_logs":      true,
	"app_blog_v3":   true,
	"ilinklog":      true,
	"c2c_temp":      true,
	"tmp":           true,
	"temp":          true,
	"oat":           true,
}

type pendingNewBase struct {
	DBPath  string
	IdxPath string
}

type appDBDeltaPlan struct {
	Records           []model.DBDeltaRecord
	ExcludeDBPaths    []string
	TempDeltaFiles    []string
	UsedIndexPaths    []string
	PendingNewBases   []pendingNewBase
	ReferencedBaseIDs map[string]bool
	TotalDeltaBytes   int64
	TotalOrigBytes    int64
}

func (p *appDBDeltaPlan) CleanupTempFiles() {
	for _, f := range p.TempDeltaFiles {
		_ = os.Remove(f)
	}
}

func findLargeSQLiteDBs(roots []string, excludeCache bool) []string {
	var found []string
	for _, root := range roots {
		if root == "" {
			continue
		}
		if _, err := os.Stat(root); err != nil {
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && excludeCache && skipWalkDirsWhenExcludeCache[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			if excludeCache {
				name := d.Name()
				if strings.HasPrefix(name, "beacon_db_") ||
					strings.HasPrefix(name, "bugly_db_") ||
					strings.HasPrefix(name, "APMStorageDatabase") {
					return nil
				}
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if dbdelta.IsLargeSQLiteCandidate(p, info, 0) {
				found = append(found, p)
			}
			return nil
		})
	}
	return found
}

func (e *Engine) prepareAppDBDeltas(repoID, pkg string, roots []string, excludeCache bool, repoSnapSet map[string]bool) appDBDeltaPlan {
	plan := appDBDeltaPlan{
		ReferencedBaseIDs: make(map[string]bool),
	}
	candidates := findLargeSQLiteDBs(roots, excludeCache)
	if len(candidates) == 0 {
		return plan
	}
	for _, absPath := range candidates {
		relPath := strings.TrimPrefix(filepath.ToSlash(absPath), "/")
		key := dbdelta.IndexKey(relPath)
		idxPath := filepath.Join(e.store.DBIndexDir(), repoID, pkg, key+".pidx")

		hdr, err := dbdelta.ReadIndexHeader(idxPath)
		baseValid := err == nil && hdr.BaseSnapshotID != "" && repoSnapSet[hdr.BaseSnapshotID]
		if !baseValid {
			plan.PendingNewBases = append(plan.PendingNewBases, pendingNewBase{DBPath: absPath, IdxPath: idxPath})
			continue
		}

		deltaName := fmt.Sprintf("dbdelta_%s_%s.pdelta", pkg, key)
		deltaFullPath := filepath.Join(e.store.MetaDir(), deltaName)
		res, derr := dbdelta.BuildDelta(absPath, idxPath, deltaFullPath, dbdelta.MaxDeltaRatio, dbdelta.MaxDeltasPerBase)
		if derr != nil || res.NeedNewBase {
			_ = os.Remove(deltaFullPath)
			if derr != nil {
				e.logEvent("warn", fmt.Sprintf("  %s 页级差异计算跳过 (%v)，本次将生成新基准", filepath.Base(absPath), derr))
			} else if res.Reason != "" {
				e.logEvent("info", fmt.Sprintf("  %s 自动滚动新基准 (%s)", filepath.Base(absPath), res.Reason))
			}
			plan.PendingNewBases = append(plan.PendingNewBases, pendingNewBase{DBPath: absPath, IdxPath: idxPath})
			continue
		}

		plan.Records = append(plan.Records, model.DBDeltaRecord{
			RelPath:        relPath,
			BaseSnapshotID: res.BaseSnapshotID,
			DeltaFile:      deltaName,
			PageSize:       res.PageSize,
			FinalSize:      res.FinalSize,
			FinalSHA256:    res.FinalSHA256,
			ChangedPages:   res.ChangedPages,
			TotalPages:     res.TotalPages,
			DeltaBytes:     res.DeltaBytes,
		})
		plan.ExcludeDBPaths = append(plan.ExcludeDBPaths, absPath)
		plan.TempDeltaFiles = append(plan.TempDeltaFiles, deltaFullPath)
		plan.UsedIndexPaths = append(plan.UsedIndexPaths, idxPath)
		plan.ReferencedBaseIDs[res.BaseSnapshotID] = true
		plan.TotalDeltaBytes += res.DeltaBytes
		plan.TotalOrigBytes += res.FinalSize
	}
	return plan
}

func findStagedMetaFile(stageDir, fileName string) string {
	var found string
	_ = filepath.WalkDir(stageDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) == "meta" && d.Name() == fileName {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// reconstructDBDeltas fetches the base SQLite file(s) from their base snapshot(s), applies each
// 4 KiB page-level delta in place, strictly verifies the reconstructed SHA-256, and places the
// reconstructed database into stageDir/<RelPath> before SyncRestoreDir touches live app data.
func (e *Engine) reconstructDBDeltas(
	ctx context.Context,
	repo model.Repo,
	sec model.RepoSecrets,
	stageDir string,
	records []model.DBDeltaRecord,
) error {
	byBase := make(map[string][]model.DBDeltaRecord)
	for _, r := range records {
		byBase[r.BaseSnapshotID] = append(byBase[r.BaseSnapshotID], r)
	}
	for baseID, recs := range byBase {
		baseStage := filepath.Join(stageDir, "_dbbase_"+shortID(baseID))
		includes := make([]string, 0, len(recs))
		for _, r := range recs {
			includes = append(includes, "/"+strings.TrimPrefix(r.RelPath, "/"))
		}
		if err := e.restic.RestoreInclude(ctx, repo, sec, baseID, baseStage, includes); err != nil {
			_ = os.RemoveAll(baseStage)
			return fmt.Errorf("拉取基准快照 %s 失败: %w", shortID(baseID), err)
		}
		for _, r := range recs {
			baseFile := filepath.Join(baseStage, filepath.FromSlash(strings.TrimPrefix(r.RelPath, "/")))
			if _, err := os.Stat(baseFile); err != nil {
				_ = os.RemoveAll(baseStage)
				return fmt.Errorf("基准快照 %s 中未找到数据库 %s", shortID(baseID), filepath.Base(r.RelPath))
			}
			deltaFile := findStagedMetaFile(stageDir, r.DeltaFile)
			if deltaFile == "" {
				_ = os.RemoveAll(baseStage)
				return fmt.Errorf("当前快照中未找到差异文件 %s", r.DeltaFile)
			}
			if err := dbdelta.ApplyDelta(baseFile, deltaFile, r.FinalSize, r.FinalSHA256); err != nil {
				_ = os.RemoveAll(baseStage)
				return fmt.Errorf("还原 %s 失败: %w", filepath.Base(r.RelPath), err)
			}
			dstFile := filepath.Join(stageDir, filepath.FromSlash(strings.TrimPrefix(r.RelPath, "/")))
			if err := os.MkdirAll(filepath.Dir(dstFile), 0o700); err != nil {
				_ = os.RemoveAll(baseStage)
				return err
			}
			_ = os.Remove(dstFile)
			if err := os.Rename(baseFile, dstFile); err != nil {
				_ = os.RemoveAll(baseStage)
				return fmt.Errorf("移动还原后的数据库失败: %w", err)
			}
		}
		_ = os.RemoveAll(baseStage)
	}
	return nil
}

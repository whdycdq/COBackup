package android

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"cobackup/daemon/internal/model"
)

// BrowseStorage lists files and subdirectories under dirPath (defaults to /data/media/0).
func BrowseStorage(ctx context.Context, dirPath string) ([]model.StorageEntry, string, error) {
	p := strings.TrimSpace(dirPath)
	if p == "" || p == "/sdcard" || p == "/storage/emulated/0" {
		p = "/data/media/0"
	}
	p = filepath.Clean(p)
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, p, fmt.Errorf("读取目录 %s 失败: %w", p, err)
	}
	out := make([]model.StorageEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		info, _ := e.Info()
		var sz, mod int64
		if info != nil {
			sz = info.Size()
			mod = info.ModTime().Unix()
		}
		out = append(out, model.StorageEntry{
			Name:      name,
			Path:      filepath.Join(p, name),
			IsDir:     e.IsDir(),
			SizeBytes: sz,
			ModTime:   mod,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, p, nil
}

// NormalizeStoragePath maps /sdcard/... and /storage/emulated/0/... to /data/media/0/...
// so init mount namespace backup/restore paths stay consistent.
func NormalizeStoragePath(raw string) string {
	p := strings.TrimSpace(raw)
	switch {
	case p == "/sdcard":
		return "/data/media/0"
	case strings.HasPrefix(p, "/sdcard/"):
		return "/data/media/0/" + strings.TrimPrefix(p, "/sdcard/")
	case p == "/storage/emulated/0":
		return "/data/media/0"
	case strings.HasPrefix(p, "/storage/emulated/0/"):
		return "/data/media/0/" + strings.TrimPrefix(p, "/storage/emulated/0/")
	default:
		return filepath.Clean(p)
	}
}

// FixMediaStorageOwnership ensures files restored under /data/media/0 (or /sdcard) are readable/writable by Android apps.
func FixMediaStorageOwnership(ctx context.Context, targetPath string) {
	norm := NormalizeStoragePath(targetPath)
	if !strings.HasPrefix(norm, "/data/media/") {
		return
	}
	_, _, _ = RunOutput(ctx, 120*time.Second, true, "chown", "-R", "1023:1023", norm)
	_, _, _ = RunOutput(ctx, 120*time.Second, true, "chmod", "-R", "u+rwX,g+rwX", norm)
	_, _, _ = RunOutput(ctx, 120*time.Second, true, "restorecon", "-R", norm)
}

// QueryLocalDiskSpace queries total/free/used bytes of the filesystem containing localPath via `df -k`.
func QueryLocalDiskSpace(ctx context.Context, localPath string) (total, free, used uint64) {
	probe := NormalizeStoragePath(localPath)
	for probe != "/" && probe != "." && !PathExistsInInitNS(ctx, probe) {
		probe = filepath.Dir(probe)
	}
	out, _, err := RunOutput(ctx, 5*time.Second, true, "df", "-k", probe)
	if err != nil {
		return 0, 0, 0
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return 0, 0, 0
	}
	fields := strings.Fields(lines[len(lines)-1])
	// Standard POSIX df -k output: Filesystem 1K-blocks Used Available Use% Mounted
	if len(fields) >= 4 {
		tKB, e1 := strconv.ParseUint(fields[1], 10, 64)
		uKB, e2 := strconv.ParseUint(fields[2], 10, 64)
		aKB, e3 := strconv.ParseUint(fields[3], 10, 64)
		if e1 == nil && e2 == nil && e3 == nil {
			return tKB * 1024, aKB * 1024, uKB * 1024
		}
	}
	return 0, 0, 0
}

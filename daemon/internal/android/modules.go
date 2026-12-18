package android

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"cobackup/daemon/internal/model"
)

const KsuModulesDir = "/data/adb/modules"
const KsuModulesUpdateDir = "/data/adb/modules_update"

// ListKsuModules scans /data/adb/modules/* and parses module.prop + disk usage.
func ListKsuModules(ctx context.Context) ([]model.KsuModuleInfo, error) {
	entries, err := os.ReadDir(KsuModulesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.KsuModuleInfo{}, nil
		}
		return nil, err
	}
	var out []model.KsuModuleInfo
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		modPath := filepath.Join(KsuModulesDir, e.Name())
		propPath := filepath.Join(modPath, "module.prop")
		props := parseModuleProp(propPath)
		id := props["id"]
		if id == "" {
			id = e.Name()
		}
		name := props["name"]
		if name == "" {
			name = id
		}
		_, disableErr := os.Stat(filepath.Join(modPath, "disable"))
		info := model.KsuModuleInfo{
			ID:          id,
			Name:        name,
			Version:     props["version"],
			VersionCode: props["versionCode"],
			Author:      props["author"],
			Description: props["description"],
			Enabled:     os.IsNotExist(disableErr),
			Path:        modPath,
			SizeBytes:   dirSizeBytes(modPath),
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// RestoreKsuModule copies a staged module directory into /data/adb/modules/<id> (or modules_update/<id>),
// sets root ownership (including symlinks) + executable permissions on scripts/binaries,
// and applies KernelSU's default SELinux context (u:object_r:system_file:s0).
// IMPORTANT: Never run `restorecon -R` under /data/adb/modules because Android's file_contexts
// maps /data/adb(/.*)? to u:object_r:adb_data_file:s0, which breaks OverlayFS/Magic Mount reads
// from system_server (e.g. FontManagerService hanging on boot when mounting font modules).
func RestoreKsuModule(ctx context.Context, srcDir, moduleID string, stageOnly bool) error {
	if !PathExistsInInitNS(ctx, srcDir) {
		return fmt.Errorf("快照中未找到模块目录: %s", srcDir)
	}
	root := KsuModulesDir
	if stageOnly {
		root = KsuModulesUpdateDir
	}
	target := filepath.Join(root, moduleID)
	if err := SyncRestoreDir(ctx, srcDir, target, false); err != nil {
		return err
	}
	if _, _, err := RunOutput(ctx, 30*time.Second, true, "chown", "-Rh", "0:0", target); err != nil {
		_, _, _ = RunOutput(ctx, 30*time.Second, true, "chown", "-R", "0:0", target)
	}
	_, _, _ = RunOutput(ctx, 30*time.Second, true, "chmod", "0755", target)
	// Ensure shell scripts and binaries under bin/ remain executable
	fixExec := fmt.Sprintf(`find "%s" -type f \( -name "*.sh" -o -path "*/bin/*" -o -path "*/system/bin/*" -o -path "*/system/xbin/*" \) -exec chmod 0755 {} \; 2>/dev/null || true`, target)
	_, _, _ = RunOutput(ctx, 30*time.Second, true, "sh", "-c", fixExec)
	if _, _, err := RunOutput(ctx, 30*time.Second, true, "chcon", "-Rh", "u:object_r:system_file:s0", target); err != nil {
		_, _, _ = RunOutput(ctx, 30*time.Second, true, "chcon", "-R", "u:object_r:system_file:s0", target)
	}
	// If the module overlays system APKs/overlays/framework, clear Android's parsed package cache
	// so replaced packages (e.g. InstallerX Revived) are re-parsed cleanly on next boot.
	if moduleTouchesPackages(target) {
		ClearPackageCache(ctx)
		if data, readErr := os.ReadFile(filepath.Join(target, "post-fs-data.sh")); readErr == nil &&
			strings.Contains(string(data), ".refresh-package-cache") {
			_ = os.WriteFile(filepath.Join(target, ".refresh-package-cache"), nil, 0o644)
			_, _, _ = RunOutput(ctx, 5*time.Second, true, "chcon", "u:object_r:system_file:s0", filepath.Join(target, ".refresh-package-cache"))
		}
	}
	return nil
}

var (
	reAdbPath = regexp.MustCompile(`/data/adb/[A-Za-z0-9._/\-]+`)

	// Reserved / shared /data/adb top-level entries that must never be pulled in wholesale.
	reservedAdbTop = map[string]bool{
		"modules":          true,
		"modules_update":   true,
		"ksu":              true,
		"magisk":           true,
		"ap":               true,
		"cobackup":         true,
		"csu":              true,
		"csud":             true,
		"ksud":             true,
		"apd":              true,
		"magisk.db":        true,
		"metamodule":       true,
		"bin":              true,
		"service.d":        true,
		"post-fs-data.d":   true,
		"boot-completed.d": true,
		"nomount":          true,
		"tr":               true,
	}

	// Curated companion data/script locations for well-known KernelSU/Magisk modules.
	knownModuleCompanions = map[string][]string{
		"adguardhome":       {"/data/adb/agh", "/data/adb/AdGuardHome"},
		"box_for_root":      {"/data/adb/box", "/data/adb/service.d/box_service.sh", "/data/adb/ksu/service.d/box_service.sh"},
		"box_for_magisk":    {"/data/adb/box", "/data/adb/service.d/box_service.sh"},
		"zygisk_lsposed":    {"/data/adb/lspd"},
		"riru_lsposed":      {"/data/adb/lspd"},
		"zygisksu":          {"/data/adb/zygisksu"},
		"rezygisk":          {"/data/adb/rezygisk"},
		"tricky_store":      {"/data/adb/tricky_store"},
		"shamiko":           {"/data/adb/shamiko"},
		"playintegrityfix":  {"/data/adb/pif.json"},
		"playintegrityfork": {"/data/adb/pif.json"},
		"hybrid_mount":      {"/data/adb/hybrid-mount"},
		"susfs4ksu":         {"/data/adb/susfs4ksu"},
		"bindhosts":         {"/data/adb/bindhosts"},
		"clash_for_magisk":  {"/data/adb/clash"},
		"magisk-tailscaled": {"/data/adb/tailscale"},
	}
)

// NormalizeAdbCompanionPath normalizes a raw /data/adb/... reference into either:
//   - an exact hook script under /data/adb/{service.d,post-fs-data.d,boot-completed.d,ksu/service.d}/<file>, or
//   - the top-level module data directory/file /data/adb/<name>,
// returning "" if the path belongs to a reserved shared/system directory.
func NormalizeAdbCompanionPath(raw string) string {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimRight(raw, "/")))
	if !strings.HasPrefix(clean, "/data/adb/") {
		return ""
	}
	rel := strings.TrimPrefix(clean, "/data/adb/")
	parts := strings.Split(rel, "/")
	if len(parts) == 0 || parts[0] == "" || strings.HasPrefix(parts[0], ".") {
		return ""
	}
	top := parts[0]
	// Allow specific hook scripts inside *.d/ directories (never the whole directory).
	switch top {
	case "service.d", "post-fs-data.d", "boot-completed.d":
		if len(parts) >= 2 && parts[1] != "" && !strings.HasPrefix(parts[1], ".") {
			return "/data/adb/" + top + "/" + parts[1]
		}
		return ""
	case "ksu":
		if len(parts) >= 3 && (parts[1] == "service.d" || parts[1] == "post-fs-data.d" || parts[1] == "boot-completed.d") &&
			parts[2] != "" && !strings.HasPrefix(parts[2], ".") {
			return "/data/adb/ksu/" + parts[1] + "/" + parts[2]
		}
		return ""
	}
	if reservedAdbTop[top] {
		return ""
	}
	return "/data/adb/" + top
}

// FindScriptReferencedModuleCompanionPaths scans only top-level shell scripts in modPath
// for /data/adb/... references (without checking existence). Used on restore to warn accurately
// when an older snapshot omitted a companion directory/script required by the module.
func FindScriptReferencedModuleCompanionPaths(modPath string) []string {
	seen := make(map[string]bool)
	entries, err := os.ReadDir(modPath)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".sh") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(modPath, e.Name()))
			if err != nil || len(b) > 256*1024 {
				continue
			}
			for _, m := range reAdbPath.FindAllString(string(b), -1) {
				if norm := NormalizeAdbCompanionPath(m); norm != "" {
					seen[norm] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// FindReferencedModuleCompanionPaths returns deduplicated /data/adb/... companion paths
// referenced by known mappings or top-level shell scripts in modPath (without checking existence).
func FindReferencedModuleCompanionPaths(modID, modPath string) []string {
	seen := make(map[string]bool)
	if list, ok := knownModuleCompanions[strings.ToLower(strings.TrimSpace(modID))]; ok {
		for _, p := range list {
			if norm := NormalizeAdbCompanionPath(p); norm != "" {
				seen[norm] = true
			}
		}
	}
	for _, p := range FindScriptReferencedModuleCompanionPaths(modPath) {
		seen[p] = true
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// DiscoverModuleCompanionPaths returns the subset of FindReferencedModuleCompanionPaths
// that currently exist on disk.
func DiscoverModuleCompanionPaths(modID, modPath string) []string {
	var existing []string
	for _, p := range FindReferencedModuleCompanionPaths(modID, modPath) {
		if _, err := os.Lstat(p); err == nil {
			existing = append(existing, p)
		}
	}
	return existing
}

// RestoreModuleCompanionPaths restores each companion /data/adb/... directory or file from stageDir.
func RestoreModuleCompanionPaths(ctx context.Context, stageDir string, paths []string) (restored []string, warnings []string) {
	for _, p := range paths {
		norm := NormalizeAdbCompanionPath(p)
		if norm == "" {
			continue
		}
		src := filepath.Join(stageDir, filepath.FromSlash(strings.TrimPrefix(norm, "/")))
		info, err := os.Lstat(src)
		if err != nil {
			continue
		}
		if info.IsDir() {
			if err := SyncRestoreDir(ctx, src, norm, false); err != nil {
				warnings = append(warnings, fmt.Sprintf("恢复伴随目录 %s 失败: %v", norm, err))
				continue
			}
			if _, _, err := RunOutput(ctx, 30*time.Second, true, "chown", "-Rh", "0:0", norm); err != nil {
				_, _, _ = RunOutput(ctx, 30*time.Second, true, "chown", "-R", "0:0", norm)
			}
			fixExec := fmt.Sprintf(`find "%s" -type f \( -name "*.sh" -o -path "*/bin/*" \) -exec chmod 0755 {} \; 2>/dev/null || true`, norm)
			_, _, _ = RunOutput(ctx, 30*time.Second, true, "sh", "-c", fixExec)
			ctxLabel := "u:object_r:adb_data_file:s0"
			if norm == "/data/adb/lspd" {
				ctxLabel = "u:object_r:system_file:s0"
			}
			if _, _, err := RunOutput(ctx, 30*time.Second, true, "chcon", "-Rh", ctxLabel, norm); err != nil {
				_, _, _ = RunOutput(ctx, 30*time.Second, true, "chcon", "-R", ctxLabel, norm)
			}
			restored = append(restored, norm)
		} else {
			parent := filepath.Dir(norm)
			if _, stderr, err := RunOutput(ctx, 10*time.Second, true, "mkdir", "-p", parent); err != nil {
				warnings = append(warnings, fmt.Sprintf("创建目录 %s 失败: %v (%s)", parent, err, strings.TrimSpace(stderr)))
				continue
			}
			if _, stderr, err := RunOutput(ctx, 15*time.Second, true, "cp", "-a", src, norm); err != nil {
				warnings = append(warnings, fmt.Sprintf("恢复伴随文件 %s 失败: %v (%s)", norm, err, strings.TrimSpace(stderr)))
				continue
			}
			_, _, _ = RunOutput(ctx, 5*time.Second, true, "chown", "0:0", norm)
			if strings.HasSuffix(norm, ".sh") || strings.Contains(norm, ".d/") {
				_, _, _ = RunOutput(ctx, 5*time.Second, true, "chmod", "0755", norm)
			}
			_, _, _ = RunOutput(ctx, 5*time.Second, true, "chcon", "u:object_r:adb_data_file:s0", norm)
			restored = append(restored, norm)
		}
	}
	return restored, warnings
}

func moduleTouchesPackages(modDir string) bool {
	found := false
	_ = filepath.WalkDir(modDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		switch d.Name() {
		case "app", "priv-app", "overlay", "framework":
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// ClearPackageCache removes cached parsed package manifests so Android re-parses overlaid APKs on next boot.
func ClearPackageCache(ctx context.Context) {
	_, _, _ = RunOutput(ctx, 15*time.Second, true, "sh", "-c",
		`[ -d /data/system/package_cache ] && find /data/system/package_cache -mindepth 1 -maxdepth 1 -exec rm -rf -- {} + 2>/dev/null || true`)
}

func parseModuleProp(path string) map[string]string {
	res := make(map[string]string)
	f, err := os.Open(path)
	if err != nil {
		return res
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			res[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return res
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

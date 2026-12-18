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
const AdbRollbackDir = "/data/media/0/COBackup_Rollback"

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

// MoveOrCopyPreserve moves src to dst atomically on the same filesystem (preserving 100% of
// per-file SELinux contexts, xattrs such as trusted.overlay.*, security.capability, ACLs,
// modes, ownership, mtimes, and symlinks — unlike toybox `cp -a` which strips xattrs/SELinux).
// Falls back to `cp -a --preserve=motcxa` if src and dst are on different filesystems.
// Caller MUST create a rollback archive before calling this when dst already exists.
func MoveOrCopyPreserve(ctx context.Context, src, dst string) error {
	parent := filepath.Dir(dst)
	if _, stderr, err := RunOutput(ctx, 10*time.Second, true, "mkdir", "-p", parent); err != nil {
		return fmt.Errorf("mkdir %s: %w (%s)", parent, err, strings.TrimSpace(stderr))
	}
	script := fmt.Sprintf(
		`rm -rf "%s" && mv "%s" "%s" 2>/dev/null || { rm -rf "%s" && cp -a --preserve=motcxa "%s" "%s" 2>/dev/null; } || { rm -rf "%s" && cp -a "%s" "%s"; }`,
		dst, src, dst,
		dst, src, dst,
		dst, src, dst,
	)
	if _, stderr, err := RunOutput(ctx, 180*time.Second, true, "sh", "-c", script); err != nil {
		return fmt.Errorf("move/copy %s -> %s: %w (%s)", src, dst, err, strings.TrimSpace(stderr))
	}
	return nil
}

// CreateAdbRollbackArchive saves all currently-existing /data/adb/... paths into a compressed
// tar.gz archive OUTSIDE /data/adb (under /data/media/0/COBackup_Rollback/<opID>.tar.gz) before
// any destructive overwrite. Returns ("", nil) if none of the target paths currently exist.
// If any target exists and archiving fails, returns an error so the caller MUST abort restore.
func CreateAdbRollbackArchive(ctx context.Context, opID string, absPaths []string) (string, error) {
	seen := make(map[string]bool)
	var rels []string
	for _, p := range absPaths {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimRight(p, "/")))
		if !strings.HasPrefix(clean, "/data/adb/") {
			continue
		}
		rel := strings.TrimPrefix(clean, "/data/adb/")
		if rel == "" || strings.Contains(rel, "..") || seen[rel] {
			continue
		}
		if _, err := os.Lstat(clean); err == nil {
			seen[rel] = true
			rels = append(rels, rel)
		}
	}
	if len(rels) == 0 {
		return "", nil
	}
	sort.Strings(rels)

	if _, stderr, err := RunOutput(ctx, 10*time.Second, true, "mkdir", "-p", AdbRollbackDir); err != nil {
		return "", fmt.Errorf("无法创建回滚目录 %s: %w (%s)", AdbRollbackDir, err, strings.TrimSpace(stderr))
	}
	outPath := filepath.Join(AdbRollbackDir, opID+".tar.gz")
	// Quote relative paths safely for shell invocation
	var quoted []string
	for _, r := range rels {
		quoted = append(quoted, `"`+strings.ReplaceAll(r, `"`, `\"`)+`"`)
	}
	relArgs := strings.Join(quoted, " ")
	script := fmt.Sprintf(
		`(tar --selinux -cf - -C /data/adb %s 2>/dev/null || tar -cf - -C /data/adb %s 2>/dev/null) | gzip -c > "%s"`,
		relArgs, relArgs, outPath,
	)
	if _, stderr, err := RunOutput(ctx, 180*time.Second, true, "sh", "-c", script); err != nil {
		_ = os.Remove(outPath)
		return "", fmt.Errorf("生成回滚包失败（已中止还原以保护现有模块）: %w (%s)", err, strings.TrimSpace(stderr))
	}
	info, err := os.Stat(outPath)
	if err != nil || info.Size() == 0 {
		_ = os.Remove(outPath)
		return "", fmt.Errorf("生成的回滚包为空（已中止还原以保护现有模块）")
	}
	_, _, _ = RunOutput(ctx, 5*time.Second, true, "chown", "1023:1023", AdbRollbackDir, outPath)
	return outPath, nil
}

// fixLegacyModuleSelinux upgrades a restored module whose root context was saved as
// u:object_r:adb_data_file:s0 (from an older broken restorecon snapshot) back to
// u:object_r:system_file:s0 so OverlayFS/Magic Mount cannot trigger a FontManagerService bootloop.
// Valid per-file contexts (system_file, vendor_file, ksu_file, etc.) are left untouched.
func fixLegacyModuleSelinux(ctx context.Context, modDir string) {
	if readSelinuxViaLs(ctx, modDir) == "u:object_r:adb_data_file:s0" {
		if _, _, err := RunOutput(ctx, 30*time.Second, true, "chcon", "-Rh", "u:object_r:system_file:s0", modDir); err != nil {
			_, _, _ = RunOutput(ctx, 30*time.Second, true, "chcon", "-R", "u:object_r:system_file:s0", modDir)
		}
	}
}

// RestoreKsuModule atomically moves a staged module directory into /data/adb/modules/<id>
// (or modules_update/<id>), preserving exact per-file SELinux contexts, xattrs, ownership,
// and permissions restored by restic (no blanket restorecon or blanket chcon).
func RestoreKsuModule(ctx context.Context, srcDir, moduleID string, stageOnly bool) error {
	if !PathExistsInInitNS(ctx, srcDir) {
		return fmt.Errorf("快照中未找到模块目录: %s", srcDir)
	}
	root := KsuModulesDir
	if stageOnly {
		root = KsuModulesUpdateDir
	}
	target := filepath.Join(root, moduleID)
	if err := MoveOrCopyPreserve(ctx, srcDir, target); err != nil {
		return err
	}
	// Guard against legacy snapshots that had adb_data_file baked in from old restorecon
	fixLegacyModuleSelinux(ctx, target)
	// Ensure shell scripts and binaries under bin/ remain executable
	fixExec := fmt.Sprintf(`find "%s" -type f \( -name "*.sh" -o -path "*/bin/*" -o -path "*/system/bin/*" -o -path "*/system/xbin/*" \) -exec chmod +x {} \; 2>/dev/null || true`, target)
	_, _, _ = RunOutput(ctx, 30*time.Second, true, "sh", "-c", fixExec)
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

// RestoreModuleCompanionPaths restores each companion /data/adb/... directory or file from stageDir
// using MoveOrCopyPreserve so restic's exact per-file SELinux/xattr/mode metadata is preserved.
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
		if err := MoveOrCopyPreserve(ctx, src, norm); err != nil {
			warnings = append(warnings, fmt.Sprintf("恢复伴随路径 %s 失败: %v", norm, err))
			continue
		}
		if info.IsDir() {
			fixExec := fmt.Sprintf(`find "%s" -type f \( -name "*.sh" -o -path "*/bin/*" \) -exec chmod +x {} \; 2>/dev/null || true`, norm)
			_, _, _ = RunOutput(ctx, 30*time.Second, true, "sh", "-c", fixExec)
		} else if strings.HasSuffix(norm, ".sh") || strings.Contains(norm, ".d/") {
			_, _, _ = RunOutput(ctx, 5*time.Second, true, "chmod", "+x", norm)
		}
		restored = append(restored, norm)
	}
	return restored, warnings
}

// protectedLiveAdbTop are live root-manager / COBackup entries never overwritten during a full /data/adb restore.
var protectedLiveAdbTop = map[string]bool{
	"cobackup":       true,
	"modules_update": true,
	"ksud":           true,
	"csud":           true,
	"apd":            true,
	"ksu":            true,
	"csu":            true,
	"magisk":         true,
	"magisk.db":      true,
	"ap":             true,
	"metamodule":     true,
}

// PlanAdbEnvRestoreTargets returns the live /data/adb/... paths that will be overwritten by stageDir/data/adb.
func PlanAdbEnvRestoreTargets(stageDir string) []string {
	adbSrc := filepath.Join(stageDir, "data", "adb")
	entries, err := os.ReadDir(adbSrc)
	if err != nil {
		return nil
	}
	var targets []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || protectedLiveAdbTop[name] {
			continue
		}
		if name == "modules" && e.IsDir() {
			mods, _ := os.ReadDir(filepath.Join(adbSrc, "modules"))
			for _, m := range mods {
				if strings.HasPrefix(m.Name(), ".") || m.Name() == "cobackup" {
					continue
				}
				targets = append(targets, "/data/adb/modules/"+m.Name())
			}
			continue
		}
		targets = append(targets, "/data/adb/"+name)
	}
	sort.Strings(targets)
	return targets
}

// RestoreAdbEnvTree overlays a staged /data/adb snapshot onto the live /data/adb tree without wiping
// unrelated entries and without touching the running Root daemon or COBackup itself.
func RestoreAdbEnvTree(ctx context.Context, stageDir string) (restored []string, warnings []string, err error) {
	adbSrc := filepath.Join(stageDir, "data", "adb")
	if !PathExistsInInitNS(ctx, adbSrc) {
		return nil, nil, fmt.Errorf("快照中未找到 /data/adb 目录")
	}
	targets := PlanAdbEnvRestoreTargets(stageDir)
	needPkgCacheClear := false
	for _, dst := range targets {
		src := filepath.Join(stageDir, filepath.FromSlash(strings.TrimPrefix(dst, "/")))
		if err := MoveOrCopyPreserve(ctx, src, dst); err != nil {
			warnings = append(warnings, fmt.Sprintf("恢复 %s 失败: %v", dst, err))
			continue
		}
		if strings.HasPrefix(dst, "/data/adb/modules/") {
			fixLegacyModuleSelinux(ctx, dst)
			fixExec := fmt.Sprintf(`find "%s" -type f \( -name "*.sh" -o -path "*/bin/*" -o -path "*/system/bin/*" -o -path "*/system/xbin/*" \) -exec chmod +x {} \; 2>/dev/null || true`, dst)
			_, _, _ = RunOutput(ctx, 30*time.Second, true, "sh", "-c", fixExec)
			if moduleTouchesPackages(dst) {
				needPkgCacheClear = true
				if data, readErr := os.ReadFile(filepath.Join(dst, "post-fs-data.sh")); readErr == nil &&
					strings.Contains(string(data), ".refresh-package-cache") {
					_ = os.WriteFile(filepath.Join(dst, ".refresh-package-cache"), nil, 0o644)
					_, _, _ = RunOutput(ctx, 5*time.Second, true, "chcon", "u:object_r:system_file:s0", filepath.Join(dst, ".refresh-package-cache"))
				}
			}
		} else if strings.HasSuffix(dst, ".d") {
			fixExec := fmt.Sprintf(`find "%s" -maxdepth 1 -type f -name "*.sh" -exec chmod +x {} \; 2>/dev/null || true`, dst)
			_, _, _ = RunOutput(ctx, 10*time.Second, true, "sh", "-c", fixExec)
		}
		restored = append(restored, dst)
	}
	if needPkgCacheClear {
		ClearPackageCache(ctx)
	}
	return restored, warnings, nil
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

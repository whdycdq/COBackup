package android

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	return nil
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

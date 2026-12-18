package android

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cobackup/daemon/internal/model"
)

// ProtectedPackages are never force-stopped during backup.
var ProtectedPackages = map[string]bool{
	"dev.cobackup":                        true,
	"android":                             true,
	"com.android.systemui":                true,
	"com.android.phone":                   true,
	"com.android.shell":                   true,
	"com.android.settings":                true,
	"com.android.providers.settings":      true,
	"com.android.providers.media":         true,
	"com.android.providers.media.module":  true,
	"com.android.networkstack":            true,
	"com.android.bluetooth":               true,
	"me.weishu.kernelsu":                  true,
	"com.rifsxd.ksunext":                  true,
	"com.topjohnwu.magisk":                true,
	"me.bmax.apatch":                      true,
	"io.github.vvb2060.magisk":            true,
	"com.oplus.systemui":                  true,
	"com.coloros.systemui":                true,
}

var (
	reVersionCode  = regexp.MustCompile(`versionCode=(\d+)`)
	reVersionName  = regexp.MustCompile(`versionName=([^\s\r\n]+)`)
	reInstaller    = regexp.MustCompile(`installerPackageName=([^\s\r\n]+)`)
	reUserID       = regexp.MustCompile(`(?:userId|appId)=(\d+)`)
	reRuntimePerm  = regexp.MustCompile(`^\s*([a-zA-Z0-9_.\-]+):\s*granted=(true|false)`)
	reSessionID    = regexp.MustCompile(`\[(\d+)\]`)
	reAppOpLine    = regexp.MustCompile(`^([A-Z0-9_]+):\s*(allow|ignore|deny|foreground|default)\b`)
)

// ListUserPackages lists third-party installed packages for userID.
func ListUserPackages(ctx context.Context, userID int) ([]string, error) {
	out, stderr, err := RunOutput(ctx, 15*time.Second, false, "pm", "list", "packages", "-3", "--user", strconv.Itoa(userID))
	if err != nil {
		return nil, fmt.Errorf("pm list packages: %w (%s)", err, strings.TrimSpace(stderr))
	}
	var pkgs []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package:") {
			pkg := strings.TrimPrefix(line, "package:")
			if pkg != "" && pkg != "dev.cobackup" {
				pkgs = append(pkgs, pkg)
			}
		}
	}
	return pkgs, nil
}

// IsAppRunning checks whether a package has any running process, with a strict 3-second timeout
// so uninterruptible (D-state) processes can never stall the backup pipeline.
func IsAppRunning(ctx context.Context, pkg string) bool {
	out, _, err := RunOutput(ctx, 3*time.Second, false, "pidof", pkg)
	if err == nil && strings.TrimSpace(out) != "" {
		return true
	}
	// Fallback: check process via ps -A -o NAME= with 3s timeout
	out, _, err = RunOutput(ctx, 3*time.Second, false, "sh", "-c", fmt.Sprintf(`pidof -s "%s" 2>/dev/null`, pkg))
	return err == nil && strings.TrimSpace(out) != ""
}

// QuiesceApp safely stops an app before reading/writing its SQLite/data directories.
// Returns (stopped, reason).
func QuiesceApp(ctx context.Context, pkg string, userID int, activeVPNPkg string) (bool, string) {
	if ProtectedPackages[pkg] {
		return false, "protected system/root package (online backup)"
	}
	if activeVPNPkg != "" && pkg == activeVPNPkg {
		return false, "active VPN owner (online backup to keep network alive)"
	}
	if !IsAppRunning(ctx, pkg) {
		return false, "not running"
	}
	_, stderr, err := RunOutput(ctx, 5*time.Second, false, "am", "force-stop", "--user", strconv.Itoa(userID), pkg)
	if err != nil {
		return false, fmt.Sprintf("force-stop warning: %v (%s)", err, strings.TrimSpace(stderr))
	}
	// Brief settle for SQLite WAL flush
	time.Sleep(150 * time.Millisecond)
	return true, "stopped"
}

// GetApkPaths returns all APK paths (base + splits) for pkg.
func GetApkPaths(ctx context.Context, pkg string, userID int) []string {
	out, _, err := RunOutput(ctx, 8*time.Second, false, "pm", "path", "--user", strconv.Itoa(userID), pkg)
	if err != nil {
		out, _, err = RunOutput(ctx, 8*time.Second, false, "pm", "path", pkg)
		if err != nil {
			return nil
		}
	}
	var apks []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package:") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "package:"))
			if p != "" {
				apks = append(apks, p)
			}
		}
	}
	return apks
}

// PathExistsInInitNS checks if a path exists inside init's mount namespace.
func PathExistsInInitNS(ctx context.Context, p string) bool {
	if _, err := os.Stat(p); err == nil {
		return true
	}
	_, _, err := RunOutput(ctx, 3*time.Second, true, "test", "-e", p)
	return err == nil
}

// CollectAppMetadata extracts framework metadata, permissions, AppOps, Doze, Notification/Accessibility state.
func CollectAppMetadata(ctx context.Context, pkg, appLabel string, userID int) model.AppMetadata {
	meta := model.AppMetadata{
		PackageName:        pkg,
		AppLabel:           appLabel,
		UserID:             userID,
		Enabled:            true,
		BackupTime:         time.Now().UTC(),
		RuntimePermissions: map[string]bool{},
		AppOps:             map[string]string{},
		UIDAppOps:          map[string]string{},
	}

	meta.APKFiles = GetApkPaths(ctx, pkg, userID)

	// 1. dumpsys package <pkg>
	pkgDump, _, err := RunOutput(ctx, 10*time.Second, false, "dumpsys", "package", pkg)
	var appUID string
	if err == nil && pkgDump != "" {
		if m := reVersionCode.FindStringSubmatch(pkgDump); len(m) > 1 {
			meta.VersionCode, _ = strconv.ParseInt(m[1], 10, 64)
		}
		if m := reVersionName.FindStringSubmatch(pkgDump); len(m) > 1 {
			meta.VersionName = m[1]
		}
		if m := reInstaller.FindStringSubmatch(pkgDump); len(m) > 1 && m[1] != "null" {
			meta.Installer = m[1]
		}
		if m := reUserID.FindStringSubmatch(pkgDump); len(m) > 1 {
			appUID = m[1]
		}

		// Parse user block for enabled state and runtime permissions
		userHeader := fmt.Sprintf("User %d:", userID)
		inUserBlock := false
		inRuntimePerms := false
		for _, rawLine := range strings.Split(pkgDump, "\n") {
			trimmed := strings.TrimSpace(rawLine)
			if strings.HasPrefix(trimmed, "User ") && strings.Contains(trimmed, ":") {
				inUserBlock = strings.HasPrefix(trimmed, userHeader)
				inRuntimePerms = false
				if inUserBlock {
					if strings.Contains(trimmed, "enabled=2") || strings.Contains(trimmed, "enabled=3") || strings.Contains(trimmed, "enabled=4") {
						meta.Enabled = false
					}
				}
				continue
			}
			if !inUserBlock {
				continue
			}
			if strings.HasPrefix(trimmed, "runtime permissions:") {
				inRuntimePerms = true
				continue
			}
			if inRuntimePerms {
				if trimmed == "" || (!strings.Contains(trimmed, "granted=") && strings.HasSuffix(trimmed, ":")) {
					inRuntimePerms = false
					continue
				}
				if m := reRuntimePerm.FindStringSubmatch(rawLine); len(m) > 2 {
					meta.RuntimePermissions[m[1]] = m[2] == "true"
				}
			}
		}
	}

	// 2. AppOps (package scope)
	opsOut, _, err := RunOutput(ctx, 6*time.Second, false, "cmd", "appops", "get", "--user", strconv.Itoa(userID), pkg)
	if err == nil {
		parseAppOps(opsOut, meta.AppOps)
	}

	// 3. AppOps (UID scope)
	if appUID != "" {
		uidOpsOut, _, err := RunOutput(ctx, 6*time.Second, false, "cmd", "appops", "get", "--uid", appUID)
		if err == nil {
			parseAppOps(uidOpsOut, meta.UIDAppOps)
		}
	}

	// 4. Doze whitelist
	dozeOut, _, err := RunOutput(ctx, 5*time.Second, false, "dumpsys", "deviceidle", "whitelist")
	if err == nil {
		needle := "," + pkg + ","
		if strings.Contains(dozeOut, needle) {
			meta.DozeWhitelisted = true
		}
	}

	// 5. Notification listeners & Accessibility services
	nlOut, _, err := RunOutput(ctx, 4*time.Second, false, "settings", "get", "--user", strconv.Itoa(userID), "secure", "enabled_notification_listeners")
	if err == nil {
		meta.NotificationListeners = filterColonEntriesForPkg(nlOut, pkg)
	}
	a11yOut, _, err := RunOutput(ctx, 4*time.Second, false, "settings", "get", "--user", strconv.Itoa(userID), "secure", "enabled_accessibility_services")
	if err == nil {
		meta.AccessibilityServices = filterColonEntriesForPkg(a11yOut, pkg)
	}

	return meta
}

func parseAppOps(out string, dst map[string]string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Uid mode:") {
			continue
		}
		if m := reAppOpLine.FindStringSubmatch(line); len(m) > 2 {
			mode := m[2]
			if mode != "default" {
				dst[m[1]] = mode
			}
		}
	}
}

func filterColonEntriesForPkg(raw, pkg string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	prefix := pkg + "/"
	var res []string
	for _, part := range strings.Split(raw, ":") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, prefix) {
			res = append(res, part)
		}
	}
	return res
}

// InstallSplitApks copies all APKs to /data/local/tmp/cobackup_apk_<opid>, applies restorecon,
// and commits a single pm install session supporting base + split APKs.
func InstallSplitApks(ctx context.Context, opID string, apkPaths []string, installer string, userID int) error {
	if len(apkPaths) == 0 {
		return fmt.Errorf("no APK files found in snapshot")
	}
	tmpDir := filepath.Join("/data/local/tmp", "cobackup_apk_"+opID)
	_ = os.RemoveAll(tmpDir)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", tmpDir, err)
	}
	defer os.RemoveAll(tmpDir)

	var staged []string
	var totalSize int64
	for i, src := range apkPaths {
		dst := filepath.Join(tmpDir, fmt.Sprintf("%02d_%s", i, filepath.Base(src)))
		sz, err := copyFile(src, dst, 0o644)
		if err != nil {
			return fmt.Errorf("stage apk %s: %w", src, err)
		}
		totalSize += sz
		staged = append(staged, dst)
	}

	// Ensure system_server can read staged APKs under strict SELinux
	_, _, _ = RunOutput(ctx, 5*time.Second, true, "chmod", "0755", tmpDir)
	_, _, _ = RunOutput(ctx, 5*time.Second, true, "restorecon", "-R", tmpDir)

	// Create install session (try with installer first if requested, fallback without -i)
	createSession := func(withInstaller bool) (string, error) {
		args := []string{"install-create", "--user", strconv.Itoa(userID), "-r", "-d", "-S", strconv.FormatInt(totalSize, 10)}
		if withInstaller && installer != "" {
			args = append(args, "-i", installer)
		}
		out, stderr, err := RunOutput(ctx, 30*time.Second, false, "pm", args...)
		if err != nil {
			return "", fmt.Errorf("pm install-create: %w (%s %s)", err, strings.TrimSpace(out), strings.TrimSpace(stderr))
		}
		m := reSessionID.FindStringSubmatch(out)
		if len(m) < 2 {
			return "", fmt.Errorf("failed to parse session id from: %s", strings.TrimSpace(out))
		}
		return m[1], nil
	}

	sessionID, err := createSession(installer != "")
	if err != nil && installer != "" {
		sessionID, err = createSession(false)
	}
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if !committed {
			_, _, _ = RunOutput(ctx, 10*time.Second, false, "pm", "install-abandon", sessionID)
		}
	}()

	for i, apk := range staged {
		st, err := os.Stat(apk)
		if err != nil {
			return err
		}
		splitName := fmt.Sprintf("split_%02d.apk", i)
		if strings.Contains(strings.ToLower(filepath.Base(apk)), "base") {
			splitName = "base.apk"
		}
		out, stderr, err := RunOutput(ctx, 120*time.Second, false, "pm", "install-write", "-S", strconv.FormatInt(st.Size(), 10), sessionID, splitName, apk)
		if err != nil {
			return fmt.Errorf("pm install-write %s: %w (%s %s)", splitName, err, strings.TrimSpace(out), strings.TrimSpace(stderr))
		}
	}

	out, stderr, err := RunOutput(ctx, 180*time.Second, false, "pm", "install-commit", sessionID)
	if err != nil || !strings.Contains(out, "Success") {
		return fmt.Errorf("pm install-commit failed: %v (%s %s)", err, strings.TrimSpace(out), strings.TrimSpace(stderr))
	}
	committed = true
	return nil
}

// DataDirOwnership describes uid, gid, and SELinux context of an app's internal data dir.
type DataDirOwnership struct {
	UID     string
	GID     string
	Context string
}

// WaitForDataDir waits up to timeout for /data/user/<u>/<pkg> to be created by PackageManager.
func WaitForDataDir(ctx context.Context, pkg string, userID int, timeout time.Duration) (DataDirOwnership, error) {
	dir := fmt.Sprintf("/data/user/%d/%s", userID, pkg)
	deadline := time.Now().Add(timeout)
	for {
		if PathExistsInInitNS(ctx, dir) {
			return ReadDirOwnership(ctx, dir)
		}
		if time.Now().After(deadline) {
			return DataDirOwnership{}, fmt.Errorf("timeout waiting for data dir %s", dir)
		}
		select {
		case <-ctx.Done():
			return DataDirOwnership{}, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func ReadDirOwnership(ctx context.Context, dir string) (DataDirOwnership, error) {
	out, stderr, err := RunOutput(ctx, 5*time.Second, true, "stat", "-c", "%u %g %C", dir)
	if err == nil {
		fields := strings.Fields(strings.TrimSpace(out))
		if len(fields) >= 2 {
			own := DataDirOwnership{UID: fields[0], GID: fields[1]}
			if len(fields) >= 3 && fields[2] != "?" {
				own.Context = fields[2]
			}
			if own.Context == "" {
				own.Context = readSelinuxViaLs(ctx, dir)
			}
			return own, nil
		}
	}
	// Fallback without %C
	out2, stderr2, err2 := RunOutput(ctx, 5*time.Second, true, "stat", "-c", "%u %g", dir)
	if err2 != nil {
		return DataDirOwnership{}, fmt.Errorf("stat %s: %v (%s / %s)", dir, err2, strings.TrimSpace(stderr), strings.TrimSpace(stderr2))
	}
	fields := strings.Fields(strings.TrimSpace(out2))
	if len(fields) < 2 {
		return DataDirOwnership{}, fmt.Errorf("unexpected stat output for %s: %q", dir, out2)
	}
	return DataDirOwnership{
		UID:     fields[0],
		GID:     fields[1],
		Context: readSelinuxViaLs(ctx, dir),
	}, nil
}

func readSelinuxViaLs(ctx context.Context, dir string) string {
	out, _, err := RunOutput(ctx, 4*time.Second, true, "ls", "-Zd", dir)
	if err != nil {
		return ""
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) >= 1 && strings.Contains(fields[0], ":") {
		return fields[0]
	}
	return ""
}

// SyncRestoreDir replaces targetDir contents with srcDir contents inside init's mount namespace,
// while optionally preserving the `lib` symlink inside /data/user/<u>/<pkg>.
func SyncRestoreDir(ctx context.Context, srcDir, targetDir string, preserveLibSymlink bool) error {
	if !PathExistsInInitNS(ctx, srcDir) {
		return nil
	}
	// Create target dir if needed
	if _, stderr, err := RunOutput(ctx, 10*time.Second, true, "mkdir", "-p", targetDir); err != nil {
		return fmt.Errorf("mkdir %s: %w (%s)", targetDir, err, strings.TrimSpace(stderr))
	}
	// Clean existing entries except lib symlink (so native libs point to newly installed APK)
	var cleanScript string
	if preserveLibSymlink {
		cleanScript = fmt.Sprintf(`for f in "%s"/* "%s"/.[!.]* "%s"/..?*; do [ -e "$f" ] || [ -L "$f" ] || continue; b=$(basename "$f"); [ "$b" = "lib" ] && [ -L "$f" ] && continue; rm -rf "$f"; done`, targetDir, targetDir, targetDir)
	} else {
		cleanScript = fmt.Sprintf(`for f in "%s"/* "%s"/.[!.]* "%s"/..?*; do [ -e "$f" ] || [ -L "$f" ] || continue; rm -rf "$f"; done`, targetDir, targetDir, targetDir)
	}
	_, _, _ = RunOutput(ctx, 60*time.Second, true, "sh", "-c", cleanScript)

	// Copy contents preserving attributes and symlinks; skip copying old `lib` symlink if target already has one
	copyScript := fmt.Sprintf(`for f in "%s"/* "%s"/.[!.]* "%s"/..?*; do [ -e "$f" ] || [ -L "$f" ] || continue; b=$(basename "$f"); if [ "%v" = "true" ] && [ "$b" = "lib" ] && [ -L "%s/lib" ]; then continue; fi; cp -a "$f" "%s/"; done`,
		srcDir, srcDir, srcDir, preserveLibSymlink, targetDir, targetDir)
	_, stderr, err := RunOutput(ctx, 300*time.Second, true, "sh", "-c", copyScript)
	if err != nil {
		return fmt.Errorf("copy %s -> %s: %w (%s)", srcDir, targetDir, err, strings.TrimSpace(stderr))
	}
	return nil
}

// FixInternalOwnership restores UID/GID and SELinux MLS context on /data/user and /data/user_de directories.
// Uses -h (no-dereference) so symlinks (including dangling symlinks like WeChat's cso/scope/*)
// receive the app's exact MLS categories (e.g. :c156,c257,c512,c768), and NEVER runs restorecon
// after chcon because restorecon strips dynamic per-UID MLS categories on symlinks.
func FixInternalOwnership(ctx context.Context, dir string, own DataDirOwnership) error {
	if !PathExistsInInitNS(ctx, dir) {
		return nil
	}
	if own.UID != "" && own.GID != "" {
		if _, stderr, err := RunOutput(ctx, 180*time.Second, true, "chown", "-Rh", own.UID+":"+own.GID, dir); err != nil {
			return fmt.Errorf("chown -Rh %s: %w (%s)", dir, err, strings.TrimSpace(stderr))
		}
		// Restore Android's per-app cache GID (uid + 10000 = u0_aXXX_cache) on cache/code_cache dirs
		if uidNum, err := strconv.Atoi(own.UID); err == nil && uidNum >= 10000 {
			cacheGID := strconv.Itoa(uidNum + 10000)
			for _, sub := range []string{"cache", "code_cache"} {
				subPath := filepath.Join(dir, sub)
				if PathExistsInInitNS(ctx, subPath) {
					_, _, _ = RunOutput(ctx, 30*time.Second, true, "chown", "-Rh", own.UID+":"+cacheGID, subPath)
				}
			}
		}
	}
	if own.Context != "" {
		// Apply exact MLS context including symlinks (-h). Do NOT run restorecon afterward!
		if _, _, err := RunOutput(ctx, 180*time.Second, true, "chcon", "-Rh", own.Context, dir); err != nil {
			// Fallback if older toybox lacks -h on chcon
			_, _, _ = RunOutput(ctx, 180*time.Second, true, "chcon", "-R", own.Context, dir)
		}
	} else {
		_, _, _ = RunOutput(ctx, 180*time.Second, true, "restorecon", "-R", dir)
	}
	return nil
}

// FixExternalOwnership restores proper Android scoped-storage ownership and SELinux context
// on /data/media/<u>/Android/{data,obb,media}/<pkg>.
func FixExternalOwnership(ctx context.Context, kind, dir string, appUID string) {
	if !PathExistsInInitNS(ctx, dir) {
		return
	}
	// Android 11+ FUSE/sdcardfs numeric GIDs (more reliable than group names if /etc/group is minimal):
	// Android/data/<pkg>  -> <appUID>:1078 (ext_data_rw)
	// Android/obb/<pkg>   -> <appUID>:1079 (ext_obb_rw)
	// Android/media/<pkg> -> <appUID>:1023 (media_rw)
	owner := "1023:1023"
	if appUID != "" {
		switch kind {
		case "data":
			owner = appUID + ":1078"
		case "obb":
			owner = appUID + ":1079"
		case "media":
			owner = appUID + ":1023"
		}
	}
	if _, _, err := RunOutput(ctx, 120*time.Second, true, "chown", "-Rh", owner, dir); err != nil {
		if _, _, err2 := RunOutput(ctx, 120*time.Second, true, "chown", "-R", owner, dir); err2 != nil {
			_, _, _ = RunOutput(ctx, 120*time.Second, true, "chown", "-R", "1023:1023", dir)
		}
	}
	_, _, _ = RunOutput(ctx, 120*time.Second, true, "chmod", "-R", "u+rwX,g+rwX", dir)
	_, _, _ = RunOutput(ctx, 120*time.Second, true, "restorecon", "-R", dir)
}

// RestoreAppMetadata re-applies runtime permissions, AppOps, Doze whitelist,
// notification listeners, accessibility services, and enabled state.
func RestoreAppMetadata(ctx context.Context, meta model.AppMetadata, userID int, newUID string) []string {
	var warnings []string
	uStr := strconv.Itoa(userID)

	// 1. Runtime permissions
	for perm, granted := range meta.RuntimePermissions {
		if granted {
			if _, stderr, err := RunOutput(ctx, 4*time.Second, false, "pm", "grant", "--user", uStr, meta.PackageName, perm); err != nil {
				warnings = append(warnings, fmt.Sprintf("grant %s: %s", perm, strings.TrimSpace(stderr)))
			}
		} else {
			_, _, _ = RunOutput(ctx, 4*time.Second, false, "pm", "revoke", "--user", uStr, meta.PackageName, perm)
		}
	}

	// 2. AppOps (reset first, then re-apply package and UID scopes)
	_, _, _ = RunOutput(ctx, 5*time.Second, false, "cmd", "appops", "reset", "--user", uStr, meta.PackageName)
	for op, mode := range meta.AppOps {
		_, _, _ = RunOutput(ctx, 4*time.Second, false, "cmd", "appops", "set", "--user", uStr, meta.PackageName, op, mode)
	}
	if newUID != "" {
		for op, mode := range meta.UIDAppOps {
			_, _, _ = RunOutput(ctx, 4*time.Second, false, "cmd", "appops", "set", "--uid", newUID, op, mode)
		}
	}

	// 3. Doze whitelist
	if meta.DozeWhitelisted {
		_, _, _ = RunOutput(ctx, 4*time.Second, false, "dumpsys", "deviceidle", "whitelist", "+"+meta.PackageName)
	}

	// 4. Notification listeners (merge safely)
	if len(meta.NotificationListeners) > 0 {
		mergeSecureColonSetting(ctx, userID, "enabled_notification_listeners", meta.NotificationListeners)
	}

	// 5. Accessibility services (merge safely)
	if len(meta.AccessibilityServices) > 0 {
		mergeSecureColonSetting(ctx, userID, "enabled_accessibility_services", meta.AccessibilityServices)
		_, _, _ = RunOutput(ctx, 4*time.Second, false, "settings", "put", "--user", uStr, "secure", "accessibility_enabled", "1")
	}

	// 6. Disabled state
	if !meta.Enabled {
		_, _, _ = RunOutput(ctx, 4*time.Second, false, "pm", "disable-user", "--user", uStr, meta.PackageName)
	}

	return warnings
}

func mergeSecureColonSetting(ctx context.Context, userID int, key string, toAdd []string) {
	uStr := strconv.Itoa(userID)
	cur, _, err := RunOutput(ctx, 4*time.Second, false, "settings", "get", "--user", uStr, "secure", key)
	if err != nil {
		return
	}
	cur = strings.TrimSpace(cur)
	existing := make(map[string]bool)
	var list []string
	if cur != "" && cur != "null" {
		for _, p := range strings.Split(cur, ":") {
			p = strings.TrimSpace(p)
			if p != "" && !existing[p] {
				existing[p] = true
				list = append(list, p)
			}
		}
	}
	changed := false
	for _, item := range toAdd {
		if item != "" && !existing[item] {
			existing[item] = true
			list = append(list, item)
			changed = true
		}
	}
	if changed {
		_, _, _ = RunOutput(ctx, 4*time.Second, false, "settings", "put", "--user", uStr, "secure", key, strings.Join(list, ":"))
	}
}

// PostNotification sends a local Android notification using `cmd notification post`.
func PostNotification(ctx context.Context, tag, title, text string) {
	_, _, _ = RunOutput(ctx, 4*time.Second, false, "cmd", "notification", "post", "-t", title, tag, text)
}

func copyFile(src, dst string, mode os.FileMode) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return n, err
}

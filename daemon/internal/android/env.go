package android

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	wakeLockName   = "cobackup_job"
	wakeLockPath   = "/sys/power/wake_lock"
	wakeUnlockPath = "/sys/power/wake_unlock"
	cleanPath      = "/system/bin:/system/xbin:/product/bin:/apex/com.android.runtime/bin:/apex/com.android.art/bin:/vendor/bin:/data/adb/ksu/bin:/data/adb/magisk"
)

var (
	nsenterOnce sync.Once
	nsenterPath string
)

func detectNsenter() string {
	nsenterOnce.Do(func() {
		for _, p := range []string{"/system/bin/nsenter", "/vendor/bin/nsenter", "/data/adb/ksu/bin/nsenter", "/data/adb/magisk/busybox"} {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				if strings.HasSuffix(p, "nsenter") {
					nsenterPath = p
					return
				}
			}
		}
		if lp, err := exec.LookPath("nsenter"); err == nil {
			nsenterPath = lp
		}
	})
	return nsenterPath
}

// CleanEnv returns a sanitized environment for invoking Android framework tools
// (pm, am, cmd, dumpsys, settings) without LD_LIBRARY_PATH / LD_PRELOAD conflicts.
func CleanEnv(extra ...string) []string {
	env := []string{
		"PATH=" + cleanPath,
		"HOME=/data/local/tmp",
		"TMPDIR=/data/local/tmp",
		"ANDROID_ROOT=/system",
		"ANDROID_DATA=/data",
		"ANDROID_STORAGE=/storage",
		"ANDROID_ART_ROOT=/apex/com.android.art",
		"ANDROID_I18N_ROOT=/apex/com.android.i18n",
		"ANDROID_TZDATA_ROOT=/apex/com.android.tzdata",
	}
	for _, kv := range extra {
		if kv != "" {
			env = append(env, kv)
		}
	}
	return env
}

// NsenterCommand constructs an *exec.Cmd executing inside init's mount namespace (-t 1 -m)
// when nsenter is available on Android root.
func NsenterCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	ns := detectNsenter()
	var cmd *exec.Cmd
	if ns != "" {
		full := append([]string{"-t", "1", "-m", "--", name}, args...)
		cmd = exec.CommandContext(ctx, ns, full...)
	} else {
		cmd = exec.CommandContext(ctx, name, args...)
	}
	cmd.Env = CleanEnv()
	return cmd
}

// FrameworkCommand runs an Android framework tool (pm, am, cmd, dumpsys, settings)
// with a clean environment.
func FrameworkCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = CleanEnv()
	return cmd
}

// RunOutput runs a command with a timeout and returns combined stdout and stderr separately.
func RunOutput(ctx context.Context, timeout time.Duration, useNsenter bool, name string, args ...string) (string, string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if useNsenter {
		cmd = NsenterCommand(cctx, name, args...)
	} else {
		cmd = FrameworkCommand(cctx, name, args...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// WakeLock manages reference-counted kernel /sys/power/wake_lock acquisition.
type WakeLock struct {
	mu    sync.Mutex
	count int
}

func NewWakeLock() *WakeLock {
	return &WakeLock{}
}

func (w *WakeLock) Acquire() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.count++
	if w.count == 1 {
		if err := os.WriteFile(wakeLockPath, []byte(wakeLockName+"\n"), 0o644); err != nil {
			// Best effort: don't fail on non-Android hosts or kernels without sysfs wakelock
			return err
		}
	}
	return nil
}

func (w *WakeLock) Release() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.count <= 0 {
		w.count = 0
		return
	}
	w.count--
	if w.count == 0 {
		_ = os.WriteFile(wakeUnlockPath, []byte(wakeLockName+"\n"), 0o644)
	}
}

// ForceRelease clears any stale wake lock on daemon startup/shutdown.
func (w *WakeLock) ForceRelease() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.count = 0
	_ = os.WriteFile(wakeUnlockPath, []byte(wakeLockName+"\n"), 0o644)
}

func (w *WakeLock) IsHeld() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.count > 0
}

// IsCEUnlocked verifies that Credential-Encrypted storage for userId is decrypted and readable.
func IsCEUnlocked(ctx context.Context, userID int) bool {
	prop, _, err := RunOutput(ctx, 3*time.Second, false, "getprop", fmt.Sprintf("sys.user.%d.ce_available", userID))
	if err == nil && strings.TrimSpace(prop) == "true" {
		return true
	}
	// Fallback directory probe
	miscCE := fmt.Sprintf("/data/misc_ce/%d", userID)
	userCE := fmt.Sprintf("/data/user/%d", userID)
	if entries, err := os.ReadDir(userCE); err == nil && len(entries) > 0 {
		if _, err2 := os.Stat(miscCE); err2 == nil {
			return true
		}
	}
	return false
}

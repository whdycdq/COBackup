package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"cobackup/daemon/internal/android"
	"cobackup/daemon/internal/api"
	"cobackup/daemon/internal/engine"
	"cobackup/daemon/internal/model"
	"cobackup/daemon/internal/restic"
	"cobackup/daemon/internal/scheduler"
	"cobackup/daemon/internal/store"
)

func main() {
	dataDir := flag.String("data-dir", "/data/adb/cobackup", "persistent daemon state directory")
	credDir := flag.String("cred-dir", "/data/misc_ce/0/cobackup/creds", "CE credential directory")
	listenAddr := flag.String("listen", "127.0.0.1:41900", "loopback listen address")
	resticBin := flag.String("restic-bin", "", "path to restic binary (auto-detected if empty)")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	// Shield backupd (and spawned restic children) from Android LMK during large batches.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("-1000"), 0o644)
	tzName := android.SyncSystemTimezone(context.Background())
	log.Printf("COBackup daemon v%s starting (listen=%s, data=%s, tz=%s, local=%s)",
		model.DaemonVersion, *listenAddr, *dataDir, tzName, time.Now().Format(time.RFC3339))

	st, err := store.New(*dataDir, *credDir)
	if err != nil {
		log.Fatalf("init store: %v", err)
	}

	// Bind loopback listener FIRST so a duplicate instance can NEVER clobber the active token or PID file.
	ln, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		log.Fatalf("listen %s failed (is another backupd already running?): %v", *listenAddr, err)
	}
	defer ln.Close()

	// Write PID file
	pidPath := filepath.Join(*dataDir, "run", "backupd.pid")
	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
	defer os.Remove(pidPath)

	token, err := st.EnsureToken()
	if err != nil {
		log.Fatalf("generate auth token: %v", err)
	}

	bin := *resticBin
	if bin == "" {
		bin = resolveResticBin()
	}
	rc := restic.NewClient(bin, st.CacheDir())
	resticVer := rc.Version(context.Background())
	log.Printf("using restic binary: %s (%s)", bin, resticVer)

	wl := android.NewWakeLock()
	// Clear any stale wake_lock left over from an abrupt reboot/crash
	wl.ForceRelease()
	defer wl.ForceRelease()

	eng := engine.New(st, rc, wl)
	sched := scheduler.New(st, eng)
	sched.Start()
	defer sched.Stop()

	srv := api.NewServer(token, resticVer, st, rc, eng, sched, wl)
	httpServer := &http.Server{
		Addr:              *listenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("HTTP+SSE server listening on http://%s (token at %s)", *listenAddr, st.TokenPath())
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("received signal %s, shutting down cleanly...", sig)
	case err := <-errCh:
		log.Fatalf("http server error: %v", err)
	}

	eng.CancelJob("current")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
	log.Printf("COBackup daemon stopped.")
}

func resolveResticBin() string {
	// 1. Sibling binary next to backupd
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "restic")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	// 2. Standard module paths
	candidates := []string{
		"/data/adb/modules/cobackup/bin/arm64-v8a/restic",
		"/data/adb/cobackup/bin/restic",
		"/system/bin/restic",
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return "restic"
}

#!/system/bin/sh
# COBackup Root Daemon Service (KernelSU / Magisk / APatch)
MODDIR="${0%/*}"
BIN="$MODDIR/bin/arm64-v8a/backupd"
RESTIC="$MODDIR/bin/arm64-v8a/restic"
DATADIR="/data/adb/cobackup"
CREDDIR="/data/misc_ce/0/cobackup/creds"
LOGFILE="$DATADIR/logs/backupd.log"
PIDFILE="$DATADIR/run/backupd.pid"
WDPIDFILE="$DATADIR/run/watchdog.pid"
WDBOOTFILE="$DATADIR/run/watchdog.boot"

BOOT_ID="$(cat /proc/sys/kernel/random/boot_id 2>/dev/null || echo unknown)"

# Internal watchdog entry point (runs in a fresh exec'd session with all parent CLOEXEC fds closed)
if [ "$1" = "--watchdog" ]; then
    echo "$$" > "$WDPIDFILE"
    echo "$BOOT_ID" > "$WDBOOTFILE"
    # Shield watchdog + child backupd/restic from Android LMK during large background batches
    echo -1000 > /proc/$$/oom_score_adj 2>/dev/null || true
    trap 'rm -f "$WDPIDFILE" "$WDBOOTFILE"' EXIT
    while true; do
        # Rotate log if > 5MB
        if [ -f "$LOGFILE" ]; then
            SZ=$(wc -c < "$LOGFILE" 2>/dev/null || echo 0)
            if [ "$SZ" -gt 5242880 ]; then
                mv "$LOGFILE" "${LOGFILE}.1" 2>/dev/null
            fi
        fi

        "$BIN" \
            --data-dir "$DATADIR" \
            --cred-dir "$CREDDIR" \
            --listen "127.0.0.1:41900" \
            --restic-bin "$RESTIC" \
            >> "$LOGFILE" 2>&1

        CODE=$?
        echo "$(date '+%Y-%m-%d %H:%M:%S') backupd exited with code $CODE, restarting in 3s..." >> "$LOGFILE"
        # Ensure wake_lock is never left dangling on unexpected crash
        echo "cobackup_job" > /sys/power/wake_unlock 2>/dev/null
        sleep 3
    done
    exit 0
fi

# Wait for boot completion
while [ "$(getprop sys.boot_completed)" != "1" ]; do
    sleep 2
done

mkdir -p "$DATADIR/run" "$DATADIR/logs" "$DATADIR/cache" "$DATADIR/staging" "$DATADIR/meta"
chmod 0700 "$DATADIR" "$DATADIR/run" "$DATADIR/logs"
chmod 0755 "$BIN" "$RESTIC" 2>/dev/null

BOOT_ID="$(cat /proc/sys/kernel/random/boot_id 2>/dev/null || echo unknown)"

is_backupd_running() {
    if [ -f "$PIDFILE" ]; then
        OLD_PID="$(cat "$PIDFILE" 2>/dev/null)"
        if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
            CMD="$(tr '\0' ' ' < "/proc/$OLD_PID/cmdline" 2>/dev/null)"
            case "$CMD" in
                *backupd*) return 0 ;;
            esac
        fi
        rm -f "$PIDFILE"
    fi
    if command -v pgrep >/dev/null 2>&1; then
        pgrep -f "cobackup/bin/arm64-v8a/backupd" >/dev/null 2>&1 && return 0
    fi
    return 1
}

is_watchdog_running() {
    if [ -f "$WDPIDFILE" ] && [ -f "$WDBOOTFILE" ]; then
        OLD_BOOT="$(cat "$WDBOOTFILE" 2>/dev/null)"
        OLD_PID="$(cat "$WDPIDFILE" 2>/dev/null)"
        # Only trust watchdog.pid if created during THIS boot and cmdline is our watchdog
        if [ -n "$OLD_BOOT" ] && [ "$OLD_BOOT" = "$BOOT_ID" ] && [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
            CMD="$(tr '\0' ' ' < "/proc/$OLD_PID/cmdline" 2>/dev/null)"
            case "$CMD" in
                *--watchdog*|*service.sh*) return 0 ;;
            esac
        fi
    fi
    # Stale pidfile from previous boot (or reused by an unrelated process like qvrservice)
    rm -f "$WDPIDFILE" "$WDBOOTFILE"
    return 1
}

# Single-instance guard (immune to stale PID files & PID reuse across reboots)
if is_backupd_running || is_watchdog_running; then
    exit 0
fi

# Boot/cold-start sweep: reclaim leftover staging dirs from an uncatchable kill or power loss
rm -rf "$DATADIR/staging"/* 2>/dev/null || true

# Launch watchdog in a detached exec'd session so caller (adb/libsu/ksud) exits immediately
SELF="$MODDIR/service.sh"
[ -f "$SELF" ] || SELF="$0"
if command -v setsid >/dev/null 2>&1; then
    setsid /system/bin/sh "$SELF" --watchdog </dev/null >/dev/null 2>&1 &
else
    nohup /system/bin/sh "$SELF" --watchdog </dev/null >/dev/null 2>&1 &
fi

# Record the actual background watchdog PID ($!), NOT the parent shell PID ($$)
echo "$!" > "$WDPIDFILE"
echo "$BOOT_ID" > "$WDBOOTFILE"

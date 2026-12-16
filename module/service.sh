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

# Wait for boot completion
while [ "$(getprop sys.boot_completed)" != "1" ]; do
    sleep 2
done

mkdir -p "$DATADIR/run" "$DATADIR/logs" "$DATADIR/cache" "$DATADIR/staging" "$DATADIR/meta"
chmod 0700 "$DATADIR" "$DATADIR/run" "$DATADIR/logs"
chmod 0755 "$BIN" "$RESTIC" 2>/dev/null

# Single-instance guard (check both watchdog and backupd)
for pf in "$WDPIDFILE" "$PIDFILE"; do
    if [ -f "$pf" ]; then
        OLD_PID="$(cat "$pf" 2>/dev/null)"
        if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
            exit 0
        fi
    fi
done

# Launch supervised watchdog loop in background
(
    echo $$ > "$WDPIDFILE"
    trap 'rm -f "$WDPIDFILE"' EXIT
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
) &

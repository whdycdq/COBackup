#!/system/bin/sh
# Stop running backupd and release any held wake lock on uninstall.
# Note: /data/adb/cobackup config and /data/misc_ce/0/cobackup/creds are preserved by default.
for pf in /data/adb/cobackup/run/watchdog.pid /data/adb/cobackup/run/backupd.pid; do
    if [ -f "$pf" ]; then
        PID="$(cat "$pf" 2>/dev/null)"
        [ -n "$PID" ] && kill -TERM "$PID" 2>/dev/null
        rm -f "$pf"
    fi
done
pkill -f "cobackup/bin/arm64-v8a/backupd" 2>/dev/null
echo "cobackup_job" > /sys/power/wake_unlock 2>/dev/null

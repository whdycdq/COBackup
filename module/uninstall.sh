#!/system/bin/sh
# Stop running backupd and release any held wake lock on uninstall.
# Note: /data/adb/cobackup config and /data/misc_ce/0/cobackup/creds are preserved by default.
BOOT_ID="$(cat /proc/sys/kernel/random/boot_id 2>/dev/null || echo unknown)"

if [ -f /data/adb/cobackup/run/watchdog.pid ] && [ -f /data/adb/cobackup/run/watchdog.boot ]; then
    OLD_BOOT="$(cat /data/adb/cobackup/run/watchdog.boot 2>/dev/null)"
    PID="$(cat /data/adb/cobackup/run/watchdog.pid 2>/dev/null)"
    if [ -n "$OLD_BOOT" ] && [ "$OLD_BOOT" = "$BOOT_ID" ] && [ -n "$PID" ]; then
        CMD="$(tr '\0' ' ' < "/proc/$PID/cmdline" 2>/dev/null)"
        case "$CMD" in
            *service.sh*|*cobackup*|*sh*) kill -TERM "$PID" 2>/dev/null ;;
        esac
    fi
fi
rm -f /data/adb/cobackup/run/watchdog.pid /data/adb/cobackup/run/watchdog.boot

if [ -f /data/adb/cobackup/run/backupd.pid ]; then
    PID="$(cat /data/adb/cobackup/run/backupd.pid 2>/dev/null)"
    if [ -n "$PID" ]; then
        CMD="$(tr '\0' ' ' < "/proc/$PID/cmdline" 2>/dev/null)"
        case "$CMD" in
            *backupd*) kill -TERM "$PID" 2>/dev/null ;;
        esac
    fi
    rm -f /data/adb/cobackup/run/backupd.pid
fi

pkill -f "cobackup/bin/arm64-v8a/backupd" 2>/dev/null
echo "cobackup_job" > /sys/power/wake_unlock 2>/dev/null

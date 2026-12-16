#!/system/bin/sh
ui_print "======================================"
ui_print "   COBackup Daemon (Go + Restic)      "
ui_print "   120Hz Native COUI Backup System    "
ui_print "======================================"

ARCH=$(getprop ro.product.cpu.abi)
ui_print "- Detected ABI: $ARCH"
case "$ARCH" in
    arm64*|aarch64*) ;;
    *) abort "! Unsupported architecture: $ARCH (requires arm64-v8a)" ;;
esac

set_perm_recursive "$MODPATH" 0 0 0755 0644
set_perm "$MODPATH/service.sh" 0 0 0755
set_perm "$MODPATH/uninstall.sh" 0 0 0755
set_perm "$MODPATH/bin/arm64-v8a/backupd" 0 0 0755
set_perm "$MODPATH/bin/arm64-v8a/restic" 0 0 0755

mkdir -p /data/adb/cobackup/run /data/adb/cobackup/logs /data/adb/cobackup/cache /data/adb/cobackup/staging /data/adb/cobackup/meta
chmod 0700 /data/adb/cobackup

ui_print "- Installed successfully. Reboot or start service.sh to launch backupd."

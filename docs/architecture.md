# COBackup Architecture

COBackup is a two-layer Android Root backup system combining a **120Hz native ColorOS (COUI) Jetpack Compose app** with a **static Go + Restic KernelSU/Magisk root daemon** (`backupd`).

## Layers

1. **Android App (`app/`)**
   - Built with Kotlin, Jetpack Compose, and [`ItosEO/COUI-Kit`](https://github.com/ItosEO/COUI-Kit) (`0.0.1-alpha21`), following all ColorOS 17 real-device integration rules (`Coui.initialize`, `ProvideCouiMenuBackdrop` + `com.itos.coui.layout.Scaffold` bottom bar slot, pure neutral glass default without `materialTint`, `TopAppBarButton` scoped strictly to top bars, non-null `Switch` drag callbacks, `+108.dp` scroll clearance).
   - Queries installed packages and icons directly via `PackageManager` with asynchronous loading and `LruCache` so 300+ apps scroll at 120Hz without jank.
   - Reads the daemon bearer token once via `libsu` (`cat /data/adb/cobackup/run/token`) and communicates with `backupd` over loopback HTTP + SSE (`http://127.0.0.1:41900`).
   - Closing or swiping away the UI never interrupts running backups or schedules.

2. **Root Daemon (`daemon/`)**
   - Pure Go standard library static binary (`arm64-v8a`), zero dynamic dependencies.
   - Runs under `uid=0` via KernelSU/Magisk `service.sh` watchdog loop.
   - Holds kernel `/sys/power/wake_lock` (`cobackup_job`) during active jobs and guarantees release via `defer` and crash cleanup.
   - **Zero thermal throttling**: never reads `thermal_zone*` or enters cooling sleep.
   - Uses `nsenter -t 1 -m --` for consistent init mount namespace access to `/data/user/0`, `/data/user_de/0`, and `/data/media/0/Android/{data,obb,media}`.
   - Protects system/root packages and the currently active VPN app from `am force-stop`.
   - Wraps the official static `restic` binary with `--json` streaming progress parsing, secure env/password-file credential injection, exit-code-3 partial-read tolerance, optional single post-batch `restic check`, and per-package retention via `restic forget`.
   - Built-in recurring scheduler with CE-unlock, Wi-Fi, SSID, charging, and minimum battery gates.

3. **KernelSU / Magisk Module (`module/`)**
   - Packages `backupd`, official `restic` (`linux_arm64`), `service.sh`, `customize.sh`, `uninstall.sh`, and `module.prop` into an installable ZIP.

## Storage Layout on Device

- `/data/adb/modules/cobackup/` — Module binaries and scripts.
- `/data/adb/cobackup/` — Persistent daemon state (`config.json`, `repos.json`, `schedules.json`, `run/token`, `cache/`, `logs/audit.jsonl`, `staging/`, `meta/`).
- `/data/misc_ce/0/cobackup/creds/` — Repository secrets (`chmod 600`), protected by Android CE encryption.

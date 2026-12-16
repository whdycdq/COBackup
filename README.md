# COBackup

Lightweight, 120Hz native ColorOS 17 (**ItosEO/COUI-Kit**) + **Go / Restic** Android Root backup system for KernelSU / Magisk / APatch.

## Key Features

- **120Hz Native COUI UI (`app/`)**: Built with Kotlin, Jetpack Compose, and [`ItosEO/COUI-Kit`](https://github.com/ItosEO/COUI-Kit) (`0.0.1-alpha21`), featuring ColorOS super-ellipse cards, floating glass `NavigationBar`, `LargeTopAppBar`, tactile `Switch`, and pure neutral glass theme (with optional Monet dynamic color + dark contrast compensation). Direct `PackageManager` + async `LruCache` icon loading scrolls 300+ apps smoothly at 120Hz.
- **Static Go Root Daemon (`daemon/`)**: Static ARM64 binary (`backupd`) supervised by KernelSU/Magisk `service.sh` with single-instance watchdog protection. Closing or swiping away the app never interrupts running jobs or schedules.
- **Apps + KernelSU Modules + Storage Files**:
  - **Apps**: Base + Split APKs, `/data/user/<u>/<pkg>`, `/data/user_de/<u>/<pkg>`, optional `/data/media/<u>/Android/{data,obb,media}/<pkg>`, plus framework metadata (runtime permissions, package & UID AppOps, Doze whitelist, notification listeners, accessibility services, installer). Automatic per-app incremental backup via `--parent <latestSnapshotId>` even across app updates.
  - **KernelSU / Magisk Modules**: Scans `/data/adb/modules/*`, backs up module directories & metadata, and restores directly to `/data/adb/modules` or stages into `modules_update` with `0755` executable permission & SELinux restoration.
  - **Storage Files**: Built-in `/sdcard` directory browser, quick presets (DCIM / Pictures / Download / Documents / Music / Movies), saved reusable backup sets, custom excludes, and safe-folder or in-place restore.
- **9 Storage Protocols (No 60MB `rclone` Bloat)**:
  - Native `restic`: **Restic REST Server**, **S3-compatible** (Aliyun OSS / Tencent COS / Cloudflare R2 / MinIO / AWS / B2), **Azure Blob**, **Local / OTG**, and **Custom Restic URI**.
  - Pure-Go in-process Restic REST v2 bridge (`restbridge`): **WebDAV** (Alist / OpenList / Jianguoyun / Nextcloud / NAS), **SFTP / SSH** (password & PEM key, zero Android `ssh` binary needed), **SMB2/SMB3** (Windows / NAS / router shares), and **FTP / FTPS**.
- **Remote Repository Space Monitoring & Prune**: Shows actual deduplicated usage (`raw-data`), logical restore size, dedup savings %, snapshot/blob counts, remote volume free/total quota bar (Local / WebDAV / SFTP / SMB), and one-tap `Prune`.
- **Snapshots Multi-Select & Batch Restore**: Multi-select across Apps, KSU Modules, and Storage Files (defaults every selected item to its **latest** snapshot, with per-snapshot history override), supporting unified batch restore and batch delete.
- **Built-In Recurring Scheduler**: Supports per-schedule app selection (`自选应用` / `排除部分` / `全部用户`), CE-unlock guard, Wi-Fi / allowed SSID / charging / minimum battery gates, and automatic snapshot retention.
- **Kernel WakeLock & Zero Thermal Throttling**: Acquires `/sys/power/wake_lock` (`cobackup_job`) during active jobs and releases automatically via `defer`; never stalls on bogus thermal zone sensors; protects active VPN apps from `am force-stop`.

## Project Structure

- `daemon/` — Go root daemon (`backupd`) & pure-Go multi-protocol `restbridge`
- `module/` — KernelSU / Magisk / APatch module template & build script (`build_module.ps1`)
- `app/` — Native Android Jetpack Compose + ItosEO/COUI-Kit application
- `docs/architecture.md` — Architecture notes

## Building

### 1. Build KernelSU / Magisk Module ZIP

```powershell
powershell -ExecutionPolicy Bypass -File .\module\build_module.ps1
```

Outputs `dist/COBackup-module-v1.1.0.zip`.

### 2. Build Android APK

```powershell
.\gradlew.bat assembleRelease
```

Outputs `app/build/outputs/apk/release/app-release.apk`.

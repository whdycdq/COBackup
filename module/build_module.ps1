param(
    [string]$ResticVersion = "0.20.0",
    [string]$OutputDir = "$PSScriptRoot\..\dist"
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path "$PSScriptRoot\.."
$DaemonDir = Join-Path $RepoRoot "daemon"
$ModuleDir = Join-Path $RepoRoot "module"
$BinDir = Join-Path $ModuleDir "bin\arm64-v8a"

New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null

# 1. Locate Go compiler
$GoExe = (Get-Command go -ErrorAction SilentlyContinue).Source
if (-not $GoExe -and (Test-Path "C:\Users\Universe\.tools\go\bin\go.exe")) {
    $GoExe = "C:\Users\Universe\.tools\go\bin\go.exe"
}
if (-not $GoExe) {
    throw "Go compiler not found. Install Go 1.24+ or place it in C:\Users\Universe\.tools\go\bin\go.exe"
}
Write-Host "[1/4] Building backupd (linux/arm64) using $GoExe ..."
Push-Location $DaemonDir
try {
    $env:CGO_ENABLED = "0"
    $env:GOOS = "linux"
    $env:GOARCH = "arm64"
    $BackupdOut = Join-Path $BinDir "backupd"
    & $GoExe build -buildvcs=false -trimpath -ldflags="-s -w" -o $BackupdOut .\cmd\backupd
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
    Write-Host "  Built: $BackupdOut ($((Get-Item $BackupdOut).Length) bytes)"
} finally {
    Remove-Item Env:CGO_ENABLED,Env:GOOS,Env:GOARCH -ErrorAction SilentlyContinue
    Pop-Location
}

# 2. Ensure official restic arm64 static binary
$ResticOut = Join-Path $BinDir "restic"
if (-not (Test-Path $ResticOut) -or (Get-Item $ResticOut).Length -lt 1000000) {
    Write-Host "[2/4] Downloading official restic v$ResticVersion (linux_arm64)..."
    $Bz2File = Join-Path $env:TEMP "restic_${ResticVersion}_linux_arm64.bz2"
    $Url = "https://github.com/restic/restic/releases/download/v${ResticVersion}/restic_${ResticVersion}_linux_arm64.bz2"
    curl.exe -L --fail -o $Bz2File $Url
    if ($LASTEXITCODE -ne 0) { throw "Failed to download restic from $Url" }

    Write-Host "  Decompressing restic bz2..."
    python -c "import bz2, shutil; shutil.copyfileobj(bz2.open(r'$Bz2File','rb'), open(r'$ResticOut','wb'))"
    if ($LASTEXITCODE -ne 0) { throw "Failed to decompress $Bz2File" }
    Remove-Item $Bz2File -Force -ErrorAction SilentlyContinue
    Write-Host "  Ready: $ResticOut ($((Get-Item $ResticOut).Length) bytes)"
} else {
    Write-Host "[2/4] Reusing cached restic binary: $ResticOut ($((Get-Item $ResticOut).Length) bytes)"
}

# 3. Normalize Unix LF line endings on shell scripts and module.prop
Write-Host "[3/4] Normalizing LF line endings on module scripts..."
$TextFiles = @(
    "module.prop",
    "service.sh",
    "uninstall.sh",
    "customize.sh",
    "META-INF\com\google\android\update-binary",
    "META-INF\com\google\android\updater-script"
)
foreach ($rel in $TextFiles) {
    $fp = Join-Path $ModuleDir $rel
    if (Test-Path $fp) {
        $content = [System.IO.File]::ReadAllText($fp)
        $lf = $content -replace "`r`n", "`n"
        [System.IO.File]::WriteAllText($fp, $lf, (New-Object System.Text.UTF8Encoding($false)))
    }
}

# 4. Package KernelSU / Magisk zip with POSIX forward slashes and executable mode bits
$ZipPath = Join-Path (Resolve-Path $OutputDir) "COBackup-module-v1.1.0.zip"
Write-Host "[4/4] Packaging $ZipPath ..."
$PyScript = @"
import os, zipfile

module_dir = r'$ModuleDir'
zip_path = r'$ZipPath'
skip_names = {'build_module.ps1'}

with zipfile.ZipFile(zip_path, 'w', compression=zipfile.ZIP_DEFLATED, compresslevel=6) as zf:
    for root, dirs, files in os.walk(module_dir):
        dirs.sort()
        files.sort()
        for f in files:
            if f in skip_names:
                continue
            full = os.path.join(root, f)
            rel = os.path.relpath(full, module_dir).replace('\\', '/')
            zi = zipfile.ZipInfo(rel)
            zi.compress_type = zipfile.ZIP_DEFLATED
            # Set Unix permissions (0755 for scripts & binaries, 0644 for others)
            is_exec = rel.endswith('.sh') or rel.startswith('bin/') or rel.endswith('update-binary')
            zi.external_attr = (0o100755 if is_exec else 0o100644) << 16
            with open(full, 'rb') as fp:
                zf.writestr(zi, fp.read())
print('Packaged:', zip_path, os.path.getsize(zip_path), 'bytes')
"@
python -c $PyScript
if ($LASTEXITCODE -ne 0) { throw "Failed to package module zip" }
Write-Host "Done! Module zip ready at: $ZipPath"

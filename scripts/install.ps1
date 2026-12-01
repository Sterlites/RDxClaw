# RDxClaw One-Line Installer for Windows PowerShell
# Usage: irm https://raw.githubusercontent.com/Sterlites/RDxClaw/main/scripts/install.ps1 | iex
$ErrorActionPreference = "Stop"

$Repo = "Sterlites/RDxClaw"
$InstallDir = if ($env:RDXCLAW_INSTALL_DIR) { $env:RDXCLAW_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "rdxclaw\bin" }
$Target = Join-Path $InstallDir "rdxclaw.exe"

Write-Host "[RDxClaw] Installing RDxClaw for Windows..." -ForegroundColor Green

$Arch = if ([Environment]::Is64BitOperatingSystem) { "amd64" } else { throw "32-bit Windows is not supported." }
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

$AssetName = "rdxclaw-windows-$Arch.exe"
$DownloadUrl = "https://github.com/$Repo/releases/latest/download/$AssetName"
$Downloaded = $false

try {
    Write-Host "[RDxClaw] Downloading $AssetName from GitHub Releases..." -ForegroundColor Cyan
    Invoke-WebRequest -Uri $DownloadUrl -OutFile $Target -UseBasicParsing
    $Downloaded = $true
    Write-Host "[RDxClaw] Downloaded binary to $Target" -ForegroundColor Green
} catch {
    Write-Host "[RDxClaw] Release binary not found; attempting build from source..." -ForegroundColor Yellow
}

if (-not $Downloaded) {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        throw "No release binary found and Go is not installed. Install Go 1.25+ from https://go.dev/dl/ and re-run."
    }
    if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
        throw "git is required to build from source."
    }
    $TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("rdxclaw-build-" + [System.Guid]::NewGuid().ToString("N"))
    try {
        git clone --depth 1 "https://github.com/$Repo.git" $TmpDir
        Push-Location $TmpDir
        $env:CGO_ENABLED = "0"
        go generate ./...
        go build -ldflags "-s -w" -o $Target ./cmd/rdxclaw
        Pop-Location
        Write-Host "[RDxClaw] Built and installed binary to $Target" -ForegroundColor Green
    } finally {
        Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $TmpDir
    }
}

# Add to User PATH if not already present
$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not ($UserPath -split ";" | Where-Object { $_ -eq $InstallDir })) {
    $NewPath = if ($UserPath) { "$UserPath;$InstallDir" } else { $InstallDir }
    [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
    $env:Path = "$env:Path;$InstallDir"
    Write-Host "[RDxClaw] Added $InstallDir to user PATH." -ForegroundColor Green
}

Write-Host "[RDxClaw] Installation complete!" -ForegroundColor Green

if ($env:RDXCLAW_SKIP_ONBOARD -ne "1") {
    Write-Host "[RDxClaw] Launching interactive onboarding wizard..." -ForegroundColor Cyan
    & $Target onboard
}

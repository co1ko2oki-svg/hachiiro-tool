param(
    [switch]$Garble,
    [switch]$Setup
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

$pkg = Get-Content (Join-Path $root "package.json") -Raw | ConvertFrom-Json
$appVersion = if ($pkg.version) { $pkg.version } else { "2.0.0" }

Write-Host "[Hachiiro Build] Packing encrypted frontend UI (v$appVersion)..." -ForegroundColor Cyan
node scripts/bundle-desktop.mjs
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "[Hachiiro Build] Running Go unit tests..." -ForegroundColor Cyan
go test -count=1 ./backend/tests/...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$ldflags = "-s -w -H=windowsgui -buildid= -X arychi-web/backend/internal/services.AppVersion=$appVersion"
$outExe = Join-Path $root "HachiiroTool.exe"

if ($Garble -or $Setup) {
    Write-Host "[Hachiiro Build] Compiling obfuscated release binary with garble..." -ForegroundColor Yellow
    garble -literals -tiny -seed=random build -tags release -trimpath -ldflags="$ldflags" -o $outExe ./backend/cmd/hachiiro
} else {
    Write-Host "[Hachiiro Build] Compiling stripped native release binary..." -ForegroundColor Cyan
    go build -tags release -trimpath -ldflags="$ldflags" -o $outExe ./backend/cmd/hachiiro
}
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$info = Get-Item $outExe
$exeSha256 = (Get-FileHash -Path $outExe -Algorithm SHA256).Hash.ToLowerInvariant()
Write-Host ("[Hachiiro Build] App Binary: {0} ({1:N2} MB, sha256={2})" -f $info.Name, ($info.Length / 1MB), $exeSha256.Substring(0, 12)) -ForegroundColor Green

if ($Setup) {
    Write-Host "[Hachiiro Build] Sealing AES-256-GCM Setup Payload..." -ForegroundColor Cyan
    go run ./backend/cmd/packsetup
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $setupExe = Join-Path $root "HachiiroSetup.exe"
    Write-Host "[Hachiiro Build] Compiling obfuscated native Setup Wizard (HachiiroSetup.exe)..." -ForegroundColor Yellow
    garble -literals -tiny -seed=random build -tags release -trimpath -ldflags="$ldflags" -o $setupExe ./backend/cmd/setup
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $sInfo = Get-Item $setupExe
    Write-Host ("[Hachiiro Build] Setup Binary: {0} ({1:N2} MB)" -f $sInfo.Name, ($sInfo.Length / 1MB)) -ForegroundColor Green
}

$manifest = [ordered]@{
    version     = $appVersion
    repo        = "co1ko2oki-svg/hachiiro-tool"
    releaseUrl  = "https://github.com/co1ko2oki-svg/hachiiro-tool/releases/tag/v$appVersion"
    downloadUrl = "https://github.com/co1ko2oki-svg/hachiiro-tool/releases/download/v$appVersion/HachiiroTool.exe"
    setupUrl    = "https://github.com/co1ko2oki-svg/hachiiro-tool/releases/download/v$appVersion/HachiiroSetup.exe"
    sha256      = $exeSha256
    notes       = "Hachiiro Tool v$appVersion"
}
$manifest | ConvertTo-Json -Depth 4 | Set-Content -Path (Join-Path $root "release.json") -Encoding UTF8
Write-Host "[Hachiiro Build] Updated release.json (v$appVersion)" -ForegroundColor Cyan

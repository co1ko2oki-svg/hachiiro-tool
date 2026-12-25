param(
    [string]$Message = "feat: Hachiiro Tool native desktop suite & GitHub auto-updater",
    [switch]$TagRelease
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

$targetRemote = "https://github.com/co1ko2oki-svg/hachiiro-tool.git"
$currentOrigin = (git remote get-url origin 2>$null)

if (-not $currentOrigin) {
    Write-Host "[Git Push] Adding remote origin -> $targetRemote" -ForegroundColor Cyan
    git remote add origin $targetRemote
} elseif ($currentOrigin.Trim() -ne $targetRemote) {
    Write-Host "[Git Push] Updating remote origin -> $targetRemote" -ForegroundColor Yellow
    git remote set-url origin $targetRemote
}

Write-Host "[Git Push] Switching branch to main..." -ForegroundColor Cyan
git branch -M main

Write-Host "[Git Push] Staging workspace files (vaults/tokens/binaries ignored by .gitignore)..." -ForegroundColor Cyan
git add -A

$pending = git status --porcelain
if ($pending) {
    git commit -m $Message
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
} else {
    Write-Host "[Git Push] Working tree already clean, pushing current HEAD..." -ForegroundColor Gray
}

Write-Host "[Git Push] Pushing main to GitHub..." -ForegroundColor Green
git push -u origin main
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

if ($TagRelease) {
    $pkg = Get-Content (Join-Path $root "package.json") -Raw | ConvertFrom-Json
    $tag = "v" + ($pkg.version)
    Write-Host "[Git Push] Creating & pushing release tag $tag..." -ForegroundColor Cyan
    git tag $tag
    git push origin $tag
}

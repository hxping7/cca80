#Requires -Version 7.0
<#
.SYNOPSIS
  Build firerouter-iot (linux/arm/v7 static binary), the Windows device simulator and
  the board BLE probe into .\dist (or -OutDir).

.DESCRIPTION
  1. node --check every JS file under web\static (syntax gate).
  2. go vet + go test (unless -SkipTests).
  3. Cross-compile:
       dist\firerouter-iot            linux/arm/v7  CGO_ENABLED=0 (for the board)
       dist\iot-simdevice.exe    windows/amd64 CGO_ENABLED=0 (for live acceptance)
       dist\bleprobe-arm         linux/arm/v7  CGO_ENABLED=0 (diagnostics)
#>
param(
    [string]$Version = "0.1.0",
    [string]$Board = $(if ($env:FIREROUTER_BOARD) { $env:FIREROUTER_BOARD } else { "cubieboard4" }),
    [string]$ProfilePath = $env:FIREROUTER_BOARD_PROFILE,
    [string]$OutDir = "dist",
    [switch]$SkipTests
)
$ErrorActionPreference = "Stop"
$repo = Split-Path -Parent $PSScriptRoot
$repoRoot = Split-Path -Parent $repo
Set-Location $repo
$go = if (Test-Path "C:\Program Files\Go\bin\go.exe") { "C:\Program Files\Go\bin\go.exe" } elseif (Get-Command go.exe -ErrorAction SilentlyContinue) { (Get-Command go.exe).Source } else { throw "go.exe not found (install Go or add it to PATH)" }
$node = if (Test-Path "C:\Program Files\nodejs\node.exe") { "C:\Program Files\nodejs\node.exe" } elseif (Get-Command node.exe -ErrorAction SilentlyContinue) { (Get-Command node.exe).Source } else { throw "node.exe not found (install Node.js or add it to PATH)" }

# ---- 0. board compile profile（编译期 profile 宏）----
if (-not $ProfilePath) { $ProfilePath = Join-Path $repoRoot ("boards\$Board\profile.json") }
if (-not (Test-Path -LiteralPath $ProfilePath)) { throw "board profile missing: $ProfilePath" }
$profileFull = (Resolve-Path -LiteralPath $ProfilePath).Path
$profileObj = Get-Content -Raw -LiteralPath $profileFull | ConvertFrom-Json
$boardId = [string]$profileObj.id
$boardArch = ([string]$profileObj.arch).ToLowerInvariant()
if (-not $boardId) { throw "board profile missing id: $profileFull" }
switch ($boardArch) {
    "armv7" { $goArch = "arm"; $goArm = "7" }
    "armhf" { $goArch = "arm"; $goArm = "7" }
    "arm64" { $goArch = "arm64"; $goArm = $null }
    "aarch64" { $goArch = "arm64"; $goArm = $null }
    "amd64" { $goArch = "amd64"; $goArm = $null }
    "x86_64" { $goArch = "amd64"; $goArm = $null }
    default { throw "unsupported board arch '$boardArch' in $profileFull (supported: armv7, arm64, amd64)" }
}
$profileB64 = [Convert]::ToBase64String([IO.File]::ReadAllBytes($profileFull))
$archLabel = if ($goArch -eq "arm") { "arm/v$goArm" } else { $goArch }
Write-Host "[build] board profile: id=$boardId arch=$boardArch -> linux/$archLabel"

# ---- 1. frontend syntax gate ----
Write-Host "[build] node --check web/static/js/**/*.js"
$jsFiles = Get-ChildItem -Recurse -Filter *.js -Path (Join-Path $repo "web\static\js")
$failed = 0
foreach ($f in $jsFiles) {
    & $node --check $f.FullName
    if ($LASTEXITCODE -ne 0) { Write-Host "  FAIL $($f.FullName)"; $failed++ }
}
if ($failed -gt 0) { throw "$failed JS file(s) failed syntax check" }
Write-Host "[build] js syntax OK ($($jsFiles.Count) files)"

if (-not $SkipTests) {
    Write-Host "[build] go vet ./..."
    & $go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }
    Write-Host "[build] go test ./... (individual package timeouts)"
    $pkgs = & $go list ./internal/... ./cmd/... ./web/...
    foreach ($p in $pkgs) {
        $out = & $go test -count=1 -timeout 120s $p 2>&1
        $code = $LASTEXITCODE
        $line = ($out | Select-Object -Last 1)
        Write-Host "  $line"
        if ($code -ne 0) { $out | ForEach-Object { Write-Host "    $_" }; throw "tests failed in $p" }
    }
}

$commit = "nogit"
try { $c = & git rev-parse --short HEAD 2>$null; if ($c) { $commit = $c.Trim() } } catch { }
$buildTime = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$ldflags = "-s -w -X firerouter-iot/internal/buildinfo.Version=$Version -X firerouter-iot/internal/buildinfo.Commit=$commit -X firerouter-iot/internal/buildinfo.BuildTime=$buildTime -X firerouter-iot/internal/boardprofile.BuildProfileB64=$profileB64"

$dist = Join-Path $repo $OutDir
New-Item -ItemType Directory -Force -Path $dist | Out-Null

# ---- 2. board binary ----
Write-Host "[build] firerouter-iot -> linux/$archLabel (CGO_ENABLED=0)"
$env:GOOS = "linux"; $env:GOARCH = $goArch; $env:CGO_ENABLED = "0"
if ($goArm) { $env:GOARM = $goArm } else { Remove-Item Env:GOARM -ErrorAction SilentlyContinue }
& $go build -trimpath -ldflags $ldflags -o (Join-Path $dist "firerouter-iot") ./cmd/firerouter-iot
if ($LASTEXITCODE -ne 0) { throw "build firerouter-iot failed" }
& $go build -trimpath -ldflags $ldflags -o (Join-Path $dist "bleprobe-arm") ./cmd/bleprobe
if ($LASTEXITCODE -ne 0) { throw "build bleprobe failed" }

# ---- 3. windows simulator ----
Write-Host "[build] iot-simdevice -> windows/amd64"
$env:GOOS = "windows"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
Remove-Item Env:GOARM -ErrorAction SilentlyContinue
& $go build -trimpath -ldflags $ldflags -o (Join-Path $dist "iot-simdevice.exe") ./cmd/iot-simdevice
if ($LASTEXITCODE -ne 0) { throw "build iot-simdevice failed" }
& $go build -trimpath -ldflags $ldflags -o (Join-Path $dist "accept-mqtt.exe") ./cmd/accept-mqtt
if ($LASTEXITCODE -ne 0) { throw "build accept-mqtt failed" }
Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue

Get-ChildItem $dist | ForEach-Object {
    "{0,-20} {1,12:N0} bytes" -f $_.Name, $_.Length
}
Write-Host "[build] done: version=$Version commit=$commit buildTime=$buildTime board=$boardId arch=$boardArch"
param(
  [string]$Version = "1.0.0",
  [string]$Board = $(if ($env:FIREROUTER_BOARD) { $env:FIREROUTER_BOARD } else { "cubieboard4" }),
  [string]$ProfilePath = $env:FIREROUTER_BOARD_PROFILE,
  [switch]$SkipFrontend,
  [switch]$NoStage
)
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$RepoRoot = Split-Path -Parent $Root
$Go = if (Test-Path "C:\Program Files\Go\bin\go.exe") { "C:\Program Files\Go\bin\go.exe" } elseif (Get-Command go.exe -ErrorAction SilentlyContinue) { (Get-Command go.exe).Source } else { throw "go.exe not found (install Go or add it to PATH)" }
$Npm = if (Test-Path "C:\Program Files\nodejs\npm.cmd") { "C:\Program Files\nodejs\npm.cmd" } elseif (Get-Command npm.cmd -ErrorAction SilentlyContinue) { (Get-Command npm.cmd).Source } else { throw "npm.cmd not found (install Node.js or add it to PATH)" }
$Dist = Join-Path $Root "dist"
New-Item -ItemType Directory -Force -Path $Dist | Out-Null

function Step($msg) { Write-Host "==> $msg" }

# ---- board compile profile（编译期 profile 宏，替代源码内板级分支）----
if (-not $ProfilePath) { $ProfilePath = Join-Path $RepoRoot ("boards\$Board\profile.json") }
if (-not (Test-Path -LiteralPath $ProfilePath)) { throw "board profile missing: $ProfilePath" }
$profileFull = (Resolve-Path -LiteralPath $ProfilePath).Path
$profileObj = Get-Content -Raw -LiteralPath $profileFull | ConvertFrom-Json
$boardId = [string]$profileObj.id
$boardArch = ([string]$profileObj.arch).ToLowerInvariant()
if (-not $boardId) { throw "board profile missing id: $profileFull" }
switch ($boardArch) {
  "armv7" { $goArch = "arm"; $goArm = "7"; $elfBits = 1; $elfMachine = 0x28; $elfLabel = "ELF32 ARM" }
  "armhf" { $goArch = "arm"; $goArm = "7"; $elfBits = 1; $elfMachine = 0x28; $elfLabel = "ELF32 ARM" }
  "arm64" { $goArch = "arm64"; $goArm = $null; $elfBits = 2; $elfMachine = 0xB7; $elfLabel = "ELF64 AArch64" }
  "aarch64" { $goArch = "arm64"; $goArm = $null; $elfBits = 2; $elfMachine = 0xB7; $elfLabel = "ELF64 AArch64" }
  "amd64" { $goArch = "amd64"; $goArm = $null; $elfBits = 2; $elfMachine = 0x3E; $elfLabel = "ELF64 x86-64" }
  "x86_64" { $goArch = "amd64"; $goArm = $null; $elfBits = 2; $elfMachine = 0x3E; $elfLabel = "ELF64 x86-64" }
  default { throw "unsupported board arch '$boardArch' in $profileFull (supported: armv7, arm64, amd64)" }
}
$profileB64 = [Convert]::ToBase64String([IO.File]::ReadAllBytes($profileFull))
$panelLd = "-s -w -X main.version=$Version -X firerouter-panel/internal/deviceprofile.BuildProfileB64=$profileB64"
$helperLd = "-s -w -X firerouter-panel/internal/deviceprofile.BuildProfileB64=$profileB64"
Step "Board profile: id=$boardId arch=$boardArch -> GOOS=linux GOARCH=$goArch GOARM=$goArm"
Write-Host ("    profile: {0} (b64 {1} bytes)" -f $profileFull, $profileB64.Length)

if (-not $SkipFrontend) {
  Step "Build Vue3 PWA frontend"
  $Web = Join-Path $Root "web"
  Push-Location $Web
  try {
    if (-not (Test-Path (Join-Path $Web "node_modules"))) {
      & $Npm install --no-audit --no-fund
      if ($LASTEXITCODE -ne 0) { throw "npm install failed ($LASTEXITCODE)" }
    }
    & $Npm run build
    if ($LASTEXITCODE -ne 0) { throw "npm run build failed ($LASTEXITCODE)" }
  } finally { Pop-Location }
  $Index = Join-Path $Root "web\dist\index.html"
  if (-not (Test-Path $Index)) { throw "web/dist/index.html missing after build" }
  if ((Get-Item $Index).Length -lt 300) { throw "web/dist/index.html looks like the placeholder; frontend build did not produce app" }
}

Push-Location $Root
try {
  Step "Build Windows test binary (dist/firerouter-panel.exe)"
  $env:CGO_ENABLED = "0"; $env:GOOS = "windows"; $env:GOARCH = "amd64"; Remove-Item Env:GOARM -ErrorAction SilentlyContinue
  & $Go build -trimpath -ldflags $panelLd -o (Join-Path $Dist "firerouter-panel.exe") ./cmd/firerouter-panel
  if ($LASTEXITCODE -ne 0) { throw "windows panel build failed" }

  Step "Build linux/$goArch binaries for board $boardId"
  $env:CGO_ENABLED = "0"; $env:GOOS = "linux"; $env:GOARCH = $goArch
  if ($goArm) { $env:GOARM = $goArm } else { Remove-Item Env:GOARM -ErrorAction SilentlyContinue }
  & $Go build -trimpath -ldflags $panelLd -o (Join-Path $Dist "firerouter-panel") ./cmd/firerouter-panel
  if ($LASTEXITCODE -ne 0) { throw "panel build failed ($goArch)" }
  & $Go build -trimpath -ldflags $helperLd -o (Join-Path $Dist "firerouter-panel-helper") ./cmd/firerouter-panel-helper
  if ($LASTEXITCODE -ne 0) { throw "helper build failed ($goArch)" }
  & $Go build -trimpath -ldflags "-s -w" -o (Join-Path $Dist "firerouter-webdav") ./cmd/firerouter-webdav
  if ($LASTEXITCODE -ne 0) { throw "webdav build failed ($goArch)" }
} finally { Pop-Location }

function Assert-Elf($path, [int]$bits, [int]$machine, [string]$label) {
  if (-not (Test-Path $path)) { throw "missing $path" }
  $bytes = [System.IO.File]::ReadAllBytes($path)
  if ($bytes.Length -lt 64) { throw "$path too small" }
  if (-not ($bytes[0] -eq 0x7F -and $bytes[1] -eq 0x45 -and $bytes[2] -eq 0x4C -and $bytes[3] -eq 0x46)) { throw "$path is not ELF" }
  if ($bytes[4] -ne $bits) { throw "$path is not ELF$($bits*32) (EI_CLASS=$($bytes[4]))" }
  $m = [int]$bytes[18] + ([int]$bytes[19] * 256)
  if ($m -ne $machine) { throw "$path e_machine=0x$('{0:x}' -f $m), expected $label (0x$('{0:x}' -f $machine))" }
  Write-Host ("    OK {0}: {1:N0} bytes, {2}" -f (Split-Path -Leaf $path), $bytes.Length, $label)
}
Step "Verify $elfLabel ELF binaries"
Assert-Elf (Join-Path $Dist "firerouter-panel") $elfBits $elfMachine $elfLabel
Assert-Elf (Join-Path $Dist "firerouter-panel-helper") $elfBits $elfMachine $elfLabel
Assert-Elf (Join-Path $Dist "firerouter-webdav") $elfBits $elfMachine $elfLabel
$testBin = Join-Path $Dist "firerouter-panel.exe"
Write-Host ("    Test binary: {0:N0} bytes" -f (Get-Item $testBin).Length)

if (-not $NoStage) {
  Step "Create deploy staging directory"
  $Stage = Join-Path $Dist "stage"
  if (Test-Path $Stage) { Remove-Item -Recurse -Force $Stage }
  New-Item -ItemType Directory -Force -Path (Join-Path $Stage "deploy") | Out-Null
  Copy-Item (Join-Path $Dist "firerouter-panel") (Join-Path $Stage "firerouter-panel")
  Copy-Item (Join-Path $Dist "firerouter-panel-helper") (Join-Path $Stage "firerouter-panel-helper")
  Copy-Item (Join-Path $Dist "firerouter-webdav") (Join-Path $Stage "firerouter-webdav")
  foreach ($f in @("firerouter-panel.service", "firerouter-webdav.service", "firerouter-legacy-migrate.service", "panel.env.example", "firerouter-panel.sudoers", "install-board.sh")) {
    $src = Join-Path $Root "deploy\$f"
    $dst = Join-Path $Stage "deploy\$f"
    $txt = [System.IO.File]::ReadAllText($src).Replace("`r`n", "`n")
    [System.IO.File]::WriteAllText($dst, $txt, (New-Object System.Text.UTF8Encoding($false)))
  }
  # OTA initramfs hook/script (config-preserving OTA) staged for hot-deploy so
  # an already-flashed board can upgrade via /ota without losing configuration.
  $OtaStage = Join-Path $Stage "deploy\ota"
  New-Item -ItemType Directory -Force -Path $OtaStage | Out-Null
  foreach ($pair in @(@("hook", "hook"), @("firerouter-ota", "firerouter-ota"))) {
    $src = Join-Path $RepoRoot ("ota\initramfs\" + $pair[0])
    $dst = Join-Path $OtaStage $pair[1]
    $txt = [System.IO.File]::ReadAllText($src).Replace("`r`n", "`n")
    [System.IO.File]::WriteAllText($dst, $txt, (New-Object System.Text.UTF8Encoding($false)))
  }
  $readme = Join-Path $Root "README.md"
  if (Test-Path $readme) {
    Copy-Item $readme (Join-Path $Stage "README.md")
  }
  Write-Host "    staged at $Stage"
}
Write-Host "BUILD_OK version=$Version board=$boardId arch=$boardArch"

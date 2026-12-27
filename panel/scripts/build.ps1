param(
  [string]$Version = "1.0.0",
  [switch]$SkipFrontend,
  [switch]$NoStage
)
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$Go = if (Test-Path "C:\Program Files\Go\bin\go.exe") { "C:\Program Files\Go\bin\go.exe" } elseif (Get-Command go.exe -ErrorAction SilentlyContinue) { (Get-Command go.exe).Source } else { throw "go.exe not found (install Go or add it to PATH)" }
$Npm = if (Test-Path "C:\Program Files\nodejs\npm.cmd") { "C:\Program Files\nodejs\npm.cmd" } elseif (Get-Command npm.cmd -ErrorAction SilentlyContinue) { (Get-Command npm.cmd).Source } else { throw "npm.cmd not found (install Node.js or add it to PATH)" }
$Dist = Join-Path $Root "dist"
New-Item -ItemType Directory -Force -Path $Dist | Out-Null

function Step($msg) { Write-Host "==> $msg" }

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
  Step "Build Windows test binary (dist/cca80-panel.exe)"
  $env:CGO_ENABLED = "0"; $env:GOOS = "windows"; $env:GOARCH = "amd64"; Remove-Item Env:GOARM -ErrorAction SilentlyContinue
  & $Go build -trimpath -ldflags "-s -w -X main.version=$Version" -o (Join-Path $Dist "cca80-panel.exe") ./cmd/cca80-panel
  if ($LASTEXITCODE -ne 0) { throw "windows panel build failed" }

  Step "Build linux/arm/v7 binaries"
  $env:CGO_ENABLED = "0"; $env:GOOS = "linux"; $env:GOARCH = "arm"; $env:GOARM = "7"
  & $Go build -trimpath -ldflags "-s -w -X main.version=$Version" -o (Join-Path $Dist "cca80-panel") ./cmd/cca80-panel
  if ($LASTEXITCODE -ne 0) { throw "arm panel build failed" }
  & $Go build -trimpath -ldflags "-s -w" -o (Join-Path $Dist "cca80-panel-helper") ./cmd/cca80-panel-helper
  if ($LASTEXITCODE -ne 0) { throw "arm helper build failed" }
  & $Go build -trimpath -ldflags "-s -w" -o (Join-Path $Dist "cca80-webdav") ./cmd/cca80-webdav
  if ($LASTEXITCODE -ne 0) { throw "arm webdav build failed" }
} finally { Pop-Location }

function Assert-ArmElf($path) {
  if (-not (Test-Path $path)) { throw "missing $path" }
  $bytes = [System.IO.File]::ReadAllBytes($path)
  if ($bytes.Length -lt 64) { throw "$path too small" }
  if (-not ($bytes[0] -eq 0x7F -and $bytes[1] -eq 0x45 -and $bytes[2] -eq 0x4C -and $bytes[3] -eq 0x46)) { throw "$path is not ELF" }
  if ($bytes[4] -ne 1) { throw "$path is not 32-bit ELF" }
  if (-not ($bytes[18] -eq 0x28 -and $bytes[19] -eq 0x00)) { throw "$path is not EM_ARM (e_machine=0x$('{0:x2}' -f $bytes[18]))" }
  Write-Host ("    OK {0}: {1:N0} bytes, ELF32 ARM" -f (Split-Path -Leaf $path), $bytes.Length)
}
Step "Verify ARM ELF binaries"
Assert-ArmElf (Join-Path $Dist "cca80-panel")
Assert-ArmElf (Join-Path $Dist "cca80-panel-helper")
Assert-ArmElf (Join-Path $Dist "cca80-webdav")
$testBin = Join-Path $Dist "cca80-panel.exe"
Write-Host ("    Test binary: {0:N0} bytes" -f (Get-Item $testBin).Length)

if (-not $NoStage) {
  Step "Create deploy staging directory"
  $Stage = Join-Path $Dist "stage"
  if (Test-Path $Stage) { Remove-Item -Recurse -Force $Stage }
  New-Item -ItemType Directory -Force -Path (Join-Path $Stage "deploy") | Out-Null
  Copy-Item (Join-Path $Dist "cca80-panel") (Join-Path $Stage "cca80-panel")
  Copy-Item (Join-Path $Dist "cca80-panel-helper") (Join-Path $Stage "cca80-panel-helper")
  Copy-Item (Join-Path $Dist "cca80-webdav") (Join-Path $Stage "cca80-webdav")
  foreach ($f in @("cca80-panel.service", "cca80-webdav.service", "panel.env.example", "cca80-panel.sudoers", "install-board.sh")) {
    $src = Join-Path $Root "deploy\$f"
    $dst = Join-Path $Stage "deploy\$f"
    $txt = [System.IO.File]::ReadAllText($src).Replace("`r`n", "`n")
    [System.IO.File]::WriteAllText($dst, $txt, (New-Object System.Text.UTF8Encoding($false)))
  }
  # OTA initramfs hook/script (config-preserving OTA) staged for hot-deploy so
  # an already-flashed board can upgrade via /ota without losing configuration.
  $OtaStage = Join-Path $Stage "deploy\ota"
  New-Item -ItemType Directory -Force -Path $OtaStage | Out-Null
  $RepoRoot = Split-Path -Parent $Root
  foreach ($pair in @(@("hook", "hook"), @("cca80-ota", "cca80-ota"))) {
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
Write-Host "BUILD_OK version=$Version"
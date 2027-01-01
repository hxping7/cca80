#requires -Version 5.1
<#
.SYNOPSIS
  FireRouter 多板通用 Armbian 烧录镜像 —— Windows 一键构建入口（默认 board=cubieboard4）。

.DESCRIPTION
  调用 WSL2 (Ubuntu-22.04) 中的 build-image.sh 完成：
    基线 minimal.img → DTS(USB/蓝牙) 编译 → chroot 注入 bluez 等软件包 →
    预装 panel / firerouterIoT / relayd 并设为开机自启 →
    收缩分区 → 输出到 <项目目录>\armbian\ 并生成 .sha256。
  若缺少应用二进制（panel / iot-gateway / relayd）会先自动构建；也可用 -BuildApps 强制重建。
  默认只需执行本脚本即可（已有基线 minimal.img、内核源码树和应用二进制时约 3~5 分钟）。

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File .\build\build-image.ps1
  powershell -ExecutionPolicy Bypass -File .\build\build-image.ps1 -BuildApps
  powershell -ExecutionPolicy Bypass -File .\build\build-image.ps1 -RebuildBase
  powershell -ExecutionPolicy Bypass -File .\build\build-image.ps1 -Name test.img -OutDir .\armbian\test
#>
[CmdletBinding()]
param(
    [switch]$RebuildBase,
    [switch]$BuildApps,
    [string]$Base,
    [string]$OutDir,
    [string]$Name,
    [string]$Board = $(if ($env:FIREROUTER_BOARD) { $env:FIREROUTER_BOARD } else { "cubieboard4" }),
    [string]$WslDistro = "Ubuntu-22.04"
)

$ErrorActionPreference = "Stop"
$env:WSL_UTF8 = "1"
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch {}

function ConvertTo-WslPath([string]$Path) {
    if ([string]::IsNullOrWhiteSpace($Path)) { return $null }
    if ($Path -match '^/') { return $Path }
    $full = [System.IO.Path]::GetFullPath($Path)
    if ($full -match '^([A-Za-z]):\\(.*)$') {
        return "/mnt/$($Matches[1].ToLower())/$($Matches[2] -replace '\\', '/')"
    }
    throw "Cannot convert to WSL path: $Path"
}

$scriptDir  = Split-Path -Parent $MyInvocation.MyCommand.Path
$projectDir = Split-Path -Parent $scriptDir
$wslScript  = ConvertTo-WslPath (Join-Path $scriptDir "build-image.sh")

$profilePath = Join-Path $projectDir ("boards\{0}\profile.json" -f $Board)
if (-not (Test-Path -LiteralPath $profilePath)) { throw "缺少板级 profile: $profilePath" }
$profile = Get-Content -LiteralPath $profilePath -Raw | ConvertFrom-Json
$featureRelayd = $false
if ($profile.features -and $profile.features.relayd) { $featureRelayd = [bool]$profile.features.relayd }

$appBinaries = @(
    (Join-Path $projectDir "panel\dist\firerouter-panel"),
    (Join-Path $projectDir "panel\dist\firerouter-panel-helper"),
    (Join-Path $projectDir "panel\dist\firerouter-webdav"),
    (Join-Path $projectDir "iot-gateway\dist\firerouter-iot")
)
if ($featureRelayd) {
    $appBinaries += (Join-Path $projectDir "relayd\relayd")
}
$missingApps = @($appBinaries | Where-Object { -not (Test-Path -LiteralPath $_) })
if ($BuildApps -or $missingApps.Count -gt 0) {
    $appLabel = if ($featureRelayd) { "panel / iot-gateway / relayd" } else { "panel / iot-gateway" }
    Write-Host "==> 构建应用二进制（$appLabel，board=$Board）..."
    & (Join-Path $projectDir "panel\scripts\build.ps1") -NoStage -Board $Board
    if ($LASTEXITCODE -ne 0) { throw "panel build failed" }
    & (Join-Path $projectDir "iot-gateway\scripts\build.ps1") -Board $Board
    if ($LASTEXITCODE -ne 0) { throw "iot-gateway build failed" }
    if ($featureRelayd -and (-not (Test-Path -LiteralPath (Join-Path $projectDir "relayd\relayd")))) {
        $relaydBuild = ConvertTo-WslPath (Join-Path $projectDir "relayd\build-relayd.sh")
        & wsl.exe -d $WslDistro -u root -- bash $relaydBuild
        if ($LASTEXITCODE -ne 0) { throw "relayd build failed" }
    }
    $stillMissing = @($appBinaries | Where-Object { -not (Test-Path -LiteralPath $_) })
    if ($stillMissing.Count -gt 0) { throw "应用二进制仍缺失: $($stillMissing -join ', ')" }
}

$scriptArgs = @()
if ($RebuildBase) { $scriptArgs += "--rebuild-base" }
if ($Base)        { $scriptArgs += @("--base",    (ConvertTo-WslPath $Base)) }
if ($OutDir)      { $scriptArgs += @("--out-dir", (ConvertTo-WslPath $OutDir)) }
if ($Name)        { $scriptArgs += @("--name",    $Name) }
$scriptArgs += @("--board", $Board)

$logDir = Join-Path $projectDir "logs"
if (-not (Test-Path $logDir)) { New-Item -ItemType Directory -Path $logDir | Out-Null }
$logFile = Join-Path $logDir ("build-image-{0}.log" -f (Get-Date -Format "yyyyMMdd-HHmmss"))

Write-Host "==> WSL: bash $wslScript $($scriptArgs -join ' ')"
Write-Host "==> log: $logFile"

$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($logFile, "", $utf8NoBom)

$wslArgs = @("-d", $WslDistro, "-u", "root", "--", "bash", $wslScript) + $scriptArgs

# NOTE: wsl.exe 会向 stderr 输出进度信息；在 Windows PowerShell 5.1 下
#       $ErrorActionPreference=Stop 遇到 native stderr 会抛 NativeCommandError，
#       所以这里临时改成 Continue，并手工根据 $LASTEXITCODE 判定成败。
$rc = 1
$ErrorActionPreference = "Continue"
try {
    & wsl.exe @wslArgs 2>&1 | ForEach-Object {
        $line = if ($_ -is [System.Management.Automation.ErrorRecord]) { $_.Exception.Message } else { "$_" }
        if ($null -ne $line) {
            Write-Host $line
            [System.IO.File]::AppendAllText($logFile, $line + [Environment]::NewLine, $utf8NoBom)
        }
    }
    $rc = $LASTEXITCODE
} finally {
    $ErrorActionPreference = "Stop"
}

if ($rc -ne 0) {
    Write-Host "BUILD FAILED (exit $rc), see log: $logFile" -ForegroundColor Red
    exit $rc
}
Write-Host "BUILD OK, log: $logFile" -ForegroundColor Green
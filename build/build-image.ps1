#requires -Version 5.1
<#
.SYNOPSIS
  CC-A80 (Cubieboard4) Armbian 6.12 功能完整烧录镜像 —— Windows 一键构建入口。

.DESCRIPTION
  调用 WSL2 (Ubuntu-22.04) 中的 build-image.sh 完成：
    基线 minimal.img → DTS(USB/蓝牙) 编译 → chroot 注入 bluez 等软件包 →
    收缩分区 → 输出到 E:\work\cca80\armbian\ 并生成 .sha256。
  默认只需执行本脚本即可（已有基线 minimal.img 与内核源码树时约 2~4 分钟）。

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1
  powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1 -RebuildBase
  powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1 -Name test.img -OutDir E:\work\cca80\armbian\test
#>
[CmdletBinding()]
param(
    [switch]$RebuildBase,
    [string]$Base,
    [string]$OutDir,
    [string]$Name,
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

$scriptArgs = @()
if ($RebuildBase) { $scriptArgs += "--rebuild-base" }
if ($Base)        { $scriptArgs += @("--base",    (ConvertTo-WslPath $Base)) }
if ($OutDir)      { $scriptArgs += @("--out-dir", (ConvertTo-WslPath $OutDir)) }
if ($Name)        { $scriptArgs += @("--name",    $Name) }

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
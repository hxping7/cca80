param(
  [string]$Version = "1.0.0",
  [switch]$SkipBuild,
  [string]$TargetHost = ""
)
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
if (-not $SkipBuild) {
  & (Join-Path $PSScriptRoot "build.ps1") -Version $Version
  if ($LASTEXITCODE -ne 0) { throw "build failed" }
}
# SSH HOST 支持 -TargetHost 或环境变量 FIREROUTER_HOST 覆盖（默认 192.168.1.253）。
if (-not $TargetHost) { $TargetHost = $env:FIREROUTER_HOST }
if (-not $TargetHost) { $TargetHost = "192.168.1.253" }
$env:FIREROUTER_HOST = $TargetHost
$wslPath = "/mnt/" + $Root.Substring(0,1).ToLower() + $Root.Substring(2).Replace('\','/')
& wsl.exe -d Ubuntu-22.04 -- bash "$wslPath/scripts/deploy.sh"
if ($LASTEXITCODE -ne 0) { throw "deploy failed ($LASTEXITCODE)" }
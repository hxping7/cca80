#Requires -Version 7.0
<#
.SYNOPSIS
  Deploy firerouter-iot to the CC-A80 board (192.168.1.253) via WSL SSH.

.DESCRIPTION
  - Copies dist\firerouter-iot + deploy files to /tmp/firerouter-iot-deploy on the board
    through WSL Ubuntu (Windows ssh hangs on this network).
  - Runs deploy/install-board.sh as root on the board.
  - NEVER reboots the board and NEVER touches relayd / firerouter-panel / netplan /
    networkd / br0 / wlan0.
  - The first-start admin password defaults to -AdminPassword or the
    FIREROUTER_IOT_ADMIN_PASSWORD env var. It is only used when the admin account
    does not exist yet (subsequent deploys keep the existing password).
#>
param(
    [string]$BoardHost = "192.168.1.253",
    [string]$AdminPassword = $(if ($env:FIREROUTER_IOT_ADMIN_PASSWORD) { $env:FIREROUTER_IOT_ADMIN_PASSWORD } else { $null }),
    [switch]$SkipBuild,
    [string]$Version = "0.1.0",
    # Optional override of the panel-proxy SSO shared secret path on the board
    # (tests / dev). Empty -> keep the board default /etc/firerouter/sso.key.
    [string]$SsoKeyFile = ""
)
$ErrorActionPreference = "Stop"
$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo

if (-not $SkipBuild) {
    & (Join-Path $PSScriptRoot "build.ps1") -Version $Version
    if ($LASTEXITCODE -ne 0) { throw "build failed" }
}

$dist = Join-Path $repo "dist"
$bin = Join-Path $dist "firerouter-iot"
if (-not (Test-Path $bin)) { throw "missing $bin (run scripts/build.ps1 first)" }

# Convert a Windows path under E:\ to its WSL mount path.
function To-Wsl([string]$p) {
    $full = (Resolve-Path $p).Path
    if ($full -match '^([A-Za-z]):\\(.*)$') { return "/mnt/$($Matches[1].ToLower())/$($Matches[2] -replace '\\','/')" }
    throw "path not on a drive: $full"
}

$wslDist = "Ubuntu-22.04"
$sshOpts = "-i ~/.ssh/id_ed25519 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 -o ServerAliveInterval=15"

# Stage directory on the board.
$stage = "/tmp/firerouter-iot-deploy"
$files = @(
    @{ src = $bin; dst = "firerouter-iot" },
    @{ src = (Join-Path $repo "deploy\firerouter-iot-helper"); dst = "firerouter-iot-helper" },
    @{ src = (Join-Path $repo "deploy\firerouter-iot.service"); dst = "firerouter-iot.service" },
    @{ src = (Join-Path $repo "deploy\firerouter-iot.sudoers"); dst = "firerouter-iot.sudoers" },
    @{ src = (Join-Path $repo "deploy\config.example.json"); dst = "config.json" },
    @{ src = (Join-Path $repo "deploy\install-board.sh"); dst = "install-board.sh" },
    # Idempotent panel-proxy SSO provisioning (group firerouter-sso, /etc/firerouter/sso.key).
    @{ src = (Join-Path $repo "deploy\setup-sso-key.sh"); dst = "setup-sso-key.sh" }
)
$scpArgs = ($files | ForEach-Object { "'$(To-Wsl $_.src)'" }) -join " "
$dstArg = "root@${BoardHost}:$stage/"

$remotePrep = "rm -rf $stage && mkdir -p $stage && chmod 700 $stage"
Write-Host "[deploy] preparing $stage on $BoardHost"
wsl -d $wslDist -- bash -lc "ssh $sshOpts root@$BoardHost '$remotePrep'"
if ($LASTEXITCODE -ne 0) { throw "ssh prepare failed (is the board reachable?)" }

Write-Host "[deploy] uploading $($files.Count) files"
wsl -d $wslDist -- bash -lc "scp $sshOpts $scpArgs $dstArg"
if ($LASTEXITCODE -ne 0) { throw "scp failed" }

Write-Host "[deploy] running install-board.sh on the board"
$envLine = ""
if ($AdminPassword) {
    $envLine += "ADMIN_PASSWORD='" + ($AdminPassword -replace "'", "'\''") + "' "
}
if ($SsoKeyFile) {
    $envLine += "SSO_KEY_FILE='" + ($SsoKeyFile -replace "'", "'\''") + "' "
}
$remoteRun = "cd $stage && mv -f config.example.json config.json && ${envLine}bash $stage/install-board.sh"
wsl -d $wslDist -- bash -lc "ssh $sshOpts root@$BoardHost `"$remoteRun`""
if ($LASTEXITCODE -ne 0) { throw "install-board.sh failed" }
Write-Host "[deploy] done. Console: http://${BoardHost}/iot/ (via panel :80 reverse proxy)  Backend: 127.0.0.1:8090 (loopback only)  MQTT: ${BoardHost}:1883"
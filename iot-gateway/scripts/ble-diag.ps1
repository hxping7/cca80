# ble-diag.ps1 — run the read-only BLE diagnosis snapshot on the CC-A80 board
# over WSL SSH. Read-only: no state-changing commands on the board.
#
# Usage:
#   pwsh scripts/ble-diag.ps1                 # default root@192.168.1.253
#   pwsh scripts/ble-diag.ps1 -Host 192.168.1.253 -User root

param(
    [string]$Host_ = "192.168.1.253",
    [string]$User  = "root"
)

$repo = Split-Path -Parent $PSScriptRoot
$scriptRel = ".scratch/ble-diag-readonly.sh"
$wslPath = "/mnt/e/work/cca80/iot-gateway/$scriptRel"

wsl -d Ubuntu-22.04 -- bash -lc `
    "ssh -i ~/.ssh/id_ed25519 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 ${User}@${Host_} 'bash -s' < $wslPath"

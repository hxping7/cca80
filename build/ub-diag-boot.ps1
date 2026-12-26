param(
  [string]$PortName = 'COM4',
  [int]$Baud = 115200,
  [string]$OutFile = 'E:\work\cca80\logs\armbian-diag1.log',
  [int]$WaitPromptSec = 150,
  [int]$CaptureAfterBootSec = 70
)
$ErrorActionPreference = 'Stop'
$p = New-Object System.IO.Ports.SerialPort
$p.PortName = $PortName; $p.BaudRate = $Baud; $p.Parity = 'None'; $p.DataBits = 8; $p.StopBits = 'One'
$p.ReadTimeout = 20; $p.WriteTimeout = 500
$p.Encoding = [System.Text.Encoding]::ASCII
$sb = New-Object System.Text.StringBuilder
$utf8 = New-Object System.Text.UTF8Encoding $false
[System.IO.File]::WriteAllText($OutFile, '', $utf8)
$script:lastFlush = Get-Date
function Flush() {
  if (((Get-Date) - $script:lastFlush).TotalMilliseconds -gt 700) {
    try { [System.IO.File]::WriteAllText($OutFile, $sb.ToString(), $utf8) } catch {}
    $script:lastFlush = Get-Date
  }
}
function Drain() {
  $s = ''
  while ($p.BytesToRead -gt 0) { $s += $p.ReadExisting() }
  if ($s.Length -gt 0) { [void]$sb.Append($s) }
  Flush
  return $s
}
function SendLine([string]$line) {
  $b = [System.Text.Encoding]::ASCII.GetBytes($line + "`r")
  [void]$p.Write($b, 0, $b.Length)
}
$p.Open()
try {
  # Phase 1: spam CR until U-Boot prompt shows (or timeout)
  $deadline = (Get-Date).AddSeconds($WaitPromptSec)
  $gotPrompt = $false
  $nextSpam = Get-Date
  while ((Get-Date) -lt $deadline) {
    if ((Get-Date) -ge $nextSpam) {
      $b = [byte[]]@(13)
      try { [void]$p.Write($b, 0, 1) } catch {}
      $nextSpam = (Get-Date).AddMilliseconds(120)
    }
    $d = Drain
    if ($sb.ToString() -match '=> $' -or $sb.ToString() -match '=>\s*$') { $gotPrompt = $true; break }
    Start-Sleep -Milliseconds 10
  }
  [void]$sb.Append("`r`n##### prompt=$gotPrompt #####`r`n")
  if ($gotPrompt) {
    Start-Sleep -Milliseconds 400
    $null = Drain
    $cmds = @(
      @('setenv bootargs root=UUID=e650d8a6-f8ba-4152-b511-46ecc1765d69 rootwait rootfstype=ext4 console=ttyS0,115200 earlycon ignore_loglevel loglevel=8 panic=15', 600),
      @('load mmc 1:1 0x22000000 /boot/vmlinuz-6.12.123-legacy-sunxi', 1600),
      @('load mmc 1:1 0x23400000 /boot/uInitrd', 2200),
      @('load mmc 1:1 0x23000000 /boot/dtb/sun9i-a80-cubieboard4.dtb', 800),
      @('bootz 0x22000000 0x23400000 0x23000000', 1000)
    )
    foreach ($c in $cmds) {
      [void]$sb.Append("`r`n##### SEND: $($c[0]) #####`r`n")
      SendLine $c[0]
      $until = (Get-Date).AddMilliseconds($c[1])
      while ((Get-Date) -lt $until) { $null = Drain; Start-Sleep -Milliseconds 20 }
    }
    $end = (Get-Date).AddSeconds($CaptureAfterBootSec)
    while ((Get-Date) -lt $end) { $null = Drain; Start-Sleep -Milliseconds 25 }
  }
} finally {
  try { $p.Close(); $p.Dispose() } catch {}
  [System.IO.File]::WriteAllText($OutFile, $sb.ToString(), $utf8)
}
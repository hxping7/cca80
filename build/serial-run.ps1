param(
  [string]$PortName = 'COM4',
  [int]$Baud = 115200,
  [string]$OutFile = 'E:\work\cca80\logs\serial-run.log',
  [int]$InitialDelayMs = 300,
  [switch]$Interrupt,
  [string[]]$Commands = @(),
  [int[]]$WaitsMs = @(),
  [int]$TailMs = 1500,
  [switch]$Append
)
$ErrorActionPreference = 'Stop'
$p = New-Object System.IO.Ports.SerialPort
$p.PortName = $PortName; $p.BaudRate = $Baud; $p.Parity = 'None'; $p.DataBits = 8; $p.StopBits = 'One'
$p.ReadTimeout = 20; $p.WriteTimeout = 500
$p.Encoding = [System.Text.Encoding]::ASCII
$sb = New-Object System.Text.StringBuilder
function Drain() {
  $s = ''
  while ($p.BytesToRead -gt 0) { $s += $p.ReadExisting() }
  if ($s.Length -gt 0) { [void]$sb.Append($s) }
  Start-Sleep -Milliseconds 15
  while ($p.BytesToRead -gt 0) { $s2 = $p.ReadExisting(); $s += $s2; [void]$sb.Append($s2) }
  return $s
}
function SendRaw([byte[]]$bytes) { [void]$p.Write($bytes, 0, $bytes.Length) }
function SendLine([string]$line) {
  $b = [System.Text.Encoding]::ASCII.GetBytes($line + "`r")
  SendRaw $b
}
$p.Open()
try {
  Start-Sleep -Milliseconds 100
  $null = Drain
  if ($Interrupt) {
    SendRaw ([byte[]]@(3))
    Start-Sleep -Milliseconds 300
    $null = Drain
    SendRaw ([byte[]]@(3))
    Start-Sleep -Milliseconds 300
    $null = Drain
    SendRaw ([byte[]]@(13))
    Start-Sleep -Milliseconds 400
    $null = Drain
  }
  if ($InitialDelayMs -gt 0) { Start-Sleep -Milliseconds $InitialDelayMs; $null = Drain }
  for ($i = 0; $i -lt $Commands.Count; $i++) {
    $cmd = $Commands[$i]
    $wait = if ($i -lt $WaitsMs.Count) { $WaitsMs[$i] } else { 800 }
    [void]$sb.Append("`r`n##### SEND($wait ms): $cmd #####`r`n")
    SendLine $cmd
    $until = (Get-Date).AddMilliseconds($wait)
    while ((Get-Date) -lt $until) { $null = Drain; Start-Sleep -Milliseconds 20 }
  }
  $tailUntil = (Get-Date).AddMilliseconds($TailMs)
  while ((Get-Date) -lt $tailUntil) { $null = Drain; Start-Sleep -Milliseconds 20 }
} finally {
  try { $p.Close(); $p.Dispose() } catch {}
  $utf8 = New-Object System.Text.UTF8Encoding $false
  if ($Append -and (Test-Path $OutFile)) { [System.IO.File]::AppendAllText($OutFile, $sb.ToString(), $utf8) } else { [System.IO.File]::WriteAllText($OutFile, $sb.ToString(), $utf8) }
  Write-Output $sb.ToString()
}
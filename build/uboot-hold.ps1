param([int]$Seconds = 180, [string]$OutFile = "E:\work\cca80\logs\uboot-hold.log")
$ErrorActionPreference = "Stop"
if (Test-Path $OutFile) { Remove-Item $OutFile }
$sp = New-Object System.IO.Ports.SerialPort "COM4", 115200, "None", 8, "One"
$sp.ReadTimeout = 80
$sp.Encoding = [Text.Encoding]::ASCII
$sp.Open()
$buf = New-Object char[] 4096
$tail = ""
$sw = [IO.StreamWriter]::new($OutFile, $false, (New-Object Text.UTF8Encoding $false))
$sw.AutoFlush = $true
$end = (Get-Date).AddSeconds($Seconds)
$stopped = $false
while ((Get-Date) -lt $end) {
  try {
    $n = $sp.Read($buf, 0, $buf.Length)
    if ($n -gt 0) {
      $s = -join $buf[0..($n-1)]
      $sw.Write($s)
      $tail = ($tail + $s); if ($tail.Length -gt 200) { $tail = $tail.Substring($tail.Length - 200) }
      if ((-not $stopped) -and ($tail -match '(=>\s*$|#\s*$|\$ \s*$)') -and ($tail -match 'U-Boot|sunxi|=>')) { $stopped = $true; Start-Sleep -Milliseconds 250; break }
    }
  } catch [TimeoutException] {
    if (-not $stopped) { try { $sp.Write(" ") } catch {} }
  }
}
$sw.Write("`n[UBOOT_HOLD_END stopped=$stopped]`n"); $sw.Close(); $sp.Close()
Write-Output ("UBOOT_HOLD_END stopped=" + $stopped)
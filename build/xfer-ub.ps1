param(
  [string]$B64 = 'E:\work\cca80\build\ub-fixed.b64',
  [int]$ChunkLines = 250,
  [int]$PerLineMs = 5,
  [string]$PortName = 'COM4'
)
$ErrorActionPreference = 'Stop'
$p = New-Object System.IO.Ports.SerialPort
$p.PortName = $PortName; $p.BaudRate = 115200; $p.Parity = 'None'; $p.DataBits = 8; $p.StopBits = 'One'
$p.ReadTimeout = 50; $p.Open()
$enc = [Text.Encoding]::ASCII
function W($s) { $b = $enc.GetBytes($s); [void]$p.Write($b, 0, $b.Length) }
function Drain() { $o=''; while ($true) { $s=$p.ReadExisting(); if (-not $s) { break }; $o += $s }; return $o }
function Cmd([string]$c, [int]$waitMs = 900) {
  $null = Drain
  W ($c + "`n"); Start-Sleep -Milliseconds $waitMs
  return (Drain)
}
Start-Sleep -Milliseconds 200
$null = Drain
$lines = [IO.File]::ReadAllLines($B64)
[void](Cmd "export PATH=/tmp/bin:/bin; rm -f /tmp/ub.b64; echo READY" 600)
$expected = 0; $idx = 0; $chunkNo = 0
while ($idx -lt $lines.Count) {
  $chunkNo++
  $end = [Math]::Min($idx + $ChunkLines, $lines.Count) - 1
  $ok = $false
  for ($try = 1; $try -le 3 -and -not $ok; $try++) {
    $plm = $PerLineMs * $try
    $chunkBytes = 0
    W "cat >> /tmp/ub.b64 <<'XEOF'`n"; Start-Sleep -Milliseconds 200
    for ($i = $idx; $i -le $end; $i++) {
      $t = $lines[$i] + "`n"
      W $t
      $chunkBytes += $t.Length
      if ($plm -gt 0) { Start-Sleep -Milliseconds $plm }
    }
    W "XEOF`n"; Start-Sleep -Milliseconds 1200
    $r = Cmd "wc -c /tmp/ub.b64" 700
    $now = -1
    if ($r -match '(\d+)\s+/tmp/ub\.b64') { $now = [int]$Matches[1] }
    if ($now -eq ($expected + $chunkBytes)) {
      $expected += $chunkBytes; $ok = $true
      Write-Output ("chunk {0} lines {1}-{2} OK ({3} B cum, pace {4} ms/line)" -f $chunkNo, $idx, $end, $expected, $plm)
    } else {
      Write-Output ("chunk {0} lines {1}-{2} MISMATCH got {3} want {4} (try {5}, pace {6})" -f $chunkNo, $idx, $end, $now, ($expected + $chunkBytes), $try, $plm)
      # restore file to previous verified state before retry
      if ($expected -gt 0) {
        [void](Cmd ("head -c {0} /tmp/ub.b64 > /tmp/ub.tmp && mv /tmp/ub.tmp /tmp/ub.b64" -f $expected) 600)
      } else {
        [void](Cmd "rm -f /tmp/ub.b64; touch /tmp/ub.b64" 500)
      }
    }
  }
  if (-not $ok) { Write-Output "ABORT at chunk $chunkNo"; $p.Close(); exit 1 }
  $idx = $end + 1
}
$r = Cmd "wc -c /tmp/ub.b64; base64 -d /tmp/ub.b64 > /tmp/ub.gz; md5sum /tmp/ub.gz; gunzip -c /tmp/ub.gz > /tmp/ub.bin; md5sum /tmp/ub.bin; ls -l /tmp/ub.bin" 3500
Write-Output ("FINAL: " + ($r -replace "`r?`n", ' | '))
$p.Close()


param([int]$TotalSec = 300, [string]$OutFile = "E:\work\cca80\logs\initramfs-fix.log")
$sp = New-Object System.IO.Ports.SerialPort "COM4", 115200, "None", 8, "One"
$sp.ReadTimeout = 120; $sp.Encoding = [Text.Encoding]::ASCII; $sp.Open()
if (Test-Path $OutFile) { Remove-Item $OutFile }
$sw = [IO.StreamWriter]::new($OutFile, $false, (New-Object Text.UTF8Encoding $false)); $sw.AutoFlush = $true
$buf = New-Object char[] 4096
$tail = ""
$stage = 0
$t0 = Get-Date
$sentFsckAt = $null; $fsckDoneAt = $null
while (((Get-Date) - $t0).TotalSeconds -lt $TotalSec) {
  try {
    $n = $sp.Read($buf, 0, $buf.Length)
    if ($n -gt 0) {
      $s = -join $buf[0..($n-1)]
      $sw.Write($s)
      $tail = $tail + $s; if ($tail.Length -gt 6000) { $tail = $tail.Substring($tail.Length - 6000) }
    }
  } catch [TimeoutException] {}
  $now = Get-Date
  if ($stage -eq 0) {
    if ($tail -match '\(initramfs\)\s*$') {
      $sw.Write("`n[FIX] initramfs prompt detected, sending e2fsck`n")
      $sp.Write("fsck.ext4 -y -b 32768 /dev/mmcblk2p1`r")
      $stage = 1; $sentFsckAt = $now
    }
  } elseif ($stage -eq 1) {
    if ($tail -match 'armbi_root: \d+/\d+ files') {
      $fsckDoneAt = $now; $stage = 2
      $sw.Write("`n[FIX] e2fsck summary seen`n")
    } elseif (($now - $sentFsckAt).TotalSeconds -gt 150) {
      $sw.Write("`n[FIX] TIMEOUT waiting e2fsck output`n"); $stage = 9
    }
  } elseif ($stage -eq 2) {
    if (($now - $fsckDoneAt).TotalSeconds -gt 2) {
      $sw.Write("`n[FIX] sending exit to resume boot`n")
      $sp.Write("exit`r")
      $stage = 3
    }
  }
}
$sw.Write("`n[FIX_SCRIPT_END stage=$stage]`n"); $sw.Close(); $sp.Close()
Write-Output ("FIX_SCRIPT_END stage=" + $stage)
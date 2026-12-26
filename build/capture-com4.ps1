param([int]$Seconds = 150, [string]$OutFile = "E:\work\cca80\logs\armbian-cold4.log")
$ErrorActionPreference = "Stop"
$sp = New-Object System.IO.Ports.SerialPort "COM4", 115200, "None", 8, "One"
$sp.ReadTimeout = 500
$sp.Encoding = [Text.Encoding]::ASCII
$sp.Open()
$sw = [IO.StreamWriter]::new($OutFile, $false, (New-Object Text.UTF8Encoding $false))
$sw.AutoFlush = $true
$end = (Get-Date).AddSeconds($Seconds)
$buf = New-Object char[] 4096
while ((Get-Date) -lt $end) {
  try { $n = $sp.Read($buf, 0, $buf.Length); if ($n -gt 0) { $s = -join $buf[0..($n-1)]; $sw.Write($s); Write-Output -NoNewline $s } } catch [TimeoutException] {}
}
$sw.Close(); $sp.Close()
Write-Output ("`n[CAPTURE_END] -> " + $OutFile)
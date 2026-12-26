param(
  [int]$Seconds = 300,
  [Parameter(Mandatory=$true)][string]$OutFile,
  [string]$PortName = 'COM4',
  [int]$Baud = 115200
)
$ErrorActionPreference = 'Stop'
$p = New-Object System.IO.Ports.SerialPort $PortName,$Baud,'None',8,'One'
$p.ReadTimeout = 300; $p.WriteTimeout = 2000
$enc = [System.Text.Encoding]::UTF8
$sb = New-Object System.Text.StringBuilder
[System.IO.File]::WriteAllText($OutFile, '', (New-Object System.Text.UTF8Encoding $false))
try {
  $p.Open()
  $deadline = (Get-Date).AddSeconds($Seconds)
  $lastFlush = Get-Date
  while((Get-Date) -lt $deadline){
    if($p.BytesToRead -gt 0){
      $buf = New-Object byte[] 4096
      $n = $p.Read($buf, 0, [Math]::Min($buf.Length, $p.BytesToRead))
      if($n -gt 0){ [void]$sb.Append($enc.GetString($buf, 0, $n)) }
    } else { Start-Sleep -Milliseconds 25 }
    if(((Get-Date) - $lastFlush).TotalMilliseconds -gt 1000){
      [System.IO.File]::WriteAllText($OutFile, $sb.ToString().Replace("`0",''), (New-Object System.Text.UTF8Encoding $false))
      $lastFlush = Get-Date
    }
  }
} finally {
  try { $p.Close(); $p.Dispose() } catch {}
  [System.IO.File]::WriteAllText($OutFile, $sb.ToString().Replace("`0",''), (New-Object System.Text.UTF8Encoding $false))
}
Write-Output ("captured {0} chars -> {1}" -f $sb.Length, $OutFile)
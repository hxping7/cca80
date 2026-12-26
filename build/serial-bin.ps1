param([string[]]$Cmd, [int]$WaitSec = 3, [string]$LogFile = "E:\work\cca80\logs\serial2.log")
$sp = New-Object System.IO.Ports.SerialPort "COM4", 115200, "None", 8, "One"
$sp.ReadTimeout = 200; $sp.Encoding = [Text.Encoding]::Latin1; $sp.Open()
$sb = New-Object System.Text.StringBuilder; $buf = New-Object char[] 16384
function Drain([double]$sec){ $e=(Get-Date).AddSeconds($sec); while((Get-Date) -lt $e){ try{ $n=$sp.Read($buf,0,$buf.Length); if($n -gt 0){ [void]$sb.Append((-join $buf[0..($n-1)])) } } catch [TimeoutException]{} } }
Drain 0.4
foreach($c in $Cmd){ $sp.Write($c + "`n"); Drain 0.8 }
Drain $WaitSec
$sp.Close()
$enc = [Text.Encoding]::Latin1
[IO.File]::WriteAllText($LogFile, $sb.ToString(), $enc)
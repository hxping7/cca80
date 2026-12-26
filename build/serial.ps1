param([string[]]$Cmd, [int]$WaitSec = 5, [string]$LogFile = "E:\work\cca80\logs\uboot-cmd.log")
$sp = New-Object System.IO.Ports.SerialPort "COM4", 115200, "None", 8, "One"
$sp.ReadTimeout = 200; $sp.Encoding = [Text.Encoding]::ASCII; $sp.Open()
$sb = New-Object System.Text.StringBuilder
$buf = New-Object char[] 8192
function Drain([double]$sec){ $e=(Get-Date).AddSeconds($sec); while((Get-Date) -lt $e){ try{ $n=$sp.Read($buf,0,$buf.Length); if($n -gt 0){ [void]$sb.Append((-join $buf[0..($n-1)])) } } catch [TimeoutException]{} } }
Drain 0.6
foreach($c in $Cmd){ $sp.Write($c + "`n"); Drain 0.8 }
Drain $WaitSec
$sp.Close()
$s = $sb.ToString()
[IO.File]::AppendAllText($LogFile, $s, (New-Object Text.UTF8Encoding $false))
$s
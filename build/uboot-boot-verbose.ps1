param([int]$Seconds = 100, [string]$OutFile = "E:\work\cca80\logs\uboot-verbose-boot.log")
$sp = New-Object System.IO.Ports.SerialPort "COM4", 115200, "None", 8, "One"
$sp.ReadTimeout = 150; $sp.Encoding = [Text.Encoding]::ASCII; $sp.Open()
$sw = [IO.StreamWriter]::new($OutFile, $false, (New-Object Text.UTF8Encoding $false)); $sw.AutoFlush = $true
$buf = New-Object char[] 8192
function Drain([double]$sec){ $e=(Get-Date).AddSeconds($sec); while((Get-Date) -lt $e){ try{ $n=$sp.Read($buf,0,$buf.Length); if($n -gt 0){ $sw.Write((-join $buf[0..($n-1)])) } } catch [TimeoutException]{} } }
Drain 0.5
$cmds = @(
 'setenv bootargs root=UUID=e650d8a6-f8ba-4152-b511-46ecc1765d69 rootwait rootfstype=ext4 console=ttyS0,115200 earlycon=uart,mmio32,0x07000000,115200 loglevel=7 ignore_loglevel',
 'ext4load mmc 1:1 0x23400000 /boot/uInitrd',
 'ext4load mmc 1:1 0x22000000 /boot/zImage',
 'ext4load mmc 1:1 0x23000000 /boot/dtb/sun9i-a80-cubieboard4.dtb',
 'bootz 0x22000000 0x23400000 0x23000000'
)
foreach($c in $cmds){ $sp.Write($c + "`n"); Drain 1.2 }
Drain $Seconds
$sp.Close(); $sw.Close()
Write-Output "VERBOSE_CAPTURE_DONE $OutFile"
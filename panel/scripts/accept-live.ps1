#requires -Version 7
param([string]$Base = 'http://192.168.1.253', [string]$User = 'admin', [string]$Pass = 'firerouter-admin')
$ErrorActionPreference = 'Stop'
$script:fail = 0
function Req {
  param([string]$Method, [string]$Path, $Body = $null, [switch]$NoAuth, [int]$Timeout = 60)
  $p = @{ Uri = ($Base + $Path); Method = $Method; SkipHttpErrorCheck = $true; TimeoutSec = $Timeout; WebSession = $script:s }
  if ($null -ne $Body) {
    $p.ContentType = 'application/json; charset=utf-8'
    $p.Body = ($Body | ConvertTo-Json -Depth 10 -Compress)
  }
  $r = Invoke-WebRequest @p
  return $r
}
function J { param($Resp) try { return ($Resp.Content | ConvertFrom-Json -Depth 20) } catch { return $null } }
function Check {
  param([string]$Name, [bool]$Cond, [string]$Detail = '')
  if ($Cond) { Write-Host ("PASS  {0}  {1}" -f $Name, $Detail) }
  else { $script:fail++; Write-Host ("FAIL  {0}  {1}" -f $Name, $Detail) }
}

$script:s = New-Object Microsoft.PowerShell.Commands.WebRequestSession

# --- auth ---
$r = Req GET '/api/system/status' -NoAuth
Check 'unauth api 401' ($r.StatusCode -eq 401)
$r = Req POST '/api/auth/login' @{ username = $User; password = $Pass } -NoAuth
$d = J $r
Check 'login 200' ($r.StatusCode -eq 200 -and $d.token.Length -eq 64) "token_len=$($d.token.Length)"
$r = Req GET '/api/auth/me'
Check 'me admin' ((J $r).username -eq 'admin')

# --- bluetooth semantics (adapt to current hci0 availability) ---
$r = Req GET '/api/bluetooth/status'
$bt = J $r
Check 'bt status 200' ($r.StatusCode -eq 200 -and $null -ne $bt.available) "available=$($bt.available)"
$r = Req POST '/api/bluetooth/scan' @{ seconds = 1 }
Check 'bt scan invalid seconds 400' ($r.StatusCode -eq 400)
if ($bt.available) {
  # hci0 已恢复可用：电源开启保持幂等，不执行真实扫描（避免改变周边蓝牙状态）
  $r = Req POST '/api/bluetooth/power' @{ on = $true }
  $p = J $r
  Check 'bt power available 200' ($r.StatusCode -eq 200 -and $p.ok -eq $true) "status=$($r.StatusCode)"
} else {
  $r = Req POST '/api/bluetooth/power' @{ on = $true }
  Check 'bt power 409 bluetooth_unavailable' ($r.StatusCode -eq 409 -and (J $r).error.code -eq 'bluetooth_unavailable') "status=$($r.StatusCode)"
  $r = Req POST '/api/bluetooth/scan' @{ seconds = 3 }
  Check 'bt scan 409 bluetooth_unavailable' ($r.StatusCode -eq 409 -and (J $r).error.code -eq 'bluetooth_unavailable') "status=$($r.StatusCode)"
}
$r = Req GET '/api/bluetooth/devices'
Check 'bt devices 200' ($r.StatusCode -eq 200)

# --- network validation only (no real wifi/ip change) ---
$r = Req POST '/api/network/wifi/connect' @{ ssid = ''; password = 'x' }
Check 'wifi connect invalid 400' ($r.StatusCode -eq 400)
$r = Req PUT '/api/network/extra' @{ addresses = @('999.1.1.1/24') }
Check 'extra invalid cidr 400' ($r.StatusCode -eq 400)
$r = Req PUT '/api/network/extra' @{ addresses = @('192.168.1.253/24') }
Check 'extra management ip rejected 400' ($r.StatusCode -eq 400)
$r = Req GET '/api/network/overview'
$ov = J $r
Check 'network overview live' ($r.StatusCode -eq 200 -and $ov.management_ip -eq '192.168.1.253' -and $ov.relayd.active -eq $true -and $ov.relayd.rules_ok -eq $true -and $ov.pending -eq $null) "extra=$($ov.extra_addresses -join ',')"
$br = $ov.interfaces | Where-Object { $_.name -eq 'br0' }
Check 'network br0 detail' ($br.mac -eq '04:e6:76:32:f7:75' -and $br.rx_bytes -gt 0 -and $br.flags.Count -gt 0) "mac=$($br.mac) rx=$($br.rx_bytes) flags=$($br.flags -join ',')"

# --- nathub validation ---
$r = Req PUT '/api/nathub' @{ web_url = 'ftp://bad'; api_url = '' }
Check 'nathub invalid url 400' ($r.StatusCode -eq 400)

# --- site pages + files + public ---
$slug = 'acc-test-' + [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
$r = Req POST '/api/site/pages' @{ slug = $slug; title = 'ACC 验收页'; content_html = '<h1>ACC OK</h1><p>hello</p>'; published = $true }
$page = (J $r).page
Check 'site page create' ($r.StatusCode -eq 200 -and $page.id) "status=$($r.StatusCode) id=$($page.id)"
$r = Req GET "/site/$slug" -NoAuth
Check 'site public page 200' ($r.StatusCode -eq 200 -and $r.Content -like '*ACC OK*' -and $r.Headers['Content-Security-Policy']) "csp=$([bool]$r.Headers['Content-Security-Policy'])"
$r = Req GET '/site/' -NoAuth
Check 'site index lists page' ($r.StatusCode -eq 200 -and $r.Content -like '*ACC 验收页*')
$payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('panel upload ok'))
$r = Req POST '/api/site/files' @{ name = 'acc-test.txt'; content_base64 = $payload }
Check 'site file upload json' ($r.StatusCode -in 200,201)
$r = Req GET '/site-files/acc-test.txt' -NoAuth
Check 'site file public' ($r.StatusCode -eq 200 -and $r.Content -eq 'panel upload ok')
$r = Req DELETE '/api/site/files/acc-test.txt'
Check 'site file delete' ($r.StatusCode -eq 200)
$r = Req GET '/site-files/acc-test.txt' -NoAuth
Check 'site file gone 404' ($r.StatusCode -eq 404)
$r = Req DELETE "/api/site/pages/$($page.id)"
Check 'site page delete' ($r.StatusCode -eq 200)
$r = Req GET "/site/$slug" -NoAuth
Check 'site page gone 404' ($r.StatusCode -eq 404)

# --- proxy ---
$ovPre = J (Req GET '/api/proxy/overview')
$sbInstalled = [bool]$ovPre.cores.sing_box.installed
$xrInstalled = [bool]$ovPre.cores.xray.installed
$expectedCore = if ($sbInstalled) { 'sing-box' } elseif ($xrInstalled) { 'xray' } else { '' }
$vmessObj = @{ v = '2'; ps = 'ACC-VMess'; add = '127.0.0.1'; port = '9'; id = '11111111-1111-1111-1111-111111111111'; aid = '0'; scy = 'auto'; net = 'ws'; type = 'none'; host = ''; path = '/'; tls = ''; sni = '' } | ConvertTo-Json -Compress
$link = 'vmess://' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($vmessObj))
$r = Req POST '/api/proxy/nodes' @{ link = $link }
$pnode = J $r
$nodeId = $null
if ($pnode -and $pnode.node) { $nodeId = $pnode.node.id } elseif ($pnode -and $pnode.id) { $nodeId = $pnode.id }
Check 'proxy node add vmess link' ($r.StatusCode -in 200,201 -and $nodeId) "status=$($r.StatusCode) id=$nodeId"
if ($nodeId) {
  $r = Req POST "/api/proxy/nodes/$nodeId/activate"
  Check 'proxy activate' ($r.StatusCode -eq 200)
  $r = Req POST '/api/proxy/generate'
  $gen = J $r
  $sbObj = $gen.configs.sing_box.config
  $xrObj = $gen.configs.xray.config
  $sbOk = (($sbObj.outbounds | Where-Object { $_.tag -eq 'proxy' }).type -eq 'vmess')
  $xrOk = (($xrObj.outbounds | Where-Object { $_.tag -eq 'proxy' }).protocol -eq 'vmess')
  Check 'proxy generate vmess both cores' ($r.StatusCode -eq 200 -and $sbOk -and $xrOk -and $gen.selected_core -eq $expectedCore) "selected='$($gen.selected_core)' expected='$expectedCore' sb=$sbOk xr=$xrOk"
  if ($expectedCore -eq '') {
    $r = Req POST '/api/proxy/start'
    Check 'proxy start no core 409' ($r.StatusCode -eq 409 -and (J $r).error.code -eq 'core_not_installed') "status=$($r.StatusCode) code=$((J $r).error.code)"
  } else {
    # 核心已安装时绝不能调用 start 启动真实代理；仅验证 overview 实时识别到核心。
    $co = J (Req GET '/api/proxy/overview')
    Check 'proxy cores detected (start not invoked)' ($co.cores.sing_box.installed -or $co.cores.xray.installed) "sing_box=$($co.cores.sing_box.installed) xray=$($co.cores.xray.installed)"
  }
  $r = Req POST '/api/proxy/rules' @{ type = 'domain_suffix'; value = 'example.com'; action = 'direct' }
  $rule = J $r
  $ruleId = if ($rule.id) { $rule.id } elseif ($rule.rule) { $rule.rule.id } else { $null }
  Check 'proxy rule add' ($r.StatusCode -in 200,201 -and $ruleId)
  if ($ruleId) { $r = Req DELETE "/api/proxy/rules/$ruleId"; Check 'proxy rule delete' ($r.StatusCode -eq 200) }
  $r = Req DELETE "/api/proxy/nodes/$nodeId"
  Check 'proxy node delete' ($r.StatusCode -eq 200)
}
$r = Req POST '/api/proxy/nodes' @{ protocol = 'hysteria2'; name = 'ACC-HY'; server = '127.0.0.1'; port = 443; password = 'pw' }
$hn = J $r
$hid = if ($hn.node) { $hn.node.id } elseif ($hn.id) { $hn.id } else { $null }
Check 'proxy node add hysteria2' ($r.StatusCode -in 200,201 -and $hid)
if ($hid) {
  $r = Req POST "/api/proxy/nodes/$hid/activate"
  $r = Req POST '/api/proxy/generate'
  $gen = J $r
  $xerr = $gen.configs.xray.xray_error
  Check 'proxy generate xray unsupported' ($r.StatusCode -eq 200 -and $null -eq $gen.configs.xray.config -and $xerr -eq 'xray_unsupported_protocol') "xray_error=$xerr"
  $sb = $gen.configs.sing_box.config
  $hy = ($sb.outbounds | Where-Object { $_.tag -eq 'proxy' })
  Check 'proxy sing-box hysteria2 config' ($hy.type -eq 'hysteria2' -and $hy.password -eq 'pw') "type=$($hy.type)"
  $r = Req DELETE "/api/proxy/nodes/$hid"
  Check 'proxy hysteria2 delete' ($r.StatusCode -eq 200)
}
$r = Req GET '/api/proxy/overview'
$po = J $r
$poArraysOk = ($po.subscriptions -is [array]) -and ($po.nodes -is [array]) -and ($po.rules -is [array])
Check 'proxy overview clean' (@($po.subscriptions).Count -eq 0 -and @($po.nodes).Count -eq 0 -and @($po.rules).Count -eq 0 -and $po.active_node_id -eq '' -and $po.status.running -eq $false -and $poArraysOk) "subs=$(@($po.subscriptions).Count) nodes=$(@($po.nodes).Count) rules=$(@($po.rules).Count) arrays=$poArraysOk running=$($po.status.running)"

# --- music playlists + radios + outputs ---
$r = Req POST '/api/music/playlists' @{ name = 'ACC PL'; track_ids = @('aaaaaaaaaaaaaaaa', 'aaaaaaaaaaaaaaaa') }
$pl = J $r
$plObj = if ($pl.playlist) { $pl.playlist } else { $pl }
$plId = $plObj.id
Check 'playlist create + dedup' ($r.StatusCode -in 200,201 -and $plId -and $plObj.track_ids.Count -eq 1) "track_ids=$($plObj.track_ids -join ',')"
if ($plId) {
  $r = Req PUT "/api/music/playlists/$plId" @{ track_ids = @() }
  $pl2 = J $r
  $plObj2 = if ($pl2.playlist) { $pl2.playlist } else { $pl2 }
  Check 'playlist update clear tracks' ($r.StatusCode -eq 200 -and $plObj2.track_ids.Count -eq 0)
  $r = Req DELETE "/api/music/playlists/$plId"
  Check 'playlist delete' ($r.StatusCode -eq 200)
}
$r = Req POST '/api/music/radios' @{ name = 'ACC Radio'; url = 'http://127.0.0.1:18099/live'; description = 'acceptance upstream' }
$radio = J $r
$radioObj = if ($radio.radio) { $radio.radio } else { $radio }
$rid = $radioObj.id
Check 'radio create' ($r.StatusCode -in 200,201 -and $rid)
if ($rid) {
  $r = Req GET "/api/music/radios/$rid/stream" -Timeout 20
  $bytes = $r.RawContentLength
  Check 'radio stream reverse proxy' ($r.StatusCode -eq 200 -and $r.Headers['Content-Type'] -like 'audio/mpeg*' -and $bytes -ge 4096 -and "$($r.Content)".Length -gt 0) "status=$($r.StatusCode) ct=$($r.Headers['Content-Type']) bytes=$bytes icy=$($r.Headers['icy-name'])"
  $r = Req DELETE "/api/music/radios/$rid"
  Check 'radio delete' ($r.StatusCode -eq 200)
}
$r = Req GET '/api/music/radios'
Check 'radios empty after cleanup' ($r.StatusCode -eq 200 -and @((J $r).radios).Count -eq 0)
$r = Req PUT '/api/music/outputs' @{ mode = 'browser' }
Check 'outputs put browser' ($r.StatusCode -eq 200)
$r = Req POST '/api/music/local-play' @{ track_id = 'x'; mode = 'usb' }
Check 'local-play 409 local_player_unavailable' ($r.StatusCode -eq 409 -and (J $r).error.code -eq 'local_player_unavailable') "status=$($r.StatusCode)"

# --- static / 404 ---
$r = Req GET '/api/does-not-exist'
Check 'unknown api json 404' ($r.StatusCode -eq 404 -and (J $r).error.code -eq 'not_found')
$r = Req GET '/assets/nope.js' -NoAuth
Check 'missing asset 404' ($r.StatusCode -eq 404)
$r = Req GET '/some/spa/route' -NoAuth
Check 'spa fallback 200' ($r.StatusCode -eq 200 -and $r.Content -like '*<div id="app">*')
$r = Req GET '/manifest.webmanifest' -NoAuth
Check 'manifest 200' ($r.StatusCode -eq 200)
$r = Req GET '/sw.js' -NoAuth
Check 'sw 200' ($r.StatusCode -eq 200)

Write-Host ("ACCEPT_LIVE_DONE fail={0}" -f $script:fail)
if ($script:fail -gt 0) { exit 1 }
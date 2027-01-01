#Requires -Version 7.0
<#
.SYNOPSIS
  Live acceptance for the deployed firerouter-iot gateway on the CC-A80 board.

.DESCRIPTION
  Current architecture (since 2026-12-25/26): the standalone IoT console is no
  longer mounted on port 80. The management panel (port 80, owned by another
  team) serves the IoT pages inside its own SPA (/iot/ -> /iot/devices) and
  authenticates users with panel SSO (single login). This script therefore
  covers two layers:
    - IoT backend on the board loopback 127.0.0.1:8090: IoT API, local/SSO
      auth, CSRF, password-change disabled under SSO, static asset self-check,
      MQTT 1883, BLE, loopback-only bind, SSO key/group/unit, root-path 404.
    - :80 integration verified through a PANEL session: unauthenticated gate
      (/iot/ 302 -> /login?redirect=%2Fiot%2Fdevices, /iot/api/* 401
      sso_required); after POST /api/auth/login (panel account, cookie
      firerouter_session=<token>): /iot/api/healthz 200, /iot/api/auth/me 200
      sso:true, /iot/devices serves the panel SPA (not the standalone IoT
      login page), /iot/#/login handled by the panel SPA, SSE
      /iot/api/events/stream emits "event: hello".
  The main :80 acceptance is owned by the panel team's scripts
  (panel/scripts/accept-port80-live.mjs and ui-smoke.mjs); this script keeps
  the IoT-side round-trip checks (settings, MQTT device/rule/webhook, BLE,
  restart persistence) and runs them through the panel session.

  Sections:
    A. public entry :80 /iot/ -> panel SPA + SSO gate + panel login + SSE +
       legacy static paths (must not be IoT manifest JSON / standalone console)
    A2. /iot redirects, write path through panel session (201/200/404),
        loopback root + root assets + root /api all 404 JSON, loopback-only 8090
    B. settings validation + system status
    C. MQTT (0.0.0.0:1883 for devices): anonymous/wrong password rejected,
       device ACL, telemetry -> device -> rule -> device_command + webhook
    D. BLE: controller status, scan, GATT read, import
    E. restart firerouter-iot.service -> devices / rules / settings / MQTT persist
    F. board health / listeners: 127.0.0.1:8090 (firerouter-iot), *:1883, panel 80,
       config http_bind=127.0.0.1, loopback /iot/ console + /iot/api, root 404,
       LAN :8090 refused, RSS / disk / BLE
    G. panel console :80 unaffected, panel SPA serves /iot/devices, external
       8090 closed
    H. loopback SSO: /etc/firerouter/sso.key perms/format, firerouter-sso group,
       unit SupplementaryGroups, HMAC probes (valid/forged/wrong-user/no-hdr),
       CSRF required, password change 403 sso_managed, IoT static asset checks
  Panel credentials: -PanelUser / -PanelPass, or env PANEL_USER / PANEL_PASS,
  or auto-read from the sibling panel repo's scripts/ui-smoke.mjs; the password
  panel is never logged. IoT local login params (-User/-Pass) are kept for
  compatibility only; the :80 entry and the loopback probes no longer use IoT
  password login (loopback probes authenticate with SSO HMAC headers).

  Writes a timestamped log + JSON evidence under docs\evidence\.
  NEVER reboots the board and NEVER touches relayd / panel / netplan / networkd.
  -ReadOnly runs only the non-mutating sections (A, loopback probes, B GETs,
  F, G, H) and skips device/rule/MQTT/BLE-scan/restart/cleanup writes.
#>
param(
    [string]$Base = "http://192.168.1.253/iot",
    [string]$MqttHost = "192.168.1.253",
    [int]$MqttPort = 1883,
    [string]$User = "admin",
    [string]$Pass = $env:FIREROUTER_IOT_PASSWORD,
    [string]$BoardHost = "192.168.1.253",
    [string]$SiteName = "firerouterIoT",
    [string]$DeviceAddr = "acc-esp32-1",
    [string]$MqttUser = "dev-acc-esp32-1",
    [string]$MqttUserPass = "acc-dev-pass-1",
    [string]$PanelUser = $(if ($env:PANEL_USER) { $env:PANEL_USER } else { "admin" }),
    [string]$PanelPass = $env:PANEL_PASS,
    [string]$PanelSmokeFile = $env:PANEL_UI_SMOKE,
    [switch]$SkipRestart,
    [switch]$ReadOnly
)
$ErrorActionPreference = "Stop"
$repo = Split-Path -Parent $PSScriptRoot
$dist = Join-Path $repo "dist"
$origin = "http://$BoardHost"
if (-not $PanelSmokeFile) { $PanelSmokeFile = Join-Path (Split-Path -Parent $repo) "panel\scripts\ui-smoke.mjs" }
# Resolve panel credentials without ever logging the password. Default policy:
# explicit -PanelPass / PANEL_PASS wins; otherwise reuse the panel repo's own
# ui-smoke.mjs credentials (the panel owns these accounts).
if (-not $PanelPass -and (Test-Path -LiteralPath $PanelSmokeFile)) {
    $panelSrc = Get-Content -LiteralPath $PanelSmokeFile -Raw
    if ($panelSrc -match "username:\s*'([^']+)',\s*password:\s*'([^']+)'") {
        if (-not $env:PANEL_USER) { $PanelUser = $Matches[1] }
        $PanelPass = $Matches[2]
    }
}
$panelPassSource = if ($PanelPass) { "resolved" } else { "MISSING" }
$evDir = Join-Path $repo "docs\evidence"
New-Item -ItemType Directory -Force -Path $evDir | Out-Null
$stamp = Get-Date -Format "yyyyMMdd-HHmmss"
$logFile = Join-Path $evDir "accept-live-$stamp.log"
$script:nFail = 0
$script:nPass = 0
$script:ev = [ordered]@{ started = (Get-Date).ToString("o"); base = $Base; checks = @(); evidence = [ordered]@{} }

function Log([string]$msg) {
    Write-Host $msg
    Add-Content -Path $logFile -Value $msg -Encoding utf8
}
function Check([string]$name, [bool]$cond, [string]$detail = "") {
    if ($cond) {
        $script:nPass++
        Log ("PASS  {0,-44} {1}" -f $name, $detail)
    } else {
        $script:nFail++
        Log ("FAIL  {0,-44} {1}" -f $name, $detail)
    }
    $script:ev.checks += [ordered]@{ name = $name; ok = $cond; detail = $detail }
}
function Req([string]$method, [string]$path, $body = $null, [switch]$NoAuth, [int]$Timeout = 40) {
    for ($attempt = 0; $attempt -lt 2; $attempt++) {
        # Authenticated requests ride on the PANEL session cookie (panel 80 injects
        # the SSO headers for /iot/api/*); there is no IoT bearer login on :80.
        # No WebSession here: -NoAuth must be truly cookie-less (Invoke-WebRequest
        # would otherwise replay cookies stored in a shared session).
        $p = @{ Uri = ($Base + $path); Method = $method; SkipHttpErrorCheck = $true; TimeoutSec = $Timeout }
        if (-not $NoAuth) { $p.Headers = @{ Cookie = "firerouter_session=$script:tok"; "X-CSRF" = "1" } }
        if ($null -ne $body) {
            $p.ContentType = "application/json; charset=utf-8"
            $p.Body = ($body | ConvertTo-Json -Depth 12 -Compress)
        }
        $resp = Invoke-WebRequest @p
        if ($NoAuth) { return $resp }
        # The panel team may restart/deploy the panel while this script runs,
        # which invalidates our panel session: refresh via POST /api/auth/login once.
        if ($resp.StatusCode -in 401, 302 -and $attempt -eq 0) {
            $pl = UpdatePanelToken
            if ($pl.resp.StatusCode -eq 200) { continue }
        }
        return $resp
    }
}
function GetPanelSession {
    # Panel login API (POST /api/auth/login) -> JSON {token,...}; the token is
    # used as cookie firerouter_session=<token> for the panel SPA and /iot/api/*.
    $body = (@{ username = $PanelUser; password = $PanelPass } | ConvertTo-Json -Compress)
    $resp = Invoke-WebRequest -Uri "$origin/api/auth/login" -Method POST -ContentType "application/json; charset=utf-8" -Body $body -SkipHttpErrorCheck -TimeoutSec 20
    $j = $null; try { $j = $resp.Content | ConvertFrom-Json -Depth 20 } catch { }
    return [pscustomobject]@{ resp = $resp; json = $j }
}
function UpdatePanelToken {
    # Re-login through the panel API and store the new session token (never logged).
    $pl = GetPanelSession
    if ($pl.resp.StatusCode -eq 200 -and $pl.json -and "$($pl.json.token)".Length -eq 64) { $script:tok = "$($pl.json.token)" }
    return $pl
}
function EnsurePanelSession {
    # Cheap liveness check of the panel session; re-login only when stale
    # (e.g. the panel was restarted/deployed during this run).
    if ($script:tok) {
        try {
            $r = Invoke-WebRequest -Uri "$Base/api/auth/me" -Headers @{ Cookie = "firerouter_session=$script:tok" } -SkipHttpErrorCheck -TimeoutSec 10
            if ($r.StatusCode -eq 200) { return $true }
        } catch { }
    }
    $pl = UpdatePanelToken
    return ($pl.resp.StatusCode -eq 200 -and $script:tok.Length -eq 64)
}
function PanelCurl([string]$path, [switch]$Follow) {
    # Panel pages go through curl.exe so 3xx handling is explicit; always sends
    # the panel session cookie. Returns meta "code|url_effective|content_type"
    # and the response body (never logs cookies). Retries once after a panel
    # re-login if we were bounced to the panel login page.
    for ($attempt = 0; $attempt -lt 2; $attempt++) {
        $tmp = Join-Path $env:TEMP "acc-page-$stamp.txt"
        Remove-Item -LiteralPath $tmp -ErrorAction SilentlyContinue
        $a = @("-s", "-m", "10", "-o", $tmp, "-w", "%{http_code}|%{url_effective}|%{content_type}")
        if ($Follow) { $a += "-L" }
        $a += @("-H", "Cookie: firerouter_session=$script:tok", "$origin$path")
        $meta = "$(& curl.exe @a 2>$null)"
        $bodyTxt = if (Test-Path -LiteralPath $tmp) { [IO.File]::ReadAllText($tmp) } else { "" }
        Remove-Item -LiteralPath $tmp -ErrorAction SilentlyContinue
        if ($meta -match '/login\?' -and $attempt -eq 0) {
            $pl = UpdatePanelToken
            if ($pl.resp.StatusCode -eq 200) { continue }
        }
        return [pscustomobject]@{ meta = $meta; body = $bodyTxt }
    }
}
function PanelTitle([string]$html) { if ($html -match '<title>([^<]*)</title>') { return $Matches[1] } else { return "" } }
function J($resp) { try { return ($resp.Content | ConvertFrom-Json -Depth 30) } catch { return $null } }
function ErrCode($resp) { try { return ($resp.Content | ConvertFrom-Json -Depth 10).error.code } catch { return "" } }
function Items($resp) {
    $j = J $resp
    if ($null -eq $j) { return @() }
    if ($j.PSObject.Properties.Name -contains "items") { return @($j.items) }
    return @($j)
}
function Board([string]$scriptBody) {
    # This script file is CRLF: PowerShell here-strings keep the CR, which breaks
    # multi-line bash (e.g. "do\r" is not the reserved word "do"). Normalise to LF.
    $scriptBody = $scriptBody.Replace("`r`n", "`n")
    $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($scriptBody))
    $out = wsl -d Ubuntu-22.04 -- bash -lc "ssh -i ~/.ssh/id_ed25519 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 root@$BoardHost 'echo $b64 | base64 -d | bash' 2>/dev/null"
    return ($out -join "`n")
}

Log "=== firerouter-iot live acceptance $stamp  base=$Base mqtt=${MqttHost}:$MqttPort readonly=$([bool]$ReadOnly) ==="
Log "panel session user=$PanelUser password=$panelPassSource (never logged)"
$script:tok = ""

# ---------------------------------------------------------------- A. public entry (panel :80 /iot/ -> panel SPA + SSO)
# Current architecture (2026-12-25/26): the management panel owns port 80 and
# serves the IoT pages inside its own SPA (/iot/ -> /iot/devices); there is no
# standalone IoT console or IoT password login on :80 anymore. The main :80
# acceptance is owned by the panel team's scripts (accept-port80-live.mjs /
# ui-smoke.mjs); here we verify the gate and that a panel session reaches the
# IoT backend through SSO.
Log "--- A. public entry $origin/iot/ (panel SPA + SSO): unauthenticated gate ---"
$r = Req GET "/api/healthz" -NoAuth
Check "anon /iot/api/healthz 401 sso_required" ($r.StatusCode -eq 401 -and (ErrCode $r) -eq "sso_required") "status=$($r.StatusCode) code=$(ErrCode $r)"
$r = Req GET "/api/devices" -NoAuth
Check "anon /iot/api/devices 401 sso_required" ($r.StatusCode -eq 401 -and (ErrCode $r) -eq "sso_required") "status=$($r.StatusCode) code=$(ErrCode $r)"
$redirIot = (& curl.exe -s -m 8 -o NUL -w '%{http_code} %{redirect_url}' "$origin/iot/" 2>$null)
Check "anon /iot/ 302 -> panel login?redirect=%2Fiot%2Fdevices" ($redirIot -match '^302 ' -and $redirIot -match '/login\?redirect=%2Fiot%2Fdevices$') "curl: $redirIot"
$redirDev = (& curl.exe -s -m 8 -o NUL -w '%{http_code} %{redirect_url}' "$origin/iot/devices" 2>$null)
Check "anon /iot/devices 302 -> panel login" ($redirDev -match '^302 ' -and $redirDev -match '/login\?redirect=%2Fiot%2Fdevices$') "curl: $redirDev"
if (-not $PanelPass) {
    Log "ERROR: panel password missing; pass -PanelPass, set PANEL_PASS, or provide -PanelSmokeFile / sibling panel ui-smoke.mjs"
    Check "panel credentials available" $false "missing PanelPass"
    $script:ev.finished = (Get-Date).ToString("o"); $script:ev.passed = $script:nPass; $script:ev.failed = $script:nFail
    ($script:ev | ConvertTo-Json -Depth 30) | Set-Content -Path (Join-Path $evDir "accept-live-$stamp.json") -Encoding utf8
    exit 2
}
$pl = GetPanelSession
$login = $pl.json
$script:tok = "$($login.token)"
Check "panel login POST /api/auth/login 200" ($pl.resp.StatusCode -eq 200 -and $script:tok.Length -eq 64 -and $login.user.username -eq $PanelUser) "user=$($login.user.username) token_len=$($script:tok.Length)"
$r = Req GET "/api/healthz"
$hz = J $r
Check "panel session -> /iot/api/healthz 200 ok" ($r.StatusCode -eq 200 -and $hz.status -eq "ok") "version=$($hz.version) uptime=$($hz.uptime_sec)s"
$script:ev.evidence.healthz = $hz
$r = Req GET "/api/auth/me"
$me = J $r
Check "panel session -> /iot/api/auth/me 200 sso:true" ($r.StatusCode -eq 200 -and $me.sso -eq $true -and $me.username -eq $PanelUser) "status=$($r.StatusCode) sso=$($me.sso) user=$($me.username)"
$r = Req GET "/api/does-not-exist"
Check "unknown /iot/api 404 json (panel session)" ($r.StatusCode -eq 404 -and (ErrCode $r) -eq "not_found") "status=$($r.StatusCode) code=$(ErrCode $r)"
# /iot/devices must be the panel SPA (title firerouter..., panel assets), NOT
# the standalone IoT console (no ./js/app.js, no firerouterIoT brand).
$devPage = PanelCurl "/iot/devices"
$dm = $devPage.meta -split '\|'
$dTitle = PanelTitle $devPage.body
$isPanelSpa = ($dm[0] -eq "200" -and $dm[2] -match 'text/html' -and $dTitle -match 'firerouter' -and $devPage.body -notmatch 'js/app\.js' -and $devPage.body -notmatch 'firerouterIoT' -and $devPage.body -notmatch '\./styles\.css')
Check "authenticated /iot/devices = panel SPA (not standalone IoT console)" $isPanelSpa "status=$($dm[0]) title=$dTitle bytes=$($devPage.body.Length)"
# /iot/#/login: the fragment is client-side; the panel answers /iot/ -> 302
# /iot/devices and its SPA handles the route (follow redirects).
$loginVia = PanelCurl "/iot/#/login" -Follow
$lm = $loginVia.meta -split '\|'
$lTitle = PanelTitle $loginVia.body
Check "authenticated /iot/#/login handled by panel SPA -> /iot/devices" ($lm[0] -eq "200" -and $lm[1] -match '/iot/devices$' -and $lTitle -match 'firerouter' -and $loginVia.body -notmatch 'js/app\.js') "status=$($lm[0]) url=$($lm[1]) title=$lTitle"
$sseOut = (& curl.exe -s -N -m 3 -H "Cookie: firerouter_session=$($script:tok)" "$Base/api/events/stream" 2>$null) -join "`n"
Check "SSE /iot/api/events/stream hello event (panel session via :80)" ($sseOut -match "event: hello") "bytes=$($sseOut.Length)"
# Legacy IoT static paths under :80 (/iot/manifest.webmanifest, /iot/styles.css,
# /iot/js/app.js): the panel team is adding 404 JSON routes for them. Until that
# panel route is deployed, the panel SPA fallback HTML (200 text/html) is
# tolerated; what must NOT be served is the IoT manifest JSON or the standalone
# IoT console HTML.
$legacyPaths = @("/manifest.webmanifest", "/styles.css", "/js/app.js")
$legacyPending = @(); $legacyBad = @()
foreach ($lp in $legacyPaths) {
    $pg = PanelCurl "/iot$lp"
    $mm = $pg.meta -split '\|'
    $code = $mm[0]; $ct = $mm[2]
    if ($code -eq "404" -and $ct -match 'application/json') { continue }
    $panelFallback = ($code -eq "200" -and $ct -match 'text/html' -and (PanelTitle $pg.body) -match 'firerouter' -and $pg.body -notmatch 'js/app\.js' -and $pg.body -notmatch 'firerouterIoT')
    if ($panelFallback) { $legacyPending += $lp } else { $legacyBad += "$lp=$code|$ct" }
}
Check "legacy IoT static paths 404 JSON (or panel SPA fallback while panel 404 route pending)" ($legacyBad.Count -eq 0) "pending_panel_404=$(($legacyPending -join ',')) bad=$(($legacyBad -join ','))"

# ---------------------------------------------------------------- A2. redirects + write path + loopback root + exposure
Log "--- A2. /iot redirects, write path via panel session, loopback root 404, loopback-only 8090 ---"
$null = EnsurePanelSession
$r302 = (& curl.exe -s -m 8 -o NUL -w '%{http_code} %{redirect_url}' -H "Cookie: firerouter_session=$($script:tok)" "$origin/iot" 2>$null)
Check "authenticated /iot -> 302 /iot/devices" ($r302 -match '^302 ' -and $r302 -match "/iot/devices$") "curl: $r302"
$r302q = (& curl.exe -s -m 8 -o NUL -w '%{http_code} %{redirect_url}' -H "Cookie: firerouter_session=$($script:tok)" "$origin/iot?x=1" 2>$null)
Check "authenticated /iot?x=1 -> 302 /iot/devices" ($r302q -match '^302 ' -and $r302q -match "/iot/devices$") "curl: $r302q"
if (-not $ReadOnly) {
    # write path (panel session cookie + X-CSRF) through :80, then clean it up
    $r = Req POST "/api/devices" @{ name = "ACC 前缀挂载校验"; room = "验收"; protocol = "mqtt"; address = "iotacc-1" }
    $iotDev = J $r
    Check "/iot/api create device 201 (panel session + CSRF)" ($r.StatusCode -eq 201 -and $iotDev.id -eq "mqtt-iotacc-1") "id=$($iotDev.id)"
    $r = Req GET "/api/devices/mqtt-iotacc-1"
    Check "/iot/api get device 200" ($r.StatusCode -eq 200 -and (J $r).name -eq "ACC 前缀挂载校验") "name=$((J $r).name)"
    $r = Req DELETE "/api/devices/mqtt-iotacc-1"
    Check "/iot/api delete device 200 (cleanup)" ($r.StatusCode -eq 200) "status=$($r.StatusCode)"
    $r = Req GET "/api/devices/mqtt-iotacc-1"
    Check "/iot/api deleted device 404" ($r.StatusCode -eq 404)
} else {
    Log "READONLY: skipped device create/get/delete write-path checks"
}
# The standalone console at the gateway port root is GONE: everything outside
# /iot/ must answer 404 JSON on the gateway's own loopback listener. Probed
# from the board itself with valid loopback SSO headers (HMAC-SHA256 of the
# shared key) - even valid auth must not unlock "/", root assets or root-level
# /api/..., while /iot/ and /iot/api keep working.
$rootProbeScript = @'
K=/etc/firerouter/sso.key
KEY="$(tr -d '\r\n' < "$K" 2>/dev/null || true)"
SIG="$(python3 -c 'import hmac,hashlib,sys; print(hmac.new(sys.argv[1].encode(), sys.argv[2].encode(), hashlib.sha256).hexdigest())' "$KEY" admin)"
AUTH_H=(-H 'X-FireRouter-User: admin' -H "X-FireRouter-Auth: $SIG")
for p in / /index.html /styles.css /js/app.js /favicon.svg /manifest.webmanifest /devices /api/healthz /api/auth/me /api/events/stream /iotx; do
  code=$(curl -s -m 5 -o /dev/null -w '%{http_code}' "${AUTH_H[@]}" "http://127.0.0.1:8090$p")
  ct=$(curl -s -m 5 -o /dev/null -w '%{content_type}' "${AUTH_H[@]}" "http://127.0.0.1:8090$p")
  echo "ROOT_PROBE $p|$code|${ct%%;*}"
done
curl -s -m 5 "${AUTH_H[@]}" http://127.0.0.1:8090/ -o /tmp/acc_root_body.txt -w 'ROOT_BODY_META %{http_code} %{content_type} %{size_download}\n'
echo "ROOT_BODY=$(head -c 220 /tmp/acc_root_body.txt | tr '\n' ' ')"
rm -f /tmp/acc_root_body.txt
echo "PREFIX_INDEX_HTML=$(curl -s -m 5 http://127.0.0.1:8090/iot/ | grep -c '<div id="app">' || true)"
echo "PREFIX_ME=$(curl -s -m 5 -o /dev/null -w '%{http_code}' "${AUTH_H[@]}" http://127.0.0.1:8090/iot/api/auth/me)"
'@
$rootProbeOut = Board $rootProbeScript
Log ($rootProbeOut -replace "`r", "")
$rp = @{}
foreach ($ln in ($rootProbeOut -split "`n")) {
    $ln = $ln.Trim()
    if ($ln -match '^ROOT_PROBE (\S+)\|(\d+)\|(\S*)$') { $rp[$Matches[1]] = "$($Matches[2])|$($Matches[3])" }
    elseif ($ln -match '^ROOT_BODY_META\s+(.*)$') { $rp['ROOT_BODY_META'] = $Matches[1].Trim() }
    elseif ($ln -match '^([A-Z0-9_]+)=(.*)$') { $rp[$Matches[1]] = $Matches[2].Trim() }
}
$rootPaths = @("/", "/index.html", "/styles.css", "/js/app.js", "/favicon.svg", "/manifest.webmanifest", "/devices", "/api/healthz", "/api/auth/me", "/api/events/stream", "/iotx")
$badRoot = @()
foreach ($p in $rootPaths) { if ("$($rp[$p])" -notmatch '^404\|application/json$') { $badRoot += "$p=$($rp[$p])" } }
Check "loopback root + root assets + root /api all 404 JSON" ($badRoot.Count -eq 0) "checked=$($rootPaths.Count) bad=$($badRoot -join ',')"
$rbBody = "$($rp['ROOT_BODY'])"; $rbMeta = "$($rp['ROOT_BODY_META'])"
Check "loopback root 404 is JSON (no HTML/login page)" ($rbMeta -match '^404 application/json' -and $rbBody -match 'not_found' -and $rbBody.ToLower() -notmatch '<html|<body|<script|<div') "meta=$rbMeta body=$rbBody"
Check "loopback /iot/ console + /iot/api/auth/me 200 (loopback SSO)" ("$($rp['PREFIX_INDEX_HTML'])" -match '^[1-9]' -and "$($rp['PREFIX_ME'])" -eq "200") "app_div_hits=$($rp['PREFIX_INDEX_HTML']) prefix_me=$($rp['PREFIX_ME'])"
$script:ev.evidence.root_console_removed = [ordered]@{ probes = $rp; root_paths = $rootPaths }
# exposure: the gateway port 8090 is loopback-only -> must NOT be reachable from the LAN
$tcp = [System.Net.Sockets.TcpClient]::new()
$tcpConnected = $false; $tcpErr = ""
try { $t = $tcp.ConnectAsync($BoardHost, 8090); if ($t.Wait(4000)) { $tcpConnected = $tcp.Connected } } catch { $tcpErr = $_.Exception.GetBaseException().Message } finally { $tcp.Dispose() }
$c8090 = (& curl.exe -s -m 4 -o NUL -w '%{http_code}' "http://${BoardHost}:8090/api/healthz" 2>$null); $c8090Exit = $LASTEXITCODE
Check "LAN http://${BoardHost}:8090 refused" ((-not $tcpConnected) -and ($c8090Exit -ne 0) -and ("$c8090" -match '^0+$')) "tcp_connected=$tcpConnected curl_exit=$c8090Exit code=$c8090 err=$tcpErr"
$script:ev.evidence.exposure = [ordered]@{ board_8090_tcp_connected = $tcpConnected; curl_http_code = "$c8090"; curl_exit = $c8090Exit; curl_error = $tcpErr }

# ---------------------------------------------------------------- B. settings
Log "--- B. settings ---"
$r = Req GET "/api/settings"
$st = J $r
Check "settings get 200" ($r.StatusCode -eq 200 -and $st.mqtt.port -eq $MqttPort -and $st.ble.enabled -eq $true) "mqtt=$($st.mqtt.bind):$($st.mqtt.port) ble.enabled=$($st.ble.enabled) site=$($st.site_name)"
if (-not $ReadOnly) {
    $r = Req PUT "/api/settings" @{ mqtt = @{ port = 80 }; notify = @{ ntfy_token = "__keep__" } }
    Check "settings invalid port 400" ($r.StatusCode -eq 400 -and (ErrCode $r) -eq "invalid_settings") "msg=$((J $r).error.message)"
    $r = Req PUT "/api/settings" @{ retention = @{ telemetry_days = 0 } }
    Check "settings invalid retention 400" ($r.StatusCode -eq 400 -and (ErrCode $r) -eq "invalid_settings")
} else {
    Log "READONLY: skipped settings validation PUTs (400 path)"
}
$r = Req GET "/api/system/status"
$sys0 = J $r
Check "system status 200" ($r.StatusCode -eq 200 -and $sys0.version -eq "0.1.0" -and [double]$sys0.rss_mb -gt 0) "version=$($sys0.version) rss_mb=$($sys0.rss_mb) go=$($sys0.go_version) arch=$($sys0.arch)"
$script:ev.evidence.system_status = $sys0

# ---------------------------------------------------------------- C. MQTT + device + rule
if (-not $ReadOnly) {
Log "--- C. MQTT broker / device / rule / notify ---"
# cleanup leftovers from an earlier acceptance run (best effort)
foreach ($old in (Items (Req GET "/api/devices"))) {
    if ($old.protocol -eq "mqtt" -and $old.address -eq $DeviceAddr) { $null = Req DELETE "/api/devices/$($old.id)" }
}
foreach ($old in (Items (Req GET "/api/rules"))) {
    if ($old.name -like "ACC 高温开继电器*") { $null = Req DELETE "/api/rules/$($old.id)" }
}
$r = Req GET "/api/mqtt/users"
foreach ($mu in @((J $r).items)) { if ($mu -and $mu.username -eq $MqttUser) { $null = Req DELETE "/api/mqtt/users/$MqttUser" } }

$r = Req POST "/api/devices" @{ name = "ACC 模拟温湿度"; room = "验收"; protocol = "mqtt"; address = $DeviceAddr; style = "cca80" }
$dev = J $r
$devId = $dev.id
Check "create device 201" ($r.StatusCode -eq 201 -and $devId -eq "mqtt-$DeviceAddr") "id=$devId"
$r = Req POST "/api/mqtt/users" @{ username = $MqttUser; password = $MqttUserPass; role = "device"; device_id = $devId }
Check "create mqtt device user 201" ($r.StatusCode -eq 201) "username=$MqttUser device_id=$devId"

# MQTT probe: anon rejected / bad password / ACL / own pub+sub
$probeOut = & (Join-Path $dist "accept-mqtt.exe") -broker "${MqttHost}:$MqttPort" -user $MqttUser -pass $MqttUserPass -id $DeviceAddr -mode check 2>&1
$probeExit = $LASTEXITCODE
$probeJson = ($probeOut -join "`n") | ConvertFrom-Json
$script:ev.evidence.mqtt_probe = $probeJson
Log ("mqtt probe: " + (($probeOut -join " ") -replace "\s+", " "))
Check "MQTT anonymous rejected" ($probeJson.anonymous_rejected -eq $true) "error=$($probeJson.anonymous_error)"
Check "MQTT wrong password rejected" ($probeJson.wrong_password_rejected -eq $true) "error=$($probeJson.wrong_password_error)"
Check "MQTT device own subscribe/publish ok" ($probeJson.device_connect -eq $true -and $probeJson.own_publish_ok -eq $true) "topic=$($probeJson.own_publish_topic)"
Check "MQTT ACL denies foreign wildcard sub" ($probeJson.foreign_subscribe_denied -eq $true) "codes=$(($probeJson.foreign_subscribe_codes | ConvertTo-Json -Compress))"
Check "MQTT ACL denies foreign namespace pub" ($probeJson.foreign_publish_denied -eq $true) "topic=$($probeJson.foreign_publish_topic)"
Check "mqtt probe overall pass" ($probeExit -eq 0 -and $probeJson.pass -eq $true)

# webhook receiver on the board loopback (acceptance only)
$whStart = Board (Get-Content (Join-Path $repo ".scratch\acc_webhook_start.sh") -Raw)
Check "acceptance webhook receiver up" ($whStart -match "WEBHOOK_UP") ($whStart.Trim())
$r = Req PUT "/api/settings" @{ site_name = $SiteName; notify = @{ enabled = $true; webhook_url = "http://127.0.0.1:18099/hook"; timeout_sec = 5; ntfy_token = "__keep__" } }
Check "notify webhook configured 200" ($r.StatusCode -eq 200 -and (J $r).settings.notify.webhook_url -eq "http://127.0.0.1:18099/hook") "enabled=$((J $r).settings.notify.enabled)"

# watcher client (subscribes to the device command topic)
$watchOut = Join-Path $env:TEMP "acc-watch-$stamp.out"
$watchErr = Join-Path $env:TEMP "acc-watch-$stamp.err"
$watch = Start-Process -FilePath (Join-Path $dist "accept-mqtt.exe") -ArgumentList "-broker", "${MqttHost}:$MqttPort", "-user", $MqttUser, "-pass", $MqttUserPass, "-id", $DeviceAddr, "-mode", "watch", "-seconds", "24", "-clientid", "acc-watch" -RedirectStandardOutput $watchOut -RedirectStandardError $watchErr -PassThru -WindowStyle Hidden
Start-Sleep -Seconds 2

# rule: temperature > 30 -> device_command(set power=ON) + webhook notify
$ruleBody = @{
    name    = "ACC 高温开继电器"
    enabled = $true
    trigger = @{ type = "threshold"; device_id = $devId; key = "temperature"; op = ">"; value = 30 }
    actions = @(
        @{ type = "device_command"; device_id = $devId; command = "set"; params = @{ power = "ON" } },
        @{ type = "notify"; channel = "webhook"; title = "ACC 规则触发: {{rule.name}}"; message = "{{device.name}} 温度 {{value}} {{key}} 超过 30 ({{time}})" }
    )
}
$r = Req POST "/api/rules" $ruleBody
$rule = J $r
$ruleId = $rule.id
Check "create rule 201" ($r.StatusCode -eq 201 -and $ruleId) "id=$ruleId"

# simulator (first cycle BELOW threshold: 24.5 < 30). Run in background with a
# 2s interval so the device is transiently online (retained availability) for a
# couple of seconds, publishes telemetry once, then goes offline (LWT/offline).
$simOut = Join-Path $env:TEMP "acc-sim1-$stamp.out"
$simProc = Start-Process -FilePath (Join-Path $dist "iot-simdevice.exe") -ArgumentList "-broker", "${MqttHost}:$MqttPort", "-user", $MqttUser, "-pass", $MqttUserPass, "-id", $DeviceAddr, "-style", "cca80", "-temp", "24.5", "-hum", "52", "-interval", "2s", "-count", "1", "-meta", "-name", "ACC 模拟温湿度", "-room", "验收" -RedirectStandardOutput $simOut -RedirectStandardError "$simOut.err" -PassThru -WindowStyle Hidden
$devAfter = $null
$seenOnline = $false
for ($i = 0; $i -lt 30; $i++) {
    Start-Sleep -Milliseconds 250
    $devAfter = J (Req GET "/api/devices/$devId")
    if ($devAfter.online -eq $true) { $seenOnline = $true }
    if ($devAfter.state -and $null -ne $devAfter.state.temperature -and [double]$devAfter.state.temperature.value -eq 24.5) { break }
}
$null = $simProc.WaitForExit(6000)
$devOff = $null
for ($i = 0; $i -lt 16; $i++) {
    Start-Sleep -Milliseconds 400
    $devOff = J (Req GET "/api/devices/$devId")
    if ($devOff.online -eq $false) { break }
}
$script:ev.evidence.device_after_first = $devAfter
Log ("sim(24.5): " + (((Get-Content $simOut -ErrorAction SilentlyContinue) + (Get-Content "$simOut.err" -ErrorAction SilentlyContinue) | Select-Object -Last 4) -join " | "))
Check "telemetry ingested via MQTT -> device state" ($null -ne $devAfter.state.temperature -and [double]$devAfter.state.temperature.value -eq 24.5) "temperature=$($devAfter.state.temperature.value)$($devAfter.state.temperature.unit) source=$($devAfter.source)"
Check "retained meta applied (name/room)" ($devAfter.name -eq "ACC 模拟温湿度" -and $devAfter.room -eq "验收") "name=$($devAfter.name) room=$($devAfter.room)"
Check "device online via availability (retained)" ($seenOnline -eq $true) "seen_online=$seenOnline"
Check "device offline after disconnect (LWT/offline)" ($devOff.online -eq $false) "online=$($devOff.online) last_seen=$($devOff.last_seen)"
# telemetry rows are buffered in memory and flushed to SQLite every 1.5s
$telCount = 0
for ($i = 0; $i -lt 15; $i++) {
    $r = Req GET "/api/devices/$devId/telemetry?key=temperature&limit=10"
    $telCount = (J $r).count
    if ($telCount -ge 1) { break }
    Start-Sleep -Milliseconds 500
}
Check "telemetry history persisted" ($r.StatusCode -eq 200 -and $telCount -ge 1) "count=$telCount (flushed within ~1.5s batch window)"
$r = Req GET "/api/rules/$ruleId/logs?limit=5"
Check "rule not fired below threshold" (@(Items $r).Count -eq 0) "logs=$(@(Items $r).Count)"

# second telemetry above threshold -> rule fires -> command + webhook
$sim2 = & (Join-Path $dist "iot-simdevice.exe") -broker "${MqttHost}:$MqttPort" -user $MqttUser -pass $MqttUserPass -id $DeviceAddr -style cca80 -temp 33.5 -hum 60 -once 2>&1
Log ("sim(33.5): " + (($sim2 | Select-Object -Last 2) -join " | "))
$rl = $null
for ($i = 0; $i -lt 15; $i++) {
    Start-Sleep -Milliseconds 600
    $r = Req GET "/api/rules/$ruleId/logs?limit=5"
    $logs = Items $r
    if ($logs.Count -gt 0) { $rl = $logs[0]; break }
}
$script:ev.evidence.rule_log = $rl
Check "rule fired on threshold" ($null -ne $rl -and $rl.status -eq "success") "status=$($rl.status) trigger=$($rl.trigger) duration=$($rl.duration_ms)ms"
$cmdStep = @($rl.steps | Where-Object { $_.type -eq "device_command" })
$ntfStep = @($rl.steps | Where-Object { $_.type -eq "notify" })
Check "rule action device_command ok" ($cmdStep.Count -ge 1 -and $cmdStep[0].ok -eq $true) "target=$($cmdStep[0].target)"
Check "rule action webhook notify ok" ($ntfStep.Count -ge 1 -and $ntfStep[0].ok -eq $true) "detail=$($ntfStep[0].detail)"
$whBody = Board "cat /tmp/acc-webhook.json 2>/dev/null"
$script:ev.evidence.webhook_body = $whBody.Trim()
Check "webhook received on board" ($whBody -match "ACC 规则触发" -and $whBody -match "33.5" -and $whBody -match '"source":"firerouter-iot"') ("body=" + $whBody.Trim())
$devState2 = J (Req GET "/api/devices/$devId")
Check "device state updated to 33.5" ($null -ne $devState2.state.temperature -and [double]$devState2.state.temperature.value -eq 33.5) "temperature=$($devState2.state.temperature.value)"
$r = Req GET "/api/devices/$devId/events?limit=10"
$evs = Items $r
$cmdEv = @($evs | Where-Object { $_.type -eq "command" })
$script:ev.evidence.device_events = $evs
Check "command event recorded on device" ($cmdEv.Count -ge 1 -and $cmdEv[0].data.ok -eq $true) "name=$($cmdEv[0].name) ts=$($cmdEv[0].ts)"

# wait for watcher to finish and inspect received commands
Start-Sleep -Seconds 8
$watchText = (Get-Content $watchOut -ErrorAction SilentlyContinue) -join "`n"
$script:ev.evidence.watch_output = $watchText
Check "device received command on cca80/<addr>/set" ($watchText -match 'CMD topic=cca80/acc-esp32-1/set payload=\{"command":"set","params":\{"power":"ON"\}\}') "watch_exit=$($watch.HasExited)"

# ---------------------------------------------------------------- D. BLE
Log "--- D. BLE (real controller via BlueZ D-Bus) ---"
$r = Req GET "/api/ble/status"
$bs = J $r
$script:ev.evidence.ble_status = $bs
Check "ble status available" ($r.StatusCode -eq 200 -and $bs.available -eq $true -and $bs.state -eq "available" -and $bs.backend -eq "bluez-dbus") "state=$($bs.state) backend=$($bs.backend) hci=$($bs.controller.hci) addr=$($bs.controller.address) powered=$($bs.controller.powered)"
$script:ev.evidence.board_ble_pre = Board "hciconfig hci0 | head -3; bluetoothctl list"
$r = Req POST "/api/ble/scan" @{ duration_sec = 8 }
Check "ble scan start 200" ($r.StatusCode -eq 200 -and (J $r).scanning -eq $true) "duration=8s"
$scanRes = $null
for ($i = 0; $i -lt 24; $i++) {
    Start-Sleep -Milliseconds 700
    $scanRes = J (Req GET "/api/ble/scan")
    if ($scanRes.scanning -eq $false) { break }
}
$results = @($scanRes.results)
$script:ev.evidence.ble_scan = $scanRes
Check "ble scan found real devices" ($scanRes.scanning -eq $false -and $results.Count -ge 1) "count=$($results.Count) names=$(($results | ForEach-Object { "$($_.name)/$($_.address)/rssi=$($_.rssi)" }) -join '; ')"
$r = Req GET "/api/ble/devices"
Check "ble devices endpoint lists results" ($r.StatusCode -eq 200 -and @((J $r).results).Count -ge 1) "count=$(@((J $r).results).Count)"
$target = $results | Where-Object { $_.connectable -eq $true -and $_.name } | Select-Object -First 1
if ($null -eq $target) { $target = $results | Where-Object { $_.connectable -eq $true } | Select-Object -First 1 }
if ($null -ne $target) {
    $r = Req POST "/api/ble/devices/$($target.address)/read" @{} -Timeout 45
    # A third-party BLE sensor can occasionally be slow to resolve its GATT
    # table right after an 8s scan ("services not resolved within timeout"):
    # retry that transient error once (bounded, attempt count reported).
    $gattAttempt = 1
    while ($r.StatusCode -ne 200 -and (ErrCode $r) -eq "ble_gatt_error" -and $gattAttempt -lt 2) {
        Start-Sleep -Seconds 2
        $gattAttempt++
        $r = Req POST "/api/ble/devices/$($target.address)/read" @{} -Timeout 45
    }
    $gatt = J $r
    $script:ev.evidence.ble_gatt = $gatt
    $gattOk = ($r.StatusCode -eq 200 -and $gatt.connected -eq $true -and @($gatt.services).Count -ge 1)
    Check "ble GATT read" $gattOk "addr=$($target.address) name=$($target.name) services=$(@($gatt.services).Count) readings=$(($gatt.readings | ConvertTo-Json -Compress -Depth 4)) attempts=$gattAttempt"
    # BLE scan already auto-registers discovered devices (source=auto, id=ble-<mac>),
    # so import returns 201 for a new MAC or 409 device_exists for a tracked one.
    $r = Req POST "/api/ble/import" @{ address = $target.address; name = "ACC BLE $($target.name)"; room = "验收" }
    $imp = J $r
    $impId = $null
    $impMode = ""
    if ($r.StatusCode -in 200, 201) {
        $impId = if ($imp.device) { $imp.device.id } elseif ($imp.id) { $imp.id } else { $null }
        $impMode = "created"
    } elseif ($r.StatusCode -eq 409 -and (ErrCode $r) -eq "device_exists") {
        $impId = $imp.error.details.device_id
        $impMode = "already tracked (auto-registered by scan)"
    }
    Check "ble import handled (201 new / 409 tracked)" ($r.StatusCode -in 200, 201, 409 -and $impId) "status=$($r.StatusCode) mode=$impMode id=$impId"
    if ($impId) {
        $r = Req GET "/api/devices/$impId"
        $bleDev = J $r
        $script:ev.evidence.ble_imported_device = $bleDev
        Check "BLE device has ble protocol + mac" ($r.StatusCode -eq 200 -and $bleDev.protocol -eq "ble" -and $bleDev.address -eq $target.address) "id=$($bleDev.id) protocol=$($bleDev.protocol) source=$($bleDev.source)"
        if ($impMode -eq "created") {
            $r = Req DELETE "/api/devices/$impId"
            Check "cleanup imported BLE device" ($r.StatusCode -eq 200)
        }
    }
} else {
    Check "ble GATT read" $false "no connectable device discovered in this scan"
}

# ---------------------------------------------------------------- E. restart persistence
if (-not $SkipRestart) {
    Log "--- E. restart firerouter-iot.service (not the board) -> persistence ---"
    $before = Board "systemctl show firerouter-iot.service -p MainPID -p ActiveEnterTimestamp | tr '\n' ' '; uptime -s"
    Log "board before restart: $before"
    $restartOut = Board "systemctl restart firerouter-iot.service; for i in `$(seq 1 30); do systemctl is-active --quiet firerouter-iot.service && break; sleep 0.3; done; systemctl is-active firerouter-iot.service; systemctl show firerouter-iot.service -p MainPID"
    Log "restart output: $($restartOut -replace "`n", ' ')"
    $up = $false
    for ($i = 0; $i -lt 20; $i++) {
        Start-Sleep -Milliseconds 700
        try { $r = Req GET "/api/healthz" -NoAuth -Timeout 5; if ($r.StatusCode -eq 200) { $up = $true; break } } catch { }
    }
    Check "service back up after restart" $up "healthz_ok=$up"
    Check "restart did not reboot the board" ($before -match (Board "uptime -s")) "boot=$((Board 'uptime -s').Trim())"
    # panel session: re-login through the panel login API (the panel owns the
    # accounts; IoT local sessions are no longer used on :80).
    $pl2 = GetPanelSession
    $script:tok = "$($pl2.json.token)"
    $rMe = Req GET "/api/auth/me"
    Check "panel login + SSO works after restart" ($pl2.resp.StatusCode -eq 200 -and $script:tok.Length -eq 64 -and (J $rMe).sso -eq $true) "panel_status=$($pl2.resp.StatusCode) token_len=$($script:tok.Length) sso=$((J $rMe).sso)"
    $d2 = J (Req GET "/api/devices/$devId")
    $r2 = Req GET "/api/rules"
    $rules2 = Items $r2
    $s2 = J (Req GET "/api/settings")
    Check "device persisted after restart (state+online)" ($d2.id -eq $devId -and $null -ne $d2.state.temperature -and [double]$d2.state.temperature.value -eq 33.5) "temp=$($d2.state.temperature.value) online=$($d2.online)"
    Check "rule persisted after restart" (($rules2 | Where-Object { $_.id -eq $ruleId }).Count -eq 1) "rules=$($rules2.Count)"
    Check "settings persisted after restart" ($s2.site_name -eq $SiteName -and $s2.notify.webhook_url -eq "http://127.0.0.1:18099/hook") "site=$($s2.site_name)"
    $r = Req GET "/api/mqtt/users"
    Check "mqtt accounts persisted after restart" (@((J $r).items | Where-Object { $_.username -eq $MqttUser }).Count -eq 1) "users=$(@((J $r).items).Count)"
    $probe2 = & (Join-Path $dist "accept-mqtt.exe") -broker "${MqttHost}:$MqttPort" -user $MqttUser -pass $MqttUserPass -id $DeviceAddr -mode check 2>&1
    $probe2Json = ($probe2 -join "`n") | ConvertFrom-Json
    Check "MQTT auth/ACL works after restart" ($LASTEXITCODE -eq 0 -and $probe2Json.pass -eq $true)
    $sim3 = & (Join-Path $dist "iot-simdevice.exe") -broker "${MqttHost}:$MqttPort" -user $MqttUser -pass $MqttUserPass -id $DeviceAddr -style cca80 -temp 36.5 -hum 61 -once 2>&1
    $logs3 = @()
    for ($i = 0; $i -lt 12; $i++) {
        Start-Sleep -Milliseconds 600
        $logs3 = Items (Req GET "/api/rules/$ruleId/logs?limit=5")
        if ($logs3.Count -ge 2) { break }
    }
    $script:ev.evidence.rule_log_after_restart = $logs3 | Select-Object -First 1
    Check "rule still fires after restart (control+notify)" ($logs3.Count -ge 2 -and $logs3[0].status -eq "success") "logs=$($logs3.Count) latest=$($logs3[0].status)"
}

}
if ($ReadOnly) {
    Log "READONLY: skipped sections C (MQTT device/rule/webhook), D (BLE scan/GATT), E (firerouter-iot restart persistence)"
}

# ---------------------------------------------------------------- F. board health / listeners / footprint
Log "--- F. board health / listeners / footprint ---"
$board = Board @'
echo "SERVICES=$(for s in firerouter-panel relayd bluetooth firerouter-iot; do printf '%s=%s ' $s $(systemctl is-active $s.service); done)"
echo "PANEL_HTTP_8080=$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/)"
echo "PANEL_HTTP_80=$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1/)"
echo "PANEL_IOT80=$(curl -s -m 5 -w '|%{http_code}' http://127.0.0.1/iot/api/healthz | tr -d '\n' | head -c 200)"
echo "IOT_ROOT_LOOPBACK=$(curl -s -m 5 -o /dev/null -w '%{http_code} %{content_type}' http://127.0.0.1:8090/)"
echo "IOT_ROOT_ASSET=$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8090/styles.css)&$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8090/js/app.js)&$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8090/api/healthz)"
echo "IOT_PREFIX_INDEX=$(curl -s -m 5 http://127.0.0.1:8090/iot/ | grep -c '<div id="app">' || true)"
echo "IOT_PREFIX_LOOPBACK=$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8090/iot/api/healthz)"
echo "IOT_LOOPBACK_301=$(curl -s -m 5 -o /dev/null -w '%{http_code} %{redirect_url}' 'http://127.0.0.1:8090/iot?x=1')"
echo "IOT_WLAN8090=$(curl -s -m 3 -o /dev/null -w '%{http_code}' http://192.168.1.45:8090/api/healthz || true)"
echo "IOT_BR08090=$(curl -s -m 3 -o /dev/null -w '%{http_code}' http://192.168.1.253:8090/api/healthz || true)"
echo "HTTP_8090_ADDR=$(ss -ltn | awk '$4 ~ /:8090$/ {print $4}' | tr '\n' ' ' | sed 's/ *$//')"
echo "MQTT_1883_ADDR=$(ss -ltn | awk '$4 ~ /:1883$/ {print $4}' | tr '\n' ' ' | sed 's/ *$//')"
echo "HTTP_8090_SS=$(ss -ltnp | awk '$4 ~ /:8090$/ {print $4, $NF}' | tr '\n' ';')"
echo "MQTT_1883_SS=$(ss -ltnp | awk '$4 ~ /:1883$/ {print $4, $NF}' | tr '\n' ';')"
echo "CONFIG_HTTP_BIND=$(sed -nE 's/^[[:space:]]*"http_bind"[[:space:]]*:[[:space:]]*"([^"]*)".*/\1/p' /etc/firerouter/iot/config.json | head -n1)"
echo "CONFIG_MQTT_BIND=$(sed -nE 's/^[[:space:]]*"mqtt_bind"[[:space:]]*:[[:space:]]*"([^"]*)".*/\1/p' /etc/firerouter/iot/config.json | head -n1)"
echo "PID=$(systemctl show firerouter-iot.service -p MainPID --value)"
echo "RSS_KB=$(ps -o rss= -p $(systemctl show firerouter-iot.service -p MainPID --value) | tr -d ' ')"
echo "MEM_CURRENT=$(systemctl show firerouter-iot.service -p MemoryCurrent --value)"
echo "MEM_PEAK=$(systemctl show firerouter-iot.service -p MemoryPeak --value)"
echo "UPTIME=$(uptime -p)"
echo "BOOT=$(uptime -s)"
echo "DISK=$(df -h / | awk 'NR==2{print $3"/"$2" used, "$4" avail, "$5}')"
echo "DATA=$(du -sh /var/lib/firerouter/iot | awk '{print $1}')"
echo "BR0=$(ip -brief addr show br0 | awk '{print $2, $3}')"
echo "WLAN0=$(ip -brief addr show wlan0 | awk '{print $2, $3}')"
echo "PORTS=$(ss -ltn | awk 'NR>1{print $4}' | grep -E ':(22|80|8080|8090|1883)$' | sort | tr '\n' ' ')"
echo "SSH_OK=yes"
echo "BLE=$(hciconfig hci0 2>/dev/null | awk '/BD Address/{print $3}' | tr -d ' ') $(bluetoothctl list 2>/dev/null | head -1)"
'@
Log ($board -replace "`r", "")
$script:ev.evidence.board_final = $board
$kv = @{}
foreach ($line in ($board -split "`n")) { if ($line -match "^([A-Z0-9_]+)=(.*)$") { $kv[$Matches[1]] = $Matches[2].Trim() } }
Check "relayd active" ($kv["SERVICES"] -match "relayd=active") $kv["SERVICES"]
# The management panel is owned by another team: it may listen on 8080 (legacy)
# or on 80 after the unified-port migration; accept either, as long as it is
# active and answers its console page.
$panelConsole = ($kv["PANEL_HTTP_8080"] -eq "200" -or $kv["PANEL_HTTP_80"] -eq "200")
Check "panel active + console 200" ($kv["SERVICES"] -match "firerouter-panel=active" -and $panelConsole) "panel_http_8080=$($kv['PANEL_HTTP_8080']) panel_http_80=$($kv['PANEL_HTTP_80'])"
Check "management IP intact" ($kv["BR0"] -match "192\.168\.1\.253/24" -and $kv["WLAN0"] -match "192\.168\.1\.45/24") "br0=$($kv['BR0']) wlan0=$($kv['WLAN0'])"
$panelPortOk = ($kv["PORTS"] -match "(^| )(\*|0\.0\.0\.0|\[::\]):80( |$)" -or $kv["PORTS"] -match "(^| )(\*|0\.0\.0\.0|\[::\]):8080( |$)")
Check "ssh + panel :80|8080 + mqtt :1883 listening" ($kv["PORTS"] -match "0\.0\.0\.0:22" -and $kv["PORTS"] -match ":1883" -and $panelPortOk) "ports=$($kv['PORTS'])"
# --- listener contract: HTTP loopback-only, MQTT on all interfaces ---
Check "http :8090 bound to 127.0.0.1 only" ($kv["HTTP_8090_ADDR"] -eq "127.0.0.1:8090" -and $kv["HTTP_8090_SS"] -match "127\.0\.0\.1:8090 .*firerouter-iot") "addr=$($kv['HTTP_8090_ADDR']) ss=$($kv['HTTP_8090_SS'])"
Check "http :8090 not exposed on any other addr" ($kv["HTTP_8090_ADDR"] -notmatch '(\*|0\.0\.0\.0|\[::\]|192\.168\.|10\.|172\.)' -and $kv["IOT_WLAN8090"] -match '^0+$' -and $kv["IOT_BR08090"] -match '^0+$') "wlan0_192.168.1.45:8090 -> $($kv['IOT_WLAN8090']) br0_192.168.1.253:8090 -> $($kv['IOT_BR08090'])"
Check "mqtt :1883 on all interfaces (devices)" ($kv["MQTT_1883_ADDR"] -match '^(\*|0\.0\.0\.0):1883$' -and $kv["MQTT_1883_SS"] -match 'firerouter-iot') "addr=$($kv['MQTT_1883_ADDR']) ss=$($kv['MQTT_1883_SS'])"
Check "config.json http_bind=127.0.0.1" ($kv["CONFIG_HTTP_BIND"] -eq "127.0.0.1") "http_bind=$($kv['CONFIG_HTTP_BIND']) mqtt_bind=$($kv['CONFIG_MQTT_BIND'])"
Check "loopback root / is 404 JSON (no standalone console)" ($kv["IOT_ROOT_LOOPBACK"] -match '^404 application/json' -and $kv["IOT_ROOT_ASSET"] -eq "404&404&404") "root=$($kv['IOT_ROOT_LOOPBACK']) root_assets+api(styles.css,js/app.js,api/healthz)=$($kv['IOT_ROOT_ASSET'])"
Check "loopback /iot/ serves console index + /iot/api 200" ($kv["IOT_PREFIX_INDEX"] -match '^[1-9]' -and $kv["IOT_PREFIX_LOOPBACK"] -eq "200") "app_div_hits=$($kv['IOT_PREFIX_INDEX']) prefix=$($kv['IOT_PREFIX_LOOPBACK'])"
Check "loopback /iot?x=1 -> 301 /iot/?x=1" ($kv["IOT_LOOPBACK_301"] -match '^301 .*/iot/\?x=1$') "curl: $($kv['IOT_LOOPBACK_301'])"
Check "panel :80 gates /iot/api without panel session (401 sso_required)" ($kv["PANEL_IOT80"] -match 'sso_required' -and $kv["PANEL_IOT80"] -match '\|401$') "panel_iot80=$($kv['PANEL_IOT80'])"
$rssKB = [int]($kv["RSS_KB"] -replace "\s", "")
Check "gateway RSS <= 30MB (basic mode)" ($rssKB -gt 0 -and $rssKB -le 30720) "rss=$([math]::Round($rssKB/1024,1))MB peak=$([math]::Round(([int]($kv['MEM_PEAK'] -replace '\s',''))/1MB,1))MB"
Check "gateway RSS <= 50MB (hard target)" ($rssKB -le 51200) "rss_kb=$rssKB"
Check "data dir footprint small" ($kv["DATA"] -match "^\d+(\.\d+)?[KMG]$") "data=$($kv['DATA']) disk=$($kv['DISK'])"
Check "BLE controller still UP" ($kv["BLE"] -match "02:2C:18:7D:3D:92") "ble=$($kv['BLE'])"

# ---------------------------------------------------------------- G. panel console + integrated IoT SPA + closed 8090
# http://<board>/ is the management panel (untouched, must stay 200). The IoT
# pages live inside the panel SPA at /iot/devices (SSO via the panel session);
# /iot/#/login is handled by the panel SPA. http://<board>:8090 must stay closed
# to the LAN (loopback-only bind).
Log "--- G. panel console on :80 unaffected + panel SPA /iot/devices + external :8090 closed ---"
$r = Invoke-WebRequest -Uri "http://$BoardHost/" -SkipHttpErrorCheck -TimeoutSec 10
# The panel is owned by another team and renamed its shell (2026-12-26:
# "CC-A80 面板" -> "firerouter · Armbian 设备管理控制台"): accept either title as
# long as :80/ answers the panel SPA (never the standalone IoT console).
$panelTitle = PanelTitle $r.Content
$isPanel = ($r.StatusCode -eq 200 -and ($panelTitle -match 'CC-A80\s*(面板|管理面板)|firerouter') -and $r.Content -notmatch 'firerouterIoT' -and $r.Content -notmatch 'js/app\.js')
Check "panel console http://$BoardHost/ 200 (not standalone IoT)" $isPanel "status=$($r.StatusCode) bytes=$($r.RawContentLength) panel_title=$panelTitle"
$gDev = PanelCurl "/iot/devices"
$gm = $gDev.meta -split '\|'
$gTitle = PanelTitle $gDev.body
Check "unified entry /iot/devices serves panel SPA (panel session, final)" ($gm[0] -eq "200" -and $gm[2] -match 'text/html' -and $gTitle -match 'firerouter' -and $gDev.body -notmatch 'js/app\.js' -and $gDev.body -notmatch 'firerouterIoT') "status=$($gm[0]) title=$gTitle bytes=$($gDev.body.Length)"
$rIot = Req GET "/api/healthz" -NoAuth
Check "unified entry /iot/api/healthz anon -> 401 sso_required (final)" ($rIot.StatusCode -eq 401 -and (ErrCode $rIot) -eq "sso_required") "status=$($rIot.StatusCode) code=$(ErrCode $rIot)"
# closed exposure: TCP connect to <board>:8090 from this LAN host must not succeed
$tcp2 = [System.Net.Sockets.TcpClient]::new()
$conn2 = $false; $err2 = ""
try { $t2 = $tcp2.ConnectAsync($BoardHost, 8090); if ($t2.Wait(4000)) { $conn2 = $tcp2.Connected } } catch { $err2 = $_.Exception.GetBaseException().Message } finally { $tcp2.Dispose() }
$c2 = (& curl.exe -s -m 4 -o NUL -w '%{http_code}' "http://${BoardHost}:8090/#/login" 2>$null); $c2Exit = $LASTEXITCODE
Check "external http://${BoardHost}:8090/#/login closed" ((-not $conn2) -and ($c2Exit -ne 0) -and ("$c2" -match '^0+$')) "tcp_connected=$conn2 curl_exit=$c2Exit code=$c2 err=$err2"
$script:ev.evidence.unified_entry = [ordered]@{ panel_root_status = 200; panel_spa_devices_status = "$($gm[0])"; board_8090_tcp_connected = $conn2; board_8090_curl_exit = $c2Exit }

# ---------------------------------------------------------------- H. panel-proxy SSO (single sign-on)
# IoT side of the single-login contract (docs/CONTRACT.md "SSO 单登录契约"):
# shared secret + group + unit + loopback HMAC acceptance. The key itself is
# never printed — only its length / sha256 / mode. HMAC is computed on-board with
# python3, independently of the Go implementation.
Log "--- H. panel-proxy SSO: secret/group perms + loopback HMAC probes ---"
$sso = Board @'
K=/etc/firerouter/sso.key
KEY="$(tr -d '\r\n' < "$K" 2>/dev/null || true)"
sig() { python3 -c 'import hmac,hashlib,sys; print(hmac.new(sys.argv[1].encode(), sys.argv[2].encode(), hashlib.sha256).hexdigest())' "$KEY" "$1"; }
echo "SSO_DIR=$(stat -c '%U:%G %a' /etc/firerouter 2>/dev/null || echo missing)"
echo "SSO_KEY=$(stat -c '%U:%G %a' "$K" 2>/dev/null || echo missing)"
echo "SSO_KEY_BYTES=$(stat -c '%s' "$K" 2>/dev/null || echo 0)"
echo "SSO_KEY_SHA=$(sha256sum "$K" 2>/dev/null | awk '{print $1}')"
echo "SSO_KEY_FORMAT=$(printf '%s' "$KEY" | grep -Ec '^[0-9a-f]{64}$' || true)"
echo "SSO_GROUP=$(getent group firerouter-sso | cut -d: -f1,4)"
echo "SSO_ID_CCA80=$(id -nG cca80 2>/dev/null | tr ' ' ',')"
echo "SSO_ID_IOT=$(id -nG firerouter-iot 2>/dev/null | tr ' ' ',')"
echo "SSO_UNIT_SUPP=$(systemctl show -p SupplementaryGroups --value firerouter-iot.service)"
echo "SSO_READ_IOT=$(runuser -u firerouter-iot -- head -c 1 "$K" >/dev/null 2>&1 && echo yes || echo no)"
echo "SSO_READ_NOBODY=$(runuser -u nobody -- head -c 1 "$K" >/dev/null 2>&1 && echo yes || echo no)"
GOOD="$(sig admin)"
echo "SSO_ME_OK=$(curl -s -m 6 -o /tmp/acc_sso_me -w '%{http_code}' -H 'X-FireRouter-User: admin' -H "X-FireRouter-Auth: $GOOD" http://127.0.0.1:8090/iot/api/auth/me)"
echo "SSO_ME_OK_BODY=$(cat /tmp/acc_sso_me 2>/dev/null)"
echo "SSO_DEVICES_OK=$(curl -s -m 6 -o /dev/null -w '%{http_code}' -H 'X-FireRouter-User: admin' -H "X-FireRouter-Auth: $GOOD" http://127.0.0.1:8090/iot/api/devices)"
echo "SSO_ME_FORGED=$(curl -s -m 6 -o /tmp/acc_sso_f -w '%{http_code}' -H 'X-FireRouter-User: admin' -H "X-FireRouter-Auth: $(printf 'ab%.0s' $(seq 1 32))" http://127.0.0.1:8090/iot/api/auth/me)"
echo "SSO_ME_FORGED_CODE=$(python3 -c 'import json;print(json.load(open("/tmp/acc_sso_f")).get("error",{}).get("code",""))' 2>/dev/null)"
echo "SSO_ME_WRONGUSER=$(curl -s -m 6 -o /dev/null -w '%{http_code}' -H 'X-FireRouter-User: bob' -H "X-FireRouter-Auth: $GOOD" http://127.0.0.1:8090/iot/api/auth/me)"
echo "SSO_ME_NOHDR=$(curl -s -m 6 -o /dev/null -w '%{http_code}' http://127.0.0.1:8090/iot/api/auth/me)"
echo "SSO_PW_CSRF=$(curl -s -m 6 -o /tmp/acc_sso_p1 -w '%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-FireRouter-User: admin' -H "X-FireRouter-Auth: $GOOD" -d '{"old_password":"x","new_password":"NewPass12345"}' http://127.0.0.1:8090/iot/api/auth/password)"
echo "SSO_PW_CSRF_CODE=$(python3 -c 'import json;print(json.load(open("/tmp/acc_sso_p1")).get("error",{}).get("code",""))' 2>/dev/null)"
echo "SSO_PW_MANAGED=$(curl -s -m 6 -o /tmp/acc_sso_p2 -w '%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-FireRouter-User: admin' -H "X-FireRouter-Auth: $GOOD" -H 'X-CSRF: 1' -d '{"old_password":"x","new_password":"NewPass12345"}' http://127.0.0.1:8090/iot/api/auth/password)"
echo "SSO_PW_MANAGED_CODE=$(python3 -c 'import json;print(json.load(open("/tmp/acc_sso_p2")).get("error",{}).get("code",""))' 2>/dev/null)"
echo "SSO_LOGOUT=$(curl -s -m 6 -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-FireRouter-User: admin' -H "X-FireRouter-Auth: $GOOD" -H 'X-CSRF: 1' -d '{}' http://127.0.0.1:8090/iot/api/auth/logout)"
echo "SSO_CLIENT_JS=$(curl -s -m 6 http://127.0.0.1:8090/iot/js/api.js | grep -c 'sso_required' || true)"
echo "SSO_APP_JS=$(curl -s -m 6 http://127.0.0.1:8090/iot/js/app.js | grep -c 'redirectToPanelLogin' || true)"
echo "SSO_INDEX_CREDS=$(curl -s -m 6 http://127.0.0.1:8090/iot/ | grep -c 'rel="manifest" href="./manifest.webmanifest" crossorigin="use-credentials"' || true)"
rm -f /tmp/acc_sso_me /tmp/acc_sso_f /tmp/acc_sso_p1 /tmp/acc_sso_p2
'@
Log ($sso -replace "`r", "")
$script:ev.evidence.sso = $sso
$sk = @{}
foreach ($line in ($sso -split "`n")) { if ($line -match "^([A-Z0-9_]+)=(.*)$") { $sk[$Matches[1]] = $Matches[2].Trim() } }
Check "sso key dir 0755 root:root + key 0640 root:firerouter-sso 64hex" ($sk["SSO_DIR"] -eq "root:root 755" -and $sk["SSO_KEY"] -eq "root:firerouter-sso 640" -and $sk["SSO_KEY_BYTES"] -eq "65" -and $sk["SSO_KEY_FORMAT"] -eq "1") "dir=$($sk['SSO_DIR']) key=$($sk['SSO_KEY']) bytes=$($sk['SSO_KEY_BYTES']) fmt_ok=$($sk['SSO_KEY_FORMAT']) key_sha256=$($sk['SSO_KEY_SHA'])"
Check "sso group firerouter-sso contains cca80 + firerouter-iot" ($sk["SSO_GROUP"] -match '^firerouter-sso:.*cca80' -and $sk["SSO_GROUP"] -match 'firerouter-iot' -and $sk["SSO_ID_CCA80"] -match 'firerouter-sso' -and $sk["SSO_ID_IOT"] -match 'firerouter-sso') "group=$($sk['SSO_GROUP']) cca80=$($sk['SSO_ID_CCA80']) firerouter-iot=$($sk['SSO_ID_IOT'])"
Check "sso unit SupplementaryGroups + service can read key only via group" ($sk["SSO_UNIT_SUPP"] -eq "bluetooth firerouter-sso" -and $sk["SSO_READ_IOT"] -eq "yes" -and $sk["SSO_READ_NOBODY"] -eq "no") "unit=[$($sk['SSO_UNIT_SUPP'])] read_as_firerouter-iot=$($sk['SSO_READ_IOT']) read_as_nobody=$($sk['SSO_READ_NOBODY'])"
Check "sso loopback valid HMAC -> me 200 sso:true admin + devices 200" ($sk["SSO_ME_OK"] -eq "200" -and $sk["SSO_ME_OK_BODY"] -match '"sso":true' -and $sk["SSO_ME_OK_BODY"] -match '"username":"admin"' -and $sk["SSO_DEVICES_OK"] -eq "200") "me=$($sk['SSO_ME_OK']) devices=$($sk['SSO_DEVICES_OK']) body=$($sk['SSO_ME_OK_BODY'])"
Check "sso forged / wrong-user / no-header -> 401 unauthorized" ($sk["SSO_ME_FORGED"] -eq "401" -and $sk["SSO_ME_FORGED_CODE"] -eq "unauthorized" -and $sk["SSO_ME_WRONGUSER"] -eq "401" -and $sk["SSO_ME_NOHDR"] -eq "401") "forged=$($sk['SSO_ME_FORGED'])/$($sk['SSO_ME_FORGED_CODE']) wrong_user=$($sk['SSO_ME_WRONGUSER']) no_hdr=$($sk['SSO_ME_NOHDR'])"
Check "sso writes need X-CSRF; password change disabled (sso_managed)" ($sk["SSO_PW_CSRF"] -eq "403" -and $sk["SSO_PW_CSRF_CODE"] -eq "csrf_failed" -and $sk["SSO_PW_MANAGED"] -eq "403" -and $sk["SSO_PW_MANAGED_CODE"] -eq "sso_managed" -and $sk["SSO_LOGOUT"] -eq "200") "pw_no_csrf=$($sk['SSO_PW_CSRF'])/$($sk['SSO_PW_CSRF_CODE']) pw_with_csrf=$($sk['SSO_PW_MANAGED'])/$($sk['SSO_PW_MANAGED_CODE']) sso_logout=$($sk['SSO_LOGOUT'])"
Check "sso single-login JS served (api.js sso_required, app.js panel redirect)" ([int]$sk["SSO_CLIENT_JS"] -ge 1 -and [int]$sk["SSO_APP_JS"] -ge 1) "api.js hits=$($sk['SSO_CLIENT_JS']) app.js hits=$($sk['SSO_APP_JS'])"
Check "sso manifest link carries crossorigin=use-credentials (served index)" ([int]$sk["SSO_INDEX_CREDS"] -ge 1) "index hits=$($sk['SSO_INDEX_CREDS'])"

# ---------------------------------------------------------------- cleanup acceptance artifacts
if (-not $ReadOnly) {
    Log "--- cleanup acceptance artifacts (leave gateway clean) ---"
    $null = Req DELETE "/api/rules/$ruleId"
    $null = Req DELETE "/api/devices/$devId"
    $null = Req DELETE "/api/mqtt/users/$MqttUser"
    $r = Req PUT "/api/settings" @{ site_name = $SiteName; notify = @{ enabled = $false; webhook_url = ""; ntfy_token = "__keep__" } }
    Check "cleanup: rule/device/mqtt user removed, notify disabled" ($r.StatusCode -eq 200 -and (J $r).settings.notify.enabled -eq $false) "site_name=$((J $r).settings.site_name)"
    $null = Board "pkill -f acc_webhook.py 2>/dev/null; rm -f /tmp/acc_webhook.py /tmp/acc-webhook.json; true"
} else {
    Log "READONLY: no artifacts were created; cleanup skipped"
}
$script:ev.readonly = [bool]$ReadOnly

$script:ev.finished = (Get-Date).ToString("o")
$script:ev.passed = $script:nPass
$script:ev.failed = $script:nFail
$evJson = Join-Path $evDir "accept-live-$stamp.json"
$script:ev | ConvertTo-Json -Depth 30 | Set-Content -Path $evJson -Encoding utf8
Log ("ACCEPT_LIVE_DONE pass={0} fail={1} evidence={2}" -f $script:nPass, $script:nFail, $evJson)
if ($script:nFail -gt 0) { exit 1 }

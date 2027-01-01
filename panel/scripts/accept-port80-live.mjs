// firerouter 面板仅 80 端口入口真机验收（Node >= 22，无外部依赖）。
// 用法：
//   node scripts/accept-port80-live.mjs
// 可选环境变量：
//   FIREROUTER_BASE=http://192.168.1.253  FIREROUTER_PASSWORD=firerouter-admin
//   FIREROUTER_MQTT_PORT=1883
//   FIREROUTER_CLOSED_PORT=8080  OUT_DIR=docs
// 流程：80 首页/健康检查/静态资源 → 面板登录（捕获 firerouter_session Cookie）与核心 API（含代理集合数组断言）
//       → firerouterIoT 整合进面板 SPA（未登录 /iot、/iot/、/iot/devices 302 面板登录 redirect=%2Fiot%2Fdevices；
//         未登录 /iot/api/* 401 sso_required；已登录 /iot、/iot/ 302 /iot/devices，/iot/devices 返回面板 SPA；
//         旧独立 IoT 静态路径（/iot/manifest.webmanifest、/iot/sw.js、/iot/styles.css、/iot/favicon.svg、/iot/js/*）
//         无论是否登录均 404 JSON not_found（no-store，不返回 HTML/不 302），面板 /manifest.webmanifest 仍 200 JSON；
//         不再出现 CC-A80 IoT 独立页面；/iot/api/* 经 SSO 正常返回 devices/rules/rule-logs/settings/system 与 SSE hello；
//         非 GET 非 API 返回 405 JSON；面板 Cookie-only 注销后立即失效）
//       → 确认 8080 无监听且访问失败 → 8090 仅本机回环、外部连接拒绝 → 后台 MQTT 1883 端口可达
//       → 页面/构建产物无 8080、8090 入口 → 写 docs/port80-result.json。
import { writeFileSync, mkdirSync } from 'node:fs';
import { connect } from 'node:net';
import { join, resolve } from 'node:path';

const base = (process.env.FIREROUTER_BASE || 'http://192.168.1.253').replace(/\/+$/, '');
const password = process.env.FIREROUTER_PASSWORD || 'firerouter-admin';
const outDir = process.env.OUT_DIR || resolve(process.cwd(), 'docs');
const baseUrl = new URL(base);
const mqttPort = Number(process.env.FIREROUTER_MQTT_PORT || 1883);
const iotLoopbackPort = 8090;
const closedPort = Number(process.env.FIREROUTER_CLOSED_PORT || 8080);
const pending = [];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail = '') {
  results.push({ name, ok: !!ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  ' + detail : ''}`);
  return !!ok;
}
function tcpOpen(host, port, timeoutMs = 3000) {
  return new Promise((resolveOpen) => {
    const sock = connect({ host, port });
    let settled = false;
    const finish = (ok, extra = '') => {
      if (settled) return;
      settled = true;
      try { sock.destroy(); } catch {}
      resolveOpen({ ok, extra });
    };
    sock.setTimeout(timeoutMs, () => finish(false, 'timeout'));
    sock.once('connect', () => finish(true));
    sock.once('error', (e) => finish(false, e.code || e.message));
  });
}
async function fetchWithTimeout(url, opts = {}, timeoutMs = 8000) {
  const ac = new AbortController();
  const t = setTimeout(() => ac.abort(), timeoutMs);
  try {
    return await fetch(url, { ...opts, signal: ac.signal });
  } finally {
    clearTimeout(t);
  }
}
async function sseHello(url, timeoutMs = 6000, headers = {}) {
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), timeoutMs);
  let bytes = 0;
  let text = '';
  let ct = '';
  try {
    const r = await fetch(url, { signal: ac.signal, headers: { Accept: 'text/event-stream', ...headers } });
    ct = r.headers.get('content-type') || '';
    if (r.status !== 200 || !r.body) return { ok: false, bytes, first: `status=${r.status} ct=${ct}` };
    const reader = r.body.getReader();
    const dec = new TextDecoder();
    while (bytes < 4096) {
      const { value, done } = await reader.read();
      if (done) break;
      bytes += value.byteLength;
      text += dec.decode(value, { stream: true });
      if (text.includes('event: hello')) break;
    }
    await reader.cancel().catch(() => {});
    return { ok: ct.includes('text/event-stream') && text.includes('event: hello'), bytes, first: text.split('\n')[0] || '' };
  } catch (e) {
    return { ok: false, bytes, first: e?.name || e?.message || 'error' };
  } finally {
    clearTimeout(timer);
    ac.abort();
  }
}

// 1) 80 首页 / 健康检查
let indexText = '';
{
  const r = await fetchWithTimeout(base + '/', { redirect: 'manual' });
  indexText = await r.text();
  check('80 首页 200（直接响应，无跳转）', r.status === 200 && (r.headers.get('content-type') || '').includes('text/html')
    && indexText.includes('<div id="app">') && indexText.includes('firerouter · Armbian 设备管理控制台')
    && !indexText.includes('CC-A80 面板'),
    `status=${r.status} ct=${r.headers.get('content-type')}`);
}
{
  const r = await fetchWithTimeout(base + '/healthz');
  const j = await r.json().catch(() => ({}));
  check('80 /healthz 200 + version', r.status === 200 && j.ok === true && !!j.version, `status=${r.status} version=${j.version}`);
}

// 2) 静态资源（从首页提取真实 /assets/*，另测 PWA 资源）
{
  const assets = [...indexText.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map((m) => m[1]);
  let ok = assets.length >= 2;
  const details = [];
  for (const a of assets) {
    const r = await fetchWithTimeout(base + a);
    const buf = await r.arrayBuffer();
    details.push(`${a}:${r.status}/${buf.byteLength}B`);
    if (r.status !== 200 || buf.byteLength === 0) ok = false;
  }
  check('80 首页静态资源 200', ok, details.join(' '));
  for (const p of ['/manifest.webmanifest', '/sw.js', '/icons/icon-192.png', '/icons/icon-512.png', '/icons/icon-180.png', '/icons/firerouter-mark.svg']) {
    const r = await fetchWithTimeout(base + p);
    const buf = await r.arrayBuffer();
    check(`80 静态资源 ${p} 200`, r.status === 200 && buf.byteLength > 0, `status=${r.status} bytes=${buf.byteLength}`);
  }
  const mf = await fetchWithTimeout(base + '/manifest.webmanifest');
  const mfJson = await mf.json().catch(() => ({}));
  check('80 /manifest.webmanifest 为面板 JSON（name=firerouter）',
    mf.status === 200 && (mf.headers.get('content-type') || '').includes('json') && mfJson.name === 'firerouter' && Array.isArray(mfJson.icons),
    `status=${mf.status} ct=${mf.headers.get('content-type') || ''} name=${mfJson.name || ''}`);
}

// 3) 登录（沿用现有密码，不重置）与核心 API
let token = '';
let panelCookie = '';
{
  const r = await fetchWithTimeout(base + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password }),
  });
  const j = await r.json().catch(() => ({}));
  token = j.token || '';
  const setCookies = typeof r.headers.getSetCookie === 'function' ? r.headers.getSetCookie() : [];
  panelCookie = setCookies.map((c) => c.split(';')[0]).find((c) => c.startsWith('firerouter_session=')) || '';
  check('80 登录成功（沿用现有密码，未重置）', r.status === 200 && !!token && j.user?.username === 'admin', `status=${r.status}`);
  check('80 登录下发 firerouter_session Cookie', panelCookie.length > 'firerouter_session='.length, `cookie=${panelCookie ? 'present' : 'missing'}`);
}
if (token) {
  const H = { Authorization: 'Bearer ' + token };
  for (const p of ['/api/auth/me', '/api/system/status', '/api/music/library', '/api/music/stations', '/api/site/overview']) {
    const r = await fetchWithTimeout(base + p, { headers: H });
    const j = await r.json().catch(() => ({}));
    check(`80 核心 API ${p} 200`, r.status === 200 && !j.error, `status=${r.status}`);
  }
  {
    const r = await fetchWithTimeout(base + '/api/proxy/overview', { headers: H });
    const j = await r.json().catch(() => ({}));
    const keys = ['subscriptions', 'nodes', 'rules'];
    const bad = keys.filter((k) => !Array.isArray(j[k]));
    const cores = j.cores || {};
    check('80 /api/proxy/overview 200 且 subscriptions/nodes/rules 均为数组',
      r.status === 200 && bad.length === 0,
      `status=${r.status} subs=${Array.isArray(j.subscriptions) ? j.subscriptions.length : typeof j.subscriptions} nodes=${Array.isArray(j.nodes) ? j.nodes.length : typeof j.nodes} rules=${Array.isArray(j.rules) ? j.rules.length : typeof j.rules} sing_box=${cores.sing_box?.installed === true} xray=${cores.xray?.installed === true}`);
  }
}

// 4) 面板 80 端口 firerouterIoT 内嵌 SPA：未登录 302/401，已登录 /iot 入口跳 SPA，/iot/api/* 保持 SSO 代理
let iotSsoChecksOk = false;
let iotSiteNameFromApi = '';
const iotApiCounts = {};
{
  const u1 = await fetchWithTimeout(base + '/iot', { redirect: 'manual' });
  const l1 = u1.headers.get('location') || '';
  check('80 未登录 /iot → 302 面板登录（redirect=%2Fiot%2Fdevices，no-store）',
    u1.status === 302 && l1 === '/login?redirect=%2Fiot%2Fdevices' && (u1.headers.get('cache-control') || '').includes('no-store'),
    `status=${u1.status} location=${l1} cc=${u1.headers.get('cache-control') || ''}`);

  const u2 = await fetchWithTimeout(base + '/iot/', { redirect: 'manual' });
  const l2 = u2.headers.get('location') || '';
  check('80 未登录 /iot/ → 302 面板登录（redirect=%2Fiot%2Fdevices，no-store）',
    u2.status === 302 && l2 === '/login?redirect=%2Fiot%2Fdevices' && (u2.headers.get('cache-control') || '').includes('no-store'),
    `status=${u2.status} location=${l2} cc=${u2.headers.get('cache-control') || ''}`);

  const legacyPaths = ['/iot/manifest.webmanifest', '/iot/sw.js', '/iot/styles.css', '/iot/favicon.svg', '/iot/js/app.js'];
  {
    let legacyOk = true;
    const det = [];
    for (const p of legacyPaths) {
      const r = await fetchWithTimeout(base + p, { redirect: 'manual' });
      const j = await r.json().catch(() => ({}));
      const ok = r.status === 404 && (r.headers.get('content-type') || '').includes('application/json')
        && (r.headers.get('cache-control') || '').includes('no-store') && !r.headers.get('location')
        && j?.error?.code === 'not_found' && /旧独立 IoT 静态资源已下线/.test(j?.error?.message || '');
      if (!ok) legacyOk = false;
      det.push(`${p}:${r.status}${ok ? '' : '/' + (j?.error?.code || r.headers.get('content-type') || '')}`);
    }
    check('80 未登录旧 IoT 静态路径 → 404 JSON not_found（no-store，不返回 HTML/不 302）', legacyOk, det.join(' '));
  }

  const ud = await fetchWithTimeout(base + '/iot/devices', { redirect: 'manual' });
  const ld = ud.headers.get('location') || '';
  check('80 未登录 /iot/devices → 302 面板登录（redirect=%2Fiot%2Fdevices，no-store）',
    ud.status === 302 && ld === '/login?redirect=%2Fiot%2Fdevices' && (ud.headers.get('cache-control') || '').includes('no-store'),
    `status=${ud.status} location=${ld} cc=${ud.headers.get('cache-control') || ''}`);

  const ua = await fetchWithTimeout(base + '/iot/api/healthz');
  const uaJson = await ua.json().catch(() => ({}));
  check('80 未登录 /iot/api/healthz → 401 sso_required（no-store）',
    ua.status === 401 && uaJson?.error?.code === 'sso_required' && uaJson?.error?.message === '请先登录 firerouter'
      && (ua.headers.get('cache-control') || '').includes('no-store'),
    `status=${ua.status} code=${uaJson?.error?.code || ''} cc=${ua.headers.get('cache-control') || ''}`);

  const us = await fetchWithTimeout(base + '/iot/api/events/stream?token=legacy');
  const usJson = await us.json().catch(() => ({}));
  check('80 未登录 /iot/api/events/stream → 401 sso_required（不进入 SSE）',
    us.status === 401 && usJson?.error?.code === 'sso_required'
      && (us.headers.get('content-type') || '').includes('application/json'),
    `status=${us.status} code=${usJson?.error?.code || ''}`);

  const um = await fetchWithTimeout(base + '/iot/devices', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
  const umJson = await um.json().catch(() => ({}));
  check('80 未登录非 GET 非 API POST /iot/devices → 405 method_not_allowed（JSON，Allow: GET）',
    um.status === 405 && umJson?.error?.code === 'method_not_allowed' && (um.headers.get('allow') || '').includes('GET'),
    `status=${um.status} code=${umJson?.error?.code || ''} allow=${um.headers.get('allow') || ''}`);

  if (panelCookie) {
    const CH = { Cookie: panelCookie };
    const a1 = await fetchWithTimeout(base + '/iot', { redirect: 'manual', headers: CH });
    const al1 = a1.headers.get('location') || '';
    check('80 已登录 /iot → 302 /iot/devices（面板入口，no-store）',
      a1.status === 302 && al1 === '/iot/devices' && (a1.headers.get('cache-control') || '').includes('no-store'),
      `status=${a1.status} location=${al1} cc=${a1.headers.get('cache-control') || ''}`);

    const a2 = await fetchWithTimeout(base + '/iot/', { redirect: 'manual', headers: CH });
    const al2 = a2.headers.get('location') || '';
    check('80 已登录 /iot/ → 302 /iot/devices（面板入口，no-store）',
      a2.status === 302 && al2 === '/iot/devices' && (a2.headers.get('cache-control') || '').includes('no-store'),
      `status=${a2.status} location=${al2} cc=${a2.headers.get('cache-control') || ''}`);

    const idx = await fetchWithTimeout(base + '/iot/devices', { headers: CH });
    const html = await idx.text();
    const looksPanel = html.includes('firerouter') && html.includes('<div id="app">') && !html.includes('CC-A80 IoT Gateway') && !html.includes('IOT-CONSOLE');
    check('80 已登录 /iot/devices 返回面板 firerouter SPA（无 CC-A80 IoT 独立页面）',
      idx.status === 200 && (idx.headers.get('content-type') || '').includes('text/html') && looksPanel,
      `status=${idx.status} bytes=${html.length} panel=${looksPanel}`);

    {
      let legacyOk = true;
      const det = [];
      for (const p of legacyPaths) {
        const r = await fetchWithTimeout(base + p, { redirect: 'manual', headers: CH });
        const j = await r.json().catch(() => ({}));
        const ok = r.status === 404 && (r.headers.get('content-type') || '').includes('application/json')
          && (r.headers.get('cache-control') || '').includes('no-store') && !r.headers.get('location')
          && j?.error?.code === 'not_found' && /旧独立 IoT 静态资源已下线/.test(j?.error?.message || '');
        if (!ok) legacyOk = false;
        det.push(`${p}:${r.status}${ok ? '' : '/' + (j?.error?.code || r.headers.get('content-type') || '')}`);
      }
      check('80 已登录旧 IoT 静态路径 → 404 JSON not_found（no-store，不返回 HTML/不 302）', legacyOk, det.join(' '));
    }

    const um2 = await fetchWithTimeout(base + '/iot/devices', { method: 'POST', headers: { ...CH, 'Content-Type': 'application/json' }, body: '{}' });
    const um2Json = await um2.json().catch(() => ({}));
    check('80 已登录非 GET 非 API POST /iot/devices → 405 method_not_allowed（JSON）',
      um2.status === 405 && um2Json?.error?.code === 'method_not_allowed',
      `status=${um2.status} code=${um2Json?.error?.code || ''}`);

    const hz = await fetchWithTimeout(base + '/iot/api/healthz', { headers: CH });
    const hzJson = await hz.json().catch(() => ({}));
    check('80 /iot/api/healthz 带面板 Cookie 返回 200 status=ok', hz.status === 200 && hzJson.status === 'ok' && !!hzJson.version,
      `status=${hz.status} version=${hzJson.version || ''} status_field=${hzJson.status || ''}`);

    const mr = await fetchWithTimeout(base + '/iot/api/auth/me', { headers: CH });
    const mj = await mr.json().catch(() => ({}));
    const meOk = mr.status === 200 && mj.sso === true && mj.username === 'admin';
    check('80 /iot/api/auth/me 带面板 Cookie 由后端 SSO 映射 admin',
      meOk, `status=${mr.status} username=${mj.username || ''} sso=${mj.sso}`);

    const sse = await sseHello(base + '/iot/api/events/stream', 6000, CH);
    check('80 /iot/api/events/stream 带面板 Cookie SSE 收到 hello 事件（SSO）', sse.ok, `bytes=${sse.bytes} first=${sse.first}`);

    const dv = await fetchWithTimeout(base + '/iot/api/devices', { headers: CH });
    const dvJson = await dv.json().catch(() => ({}));
    const dvOk = dv.status === 200 && Array.isArray(dvJson.items);
    iotApiCounts.devices = Array.isArray(dvJson.items) ? dvJson.items.length : -1;
    check('80 /iot/api/devices 经面板代理 200（items 数组）', dvOk, `status=${dv.status} devices=${iotApiCounts.devices}`);

    const rl = await fetchWithTimeout(base + '/iot/api/rules', { headers: CH });
    const rlJson = await rl.json().catch(() => ({}));
    const rlOk = rl.status === 200 && Array.isArray(rlJson.items);
    iotApiCounts.rules = Array.isArray(rlJson.items) ? rlJson.items.length : -1;
    check('80 /iot/api/rules 经面板代理 200（items 数组）', rlOk, `status=${rl.status} rules=${iotApiCounts.rules}`);

    const lg = await fetchWithTimeout(base + '/iot/api/rule-logs?limit=5', { headers: CH });
    const lgJson = await lg.json().catch(() => ({}));
    const lgOk = lg.status === 200 && Array.isArray(lgJson.items);
    iotApiCounts.rule_logs = Array.isArray(lgJson.items) ? lgJson.items.length : -1;
    check('80 /iot/api/rule-logs 经面板代理 200（items 数组）', lgOk, `status=${lg.status} logs=${iotApiCounts.rule_logs}`);

    const st = await fetchWithTimeout(base + '/iot/api/settings', { headers: CH });
    const stJson = await st.json().catch(() => ({}));
    const stOk = st.status === 200 && typeof stJson === 'object' && !!stJson.site_name && !!stJson.mqtt;
    iotSiteNameFromApi = stJson.site_name || '';
    check('80 /iot/api/settings 经面板代理 200（含 site_name / mqtt 配置）', stOk,
      `status=${st.status} site_name="${iotSiteNameFromApi}"`);

    const sy = await fetchWithTimeout(base + '/iot/api/system/status', { headers: CH });
    const syJson = await sy.json().catch(() => ({}));
    const syOk = sy.status === 200 && typeof syJson === 'object' && !!syJson.version && !!syJson.arch;
    check('80 /iot/api/system/status 经面板代理 200（含 version / arch）', syOk,
      `status=${sy.status} version=${syJson.version || ''} arch=${syJson.arch || ''}`);

    iotSsoChecksOk = meOk && sse.ok && dvOk && rlOk && lgOk && stOk && syOk;

    // 面板 Cookie-only 同源裸 POST 注销（模拟前端退出：无 Content-Type/X-CSRF/body）。
    const lo = await fetchWithTimeout(base + '/api/auth/logout', { method: 'POST', headers: CH });
    const loCookies = typeof lo.headers.getSetCookie === 'function' ? lo.headers.getSetCookie() : [];
    const clearOk = loCookies.some((c) => c.startsWith('firerouter_session=') && /Max-Age=0/i.test(c));
    check('80 面板 Cookie-only POST /api/auth/logout 200 且清除 firerouter_session（无 CSRF/Content-Type 要求）',
      lo.status === 200 && clearOk, `status=${lo.status} set_cookie_clear=${clearOk}`);

    const afterPage = await fetchWithTimeout(base + '/iot/', { redirect: 'manual', headers: CH });
    const afterLoc = afterPage.headers.get('location') || '';
    check('80 面板退出后旧 Cookie 访问 /iot/ 立即 302 面板登录（redirect=%2Fiot%2Fdevices）',
      afterPage.status === 302 && afterLoc === '/login?redirect=%2Fiot%2Fdevices', `status=${afterPage.status} location=${afterLoc}`);

    const afterDevices = await fetchWithTimeout(base + '/iot/devices', { redirect: 'manual', headers: CH });
    const afterDevLoc = afterDevices.headers.get('location') || '';
    check('80 面板退出后旧 Cookie 访问 /iot/devices 立即 302 面板登录（redirect=%2Fiot%2Fdevices）',
      afterDevices.status === 302 && afterDevLoc === '/login?redirect=%2Fiot%2Fdevices', `status=${afterDevices.status} location=${afterDevLoc}`);

    const afterApi = await fetchWithTimeout(base + '/iot/api/healthz', { headers: CH });
    const afterJson = await afterApi.json().catch(() => ({}));
    check('80 面板退出后旧 Cookie 访问 /iot/api/healthz 立即 401 sso_required',
      afterApi.status === 401 && afterJson?.error?.code === 'sso_required', `status=${afterApi.status} code=${afterJson?.error?.code || ''}`);
  } else {
    check('80 面板登录 Cookie 可用于 /iot 鉴权', false, 'missing firerouter_session cookie');
  }
}

// 5) 8080 必须无监听、访问失败（当前开发阶段不保留旧入口）
{
  const tcp = await tcpOpen(baseUrl.hostname, closedPort, 1500);
  check(`${closedPort} 端口无监听（TCP 未建立连接）`, !tcp.ok, tcp.extra || 'unexpected connect ok');
  let reachable = false;
  let detail = '';
  try {
    const r = await fetchWithTimeout(`${baseUrl.protocol}//${baseUrl.hostname}:${closedPort}/`, { redirect: 'manual' }, 2500);
    reachable = true;
    detail = `status=${r.status}`;
  } catch (e) {
    detail = e?.cause?.code || e?.name || e?.message || 'request failed';
  }
  check(`访问 ${closedPort} 端口失败`, !reachable, detail);
}

// 6) IoT HTTP 8090 已收敛为板端本机回环上游（不对外），MQTT 1883 仍保留
{
  const ext = await tcpOpen(baseUrl.hostname, iotLoopbackPort, 4000);
  check(`IoT HTTP ${iotLoopbackPort} 仅本机回环、外部连接被拒绝`, !ext.ok, ext.extra || 'unexpected connect ok');
  const mqtt = await tcpOpen(baseUrl.hostname, mqttPort);
  check(`后台 MQTT ${baseUrl.hostname}:${mqttPort} TCP 可达`, mqtt.ok, mqtt.extra || 'connect ok');
}

// 7) 构建产物/首页不包含写死的 :8080、:8090 入口（仅 80 单入口）
{
  const assets = [...indexText.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map((m) => m[1]);
  let combined = indexText;
  for (const a of assets) {
    const r = await fetchWithTimeout(base + a);
    if (r.status === 200) combined += await r.text();
  }
  check('80 页面与静态构建产物无写死 :8080', !combined.includes(':8080'));
  check('80 页面与静态构建产物无 8090 入口引用', !combined.includes('8090'));
}

mkdirSync(outDir, { recursive: true });
const failed = results.filter((r) => !r.ok);
const summary = {
  time: new Date().toISOString(),
  base,
  closed_port: closedPort,
  iot: {
    mode: 'embedded-panel-spa',
    brand: 'firerouterIoT',
    entry_url: base + '/iot/devices',
    legacy_console_removed: true,
    reverse_proxy_prefix: '/iot/api',
    upstream: `http://127.0.0.1:${iotLoopbackPort} (loopback only)`,
    loopback_only: true,
    sso_mode: 'panel-session + HMAC-SHA256 header injection',
    sso_e2e: iotSsoChecksOk ? 'passed' : 'failed',
    sso_checks_ok: iotSsoChecksOk,
    api_counts: iotApiCounts,
    site_name_from_api: iotSiteNameFromApi,
    panel_cookie_cleared_on_logout: results.some((r) => r.name.includes('Cookie-only POST /api/auth/logout') && r.ok),
  },
  pending,
  total: results.length,
  passed: results.length - failed.length,
  failed: failed.length,
  checks: results,
};
writeFileSync(join(outDir, 'port80-result.json'), JSON.stringify(summary, null, 2));
console.log(`PORT80_LIVE_DONE total=${summary.total} passed=${summary.passed} failed=${summary.failed}`);
await sleep(10);
process.exit(failed.length ? 1 : 0);
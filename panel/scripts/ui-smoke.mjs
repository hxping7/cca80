// Headless Chrome UI smoke test for the deployed firerouter panel (no external deps; Node >=22).
// 覆盖：firerouter 原有页面回归、firerouterIoT 内嵌 SPA（设备/规则/日志/设置/系统）、单登录、
//       SSE 状态、无旧品牌 CC-A80 IoT、移动端无溢出、Service Worker 与品牌资源。
import { spawn } from 'node:child_process';
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const base = process.env.FIREROUTER_BASE || 'http://192.168.1.253';
const chrome = process.env.CHROME || 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const port = Number(process.env.FIREROUTER_CDP_PORT || (9300 + Math.floor(Math.random() * 500)));
const outDir = process.env.OUT_DIR || join(process.cwd(), 'dist');
const OLD_BRAND = 'CC-A80 IoT';
const NEW_BRAND = 'firerouterIoT';
const RULE_NAME = 'ui-smoke-tmp-' + Date.now();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
mkdirSync(outDir, { recursive: true });

const loginResp = await fetch(base + '/api/auth/login', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ username: 'admin', password: 'firerouter-admin' }),
});
const login = await loginResp.json();
if (!login.token) throw new Error('login failed: ' + JSON.stringify(login));
const loginSetCookies = typeof loginResp.headers.getSetCookie === 'function' ? loginResp.headers.getSetCookie() : [];
const panelCookie = loginSetCookies.map((c) => c.split(';')[0]).find((c) => c.startsWith('firerouter_session=')) || ('firerouter_session=' + login.token);

// 探测 IoT 后端 SSO：面板 Cookie 经 /iot/api 代理鉴权并注入 HMAC 头后应返回 admin。
let iotSSOReady = false;
let iotSSOProbe = '';
try {
  const pr = await fetch(base + '/iot/api/auth/me', { headers: { Cookie: panelCookie } });
  const pj = await pr.json().catch(() => ({}));
  iotSSOReady = pr.status === 200 && pj.sso === true && pj.username === 'admin';
  iotSSOProbe = `status=${pr.status} sso=${pj.sso} username=${pj.username || ''}`;
} catch (e) {
  iotSSOProbe = String(e);
}

const profile = mkdtempSync(join(tmpdir(), 'cca80-ui-'));
const proc = spawn(chrome, [
  '--headless=new', '--disable-gpu', '--no-sandbox', `--remote-debugging-port=${port}`,
  // 板端面板为局域网 HTTP；用该开关让无头 Chrome 把面板源视为安全上下文，以便验证 Service Worker。
  `--unsafely-treat-insecure-origin-as-secure=${new URL(base).origin}`,
  `--user-data-dir=${profile}`, '--window-size=1280,900', 'about:blank',
], { stdio: 'ignore' });

let wsUrl = null;
for (let i = 0; i < 40 && !wsUrl; i++) {
  try {
    const list = await fetch(`http://127.0.0.1:${port}/json/list`).then((r) => r.json());
    wsUrl = list.find((t) => t.type === 'page')?.webSocketDebuggerUrl;
  } catch {}
  if (!wsUrl) await sleep(250);
}
if (!wsUrl) { proc.kill(); throw new Error('chrome devtools not ready'); }

const ws = new WebSocket(wsUrl);
await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
let seq = 0; const pending = new Map(); const errors = []; const expectedAuthProbes = []; const expectedLegacyProbes = []; const netLog = []; const netReq = new Map();
let btMockDevices = null;
let setupMock = null;
ws.onmessage = (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) { const { res, rej } = pending.get(msg.id); pending.delete(msg.id); msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result); return; }
  if (msg.method === 'Fetch.requestPaused') {
    const url = msg.params.request?.url || '';
    if (btMockDevices && /\/api\/bluetooth\/devices(?:\?|$)/.test(url)) {
      const body = Buffer.from(JSON.stringify({ devices: btMockDevices }), 'utf8').toString('base64');
      void send('Fetch.fulfillRequest', {
        requestId: msg.params.requestId, responseCode: 200,
        responseHeaders: [{ name: 'Content-Type', value: 'application/json; charset=utf-8' }], body
      }).catch(() => {});
    } else if (setupMock && /\/api\/setup\/status(?:\?|$)/.test(url)) {
      const body = Buffer.from(JSON.stringify(setupMock), 'utf8').toString('base64');
      void send('Fetch.fulfillRequest', {
        requestId: msg.params.requestId, responseCode: 200,
        responseHeaders: [{ name: 'Content-Type', value: 'application/json; charset=utf-8' }], body
      }).catch(() => {});
    } else {
      void send('Fetch.continueRequest', { requestId: msg.params.requestId }).catch(() => {});
    }
    return;
  }
  if (msg.method === 'Network.requestWillBeSent' && /\/iot\/api\/(devices|auth\/me|events\/stream)/.test(msg.params.request?.url || '')) {
    const u = msg.params.request.url.replace(base, ''); netReq.set(msg.params.requestId, u);
    netLog.push(`+${u} id=${msg.params.requestId.slice(-6)}`);
  }
  if (msg.method === 'Network.responseReceived' && netReq.has(msg.params.requestId)) {
    netLog.push(`R ${netReq.get(msg.params.requestId)} ${msg.params.response?.status} id=${msg.params.requestId.slice(-6)}`);
  }
  if (msg.method === 'Network.loadingFinished' && netReq.has(msg.params.requestId)) {
    netLog.push(`F ${netReq.get(msg.params.requestId)} len=${msg.params.encodedDataLength} id=${msg.params.requestId.slice(-6)}`);
  }
  if (msg.method === 'Network.loadingFailed' && netReq.has(msg.params.requestId)) {
    netLog.push(`X ${netReq.get(msg.params.requestId)} ${msg.params.errorText} canceled=${msg.params.canceled} id=${msg.params.requestId.slice(-6)}`);
  }
  if (msg.method === 'Log.entryAdded' && ['error'].includes(msg.params.entry.level)) {
    const entry = msg.params.entry;
    const u = entry.url || '';
    // 登录页/退出后/会话恢复会探测 /api/auth/me 与 /iot/api/*，未登录 401 属预期鉴权探测。
    if (u.endsWith('/api/auth/me') && /401/.test(entry.text || '')) expectedAuthProbes.push(u);
    else if (u.includes('/iot/api/') && /401/.test(entry.text || '')) expectedAuthProbes.push(u);
    // 已登录浏览器 fetch 旧独立 IoT 静态路径会故意得到 404 JSON，属于本脚本的预期探测。
    else if (/\/iot\/(manifest\.webmanifest|sw\.js|styles\.css|favicon\.svg|index\.html|js\/.+)$/.test(u) && /404/.test(entry.text || '')) expectedLegacyProbes.push(u);
    else errors.push(`${entry.text || ''} ${u}`.trim());
  }
  if (msg.method === 'Runtime.exceptionThrown') errors.push(msg.params.exceptionDetails?.text || 'exception');
};
function send(method, params = {}) { return new Promise((res, rej) => { const id = ++seq; pending.set(id, { res, rej }); ws.send(JSON.stringify({ id, method, params })); }); }
async function evalJs(expression) {
  const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
  return r.result?.value;
}
async function waitFor(expression, timeoutMs = 14000, intervalMs = 300) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    await sleep(intervalMs);
    try { last = await evalJs(expression); } catch (e) { last = { ok: false, error: String(e) }; }
    if (last && last.ok) return last;
  }
  return last || { ok: false, missing: 'timeout' };
}
async function shot(name) {
  const s = await send('Page.captureScreenshot', { format: 'png' });
  writeFileSync(join(outDir, name), Buffer.from(s.data, 'base64'));
}

await send('Network.enable');
await send('Page.enable');
await send('Runtime.enable');
await send('Log.enable');
await send('Network.setCookie', { name: 'firerouter_session', value: login.token, url: base, httpOnly: true, sameSite: 'Strict' });

const results = [];
// 先在无 SW 的同源页预置旧版面板缓存，验证新 SW 激活后会删除 firerouter-panel-v1（不触碰 IoT 缓存）。
await send('Page.navigate', { url: base + '/healthz' });
await sleep(500);
const legacySeeded = await evalJs(`(async () => {
  try {
    const c = await caches.open('firerouter-panel-v1')
    await c.put('/legacy-probe', new Response('legacy'))
    return (await caches.keys()).includes('firerouter-panel-v1')
  } catch (e) { return String(e) }
})()`);

// 品牌静态资源、图标尺寸、manifest、首页 HTML 与 sw.js 源码断言（独立于浏览器渲染）。
let combinedBuiltText = '';
{
  const missing = [];
  const fetchOk = async (path) => {
    const r = await fetch(base + path);
    if (r.status !== 200) { missing.push(`${path}:${r.status}`); return null; }
    return r;
  };
  const svg = await fetchOk('/icons/firerouter-mark.svg');
  if (svg) {
    const t = await svg.text();
    const ct = svg.headers.get('content-type') || '';
    if (!t.includes('<svg') || !t.includes('viewBox="0 0 512 512"') || !t.includes('#fb923c') || !t.includes('#2dd4bf') || !ct.includes('svg')) {
      missing.push(`firerouter-mark.svg content/type:${ct}`);
    }
  }
  for (const [name, want] of [['icon-512.png', 512], ['icon-192.png', 192], ['icon-180.png', 180]]) {
    const r = await fetchOk('/icons/' + name);
    if (!r) continue;
    const buf = Buffer.from(await r.arrayBuffer());
    if (buf.length < 24 || buf.readUInt32BE(16) !== want || buf.readUInt32BE(20) !== want) {
      missing.push(`${name}:${buf.readUInt32BE(16)}x${buf.readUInt32BE(20)}`);
    }
  }
  const mfRes = await fetchOk('/manifest.webmanifest');
  let mf = null;
  if (mfRes) {
    try { mf = await mfRes.json(); } catch { missing.push('manifest json'); }
    if (mf) {
      if (mf.name !== 'firerouter' || mf.short_name !== 'firerouter' || !String(mf.description || '').includes('Armbian 设备管理控制台')) {
        missing.push(`manifest brand:${mf.name}/${mf.short_name}/${mf.description}`);
      }
      if (!(mf.icons || []).some((i) => i.src === '/icons/firerouter-mark.svg')) missing.push('manifest svg icon');
    }
  }
  const swRes = await fetchOk('/sw.js');
  if (swRes) {
    const swText = await swRes.text();
    if (!/const CACHE = 'firerouter-v1'/.test(swText)) missing.push('sw cache name');
    if (!swText.includes("p === '/iot'") || !swText.includes("p.startsWith('/iot/')")) missing.push('sw iot exclusion');
    if (!swText.includes("LEGACY_PANEL_CACHES = ['firerouter-panel-']")) missing.push('sw legacy cache cleanup');
  }
  const htmlRes = await fetchOk('/login');
  if (htmlRes) {
    const html = await htmlRes.text();
    combinedBuiltText = html;
    if (!html.includes('<title>firerouter · Armbian 设备管理控制台</title>')) missing.push('html title');
    if (!html.includes('content="firerouter · Armbian 设备管理控制台"')) missing.push('html description');
    if (!html.includes('rel="icon" type="image/svg+xml" href="/icons/firerouter-mark.svg"')) missing.push('html svg favicon');
    if (!html.includes('rel="apple-touch-icon" href="/icons/icon-180.png"')) missing.push('html apple-touch-icon');
    const assets = [...html.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map((m) => m[1]);
    for (const a of assets) {
      const r = await fetchOk(a);
      if (r) combinedBuiltText += '\n' + await r.text();
    }
    if (!combinedBuiltText.includes(NEW_BRAND)) missing.push('bundle missing firerouterIoT');
    if (combinedBuiltText.includes(OLD_BRAND)) missing.push('bundle contains CC-A80 IoT');
  }
  results.push({
    path: '品牌资源 / manifest / sw.js / 构建产物品牌',
    ok: missing.length === 0,
    missing,
    textLen: combinedBuiltText.length,
    sample: `manifest=${mf?.name}/${mf?.short_name} icons=${(mf?.icons || []).length} legacyCacheSeeded=${legacySeeded} newBrand=${combinedBuiltText.includes(NEW_BRAND)} oldBrand=${combinedBuiltText.includes(OLD_BRAND)}`
  });
  const legacyMf = await fetch(base + '/iot/manifest.webmanifest', { redirect: 'manual' });
  const legacyMfText = await legacyMf.text();
  let legacyMfJson = null;
  try { legacyMfJson = JSON.parse(legacyMfText); } catch {}
  const legacyMfOk = legacyMf.status === 404
    && (legacyMf.headers.get('content-type') || '').includes('application/json')
    && (legacyMf.headers.get('cache-control') || '').includes('no-store')
    && legacyMfJson?.error?.code === 'not_found' && !legacyMfText.includes('<div id="app"');
  results.push({
    path: '旧 /iot/manifest.webmanifest → 404 JSON not_found（不返回 HTML；面板 /manifest.webmanifest 仍 200 JSON）',
    ok: legacyMfOk,
    missing: legacyMfOk ? [] : [`status=${legacyMf.status} ct=${legacyMf.headers.get('content-type') || ''} cc=${legacyMf.headers.get('cache-control') || ''} code=${legacyMfJson?.error?.code || ''}`],
    textLen: legacyMfText.length,
    sample: `status=${legacyMf.status} ct=${legacyMf.headers.get('content-type') || ''} code=${legacyMfJson?.error?.code || ''} panelManifest=${mf?.name || ''}`
  });
}

// 1) firerouter 原有页面回归（9 个页面：桌面 + 系统/网络/蓝牙/NatHub/代理/站点/音乐）。
let homeBrandUi = null;
let homeIotUi = null;
let networkUi = null;
let bluetoothUi = null;
let bluetoothMobileUi = null;
for (const [path, expect, pageTitle] of [
  ['/', ['firerouter', 'Armbian 设备管理控制台', 'firerouter 设备总览', '系统', '网络', '蓝牙', 'NatHub', '代理', '个人站点', '音乐', NEW_BRAND], '磁贴桌面'],
  ['/system', ['系统状态', '内存', '服务'], '系统状态'],
  ['/setup', ['初始化向导', '管理员密码', '连接 WiFi', '完成', 'WiFi 状态（wlan0）', '当前 SSID', '连接并验证 WiFi', '扫描周边 WiFi'], '初始化向导'],
  ['/network', ['WiFi', '管理 IP（br0 主地址）', '192.168.1.253/24', '保存管理 IP（待确认）', 'br0 额外静态 IP', '不能与当前管理 IP', '最多 4 个'], '网络与 WiFi'],
  ['/bluetooth', ['蓝牙', '控制器状态', '配对 / 连接 / 断开 / 移除配对', '自动信任', 'bluetoothctl', '交互配对', '操作'], '蓝牙'],
  ['/nathub', ['NatHub'], 'NatHub'],
  ['/proxy', ['运行状态与核心检测', '订阅导入', '节点列表', '路由与核心设置', '分流规则', '配置生成与预览', '暂无订阅', '暂无节点', '暂无分流规则', 'sing-box', 'xray'], '代理管理'],
  ['/site', ['个人站点', 'welcome'], '个人站点'],
  ['/music', ['音乐', '自建电台', '新建电台', '上传音乐', '拖拽', '上传音乐到本地曲库', '公网电台代理'], '音乐'],
]) {
  if (path === '/bluetooth') {
    // 用 CDP Fetch 拦截 GET /api/bluetooth/devices，返回三种状态 mock 设备，验证操作按钮渲染；不执行真实配对。
    btMockDevices = [
      { mac: '66:77:88:99:AA:01', name: 'Mock Speaker', paired: false, connected: false },
      { mac: '66:77:88:99:AA:02', name: 'Mock Headset', paired: true, connected: false },
      { mac: '66:77:88:99:AA:03', name: 'Mock Keyboard', paired: true, connected: true }
    ];
    await send('Fetch.enable', { patterns: [{ urlPattern: '*://*/api/bluetooth/devices*', requestStage: 'Request' }] });
  }
  let text = '';
  let docTitle = '';
  for (let attempt = 0; attempt < 2; attempt++) {
    if (attempt > 0) {
      await sleep(500);
      await send('Page.navigate', { url: base + path });
    } else {
      await send('Page.navigate', { url: base + path });
    }
    const deadline = Date.now() + 9000;
    while (Date.now() < deadline) {
      await sleep(350);
      text = await evalJs('document.body ? document.body.innerText : ""');
      docTitle = await evalJs('document.title');
      if (expect.every((k) => text.includes(k)) && docTitle === `firerouter · ${pageTitle}`) break;
    }
    await sleep(250);
    text = await evalJs('document.body ? document.body.innerText : ""');
    docTitle = await evalJs('document.title');
    if (expect.every((k) => text.includes(k)) && docTitle === `firerouter · ${pageTitle}`) break;
  }
  const missing = expect.filter((k) => !text.includes(k));
  if (docTitle !== `firerouter · ${pageTitle}`) missing.push(`title=${docTitle}`);
  if (text.includes(OLD_BRAND)) missing.push('oldBrand in body');
  results.push({ path, ok: missing.length === 0, missing, textLen: text.length, sample: `title="${docTitle}" ` + text.replace(/\s+/g, ' ').slice(0, 140) });
  if (path === '/setup') {
    // 用 CDP Fetch 仅拦截 GET /api/setup/status，模拟首启无 WiFi 配置，验证向导第 1 步与第 2 步渲染及 390px 无溢出；不执行真实 WiFi 连接。
    setupMock = {
      ok: true, helper_available: true, wifi_configured: false, wifi_connected: false,
      setup_required: true, setup_completed: false, setup_dhcp_active: true, relayd_active: false,
      wifi_required: true, network_ready: false, profile_id: 'cubieboard4', profile_display_name: 'CC-A80 (Cubieboard4)',
      ssid: '', wifi_ip: '', management_ip: '192.168.1.253', management_cidr: '192.168.1.253/24'
    };
    let setupUi = null;
    try {
      await send('Fetch.enable', { patterns: [{ urlPattern: '*://*/api/setup/status*', requestStage: 'Request' }] });
      await send('Page.navigate', { url: base + '/setup' });
      await waitFor(`(() => !!document.querySelector('[data-setup-step="password"]'))()`, 9000);
      await sleep(250);
      const step1 = await evalJs(`(() => {
        const txt = document.body ? document.body.innerText : '';
        const btn = document.querySelector('[data-setup-pwd-skip]');
        return {
          hasStep1: !!document.querySelector('[data-setup-step="password"]'),
          skipBtn: !!btn && btn.innerText.includes('跳过'),
          defaultHint: txt.includes('firerouter-admin'),
          guide: txt.includes('首次使用只需三步'),
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1
        };
      })()`);
      await evalJs(`document.querySelector('[data-setup-pwd-skip]')?.click()`);
      await sleep(350);
      const step2 = await evalJs(`(() => {
        const txt = document.body ? document.body.innerText : '';
        const connect = document.querySelector('[data-setup-connect]');
        const scan = document.querySelector('[data-setup-scan]');
        return {
          hasWifi: !!document.querySelector('[data-setup-step="wifi"]'),
          connectBtn: !!connect && connect.innerText.includes('连接并验证 WiFi'),
          scanBtn: !!scan,
          setupDhcp: txt.includes('首启向导模式') && txt.includes('192.168.1.200') && txt.includes('192.168.1.240'),
          dhcpBadge: Array.from(document.querySelectorAll('.badge')).some((b) => { const t = (b.innerText || '').replace(/\s+/g, ''); return t.includes('运行中') && t.includes('192.168.1.200') && t.includes('192.168.1.240'); }),
          step2Active: !!document.querySelector('[data-setup-step-tab="2"].active'),
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
          vw: window.innerWidth, sw: document.documentElement.scrollWidth
        };
      })()`);
      await shot('ui-setup.png');
      await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
      await sleep(350);
      const mobile = await evalJs(`(() => ({
        vw: window.innerWidth, sw: document.documentElement.scrollWidth,
        overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
        hasWifi: !!document.querySelector('[data-setup-step="wifi"]')
      }))()`);
      setupUi = { step1, step2, mobile };
      const ok = step1.hasStep1 && step1.skipBtn && step1.defaultHint && step1.guide && !step1.overflow
        && step2.hasWifi && step2.connectBtn && step2.scanBtn && step2.setupDhcp && step2.dhcpBadge && step2.step2Active && !step2.overflow
        && mobile.hasWifi && !mobile.overflow;
      const missing = [];
      if (!step1.hasStep1) missing.push('step1 missing');
      if (!step1.skipBtn) missing.push('skip btn');
      if (!step1.defaultHint) missing.push('default password hint');
      if (!step1.guide) missing.push('guide intro');
      if (step1.overflow) missing.push('step1 overflow');
      if (!step2.hasWifi) missing.push('wifi step missing');
      if (!step2.connectBtn) missing.push('connect btn');
      if (!step2.scanBtn) missing.push('scan btn');
      if (!step2.setupDhcp || !step2.dhcpBadge) missing.push('setup dhcp hint/badge');
      if (!step2.step2Active) missing.push('step2 not active');
      if (step2.overflow) missing.push(`step2 overflow ${step2.vw}/${step2.sw}`);
      if (!mobile.hasWifi || mobile.overflow) missing.push(`mobile ${JSON.stringify(mobile)}`);
      results.push({
        path: '/setup 首启向导（mock setup-status 无 WiFi：第 1 步改密可跳过 → 第 2 步 WiFi 扫描/连接表单/首启 DHCP 提示；桌面与 390px 不溢出）',
        ok, missing, textLen: 2,
        sample: `step1=${JSON.stringify(step1)} step2=${JSON.stringify(step2)} mobile=${JSON.stringify(mobile)}`
      });
    } finally {
      await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
      await send('Fetch.disable').catch(() => {});
      setupMock = null;
    }
  }
  if (path === '/network') {
    networkUi = await evalJs(`(() => {
      const txt = document.body ? document.body.innerText : '';
      const card = document.querySelector('[data-mgmt-card]');
      const input = document.querySelector('[data-mgmt-input]');
      const btn = document.querySelector('[data-mgmt-save]');
      const extra = document.querySelector('[data-extra-input]');
      return {
        hasCard: !!card,
        title: card && card.querySelector('.card-title') ? card.querySelector('.card-title').innerText.trim() : '',
        inputVal: input ? input.value : '',
        hasBtn: !!btn && btn.innerText.includes('保存管理 IP（待确认）'),
        extraVal: extra ? extra.value : '',
        oldHintPresent: txt.includes('受保护不可填写') || txt.includes('管理地址 192.168.1.253 受保护'),
        newExtraHint: txt.includes('不能与当前管理 IP') && txt.includes('最多 4 个'),
        protectedText: txt.includes('relayd 伪桥规则仍不直接修改') && txt.includes('两阶段待确认') && txt.includes('自动回滚'),
        textLen: txt.length
      };
    })()`);
    await shot('ui-network.png');
  }
  if (path === '/bluetooth') {
    try {
      bluetoothUi = await evalJs(`(() => {
        const txt = document.body ? document.body.innerText : '';
        const rows = Array.from(document.querySelectorAll('.bt-device-table tbody tr'));
        const rowInfo = rows.map((tr) => {
          const bs = Array.from(tr.querySelectorAll('button'));
          return {
            mac: (tr.querySelector('td.mono')?.innerText || '').trim(),
            buttons: bs.map((b) => b.innerText.trim()),
            disabled: bs.map((b) => !!b.disabled)
          };
        });
        const wrap = document.querySelector('.bt-table-wrap');
        return {
          rows: rowInfo,
          hint: txt.includes('配对 / 连接 / 断开 / 移除配对') && txt.includes('配对成功后会自动信任设备') && txt.includes('bluetoothctl') && txt.includes('交互配对'),
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
          vw: window.innerWidth, sw: document.documentElement.scrollWidth,
          tableWrapMax: wrap ? Math.round(wrap.getBoundingClientRect().right) : null
        };
      })()`);
      const rows = bluetoothUi?.rows || [];
      const hasPair = rows.some((r) => r.buttons.length === 1 && r.buttons[0] === '配对' && r.disabled.every((x) => !x));
      const hasConnect = rows.some((r) => r.buttons.includes('连接') && r.buttons.includes('移除配对'));
      const hasDisconnect = rows.some((r) => r.buttons.includes('断开') && r.buttons.includes('移除配对'));
      const btOk = rows.length === 3 && hasPair && hasConnect && hasDisconnect && !!bluetoothUi?.hint && !bluetoothUi?.overflow;
      const missing = [];
      if (rows.length !== 3) missing.push(`rows=${rows.length}`);
      if (!hasPair) missing.push('pair button missing/disabled');
      if (!hasConnect) missing.push('connect+remove buttons missing');
      if (!hasDisconnect) missing.push('disconnect+remove buttons missing');
      if (!bluetoothUi?.hint) missing.push('hint text missing');
      if (bluetoothUi?.overflow) missing.push(`overflow vw=${bluetoothUi.vw} sw=${bluetoothUi.sw}`);
      results.push({
        path: '/bluetooth 设备操作列（mock 三态设备：配对 / 连接 / 移除配对 / 断开；说明文案；按钮启用）',
        ok: btOk,
        missing,
        textLen: rows.length,
        sample: `rows=${JSON.stringify(rows)} hint=${bluetoothUi?.hint} w=${bluetoothUi?.vw}/${bluetoothUi?.sw}`
      });
      // 390px 移动端：表格内部可横向滚动，但页面本身不横向溢出。
      await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
      await sleep(350);
      bluetoothMobileUi = await evalJs(`(() => {
        const wrap = document.querySelector('.bt-table-wrap');
        const r = wrap ? wrap.getBoundingClientRect() : null;
        return {
          vw: window.innerWidth, sw: document.documentElement.scrollWidth,
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
          wrapRight: r ? Math.round(r.right) : null, wrapWidth: r ? Math.round(r.width) : 0,
          wrapScrollWidth: wrap ? wrap.scrollWidth : 0, rows: document.querySelectorAll('.bt-device-table tbody tr').length
        };
      })()`);
      const btMobOk = !!bluetoothMobileUi && !bluetoothMobileUi.overflow && bluetoothMobileUi.rows === 3
        && bluetoothMobileUi.wrapWidth > 0 && bluetoothMobileUi.wrapRight <= bluetoothMobileUi.vw + 1;
      results.push({
        path: '/bluetooth (mobile 390px，设备表操作列不溢出页面)',
        ok: btMobOk,
        missing: btMobOk ? [] : [JSON.stringify(bluetoothMobileUi)],
        textLen: bluetoothMobileUi?.rows || 0,
        sample: btMobOk ? `vw=${bluetoothMobileUi.vw} sw=${bluetoothMobileUi.sw} wrap=${bluetoothMobileUi.wrapWidth} scroll=${bluetoothMobileUi.wrapScrollWidth}` : String(bluetoothMobileUi)
      });
      await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
      await sleep(150);
    } finally {
      await send('Fetch.disable').catch(() => {});
      btMockDevices = null;
    }
  }
  if (path === '/') {
    await sleep(250);
    homeBrandUi = await evalJs(`(() => {
      const brand = document.querySelector('.sidebar .brand');
      const img = brand ? brand.querySelector('img.brand-logo') : null;
      const nameEl = brand ? brand.querySelector('.brand-name') : null;
      const subEl = brand ? brand.querySelector('.brand-sub') : null;
      const sidebar = document.querySelector('.sidebar');
      const sr = sidebar ? sidebar.getBoundingClientRect() : null;
      const br = brand ? brand.getBoundingClientRect() : null;
      const ir = img ? img.getBoundingClientRect() : null;
      const nr = nameEl ? nameEl.getBoundingClientRect() : null;
      const sur = subEl ? subEl.getBoundingClientRect() : null;
      const txt = document.body ? document.body.innerText : '';
      return {
        hasImg: !!img,
        src: img ? img.getAttribute('src') : '',
        imgOk: !!img && img.getAttribute('src') === '/icons/firerouter-mark.svg' && img.complete && img.naturalWidth > 0,
        imgW: ir ? Math.round(ir.width) : 0, imgH: ir ? Math.round(ir.height) : 0,
        name: nameEl ? nameEl.innerText.trim() : '',
        sub: subEl ? subEl.innerText.trim() : '',
        subClipped: subEl ? subEl.scrollWidth > subEl.clientWidth + 1 : true,
        brandOverflow: brand ? brand.scrollWidth > brand.clientWidth + 1 : true,
        sidebarW: sr ? Math.round(sr.width) : 0,
        rightOk: !!(sr && br && ir && nr && sur && ir.right <= sr.right + 1 && nr.right <= sr.right + 1 && sur.right <= sr.right + 1),
        oldBrandAbsent: !txt.includes('A8') && !txt.includes('CC-A80 面板') && !txt.includes(${JSON.stringify(OLD_BRAND)}),
        newBrandPresent: txt.includes(${JSON.stringify(NEW_BRAND)}),
        title: document.title,
        sample: txt.replace(/\\s+/g, ' ').slice(0, 80)
      };
    })()`);
    // 首页正文/磁贴先出现，IoT 磁贴的健康状态由同源 /iot/api/healthz 异步填充，轮询等待其完成。
    for (let i = 0; i < 30; i++) {
      homeIotUi = await evalJs(`(() => {
        const tile = document.querySelector('a.tile[data-iot-tile], a.tile[href="/iot/devices"]');
        const group = document.querySelector('.nav-group');
        const groupTitle = group ? (group.querySelector('.nav-group-name')?.innerText || '').trim() : '';
        const links = group ? Array.from(group.querySelectorAll('a')) : [];
        const txt = document.body ? document.body.innerText : '';
        return {
          tile: !!tile,
          tileHref: tile ? tile.getAttribute('href') : '',
          tileTitle: tile ? (tile.querySelector('.tile-title')?.innerText || '').trim() : '',
          tileDesc: tile ? (tile.querySelector('.tile-desc')?.innerText || '').trim() : '',
          tileText: tile ? tile.innerText.replace(/\\s+/g, ' ').trim() : '',
          groupTitle,
          nav: links.map((a) => ({ href: a.getAttribute('href'), text: a.innerText.replace(/\\s+/g, ' ').trim() })),
          oldTileLinks: document.querySelectorAll('a[href="/iot/"]').length,
          oldBrand: txt.includes(${JSON.stringify(OLD_BRAND)}),
          newBrand: txt.includes(${JSON.stringify(NEW_BRAND)})
        };
      })()`);
      if (homeIotUi && homeIotUi.tile && homeIotUi.tileText.includes('运行中') && !homeIotUi.tileText.includes('版本 —')) break;
      await sleep(250);
    }
    await shot('ui-dashboard.png');
  }
}
{
  const b = homeBrandUi;
  const ok = !!b && b.imgOk && b.imgW === 34 && b.imgH === 34
    && b.name === 'firerouter' && b.sub === 'Armbian 设备管理控制台'
    && !b.subClipped && !b.brandOverflow && b.rightOk && b.sidebarW === 232
    && b.oldBrandAbsent && b.newBrandPresent && b.title === 'firerouter · 磁贴桌面';
  const missing = [];
  if (!b) missing.push('no-data');
  else {
    if (!b.imgOk || b.imgW !== 34 || b.imgH !== 34) missing.push(`logo:${b.src}:${b.imgW}x${b.imgH}`);
    if (b.name !== 'firerouter') missing.push(`name:${b.name}`);
    if (b.sub !== 'Armbian 设备管理控制台') missing.push(`sub:${b.sub}`);
    if (b.subClipped || b.brandOverflow || !b.rightOk) missing.push(`overflow:sub=${b.subClipped},brand=${b.brandOverflow},right=${b.rightOk}`);
    if (b.sidebarW !== 232) missing.push(`sidebarW=${b.sidebarW}`);
    if (!b.oldBrandAbsent) missing.push('old brand present');
    if (!b.newBrandPresent) missing.push('new brand missing');
    if (b.title !== 'firerouter · 磁贴桌面') missing.push(`title=${b.title}`);
  }
  results.push({
    path: '/ (firerouter 品牌与 232px 侧栏 / firerouterIoT 标识)',
    ok,
    missing,
    textLen: b?.sidebarW || 0,
    sample: b ? `logo=${b.src} ${b.imgW}x${b.imgH} name="${b.name}" sub="${b.sub}" sidebar=${b.sidebarW} subClipped=${b.subClipped} oldAbsent=${b.oldBrandAbsent} newPresent=${b.newBrandPresent} title="${b.title}"` : 'no data'
  });
}
{
  const n = networkUi;
  const missing = [];
  if (!n) missing.push('no-network-data');
  else {
    if (!n.hasCard || n.title !== '管理 IP（br0 主地址）') missing.push(`mgmtCard:${n.title}`);
    if (n.inputVal !== '192.168.1.253/24') missing.push(`mgmtInput:${n.inputVal}`);
    if (!n.hasBtn) missing.push('mgmtSaveBtn');
    if (n.extraVal !== '') missing.push(`extraInitial:${n.extraVal}`);
    if (n.oldHintPresent) missing.push('old protected-unfillable hint still present');
    if (!n.newExtraHint) missing.push('new extra hint missing');
    if (!n.protectedText) missing.push('protected text not updated');
  }
  results.push({
    path: '/network 管理 IP 配置卡与额外 IP 通用提示',
    ok: missing.length === 0,
    missing,
    textLen: n?.textLen || 0,
    sample: n ? `title="${n.title}" input="${n.inputVal}" extra="${n.extraVal}" btn=${n.hasBtn} oldHint=${n.oldHintPresent}` : 'no data'
  });
}
{
  const it = homeIotUi;
  const wantNav = [['/iot/devices', '设备'], ['/iot/rules', '规则'], ['/iot/logs', '日志'], ['/iot/settings', '设置'], ['/iot/system', '系统']];
  const navOk = !!it && it.nav.length === wantNav.length && wantNav.every(([href, label], i) => it.nav[i].href === href && it.nav[i].text.includes(label));
  const ok = !!it && it.tile && it.tileHref === '/iot/devices'
    && it.tileTitle === NEW_BRAND
    && it.tileDesc.includes('设备') && it.tileDesc.includes('规则') && it.tileDesc.includes('日志') && it.tileDesc.includes('设置') && it.tileDesc.includes('系统') && it.tileDesc.includes('已整合进 firerouter')
    && it.tileText.includes('运行中') && !it.tileText.includes('版本 —')
    && it.groupTitle === NEW_BRAND && navOk
    && it.oldTileLinks === 0 && !it.oldBrand && it.newBrand;
  const missing = [];
  if (!it) missing.push('no-data');
  else {
    if (!it.tile || it.tileHref !== '/iot/devices') missing.push(`tile=${it.tile}/${it.tileHref}`);
    if (it.tileTitle !== NEW_BRAND) missing.push(`tileTitle=${it.tileTitle}`);
    if (!(it.tileDesc.includes('设备') && it.tileDesc.includes('规则') && it.tileDesc.includes('日志') && it.tileDesc.includes('设置') && it.tileDesc.includes('系统') && it.tileDesc.includes('已整合进 firerouter'))) missing.push(`tileDesc=${it.tileDesc}`);
    if (!it.tileText.includes('运行中') || it.tileText.includes('版本 —')) missing.push(`tileStatus="${it.tileText}"`);
    if (it.groupTitle !== NEW_BRAND) missing.push(`groupTitle=${it.groupTitle}`);
    if (!navOk) missing.push('nav=' + JSON.stringify(it.nav));
    if (it.oldTileLinks !== 0) missing.push(`oldTileLinks=${it.oldTileLinks}`);
    if (it.oldBrand) missing.push('oldBrand in body');
    if (!it.newBrand) missing.push('newBrand missing');
  }
  results.push({
    path: '/ (firerouterIoT 磁贴: 标题/desc/状态 + 侧栏分组 5 入口)',
    ok,
    missing,
    textLen: it?.nav?.length || 0,
    sample: it ? `tileTitle="${it.tileTitle}" desc="${it.tileDesc}" group="${it.groupTitle}" nav=${JSON.stringify(it.nav)} oldTileLinks=${it.oldTileLinks}` : 'no data'
  });
}

// 2) 面板 Service Worker：新缓存 firerouter-v1 接管、旧 firerouter-panel-v1 被清理、静态资源入缓存、/iot 直通且不被缓存。
{
  let ready = false;
  for (let i = 0; i < 30 && !ready; i++) {
    await sleep(250);
    ready = await evalJs(`Promise.race([
      navigator.serviceWorker.ready.then(() => true),
      new Promise((r) => setTimeout(() => r(false), 800))
    ])`);
  }
  await send('Page.reload');
  await sleep(2000);
  let sw = null;
  for (let i = 0; i < 20; i++) {
    sw = await evalJs(`(async () => {
      const reg = await navigator.serviceWorker.ready
      let iotStatus = 0, iotUrl = '', iotApiStatus = 0
      try {
        const r = await fetch('/iot/', { credentials: 'same-origin' })
        iotStatus = r.status
        iotUrl = new URL(r.url).pathname
      } catch {}
      try { iotApiStatus = (await fetch('/iot/api/healthz', { credentials: 'same-origin' })).status } catch {}
      await new Promise((r) => setTimeout(r, 300))
      const keys = await caches.keys()
      const cache = await caches.open('firerouter-v1')
      const reqs = await cache.keys()
      const paths = reqs.map((r) => new URL(r.url).pathname)
      return {
        controller: !!navigator.serviceWorker.controller,
        script: reg.active ? reg.active.scriptURL : '',
        keys,
        hasRoot: paths.includes('/'),
        assets: paths.filter((p) => p.startsWith('/assets/')).length,
        logoCached: paths.includes('/icons/firerouter-mark.svg'),
        iotCached: paths.filter((p) => p === '/iot' || p.startsWith('/iot/')),
        iotStatus, iotUrl, iotApiStatus
      }
    })()`);
    if (sw && sw.hasRoot && sw.assets > 0) break;
    await sleep(300);
  }
  const ok = !!sw && sw.controller && sw.script.endsWith('/sw.js')
    && sw.keys.includes('firerouter-v1') && !sw.keys.includes('firerouter-panel-v1')
    && sw.hasRoot && sw.assets > 0 && sw.iotCached.length === 0
    && sw.iotStatus === 200 && sw.iotUrl === '/iot/devices' && sw.iotApiStatus === 200;
  results.push({
    path: 'SW 缓存 firerouter-v1 / 旧缓存清理 / 排除 /iot（/iot/ 302 → /iot/devices）',
    ok,
    missing: ok ? [] : [JSON.stringify(sw)],
    textLen: sw?.assets || 0,
    sample: sw ? `controller=${sw.controller} script=${sw.script} keys=${JSON.stringify(sw.keys)} root=${sw.hasRoot} assets=${sw.assets} logo=${sw.logoCached} iotCached=${JSON.stringify(sw.iotCached)} /iot=${sw.iotStatus}→${sw.iotUrl} /iot/api=${sw.iotApiStatus}` : 'no data'
  });
}

// 3) 从首页点击 firerouterIoT 磁贴：必须由 Vue Router 在面板壳内进入 /iot/devices，无整页跳转、无独立 IoT 页面。
{
  await send('Page.navigate', { url: base + '/' });
  await waitFor(`(() => !!document.querySelector('a.tile[data-iot-tile], a.tile[href="/iot/devices"]'))()`, 10000);
  const clicked = await evalJs(`(() => {
    const a = document.querySelector('a.tile[data-iot-tile], a.tile[href="/iot/devices"]');
    if (!a) return false;
    window.__spaMarker = 'm' + Math.random();
    a.click();
    return true;
  })()`);
  const devices = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const path = location.pathname;
    const title = document.title;
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    const groupTitle = (document.querySelector('.nav-group-name')?.innerText || '').trim();
    const navLinks = Array.from(document.querySelectorAll('.nav-group a'));
    const cards = document.querySelectorAll('.iot-embed .device-card').length;
    const oldBrand = text.includes(${JSON.stringify(OLD_BRAND)});
    const oldIndependent = !!document.querySelector('.iot-shell, .iot-header, #iot-login-form') || text.includes('CC-A80 IoT Gateway');
    const ok = path === '/iot/devices' && title === 'firerouter · firerouterIoT 设备' && shell && groupTitle === ${JSON.stringify(NEW_BRAND)}
      && navLinks.length === 5 && cards > 0 && text.includes('MQTT / BLE 设备列表') && !oldBrand && !oldIndependent
      && window.__spaMarker && window.__spaMarker.startsWith('m');
    return {
      ok, path, title, shell, groupTitle, navCount: navLinks.length, cards, oldBrand, oldIndependent,
      marker: window.__spaMarker || '', textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160)
    };
  })()`, 16000);
  await sleep(300);
  results.push({
    path: '点击 firerouterIoT 磁贴 → SPA /iot/devices（firerouter 壳内、设备列表加载）',
    ok: !!clicked && !!devices?.ok,
    missing: devices?.ok ? [] : [JSON.stringify(devices)],
    textLen: devices?.textLen || 0,
    sample: `clicked=${clicked} marker=${devices?.marker} path=${devices?.path || '?'} title="${devices?.title || ''}" cards=${devices?.cards} nav=${devices?.navCount} oldBrand=${devices?.oldBrand} ${devices?.sample || ''}`
  });
  await shot('ui-iot-devices.png');
}

// 4) 设备详情（只读现有首个设备，点击卡片进入）：同一壳、无旧品牌。
{
  const clicked = await evalJs(`(() => {
    const c = document.querySelector('.iot-embed .device-card');
    if (!c) return false;
    c.click();
    return true;
  })()`);
  const detail = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const path = location.pathname;
    const title = document.title;
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    const back = Array.from(document.querySelectorAll('.iot-embed button')).some((b) => b.innerText.trim() === '返回');
    const oldBrand = text.includes(${JSON.stringify(OLD_BRAND)});
    const ok = path.startsWith('/iot/devices/') && path !== '/iot/devices' && title === 'firerouter · firerouterIoT 设备详情'
      && shell && !!document.querySelector('.iot-embed') && back && text.includes('协议') && !oldBrand;
    return { ok, path, title, shell, back, oldBrand, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160) };
  })()`, 16000);
  await sleep(250);
  results.push({
    path: '设备详情（只读首个设备卡片 → /iot/devices/:id，firerouter 壳内）',
    ok: !!clicked && !!detail?.ok,
    missing: detail?.ok ? [] : [JSON.stringify(detail)],
    textLen: detail?.textLen || 0,
    sample: `clicked=${clicked} path=${detail?.path || '?'} title="${detail?.title || ''}" shell=${detail?.shell} back=${detail?.back} oldBrand=${detail?.oldBrand} ${detail?.sample || ''}`
  });
}

// 5) 侧栏进入规则页；新建测试规则 → 编辑 → 删除（测后恢复原状，不触碰已有规则/设备）。
let createdRuleId = '';
async function cleanupTestRule() {
  try {
    const list = await fetch(base + '/iot/api/rules', { headers: { Cookie: panelCookie } }).then((r) => r.json());
    const mine = (list.items || []).filter((r) => r.name === RULE_NAME);
    for (const r of mine) {
      await fetch(base + '/iot/api/rules/' + encodeURIComponent(r.id), { method: 'DELETE', headers: { Cookie: panelCookie, 'X-CSRF': '1' } });
    }
    return mine.length;
  } catch { return 0; }
}
{
  let baselineCount = null;
  try {
    const baseList = await fetch(base + '/iot/api/rules', { headers: { Cookie: panelCookie } }).then((r) => r.json());
    baselineCount = (baseList.items || []).length;

    const navOk = await evalJs(`(() => {
      const a = document.querySelector('.nav-group a[href="/iot/rules"]');
      if (!a) return false;
      a.click();
      return true;
    })()`);
    const list = await waitFor(`(() => {
      const text = document.body ? document.body.innerText : '';
      const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
      const ok = location.pathname === '/iot/rules' && document.title === 'firerouter · firerouterIoT 规则'
        && shell && text.includes('规则与自动化') && text.includes('新建规则') && !text.includes(${JSON.stringify(OLD_BRAND)});
      return { ok, path: location.pathname, title: document.title, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160) };
    })()`, 12000);
    await sleep(250);
    await shot('ui-iot-rules.png');
    results.push({
      path: '侧栏规则入口 → /iot/rules（firerouterIoT 规则页）',
      ok: !!navOk && !!list?.ok,
      missing: list?.ok ? [] : [JSON.stringify(list)],
      textLen: list?.textLen || 0,
      sample: `path=${list?.path || '?'} title="${list?.title || ''}" ${list?.sample || ''}`
    });

    // 新建规则：schedule 触发（无需绑定真实设备），创建测试规则。
    const newClicked = await evalJs(`(() => {
      const b = Array.from(document.querySelectorAll('.iot-embed button')).find((x) => x.innerText.trim() === '新建规则');
      if (!b) return false;
      b.click();
      return true;
    })()`);
    const editorNew = await waitFor(`(() => {
      const text = document.body ? document.body.innerText : '';
      const root = document.querySelector('.iot-embed');
      const ok = location.pathname === '/iot/rules/new' && document.title === 'firerouter · firerouterIoT 新建规则'
        && !!root && text.includes('新建规则') && text.includes('基本信息') && text.includes('触发条件') && text.includes('动作序列（按顺序执行）')
        && text.includes('创建规则') && !text.includes(${JSON.stringify(OLD_BRAND)});
      return { ok, path: location.pathname, title: document.title, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160) };
    })()`, 12000);
    results.push({
      path: '新建规则页 → /iot/rules/new（firerouterIoT 新建规则）',
      ok: !!newClicked && !!editorNew?.ok,
      missing: editorNew?.ok ? [] : [JSON.stringify(editorNew)],
      textLen: editorNew?.textLen || 0,
      sample: `path=${editorNew?.path || '?'} title="${editorNew?.title || ''}" ${editorNew?.sample || ''}`
    });

    const filled = editorNew?.ok ? await evalJs(`(() => {
      const root = document.querySelector('.iot-embed');
      const field = (prefix) => Array.from(root.querySelectorAll('.form-group')).find((g) => (g.querySelector('label')?.innerText || '').trim().startsWith(prefix));
      const setInput = (el, val) => {
        const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
        setter.call(el, val);
        el.dispatchEvent(new Event('input', { bubbles: true }));
      };
      const nameG = field('名称');
      const descG = field('描述');
      const trigG = field('触发类型');
      if (!nameG || !descG || !trigG) return { ok: false, missing: 'fields' };
      const nameI = nameG.querySelector('input');
      const descI = descG.querySelector('input');
      const trigSel = trigG.querySelector('select');
      setInput(nameI, ${JSON.stringify(RULE_NAME)});
      setInput(descI, 'ui-smoke temporary rule');
      trigSel.value = 'schedule';
      trigSel.dispatchEvent(new Event('change', { bubbles: true }));
      return { ok: nameI.value === ${JSON.stringify(RULE_NAME)} && trigSel.value === 'schedule', name: nameI.value, trig: trigSel.value };
    })()`) : { ok: false };
    await sleep(300);
    const schedShown = await evalJs(`document.body ? document.body.innerText.includes('每 N 秒（≥5）') : false`);
    // 规则后端要求至少一个动作；使用不触碰设备的 delay 动作（默认 1 秒）。
    const actionAdded = filled?.ok && schedShown ? await evalJs(`(() => {
      const root = document.querySelector('.iot-embed');
      const add = Array.from(root.querySelectorAll('button')).find((x) => x.innerText.trim() === '添加动作');
      if (!add) return { ok: false, missing: 'add-action' };
      add.click();
      const row = root.querySelector('.action-row');
      const sel = row ? row.querySelector('select') : null;
      if (!sel) return { ok: false, missing: 'action-select' };
      sel.value = 'delay';
      sel.dispatchEvent(new Event('change', { bubbles: true }));
      return { ok: sel.value === 'delay', row: !!row };
    })()`) : { ok: false };
    await sleep(300);
    const delayShown = await evalJs(`document.body ? document.body.innerText.includes('延时秒（1..300）') : false`);
    const created = filled?.ok && schedShown && actionAdded?.ok && delayShown ? await evalJs(`(() => {
      const b = Array.from(document.querySelectorAll('.iot-embed button')).find((x) => x.innerText.trim() === '创建规则');
      if (!b) return false;
      b.click();
      return true;
    })()`) : false;
    const afterCreate = await waitFor(`(() => {
      const text = document.body ? document.body.innerText : '';
      const root = document.querySelector('.iot-embed');
      const ok = location.pathname === '/iot/rules' && document.title === 'firerouter · firerouterIoT 规则'
        && !!root && text.includes(${JSON.stringify(RULE_NAME)}) && !text.includes(${JSON.stringify(OLD_BRAND)});
      return { ok, path: location.pathname, title: document.title, hasRule: text.includes(${JSON.stringify(RULE_NAME)}), textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 180) };
    })()`, 16000);
    let mine = [];
    if (afterCreate?.ok) {
      const createdResp = await fetch(base + '/iot/api/rules', { headers: { Cookie: panelCookie } }).then((r) => r.json()).catch(() => ({}));
      mine = (createdResp.items || []).filter((r) => r.name === RULE_NAME);
      if (mine[0]) createdRuleId = mine[0].id;
    }
    results.push({
      path: '创建测试规则（schedule）→ 列表出现 + /iot/api/rules 可查',
      ok: !!created && !!afterCreate?.ok && mine.length === 1 && !!createdRuleId,
      missing: (created && afterCreate?.ok && mine.length === 1 && createdRuleId) ? [] : [JSON.stringify({ filled, schedShown, actionAdded, delayShown, created, afterCreate, mine })],
      textLen: afterCreate?.textLen || 0,
      sample: `name=${RULE_NAME} id=${createdRuleId || ''} path=${afterCreate?.path || '?'} hasRule=${afterCreate?.hasRule}`
    });

    // 编辑：点击行内“编辑” → /iot/rules/:id → 修改描述 → 保存修改。
    let editClicked = false;
    if (createdRuleId) {
      editClicked = await evalJs(`(() => {
        const rows = Array.from(document.querySelectorAll('.iot-embed table tbody tr'));
        const row = rows.find((tr) => tr.innerText.includes(${JSON.stringify(RULE_NAME)}));
        if (!row) return false;
        const b = Array.from(row.querySelectorAll('button')).find((x) => x.innerText.trim() === '编辑');
        if (!b) return false;
        b.click();
        return true;
      })()`);
    }
    const editorEdit = editClicked ? await waitFor(`(() => {
      const text = document.body ? document.body.innerText : '';
      const root = document.querySelector('.iot-embed');
      const nameG = root ? Array.from(root.querySelectorAll('.form-group')).find((g) => (g.querySelector('label')?.innerText || '').trim().startsWith('名称')) : null;
      const nameVal = nameG && nameG.querySelector('input') ? nameG.querySelector('input').value : '';
      const isEdit = location.pathname.startsWith('/iot/rules/') && location.pathname !== '/iot/rules/new'
        && document.title === 'firerouter · firerouterIoT 编辑规则'
        && !!root && text.includes('编辑规则') && text.includes('保存修改') && nameVal === ${JSON.stringify(RULE_NAME)}
        && !text.includes(${JSON.stringify(OLD_BRAND)});
      return { ok: isEdit, path: location.pathname, title: document.title, nameVal, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160) };
    })()`, 12000) : { ok: false };
    results.push({
      path: '规则行内编辑 → /iot/rules/:id（firerouterIoT 编辑规则）',
      ok: !!editClicked && !!editorEdit?.ok,
      missing: editorEdit?.ok ? [] : [JSON.stringify(editorEdit)],
      textLen: editorEdit?.textLen || 0,
      sample: `clicked=${editClicked} path=${editorEdit?.path || '?'} title="${editorEdit?.title || ''}" ${editorEdit?.sample || ''}`
    });

    let savedOk = false;
    if (editorEdit?.ok) {
      const edited = await evalJs(`(() => {
        const root = document.querySelector('.iot-embed');
        const g = Array.from(root.querySelectorAll('.form-group')).find((x) => (x.querySelector('label')?.innerText || '').trim().startsWith('描述'));
        if (!g) return false;
        const i = g.querySelector('input');
        const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
        setter.call(i, 'ui-smoke temporary rule (edited)');
        i.dispatchEvent(new Event('input', { bubbles: true }));
        const b = Array.from(root.querySelectorAll('button')).find((x) => x.innerText.trim() === '保存修改');
        if (!b) return false;
        b.click();
        return true;
      })()`);
      const afterSave = edited ? await waitFor(`(() => {
        const text = document.body ? document.body.innerText : '';
        const ok = location.pathname === '/iot/rules' && document.title === 'firerouter · firerouterIoT 规则'
          && text.includes(${JSON.stringify(RULE_NAME)});
        return { ok, path: location.pathname, textLen: text.length };
      })()`, 14000) : { ok: false };
      const savedRule = await fetch(base + '/iot/api/rules/' + encodeURIComponent(createdRuleId), { headers: { Cookie: panelCookie } }).then((r) => r.json()).catch(() => ({}));
      savedOk = !!edited && !!afterSave?.ok && String(savedRule.description || '') === 'ui-smoke temporary rule (edited)';
      results.push({
        path: '编辑并保存测试规则 → 列表恢复 + API 描述已更新',
        ok: savedOk,
        missing: savedOk ? [] : [JSON.stringify({ edited, afterSave, desc: savedRule.description })],
        textLen: afterSave?.textLen || 0,
        sample: `edited=${edited} path=${afterSave?.path || '?'} desc="${savedRule.description || ''}"`
      });
    } else {
      results.push({ path: '编辑并保存测试规则 → 列表恢复 + API 描述已更新', ok: false, missing: ['editor not ready'], textLen: 0, sample: '' });
    }

    // 删除：行内“删除” → 内嵌 confirmDialog（.iot-embed .modal-overlay）→ 点击“删除” → 列表消失 + API 无测试规则。
    let delClicked = false;
    if (savedOk) {
      delClicked = await evalJs(`(() => {
        const rows = Array.from(document.querySelectorAll('.iot-embed table tbody tr'));
        const row = rows.find((tr) => tr.innerText.includes(${JSON.stringify(RULE_NAME)}));
        if (!row) return false;
        const b = Array.from(row.querySelectorAll('button')).find((x) => x.innerText.trim() === '删除');
        if (!b) return false;
        b.click();
        return true;
      })()`);
    }
    const modal = delClicked ? await waitFor(`(() => {
      const m = document.querySelector('.iot-embed .modal-overlay');
      const txt = m ? m.innerText : '';
      const ok = !!m && txt.includes('删除规则') && txt.includes(${JSON.stringify(RULE_NAME)}) && !!m.querySelector('.btn-danger');
      return { ok, txt: txt.replace(/\\s+/g, ' ').slice(0, 120) };
    })()`, 6000) : { ok: false };
    const confirmed = modal?.ok ? await evalJs(`(() => {
      const m = document.querySelector('.iot-embed .modal-overlay');
      const b = m ? Array.from(m.querySelectorAll('button')).find((x) => x.innerText.trim() === '删除') : null;
      if (!b) return false;
      b.click();
      return true;
    })()`) : false;
    const afterDelete = confirmed ? await waitFor(`(() => {
      const text = document.body ? document.body.innerText : '';
      const modalLeft = document.querySelectorAll('.iot-embed .modal-overlay').length;
      const ok = location.pathname === '/iot/rules' && !text.includes(${JSON.stringify(RULE_NAME)}) && modalLeft === 0;
      return { ok, path: location.pathname, modalLeft, textLen: text.length };
    })()`, 12000) : { ok: false };
    const remainResp = await fetch(base + '/iot/api/rules', { headers: { Cookie: panelCookie } }).then((r) => r.json()).catch(() => ({}));
    const remainMine = (remainResp.items || []).filter((r) => r.name === RULE_NAME);
    const baselineRestored = Array.isArray(remainResp.items) && remainResp.items.length === baselineCount;
    const deleteOk = !!delClicked && !!modal?.ok && !!confirmed && !!afterDelete?.ok && remainMine.length === 0 && baselineRestored;
    results.push({
      path: '删除测试规则（内嵌确认弹窗）→ 列表/API 恢复基线（0 条测试规则）',
      ok: deleteOk,
      missing: deleteOk ? [] : [JSON.stringify({ delClicked, modal, confirmed, afterDelete, remainMine: remainMine.length, baselineCount, apiCount: (remainResp.items || []).length })],
      textLen: afterDelete?.textLen || 0,
      sample: `modal="${modal?.txt || ''}" confirmed=${confirmed} remainTest=${remainMine.length} baseline=${baselineCount} apiCount=${(remainResp.items || []).length}`
    });
  } finally {
    // 兜底清理：仅按唯一测试名删除本次创建的测试规则，绝不触碰已有规则/设备。
    const cleaned = await cleanupTestRule();
    if (cleaned) {
      results.push({ path: '清理本次测试规则（finally 兜底）', ok: true, missing: [], textLen: 0, sample: `deleted remaining=${cleaned}` });
    }
  }
}

// 6) 日志页。
{
  const navOk = await evalJs(`(() => {
    const a = document.querySelector('.nav-group a[href="/iot/logs"]');
    if (!a) return false;
    a.click();
    return true;
  })()`);
  const logs = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    const ok = location.pathname === '/iot/logs' && document.title === 'firerouter · firerouterIoT 日志'
      && shell && text.includes('规则日志') && text.includes('规则执行记录与步骤明细') && text.includes('全部规则')
      && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, title: document.title, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160) };
  })()`, 12000);
  await sleep(200);
  results.push({
    path: '侧栏日志入口 → /iot/logs（firerouterIoT 日志页）',
    ok: !!navOk && !!logs?.ok,
    missing: logs?.ok ? [] : [JSON.stringify(logs)],
    textLen: logs?.textLen || 0,
    sample: `path=${logs?.path || '?'} title="${logs?.title || ''}" ${logs?.sample || ''}`
  });
}

// 7) 设置页：读取 API，站点名称显示 firerouterIoT（不保存），无旧品牌。
{
  const navOk = await evalJs(`(() => {
    const a = document.querySelector('.nav-group a[href="/iot/settings"]');
    if (!a) return false;
    a.click();
    return true;
  })()`);
  const settings = await waitFor(`(() => {
    const root = document.querySelector('.iot-embed');
    const text = document.body ? document.body.innerText : '';
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    let siteName = '';
    let values = '';
    if (root) {
      const g = Array.from(root.querySelectorAll('.form-group')).find((x) => (x.querySelector('label')?.innerText || '').trim().startsWith('站点名称'));
      const i = g ? g.querySelector('input') : null;
      siteName = i ? i.value : '';
      values = Array.from(root.querySelectorAll('input, textarea')).map((el) => el.value || '').join('\\n');
    }
    const ok = location.pathname === '/iot/settings' && document.title === 'firerouter · firerouterIoT 设置'
      && shell && !!root && text.includes('MQTT Broker') && text.includes('通用') && text.includes('站点名称') && text.includes('数据留存') && text.includes('通知') && text.includes('蓝牙（BLE）')
      && siteName === ${JSON.stringify(NEW_BRAND)} && !text.includes(${JSON.stringify(OLD_BRAND)}) && !values.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, title: document.title, siteName, oldInValues: values.includes(${JSON.stringify(OLD_BRAND)}), textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160) };
  })()`, 14000);
  await sleep(250);
  await shot('ui-iot-settings.png');
  results.push({
    path: '侧栏设置入口 → /iot/settings（读取 API，站点名称显示 firerouterIoT）',
    ok: !!navOk && !!settings?.ok,
    missing: settings?.ok ? [] : [JSON.stringify(settings)],
    textLen: settings?.textLen || 0,
    sample: `path=${settings?.path || '?'} title="${settings?.title || ''}" siteName="${settings?.siteName || ''}" ${settings?.sample || ''}`
  });
}

// 8) 系统页：展示全量状态 + 实时通道已连接。
{
  const navOk = await evalJs(`(() => {
    const a = document.querySelector('.nav-group a[href="/iot/system"]');
    if (!a) return false;
    a.click();
    return true;
  })()`);
  const sys = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    const ok = location.pathname === '/iot/system' && document.title === 'firerouter · firerouterIoT 系统'
      && shell && text.includes('系统状态') && text.includes('构建与主机') && text.includes('实时通道：已连接')
      && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, title: document.title, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 160) };
  })()`, 14000);
  await sleep(200);
  results.push({
    path: '侧栏系统入口 → /iot/system（firerouterIoT 系统页 + SSE 已连接）',
    ok: !!navOk && !!sys?.ok,
    missing: sys?.ok ? [] : [JSON.stringify(sys)],
    textLen: sys?.textLen || 0,
    sample: `path=${sys?.path || '?'} title="${sys?.title || ''}" ${sys?.sample || ''}`
  });
}

// 9) 登录态直接访问 /iot/ 与 /iot/#/login：都必须落到 firerouter SPA 的 /iot/devices。
for (const [label, url] of [['/iot/（已登录 → /iot/devices）', base + '/iot/'], ['/iot/#/login（已登录 → /iot/devices）', base + '/iot/#/login']]) {
  await send('Page.navigate', { url });
  const landed = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    const sse = document.querySelector('#iot-sse-status');
    const ok = location.pathname === '/iot/devices' && document.title === 'firerouter · firerouterIoT 设备'
      && shell && !!document.querySelector('.iot-embed .device-card')
      && text.includes('MQTT / BLE 设备列表') && !text.includes(${JSON.stringify(OLD_BRAND)})
      && !document.querySelector('input[type=password]');
    return { ok, path: location.pathname, hash: location.hash, title: document.title, shell, sse: sse ? sse.innerText.trim() : '', sseClass: sse ? sse.className : '', textLen: text.length };
  })()`, 16000);
  await sleep(200);
  results.push({
    path: label,
    ok: !!landed?.ok,
    missing: landed?.ok ? [] : [JSON.stringify(landed)],
    textLen: landed?.textLen || 0,
    sample: `path=${landed?.path || '?'} hash="${landed?.hash || ''}" title="${landed?.title || ''}" shell=${landed?.shell} sse="${landed?.sse || ''}"`
  });
}

// 10) 移动端 390px：/iot/#/login 已登录落 /iot/devices；侧栏菜单 232px 且不溢出；设置页不溢出。
{
  await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  await send('Page.navigate', { url: base + '/iot/#/login' });
  const mobile = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const vw = window.innerWidth;
    const overflow = document.documentElement.scrollWidth > vw + 1;
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    const ok = location.pathname === '/iot/devices' && document.title === 'firerouter · firerouterIoT 设备'
      && shell && !!document.querySelector('.iot-embed .device-card') && !overflow
      && !document.querySelector('input[type=password]') && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, vw, scrollWidth: document.documentElement.scrollWidth, overflow, shell, textLen: text.length };
  })()`, 16000);
  await sleep(200);
  await shot('ui-iot-devices-mobile.png');
  let menuCheck = { ok: false };
  if (mobile?.ok) {
    const opened = await evalJs(`(() => {
      const b = document.querySelector('.menu-btn');
      if (!b) return false;
      b.click();
      return true;
    })()`);
    if (opened) {
      await sleep(500);
      menuCheck = await evalJs(`(() => {
        const sb = document.querySelector('.sidebar');
        const grp = document.querySelector('.nav-group-name');
        const links = Array.from(document.querySelectorAll('.nav-group a'));
        const vw = window.innerWidth;
        const r = sb ? sb.getBoundingClientRect() : null;
        const ok = !!sb && sb.classList.contains('open') && !!grp && grp.innerText.trim() === ${JSON.stringify(NEW_BRAND)}
          && links.length === 5 && !!r && r.width <= vw + 1 && r.width >= 220 && r.width <= 260
          && document.documentElement.scrollWidth <= vw + 1;
        return { ok, sidebarW: r ? Math.round(r.width) : 0, vw, group: grp ? grp.innerText.trim() : '', links: links.length, scrollWidth: document.documentElement.scrollWidth };
      })()`);
    }
  }
  results.push({
    path: '/iot/#/login (mobile 390px, 已登录 → /iot/devices，无溢出)',
    ok: !!mobile?.ok,
    missing: mobile?.ok ? [] : [JSON.stringify(mobile)],
    textLen: mobile?.textLen || 0,
    sample: `path=${mobile?.path || '?'} vw=${mobile?.vw || '?'} scrollWidth=${mobile?.scrollWidth || '?'} overflow=${mobile?.overflow}`
  });
  results.push({
    path: '移动端侧栏菜单（firerouterIoT 分组标题 + 5 入口，宽度 232px 且不溢出）',
    ok: !!menuCheck?.ok,
    missing: menuCheck?.ok ? [] : [JSON.stringify(menuCheck)],
    textLen: menuCheck?.links || 0,
    sample: `sidebarW=${menuCheck?.sidebarW || '?'}px vw=${menuCheck?.vw || '?'} group="${menuCheck?.group || ''}" links=${menuCheck?.links || 0} scrollWidth=${menuCheck?.scrollWidth || '?'}`
  });
  // 移动端设置页不溢出（仅检查布局，不保存）。
  await send('Page.navigate', { url: base + '/iot/settings' });
  const mSettings = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const vw = window.innerWidth;
    const ok = location.pathname === '/iot/settings' && document.title === 'firerouter · firerouterIoT 设置'
      && text.includes('站点名称') && document.documentElement.scrollWidth <= vw + 1 && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, vw, scrollWidth: document.documentElement.scrollWidth, textLen: text.length };
  })()`, 14000);
  results.push({
    path: '/iot/settings (mobile 390px，无横向溢出)',
    ok: !!mSettings?.ok,
    missing: mSettings?.ok ? [] : [JSON.stringify(mSettings)],
    textLen: mSettings?.textLen || 0,
    sample: `path=${mSettings?.path || '?'} vw=${mSettings?.vw || '?'} scrollWidth=${mSettings?.scrollWidth || '?'}`
  });
  await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
}

// 11) 未登录门禁与单登录：/iot/devices、/iot/ 都落到面板 /login?redirect=%2Fiot%2Fdevices；登录一次回 /iot/devices。
{
  await send('Network.clearBrowserCookies');
  await send('Page.navigate', { url: base + '/iot/devices' });
  const gateDevices = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const params = new URLSearchParams(location.search);
    const hasLogin = !!document.querySelector('input[type=text]') && !!document.querySelector('input[type=password]')
      && !!document.querySelector('.login-btn') && text.includes('Armbian 设备管理控制台');
    const ok = location.pathname === '/login' && params.get('redirect') === '/iot/devices' && hasLogin && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, search: location.search, redirect: params.get('redirect'), hasLogin, title: document.title, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 120) };
  })()`, 10000);
  results.push({
    path: '未登录访问 /iot/devices → 面板登录（redirect=/iot/devices）',
    ok: !!gateDevices?.ok,
    missing: gateDevices?.ok ? [] : [JSON.stringify(gateDevices)],
    textLen: gateDevices?.textLen || 0,
    sample: `path=${gateDevices?.path || '?'} search=${gateDevices?.search || ''} redirect=${gateDevices?.redirect || ''} title="${gateDevices?.title || ''}"`
  });

  await send('Page.navigate', { url: base + '/iot/' });
  const gateIot = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const params = new URLSearchParams(location.search);
    const hasLogin = !!document.querySelector('input[type=text]') && !!document.querySelector('input[type=password]')
      && !!document.querySelector('.login-btn') && text.includes('Armbian 设备管理控制台');
    const ok = location.pathname === '/login' && params.get('redirect') === '/iot/devices' && hasLogin && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, search: location.search, redirect: params.get('redirect'), hasLogin, title: document.title, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 120) };
  })()`, 10000);
  results.push({
    path: '未登录访问 /iot/ → 面板登录（redirect=/iot/devices，无旧 IoT 登录页）',
    ok: !!gateIot?.ok,
    missing: gateIot?.ok ? [] : [JSON.stringify(gateIot)],
    textLen: gateIot?.textLen || 0,
    sample: `path=${gateIot?.path || '?'} search=${gateIot?.search || ''} redirect=${gateIot?.redirect || ''} title="${gateIot?.title || ''}"`
  });

  const filled = gateIot?.ok ? await evalJs(`(() => {
    const u = document.querySelector('input[type=text]');
    const p = document.querySelector('input[type=password]');
    const b = document.querySelector('.login-btn');
    if (!u || !p || !b) return false;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    setter.call(u, 'admin'); u.dispatchEvent(new Event('input', { bubbles: true }));
    setter.call(p, 'firerouter-admin'); p.dispatchEvent(new Event('input', { bubbles: true }));
    b.click();
    return true;
  })()`) : false;
  const afterLogin = filled ? await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const shell = !!document.querySelector('.sidebar .brand-name') && document.querySelector('.sidebar .brand-name').innerText.trim() === 'firerouter';
    const sse = document.querySelector('#iot-sse-status');
    const ok = location.pathname === '/iot/devices' && document.title === 'firerouter · firerouterIoT 设备'
      && shell && !!document.querySelector('.iot-embed .device-card') && !document.querySelector('input[type=password]')
      && sse && sse.classList.contains('ok') && sse.innerText.includes('firerouterIoT 实时 · 已连接')
      && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, title: document.title, shell, sse: sse ? sse.innerText.trim() : '', sseClass: sse ? sse.className : '', cards: document.querySelectorAll('.iot-embed .device-card').length, embed: (document.querySelector('.iot-embed')?.innerText || '').replace(/\\s+/g, ' ').slice(0, 120), buttons: Array.from(document.querySelectorAll('.topbar-right button')).map((b) => b.innerText.trim()), textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 140) };
  })()`, 18000) : { ok: false };
  await sleep(200);
  let loginDiag = null;
  if (!afterLogin?.ok) {
    loginDiag = await evalJs(`(async () => {
      const out = { net: ${JSON.stringify(netLog.slice(-14))} };
      try {
        const ctl = new AbortController(); const t = setTimeout(() => ctl.abort(), 3000); const t0 = performance.now();
        const r = await fetch('/iot/api/devices', { credentials: 'same-origin', signal: ctl.signal });
        clearTimeout(t); out.manual = { status: r.status, ms: Math.round(performance.now() - t0), len: (await r.text()).length };
      } catch (e) { out.manual = String(e); }
      try { out.entries = performance.getEntriesByType('resource').filter((x) => /\\/iot\\/api\\/(devices|auth\\/me|events)/.test(x.name)).map((x) => ({ n: x.name.replace(location.origin, ''), dur: Math.round(x.duration), size: x.transferSize, rs: Math.round(x.responseStart) })); } catch {}
      return out;
    })()`);
  }
  results.push({
    path: '面板表单登录一次 → SPA /iot/devices（firerouter 壳内 + SSE 已连接，无 CC-A80 IoT）',
    ok: !!filled && !!afterLogin?.ok,
    missing: afterLogin?.ok ? [] : [JSON.stringify(afterLogin || { filled }), JSON.stringify(loginDiag)],
    textLen: afterLogin?.textLen || 0,
    sample: `path=${afterLogin?.path || '?'} title="${afterLogin?.title || ''}" shell=${afterLogin?.shell} sse="${afterLogin?.sse || ''}" class="${afterLogin?.sseClass || ''}"`
  });

  const legacyAuthed = await evalJs(`(async () => {
    const out = [];
    for (const p of ['/iot/manifest.webmanifest', '/iot/sw.js', '/iot/js/app.js']) {
      try {
        const r = await fetch(p, { credentials: 'same-origin', redirect: 'manual' });
        const t = await r.text();
        let j = {}; try { j = JSON.parse(t); } catch {}
        out.push({ p, status: r.status, ct: r.headers.get('content-type') || '', cc: r.headers.get('cache-control') || '', loc: r.headers.get('location') || '', code: j?.error?.code || '', spa: t.includes('<div id="app"') });
      } catch (e) { out.push({ p, err: String(e) }); }
    }
    return out;
  })()`);
  const legacyAuthedOk = Array.isArray(legacyAuthed) && legacyAuthed.length === 3 && legacyAuthed.every((x) =>
    x.status === 404 && String(x.ct || '').includes('application/json') && String(x.cc || '').includes('no-store')
    && !x.loc && x.code === 'not_found' && !x.spa);
  results.push({
    path: '已登录浏览器 fetch 旧 /iot/manifest.webmanifest|sw.js|js/app.js → 404 JSON（不返回 SPA HTML/不 302）',
    ok: legacyAuthedOk,
    missing: legacyAuthedOk ? [] : [JSON.stringify(legacyAuthed)],
    textLen: 0,
    sample: Array.isArray(legacyAuthed) ? legacyAuthed.map((x) => `${x.p}:${x.status}/${x.code || x.err || ''}`).join(' ') : String(legacyAuthed)
  });

  // 面板 UI 退出：点击顶栏“退出”按钮后，再访问 /iot/ 与旧 /iot/#/login 都必须重新要求登录。
  let uiLogout = false;
  if (afterLogin?.ok) {
    uiLogout = await evalJs(`(() => {
      const b = Array.from(document.querySelectorAll('.topbar-right button')).find((x) => x.innerText.trim() === '退出');
      if (!b) return false;
      b.click();
      return true;
    })()`);
  }
  const afterUiLogout = uiLogout ? await waitFor(`(() => {
    const hasLogin = !!document.querySelector('input[type=text]') && !!document.querySelector('input[type=password]') && !!document.querySelector('.login-btn');
    const ok = location.pathname === '/login' && hasLogin;
    return { ok, path: location.pathname, search: location.search, textLen: (document.body?.innerText || '').length };
  })()`, 12000) : { ok: false };
  results.push({
    path: '顶栏“退出” → /login',
    ok: !!uiLogout && !!afterUiLogout?.ok,
    missing: afterUiLogout?.ok ? [] : [JSON.stringify({ uiLogout, afterUiLogout })],
    textLen: afterUiLogout?.textLen || 0,
    sample: `clicked=${uiLogout} path=${afterUiLogout?.path || '?'} search=${afterUiLogout?.search || ''}`
  });

  await send('Page.navigate', { url: base + '/iot/' });
  const afterLogout = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const params = new URLSearchParams(location.search);
    const hasLogin = !!document.querySelector('input[type=text]') && !!document.querySelector('input[type=password]') && !!document.querySelector('.login-btn');
    const ok = location.pathname === '/login' && params.get('redirect') === '/iot/devices' && hasLogin && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, search: location.search, redirect: params.get('redirect'), hasLogin, textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 120) };
  })()`, 10000);
  results.push({
    path: '面板退出后访问 /iot/ → 重新要求登录（redirect=/iot/devices）',
    ok: !!afterLogout?.ok,
    missing: afterLogout?.ok ? [] : [JSON.stringify(afterLogout)],
    textLen: afterLogout?.textLen || 0,
    sample: `path=${afterLogout?.path || '?'} search=${afterLogout?.search || ''} redirect=${afterLogout?.redirect || ''}`
  });

  await send('Page.navigate', { url: base + '/iot/#/login' });
  const afterLogoutHash = await waitFor(`(() => {
    const text = document.body ? document.body.innerText : '';
    const params = new URLSearchParams(location.search);
    const hasLogin = !!document.querySelector('input[type=text]') && !!document.querySelector('input[type=password]') && !!document.querySelector('.login-btn');
    const ok = location.pathname === '/login' && params.get('redirect') === '/iot/devices' && hasLogin && !text.includes(${JSON.stringify(OLD_BRAND)});
    return { ok, path: location.pathname, search: location.search, redirect: params.get('redirect'), hasLogin, textLen: text.length };
  })()`, 10000);
  results.push({
    path: '面板退出后访问旧 /iot/#/login → 面板登录（redirect=/iot/devices，无旧 IoT 登录页）',
    ok: !!afterLogoutHash?.ok,
    missing: afterLogoutHash?.ok ? [] : [JSON.stringify(afterLogoutHash)],
    textLen: afterLogoutHash?.textLen || 0,
    sample: `path=${afterLogoutHash?.path || '?'} search=${afterLogoutHash?.search || ''} redirect=${afterLogoutHash?.redirect || ''}`
  });
}

// 12) 面板登录页：清除 Cookie 后真实打开 /login（未登录），测量用户名/密码框并截图；再在 390px 移动端复核。
const loginMeasureExpr = `(() => {
  if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
  const u = document.querySelector('input[type="text"]');
  const p = document.querySelector('input[type="password"]');
  const text = document.body ? document.body.innerText : '';
  if (!u || !p) return { ok: false, missing: 'inputs', textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 120) };
  const metric = (el) => {
    const cs = getComputedStyle(el);
    const r = el.getBoundingClientRect();
    return {
      x: Math.round(r.x * 100) / 100, right: Math.round(r.right * 100) / 100,
      width: Math.round(r.width * 100) / 100, height: Math.round(r.height * 100) / 100,
      fontSize: cs.fontSize, padding: cs.padding, border: cs.border, borderRadius: cs.borderRadius,
      backgroundColor: cs.backgroundColor, color: cs.color, boxSizing: cs.boxSizing, fontFamily: cs.fontFamily
    };
  };
  const um = metric(u), pm = metric(p);
  u.focus();
  const ucs = getComputedStyle(u);
  const uf = { borderColor: ucs.borderColor, boxShadow: ucs.boxShadow };
  p.focus();
  const pcs = getComputedStyle(p);
  const pf = { borderColor: pcs.borderColor, boxShadow: pcs.boxShadow };
  const btn = document.querySelector('.login-btn');
  const br = btn ? btn.getBoundingClientRect() : null;
  const card = document.querySelector('.login-card');
  const cr = card ? card.getBoundingClientRect() : null;
  const group = u.closest('.form-group');
  const label = group ? group.querySelector('label') : null;
  const lr = label ? label.getBoundingClientRect() : null;
  const lcs = label ? getComputedStyle(label) : null;
  const hint = document.querySelector('.foot-hint');
  const hcs = hint ? getComputedStyle(hint) : null;
  const vw = window.innerWidth;
  const brandLogo = document.querySelector('.login-card img.brand-logo');
  const lr2 = brandLogo ? brandLogo.getBoundingClientRect() : null;
  const h1 = document.querySelector('.login-card h1.brand-wordmark');
  const fireEl = h1 ? h1.querySelector('.fire') : null;
  const routerEl = h1 ? h1.querySelector('.router') : null;
  const subEl = document.querySelector('.login-card .sub');
  const brand = {
    logoOk: !!brandLogo && brandLogo.getAttribute('src') === '/icons/firerouter-mark.svg' && brandLogo.complete && brandLogo.naturalWidth > 0,
    logoW: lr2 ? Math.round(lr2.width) : 0, logoH: lr2 ? Math.round(lr2.height) : 0,
    h1: h1 ? h1.innerText.trim() : '',
    fireBg: fireEl ? getComputedStyle(fireEl).backgroundImage : '',
    routerColor: routerEl ? getComputedStyle(routerEl).color : '',
    sub: subEl ? subEl.innerText.trim() : '',
    title: document.title,
    oldAbsent: !text.includes('A8') && !text.includes('CC-A80 面板') && !text.includes(${JSON.stringify(OLD_BRAND)})
  };
  return {
    ok: true, u: um, p: pm, uf, pf, brand,
    autocomplete: u.getAttribute('autocomplete'),
    button: br ? { x: Math.round(br.x * 100) / 100, right: Math.round(br.right * 100) / 100, width: Math.round(br.width * 100) / 100, height: Math.round(br.height * 100) / 100 } : null,
    card: cr ? { x: Math.round(cr.x * 100) / 100, right: Math.round(cr.right * 100) / 100, width: Math.round(cr.width * 100) / 100 } : null,
    label: lr ? { x: Math.round(lr.x * 100) / 100, textAlign: lcs.textAlign, text: label.innerText.trim() } : null,
    hint: hint ? { text: hint.innerText.replace(/\\s+/g, ' ').trim(), textAlign: hcs.textAlign, lineHeight: hcs.lineHeight, height: Math.round(hint.getBoundingClientRect().height), scrollWidth: hint.scrollWidth, clientWidth: hint.clientWidth } : null,
    vw, scrollWidth: document.documentElement.scrollWidth,
    textLen: text.length, sample: text.replace(/\\s+/g, ' ').slice(0, 140)
  };
})()`;
function judgeLogin(m, mobile) {
  if (!m || !m.ok) return { ok: false, missing: m?.missing || 'not-ready' };
  const near = (a, b, tol = 1) => Math.abs(a - b) <= tol;
  const checks = {
    width: near(m.u.width, m.p.width),
    height: near(m.u.height, m.p.height) && near(m.u.height, 40),
    fontSize: m.u.fontSize === m.p.fontSize && m.u.fontSize === '13.5px',
    padding: m.u.padding === m.p.padding,
    border: m.u.border === m.p.border,
    radius: m.u.borderRadius === m.p.borderRadius,
    bg: m.u.backgroundColor === m.p.backgroundColor,
    boxSizing: m.u.boxSizing === 'border-box' && m.p.boxSizing === 'border-box',
    left: near(m.u.x, m.p.x) && near(m.u.right, m.p.right),
    focus: m.uf.borderColor === m.pf.borderColor && m.uf.boxShadow === m.pf.boxShadow && m.uf.borderColor !== m.u.borderColor,
    autocomplete: m.autocomplete === 'username',
    labelLeft: !!m.label && m.label.text === '用户名' && m.label.textAlign === 'left' && near(m.label.x, m.u.x),
    buttonWidth: !!m.button && near(m.button.width, m.u.width) && near(m.button.x, m.u.x) && near(m.button.right, m.u.right),
    hint: !!m.hint && m.hint.scrollWidth <= m.hint.clientWidth + 1 && m.hint.textAlign === 'center' && m.hint.text.includes('默认账号 admin') && m.hint.text.includes('修改密码'),
    noOverflow: m.scrollWidth <= m.vw + 1 && !!m.card && m.card.x >= -1 && m.card.right <= m.vw + 1 && m.u.right <= m.vw + 1,
    mobileWidth: !mobile || near(m.vw, 390) && m.u.width >= 280 && m.u.width <= m.vw,
    brand: !!m.brand && m.brand.logoOk && m.brand.logoW === 56 && m.brand.logoH === 56
      && m.brand.h1 === 'firerouter' && m.brand.fireBg.includes('linear-gradient')
      && m.brand.sub === 'Armbian 设备管理控制台'
      && m.brand.title === 'firerouter · 登录' && m.brand.oldAbsent
  };
  const missing = Object.entries(checks).filter(([, v]) => !v).map(([k]) => k);
  return { ok: missing.length === 0, missing };
}
async function checkLogin(pathLabel, dpr, mobile, shotName) {
  await send('Emulation.setDeviceMetricsOverride', mobile
    ? { width: 390, height: 844, deviceScaleFactor: 2, mobile: true }
    : { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
  await send('Page.navigate', { url: base + '/login' });
  let m = null;
  for (let i = 0; i < 30; i++) {
    await sleep(300);
    m = await evalJs(loginMeasureExpr);
    if (m && m.ok) break;
  }
  await sleep(200);
  m = await evalJs(loginMeasureExpr);
  const judge = judgeLogin(m, mobile);
  await shot(shotName);
  const sample = m && m.ok
    ? `u=${m.u.width}x${m.u.height} p=${m.p.width}x${m.p.height} fs=${m.u.fontSize}/${m.p.fontSize} pad=${m.u.padding} r=${m.u.borderRadius} btn=${m.button?.width} label.x=${m.label?.x} card=${m.card?.width} vw=${m.vw} scrollWidth=${m.scrollWidth} hint=${m.hint?.height}px brand=${m.brand?.h1}/${m.brand?.sub} logo=${m.brand?.logoW}x${m.brand?.logoH} title="${m.brand?.title}"`
    : JSON.stringify(m);
  results.push({ path: pathLabel, ok: judge.ok, missing: judge.missing || [], textLen: m?.textLen || 0, sample });
}
await send('Network.clearBrowserCookies');
await checkLogin('/login', 1, false, 'ui-login.png');
await checkLogin('/login (mobile 390px)', 2, true, 'ui-login-mobile.png');

// 汇总输出（含 IoT SSO 探活结果）。
results.unshift({ path: 'IoT SSO 探活 /iot/api/auth/me（面板 Cookie → admin）', ok: iotSSOReady, missing: iotSSOReady ? [] : [iotSSOProbe], textLen: 0, sample: iotSSOProbe });

ws.close(); proc.kill();
for (const r of results) console.log(`${r.ok ? 'PASS' : 'FAIL'}  UI ${r.path}  len=${r.textLen}${r.missing.length ? ' missing=' + r.missing.join(',') : ''}  "${r.sample}"`);
console.log('consoleErrors=' + JSON.stringify(errors.slice(0, 5)) + ` count=${errors.length}`);
console.log(`expectedAuthProbes=${expectedAuthProbes.length} (/api/auth/me & /iot/api/* 401 expected probes)`);
console.log(`expectedLegacyProbes=${expectedLegacyProbes.length} (intentional legacy static 404 probes)`);
console.log(`iotSSOReady=${iotSSOReady} probe="${iotSSOProbe}"`);
const failed = results.filter((r) => !r.ok).length + (errors.length ? 1 : 0);
console.log(`UI_SMOKE_DONE fail=${failed}`);
process.exit(failed ? 1 : 0);
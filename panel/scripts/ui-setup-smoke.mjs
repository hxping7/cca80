// Focused local UI smoke for the first-boot setup wizard (/setup).
// Starts an isolated panel.exe with the fake helper in "WiFi not configured" mode,
// drives real headless Chrome through the login form and verifies the redirect +
// wizard steps render without overflow. No board/network changes, no external deps.
import { spawn } from 'node:child_process';
import { mkdtempSync, writeFileSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const h = require('../tests/helpers/harness.cjs');

const chrome = process.env.CHROME || 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const outDir = process.env.OUT_DIR || join(process.cwd(), 'dist');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
mkdirSync(outDir, { recursive: true });

const panel = await h.startPanel({ adminPassword: 'firerouter-admin', extraEnv: { FIREROUTER_FAKE_WIFI_CONFIGURED: '0' } });
if (!panel.healthy) { console.error('panel failed to start', panel.dump()); process.exit(1); }
const base = panel.baseUrl;

const results = [];
const check = (name, ok, detail = '') => {
  results.push({ name, ok: !!ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}: ${name}${detail ? ' — ' + detail : ''}`);
};

try {
  const loginResp = await fetch(base + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: 'firerouter-admin' }),
  });
  const login = await loginResp.json();
  if (!login.token) throw new Error('login precondition failed: ' + JSON.stringify(login));
  const stResp = await fetch(base + '/api/setup/status', { headers: { Cookie: 'firerouter_session=' + login.token } });
  const st = await stResp.json();
  check('fake-helper first boot: /api/setup/status setup_required=true', stResp.status === 200 && st.setup_required === true && st.wifi_configured === false, JSON.stringify(st).slice(0, 220));

  const cdpPort = Number(process.env.FIREROUTER_CDP_PORT || (9800 + Math.floor(Math.random() * 300)));
  const profile = mkdtempSync(join(tmpdir(), 'cca80-ui-setup-'));
  const proc = spawn(chrome, [
    '--headless=new', '--disable-gpu', '--no-sandbox', `--remote-debugging-port=${cdpPort}`,
    `--user-data-dir=${profile}`, '--window-size=1280,900', 'about:blank',
  ], { stdio: 'ignore' });
  let wsUrl = null;
  for (let i = 0; i < 40 && !wsUrl; i++) {
    try {
      const list = await fetch(`http://127.0.0.1:${cdpPort}/json/list`).then((r) => r.json());
      wsUrl = list.find((t) => t.type === 'page')?.webSocketDebuggerUrl;
    } catch {}
    if (!wsUrl) await sleep(250);
  }
  if (!wsUrl) { proc.kill(); throw new Error('chrome devtools not ready'); }
  const ws = new WebSocket(wsUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
  let seq = 0; const pending = new Map(); const consoleErrors = [];
  let consoleErrorsAtCheck = null;
  ws.onmessage = (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id && pending.has(msg.id)) { const { res, rej } = pending.get(msg.id); pending.delete(msg.id); msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result); return; }
    if (msg.method === 'Runtime.exceptionThrown') consoleErrors.push(msg.params.exceptionDetails?.text || 'exception');
    if (msg.method === 'Log.entryAdded' && msg.params.entry.level === 'error') {
      const u = msg.params.entry.url || '';
      if (!/\/api\/auth\/me$/.test(u)) consoleErrors.push(`${msg.params.entry.text || ''} ${u}`.trim());
    }
  };
  const send = (method, params = {}) => new Promise((res, rej) => { const id = ++seq; pending.set(id, { res, rej }); ws.send(JSON.stringify({ id, method, params })); });
  const evalJs = async (expression) => (await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })).result?.value;
  async function waitFor(expression, timeoutMs = 12000) {
    const deadline = Date.now() + timeoutMs;
    let last = null;
    while (Date.now() < deadline) {
      await sleep(250);
      try { last = await evalJs(expression); } catch { last = false; }
      if (last) return last;
    }
    return last;
  }
  const shot = async (name) => {
    const s = await send('Page.captureScreenshot', { format: 'png' });
    writeFileSync(join(outDir, name), Buffer.from(s.data, 'base64'));
  };
  try {
    await send('Page.enable'); await send('Runtime.enable'); await send('Log.enable');
    await send('Page.navigate', { url: base + '/login' });
    const hasLogin = await waitFor(`!!document.querySelector('.login-btn')`);
    check('login page renders', hasLogin);
    await evalJs(`(() => {
      const setVal = (el, v) => { const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
      setVal(document.querySelector('input[type=text]'), 'admin');
      setVal(document.querySelector('input[type=password]'), 'firerouter-admin');
      document.querySelector('.login-btn').click();
    })()`);
    const onSetup = await waitFor(`location.pathname === '/setup' && !!document.querySelector('[data-setup-step="password"]')`);
    check('login (default redirect) lands on /setup step 1 when setup_required', onSetup, 'url=' + await evalJs('location.pathname'));
    if (!onSetup) {
      await send('Page.navigate', { url: base + '/login' });
      await sleep(500);
    }
    const step1 = await evalJs(`(() => {
      const txt = document.body ? document.body.innerText : '';
      return {
        step1: !!document.querySelector('[data-setup-step="password"]'),
        skip: !!document.querySelector('[data-setup-pwd-skip]') && document.querySelector('[data-setup-pwd-skip]').innerText.includes('跳过'),
        defaultHint: txt.includes('admin') && txt.includes('firerouter-admin'),
        guide: txt.includes('首次使用只需三步'),
        title: document.title,
        overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
        vw: window.innerWidth, sw: document.documentElement.scrollWidth
      };
    })()`);
    check('step 1 (admin password) renders with skip + default hint', step1.step1 && step1.skip && step1.defaultHint && step1.guide && !step1.overflow, JSON.stringify(step1));
    check('setup page title', step1.title === 'firerouter · 初始化向导', step1.title);
    await shot('ui-setup-step1.png');
    await evalJs(`document.querySelector('[data-setup-pwd-skip]')?.click()`);
    const step2 = await waitFor(`!!document.querySelector('[data-setup-step="wifi"]')`);
    const s2 = await evalJs(`(() => {
      const txt = document.body ? document.body.innerText : '';
      const connect = document.querySelector('[data-setup-connect]');
      return {
        step2: !!document.querySelector('[data-setup-step="wifi"]'),
        connect: !!connect && connect.innerText.includes('连接并验证 WiFi'),
        scan: !!document.querySelector('[data-setup-scan]'),
        setupDhcp: txt.includes('首启向导模式') && txt.includes('192.168.1.200') && txt.includes('192.168.1.240'),
        dhcpBadge: Array.from(document.querySelectorAll('.badge')).some((b) => { const t = (b.innerText || '').replace(/\s+/g, ''); return t.includes('运行中') && t.includes('192.168.1.200') && t.includes('192.168.1.240'); }),
        badges: Array.from(document.querySelectorAll('.badge')).map((b) => (b.innerText || '').trim()),
        activeTab: document.querySelector('[data-setup-step-tab="2"]')?.classList.contains('active') || false,
        overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
        vw: window.innerWidth, sw: document.documentElement.scrollWidth
      };
    })()`);
    check('step 2 (WiFi) renders scan/connect/setup DHCP hint', step2 && s2.step2 && s2.connect && s2.scan && s2.setupDhcp && s2.dhcpBadge && s2.activeTab && !s2.overflow, JSON.stringify(s2));
    await shot('ui-setup-step2.png');
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await sleep(350);
    const mob = await evalJs(`(() => ({ vw: innerWidth, sw: document.documentElement.scrollWidth, overflow: document.documentElement.scrollWidth > innerWidth + 1, step1: !!document.querySelector('[data-setup-step="password"]'), step2: !!document.querySelector('[data-setup-step="wifi"]'), step3: !!document.querySelector('[data-setup-step="done"]'), path: location.pathname, text: (document.body.innerText || '').replace(/\\s+/g, ' ').slice(0, 100) }))()`);
    check('step 2 at 390px has no page overflow', mob.step2 && !mob.overflow, JSON.stringify(mob));
    await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(200);
    // Refresh /setup directly with session cookie: must stay on wizard (step 2 since wifi still not configured? step 1? loadAll picks step 2 when not pending).
    await send('Page.navigate', { url: base + '/setup' });
    await sleep(1500);
    const reloaded = await evalJs(`({ ok: !!document.querySelector('[data-setup-page]'), path: location.pathname, step1: !!document.querySelector('[data-setup-step="password"]'), step2: !!document.querySelector('[data-setup-step="wifi"]'), step3: !!document.querySelector('[data-setup-step="done"]'), text: (document.body.innerText || '').replace(/\\s+/g, ' ').slice(0, 120) })`);
    check('direct reload /setup with session renders wizard (no login bounce)', reloaded.ok && reloaded.path === '/setup', JSON.stringify(reloaded));

    // ---- AP（有线网口上行 + WiFi AP）模式下的“连接网络”分支与网络页 ----
    const apPanel = await h.startPanel({ adminPassword: 'firerouter-admin', extraEnv: { FIREROUTER_FAKE_NETWORK_MODE: 'wired_ap' } });
    try {
      const apLoginResp = await fetch(apPanel.baseUrl + '/api/auth/login', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username: 'admin', password: 'firerouter-admin' }),
      });
      const apLogin = await apLoginResp.json();
      if (!apLogin.token) throw new Error('ap panel login failed: ' + JSON.stringify(apLogin));
      await send('Network.enable');
      await send('Network.setCookie', { name: 'firerouter_session', value: apLogin.token, url: apPanel.baseUrl });
      await send('Page.navigate', { url: apPanel.baseUrl + '/setup' });
      const apReady = await waitFor(`!!document.querySelector('[data-setup-step="wifi"]')`);
      const apState = await evalJs(`(() => {
        const txt = document.body ? document.body.innerText : '';
        const next = document.querySelector('[data-setup-next]');
        return {
          step2: !!document.querySelector('[data-setup-step="wifi"]'),
          modeCard: !!document.querySelector('[data-setup-mode-card]'),
          apSelected: document.querySelector('[data-setup-mode="wired_ap"]')?.classList.contains('active') || false,
          apForm: !!document.querySelector('[data-setup-ap-form]'),
          apInputs: !!document.querySelector('[data-setup-ap-ssid]') && !!document.querySelector('[data-setup-ap-password]') && !!document.querySelector('[data-setup-ap-channel]'),
          apSsidValue: document.querySelector('[data-setup-ap-ssid]')?.value || '',
          hasModeText: txt.includes('连接网络') && txt.includes('有线网口上行 + WiFi AP') && txt.includes('当前：有线网口上行 + WiFi AP'),
          hasApStaNote: txt.includes('当前硬件不支持') && txt.includes('AP+STA'),
          hasRouterNote: txt.includes('当前设备不适用') && txt.includes('路由模式'),
          nextEnabled: !!next && !next.disabled,
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
          vw: window.innerWidth, sw: document.documentElement.scrollWidth,
        };
      })()`);
      check('AP mode: step 2 selects wired_ap, shows capability cards + AP form, next enabled',
        apReady && apState.step2 && apState.modeCard && apState.apSelected && apState.apForm && apState.apInputs &&
        apState.apSsidValue === 'FireRouter-AP' && apState.hasModeText && apState.hasApStaNote && apState.hasRouterNote && apState.nextEnabled && !apState.overflow,
        JSON.stringify(apState));
      await shot('ui-setup-step2-ap.png');
      await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
      await sleep(350);
      const apMob = await evalJs(`({ vw: innerWidth, sw: document.documentElement.scrollWidth, overflow: document.documentElement.scrollWidth > innerWidth + 1, step2: !!document.querySelector('[data-setup-step="wifi"]') })`);
      check('AP mode: step 2 at 390px has no page overflow', apMob.step2 && !apMob.overflow, JSON.stringify(apMob));
      await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
      await sleep(200);
      await evalJs(`document.querySelector('[data-setup-next]')?.click()`);
      const apDone = await waitFor(`!!document.querySelector('[data-setup-step="done"]')`);
      const apDoneState = await evalJs(`(() => { const txt = document.body ? document.body.innerText : ''; return { done: !!document.querySelector('[data-setup-step="done"]'), hasApSsid: txt.includes('FireRouter-AP'), hasMode: txt.includes('有线网口上行 + WiFi AP'), finish: !!document.querySelector('[data-setup-finish]') && !document.querySelector('[data-setup-finish]').disabled }; })()`);
      check('AP mode: next leads to done step summarizing AP mode', apDone && apDoneState.done && apDoneState.hasApSsid && apDoneState.hasMode && apDoneState.finish, JSON.stringify(apDoneState));
      // 标记初始化完成，避免路由守卫把 /network 重定向回 /setup。
      await fetch(apPanel.baseUrl + '/api/setup/complete', {
        method: 'POST', headers: { 'Content-Type': 'application/json', Cookie: 'firerouter_session=' + apLogin.token }, body: '{}',
      });
      await send('Page.navigate', { url: apPanel.baseUrl + '/network' });
      const netCard = await waitFor(`!!document.querySelector('[data-net-mode-card]')`);
      const netState = await evalJs(`(() => { const txt = document.body ? document.body.innerText : ''; return { card: !!document.querySelector('[data-net-mode-card]'), apForm: !!document.querySelector('[data-ap-form]'), hasApConfig: txt.includes('AP 名称（SSID') && txt.includes('AP 密码（8–63 位）') && txt.includes('切换到有线 AP 模式'), overflow: document.documentElement.scrollWidth > window.innerWidth + 1 }; })()`);
      check('network page renders mode card + AP config form without overflow', netCard && netState.card && netState.apForm && netState.hasApConfig && !netState.overflow, JSON.stringify(netState));
      await shot('ui-network-mode-card.png');
      // 记录停止临时 panel 前的错误数：停止后页面轮询产生的 connection refused 不算页面缺陷。
      consoleErrorsAtCheck = consoleErrors.length;
    } finally {
      await apPanel.stop();
    }

    if (consoleErrorsAtCheck === null) consoleErrorsAtCheck = consoleErrors.length;
    check('no unexpected console errors', consoleErrorsAtCheck === 0, JSON.stringify(consoleErrors.slice(0, consoleErrorsAtCheck)));
  } finally {
    try { ws.close(); } catch {}
    try { proc.kill(); } catch {}
  }
} finally {
  await panel.stop();
}
const failed = results.filter((r) => !r.ok).length;
console.log(`UI_SETUP_SMOKE_DONE total=${results.length} fail=${failed}`);
process.exit(failed ? 1 : 0);
// Focused local UI smoke for firmware OTA (/ota).
// Starts an isolated panel.exe with the fake helper in OTA-supported mode,
// drives real headless Chrome through login → /ota → invalid upload → valid
// synthetic .img.gz upload → confirm modal → 390px layout. No board/network
// changes, no external deps.
import { spawn } from 'node:child_process';
import { mkdtempSync, writeFileSync, mkdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createRequire } from 'node:module';
import zlib from 'node:zlib';
import crypto from 'node:crypto';
const require = createRequire(import.meta.url);
const h = require('../tests/helpers/harness.cjs');

const chrome = process.env.CHROME || 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const outDir = process.env.OUT_DIR || join(process.cwd(), 'dist');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
mkdirSync(outDir, { recursive: true });

function makeOtaImage() {
  const total = 8 * 1024 * 1024;
  const img = Buffer.alloc(total);
  img[510] = 0x55; img[511] = 0xaa;
  const pe = 446;
  img[pe + 4] = 0x83;
  img.writeUInt32LE(8192, pe + 8);
  const count = total / 512 - 8192;
  img.writeUInt32LE(count, pe + 12);
  const sb = 8192 * 512 + 1024;
  img.writeUInt32LE(count / 8, sb + 0x04);
  img.writeUInt32LE(2, sb + 0x18);
  img.writeUInt16LE(0xef53, sb + 0x38);
  img.write('armbi_root', sb + 0x78, 'ascii');
  const gz = zlib.gzipSync(img, { level: 1 });
  return {
    gz,
    gzSha: crypto.createHash('sha256').update(gz).digest('hex'),
    imgSha: crypto.createHash('sha256').update(img).digest('hex'),
  };
}

const otaDir = mkdtempSync(join(tmpdir(), 'firerouter-ota-ui-'));
const panel = await h.startPanel({
  adminPassword: 'firerouter-admin',
  extraEnv: {
    FIREROUTER_OTA_DIR: otaDir,
    FIREROUTER_OTA_MIN_IMAGE_BYTES: String(5 * 1024 * 1024),
    FIREROUTER_FAKE_OTA_FREE_BYTES: String(5 * 1024 * 1024 * 1024),
  },
});
if (!panel.healthy) { console.error('panel failed to start', panel.dump()); await panel.stop(); process.exit(1); }
const base = panel.baseUrl;

const results = [];
const check = (name, ok, detail = '') => {
  results.push({ name, ok: !!ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}: ${name}${detail ? ' — ' + detail : ''}`);
};

let cdpProc = null;
let ws = null;
try {
  const loginResp = await fetch(base + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: 'firerouter-admin' }),
  });
  const login = await loginResp.json();
  if (!login.token) throw new Error('login precondition failed: ' + JSON.stringify(login));

  const cdpPort = Number(process.env.FIREROUTER_CDP_PORT || (9900 + Math.floor(Math.random() * 200)));
  const profile = mkdtempSync(join(tmpdir(), 'cca80-ui-ota-'));
  cdpProc = spawn(chrome, [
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
  if (!wsUrl) throw new Error('chrome devtools not ready');
  ws = new WebSocket(wsUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
  let seq = 0; const pending = new Map(); const consoleErrors = [];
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
  async function waitFor(expression, timeoutMs = 15000) {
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
  const loginInPage = async (url) => {
    await send('Page.navigate', { url });
    await waitFor(`!!document.querySelector('.login-btn')`);
    await evalJs(`(() => {
      const setVal = (el, v) => { const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
      setVal(document.querySelector('input[type=text]'), 'admin');
      setVal(document.querySelector('input[type=password]'), 'firerouter-admin');
      document.querySelector('.login-btn').click();
    })()`);
  };

  try {
    await send('Page.enable'); await send('Runtime.enable'); await send('Log.enable');
    await send('Page.navigate', { url: base + '/login' });
    await waitFor(`!!document.querySelector('.login-btn')`);
    await evalJs(`(() => {
      const setVal = (el, v) => { const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
      setVal(document.querySelector('input[type=text]'), 'admin');
      setVal(document.querySelector('input[type=password]'), 'firerouter-admin');
      document.querySelector('.login-btn').click();
    })()`);
    await waitFor(`location.pathname === '/' && !document.querySelector('.login-btn')`);
    await send('Page.navigate', { url: base + '/ota' });
    const loaded = await waitFor(`!!document.querySelector('[data-ota-page]') && !!document.querySelector('[data-ota-supported]')`);
    check('OTA page loads at /ota', loaded, 'url=' + await evalJs('location.pathname'));

    const initial = await evalJs(`(() => {
      const txt = document.body ? document.body.innerText : '';
      const nav = Array.from(document.querySelectorAll('.sidebar a')).find((a) => a.getAttribute('href') === '/ota');
      return {
        title: document.title,
        supported: (document.querySelector('[data-ota-supported]')?.innerText || '').trim(),
        free: (document.querySelector('[data-ota-free]')?.innerText || '').trim(),
        risk: txt.includes('单分区') && txt.includes('FEL'),
        empty: !!document.querySelector('.ota-empty'),
        nav: !!nav && (nav.innerText || '').includes('固件升级') && nav.classList.contains('active'),
        overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
        vw: window.innerWidth, sw: document.documentElement.scrollWidth
      };
    })()`);
    check('OTA status: supported badge + free space + risk warning + nav active',
      initial.title === 'firerouter · 固件升级' && initial.supported === '支持 OTA' && initial.free === '5.00 GiB' && initial.risk && initial.empty && initial.nav && !initial.overflow,
      JSON.stringify(initial));

    // 1) invalid gzip upload via real XHR → error toast, no staged card
    const invalidRes = await evalJs(`(async () => {
      const input = document.querySelector('[data-ota-file]');
      const dt = new DataTransfer();
      dt.items.add(new File(['not a gzip'], 'bad.img.gz', { type: 'application/gzip' }));
      input.files = dt.files;
      input.dispatchEvent(new Event('change', { bubbles: true }));
      await new Promise((r) => setTimeout(r, 100));
      const btn = document.querySelector('[data-ota-upload]');
      const enabled = btn && !btn.disabled;
      btn.click();
      return { enabled };
    })()`);
    const badToast = await waitFor(`(() => { const t = Array.from(document.querySelectorAll('.toast.err')).map((e) => e.textContent).join(' | '); return t.includes('gzip') ? t : ''; })()`, 10000);
    const afterBad = await evalJs(`({ staged: !!document.querySelector('[data-ota-staged]'), uploading: (document.querySelector('[data-ota-upload]')?.innerText || '').includes('上传并校验') })`);
    check('invalid .img.gz upload shows error toast and keeps no staged firmware', invalidRes.enabled && !!badToast && !afterBad.staged && afterBad.uploading, JSON.stringify({ badToast, afterBad }));

    // 2) valid synthetic .img.gz upload via real XHR → staged card + sha
    const image = makeOtaImage();
    const b64 = image.gz.toString('base64');
    await evalJs(`(async () => {
      const bin = atob(${JSON.stringify(b64)});
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      const input = document.querySelector('[data-ota-file]');
      const dt = new DataTransfer();
      dt.items.add(new File([bytes], 'FIREROUTER_ui_test.img.gz', { type: 'application/gzip' }));
      input.files = dt.files;
      input.dispatchEvent(new Event('change', { bubbles: true }));
      await new Promise((r) => setTimeout(r, 100));
      const btn = document.querySelector('[data-ota-upload]');
      btn.click();
    })()`);
    const stagedOk = await waitFor(`!!document.querySelector('[data-ota-staged]')`, 15000);
    const staged = await evalJs(`(() => {
      const txt = document.body ? document.body.innerText : '';
      const flash = document.querySelector('[data-ota-flash]');
      return {
        sha: (document.querySelector('[data-ota-staged-sha]')?.innerText || '').trim(),
        name: txt.includes('FIREROUTER_ui_test.img.gz'),
        img8m: txt.includes('8.0 MiB'),
        flashEnabled: !!flash && !flash.disabled,
        overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
        vw: window.innerWidth, sw: document.documentElement.scrollWidth
      };
    })()`);
    check('valid upload stages firmware and enables flash button',
      stagedOk && staged.sha === image.gzSha && staged.name && staged.img8m && staged.flashEnabled && !staged.overflow,
      JSON.stringify({ stagedOk, shaMatch: staged.sha === image.gzSha, ...staged }));
    await shot('ui-ota.png');

    // 3) confirm modal: warning text, UPGRADE gate, cancel; never actually flashes
    await evalJs(`document.querySelector('[data-ota-flash]')?.click()`);
    const modalOpen = await waitFor(`!!document.querySelector('[data-ota-modal]')`);
    const modal = await evalJs(`(() => {
      const m = document.querySelector('[data-ota-modal]');
      const ok = document.querySelector('[data-ota-confirm-ok]');
      return {
        open: !!m,
        warn: (m?.innerText || '').includes('严禁断电') && (m?.innerText || '').includes('无 A/B') && (m?.innerText || '').includes('FEL'),
        sha: (m?.innerText || '').includes(${JSON.stringify(image.gzSha)}),
        disabledBefore: ok ? ok.disabled : null
      };
    })()`);
    check('flash confirm modal warns A/B-less risk and requires UPGRADE', modalOpen && modal.open && modal.warn && modal.sha && modal.disabledBefore === true, JSON.stringify(modal));

    // mobile 390px: modal + page no horizontal overflow
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await sleep(350);
    const mobile = await evalJs(`({
      overflow: document.documentElement.scrollWidth > innerWidth + 1,
      vw: innerWidth, sw: document.documentElement.scrollWidth,
      modal: !!document.querySelector('[data-ota-modal]')
    })`);
    check('390px OTA page + confirm modal has no page overflow', mobile.modal && !mobile.overflow, JSON.stringify(mobile));
    await shot('ui-ota-mobile.png');
    await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(200);

    const confirmGate = await evalJs(`(async () => {
      const input = document.querySelector('[data-ota-confirm-input]');
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
      set.call(input, 'UPGRADE');
      input.dispatchEvent(new Event('input', { bubbles: true }));
      await new Promise((r) => setTimeout(r, 80));
      const ok = document.querySelector('[data-ota-confirm-ok]');
      const enabled = ok && !ok.disabled;
      document.querySelector('[data-ota-confirm-cancel]')?.click();
      await new Promise((r) => setTimeout(r, 120));
      return { enabled, closed: !document.querySelector('[data-ota-modal]') };
    })()`);
    check('typing UPGRADE enables confirm but cancel closes modal without flashing', confirmGate.enabled && confirmGate.closed, JSON.stringify(confirmGate));
    const noArm = panel.helperRecords().filter((r) => r.argv[0] === 'ota-arm').length;
    check('UI test did not arm or reboot (no ota-arm/ota-reboot calls)', noArm === 0 && panel.helperRecords().filter((r) => r.argv[0] === 'ota-reboot').length === 0, `ota-arm=${noArm}`);
    const unexpectedErrors = consoleErrors.filter((e) =>
      !/\/iot\/api\/healthz/.test(e) && !/\/api\/ota\/upload/.test(e));
    check('no unexpected console errors (ignore IoT 503 + expected invalid-upload 400)', unexpectedErrors.length === 0, JSON.stringify(unexpectedErrors));
  } finally {
    try { ws.close(); } catch {}
    try { cdpProc && cdpProc.kill(); } catch {}
  }
} finally {
  await panel.stop();
  try { rmSync(otaDir, { recursive: true, force: true }); } catch (_) {}
}

// 4) unsupported state on a second isolated panel
const otaDir2 = mkdtempSync(join(tmpdir(), 'firerouter-ota-ui2-'));
const panel2 = await h.startPanel({
  adminPassword: 'firerouter-admin',
  extraEnv: { FIREROUTER_OTA_DIR: otaDir2, FIREROUTER_FAKE_OTA_SUPPORTED: '0' },
});
try {
  if (!panel2.healthy) throw new Error('panel2 failed to start');
  const chrome2 = spawn(chrome, [
    '--headless=new', '--disable-gpu', '--no-sandbox', `--remote-debugging-port=${Number(process.env.FIREROUTER_CDP_PORT || 9910) + 1}`,
    `--user-data-dir=${mkdtempSync(join(tmpdir(), 'cca80-ui-ota2-'))}`, '--window-size=1280,900', 'about:blank',
  ], { stdio: 'ignore' });
  try {
    let ws2Url = null;
    for (let i = 0; i < 40 && !ws2Url; i++) {
      try {
        const list = await fetch(`http://127.0.0.1:${Number(process.env.FIREROUTER_CDP_PORT || 9910) + 1}/json/list`).then((r) => r.json());
        ws2Url = list.find((t) => t.type === 'page')?.webSocketDebuggerUrl;
      } catch {}
      if (!ws2Url) await sleep(250);
    }
    if (!ws2Url) throw new Error('chrome2 devtools not ready');
    const ws2 = new WebSocket(ws2Url);
    await new Promise((res, rej) => { ws2.onopen = res; ws2.onerror = rej; });
    let seq2 = 0; const pend2 = new Map();
    ws2.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pend2.has(msg.id)) { const { res, rej } = pend2.get(msg.id); pend2.delete(msg.id); msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result); }
    };
    const send2 = (method, params = {}) => new Promise((res, rej) => { const id = ++seq2; pend2.set(id, { res, rej }); ws2.send(JSON.stringify({ id, method, params })); });
    const eval2 = async (expression) => (await send2('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })).result?.value;
    await send2('Page.enable'); await send2('Runtime.enable');
    await send2('Page.navigate', { url: panel2.baseUrl + '/login' });
    for (let i = 0; i < 40; i++) { await sleep(250); if (await eval2(`!!document.querySelector('.login-btn')`)) break; }
    await eval2(`(() => {
      const setVal = (el, v) => { const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
      setVal(document.querySelector('input[type=text]'), 'admin');
      setVal(document.querySelector('input[type=password]'), 'firerouter-admin');
      document.querySelector('.login-btn').click();
    })()`);
    for (let i = 0; i < 40; i++) { await sleep(250); if (await eval2(`location.pathname === '/' && !document.querySelector('.login-btn')`)) break; }
    await send2('Page.navigate', { url: panel2.baseUrl + '/ota' });
    for (let i = 0; i < 40; i++) { await sleep(250); if (await eval2(`!!document.querySelector('[data-ota-page]') && !!document.querySelector('[data-ota-supported]')`)) break; }
    const un = await eval2(`({
      unsupported: !!document.querySelector('[data-ota-unsupported]'),
      badge: (document.querySelector('[data-ota-supported]')?.innerText || '').trim(),
      uploadDisabled: !!document.querySelector('[data-ota-upload]')?.disabled
    })`);
    check('unsupported OTA status shows warning and disables upload', un.unsupported && un.badge === '未启用 OTA' && un.uploadDisabled, JSON.stringify(un));
    try { ws2.close(); } catch {}
  } finally {
    try { chrome2.kill(); } catch {}
  }
} finally {
  await panel2.stop();
  try { rmSync(otaDir2, { recursive: true, force: true }); } catch (_) {}
}

const failed = results.filter((r) => !r.ok).length;
console.log(`UI_OTA_SMOKE_DONE total=${results.length} fail=${failed}`);
process.exit(failed ? 1 : 0);
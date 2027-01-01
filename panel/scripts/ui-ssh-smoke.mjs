// Focused local UI smoke for SSH configuration (/ssh).
// Starts an isolated panel.exe with a persistent fake-helper SSH state,
// drives real headless Chrome through login → /ssh → config save → invalid port
// → add/duplicate/delete authorized key → root password → service controls
// → 390px layout, then checks unsupported-sshd state on a second panel.
import { spawn } from 'node:child_process';
import { mkdtempSync, writeFileSync, mkdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createRequire } from 'node:module';
import crypto from 'node:crypto';
const require = createRequire(import.meta.url);
const h = require('../tests/helpers/harness.cjs');

const chrome = process.env.CHROME || 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const outDir = process.env.OUT_DIR || join(process.cwd(), 'dist');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
mkdirSync(outDir, { recursive: true });

function makeKey(comment) {
  const { publicKey } = crypto.generateKeyPairSync('ed25519');
  const spki = publicKey.export({ type: 'spki', format: 'der' });
  const raw = spki.subarray(spki.length - 32);
  const str = (s) => {
    const b = Buffer.from(s);
    const len = Buffer.alloc(4);
    len.writeUInt32BE(b.length);
    return Buffer.concat([len, b]);
  };
  const blob = Buffer.concat([str('ssh-ed25519'), str(raw)]);
  return {
    line: `ssh-ed25519 ${blob.toString('base64')} ${comment}`,
    fingerprint: 'SHA256:' + crypto.createHash('sha256').update(blob).digest('base64').replace(/=+$/, ''),
  };
}

const stateDir = mkdtempSync(join(tmpdir(), 'cca80-ssh-ui-'));
const stateFile = join(stateDir, 'state.json');
writeFileSync(stateFile, JSON.stringify({ root_password_set: false, password_authentication: true, permit_root_login: 'yes' }), 'utf8');
const panel = await h.startPanel({
  adminPassword: 'firerouter-admin',
  extraEnv: { FIREROUTER_FAKE_SSH_STATE: stateFile },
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

  const cdpPort = Number(process.env.FIREROUTER_CDP_PORT || (10100 + Math.floor(Math.random() * 200)));
  const profile = mkdtempSync(join(tmpdir(), 'cca80-ui-ssh-'));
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
  const setInput = (sel, val) => evalJs(`(() => {
    const el = document.querySelector(${JSON.stringify(sel)});
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    set.call(el, ${JSON.stringify(String(val))});
    el.dispatchEvent(new Event('input', { bubbles: true }));
  })()`);
  const setTextarea = (sel, val) => evalJs(`(() => {
    const el = document.querySelector(${JSON.stringify(sel)});
    const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set;
    set.call(el, ${JSON.stringify(val)});
    el.dispatchEvent(new Event('input', { bubbles: true }));
  })()`);
  const setSelect = (sel, val) => evalJs(`(() => {
    const el = document.querySelector(${JSON.stringify(sel)});
    const set = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set;
    set.call(el, ${JSON.stringify(val)});
    el.dispatchEvent(new Event('change', { bubbles: true }));
  })()`);
  const setCheck = (sel, val) => evalJs(`(() => {
    const el = document.querySelector(${JSON.stringify(sel)});
    if (el.checked !== ${val ? 'true' : 'false'}) el.click();
  })()`);
  const clearToasts = () => evalJs(`document.querySelectorAll('.toast').forEach((e) => e.remove())`);
  const toastText = (kind = '') => `Array.from(document.querySelectorAll('.toast${kind ? '.' + kind : ''}')).map((e) => e.textContent).join(' | ')`;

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
    await send('Page.navigate', { url: base + '/ssh' });
    const loaded = await waitFor(`!!document.querySelector('[data-ssh-page]') && !!document.querySelector('[data-ssh-supported]')`);
    check('SSH page loads at /ssh', loaded, 'url=' + await evalJs('location.pathname'));

    const initial = await evalJs(`(() => {
      const txt = document.body ? document.body.innerText : '';
      const nav = Array.from(document.querySelectorAll('.sidebar a')).find((a) => a.getAttribute('href') === '/ssh');
      const group = nav ? nav.closest('.nav-subgroup') : null;
      return {
        title: document.title,
        supported: (document.querySelector('[data-ssh-supported]')?.innerText || '').trim(),
        active: (document.querySelector('[data-ssh-active]')?.innerText || '').trim(),
        enabled: (document.querySelector('[data-ssh-enabled]')?.innerText || '').trim(),
        port: (document.querySelector('[data-ssh-current-port]')?.innerText || '').trim(),
        managed: (document.querySelector('[data-ssh-managed]')?.innerText || '').trim(),
        permit: (document.querySelector('[data-ssh-current-permit]')?.innerText || '').trim(),
        rootPw: (document.querySelector('[data-ssh-root-pw-state]')?.innerText || '').trim(),
        keysEmpty: !!document.querySelector('[data-ssh-keys-empty]'),
        keysCount: (document.querySelector('[data-ssh-keys-count]')?.innerText || '').trim(),
        hostFp: (document.querySelector('.ssh-host-row .ssh-fp')?.innerText || '').trim(),
        intro: txt.includes('/root/.ssh/authorized_keys') && txt.includes('镜像') && txt.includes('不预置'),
        nav: !!nav && (nav.innerText || '').includes('SSH 配置') && nav.classList.contains('active') && !!group && (group.innerText || '').includes('系统设置'),
        overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
        vw: window.innerWidth, sw: document.documentElement.scrollWidth
      };
    })()`);
    check('SSH status renders: service active/enabled, port 22, empty keys, host fingerprint, nav under 系统设置',
      initial.title === 'firerouter · SSH 配置' && initial.supported === '已安装 sshd' && initial.active.includes('运行中') &&
      initial.enabled === '已启用' && initial.port === '22' && initial.managed === '系统默认配置' &&
      initial.permit.includes('允许密码') && initial.rootPw === '未设置/已锁定' && initial.keysEmpty && initial.keysCount === '0 个' &&
      initial.hostFp.startsWith('SHA256:') && initial.intro && initial.nav && !initial.overflow,
      JSON.stringify(initial));

    // 1) 修改配置：端口 2222 + 仅公钥 + 关闭密码登录（未加公钥时提示风险）
    await setInput('[data-ssh-port]', '2222');
    await setSelect('[data-ssh-permit-root]', 'prohibit-password');
    await setCheck('[data-ssh-password-auth]', false);
    await sleep(150);
    const risk = await evalJs(`({ text: (document.querySelector('[data-ssh-risk]')?.innerText || ''), pub: document.querySelector('[data-ssh-pubkey-auth]')?.checked })`);
    check('risk hint appears when password auth off and no authorized keys', risk.text.includes('尚未添加任何公钥') && risk.pub === true, JSON.stringify(risk));
    await evalJs(`document.querySelector('[data-ssh-save]').click()`);
    const saved = await waitFor(`document.querySelector('[data-ssh-current-port]')?.innerText.trim() === '2222'`, 10000);
    const afterSave = await evalJs(`({
      port: (document.querySelector('[data-ssh-current-port]')?.innerText || '').trim(),
      managed: (document.querySelector('[data-ssh-managed]')?.innerText || '').trim(),
      permit: (document.querySelector('[data-ssh-current-permit]')?.innerText || '').trim(),
      pw: (document.querySelector('[data-ssh-current-password]')?.innerText || '').trim(),
      pub: (document.querySelector('[data-ssh-current-pubkey]')?.innerText || '').trim(),
      toast: ${toastText('ok')}
    })`);
    const cfgCall = panel.helperRecords().filter((r) => r.argv[0] === 'ssh-config-set').pop();
    check('save SSH config forwards args, updates status to managed drop-in',
      saved && afterSave.port === '2222' && afterSave.managed === '面板托管的 drop-in' && afterSave.permit.includes('仅公钥登录') &&
      afterSave.pw === '禁止' && afterSave.pub === '允许' && afterSave.toast.includes('SSH 配置已保存并生效') &&
      JSON.stringify(cfgCall.argv.slice(1)) === JSON.stringify(['--port', '2222', '--permit-root-login', 'prohibit-password', '--password-auth', 'false', '--pubkey-auth', 'true']),
      JSON.stringify({ afterSave, argv: cfgCall.argv }));

    // 2) 非法端口 80 被后端拒绝（toast 展示冲突原因，状态保持 2222）
    await clearToasts();
    await setInput('[data-ssh-port]', '80');
    await evalJs(`document.querySelector('[data-ssh-save]').click()`);
    const badPortToast = await waitFor(`(() => { const t = ${toastText('err')}; return t.includes('80 端口') ? t : ''; })()`, 8000);
    const portAfterBad = await evalJs(`({ cur: (document.querySelector('[data-ssh-current-port]')?.innerText || '').trim(), form: document.querySelector('[data-ssh-port]')?.value })`);
    check('port 80 rejected by API with readable error; effective config unchanged', !!badPortToast && portAfterBad.cur === '2222' && portAfterBad.form === '80', JSON.stringify({ badPortToast, portAfterBad }));
    await setInput('[data-ssh-port]', '2222');

    // 3) 添加公钥 → 展示指纹/类型/注释；重复添加跳过
    const key = makeKey('hxp@ui-test');
    await setTextarea('[data-ssh-key-input]', key.line);
    await clearToasts();
    await evalJs(`document.querySelector('[data-ssh-key-add]').click()`);
    const keyAdded = await waitFor(`!!document.querySelector('[data-ssh-key-row]') && document.querySelectorAll('[data-ssh-key-row]').length === 1`, 10000);
    const keyState = await evalJs(`({
      fp: (document.querySelector('.ssh-key-table .ssh-fp')?.innerText || '').trim(),
      type: (document.querySelector('.ssh-key-table .badge')?.innerText || '').trim(),
      comment: (document.querySelector('.ssh-comment')?.innerText || '').trim(),
      count: (document.querySelector('[data-ssh-keys-count]')?.innerText || '').trim(),
      input: document.querySelector('[data-ssh-key-input]')?.value,
      toast: ${toastText('ok')}
    })`);
    check('add authorized key shows fingerprint/type/comment and clears input',
      keyAdded && keyState.fp === key.fingerprint && keyState.type === 'ssh-ed25519' && keyState.comment === 'hxp@ui-test' &&
      keyState.count === '1 个' && keyState.input === '' && keyState.toast.includes('已添加 1 个公钥'),
      JSON.stringify({ keyState, expectedFp: key.fingerprint }));
    await shot('ui-ssh.png');

    await setTextarea('[data-ssh-key-input]', key.line);
    await clearToasts();
    await evalJs(`document.querySelector('[data-ssh-key-add]').click()`);
    const dupToast = await waitFor(`(() => { const t = ${toastText('ok')}; return t.includes('公钥已存在') ? t : ''; })()`, 8000);
    const dupCount = await evalJs(`document.querySelectorAll('[data-ssh-key-row]').length`);
    check('duplicate authorized key skipped idempotently', !!dupToast && dupCount === 1, JSON.stringify({ dupToast, dupCount }));

    // 4) root 密码：不一致提示；正确设置后状态变为已设置、输入框清空、helper 收到 base64
    const secret = 'RootPass#2026';
    await setInput('[data-ssh-root-pw]', secret);
    await setInput('[data-ssh-root-pw2]', 'different#2026');
    await clearToasts();
    await evalJs(`document.querySelector('[data-ssh-root-pw-submit]').click()`);
    const mismatchToast = await waitFor(`(() => { const t = ${toastText('err')}; return t.includes('不一致') ? t : ''; })()`, 6000);
    check('root password mismatch blocked client-side', !!mismatchToast, JSON.stringify({ mismatchToast }));
    await setInput('[data-ssh-root-pw]', secret);
    await setInput('[data-ssh-root-pw2]', secret);
    await clearToasts();
    await evalJs(`document.querySelector('[data-ssh-root-pw-submit]').click()`);
    const pwToast = await waitFor(`(() => { const t = ${toastText('ok')}; return t.includes('root 密码已更新') ? t : ''; })()`, 10000);
    const pwState = await evalJs(`({
      state: (document.querySelector('[data-ssh-root-pw-state]')?.innerText || '').trim(),
      pw: document.querySelector('[data-ssh-root-pw]')?.value,
      pw2: document.querySelector('[data-ssh-root-pw2]')?.value,
      bodyHasSecret: document.body.innerText.includes(${JSON.stringify(secret)})
    })`);
    const pwCall = panel.helperRecords().filter((r) => r.argv[0] === 'ssh-root-password').pop();
    const pwIdx = pwCall ? pwCall.argv.indexOf('--password-b64') : -1;
    const decodedPw = pwIdx > 0 ? Buffer.from(pwCall.argv[pwIdx + 1], 'base64').toString('utf8') : '';
    check('root password set: status updated, fields cleared, helper got base64, plaintext not in DOM/log',
      !!pwToast && pwState.state === '已设置' && pwState.pw === '' && pwState.pw2 === '' && !pwState.bodyHasSecret &&
      decodedPw === secret && !JSON.stringify(panel.helperRecords()).includes(secret),
      JSON.stringify({ pwToast, pwState, argvPwB64: pwCall ? pwCall.argv[pwIdx + 1] : '' }));

    // 5) 服务控制：停止/启动/取消自启/启用自启
    const clickAndWait = async (btnSel, cond) => {
      await clearToasts();
      await evalJs(`document.querySelector(${JSON.stringify(btnSel)}).click()`);
      return waitFor(cond, 10000);
    };
    const stopped = await clickAndWait('[data-ssh-service-stop]', `document.querySelector('[data-ssh-active]')?.innerText.includes('已停止')`);
    const stopDisabled = await evalJs(`({ startDisabled: document.querySelector('[data-ssh-service-start]')?.disabled, stopDisabled: document.querySelector('[data-ssh-service-stop]')?.disabled })`);
    const started = await clickAndWait('[data-ssh-service-start]', `document.querySelector('[data-ssh-active]')?.innerText.includes('运行中')`);
    const disabledAuto = await clickAndWait('[data-ssh-service-enable-toggle]', `document.querySelector('[data-ssh-enabled]')?.innerText.includes('未启用')`);
    const enabledAuto = await clickAndWait('[data-ssh-service-enable-toggle]', `document.querySelector('[data-ssh-enabled]')?.innerText.includes('已启用')`);
    const svcArgs = panel.helperRecords().filter((r) => r.argv[0] === 'ssh-service').map((r) => r.argv.slice(1));
    check('service controls stop/start/disable auto-start/enable auto-start update UI and helper args',
      stopped && !!stopDisabled && stopDisabled.startDisabled === false && stopDisabled.stopDisabled === true && started && disabledAuto && enabledAuto &&
      JSON.stringify(svcArgs) === JSON.stringify([['--action', 'stop'], ['--action', 'start'], ['--action', 'disable'], ['--action', 'enable']]),
      JSON.stringify({ stopped, started, disabledAuto, enabledAuto, stopDisabled, svcArgs }));

    // 6) 移动端 390px：有公钥表格时页面不横向溢出（表格内部滚动）
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await sleep(350);
    const mobile = await evalJs(`(() => {
      const wrap = document.querySelector('.ssh-key-table-wrap');
      return {
        overflow: document.documentElement.scrollWidth > innerWidth + 1,
        vw: innerWidth, sw: document.documentElement.scrollWidth,
        tableRows: document.querySelectorAll('[data-ssh-key-row]').length,
        wrapScroll: wrap ? { sw: wrap.scrollWidth, cw: wrap.clientWidth } : null
      };
    })()`);
    check('390px SSH page has no page overflow while authorized-key table scrolls internally',
      mobile.tableRows === 1 && !mobile.overflow && !!mobile.wrapScroll && mobile.wrapScroll.sw >= mobile.wrapScroll.cw,
      JSON.stringify(mobile));
    await shot('ui-ssh-mobile.png');
    await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(200);

    // 7) 删除公钥：确认提示包含指纹，确认后列表清空
    await evalJs(`window.__confirmText = ''; window.confirm = (m) => { window.__confirmText = m; return true; };`);
    await clearToasts();
    await evalJs(`document.querySelector('[data-ssh-key-remove]').click()`);
    const keyRemoved = await waitFor(`!!document.querySelector('[data-ssh-keys-empty]')`, 10000);
    const removedState = await evalJs(`({
      confirmText: window.__confirmText,
      count: (document.querySelector('[data-ssh-keys-count]')?.innerText || '').trim(),
      empty: !!document.querySelector('[data-ssh-keys-empty]'),
      toast: ${toastText('ok')}
    })`);
    check('delete authorized key asks confirmation with fingerprint and clears list',
      keyRemoved && removedState.confirmText.includes(key.fingerprint) && removedState.count === '0 个' && removedState.empty && removedState.toast.includes('已删除 SSH 公钥'),
      JSON.stringify(removedState));

    const unexpectedErrors = consoleErrors.filter((e) =>
      !/\/iot\/api\/healthz/.test(e) && !/\/api\/ssh\/config/.test(e));
    check('no unexpected console errors (ignore IoT 503 + expected invalid-config 400)', unexpectedErrors.length === 0, JSON.stringify(unexpectedErrors));
  } finally {
    try { ws.close(); } catch {}
    try { cdpProc && cdpProc.kill(); } catch {}
  }
} finally {
  await panel.stop();
  try { rmSync(stateDir, { recursive: true, force: true }); } catch (_) {}
}

// 8) unsupported sshd state on a second isolated panel
const panel2 = await h.startPanel({
  adminPassword: 'firerouter-admin',
  extraEnv: { FIREROUTER_FAKE_SSH_SUPPORTED: '0' },
});
try {
  if (!panel2.healthy) throw new Error('panel2 failed to start');
  const chrome2 = spawn(chrome, [
    '--headless=new', '--disable-gpu', '--no-sandbox', `--remote-debugging-port=${Number(process.env.FIREROUTER_CDP_PORT || 10110) + 2}`,
    `--user-data-dir=${mkdtempSync(join(tmpdir(), 'cca80-ui-ssh2-'))}`, '--window-size=1280,900', 'about:blank',
  ], { stdio: 'ignore' });
  try {
    const port2 = Number(process.env.FIREROUTER_CDP_PORT || 10110) + 2;
    let ws2Url = null;
    for (let i = 0; i < 40 && !ws2Url; i++) {
      try {
        const list = await fetch(`http://127.0.0.1:${port2}/json/list`).then((r) => r.json());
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
    await send2('Page.navigate', { url: panel2.baseUrl + '/ssh' });
    for (let i = 0; i < 40; i++) { await sleep(250); if (await eval2(`!!document.querySelector('[data-ssh-page]') && !!document.querySelector('[data-ssh-supported]')`)) break; }
    const un = await eval2(`({
      unsupported: !!document.querySelector('[data-ssh-unsupported]'),
      badge: (document.querySelector('[data-ssh-supported]')?.innerText || '').trim(),
      saveDisabled: !!document.querySelector('[data-ssh-save]')?.disabled,
      addDisabled: !!document.querySelector('[data-ssh-key-add]')?.disabled,
      startDisabled: !!document.querySelector('[data-ssh-service-start]')?.disabled,
      pwDisabled: !!document.querySelector('[data-ssh-root-pw-submit]')?.disabled
    })`);
    check('unsupported sshd shows warning and disables SSH controls',
      un.unsupported && un.badge === '不可用' && un.saveDisabled && un.addDisabled && un.startDisabled && un.pwDisabled, JSON.stringify(un));
    try { ws2.close(); } catch {}
  } finally {
    try { chrome2.kill(); } catch {}
  }
} finally {
  await panel2.stop();
}

const failed = results.filter((r) => !r.ok).length;
console.log(`UI_SSH_SMOKE_DONE total=${results.length} fail=${failed}`);
process.exit(failed ? 1 : 0);
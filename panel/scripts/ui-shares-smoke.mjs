// Focused local UI smoke for unified Share Management (/shares: Samba + WebDAV).
// Starts an isolated panel.exe with a persistent fake-helper share state, drives real
// headless Chrome through login → /shares → protocol settings → users → shares
// → 390px layout, then checks unsupported Samba/WebDAV state on a second panel.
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

const stateDir = mkdtempSync(join(tmpdir(), 'firerouter-shares-ui-'));
const stateFile = join(stateDir, 'state.json');
const panel = await h.startPanel({
  adminPassword: 'firerouter-admin',
  extraEnv: { FIREROUTER_FAKE_SHARES_STATE: stateFile },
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

  const cdpPort = Number(process.env.FIREROUTER_CDP_PORT || (10500 + Math.floor(Math.random() * 200)));
  const profile = mkdtempSync(join(tmpdir(), 'cca80-ui-shares-'));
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
      await sleep(200);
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
  const click = (sel) => evalJs(`document.querySelector(${JSON.stringify(sel)}).click()`);
  const txt = (sel) => `(document.querySelector(${JSON.stringify(sel)})?.innerText || '').trim()`;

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
  await send('Page.navigate', { url: base + '/shares' });
  const loaded = await waitFor(`!!document.querySelector('[data-shares-page]') && !!document.querySelector('[data-shares-samba-badge]')`);
  check('share page loads at /shares', loaded, 'url=' + await evalJs('location.pathname'));

  const initial = await evalJs(`(() => {
    const txt = document.body ? document.body.innerText : '';
    const nav = Array.from(document.querySelectorAll('.sidebar a')).find((a) => a.getAttribute('href') === '/shares');
    return {
      title: document.title,
      sambaBadge: ${txt('[data-shares-samba-badge]')},
      webdavBadge: ${txt('[data-shares-webdav-badge]')},
      overall: ${txt('[data-shares-overall-badge]')},
      usersCount: ${txt('[data-shares-users-count]')},
      sharesCount: ${txt('[data-shares-shares-count]')},
      usersEmpty: !!document.querySelector('[data-shares-users-empty]'),
      sharesEmpty: !!document.querySelector('[data-shares-empty]'),
      intro: txt.includes('配置一次') && txt.includes('Samba') && txt.includes('WebDAV') && txt.includes('\\\\') && txt.includes('http://'),
      nav: !!nav && (nav.innerText || '').includes('共享管理') && nav.classList.contains('active'),
      overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
      vw: window.innerWidth, sw: document.documentElement.scrollWidth
    };
  })()`);
  check('share page initial state: stopped badges, empty users/shares, unified intro, sidebar active, no overflow',
    initial.title === 'firerouter · 共享管理' && initial.sambaBadge === '已停止' && initial.webdavBadge === '已停止' &&
    initial.overall === '全部未启用' && initial.usersCount === '0 个' && initial.sharesCount === '0 个' &&
    initial.usersEmpty && initial.sharesEmpty && initial.intro && initial.nav && !initial.overflow,
    JSON.stringify(initial));

  // 1) 协议设置：启用 Samba + WebDAV，端口 8082
  await setCheck('[data-shares-samba-enabled]', true);
  await setCheck('[data-shares-webdav-enabled]', true);
  await setInput('[data-shares-webdav-port]', '8082');
  await clearToasts();
  await click('[data-shares-settings-save]');
  const settingsSaved = await waitFor(`(${txt('[data-shares-samba-badge]')}).includes('运行中') && (${txt('[data-shares-webdav-badge]')}).includes('运行中')`, 10000);
  const afterSettings = await evalJs(`({
    samba: ${txt('[data-shares-samba-badge]')}, webdav: ${txt('[data-shares-webdav-badge]')},
    overall: ${txt('[data-shares-overall-badge]')},
    sambaOn: document.querySelector('[data-shares-samba-enabled]')?.checked,
    webdavOn: document.querySelector('[data-shares-webdav-enabled]')?.checked,
    port: document.querySelector('[data-shares-webdav-port]')?.value,
    toast: ${toastText('ok')}
  })`);
  const settingsCalls = () => panel.helperRecords().filter((r) => r.argv[0] === 'share-settings-set');
  const sc = settingsCalls();
  check('protocol settings save: both services active, port 8082, overall badge and helper args',
    settingsSaved && afterSettings.samba.includes('运行中') && afterSettings.webdav.includes('运行中') &&
    afterSettings.overall === 'SMB + WebDAV 运行中' && afterSettings.sambaOn && afterSettings.webdavOn &&
    afterSettings.port === '8082' && afterSettings.toast.includes('协议设置已保存并生效') &&
    JSON.stringify(sc[sc.length - 1].argv.slice(1)) === JSON.stringify(['--samba-enabled', 'true', '--webdav-enabled', 'true', '--webdav-port', '8082']),
    JSON.stringify({ afterSettings, argv: sc[sc.length - 1]?.argv }));

  // 2) 保留端口 80 被前端拦截，不调用 helper
  await clearToasts();
  await setInput('[data-shares-webdav-port]', '80');
  const beforeBadPort = settingsCalls().length;
  await click('[data-shares-settings-save]');
  const badPortToast = await waitFor(`(() => { const t = ${toastText('err')}; return t.includes('保留端口') ? t : ''; })()`, 6000);
  check('reserved WebDAV port 80 rejected client-side without helper call',
    !!badPortToast && settingsCalls().length === beforeBadPort, JSON.stringify({ badPortToast }));
  await setInput('[data-shares-webdav-port]', '8082');

  // 3) 添加用户 alice / bob
  const pwAlice = 'AliceSecret#2026';
  const pwBob = 'BobSecret#2026';
  await clearToasts();
  await click('[data-shares-user-add]');
  await waitFor(`!!document.querySelector('[data-share-user-modal]')`);
  await setInput('[data-share-user-username]', 'alice');
  await setInput('[data-share-user-password-input]', pwAlice);
  await setInput('[data-share-user-password2]', 'different#2026');
  await clearToasts();
  await click('[data-share-user-submit]');
  const mismatch = await waitFor(`(${txt('[data-share-modal-error]')}).includes('不一致')`, 5000);
  check('user modal blocks mismatched passwords', !!mismatch, await evalJs(txt('[data-share-modal-error]')));
  await setInput('[data-share-user-password2]', pwAlice);
  await clearToasts();
  await click('[data-share-user-submit]');
  const aliceAdded = await waitFor(`!!document.querySelector('[data-share-user-row="alice"]') && !document.querySelector('[data-share-user-modal]')`, 10000);
  const userCalls = () => panel.helperRecords().filter((r) => r.argv[0] === 'share-user-set');
  const aliceCall = userCalls().pop();
  const alicePwIdx = aliceCall ? aliceCall.argv.indexOf('--password-b64') : -1;
  const aliceState = await evalJs(`({
    count: ${txt('[data-shares-users-count]')},
    bodyHasPw: document.body.innerText.includes(${JSON.stringify(pwAlice)}),
    toast: ${toastText('ok')}
  })`);
  check('add alice: row + count updated, modal closed, password never echoed in DOM/helper argv',
    aliceAdded && aliceState.count === '1 个' && !aliceState.bodyHasPw && aliceState.toast.includes('共享用户已创建') &&
    alicePwIdx > 0 && Buffer.from(aliceCall.argv[alicePwIdx + 1], 'base64').toString('utf8') === pwAlice &&
    !JSON.stringify(panel.helperRecords()).includes(pwAlice) &&
    JSON.stringify(aliceCall.argv.slice(1, 5)) === JSON.stringify(['--username', 'alice', '--create', 'true']),
    JSON.stringify({ aliceState, argv: aliceCall?.argv }));

  await clearToasts();
  await click('[data-shares-user-add]');
  await waitFor(`!!document.querySelector('[data-share-user-modal]')`);
  await setInput('[data-share-user-username]', 'bob');
  await setInput('[data-share-user-password-input]', pwBob);
  await setInput('[data-share-user-password2]', pwBob);
  await clearToasts();
  await click('[data-share-user-submit]');
  const bobAdded = await waitFor(`!!document.querySelector('[data-share-user-row="bob"]') && !document.querySelector('[data-share-user-modal]')`, 10000);
  check('add bob: two users listed', bobAdded && (await evalJs(txt('[data-shares-users-count]'))) === '2 个', await evalJs(txt('[data-shares-users-count]')));

  // 4) 重复用户 → 弹窗内错误提示，不关闭弹窗
  await clearToasts();
  await click('[data-shares-user-add]');
  await waitFor(`!!document.querySelector('[data-share-user-modal]')`);
  await setInput('[data-share-user-username]', 'alice');
  await setInput('[data-share-user-password-input]', 'Another#2026');
  await setInput('[data-share-user-password2]', 'Another#2026');
  await click('[data-share-user-submit]');
  const dupErr = await waitFor(`(${txt('[data-share-modal-error]')}).includes('已存在')`, 10000);
  const dupModal = await evalJs(`({ open: !!document.querySelector('[data-share-user-modal]'), err: ${txt('[data-share-modal-error]')}, count: ${txt('[data-shares-users-count]')} })`);
  check('duplicate user rejected with readable inline error; modal stays open; list unchanged',
    !!dupErr && dupModal.open && dupModal.err.includes('已存在') && dupModal.count === '2 个', JSON.stringify(dupModal));
  await clearToasts();
  await click('[data-share-user-cancel]');
  await waitFor(`!document.querySelector('[data-share-user-modal]')`);

  // 5) 重置 alice 密码
  const pwAlice2 = 'AliceNewPass#2026';
  await clearToasts();
  await click('[data-share-user-password="alice"]');
  await waitFor(`!!document.querySelector('[data-share-user-modal]')`);
  await setInput('[data-share-user-password-input]', pwAlice2);
  await setInput('[data-share-user-password2]', pwAlice2);
  await click('[data-share-user-submit]');
  const resetOk = await waitFor(`!document.querySelector('[data-share-user-modal]') && (${toastText('ok')}).includes('密码已更新')`, 10000);
  const resetCall = userCalls().pop();
  const resetPwIdx = resetCall ? resetCall.argv.indexOf('--password-b64') : -1;
  check('reset alice password: modal closes, helper --create false with new base64, no plaintext leak',
    resetOk && JSON.stringify(resetCall.argv.slice(1, 5)) === JSON.stringify(['--username', 'alice', '--create', 'false']) &&
    resetPwIdx > 0 && Buffer.from(resetCall.argv[resetPwIdx + 1], 'base64').toString('utf8') === pwAlice2 &&
    !(await evalJs(`document.body.innerText.includes(${JSON.stringify(pwAlice2)})`)) &&
    !JSON.stringify(panel.helperRecords()).includes(pwAlice2),
    JSON.stringify(resetCall?.argv));

  // 6) 新建共享 media：名称自动带出默认路径，alice 默认读写，bob 设为只读
  await clearToasts();
  await click('[data-share-add]');
  await waitFor(`!!document.querySelector('[data-share-modal]')`);
  await setInput('[data-share-name]', 'media');
  await sleep(150);
  const autoPath = await evalJs(`document.querySelector('[data-share-path]')?.value`);
  await setInput('[data-share-comment]', '家庭影音');
  await setSelect('[data-share-acl-select="bob"]', 'ro');
  await clearToasts();
  await click('[data-share-submit]');
  const shareCreated = await waitFor(`!!document.querySelector('[data-share-row="media"]') && !document.querySelector('[data-share-modal]')`, 10000);
  const shareState = await evalJs(`({
    count: ${txt('[data-shares-shares-count]')},
    smb: (document.querySelector('[data-share-smb-url="media"]')?.innerText || '').trim(),
    dav: (document.querySelector('[data-share-webdav-url="media"]')?.innerText || '').trim(),
    aclAlice: (document.querySelector('[data-share-acl-badge="media:alice"]')?.innerText || '').trim(),
    aclBob: (document.querySelector('[data-share-acl-badge="media:bob"]')?.innerText || '').trim(),
    aliceGranted: (document.querySelector('[data-share-user-row="alice"]')?.innerText || ''),
    rowText: (document.querySelector('[data-share-row="media"]')?.innerText || ''),
    toast: ${toastText('ok')}
  })`);
  const shareCalls = () => panel.helperRecords().filter((r) => r.argv[0] === 'share-set');
  const createCall = shareCalls().pop();
  let createAcl = null;
  try { createAcl = JSON.parse(Buffer.from(createCall.argv[createCall.argv.indexOf('--acl-b64') + 1], 'base64').toString('utf8')); } catch {}
  const createChecks = {
    autoPath: autoPath === '/srv/shares/media',
    created: !!shareCreated,
    count: shareState.count === '1 个',
    smbEnd: shareState.smb.endsWith('\\media'),
    smbStart: shareState.smb.startsWith('\\\\'),
    dav: shareState.dav.includes(':8082/media/'),
    aclAlice: shareState.aclAlice.includes('alice') && shareState.aclAlice.includes('读写'),
    aclBob: shareState.aclBob.includes('bob') && shareState.aclBob.includes('只读'),
    aliceGranted: shareState.aliceGranted.includes('media（读写）'),
    rowText: shareState.rowText.includes('家庭影音'),
    toast: shareState.toast.includes('已同时发布到 Samba 与 WebDAV'),
    argvHead: JSON.stringify(createCall.argv.slice(1, 6)) === JSON.stringify(['--id', '', '--name', 'media', '--path']),
    argvAcl: JSON.stringify(createAcl) === JSON.stringify({ alice: 'rw', bob: 'ro' }),
  };
  check('create share: default path auto-filled, SMB/WebDAV URLs include port 8082, per-user ACL badges shown once for both protocols',
    Object.values(createChecks).every(Boolean),
    JSON.stringify({ autoPath, shareState, argv: createCall?.argv, createChecks, createAcl }));

  // 7) 新建重名共享 → 弹窗内展示后端 409 错误
  await clearToasts();
  await click('[data-share-add]');
  await waitFor(`!!document.querySelector('[data-share-modal]')`);
  await setInput('[data-share-name]', 'media');
  await sleep(120);
  await setInput('[data-share-comment]', 'dup');
  await click('[data-share-submit]');
  const dupShareErr = await waitFor(`(${txt('[data-share-modal-error]')}).includes('已存在')`, 10000);
  const dupShareModal = await evalJs(`({ open: !!document.querySelector('[data-share-modal]'), err: ${txt('[data-share-modal-error]')}, count: ${txt('[data-shares-shares-count]')} })`);
  check('duplicate share name rejected with inline server error; modal stays open',
    !!dupShareErr && dupShareModal.open && dupShareModal.count === '1 个', JSON.stringify(dupShareModal));
  await clearToasts();
  await click('[data-share-cancel]');
  await waitFor(`!document.querySelector('[data-share-modal]')`);

  // 8) 编辑共享：修改权限（alice 只读，bob 读写）与备注
  await clearToasts();
  await click('[data-share-edit="media"]');
  await waitFor(`!!document.querySelector('[data-share-modal]')`);
  const editPrefill = await evalJs(`({
    name: document.querySelector('[data-share-name]')?.value,
    path: document.querySelector('[data-share-path]')?.value,
    alice: document.querySelector('[data-share-acl-select="alice"]')?.value,
    bob: document.querySelector('[data-share-acl-select="bob"]')?.value
  })`);
  await setInput('[data-share-comment]', '更新后的备注');
  await setSelect('[data-share-acl-select="alice"]', 'ro');
  await setSelect('[data-share-acl-select="bob"]', 'rw');
  await clearToasts();
  await click('[data-share-submit]');
  const editSaved = await waitFor(`!document.querySelector('[data-share-modal]') && (document.querySelector('[data-share-acl-badge="media:alice"]')?.innerText || '').includes('只读')`, 10000);
  const edited = await evalJs(`({
    aclAlice: (document.querySelector('[data-share-acl-badge="media:alice"]')?.innerText || '').trim(),
    aclBob: (document.querySelector('[data-share-acl-badge="media:bob"]')?.innerText || '').trim(),
    rowText: (document.querySelector('[data-share-row="media"]')?.innerText || ''),
    toast: ${toastText('ok')}
  })`);
  const editCall = shareCalls().pop();
  check('edit share: modal prefilled, ACL swapped to alice=ro/bob=rw, update uses existing id',
    editPrefill.name === 'media' && editPrefill.path === '/srv/shares/media' && editPrefill.alice === 'rw' && editPrefill.bob === 'ro' &&
    editSaved && edited.aclAlice.includes('只读') && edited.aclBob.includes('读写') && edited.rowText.includes('更新后的备注') &&
    edited.toast.includes('已同时发布') === false && edited.toast.includes('共享已更新') &&
    editCall.argv[1] === '--id' && editCall.argv[2] && editCall.argv[2] !== '' && editCall.argv[2] !== '--name',
    JSON.stringify({ editPrefill, edited, argv: editCall?.argv }));

  // 9) 移动端 390px：共享表内部横向滚动，页面不溢出
  await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  await sleep(350);
  const mobile = await evalJs(`(() => {
    const wrap = document.querySelector('.shares-table-wrap');
    return {
      overflow: document.documentElement.scrollWidth > innerWidth + 1,
      vw: innerWidth, sw: document.documentElement.scrollWidth,
      shareRows: document.querySelectorAll('[data-share-row]').length,
      userRows: document.querySelectorAll('[data-share-user-row]').length,
      wrapScroll: wrap ? { sw: wrap.scrollWidth, cw: wrap.clientWidth } : null
    };
  })()`);
  check('390px share page has no page overflow while share table scrolls internally',
    mobile.shareRows === 1 && mobile.userRows === 2 && !mobile.overflow && !!mobile.wrapScroll && mobile.wrapScroll.sw > mobile.wrapScroll.cw,
    JSON.stringify(mobile));
  await shot('ui-shares-mobile.png');
  await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
  await sleep(200);
  await shot('ui-shares.png');

  // 10) 删除用户 bob：确认后拒绝列表移除；共享仍在
  await evalJs(`window.__confirmText = ''; window.confirm = (m) => { window.__confirmText = m; return true; };`);
  await clearToasts();
  await click('[data-share-user-delete="bob"]');
  const bobDeleted = await waitFor(`!document.querySelector('[data-share-user-row="bob"]') && (${txt('[data-shares-users-count]')}) === '1 个'`, 10000);
  const bobConfirm = await evalJs(`window.__confirmText`);
  const afterBobDel = await evalJs(`({
    aclBob: !!document.querySelector('[data-share-acl-badge="media:bob"]'),
    aclAlice: (document.querySelector('[data-share-acl-badge="media:alice"]')?.innerText || '').trim(),
    sharesCount: ${txt('[data-shares-shares-count]')}
  })`);
  check('delete bob: confirm mentions Samba/WebDAV, row removed, ACL badge removed, share remains',
    bobDeleted && bobConfirm.includes('bob') && bobConfirm.includes('Samba') && bobConfirm.includes('WebDAV') &&
    !afterBobDel.aclBob && afterBobDel.aclAlice.includes('alice') && afterBobDel.sharesCount === '1 个',
    JSON.stringify({ bobConfirm, afterBobDel }));

  // 11) 删除共享：确认提示说明文件保留；列表清空
  await evalJs(`window.__confirmText = ''; window.confirm = (m) => { window.__confirmText = m; return true; };`);
  await clearToasts();
  await click('[data-share-delete="media"]');
  const shareDeleted = await waitFor(`!!document.querySelector('[data-shares-empty]') && (${txt('[data-shares-shares-count]')}) === '0 个'`, 10000);
  const shareConfirm = await evalJs(`window.__confirmText`);
  check('delete share: confirm explains files kept, list empties and helper share-delete called',
    shareDeleted && shareConfirm.includes('Samba') && shareConfirm.includes('WebDAV') && shareConfirm.includes('保留') &&
    panel.helperRecords().filter((r) => r.argv[0] === 'share-delete').length === 1,
    JSON.stringify({ shareConfirm }));

  const unexpectedConsoleErrors = consoleErrors.filter((e) => {
    if (/\/api\/shares\/users|Conflict/.test(e) && /409/.test(e)) return false; // 故意触发的重复用户 409
    if (/\/api\/shares/.test(e) && /409/.test(e)) return false; // 故意触发的重名共享 409
    if (/\/iot\/api\/healthz/.test(e) && /503/.test(e)) return false; // 未启动 firerouterIoT 时的预期探测
    return true;
  });
  check('no unexpected browser console errors', unexpectedConsoleErrors.length === 0, JSON.stringify(unexpectedConsoleErrors));
} finally {
  try { ws?.close(); } catch {}
  try { cdpProc?.kill(); } catch {}
  await panel.stop();
}

// 12) 不支持的 Samba/WebDAV 状态（第二个面板）：显示未安装/禁用开关
let cdpProc2 = null;
let ws2 = null;
let panel2 = null;
try {
  const stateFile2 = join(stateDir, 'state2.json');
  panel2 = await h.startPanel({
    adminPassword: 'firerouter-admin',
    extraEnv: { FIREROUTER_FAKE_SHARES_STATE: stateFile2, FIREROUTER_FAKE_SAMBA_SUPPORTED: '0', FIREROUTER_FAKE_WEBDAV_SUPPORTED: '0' },
  });
  if (!panel2.healthy) throw new Error('second panel not healthy');
  const cdpPort2 = Number(process.env.FIREROUTER_CDP_PORT2 || (10800 + Math.floor(Math.random() * 100)));
  const profile2 = mkdtempSync(join(tmpdir(), 'cca80-ui-shares2-'));
  cdpProc2 = spawn(chrome, [
    '--headless=new', '--disable-gpu', '--no-sandbox', `--remote-debugging-port=${cdpPort2}`,
    `--user-data-dir=${profile2}`, '--window-size=1280,900', 'about:blank',
  ], { stdio: 'ignore' });
  let wsUrl2 = null;
  for (let i = 0; i < 40 && !wsUrl2; i++) {
    try {
      const list = await fetch(`http://127.0.0.1:${cdpPort2}/json/list`).then((r) => r.json());
      wsUrl2 = list.find((t) => t.type === 'page')?.webSocketDebuggerUrl;
    } catch {}
    if (!wsUrl2) await sleep(250);
  }
  ws2 = new WebSocket(wsUrl2);
  await new Promise((res, rej) => { ws2.onopen = res; ws2.onerror = rej; });
  let seq2 = 0; const pending2 = new Map();
  ws2.onmessage = (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id && pending2.has(msg.id)) { const { res, rej } = pending2.get(msg.id); pending2.delete(msg.id); msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result); }
  };
  const send2 = (method, params = {}) => new Promise((res, rej) => { const id = ++seq2; pending2.set(id, { res, rej }); ws2.send(JSON.stringify({ id, method, params })); });
  const eval2 = async (expression) => (await send2('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })).result?.value;
  const wait2 = async (expression, timeoutMs = 15000) => {
    const deadline = Date.now() + timeoutMs; let last = null;
    while (Date.now() < deadline) { await sleep(200); try { last = await eval2(expression); } catch { last = false; } if (last) return last; }
    return last;
  };
  await send2('Page.enable'); await send2('Runtime.enable');
  await send2('Page.navigate', { url: panel2.baseUrl + '/login' });
  await wait2(`!!document.querySelector('.login-btn')`);
  await eval2(`(() => {
    const setVal = (el, v) => { const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
    setVal(document.querySelector('input[type=text]'), 'admin');
    setVal(document.querySelector('input[type=password]'), 'firerouter-admin');
    document.querySelector('.login-btn').click();
  })()`);
  await wait2(`location.pathname === '/' && !document.querySelector('.login-btn')`);
  await send2('Page.navigate', { url: panel2.baseUrl + '/shares' });
  await wait2(`!!document.querySelector('[data-shares-page]') && !!document.querySelector('[data-shares-samba-badge]')`);
  const un = await eval2(`({
    samba: (document.querySelector('[data-shares-samba-badge]')?.innerText || '').trim(),
    webdav: (document.querySelector('[data-shares-webdav-badge]')?.innerText || '').trim(),
    sambaOff: document.querySelector('[data-shares-samba-enabled]')?.disabled,
    webdavOff: document.querySelector('[data-shares-webdav-enabled]')?.disabled,
    portOff: document.querySelector('[data-shares-webdav-port]')?.disabled,
    saveOff: document.querySelector('[data-shares-settings-save]')?.disabled,
    warn: document.body.innerText.includes('未安装 Samba') && document.body.innerText.includes('未找到 WebDAV 服务程序'),
    overflow: document.documentElement.scrollWidth > window.innerWidth + 1
  })`);
  check('unsupported Samba/WebDAV shows 未安装 badges, disables controls, explains missing components',
    un.samba === '未安装' && un.webdav === '未安装' && un.sambaOff && un.webdavOff && un.portOff && un.saveOff && un.warn && !un.overflow,
    JSON.stringify(un));
} finally {
  try { ws2?.close(); } catch {}
  try { cdpProc2?.kill(); } catch {}
  if (panel2) await panel2.stop();
}

const failed = results.filter((r) => !r.ok).length;
console.log(`UI_SHARES_SMOKE_DONE total=${results.length} fail=${failed}`);
process.exit(failed ? 1 : 0);
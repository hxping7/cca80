// CC-A80 自建电台真机验收脚本（无外部依赖，Node >= 22；真实 MP3 需要 lamejs）
// 用法：
//   node scripts/accept-station-live.mjs
// 可选环境变量：
//   FIREROUTER_BASE=http://192.168.1.253  FIREROUTER_PASSWORD=firerouter-admin
//   FIREROUTER_LAMEJS=<path to @breezystack/lamejs/dist/lamejs.js>
//   OUT_DIR=docs
// 流程：生成 3 首真实 MP3 测试曲（正弦音 + ID3 标题）→ 上传 → 建播放列表 → 建电台并开播
//       → 两路 HTTP 流客户端并发 + 状态/历史/听众数一致 → 自动下一首并循环 → 公开 .m3u/播放页/ICY 头
//       → 无头 Chrome 打开 /music 点击「站内播放」，验证浏览器自动切下一首并循环
//       → 清理电台与播放列表（音频文件由外部清理步骤删除）。
import { spawn } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const base = process.env.FIREROUTER_BASE || 'http://192.168.1.253';
const password = process.env.FIREROUTER_PASSWORD || 'firerouter-admin';
const chrome = process.env.CHROME || 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const outDir = process.env.OUT_DIR || resolve(process.cwd(), 'docs');
const lamePath = process.env.FIREROUTER_LAMEJS || join(tmpdir(), 'cca80-lame', 'node_modules', '@breezystack', 'lamejs', 'dist', 'lamejs.js');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

if (!existsSync(lamePath)) {
  console.error('缺少 lamejs：请先安装 @breezystack/lamejs 并设置 FIREROUTER_LAMEJS，例如：');
  console.error('  npm install --prefix %TEMP%\\cca80-lame @breezystack/lamejs');
  process.exit(2);
}
const lamejs = await import(pathToFileURL(lamePath).href);

function makeId3({ title, artist }) {
  const enc = new TextEncoder();
  const frames = [];
  for (const [id, text] of [['TIT2', title], ['TPE1', artist]]) {
    if (!text) continue;
    const tb = Buffer.from(enc.encode(text));
    const body = Buffer.concat([Buffer.from([3]), tb]); // encoding 3 = UTF-8
    const hdr = Buffer.alloc(10);
    hdr.write(id, 0, 'ascii');
    hdr.writeUInt32BE(body.length, 4);
    frames.push(Buffer.concat([hdr, body]));
  }
  const total = frames.reduce((n, b) => n + b.length, 0);
  const head = Buffer.alloc(10);
  head.write('ID3', 0, 'ascii');
  head[3] = 3; head[4] = 0; head[5] = 0;
  head[6] = (total >>> 21) & 0x7f;
  head[7] = (total >>> 14) & 0x7f;
  head[8] = (total >>> 7) & 0x7f;
  head[9] = total & 0x7f;
  return Buffer.concat([head, ...frames]);
}

function makeRealMp3({ freqHz, seconds, title, artist }) {
  const sr = 44100;
  const n = Math.floor(sr * seconds);
  const encoder = new lamejs.Mp3Encoder(1, sr, 128);
  const pcm = new Int16Array(n);
  for (let i = 0; i < n; i++) pcm[i] = Math.round(Math.sin(2 * Math.PI * freqHz * i / sr) * 12000);
  const chunks = [];
  for (let i = 0; i < n; i += 1152) {
    const c = encoder.encodeBuffer(pcm.subarray(i, Math.min(n, i + 1152)));
    if (c.length) chunks.push(Buffer.from(c));
  }
  const tail = encoder.flush();
  if (tail.length) chunks.push(Buffer.from(tail));
  return Buffer.concat([makeId3({ title, artist }), ...chunks]);
}

async function api(path, { method = 'GET', body, token, form } = {}) {
  const headers = {};
  if (token) headers.Authorization = 'Bearer ' + token;
  let payload;
  if (form) payload = form;
  else if (body !== undefined) { headers['Content-Type'] = 'application/json'; payload = JSON.stringify(body); }
  const resp = await fetch(base + path, { method, headers, body: payload });
  const text = await resp.text();
  let json = null;
  try { json = text ? JSON.parse(text) : null; } catch (_) {}
  return { status: resp.status, json, text, headers: resp.headers };
}
async function pub(path, opts = {}) {
  const resp = await fetch(base + path, opts);
  const text = opts.method === 'HEAD' ? '' : await resp.text();
  let json = null;
  try { json = text ? JSON.parse(text) : null; } catch (_) {}
  return { status: resp.status, headers: resp.headers, text, json };
}
async function pollUntil(fn, timeoutMs = 6000, stepMs = 80) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    last = await fn();
    if (last) return last;
    await sleep(stepMs);
  }
  return last;
}
const decodeHeaderUtf8 = (v) => Buffer.from(v || '', 'latin1').toString('utf8');

const results = [];
function check(name, ok, detail = '') {
  results.push({ name, ok: !!ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  ' + detail : ''}`);
  return !!ok;
}

// ---------- 1. 登录 ----------
const login = await api('/api/auth/login', { method: 'POST', body: { username: 'admin', password } });
if (login.status !== 200 || !login.json?.token) {
  console.error('登录失败：' + login.status + ' ' + login.text);
  process.exit(1);
}
const token = login.json.token;
check('登录成功（未重置密码）', true, 'admin');

// ---------- 2. 生成并上传 3 首真实 MP3 ----------
mkdirSync(outDir, { recursive: true });
const fixtureDir = mkdtempSync(join(tmpdir(), 'cca80-station-live-'));
const defs = [
  { name: 'station-live-a.mp3', title: '实况 A', artist: 'CC-A80', freqHz: 440, seconds: 3.0 },
  { name: 'station-live-b.mp3', title: '实况 B', artist: 'CC-A80', freqHz: 554, seconds: 3.0 },
  { name: 'station-live-c.mp3', title: '实况 C', artist: 'CC-A80', freqHz: 659, seconds: 3.0 },
];
const fd = new FormData();
for (const d of defs) {
  const buf = makeRealMp3(d);
  writeFileSync(join(fixtureDir, d.name), buf);
  fd.append('files', new Blob([buf], { type: 'audio/mpeg' }), d.name);
}
const up = await api('/api/music/upload', { method: 'POST', token, form: fd });
if (!check('上传 3 首真实 MP3', up.status === 200 && up.json?.uploaded?.length === 3, `status=${up.status} uploaded=${up.json?.uploaded?.length}`)) {
  console.error(up.text);
  process.exit(1);
}
const byName = Object.fromEntries(up.json.uploaded.map((u) => [u.name, u.track]));
const trackA = byName['station-live-a.mp3'];
const trackB = byName['station-live-b.mp3'];
const trackC = byName['station-live-c.mp3'];
check('ID3 标题解析正确', trackA?.title === '实况 A' && trackB?.title === '实况 B' && trackC?.title === '实况 C',
  `${trackA?.title} / ${trackB?.title} / ${trackC?.title}`);

let playlistId = null;
let stationId = null;
const evidence = { uploaded: up.json.uploaded.map((u) => ({ name: u.name, id: u.track?.id, title: u.track?.title })) };

try {
  // ---------- 3. 播放列表 + 电台 ----------
  const pl = await api('/api/music/playlists', {
    method: 'POST', token,
    body: { name: '实况电台歌单', track_ids: [trackA.id, trackB.id, trackC.id] },
  });
  playlistId = pl.json?.playlist?.id;
  check('创建播放列表（3 首）', pl.status === 200 && !!playlistId, `id=${playlistId}`);

  const created = await api('/api/music/stations', {
    method: 'POST', token,
    body: {
      name: 'CC-A80 实况电台', description: '自建电台真机验收', source: 'playlists',
      playlist_ids: [playlistId], mode: 'sequential', autostart: true,
    },
  });
  stationId = created.json?.station?.id;
  const st0 = created.json?.station;
  check('创建并自动开播电台', created.status === 200 && st0?.running === true && st0?.queue_length === 3,
    `id=${stationId} current=${st0?.current?.title} next=${st0?.next?.title}`);
  check('电台初始时间线正确', st0?.current?.title === '实况 A' && st0?.next?.title === '实况 B' && st0?.current?.position === 1,
    `pos=${st0?.current?.position}/${st0?.queue_length}`);
  evidence.station_created = {
    id: stationId, name: st0?.name, mode: st0?.mode, current: st0?.current?.title,
    next: st0?.next?.title, queue_length: st0?.queue_length, stream_url: st0?.stream_url,
  };

  // ---------- 4. 公开入口（无鉴权） ----------
  const streamUrl = `${base}/radio/${stationId}/stream`;
  const head = await fetch(streamUrl, { method: 'HEAD' });
  check('公开流 HEAD：audio/mpeg + ICY 头', head.status === 200 && /^audio\/mpeg/.test(head.headers.get('content-type') || '')
    && decodeHeaderUtf8(head.headers.get('icy-name')) === 'CC-A80 实况电台'
    && head.headers.get('icy-br') === '128'
    && /实况 [ABC]/.test(decodeHeaderUtf8(head.headers.get('icy-description'))),
    `ct=${head.headers.get('content-type')} icy-name=${decodeHeaderUtf8(head.headers.get('icy-name'))} icy-desc=${decodeHeaderUtf8(head.headers.get('icy-description'))} icy-br=${head.headers.get('icy-br')}`);

  const m3u = await pub(`/radio/${stationId}/stream.m3u`);
  check('公开 .m3u 可用且含绝对流地址', m3u.status === 200 && /^audio\/x-mpegurl/.test(m3u.headers.get('content-type') || '')
    && m3u.text.includes('#EXTM3U') && m3u.text.includes(streamUrl) && m3u.text.includes('CC-A80 实况电台'),
    `lines=${m3u.text.trim().split('\n').length}`);

  const page = await pub(`/radio/${stationId}`);
  check('公开播放页可访问（含 <audio> 与 CSP）', page.status === 200 && /^text\/html/.test(page.headers.get('content-type') || '')
    && page.text.includes('<audio') && page.text.includes(`/radio/${stationId}/stream`)
    && (page.headers.get('content-security-policy') || '').includes("media-src 'self'"),
    `bytes=${page.text.length}`);

  // ---------- 5. 两路并发听众 + 自动下一首 + 循环 ----------
  const pumps = [];
  const controllers = [];
  async function openListener() {
    const ac = new AbortController();
    const resp = await fetch(streamUrl, { signal: ac.signal });
    const state = { status: resp.status, contentType: resp.headers.get('content-type'), total: 0, error: null };
    const p = (async () => {
      try {
        for await (const chunk of resp.body) state.total += chunk.length;
      } catch (e) { if (ac.signal.aborted) state.aborted = true; else state.error = e; }
    })();
    controllers.push(ac);
    pumps.push({ state, p });
    return state;
  }
  const l1 = await openListener();
  const l2 = await openListener();
  check('两路流连接成功（audio/mpeg）', l1.status === 200 && l2.status === 200 && /^audio\/mpeg/.test(l1.contentType || '') && /^audio\/mpeg/.test(l2.contentType || ''),
    `status=${l1.status}/${l2.status}`);

  const stTwo = await pollUntil(async () => {
    const r = await pub(`/radio/${stationId}/status`);
    return r.json?.listeners === 2 ? r.json : null;
  }, 2500);
  check('共享状态听众数=2', !!stTwo, `listeners=${stTwo?.listeners} current=${stTwo?.current?.title}`);

  const stB = await pollUntil(async () => {
    const r = await pub(`/radio/${stationId}/status`);
    return r.json?.current?.title === '实况 B' ? r.json : null;
  }, 4500);
  check('服务端自动推进到下一首（实况 B）', !!stB,
    `current=${stB?.current?.title} pos=${stB?.current?.position} history=${JSON.stringify((stB?.history || []).map((h) => h.title))} listeners=${stB?.listeners}`);
  check('切歌后多听众仍连接且当前曲目一致', stB?.listeners === 2 && !!stB?.current?.title,
    `listeners=${stB?.listeners} shared_current=${stB?.current?.title}`);
  check('历史记录正确（上一首=实况 A，新→旧）', stB?.history?.[0]?.title === '实况 A' && stB?.next?.title === '实况 C',
    `history=${JSON.stringify((stB?.history || []).map((h) => h.title))} next=${stB?.next?.title}`);
  const bytesAtB = { c1: pumps[0].state.total, c2: pumps[1].state.total };
  check('两路流均持续收到音频字节', bytesAtB.c1 > 1000 && bytesAtB.c2 > 1000, `c1=${bytesAtB.c1}B c2=${bytesAtB.c2}B`);

  const stLoop = await pollUntil(async () => {
    const r = await pub(`/radio/${stationId}/status`);
    const s = r.json;
    return s?.current?.title === '实况 A' && Array.isArray(s.history) && s.history.length >= 3 && s.history[0]?.title === '实况 C' ? s : null;
  }, 9000);
  check('播完一轮自动循环回第一首（实况 A）', !!stLoop,
    `current=${stLoop?.current?.title} history=${JSON.stringify((stLoop?.history || []).slice(0, 4).map((h) => h.title))} listeners=${stLoop?.listeners}`);
  check('循环期间两路流不中断持续增长', pumps[0].state.total > bytesAtB.c1 + 1000 && pumps[1].state.total > bytesAtB.c2 + 1000 && !pumps[0].state.error && !pumps[1].state.error,
    `c1=${pumps[0].state.total}B c2=${pumps[1].state.total}B errors=${pumps[0].state.error}/${pumps[1].state.error}`);
  evidence.raw_clients = {
    at_b: { current: stB?.current?.title, position: stB?.current?.position, history: stB?.history?.map((h) => h.title), listeners: stB?.listeners, bytes: bytesAtB },
    looped: { current: stLoop?.current?.title, position: stLoop?.current?.position, history: stLoop?.history?.map((h) => h.title), listeners: stLoop?.listeners, bytes: { c1: pumps[0].state.total, c2: pumps[1].state.total } },
  };

  for (const ac of controllers) ac.abort();
  await Promise.allSettled(pumps.map((x) => x.p));
  const stZero = await pollUntil(async () => {
    const r = await pub(`/radio/${stationId}/status`);
    return r.json?.listeners === 0 ? r.json : null;
  }, 2500);
  check('断开听众后计数归零', !!stZero, `listeners=${stZero?.listeners}`);

  // ---------- 6. 无头 Chrome：/music 站内播放 + 自动下一首 + 循环 ----------
  const port = Number(process.env.FIREROUTER_CDP_PORT || (9300 + Math.floor(Math.random() * 500)));
  const profile = mkdtempSync(join(tmpdir(), 'cca80-station-chrome-'));
  const proc = spawn(chrome, [
    '--headless=new', '--disable-gpu', '--no-sandbox', '--autoplay-policy=no-user-gesture-required', '--mute-audio',
    `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, '--window-size=1280,1000', 'about:blank',
  ], { stdio: 'ignore' });
  let ws = null;
  try {
    let wsUrl = null;
    for (let i = 0; i < 40 && !wsUrl; i++) {
      try {
        const list = await fetch(`http://127.0.0.1:${port}/json/list`).then((r) => r.json());
        wsUrl = list.find((t) => t.type === 'page')?.webSocketDebuggerUrl;
      } catch (_) {}
      if (!wsUrl) await sleep(250);
    }
    if (!wsUrl) throw new Error('chrome devtools not ready');
    ws = new WebSocket(wsUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let seq = 0; const pending = new Map(); const streamRequests = []; const consoleErrors = [];
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id); pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
        return;
      }
      if (msg.method === 'Network.requestWillBeSent' && msg.params?.request?.url?.includes(`/radio/${stationId}/stream`)) {
        streamRequests.push(msg.params.request.url);
      }
      if (msg.method === 'Runtime.exceptionThrown') consoleErrors.push(msg.params.exceptionDetails?.text || 'exception');
    };
    const send = (method, params = {}) => new Promise((res, rej) => { const id = ++seq; pending.set(id, { res, rej }); ws.send(JSON.stringify({ id, method, params })); });
    const evalJs = async (expression) => {
      const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
      return r.result?.value;
    };
    await send('Network.enable');
    await send('Page.enable');
    await send('Runtime.enable');
    await send('Network.setCookie', { name: 'firerouter_session', value: token, url: base, httpOnly: true, sameSite: 'Strict' });
    await send('Page.navigate', { url: base + '/music' });
    await sleep(2600);

    const pre = await evalJs(`(() => {
      const item = Array.from(document.querySelectorAll('.station-item')).find((el) => el.innerText.includes('CC-A80 实况电台'));
      if (!item) return { found: false, body: document.body.innerText.slice(0, 200) };
      const title = item.querySelector('.now-title')?.textContent?.trim() || '';
      const btn = Array.from(item.querySelectorAll('button')).find((b) => b.textContent.includes('站内播放'));
      if (!btn) return { found: true, noBtn: true };
      btn.click();
      return { found: true, clicked: true, title, tags: item.querySelector('.station-tags')?.innerText || '' };
    })()`);
    check('Chrome 音乐页显示自建电台卡片并可点击「站内播放」', !!pre?.found && !!pre?.clicked,
      `now=${pre?.title || ''} tags=${(pre?.tags || '').replace(/\s+/g, ' ')}`);

    const playing = await pollUntil(async () => {
      const r = await evalJs(`(() => {
        const bar = document.querySelector('.player-bar');
        if (!bar) return null;
        const t = bar.querySelector('.pb-title')?.textContent?.trim() || '';
        const s = bar.querySelector('.pb-sub')?.textContent?.trim() || '';
        const playBtn = bar.querySelector('.pb-play')?.textContent?.trim() || '';
        return (t.includes('CC-A80 实况电台') && s.includes('自建电台') && playBtn.includes('⏸')) ? { title: t, sub: s, playBtn } : null;
      })()`);
      return r;
    }, 6000, 150);
    check('浏览器 <audio> 实际进入播放状态（PlayerBar 显示自建电台/正在广播）', !!playing && streamRequests.length > 0,
      `bar=${playing?.title} | ${playing?.sub} | ${playing?.playBtn} streamReq=${streamRequests.length}`);

    // 观察 UI 中「正在播放」标题自动切歌并循环回起点
    const startTitle = pre?.title || (await evalJs(`document.querySelector('.station-item .now-title')?.textContent?.trim() || ''`));
    const observed = await evalJs(`(async () => {
      const item = Array.from(document.querySelectorAll('.station-item')).find((el) => el.innerText.includes('CC-A80 实况电台'));
      const seq = [];
      const deadline = Date.now() + 16000;
      while (Date.now() < deadline) {
        const t = item?.querySelector('.now-title')?.textContent?.trim() || '';
        if (t && seq[seq.length - 1] !== t) {
          seq.push(t);
          if (seq.length >= 4 && seq[seq.length - 1] === seq[0]) break;
        }
        await new Promise((r) => setTimeout(r, 150));
      }
      const bar = document.querySelector('.player-bar');
      return {
        seq,
        barTitle: bar?.querySelector('.pb-title')?.textContent?.trim() || '',
        barSub: bar?.querySelector('.pb-sub')?.textContent?.trim() || '',
        playBtn: bar?.querySelector('.pb-play')?.textContent?.trim() || '',
      };
    })()`);
    const titleSeq = observed?.seq || [];
    const transitioned = new Set(titleSeq).size >= 2;
    const looped = titleSeq.length >= 4 && titleSeq[titleSeq.length - 1] === titleSeq[0] && new Set(titleSeq.slice(0, 3)).size === 3;
    check('浏览器自动播下一首（UI 当前曲目自动切换）', transitioned, `seq=${JSON.stringify(titleSeq)} startHint=${startTitle}`);
    check('浏览器完成一轮循环（第 4 次切歌回到起始曲目）并持续播放', looped && observed?.barTitle?.includes('CC-A80 实况电台') && observed?.playBtn?.includes('⏸'),
      `seq=${JSON.stringify(titleSeq)} bar=${observed?.barTitle} | ${observed?.barSub} | ${observed?.playBtn}`);
    evidence.browser = {
      stream_requests: streamRequests.length,
      initial_title: startTitle,
      observed_sequence: titleSeq,
      player_bar: { title: observed?.barTitle, sub: observed?.barSub, play_btn: observed?.playBtn },
      console_errors: consoleErrors.slice(0, 5),
    };

    try {
      const shot = await send('Page.captureScreenshot', { format: 'png' });
      writeFileSync(join(outDir, 'ui-station-live.png'), Buffer.from(shot.data, 'base64'));
      check('保存真机播放截图 docs/ui-station-live.png', true);
    } catch (_) {}
  } finally {
    try { ws?.close(); } catch (_) {}
    try { proc.kill(); } catch (_) {}
  }

  // ---------- 7. 停止后流 503，重启恢复 ----------
  const stop = await api(`/api/music/stations/${stationId}/stop`, { method: 'POST', token });
  check('API 停止电台', stop.status === 200 && stop.json?.station?.running === false);
  const stopped = await fetch(streamUrl, { method: 'HEAD' });
  check('停播后流入口返回 503', stopped.status === 503, `status=${stopped.status}`);
} finally {
  // ---------- 清理 ----------
  if (stationId) await api(`/api/music/stations/${stationId}`, { method: 'DELETE', token }).catch(() => {});
  if (playlistId) await api(`/api/music/playlists/${playlistId}`, { method: 'DELETE', token }).catch(() => {});
}

const failed = results.filter((r) => !r.ok);
const summary = {
  time: new Date().toISOString(),
  base,
  total: results.length,
  passed: results.length - failed.length,
  failed: failed.length,
  checks: results,
  evidence,
};
writeFileSync(join(outDir, 'live-station-result.json'), JSON.stringify(summary, null, 2));
console.log(`STATION_LIVE_DONE total=${summary.total} passed=${summary.passed} failed=${summary.failed}`);
process.exit(failed.length ? 1 : 0);
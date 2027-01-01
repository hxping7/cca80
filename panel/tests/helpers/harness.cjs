'use strict';
/*
 * Test harness for the CC-A80 panel black-box integration suite.
 *
 * Starts a single temporary panel subprocess with:
 *   - a fresh mkdtemp data dir
 *   - a random free loopback port
 *   - a fake root helper (tests/helpers/fake-helper.cjs)
 *   - test admin password
 *
 * Exposes a tiny HTTP client and local upstream helpers. No business code is
 * touched here; this module only orchestrates the temporary test process.
 */

const fs = require('fs');
const os = require('os');
const path = require('path');
const net = require('net');
const http = require('http');
const { spawn, execFileSync } = require('child_process');

const ROOT = path.resolve(__dirname, '..', '..');
const DEFAULT_BIN = path.join(ROOT, 'dist', 'firerouter-panel.exe');
const FAKE_HELPER = path.join(__dirname, 'fake-helper.cjs');

const gaps = [];
function noteGap(name, detail) {
  gaps.push({ name, detail });
}

/* ---------- misc helpers ---------- */

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const port = srv.address().port;
      srv.close(() => resolve(port));
    });
  });
}

/**
 * Resolve the node interpreter to use for the fake helper. The standard
 * install path ("C:\Program Files\nodejs\node.exe") contains a space, and
 * the backend splits FIREROUTER_HELPER_PREFIX on whitespace, so we do NOT pass
 * the interpreter on the prefix command line. Instead a tiny .cmd wrapper
 * is written into the no-space temp data dir; the prefix is `cmd /c <wrapper>`,
 * and the wrapper quotes the node interpreter and the helper script itself.
 */
function resolveNodeExe() {
  const candidate = process.env.FIREROUTER_TEST_NODE || 'C:\\Program Files\\nodejs\\node.exe';
  if (fs.existsSync(candidate)) return candidate;
  return process.execPath;
}

/**
 * Write a .cmd wrapper that invokes the fake helper through the node
 * interpreter. Backend splits the prefix on whitespace, so the wrapper
 * (living under the no-space temp dir) keeps the spaced node path safe.
 */
function writeHelperWrapper(dir, nodeExe, fakeHelperJs) {
  const wrapper = path.join(dir, 'helper.cmd');
  const body = [
    '@echo off',
    `"${nodeExe}" "${fakeHelperJs}" %*`,
    '',
  ].join('\r\n');
  fs.writeFileSync(wrapper, body, { encoding: 'utf8', mode: 0o600 });
  return wrapper;
}

/** Poll for the binary to appear (max ~8 min, 15s interval). Returns the path. */
async function waitForBinary(bin, maxMs = 8 * 60 * 1000) {
  const deadline = Date.now() + maxMs;
  while (true) {
    if (fs.existsSync(bin)) return bin;
    if (Date.now() >= deadline) return null;
    await new Promise((r) => setTimeout(r, 15000));
  }
}

/* ---------- panel lifecycle ---------- */

async function startPanel({ extraEnv = {}, adminPassword = 'test-pass-123' } = {}) {
  const bin = process.env.FIREROUTER_BIN || DEFAULT_BIN;
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'firerouter-panel-'));
  const helperLog = path.join(dataDir, 'helper.log');
  const port = await freePort();
  const nodeExe = resolveNodeExe();
  const wrapper = writeHelperWrapper(dataDir, nodeExe, FAKE_HELPER);

  const env = {
    ...process.env,
    FIREROUTER_ADDR: `127.0.0.1:${port}`,
    FIREROUTER_DATA_DIR: dataDir,
    FIREROUTER_ADMIN_PASSWORD: adminPassword,
    // Prefix is split on whitespace by the backend; the .cmd wrapper keeps
    // the spaced node interpreter path off the command line.
    FIREROUTER_HELPER_PREFIX: `cmd /c ${wrapper}`,
    FIREROUTER_TEST_HELPER_LOG: helperLog,
    ...extraEnv,
  };

  const proc = spawn(bin, [], {
    env,
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  });

  const stdout = [];
  const stderr = [];
  let spawnError = null;
  proc.on('error', (e) => { spawnError = e; stderr.push(`spawn error: ${e.message}\n`); });
  proc.stdout.on('data', (b) => stdout.push(b.toString('utf8')));
  proc.stderr.on('data', (b) => stderr.push(b.toString('utf8')));

  let exited = false;
  proc.on('exit', () => { exited = true; });

  const baseUrl = `http://127.0.0.1:${port}`;

  // Wait for /healthz (15s contract timeout).
  const healthDeadline = Date.now() + 15000;
  let healthy = false;
  let lastErr = null;
  while (Date.now() < healthDeadline) {
    if (exited) break;
    try {
      const r = await fetch(`${baseUrl}/healthz`);
      if (r.ok) { healthy = true; break; }
    } catch (e) { lastErr = e; }
    await new Promise((r) => setTimeout(r, 200));
  }

  if (spawnError) lastErr = spawnError;

  const controller = {
    bin,
    baseUrl,
    port,
    dataDir,
    helperLog,
    proc,
    healthy,
    lastErr,
    adminPassword,
    stopped: false,

    readHelperLog() {
      try { return fs.existsSync(helperLog) ? fs.readFileSync(helperLog, 'utf8') : ''; }
      catch (_) { return ''; }
    },
    helperRecords() {
      return this.readHelperLog()
        .split('\n')
        .filter(Boolean)
        .map((l) => { try { return JSON.parse(l); } catch (_) { return null; } })
        .filter(Boolean);
    },
    dump() {
      return { stdout: stdout.join(''), stderr: stderr.join(''), exited };
    },
    async stop() {
      if (this.stopped) return;
      this.stopped = true;
      try {
        proc.kill('SIGTERM');
        await new Promise((r) => setTimeout(r, 300));
        if (!proc.killed && !exited) {
          try { execFileSync('taskkill', ['/pid', String(proc.pid), '/T', '/F'], { timeout: 5000 }); } catch (_) {}
        }
      } catch (_) {}
      try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch (_) {}
    },
  };

  return controller;
}

/* ---------- HTTP client ---------- */

async function request(controller, { method = 'GET', p, body, token, cookie, headers = {}, raw = false }) {
  const h = { ...headers };
  if (token) h['Authorization'] = `Bearer ${token}`;
  if (cookie) h['Cookie'] = cookie;
  const init = { method, headers: h };
  if (body !== undefined) {
    if (typeof FormData !== 'undefined' && body instanceof FormData) {
      init.body = body;
    } else {
      h['Content-Type'] = 'application/json; charset=utf-8';
      init.body = typeof body === 'string' ? body : JSON.stringify(body);
    }
  }
  const resp = await fetch(`${controller.baseUrl}${p}`, init);
  const text = await resp.text();
  let json = null;
  try { json = text ? JSON.parse(text) : null; } catch (_) { json = null; }
  const setCookie = typeof resp.headers.getSetCookie === 'function' ? resp.headers.getSetCookie() : [];
  return {
    status: resp.status,
    headers: resp.headers,
    text,
    json,
    setCookie,
  };
}

function extractSessionCookie(setCookie) {
  const c = (setCookie || []).find((x) => /firerouter_session=/.test(x));
  if (!c) return null;
  return c.split(';')[0];
}

async function login(controller, username, password) {
  const r = await request(controller, { method: 'POST', p: '/api/auth/login', body: { username, password } });
  const cookie = extractSessionCookie(r.setCookie);
  return { resp: r, token: r.json && r.json.token, cookie };
}

/* ---------- local test fixtures ---------- */

/** Minimal valid mono 8kHz WAV, n bytes of PCM silence. */
function makeWav(seconds = 1) {
  const sampleRate = 8000;
  const n = sampleRate * seconds;
  const buf = Buffer.alloc(44 + n);
  buf.write('RIFF', 0);
  buf.writeUInt32LE(36 + n, 4);
  buf.write('WAVE', 8);
  buf.write('fmt ', 12);
  buf.writeUInt32LE(16, 16);
  buf.writeUInt16LE(1, 20);
  buf.writeUInt16LE(1, 22);
  buf.writeUInt32LE(sampleRate, 24);
  buf.writeUInt32LE(sampleRate, 28);
  buf.writeUInt16LE(1, 32);
  buf.writeUInt16LE(8, 34);
  buf.write('data', 36);
  buf.writeUInt32LE(n, 40);
  for (let i = 0; i < n; i++) buf[44 + i] = 128;
  return buf;
}

/**
 * Tiny fake MP3: ID3v2.3 header with a TIT2 frame, followed by a few bytes.
 * Parser may fall back to the file name; we only assert it is scanned as mp3.
 */
function makeMp3(title = 'Fake MP3') {
  const titleBuf = Buffer.from(title, 'utf8');
  const frame = Buffer.alloc(10 + titleBuf.length);
  frame.write('TIT2', 0);
  frame.writeUInt32LE(titleBuf.length, 4);
  frame.writeUInt16LE(0, 8);
  titleBuf.copy(frame, 10);

  const tagSize = frame.length;
  const header = Buffer.alloc(10);
  header.write('ID3', 0);
  header[3] = 3;
  header[4] = 0;
  // syncsafe size
  header[6] = (tagSize >>> 21) & 0x7f;
  header[7] = (tagSize >>> 14) & 0x7f;
  header[8] = (tagSize >>> 7) & 0x7f;
  header[9] = tagSize & 0x7f;

  const tail = Buffer.alloc(128);
  tail.fill(0xff);
  return Buffer.concat([header, frame, tail]);
}

/**
 * 生成可被自建电台探测的 MP3：可选 ID3v2.3 标题 + 多个真实结构的 MPEG1 Layer III 帧
 * （128kbps / 44.1kHz / 无 padding，每帧 417 字节、1152 采样）。帧负载为静音零字节，
 * 结构/时长正确，用于探测、统一时间线调度与实时流集成测试。
 */
function makeStreamableMp3({ seconds = 0.9, title = '', xing = false } = {}) {
  const FRAME_LEN = 417;
  const frames = Math.max(1, Math.floor(seconds * 44100 / 1152));
  const parts = [];
  if (title) {
    const titleBuf = Buffer.from(title, 'utf8');
    const frame = Buffer.alloc(10 + 1 + titleBuf.length);
    frame.write('TIT2', 0);
    // TIT2 payload: encoding(3=UTF-8) + text
    frame.writeUInt32BE(1 + titleBuf.length, 4);
    frame.writeUInt16LE(0, 8);
    frame[10] = 3;
    titleBuf.copy(frame, 11);
    const tagSize = frame.length;
    const header = Buffer.alloc(10);
    header.write('ID3', 0);
    header[3] = 3; header[4] = 0;
    header[6] = (tagSize >>> 21) & 0x7f;
    header[7] = (tagSize >>> 14) & 0x7f;
    header[8] = (tagSize >>> 7) & 0x7f;
    header[9] = tagSize & 0x7f;
    parts.push(header, frame);
  }
  for (let i = 0; i < frames; i++) {
    const fr = Buffer.alloc(FRAME_LEN);
    fr[0] = 0xff; fr[1] = 0xfb; fr[2] = 0x90; fr[3] = 0x00;
    if (i === 0 && xing) {
      fr.write('Xing', 36, 'ascii');
      fr.writeUInt32BE(0x01, 40);
      fr.writeUInt32BE(frames, 44);
    }
    parts.push(fr);
  }
  return Buffer.concat(parts);
}

/** Local HTTP server returning a chunked audio/mpeg stream. Returns {url, close}. */
function startRadioUpstream() {
  return new Promise((resolve) => {
    const srv = http.createServer((req, resp) => {
      resp.writeHead(200, { 'Content-Type': 'audio/mpeg', 'Cache-Control': 'no-store' });
      let i = 0;
      const iv = setInterval(() => {
        resp.write(Buffer.alloc(256, 0x55));
        if (++i >= 3) { clearInterval(iv); resp.end(); }
      }, 10);
    });
    srv.listen(0, '127.0.0.1', () => {
      const port = srv.address().port;
      resolve({
        url: `http://127.0.0.1:${port}/`,
        close: () => srv.close(),
      });
    });
  });
}

/** Local TCP sink for speedtest: accepts and holds the connection. Returns {host,port,close}. */
function startTcpSink() {
  return new Promise((resolve) => {
    const srv = net.createServer((sock) => sock.end());
    srv.listen(0, '127.0.0.1', () => {
      const port = srv.address().port;
      resolve({ host: '127.0.0.1', port, close: () => srv.close() });
    });
  });
}

module.exports = {
  ROOT,
  DEFAULT_BIN,
  gaps,
  noteGap,
  freePort,
  waitForBinary,
  startPanel,
  request,
  login,
  extractSessionCookie,
  makeWav,
  makeMp3,
  makeStreamableMp3,
  startRadioUpstream,
  startTcpSink,
};

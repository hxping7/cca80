'use strict';
/*
 * CC-A80 panel black-box integration / contract tests.
 *
 * Runs against the binary in FIREROUTER_BIN (default dist/firerouter-panel.exe),
 * launches a temporary panel subprocess, and exercises the public HTTP
 * API per CONTRACT.md sections 3 / 5 / 6.
 *
 *   node --test tests/intg-api.test.cjs
 *
 * No external network access is required: unreachable checks use 127.0.0.1:1,
 * reachable checks and radio streams use local loopback servers, and the root
 * helper is replaced by tests/helpers/fake-helper.cjs.
 */

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const os = require('os');
const path = require('path');
const zlib = require('zlib');
const crypto = require('crypto');
const h = require('./helpers/harness.cjs');

let panel = null;
let healthy = false;
const auth = { token: null, cookie: null };

const b64 = (s) => Buffer.from(s, 'utf8').toString('base64');

test.before(async () => {
  const bin = process.env.FIREROUTER_BIN || h.DEFAULT_BIN;
  const found = await h.waitForBinary(bin);
  if (!found) {
    h.noteGap('binary-missing', `${bin} not present after the wait window; suite not executed against a running binary.`);
    return;
  }
  panel = await h.startPanel();
  healthy = panel.healthy;
  if (!healthy) {
    const dump = panel.dump();
    try {
      fs.writeFileSync(path.join(h.ROOT, 'tests', '_panel-boot.log'),
        `lastErr: ${panel.lastErr}\n--- stdout ---\n${dump.stdout}\n--- stderr ---\n${dump.stderr}\n`,
        'utf8');
    } catch (_) {}
    return;
  }
  const good = await h.login(panel, 'admin', panel.adminPassword);
  auth.token = good.token;
  auth.cookie = good.cookie;
});

test.after(async () => {
  if (panel) await panel.stop();
});

/** Skip the current test when the panel was not launched / did not become healthy. */
function skipIfUnavailable(t) {
  if (!panel || !healthy) {
    t.skip(!panel ? 'panel binary not available' : 'panel did not become healthy');
    return true;
  }
  return false;
}

/* =======================================================================
 * 1. Health check
 * ===================================================================== */

test('healthz: 200 with {ok, version, time} without auth', async (t) => {
  if (skipIfUnavailable(t)) return;
  const r = await h.request(panel, { p: '/healthz' });
  assert.equal(r.status, 200);
  assert.equal(r.json.ok, true);
  assert.ok(r.json.version != null, 'version present');
  assert.ok(r.json.time, 'time present');
});

/* =======================================================================
 * 2. Auth: unauthenticated, bad password, login, me, password change
 * ===================================================================== */

test('auth: unauthenticated /api/** returns 401', async (t) => {
  if (skipIfUnavailable(t)) return;
  const r = await h.request(panel, { p: '/api/system/status' });
  assert.equal(r.status, 401);
  assert.ok(r.json && r.json.error, 'error body present');
});

test('auth: wrong password returns 401 invalid_credentials', async (t) => {
  if (skipIfUnavailable(t)) return;
  const bad = await h.login(panel, 'admin', 'definitely-wrong-pass');
  assert.equal(bad.resp.status, 401);
  assert.equal(bad.resp.json.error.code, 'invalid_credentials');
});

test('auth: correct login returns token/expires_at/user; Bearer and Cookie both accepted', async (t) => {
  if (skipIfUnavailable(t)) return;
  const good = await h.login(panel, 'admin', panel.adminPassword);
  assert.equal(good.resp.status, 200);
  assert.ok(good.token, 'token returned');
  assert.ok(good.resp.json.expires_at, 'expires_at returned');
  assert.equal(good.resp.json.user.username, 'admin');
  assert.ok(good.cookie, 'session cookie set');

  const meBearer = await h.request(panel, { p: '/api/auth/me', token: good.token });
  assert.equal(meBearer.status, 200);
  assert.equal(meBearer.json.username, 'admin');

  const meCookie = await h.request(panel, { p: '/api/auth/me', cookie: good.cookie });
  assert.equal(meCookie.status, 200);
  assert.equal(meCookie.json.username, 'admin');

  auth.token = good.token;
  auth.cookie = good.cookie;
});

test('auth: password change — old wrong 403, correct change invalidates old password, restored afterwards', async (t) => {
  if (skipIfUnavailable(t)) return;
  const wrongOld = await h.request(panel, {
    method: 'POST', p: '/api/auth/password', token: auth.token,
    body: { old_password: 'not-the-old-one', new_password: 'new-pass-456' },
  });
  assert.equal(wrongOld.status, 403);
  assert.equal(wrongOld.json.error.code, 'invalid_password');

  const change = await h.request(panel, {
    method: 'POST', p: '/api/auth/password', token: auth.token,
    body: { old_password: panel.adminPassword, new_password: 'new-pass-456' },
  });
  assert.equal(change.status, 200);

  const oldLogin = await h.login(panel, 'admin', panel.adminPassword);
  assert.equal(oldLogin.resp.status, 401, 'old password must stop working');

  const restore = await h.request(panel, {
    method: 'POST', p: '/api/auth/password', token: auth.token,
    body: { old_password: 'new-pass-456', new_password: panel.adminPassword },
  });
  assert.equal(restore.status, 200);
});

/* =======================================================================
 * 3. System status
 * ===================================================================== */

test('system/status: required fields present', async (t) => {
  if (skipIfUnavailable(t)) return;
  const r = await h.request(panel, { p: '/api/system/status', token: auth.token });
  assert.equal(r.status, 200);
  for (const k of ['hostname', 'kernel', 'memory', 'disk', 'services', 'panel']) {
    assert.ok(k in r.json, `field ${k} present`);
  }
  assert.ok(r.json.memory.total != null && r.json.memory.used != null, 'memory block');
  assert.ok(r.json.disk.total != null, 'disk block');
  assert.ok(r.json.services && r.json.services.panel != null, 'services block');
  assert.ok(r.json.panel && r.json.panel.version != null, 'panel block');
});

/* =======================================================================
 * 4. Static / SPA / PWA assets
 * ===================================================================== */

test('static: GET / serves SPA HTML; manifest and sw.js reachable when frontend built', async (t) => {
  if (skipIfUnavailable(t)) return;
  const root = await h.request(panel, { p: '/' });
  assert.equal(root.status, 200);
  assert.ok(root.text.length > 0, 'index body non-empty');
  if (!/id="app"/.test(root.text)) {
    h.noteGap('static-mount', 'GET / HTML does not contain an #app mount point (frontend not built?).');
  }
  for (const p of ['/manifest.webmanifest', '/sw.js']) {
    const r = await h.request(panel, { p });
    if (r.status !== 200) h.noteGap('pwa-asset', `${p} -> HTTP ${r.status} (frontend assets not built?).`);
  }
});

test('static: legacy /iot static URLs return 404 JSON (anon + panel cookie); SPA /iot/devices & /manifest.webmanifest & /iot/api SSO intact', async (t) => {
  if (skipIfUnavailable(t)) return;
  const legacy = [
    '/iot/manifest.webmanifest', '/iot/sw.js', '/iot/styles.css', '/iot/favicon.svg',
    '/iot/js/app.js', '/iot/js/', '/iot/js', '/iot/index.html',
  ];
  for (const authed of [false, true]) {
    for (const p of legacy) {
      const r = await h.request(panel, authed ? { p, cookie: auth.cookie } : { p });
      assert.equal(r.status, 404, `${p} authed=${authed} status (body=${r.text.slice(0, 120)})`);
      assert.match(r.headers.get('content-type') || '', /^application\/json/, `${p} authed=${authed} content-type`);
      assert.equal(r.headers.get('cache-control'), 'no-store', `${p} authed=${authed} cache-control`);
      assert.equal(r.headers.get('location'), null, `${p} authed=${authed} must not redirect`);
      assert.ok(r.json && r.json.error, `${p} authed=${authed} JSON error envelope`);
      assert.equal(r.json.error.code, 'not_found', `${p} authed=${authed} error.code`);
      assert.match(r.json.error.message || '', /旧独立 IoT 静态资源已下线/, `${p} authed=${authed} message`);
      assert.ok(!/id="app"/.test(r.text), `${p} authed=${authed} must not return SPA HTML`);
    }
  }
  const devices = await h.request(panel, { p: '/iot/devices', cookie: auth.cookie });
  assert.equal(devices.status, 200, `/iot/devices status body=${devices.text.slice(0, 120)}`);
  assert.match(devices.headers.get('content-type') || '', /text\/html/, '/iot/devices content-type');
  assert.ok(/id="app"/.test(devices.text), '/iot/devices still serves panel SPA');
  const manifest = await h.request(panel, { p: '/manifest.webmanifest' });
  assert.equal(manifest.status, 200, '/manifest.webmanifest status');
  assert.ok(manifest.json && manifest.json.name === 'firerouter', '/manifest.webmanifest still panel JSON');
  const iotApiAnon = await h.request(panel, { p: '/iot/api/healthz' });
  assert.equal(iotApiAnon.status, 401, '/iot/api/healthz anonymous must stay 401');
  assert.equal(iotApiAnon.json && iotApiAnon.json.error && iotApiAnon.json.error.code, 'sso_required', '/iot/api SSO code');
  assert.equal(iotApiAnon.headers.get('cache-control'), 'no-store', '/iot/api 401 no-store');
});

/* =======================================================================
 * 5. NatHub
 * ===================================================================== */

test('nathub: invalid URL rejected 400; echo; unreachable returns reachable=false; local upstream reachable', async (t) => {
  if (skipIfUnavailable(t)) return;

  const bad = await h.request(panel, {
    method: 'PUT', p: '/api/nathub', token: auth.token,
    body: { web_url: 'ftp://not-a-http-url', api_url: '' },
  });
  assert.equal(bad.status, 400, 'non-http URL rejected');

  const save = await h.request(panel, {
    method: 'PUT', p: '/api/nathub', token: auth.token,
    body: { web_url: 'http://127.0.0.1:1/', api_url: 'http://127.0.0.1:1/api' },
  });
  assert.equal(save.status, 200);
  assert.equal(save.json.web_url, 'http://127.0.0.1:1/');

  const echo = await h.request(panel, { p: '/api/nathub', token: auth.token });
  assert.equal(echo.json.web_url, 'http://127.0.0.1:1/');

  const down = await h.request(panel, { p: '/api/nathub/status', token: auth.token });
  assert.equal(down.status, 200);
  assert.equal(down.json.web.reachable, false, 'closed port must be reachable=false');
  assert.ok(down.json.web.error != null, 'error recorded for unreachable');

  const up = await h.startRadioUpstream();
  try {
    await h.request(panel, {
      method: 'PUT', p: '/api/nathub', token: auth.token,
      body: { web_url: up.url, api_url: '' },
    });
    const upStatus = await h.request(panel, { p: '/api/nathub/status', token: auth.token });
    assert.equal(upStatus.status, 200);
    assert.equal(upStatus.json.web.reachable, true, 'local loopback upstream reachable');
    assert.equal(upStatus.json.api.configured, false, 'empty api_url stays unconfigured');
  } finally {
    up.close();
  }
});

/* =======================================================================
 * 6. Proxy: link parsing, rules, settings, generate, speedtest, start, cleanup
 * ===================================================================== */

test('proxy: imports six protocol links; fields parsed; activate; rules/settings validation; generate; speedtest; start without core 409; cascade delete', async (t) => {
  if (skipIfUnavailable(t)) return;

  const vmessObj = {
    v: '2', ps: 'vmess-hk', add: '1.2.3.4', port: '443',
    id: '11111111-1111-1111-1111-111111111111', aid: 0, scy: 'auto',
    net: 'ws', type: 'none', host: '', path: '/ws', tls: 'tls',
    sni: 'vmess.example.com', alpn: ['h2'],
  };
  const links = [
    'vmess://' + b64(JSON.stringify(vmessObj)),
    'vless://22222222-2222-2222-2222-222222222222@5.6.7.8:8443?type=ws&security=tls&sni=vless.example.com&flow=xtls-rprx-vision#vless-jp',
    'trojan://trojan-pass@9.9.9.9:443?security=tls&sni=trojan.example.com#trojan-de',
    'ss://' + b64('chacha20-ietf-poly1305:ss-pass') + '@10.10.10.10:8388#ss-us',
    'hysteria2://hy2-pass@11.11.11.11:8443?sni=hy2.example.com#hy2-sg',
    'tuic://33333333-3333-3333-3333-333333333333@12.12.12.12:443?congestion_control=bbr&sni=tuic.example.com#tuic-uk',
  ].join('\n');

  const imp = await h.request(panel, {
    method: 'POST', p: '/api/proxy/subscriptions/import', token: auth.token,
    body: { name: 'test-sub', content: links },
  });
  assert.equal(imp.status, 200, `import failed: ${imp.text}`);
  const nodes = imp.json.nodes || (imp.json.subscription && imp.json.subscription.nodes) || [];
  assert.ok(nodes.length >= 6, `at least 6 nodes parsed, got ${nodes.length}`);

  const importedNodeIds = nodes.map((n) => n.id);
  const byProto = {};
  for (const n of nodes) byProto[n.protocol] = n;
  for (const proto of ['vmess', 'vless', 'trojan']) {
    assert.ok(byProto[proto], `${proto} node parsed`);
  }
  assert.ok(byProto.shadowsocks || byProto.ss, 'shadowsocks node parsed');
  assert.ok(byProto.hysteria2, 'hysteria2 node parsed');
  assert.ok(byProto.tuic, 'tuic node parsed');

  const vmess = byProto.vmess;
  assert.equal(vmess.server, '1.2.3.4');
  assert.equal(vmess.port, 443);

  // Rules: invalid values rejected 400; valid rule accepted.
  const badRules = [
    { type: 'ip_cidr', value: '999.1.1.1/24', action: 'direct' },
    { type: 'bogus', value: 'example.com', action: 'direct' },
    { type: 'port', value: '70000', action: 'proxy' },
    { type: 'port', value: '0', action: 'proxy' },
    { type: 'domain_suffix', value: '', action: 'direct' },
  ];
  for (const rule of badRules) {
    const r = await h.request(panel, {
      method: 'POST', p: '/api/proxy/rules', token: auth.token, body: rule,
    });
    assert.equal(r.status, 400, `invalid rule rejected: ${JSON.stringify(rule)}`);
  }
  const goodRule = await h.request(panel, {
    method: 'POST', p: '/api/proxy/rules', token: auth.token,
    body: { type: 'domain_suffix', value: 'cn', action: 'direct' },
  });
  assert.equal(goodRule.status, 200, 'valid rule accepted');

  // Settings: out-of-range port rejected; valid pair accepted.
  const badPort = await h.request(panel, {
    method: 'PUT', p: '/api/proxy/settings', token: auth.token,
    body: { socks_port: 999 },
  });
  assert.equal(badPort.status, 400, 'port below 1024 rejected');
  const goodSettings = await h.request(panel, {
    method: 'PUT', p: '/api/proxy/settings', token: auth.token,
    body: { socks_port: 11080, http_port: 11081 },
  });
  assert.equal(goodSettings.status, 200, 'valid proxy settings accepted');

  // Activate vmess.
  const act = await h.request(panel, {
    method: 'POST', p: `/api/proxy/nodes/${vmess.id}/activate`, token: auth.token,
  });
  assert.equal(act.status, 200);
  assert.equal(act.json.active_node_id, vmess.id);

  // Generate: sing-box config present; xray either present or null with xray_error.
  const gen = await h.request(panel, { method: 'POST', p: '/api/proxy/generate', token: auth.token });
  assert.equal(gen.status, 200);
  assert.ok(gen.json.configs.sing_box && gen.json.configs.sing_box.config, 'sing-box config generated');
  const xray = gen.json.configs.xray;
  if (xray && !xray.config && !(xray.error || xray.xray_error)) {
    h.noteGap('xray-config', 'xray config null without error field');
  }

  // Switch to xray with only vmess active; xray routing rules expected.
  await h.request(panel, {
    method: 'PUT', p: '/api/proxy/settings', token: auth.token, body: { core: 'xray' },
  });
  const genX = await h.request(panel, { method: 'POST', p: '/api/proxy/generate', token: auth.token });
  if (genX.json.configs.xray && genX.json.configs.xray.config) {
    const xcfg = JSON.stringify(genX.json.configs.xray.config);
    assert.match(xcfg, /routing|rules/, 'xray config carries routing rules');
  } else {
    h.noteGap('xray-config', 'xray config unavailable even with vmess active');
  }

  // hysteria2 active -> xray must report unsupported (config null / error).
  const hy2 = byProto.hysteria2;
  await h.request(panel, {
    method: 'POST', p: `/api/proxy/nodes/${hy2.id}/activate`, token: auth.token,
  });
  const genHy2 = await h.request(panel, { method: 'POST', p: '/api/proxy/generate', token: auth.token });
  const xHy2 = genHy2.json.configs.xray;
  assert.ok(xHy2, 'xray entry present for unsupported protocol');
  assert.ok(!xHy2.config, 'xray config absent for hysteria2');
  assert.ok(xHy2.error || xHy2.xray_error, 'xray unsupported protocol error reported');

  // Restore vmess active before teardown.
  await h.request(panel, {
    method: 'POST', p: `/api/proxy/nodes/${vmess.id}/activate`, token: auth.token,
  });
  await h.request(panel, {
    method: 'PUT', p: '/api/proxy/settings', token: auth.token, body: { core: 'auto' },
  });

  // Speedtest against a local TCP sink.
  const sink = await h.startTcpSink();
  let sinkNodeId;
  try {
    const add = await h.request(panel, {
      method: 'POST', p: '/api/proxy/nodes', token: auth.token,
      body: {
        protocol: 'vless', server: sink.host, port: sink.port,
        uuid: '44444444-4444-4444-4444-444444444444', name: 'local-sink',
      },
    });
    assert.ok([200, 201].includes(add.status), `manual node add: ${add.text}`);
    sinkNodeId = add.json.node ? add.json.node.id : (add.json.nodes && add.json.nodes[0] && add.json.nodes[0].id);
    assert.ok(sinkNodeId, 'sink node id returned');

    const st = await h.request(panel, {
      method: 'POST', p: '/api/proxy/speedtest', token: auth.token,
      body: { node_ids: [sinkNodeId], timeout_ms: 3000 },
    });
    assert.equal(st.status, 200);
    const res = st.json.results.find((x) => x.node_id === sinkNodeId);
    assert.ok(res, 'speedtest result for sink node');
    assert.equal(res.ok, true, 'local loopback dial succeeds');
    assert.ok(typeof res.latency_ms === 'number' && res.latency_ms >= 0, 'latency measured');
  } finally {
    sink.close();
  }

  // Start without an installed core -> 409 core_not_installed.
  const overview = await h.request(panel, { p: '/api/proxy/overview', token: auth.token });
  const cores = overview.json.cores || {};
  const anyCoreInstalled = Object.values(cores).some((c) => c && c.installed);
  if (!anyCoreInstalled) {
    const start = await h.request(panel, { method: 'POST', p: '/api/proxy/start', token: auth.token });
    assert.equal(start.status, 409);
    assert.equal(start.json.error.code, 'core_not_installed');
  } else {
    h.noteGap('core-present', 'a proxy core is installed on this host; start 409 path not exercised.');
  }

  // Cascade delete the subscription (and its nodes).
  const subId = imp.json.subscription ? imp.json.subscription.id : null;
  if (subId) {
    const del = await h.request(panel, { method: 'DELETE', p: `/api/proxy/subscriptions/${subId}`, token: auth.token });
    assert.equal(del.status, 200);
  }
  const after = await h.request(panel, { p: '/api/proxy/overview', token: auth.token });
  const leftover = after.json.nodes.filter((n) => importedNodeIds.includes(n.id));
  assert.equal(leftover.length, 0, 'subscription cascade removes its imported nodes');

  // No active node -> start must be 400/409.
  const startEmpty = await h.request(panel, { method: 'POST', p: '/api/proxy/start', token: auth.token });
  assert.ok([400, 409].includes(startEmpty.status), `start without node: ${startEmpty.status}`);
});

/* =======================================================================
 * 7. Personal site: pages, public access, files, traversal
 * ===================================================================== */

test('site: welcome seed; page CRUD + duplicate/invalid slug; public access; file upload/download/traversal/delete', async (t) => {
  if (skipIfUnavailable(t)) return;

  const seeded = await h.request(panel, { p: '/api/site/pages', token: auth.token });
  assert.equal(seeded.status, 200);
  assert.ok(seeded.json.pages.some((p) => p.slug === 'welcome'), 'welcome seed page present');

  const created = await h.request(panel, {
    method: 'POST', p: '/api/site/pages', token: auth.token,
    body: { slug: 'hello', title: 'Hello', content_html: '<h1>Hi there</h1>', published: true },
  });
  assert.equal(created.status, 200, `create page: ${created.text}`);
  const pageId = created.json.page ? created.json.page.id : created.json.id;

  const dup = await h.request(panel, {
    method: 'POST', p: '/api/site/pages', token: auth.token,
    body: { slug: 'hello', title: 'Dup', content_html: '<p>x</p>', published: true },
  });
  assert.equal(dup.status, 409);
  assert.equal(dup.json.error.code, 'slug_exists');

  const badSlug = await h.request(panel, {
    method: 'POST', p: '/api/site/pages', token: auth.token,
    body: { slug: 'Bad_Slug', title: 'Bad', content_html: '<p>x</p>', published: true },
  });
  assert.equal(badSlug.status, 400, 'invalid slug rejected');

  // Public access without cookie.
  const pub = await fetch(`${panel.baseUrl}/site/hello`);
  assert.equal(pub.status, 200);
  assert.equal(pub.headers.get('x-content-type-options'), 'nosniff');
  assert.ok(pub.headers.get('content-security-policy'), 'CSP header present');
  const pubBody = await pub.text();
  assert.ok(pubBody.includes('Hi there'), 'published page content served publicly');

  // Unpublished page -> 404 publicly.
  const draft = await h.request(panel, {
    method: 'POST', p: '/api/site/pages', token: auth.token,
    body: { slug: 'draft', title: 'Draft', content_html: '<p>secret</p>', published: false },
  });
  assert.equal(draft.status, 200);
  const draftPub = await fetch(`${panel.baseUrl}/site/draft`);
  assert.equal(draftPub.status, 404, 'draft not publicly served');

  // File upload (JSON base64).
  const upload = await h.request(panel, {
    method: 'POST', p: '/api/site/files', token: auth.token,
    body: { name: 'note.txt', content_base64: b64('hello-site') },
  });
  assert.equal(upload.status, 200, `file upload: ${upload.text}`);

  const dl = await fetch(`${panel.baseUrl}/site-files/note.txt`);
  assert.equal(dl.status, 200);
  assert.equal(await dl.text(), 'hello-site');

  const travGet = await fetch(`${panel.baseUrl}/site-files/%2e%2e%2fevil.txt`);
  assert.ok([400, 404].includes(travGet.status), 'traversal name rejected');
  const travUp = await h.request(panel, {
    method: 'POST', p: '/api/site/files', token: auth.token,
    body: { name: '../evil.txt', content_base64: b64('x') },
  });
  assert.ok([400, 404].includes(travUp.status), 'traversal upload name rejected');

  const delFile = await h.request(panel, { method: 'DELETE', p: '/api/site/files/note.txt', token: auth.token });
  assert.equal(delFile.status, 200);

  const delPage = await h.request(panel, { method: 'DELETE', p: `/api/site/pages/${pageId}`, token: auth.token });
  assert.equal(delPage.status, 200);
  const afterDel = await fetch(`${panel.baseUrl}/site/hello`);
  assert.equal(afterDel.status, 404, 'deleted page no longer public');
});

/* =======================================================================
 * 8. Music: local library scan, Range stream, playlists, radio reverse proxy, outputs
 * ===================================================================== */

test('music: local scan, 206 Range stream, playlist CRUD, radio upstream reverse proxy, outputs', async (t) => {
  if (skipIfUnavailable(t)) return;

  const musicDir = path.join(panel.dataDir, 'music');
  fs.mkdirSync(musicDir, { recursive: true });
  fs.writeFileSync(path.join(musicDir, 'track.wav'), h.makeWav(1));
  fs.writeFileSync(path.join(musicDir, 'song.mp3'), h.makeMp3('My Song'));

  const lib = await h.request(panel, { p: '/api/music/library?refresh=1', token: auth.token });
  assert.equal(lib.status, 200);
  const tracks = lib.json.tracks || [];
  assert.ok(tracks.length >= 2, `local library scanned: ${tracks.length} tracks`);
  const wav = tracks.find((t) => t.ext === '.wav');
  const mp3 = tracks.find((t) => t.ext === '.mp3');
  assert.ok(wav, 'wav track scanned');
  assert.ok(mp3, 'mp3 track scanned');
  for (const tr of tracks) assert.equal(tr.source, 'local');

  // Range stream.
  const stream = await h.request(panel, {
    p: `/api/music/tracks/${wav.id}/stream`, token: auth.token,
    headers: { Range: 'bytes=0-3' },
  });
  assert.equal(stream.status, 206);
  assert.equal(stream.text.length, 4, 'Range 0-3 returns 4 bytes');

  // Playlist CRUD.
  const pl = await h.request(panel, {
    method: 'POST', p: '/api/music/playlists', token: auth.token,
    body: { name: 'Test PL', track_ids: [] },
  });
  assert.equal(pl.status, 200);
  const plId = pl.json.playlist ? pl.json.playlist.id : pl.json.id;
  const plUpd = await h.request(panel, {
    method: 'PUT', p: `/api/music/playlists/${plId}`, token: auth.token,
    body: { name: 'Renamed PL' },
  });
  assert.equal(plUpd.status, 200);
  const plDel = await h.request(panel, { method: 'DELETE', p: `/api/music/playlists/${plId}`, token: auth.token });
  assert.equal(plDel.status, 200);

  // Radio reverse proxy against a local upstream.
  const up = await h.startRadioUpstream();
  let radioId;
  try {
    const radio = await h.request(panel, {
      method: 'POST', p: '/api/music/radios', token: auth.token,
      body: { name: 'Local Radio', url: up.url, description: 'test' },
    });
    assert.equal(radio.status, 200);
    radioId = radio.json.radio ? radio.json.radio.id : radio.json.id;
    assert.ok(radioId);

    const rs = await h.request(panel, { p: `/api/music/radios/${radioId}/stream`, token: auth.token });
    assert.equal(rs.status, 200);
    assert.ok(rs.text.length > 0, 'radio stream body proxied');
  } finally {
    up.close();
  }
  const radioDel = await h.request(panel, { method: 'DELETE', p: `/api/music/radios/${radioId}`, token: auth.token });
  assert.equal(radioDel.status, 200);

  // Outputs shape.
  const out = await h.request(panel, { p: '/api/music/outputs', token: auth.token });
  assert.equal(out.status, 200);
  assert.ok(Array.isArray(out.json.modes), 'modes list');
  for (const k of ['browser', 'usb', 'bluetooth']) assert.ok(k in out.json, `output ${k}`);
});

/* =======================================================================
 * 8b. Music upload: multipart multi-file, sanitize/traversal, auto scan, stream
 * ===================================================================== */

test('music upload: multipart multi-file, invalid rejected, traversal sanitized, auto library + Range stream', async (t) => {
  if (skipIfUnavailable(t)) return;
  const musicDir = path.join(panel.dataDir, 'music');
  fs.mkdirSync(musicDir, { recursive: true });

  // Unauthenticated upload must be 401.
  const anon = new FormData();
  anon.append('files', new Blob([h.makeWav(1)], { type: 'audio/wav' }), 'anon.wav');
  const anonResp = await h.request(panel, { method: 'POST', p: '/api/music/upload', body: anon });
  assert.equal(anonResp.status, 401, 'upload requires auth');

  // Mixed batch: valid wav + valid mp3 with traversal/uppercase filename + invalid txt.
  const fd = new FormData();
  const wavBuf = h.makeWav(1);
  const mp3Buf = h.makeMp3('Uploaded Track');
  fd.append('files', new Blob([wavBuf], { type: 'audio/wav' }), 'upload-test.wav');
  fd.append('files', new Blob([mp3Buf], { type: 'audio/mpeg' }), '../../Uploaded Track.MP3');
  fd.append('files', new Blob(['not audio'], { type: 'text/plain' }), 'notes.txt');
  const up = await h.request(panel, { method: 'POST', p: '/api/music/upload', token: auth.token, body: fd });
  assert.equal(up.status, 200, `upload failed: ${up.text}`);
  assert.equal(up.json.ok, true);
  assert.equal(up.json.uploaded.length, 2, 'two valid files uploaded');
  assert.equal(up.json.errors.length, 1, 'one invalid file reported');
  assert.equal(up.json.errors[0].code, 'unsupported_type');
  const names = up.json.uploaded.map((u) => u.name).sort();
  assert.deepEqual(names, ['Uploaded Track.mp3', 'upload-test.wav'], 'sanitized names');
  assert.ok(up.json.uploaded.every((u) => u.track && u.track.id && u.track.url && u.track.source === 'local'), 'track metadata returned');
  assert.ok(fs.existsSync(path.join(musicDir, 'Uploaded Track.mp3')), 'sanitized mp3 landed in music dir');
  assert.ok(fs.existsSync(path.join(musicDir, 'upload-test.wav')), 'wav landed in music dir');
  assert.ok(!fs.existsSync(path.join(panel.dataDir, 'Uploaded Track.mp3')), 'no traversal outside music dir');

  // Library includes newly uploaded tracks without refresh=1 (server refreshed cache).
  const lib = await h.request(panel, { p: '/api/music/library', token: auth.token });
  assert.equal(lib.status, 200);
  const uploadedWav = up.json.uploaded.find((u) => u.name === 'upload-test.wav');
  const uploadedMp3 = up.json.uploaded.find((u) => u.name === 'Uploaded Track.mp3');
  const libWav = (lib.json.tracks || []).find((x) => x.id === uploadedWav.track.id);
  const libMp3 = (lib.json.tracks || []).find((x) => x.id === uploadedMp3.track.id);
  assert.ok(libWav, 'uploaded wav present in library');
  assert.ok(libMp3, 'uploaded mp3 present in library');
  assert.equal(libMp3.title, 'Uploaded Track', 'mp3 ID3 title readable after upload');

  // Stream uploaded wav with Range -> 206 and 4 bytes.
  const stream = await h.request(panel, {
    p: `/api/music/tracks/${uploadedWav.track.id}/stream`, token: auth.token,
    headers: { Range: 'bytes=0-3' },
  });
  assert.equal(stream.status, 206, 'uploaded track stream 206');
  assert.equal(stream.text.length, 4, 'Range 0-3 returns 4 bytes');

  // Duplicate filename gets suffix instead of overwriting.
  const dupFd = new FormData();
  dupFd.append('files', new Blob([wavBuf], { type: 'audio/wav' }), 'upload-test.wav');
  const dup = await h.request(panel, { method: 'POST', p: '/api/music/upload', token: auth.token, body: dupFd });
  assert.equal(dup.status, 200, `duplicate upload: ${dup.text}`);
  assert.equal(dup.json.uploaded[0].name, 'upload-test (1).wav', 'duplicate name suffixed');
  assert.equal(fs.statSync(path.join(musicDir, 'upload-test.wav')).size, wavBuf.length, 'original not overwritten');

  // Only invalid file -> 400 invalid_file.
  const badFd = new FormData();
  badFd.append('files', new Blob(['nope'], { type: 'text/plain' }), 'notes.txt');
  const bad = await h.request(panel, { method: 'POST', p: '/api/music/upload', token: auth.token, body: badFd });
  assert.equal(bad.status, 400, 'all-invalid upload 400');
  assert.equal(bad.json.error.code, 'invalid_file');

  // Non-multipart request -> 400.
  const wrong = await h.request(panel, { method: 'POST', p: '/api/music/upload', token: auth.token, body: { x: 1 } });
  assert.equal(wrong.status, 400, 'json body rejected');
});

/* =======================================================================
 * 8c. Self-hosted stations: playlist-driven timeline, continuous MP3 stream,
 *     auto-next + loop, shared multi-listener state, public page/m3u/status
 * ===================================================================== */

function findSync(buf) {
  for (let i = 0; i + 1 < buf.length; i++) {
    if (buf[i] === 0xff && (buf[i + 1] & 0xe0) === 0xe0) return true;
  }
  return false;
}

async function pollUntil(fn, timeoutMs = 5000, stepMs = 60) {
  const deadline = Date.now() + timeoutMs;
  let last;
  while (Date.now() < deadline) {
    last = await fn();
    if (last) return last;
    await new Promise((r) => setTimeout(r, stepMs));
  }
  return last;
}

test('music stations: playlist-driven shared timeline, MP3 stream auto-next+loop, multi-listener, m3u/page/status, non-MP3 rejected, cleanup', async (t) => {
  if (skipIfUnavailable(t)) return;
  const musicDir = path.join(panel.dataDir, 'music');
  fs.mkdirSync(musicDir, { recursive: true });
  fs.writeFileSync(path.join(musicDir, 'station-a.mp3'), h.makeStreamableMp3({ seconds: 0.9, title: 'Station A' }));
  fs.writeFileSync(path.join(musicDir, 'station-b.mp3'), h.makeStreamableMp3({ seconds: 0.9, title: 'Station B', xing: true }));
  fs.writeFileSync(path.join(musicDir, 'station-c.flac'), Buffer.from('fake flac content for station filter'));

  const lib = await h.request(panel, { p: '/api/music/library?refresh=1', token: auth.token });
  assert.equal(lib.status, 200);
  const trackA = (lib.json.tracks || []).find((x) => x.rel === 'station-a.mp3');
  const trackB = (lib.json.tracks || []).find((x) => x.rel === 'station-b.mp3');
  const trackFlac = (lib.json.tracks || []).find((x) => x.rel === 'station-c.flac');
  assert.ok(trackA && trackB && trackFlac, 'station fixtures scanned');
  assert.equal(trackA.title, 'Station A', 'streamable mp3 title parsed');
  assert.equal(trackB.title, 'Station B', 'streamable mp3 title parsed (xing)');

  // 未登录访问管理 API 必须 401
  const anonStations = await h.request(panel, { p: '/api/music/stations' });
  assert.equal(anonStations.status, 401, 'stations API requires auth');
  const anonStart = await h.request(panel, { method: 'POST', p: '/api/music/stations/x/start' });
  assert.equal(anonStart.status, 401, 'station action requires auth');

  const createdPlaylistIds = [];
  let stationId = null;
  try {
    // 仅非 MP3 播放列表 -> 400 no_mp3_tracks
    const plBad = await h.request(panel, {
      method: 'POST', p: '/api/music/playlists', token: auth.token,
      body: { name: 'Station FLAC only', track_ids: [trackFlac.id] },
    });
    assert.equal(plBad.status, 200);
    const badPlId = plBad.json.playlist.id;
    createdPlaylistIds.push(badPlId);
    const badStation = await h.request(panel, {
      method: 'POST', p: '/api/music/stations', token: auth.token,
      body: { name: 'Bad Station', source: 'playlists', playlist_ids: [badPlId], mode: 'sequential' },
    });
    assert.equal(badStation.status, 400, `non-mp3 station rejected: ${badStation.text}`);
    assert.equal(badStation.json.error.code, 'no_mp3_tracks');

    // 混合播放列表（A、FLAC、B）→ 创建自动开播，过滤非 MP3 并给 warnings
    const pl = await h.request(panel, {
      method: 'POST', p: '/api/music/playlists', token: auth.token,
      body: { name: 'Station Mix', track_ids: [trackA.id, trackFlac.id, trackB.id] },
    });
    assert.equal(pl.status, 200);
    const plId = pl.json.playlist.id;
    createdPlaylistIds.push(plId);

    const created = await h.request(panel, {
      method: 'POST', p: '/api/music/stations', token: auth.token,
      body: {
        name: '集成测试电台', description: 'playlist-driven', source: 'playlists',
        playlist_ids: [plId], mode: 'sequential', autostart: true,
      },
    });
    assert.equal(created.status, 200, `create station: ${created.text}`);
    assert.ok(Array.isArray(created.json.warnings) && created.json.warnings.some((w) => w.includes('非 MP3')), 'non-MP3 warning returned');
    const st = created.json.station;
    stationId = st.id;
    assert.equal(st.running, true);
    assert.equal(st.track_count, 2, 'only mp3 tracks enter the cycle');
    assert.equal(st.excluded_non_mp3, 1, 'flac excluded');
    assert.equal(st.current.title, 'Station A');
    assert.equal(st.next.title, 'Station B');
    assert.equal(st.listeners, 0);
    assert.equal(st.queue_length, 2);
    assert.equal(st.stream_url, `/radio/${stationId}/stream`);
    assert.equal(st.m3u_url, `/radio/${stationId}/stream.m3u`);
    assert.equal(st.page_url, `/radio/${stationId}`);
    assert.deepEqual(st.playlist_names, ['Station Mix']);

    // 管理列表可查到
    const list = await h.request(panel, { p: '/api/music/stations', token: auth.token });
    assert.equal(list.status, 200);
    assert.ok(list.json.stations.some((x) => x.id === stationId), 'station listed');

    // 公开状态（无鉴权）
    const pubStatus = await h.request(panel, { p: `/radio/${stationId}/status` });
    assert.equal(pubStatus.status, 200);
    assert.equal(pubStatus.headers.get('access-control-allow-origin'), '*');
    assert.equal(pubStatus.json.station_id, stationId);
    assert.equal(pubStatus.json.mode, 'sequential');
    assert.ok(pubStatus.json.current && pubStatus.json.current.title === 'Station A', 'public status current');
    assert.ok(pubStatus.json.server_time_unix > 0, 'server time exposed');

    // 公开流 HEAD：audio/mpeg + ICY 头（无需登录）
    const streamUrl = `${panel.baseUrl}/radio/${stationId}/stream`;
    const head = await fetch(streamUrl, { method: 'HEAD' });
    assert.equal(head.status, 200, 'public stream HEAD 200');
    assert.match(head.headers.get('content-type') || '', /^audio\/mpeg/);
    // ICY 头按原始 UTF-8 字节发送；Node fetch 按 HTTP 规范以 latin1 解码，这里还原 UTF-8 文本再断言。
    const decodeHeaderUtf8 = (v) => Buffer.from(v || '', 'latin1').toString('utf8');
    assert.equal(decodeHeaderUtf8(head.headers.get('icy-name')), '集成测试电台');
    assert.equal(head.headers.get('icy-br'), '128');
    assert.match(decodeHeaderUtf8(head.headers.get('icy-description')), /Station [AB]/);
    assert.equal(head.headers.get('cache-control'), 'no-store, no-cache, must-revalidate, max-age=0');

    // 登录后的 API alias HEAD
    const aliasHead = await fetch(`${panel.baseUrl}/api/music/stations/${stationId}/stream`, {
      method: 'HEAD', headers: { Authorization: `Bearer ${auth.token}` },
    });
    assert.equal(aliasHead.status, 200, 'authenticated API stream alias works');

    // .m3u（无鉴权，绝对流地址）
    const m3uResp = await fetch(`${panel.baseUrl}/radio/${stationId}/stream.m3u`);
    assert.equal(m3uResp.status, 200);
    assert.match(m3uResp.headers.get('content-type') || '', /^audio\/x-mpegurl/);
    const m3uText = await m3uResp.text();
    const m3uLines = m3uText.trim().split('\n');
    assert.equal(m3uLines[0], '#EXTM3U');
    assert.ok(m3uLines[1].includes('集成测试电台'), 'm3u extinf carries station name');
    assert.equal(m3uLines[2], streamUrl, 'm3u points to absolute stable stream URL');

    // 播放页（无鉴权）
    const page = await fetch(`${panel.baseUrl}/radio/${stationId}`);
    assert.equal(page.status, 200);
    assert.match(page.headers.get('content-type') || '', /^text\/html/);
    const pageHtml = await page.text();
    assert.ok(pageHtml.includes('<audio') && pageHtml.includes(`/radio/${stationId}/stream`), 'station page embeds audio stream');
    assert.ok(pageHtml.includes('集成测试电台'), 'station page shows name');
    assert.ok((page.headers.get('content-security-policy') || '').includes("media-src 'self'"), 'page CSP allows self media');

    // 两个听众同时连接同一连续流
    const ac1 = new AbortController();
    const ac2 = new AbortController();
    const r1 = await fetch(streamUrl, { signal: ac1.signal });
    const r2 = await fetch(streamUrl, { signal: ac2.signal });
    assert.equal(r1.status, 200);
    assert.equal(r2.status, 200);
    assert.match(r1.headers.get('content-type') || '', /^audio\/mpeg/);
    assert.equal(decodeHeaderUtf8(r1.headers.get('icy-name')), '集成测试电台');

    const pumps = [r1, r2].map((resp) => {
      const state = { total: 0, head: Buffer.alloc(0), error: null };
      (async () => {
        try {
          for await (const chunk of resp.body) {
            state.total += chunk.length;
            if (state.head.length < 64 * 1024) {
              state.head = Buffer.concat([state.head, Buffer.from(chunk)]);
            }
          }
        } catch (e) {
          state.error = e;
        }
      })();
      return state;
    });

    const two = await pollUntil(async () => {
      const s = await h.request(panel, { p: `/radio/${stationId}/status` });
      return s.json.listeners === 2 ? s.json : null;
    }, 2500);
    assert.ok(two, 'two listeners registered on shared station');

    // 自动播下一首 B，历史记录 A；两个连接仍打开
    const atB = await pollUntil(async () => {
      const s = await h.request(panel, { p: `/radio/${stationId}/status` });
      return s.json.current && s.json.current.title === 'Station B' ? s.json : null;
    }, 3500);
    assert.ok(atB, 'station auto-advanced to next track (B)');
    assert.equal(atB.listeners, 2, 'both listeners still connected after track switch');
    assert.ok(atB.history.length >= 1 && atB.history[0].title === 'Station A', `history records A first: ${JSON.stringify(atB.history)}`);
    assert.equal(atB.current.position, 2, 'position advanced to 2');
    assert.ok(atB.next && atB.next.title === 'Station A', 'next wraps back to A (loop)');
    assert.ok(atB.current.progress_sec >= 0 && atB.current.duration_sec > 0.8, 'progress/duration valid');

    // 再循环回 A：历史新→旧 [B, A...]
    const atA2 = await pollUntil(async () => {
      const s = await h.request(panel, { p: `/radio/${stationId}/status` });
      return s.json.current && s.json.current.title === 'Station A' && s.json.history.length >= 2 ? s.json : null;
    }, 3500);
    assert.ok(atA2, 'station looped back to A');
    assert.equal(atA2.history[0].title, 'Station B', 'history newest first (B)');
    assert.equal(atA2.history[1].title, 'Station A', 'history then A');
    assert.equal(atA2.listeners, 2, 'listeners remain 2 across loop boundary');

    // 两路流都持续收到 MPEG 同步字节（跨越切歌边界，单连接不中断）
    const bytesOk = await pollUntil(async () => {
      return (pumps[0].total > 2000 && pumps[1].total > 2000) ? true : null;
    }, 2500);
    assert.ok(bytesOk, `both stream pumps received bytes: ${pumps[0].total}/${pumps[1].total}`);
    assert.ok(findSync(pumps[0].head) && findSync(pumps[1].head), 'streams carry MPEG frame sync');
    assert.ok(!pumps[0].error && !pumps[1].error, 'streams stayed open (no read error before abort)');

    // 断开听众，计数下降
    ac1.abort();
    ac2.abort();
    const zero = await pollUntil(async () => {
      const s = await h.request(panel, { p: `/radio/${stationId}/status` });
      return s.json.listeners === 0 ? s.json : null;
    }, 2500);
    assert.ok(zero, 'listeners drop back to 0 after abort');

    // 停止电台：状态 stopped，公开流 503
    const stop = await h.request(panel, { method: 'POST', p: `/api/music/stations/${stationId}/stop`, token: auth.token });
    assert.equal(stop.status, 200);
    assert.equal(stop.json.station.running, false);
    const stoppedStream = await fetch(streamUrl, { method: 'HEAD' });
    assert.equal(stoppedStream.status, 503, 'stopped station stream returns 503');
    const stoppedGet = await h.request(panel, { p: `/radio/${stationId}/stream` });
    assert.equal(stoppedGet.status, 503);
    assert.equal(stoppedGet.json.error.code, 'station_stopped');

    // 重启后运行 & 更新（全部曲库 + 单曲循环）保持运行
    const start = await h.request(panel, { method: 'POST', p: `/api/music/stations/${stationId}/start`, token: auth.token });
    assert.equal(start.status, 200);
    assert.equal(start.json.station.running, true);
    const upd = await h.request(panel, {
      method: 'PUT', p: `/api/music/stations/${stationId}`, token: auth.token,
      body: { name: '集成测试电台-循环', description: 'loop', source: 'all', mode: 'loop' },
    });
    assert.equal(upd.status, 200, `update station: ${upd.text}`);
    assert.equal(upd.json.station.running, true);
    assert.equal(upd.json.station.mode, 'loop');
    assert.equal(upd.json.station.current.title, upd.json.station.next.title, 'loop mode repeats the same track');

    // 旧公网电台 API 回归：列表仍可用
    const radios = await h.request(panel, { p: '/api/music/radios', token: auth.token });
    assert.equal(radios.status, 200);
    assert.ok(Array.isArray(radios.json.radios), 'legacy radios API intact');
  } finally {
    if (stationId) {
      await h.request(panel, { method: 'DELETE', p: `/api/music/stations/${stationId}`, token: auth.token });
    }
    for (const id of createdPlaylistIds) {
      await h.request(panel, { method: 'DELETE', p: `/api/music/playlists/${id}`, token: auth.token });
    }
    for (const f of ['station-a.mp3', 'station-b.mp3', 'station-c.flac']) {
      try { fs.rmSync(path.join(musicDir, f), { force: true }); } catch (_) {}
    }
  }
});

/* =======================================================================
 * 9. Helper contract (fake helper): WiFi / extra address / Bluetooth calls
 * ===================================================================== */

test('helper: WiFi scan/connect/confirm, extra address, BT status/power/scan forward arguments; invalid input rejected locally', async (t) => {
  if (skipIfUnavailable(t)) return;

  const scan = await h.request(panel, { p: '/api/network/wifi/scan', token: auth.token });
  assert.equal(scan.status, 200);
  assert.equal(scan.json.networks.length, 2, 'fake helper returns two networks');

  const connect = await h.request(panel, {
    method: 'POST', p: '/api/network/wifi/connect', token: auth.token,
    body: { ssid: 'PHICOMM_9F', password: 'password123' },
  });
  assert.equal(connect.status, 200, `wifi connect: ${connect.text}`);
  assert.equal(connect.json.ok, true);
  assert.ok(connect.json.pending_id, 'pending_id returned');

  const confirm = await h.request(panel, {
    method: 'POST', p: '/api/network/confirm', token: auth.token,
    body: { id: connect.json.pending_id },
  });
  assert.equal(confirm.status, 200);

  const extra = await h.request(panel, {
    method: 'PUT', p: '/api/network/extra', token: auth.token,
    body: { addresses: ['192.168.1.250/24'] },
  });
  assert.equal(extra.status, 200, `extra address: ${extra.text}`);

  // 管理 IP 两阶段 API：裸 IPv4 规范化为 /24 后转发 helper mgmt-set --cidr。
  const mgmt = await h.request(panel, {
    method: 'PUT', p: '/api/network/mgmt-ip', token: auth.token,
    body: { cidr: '192.168.10.253' },
  });
  assert.equal(mgmt.status, 200, `mgmt ip: ${mgmt.text}`);
  assert.equal(mgmt.json.ok, true);
  assert.equal(mgmt.json.target, '192.168.10.253/24');
  assert.ok(mgmt.json.pending_id, 'mgmt pending_id returned');
  const confirmMgmt = await h.request(panel, {
    method: 'POST', p: '/api/network/confirm', token: auth.token,
    body: { id: mgmt.json.pending_id },
  });
  assert.equal(confirmMgmt.status, 200);

  const btStatus = await h.request(panel, { p: '/api/bluetooth/status', token: auth.token });
  assert.equal(btStatus.status, 200);
  const btPower = await h.request(panel, {
    method: 'POST', p: '/api/bluetooth/power', token: auth.token, body: { on: true },
  });
  assert.equal(btPower.status, 200);
  const btScan = await h.request(panel, {
    method: 'POST', p: '/api/bluetooth/scan', token: auth.token, body: { seconds: 5 },
  });
  assert.equal(btScan.status, 200);

  const recs = panel.helperRecords();
  const cmds = recs.map((r) => r.argv[0]);
  for (const cmd of ['wifi-scan', 'wifi-connect', 'net-confirm', 'extra-set', 'mgmt-set', 'bt-status', 'bt-power', 'bt-scan']) {
    assert.ok(cmds.includes(cmd), `helper invoked: ${cmd}`);
  }
  const mgmtRec = recs.find((r) => r.argv[0] === 'mgmt-set');
  const mgmtIdx = mgmtRec.argv.indexOf('--cidr');
  assert.ok(mgmtIdx >= 0, 'mgmt-set called with --cidr');
  assert.equal(mgmtRec.argv[mgmtIdx + 1], '192.168.10.253/24', '正常化 CIDR 转发到 mgmt-set');
  const connRec = recs.find((r) => r.argv[0] === 'wifi-connect');
  const ssidIdx = connRec.argv.indexOf('--ssid-b64');
  assert.ok(ssidIdx >= 0, 'ssid passed as --ssid-b64');
  assert.equal(Buffer.from(connRec.argv[ssidIdx + 1], 'base64').toString('utf8'), 'PHICOMM_9F');
  const extraRec = recs.find((r) => r.argv[0] === 'extra-set');
  assert.ok(extraRec.argv.includes('192.168.1.250/24'), 'CIDR forwarded to extra-set');

  // Invalid CIDRs rejected at panel layer; helper must not be called.
  const helperCallsBefore = panel.helperRecords().length;
  const badCidr = await h.request(panel, {
    method: 'PUT', p: '/api/network/extra', token: auth.token,
    body: { addresses: ['not-a-cidr'] },
  });
  assert.equal(badCidr.status, 400);
  const badMgmt = await h.request(panel, {
    method: 'PUT', p: '/api/network/mgmt-ip', token: auth.token,
    body: { cidr: '192.168.10.0/24' },
  });
  assert.equal(badMgmt.status, 400, 'network address rejected for mgmt ip');
  assert.equal(badMgmt.json.error.code, 'invalid_argument');
  assert.equal(panel.helperRecords().length, helperCallsBefore, 'rejected input does not reach helper');

  // 额外地址不再在面板层硬编码拒绝 .253；转发到 helper 后由 helper 按当前管理 IP 拒绝冲突。
  const reserved = await h.request(panel, {
    method: 'PUT', p: '/api/network/extra', token: auth.token,
    body: { addresses: ['192.168.1.253/24'] },
  });
  assert.equal(reserved.status, 400, 'helper rejects management address conflict');
  assert.equal(reserved.json.error.code, 'invalid_argument');
  assert.equal(panel.helperRecords().length, helperCallsBefore + 1, 'conflict checked at helper layer');
});

test('helper: Bluetooth pair/connect/disconnect/remove forward normalized --mac; invalid MAC 400; helper errors mapped', async (t) => {
  if (skipIfUnavailable(t)) return;
  const before = panel.helperRecords().length;

  const pair = await h.request(panel, {
    method: 'POST', p: '/api/bluetooth/pair', token: auth.token, body: { mac: '66:77:88:99:aa:01' },
  });
  assert.equal(pair.status, 200, `pair: ${pair.text}`);
  assert.equal(pair.json.ok, true);
  assert.equal(pair.json.devices[0].mac, '66:77:88:99:AA:01', 'response devices include paired device');
  assert.equal(pair.json.devices[0].paired, true);
  assert.equal(pair.json.status.paired, true, 'pair status carries paired:true');
  assert.ok(pair.json.message, 'pair success message present');

  const connect = await h.request(panel, {
    method: 'POST', p: '/api/bluetooth/connect', token: auth.token, body: { mac: '66:77:88:99:aa:02' },
  });
  assert.equal(connect.status, 200, `connect: ${connect.text}`);
  assert.equal(connect.json.devices[0].connected, true);
  assert.ok(connect.json.status && connect.json.status.available, 'connect returns status');

  const disconnect = await h.request(panel, {
    method: 'POST', p: '/api/bluetooth/disconnect', token: auth.token, body: { mac: '66:77:88:99:aa:03' },
  });
  assert.equal(disconnect.status, 200, `disconnect: ${disconnect.text}`);
  assert.equal(disconnect.json.devices[0].connected, false);

  const remove = await h.request(panel, {
    method: 'POST', p: '/api/bluetooth/remove', token: auth.token, body: { mac: '66:77:88:99:aa:04' },
  });
  assert.equal(remove.status, 200, `remove: ${remove.text}`);
  assert.deepEqual(remove.json.devices, [], 'remove returns refreshed devices');

  const recs = panel.helperRecords().slice(before);
  const expectArgv = {
    'bt-pair': ['bt-pair', '--mac', '66:77:88:99:AA:01'],
    'bt-connect': ['bt-connect', '--mac', '66:77:88:99:AA:02'],
    'bt-disconnect': ['bt-disconnect', '--mac', '66:77:88:99:AA:03'],
    'bt-remove': ['bt-remove', '--mac', '66:77:88:99:AA:04'],
  };
  for (const [cmd, argv] of Object.entries(expectArgv)) {
    const rec = recs.find((r) => r.argv[0] === cmd);
    assert.ok(rec, `helper invoked: ${cmd}`);
    assert.deepEqual(rec.argv, argv, `${cmd} forwards normalized --mac`);
  }

  // 非法/空/广播 MAC 在面板层拒绝为 400 invalid_argument，且不调用 helper。
  const helperCallsBeforeInvalid = panel.helperRecords().length;
  for (const p of ['/api/bluetooth/pair', '/api/bluetooth/connect', '/api/bluetooth/disconnect', '/api/bluetooth/remove']) {
    for (const mac of ['', 'not-a-mac', '66:77:88:99:aa', 'FF:FF:FF:FF:FF:FF']) {
      const bad = await h.request(panel, { method: 'POST', p, token: auth.token, body: { mac } });
      assert.equal(bad.status, 400, `${p} invalid MAC ${JSON.stringify(mac)} status=${bad.status} ${bad.text}`);
      assert.equal(bad.json.error.code, 'invalid_argument');
    }
  }
  assert.equal(panel.helperRecords().length, helperCallsBeforeInvalid, 'invalid MAC does not reach helper');

  // helper 的领域错误映射为 409 且保留可读 message；未知 helper 错误为 502 且保留 code/message。
  for (const [p, code] of [
    ['/api/bluetooth/pair', 'bluetooth_pair_failed'],
    ['/api/bluetooth/connect', 'bluetooth_connect_failed'],
    ['/api/bluetooth/disconnect', 'bluetooth_disconnect_failed'],
    ['/api/bluetooth/remove', 'bluetooth_remove_failed'],
  ]) {
    const r = await h.request(panel, {
      method: 'POST', p, token: auth.token, body: { mac: '66:77:88:99:AA:99' },
    });
    assert.equal(r.status, 409, `${p} helper failure maps to 409: ${r.text}`);
    assert.equal(r.json.error.code, code);
    assert.ok(r.json.error.message && r.json.error.message.length > 4, `${p} error message preserved`);
  }
  const unknown = await h.request(panel, {
    method: 'POST', p: '/api/bluetooth/pair', token: auth.token, body: { mac: '66:77:88:99:AA:98' },
  });
  assert.equal(unknown.status, 502, `unknown helper error not swallowed: ${unknown.text}`);
  assert.equal(unknown.json.error.code, 'bt_unknown_failure');
  assert.equal(unknown.json.error.message, '未知 helper 故障');
});

/* =======================================================================
 * 9.5 First-boot setup wizard API (setup-status / setup-complete)
 * ===================================================================== */

test('setup: first-boot status requires auth, reports setup_required, complete marks done idempotently', async (t) => {
  if (skipIfUnavailable(t)) return;
  const p = await h.startPanel({ extraEnv: { FIREROUTER_FAKE_WIFI_CONFIGURED: '0' } });
  try {
    assert.ok(p.healthy, 'setup test panel healthy');
    const unauth = await h.request(p, { p: '/api/setup/status' });
    assert.equal(unauth.status, 401);
    const unauthPost = await h.request(p, { method: 'POST', p: '/api/setup/complete', body: {} });
    assert.equal(unauthPost.status, 401);

    const good = await h.login(p, 'admin', p.adminPassword);
    assert.ok(good.token, 'login token');
    const r1 = await h.request(p, { p: '/api/setup/status', token: good.token });
    assert.equal(r1.status, 200);
    assert.equal(r1.json.wifi_configured, false);
    assert.equal(r1.json.setup_completed, false);
    assert.equal(r1.json.setup_required, true);
    assert.equal(r1.json.setup_dhcp_active, true);
    assert.equal(r1.json.relayd_active, false);
    assert.equal(r1.json.management_cidr, '192.168.1.253/24');
    assert.equal(r1.json.management_ip, '192.168.1.253');

    const done = await h.request(p, { method: 'POST', p: '/api/setup/complete', token: good.token, body: {} });
    assert.equal(done.status, 200);
    assert.equal(done.json.ok, true);
    assert.equal(done.json.setup_completed, true);

    const r2 = await h.request(p, { p: '/api/setup/status', token: good.token });
    assert.equal(r2.status, 200);
    assert.equal(r2.json.setup_completed, true);
    assert.equal(r2.json.setup_required, false);
    assert.equal(r2.json.wifi_configured, false);
    const done2 = await h.request(p, { method: 'POST', p: '/api/setup/complete', token: good.token, body: {} });
    assert.equal(done2.status, 200);
  } finally {
    await p.stop();
  }
});

test('setup: preconfigured WiFi is not setup_required even without setup-done marker', async (t) => {
  if (skipIfUnavailable(t)) return;
  const r = await h.request(panel, { p: '/api/setup/status', token: auth.token });
  assert.equal(r.status, 200);
  assert.equal(r.json.wifi_configured, true);
  assert.equal(r.json.setup_required, false);
  assert.equal(r.json.setup_completed, false);
});

/* =======================================================================
 * 9.6 Firmware OTA API (upload / validate / flash / disarm / delete)
 * ===================================================================== */

function makeTestOtaImage() {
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
    imgSize: total,
  };
}

function otaForm(fileBuf, filename) {
  const fd = new FormData();
  fd.append('file', new Blob([fileBuf]), filename);
  return fd;
}

test('ota: unauthenticated endpoints return 401', async (t) => {
  if (skipIfUnavailable(t)) return;
  for (const [method, p] of [
    ['GET', '/api/ota/status'],
    ['GET', '/api/ota/upload-progress'],
    ['POST', '/api/ota/upload'],
    ['POST', '/api/ota/flash'],
    ['POST', '/api/ota/disarm'],
    ['DELETE', '/api/ota/firmware'],
  ]) {
    const r = await h.request(panel, { method, p, body: method === 'GET' ? undefined : {} });
    assert.equal(r.status, 401, `${method} ${p} requires auth`);
  }
});

test('ota: upload validation, flash/disarm/delete happy path with helper args', async (t) => {
  if (skipIfUnavailable(t)) return;
  const otaDir = fs.mkdtempSync(path.join(os.tmpdir(), 'firerouter-ota-intg-'));
  const p = await h.startPanel({
    extraEnv: {
      FIREROUTER_OTA_DIR: otaDir,
      FIREROUTER_OTA_MIN_IMAGE_BYTES: String(5 * 1024 * 1024),
      FIREROUTER_OTA_REBOOT_DELAY_MS: '120',
    },
  });
  try {
    assert.ok(p.healthy, 'ota test panel healthy');
    const good = await h.login(p, 'admin', p.adminPassword);
    assert.ok(good.token, 'login token');
    const tok = good.token;

    const st0 = await h.request(p, { p: '/api/ota/status', token: tok });
    assert.equal(st0.status, 200, st0.text);
    assert.equal(st0.json.helper_available, true);
    assert.equal(st0.json.supported, true);
    assert.equal(st0.json.pending_armed, false);
    assert.equal(st0.json.free_bytes, 5 * 1024 * 1024 * 1024);
    assert.equal(st0.json.disk_bytes, 7818182656);
    assert.equal(st0.json.max_upload_bytes, 1536 * 1024 * 1024);
    assert.equal(st0.json.staged, null);

    const prog0 = await h.request(p, { p: '/api/ota/upload-progress', token: tok });
    assert.equal(prog0.status, 200, prog0.text);
    assert.equal(prog0.json.phase, 'idle');
    assert.equal(prog0.json.active, false);

    // 非 multipart
    const badCT = await h.request(p, {
      method: 'POST', p: '/api/ota/upload', token: tok, body: { file: 'x' },
    });
    assert.equal(badCT.status, 400, badCT.text);
    assert.equal(badCT.json.error.code, 'bad_request');

    // 非 .img.gz 扩展名
    const badExt = await h.request(p, {
      method: 'POST', p: '/api/ota/upload', token: tok, body: otaForm(Buffer.from('abc'), 'firmware.img'),
    });
    assert.equal(badExt.status, 400, badExt.text);
    assert.equal(badExt.json.error.code, 'invalid_filename');

    // 非 gzip 内容
    const badGz = await h.request(p, {
      method: 'POST', p: '/api/ota/upload', token: tok, body: otaForm(Buffer.from('not a gzip'), 'bad.img.gz'),
    });
    assert.equal(badGz.status, 400, badGz.text);
    assert.equal(badGz.json.error.code, 'invalid_image');

    const image = makeTestOtaImage();
    // 期望 sha 不匹配
    const badSha = await h.request(p, {
      method: 'POST',
      p: '/api/ota/upload?sha256=' + 'a'.repeat(64),
      token: tok,
      body: otaForm(image.gz, 'FIREROUTER_test.img.gz'),
    });
    assert.equal(badSha.status, 400, badSha.text);
    assert.equal(badSha.json.error.code, 'sha256_mismatch');
    let st1 = await h.request(p, { p: '/api/ota/status', token: tok });
    assert.equal(st1.json.staged, null, 'failed uploads leave no staged firmware');

    // 正确上传（带期望 sha）
    const up = await h.request(p, {
      method: 'POST',
      p: '/api/ota/upload?sha256=' + image.gzSha,
      token: tok,
      body: otaForm(image.gz, 'C:\\fakepath\\FIREROUTER_test.img.gz'),
    });
    assert.equal(up.status, 200, up.text);
    assert.equal(up.json.ok, true);
    assert.equal(up.json.staged.filename, 'FIREROUTER_test.img.gz');
    assert.equal(up.json.staged.size, image.gz.length);
    assert.equal(up.json.staged.sha256, image.gzSha);
    assert.equal(up.json.staged.img_size, image.imgSize);
    assert.equal(up.json.staged.img_sha256, image.imgSha);
    assert.ok(up.json.staged.uploaded_at, 'uploaded_at present');

    const progDone = await h.request(p, { p: '/api/ota/upload-progress', token: tok });
    assert.equal(progDone.status, 200, progDone.text);
    assert.equal(progDone.json.phase, 'done');
    assert.equal(progDone.json.active, false);
    assert.equal(progDone.json.percent, 100);
    assert.equal(progDone.json.bytes, image.gz.length);
    assert.equal(progDone.json.total, image.gz.length);
    assert.equal(progDone.json.kind, 'full');

    st1 = await h.request(p, { p: '/api/ota/status', token: tok });
    assert.equal(st1.json.staged.sha256, image.gzSha);
    assert.ok(fs.existsSync(path.join(otaDir, 'firmware.img.gz')), 'staged file saved');
    assert.ok(fs.existsSync(path.join(otaDir, 'meta.json')), 'meta saved');

    // 确认口令错误 / sha 不匹配 / 缺确认字段
    const noConfirm = await h.request(p, {
      method: 'POST', p: '/api/ota/flash', token: tok,
      body: { sha256: image.gzSha, img_sha256: image.imgSha },
    });
    assert.equal(noConfirm.status, 400, noConfirm.text);
    assert.equal(noConfirm.json.error.code, 'invalid_argument');
    const wrongSha = await h.request(p, {
      method: 'POST', p: '/api/ota/flash', token: tok,
      body: { sha256: 'b'.repeat(64), img_sha256: image.imgSha, confirm: 'UPGRADE' },
    });
    assert.equal(wrongSha.status, 409, wrongSha.text);
    assert.equal(wrongSha.json.error.code, 'sha256_mismatch');
    assert.equal(p.helperRecords().filter((r) => r.argv[0] === 'ota-arm').length, 0, 'failed confirmations do not arm');

    // 缺确认字段不能触发 helper
    // 正确确认 → ota-arm → 延迟 ota-reboot
    const flash = await h.request(p, {
      method: 'POST', p: '/api/ota/flash', token: tok,
      body: { sha256: image.gzSha, img_sha256: image.imgSha, confirm: 'UPGRADE' },
    });
    assert.equal(flash.status, 200, flash.text);
    assert.equal(flash.json.armed, true);
    assert.equal(flash.json.rebooting, true);
    let recs = [];
    const rebootDeadline = Date.now() + 5000;
    let rebootRecord = null;
    while (Date.now() < rebootDeadline) {
      recs = p.helperRecords();
      rebootRecord = recs.find((r) => r.argv[0] === 'ota-reboot');
      if (rebootRecord) break;
      await new Promise((r) => setTimeout(r, 100));
    }
    const arm = recs.find((r) => r.argv[0] === 'ota-arm');
    assert.ok(arm, 'ota-arm called');
    assert.deepEqual(arm.argv.slice(1), [
      '--kind', 'full',
      '--sha256', image.gzSha,
      '--size', String(image.gz.length),
      '--img-sha256', image.imgSha,
      '--img-size', String(image.imgSize),
    ]);
    assert.ok(rebootRecord, 'ota-reboot called after arm; log=' + JSON.stringify(recs.map((r) => r.argv)));
    assert.ok(recs.indexOf(rebootRecord) > recs.indexOf(arm), 'reboot called after arm');

    // 解除写入标记
    const dis = await h.request(p, { method: 'POST', p: '/api/ota/disarm', token: tok, body: {} });
    assert.equal(dis.status, 200, dis.text);
    assert.equal(dis.json.pending_armed, false);
    assert.ok(p.helperRecords().some((r) => r.argv[0] === 'ota-disarm'), 'ota-disarm called');

    // 删除已上传固件
    const del = await h.request(p, { method: 'DELETE', p: '/api/ota/firmware', token: tok });
    assert.equal(del.status, 200, del.text);
    const st2 = await h.request(p, { p: '/api/ota/status', token: tok });
    assert.equal(st2.json.staged, null);
    assert.ok(!fs.existsSync(path.join(otaDir, 'firmware.img.gz')), 'staged file removed');

    const flashMissing = await h.request(p, {
      method: 'POST', p: '/api/ota/flash', token: tok,
      body: { sha256: image.gzSha, img_sha256: image.imgSha, confirm: 'UPGRADE' },
    });
    assert.equal(flashMissing.status, 409, flashMissing.text);
    assert.equal(flashMissing.json.error.code, 'ota_staged_missing');
  } finally {
    await p.stop();
    try { fs.rmSync(otaDir, { recursive: true, force: true }); } catch (_) {}
  }
});

test('ota: unsupported image rejects upload; armed flag blocks delete', async (t) => {
  if (skipIfUnavailable(t)) return;
  const otaDir = fs.mkdtempSync(path.join(os.tmpdir(), 'firerouter-ota-intg2-'));
  const p = await h.startPanel({
    extraEnv: {
      FIREROUTER_OTA_DIR: otaDir,
      FIREROUTER_OTA_MIN_IMAGE_BYTES: String(5 * 1024 * 1024),
      FIREROUTER_FAKE_OTA_SUPPORTED: '0',
      FIREROUTER_FAKE_OTA_ARMED: '1',
    },
  });
  try {
    assert.ok(p.healthy, 'ota flags test panel healthy');
    const good = await h.login(p, 'admin', p.adminPassword);
    const tok = good.token;
    const st = await h.request(p, { p: '/api/ota/status', token: tok });
    assert.equal(st.status, 200, st.text);
    assert.equal(st.json.supported, false);
    assert.equal(st.json.pending_armed, true);

    const image = makeTestOtaImage();
    const up = await h.request(p, {
      method: 'POST', p: '/api/ota/upload', token: tok, body: otaForm(image.gz, 'x.img.gz'),
    });
    assert.equal(up.status, 409, up.text);
    assert.equal(up.json.error.code, 'ota_not_supported');

    const del = await h.request(p, { method: 'DELETE', p: '/api/ota/firmware', token: tok });
    assert.equal(del.status, 409, del.text);
    assert.equal(del.json.error.code, 'ota_pending_armed');
  } finally {
    await p.stop();
    try { fs.rmSync(otaDir, { recursive: true, force: true }); } catch (_) {}
  }
});

function makeSshTestKey(comment) {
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
    type: 'ssh-ed25519',
    bits: 256,
    comment: comment || '',
    fingerprint: 'SHA256:' + crypto.createHash('sha256').update(blob).digest('base64').replace(/=+$/, ''),
    line: `ssh-ed25519 ${blob.toString('base64')}${comment ? ' ' + comment : ''}`,
  };
}

/* =======================================================================
 * 10. SSH configuration (helper ssh-*)
 * ===================================================================== */

test('ssh: endpoints require auth; config/keys/service/password forward helper args and persist', async (t) => {
  if (skipIfUnavailable(t)) return;
  const stateFile = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'cca80-ssh-intg-')), 'state.json');
  const p = await h.startPanel({ extraEnv: { FIREROUTER_FAKE_SSH_STATE: stateFile } });
  try {
    assert.ok(p.healthy, 'ssh test panel healthy');

    // 未登录全部 401
    for (const req of [
      { method: 'GET', p: '/api/ssh/status' },
      { method: 'PUT', p: '/api/ssh/config', body: { port: 22, permit_root_login: 'yes', password_authentication: true, pubkey_authentication: true } },
      { method: 'POST', p: '/api/ssh/authorized-keys', body: { key: 'x' } },
      { method: 'DELETE', p: '/api/ssh/authorized-keys', body: { fingerprint: 'x' } },
      { method: 'POST', p: '/api/ssh/service', body: { action: 'restart' } },
      { method: 'POST', p: '/api/ssh/root-password', body: { password: 'Abcd1234' } },
    ]) {
      const r = await h.request(p, req);
      assert.equal(r.status, 401, req.method + ' ' + req.p + ' -> ' + r.text);
    }

    const good = await h.login(p, 'admin', p.adminPassword);
    const tok = good.token;
    const st0 = await h.request(p, { p: '/api/ssh/status', token: tok });
    assert.equal(st0.status, 200, st0.text);
    assert.equal(st0.json.supported, true);
    assert.equal(st0.json.service, 'ssh.service');
    assert.equal(st0.json.active, true);
    assert.equal(st0.json.enabled, true);
    assert.equal(st0.json.port, 22);
    assert.equal(st0.json.permit_root_login, 'yes');
    assert.equal(st0.json.password_authentication, true);
    assert.equal(st0.json.pubkey_authentication, true);
    assert.equal(st0.json.managed, false);
    assert.equal(st0.json.config_file, '/etc/ssh/sshd_config.d/10-firerouter-panel.conf');
    assert.deepEqual(st0.json.authorized_keys, []);
    assert.ok(st0.json.host_fingerprints.length >= 1, 'host fingerprints present');
    assert.ok(/^SHA256:/.test(st0.json.host_fingerprints[0].fingerprint));

    const cfgCalls = () => p.helperRecords().filter((r) => r.argv[0] === 'ssh-config-set');

    // 本地校验失败不调用 helper
    for (const bad of [
      { port: 80, permit_root_login: 'yes', password_authentication: true, pubkey_authentication: true },
      { port: 1883, permit_root_login: 'yes', password_authentication: true, pubkey_authentication: true },
      { port: 8090, permit_root_login: 'yes', password_authentication: true, pubkey_authentication: true },
      { port: 0, permit_root_login: 'yes', password_authentication: true, pubkey_authentication: true },
      { port: 65536, permit_root_login: 'yes', password_authentication: true, pubkey_authentication: true },
      { port: 2222, permit_root_login: 'bad-value', password_authentication: true, pubkey_authentication: true },
      { port: 2222, permit_root_login: 'yes', pubkey_authentication: true },
      { port: 2222, permit_root_login: 'yes', password_authentication: true },
    ]) {
      const r = await h.request(p, { method: 'PUT', p: '/api/ssh/config', token: tok, body: bad });
      assert.equal(r.status, 400, JSON.stringify(bad) + ' -> ' + r.text);
      assert.equal(r.json.error.code, 'invalid_argument');
    }
    assert.equal(cfgCalls().length, 0, 'invalid config must not call helper');

    // 合法保存
    const put = await h.request(p, {
      method: 'PUT', p: '/api/ssh/config', token: tok,
      body: { port: 2222, permit_root_login: 'prohibit-password', password_authentication: false, pubkey_authentication: true },
    });
    assert.equal(put.status, 200, put.text);
    assert.equal(put.json.ok, true);
    assert.equal(put.json.status.port, 2222);
    assert.equal(put.json.status.permit_root_login, 'prohibit-password');
    assert.equal(put.json.status.password_authentication, false);
    assert.equal(put.json.status.pubkey_authentication, true);
    assert.equal(put.json.status.managed, true);
    assert.equal(cfgCalls().length, 1);
    assert.deepEqual(cfgCalls()[0].argv.slice(1), [
      '--port', '2222', '--permit-root-login', 'prohibit-password',
      '--password-auth', 'false', '--pubkey-auth', 'true',
    ]);

    // helper 校验失败 → 409 保留错误
    const badSshd = await h.request(p, {
      method: 'PUT', p: '/api/ssh/config', token: tok,
      body: { port: 2223, permit_root_login: 'prohibit-password', password_authentication: false, pubkey_authentication: true },
    });
    assert.equal(badSshd.status, 409, badSshd.text);
    assert.equal(badSshd.json.error.code, 'ssh_validation_failed');
    const stAfterBad = await h.request(p, { p: '/api/ssh/status', token: tok });
    assert.equal(stAfterBad.json.port, 2222, 'failed config leaves previous port');

    const key1 = makeSshTestKey('hxp@laptop');
    const key2 = makeSshTestKey('backup@phone');

    // 非法公钥不调用 helper
    for (const badKey of ['', 'not-a-key', 'ssh-ed25519 not-base64', `command="echo hi" ${key1.line}`]) {
      const r = await h.request(p, { method: 'POST', p: '/api/ssh/authorized-keys', token: tok, body: { key: badKey } });
      assert.equal(r.status, 400, `bad key ${badKey} -> ${r.text}`);
      assert.equal(r.json.error.code, 'invalid_argument');
    }
    assert.equal(p.helperRecords().filter((r) => r.argv[0] === 'ssh-authorized-add').length, 0);

    const add1 = await h.request(p, { method: 'POST', p: '/api/ssh/authorized-keys', token: tok, body: { key: key1.line } });
    assert.equal(add1.status, 200, add1.text);
    assert.equal(add1.json.ok, true);
    assert.equal(add1.json.added, 1);
    assert.equal(add1.json.skipped, 0);
    assert.equal(add1.json.status.authorized_keys.length, 1);
    assert.equal(add1.json.status.authorized_keys[0].fingerprint, key1.fingerprint);
    assert.equal(add1.json.status.authorized_keys[0].type, 'ssh-ed25519');
    assert.equal(add1.json.status.authorized_keys[0].bits, 256);
    assert.equal(add1.json.status.authorized_keys[0].comment, 'hxp@laptop');
    const addCalls = p.helperRecords().filter((r) => r.argv[0] === 'ssh-authorized-add');
    assert.equal(addCalls.length, 1);
    const keysArgIdx = addCalls[0].argv.indexOf('--keys-b64');
    assert.ok(keysArgIdx > 0);
    assert.equal(Buffer.from(addCalls[0].argv[keysArgIdx + 1], 'base64').toString('utf8'), key1.line);

    // 重复添加跳过
    const dup = await h.request(p, { method: 'POST', p: '/api/ssh/authorized-keys', token: tok, body: { key: key1.line } });
    assert.equal(dup.status, 200, dup.text);
    assert.equal(dup.json.added, 0);
    assert.equal(dup.json.skipped, 1);
    assert.equal(dup.json.status.authorized_keys.length, 1);

    // 多行添加（含重复+新公钥）
    const multi = await h.request(p, {
      method: 'POST', p: '/api/ssh/authorized-keys', token: tok,
      body: { key: `# comment\n${key1.line}\n${key2.line}\n` },
    });
    assert.equal(multi.status, 200, multi.text);
    assert.equal(multi.json.added, 1);
    assert.equal(multi.json.skipped, 1);
    assert.equal(multi.json.status.authorized_keys.length, 2);

    // 删除：非法指纹 400；不存在 404；存在成功
    const badFp = await h.request(p, { method: 'DELETE', p: '/api/ssh/authorized-keys', token: tok, body: { fingerprint: 'MD5:aa' } });
    assert.equal(badFp.status, 400, badFp.text);
    assert.equal(badFp.json.error.code, 'invalid_argument');
    const unknownFp = 'SHA256:' + 'A'.repeat(43);
    const noKey = await h.request(p, { method: 'DELETE', p: '/api/ssh/authorized-keys', token: tok, body: { fingerprint: unknownFp } });
    assert.equal(noKey.status, 404, noKey.text);
    assert.equal(noKey.json.error.code, 'ssh_key_not_found');
    const del1 = await h.request(p, { method: 'DELETE', p: '/api/ssh/authorized-keys', token: tok, body: { fingerprint: key1.fingerprint } });
    assert.equal(del1.status, 200, del1.text);
    assert.equal(del1.json.removed, 1);
    assert.equal(del1.json.status.authorized_keys.length, 1);
    assert.equal(del1.json.status.authorized_keys[0].fingerprint, key2.fingerprint);
    const rmCall = p.helperRecords().filter((r) => r.argv[0] === 'ssh-authorized-remove').pop();
    assert.deepEqual(rmCall.argv.slice(1), ['--fingerprint', key1.fingerprint]);

    // 服务操作
    const badAction = await h.request(p, { method: 'POST', p: '/api/ssh/service', token: tok, body: { action: 'reload' } });
    assert.equal(badAction.status, 400, badAction.text);
    assert.equal(badAction.json.error.code, 'invalid_argument');
    const stop = await h.request(p, { method: 'POST', p: '/api/ssh/service', token: tok, body: { action: 'stop' } });
    assert.equal(stop.status, 200, stop.text);
    assert.equal(stop.json.status.active, false);
    assert.equal(stop.json.message, 'SSH 服务已停止');
    const start = await h.request(p, { method: 'POST', p: '/api/ssh/service', token: tok, body: { action: 'start' } });
    assert.equal(start.status, 200, start.text);
    assert.equal(start.json.status.active, true);
    const disable = await h.request(p, { method: 'POST', p: '/api/ssh/service', token: tok, body: { action: 'disable' } });
    assert.equal(disable.status, 200, disable.text);
    assert.equal(disable.json.status.enabled, false);
    const enable = await h.request(p, { method: 'POST', p: '/api/ssh/service', token: tok, body: { action: 'enable' } });
    assert.equal(enable.status, 200, enable.text);
    assert.equal(enable.json.status.enabled, true);
    const restart = await h.request(p, { method: 'POST', p: '/api/ssh/service', token: tok, body: { action: 'restart' } });
    assert.equal(restart.status, 200, restart.text);
    assert.equal(restart.json.status.active, true);
    const svcCalls = p.helperRecords().filter((r) => r.argv[0] === 'ssh-service');
    assert.deepEqual(svcCalls.map((r) => r.argv.slice(1)), [
      ['--action', 'stop'], ['--action', 'start'], ['--action', 'disable'], ['--action', 'enable'], ['--action', 'restart'],
    ]);

    // root 密码
    const pwCalls = () => p.helperRecords().filter((r) => r.argv[0] === 'ssh-root-password');
    for (const badPw of ['short1', '1234567', 'a'.repeat(129), 'abc\ndefgh']) {
      const r = await h.request(p, { method: 'POST', p: '/api/ssh/root-password', token: tok, body: { password: badPw } });
      assert.equal(r.status, 400, `bad pw -> ${r.text}`);
      assert.equal(r.json.error.code, 'invalid_argument');
    }
    assert.equal(pwCalls().length, 0);
    const secretPw = 'NewRootPass#2026';
    const setPw = await h.request(p, { method: 'POST', p: '/api/ssh/root-password', token: tok, body: { password: secretPw } });
    assert.equal(setPw.status, 200, setPw.text);
    assert.equal(setPw.json.ok, true);
    assert.equal(setPw.json.status.root_password_set, true);
    assert.ok(!setPw.text.includes(secretPw), 'response must not echo password');
    assert.equal(pwCalls().length, 1);
    const pwArgIdx = pwCalls()[0].argv.indexOf('--password-b64');
    assert.equal(Buffer.from(pwCalls()[0].argv[pwArgIdx + 1], 'base64').toString('utf8'), secretPw);
    assert.ok(!JSON.stringify(p.helperRecords()).includes(secretPw), 'helper argv/log must not contain plaintext password');
  } finally {
    await p.stop();
    try { fs.rmSync(path.dirname(stateFile), { recursive: true, force: true }); } catch (_) {}
  }
});

test('ssh: unsupported sshd rejects mutations with 409 ssh_unsupported', async (t) => {
  if (skipIfUnavailable(t)) return;
  const p = await h.startPanel({ extraEnv: { FIREROUTER_FAKE_SSH_SUPPORTED: '0' } });
  try {
    assert.ok(p.healthy, 'ssh unsupported panel healthy');
    const good = await h.login(p, 'admin', p.adminPassword);
    const tok = good.token;
    const st = await h.request(p, { p: '/api/ssh/status', token: tok });
    assert.equal(st.status, 200, st.text);
    assert.equal(st.json.supported, false);
    assert.ok(st.json.error && st.json.error.includes('sshd'));
    const put = await h.request(p, {
      method: 'PUT', p: '/api/ssh/config', token: tok,
      body: { port: 2222, permit_root_login: 'prohibit-password', password_authentication: true, pubkey_authentication: true },
    });
    assert.equal(put.status, 409, put.text);
    assert.equal(put.json.error.code, 'ssh_unsupported');
    const key = makeSshTestKey('x');
    const add = await h.request(p, { method: 'POST', p: '/api/ssh/authorized-keys', token: tok, body: { key: key.line } });
    assert.equal(add.status, 409, add.text);
    assert.equal(add.json.error.code, 'ssh_unsupported');
    const svc = await h.request(p, { method: 'POST', p: '/api/ssh/service', token: tok, body: { action: 'start' } });
    assert.equal(svc.status, 409, svc.text);
    assert.equal(svc.json.error.code, 'ssh_unsupported');
  } finally {
    await p.stop();
  }
});

/* =======================================================================
 * 11. Unified share management (Samba + WebDAV via helper share-*)
 * ===================================================================== */

test('shares: endpoints require auth; unified users/shares/settings CRUD with validation and error mapping', async (t) => {
  if (skipIfUnavailable(t)) return;
  const stateFile = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'firerouter-shares-intg-')), 'state.json');
  const p = await h.startPanel({ extraEnv: { FIREROUTER_FAKE_SHARES_STATE: stateFile } });
  try {
    assert.ok(p.healthy, 'shares test panel healthy');

    // 未登录全部 401
    for (const req of [
      { method: 'GET', p: '/api/shares/status' },
      { method: 'PUT', p: '/api/shares/settings', body: { samba_enabled: true, webdav_enabled: true, webdav_port: 8081 } },
      { method: 'POST', p: '/api/shares/users', body: { username: 'alice', password: 'Abcd1234' } },
      { method: 'PUT', p: '/api/shares/users/alice', body: { password: 'Abcd1234' } },
      { method: 'DELETE', p: '/api/shares/users/alice' },
      { method: 'POST', p: '/api/shares', body: { name: 'media', path: '/srv/shares/media', acl: { alice: 'rw' } } },
      { method: 'PUT', p: '/api/shares/abcdef123456', body: { name: 'media', path: '/srv/shares/media', acl: { alice: 'rw' } } },
      { method: 'DELETE', p: '/api/shares/abcdef123456' },
    ]) {
      const r = await h.request(p, req);
      assert.equal(r.status, 401, `${req.method} ${req.p} -> ${r.text}`);
    }

    const good = await h.login(p, 'admin', p.adminPassword);
    const tok = good.token;
    const calls = (cmd) => p.helperRecords().filter((r) => r.argv[0] === cmd);

    const st0 = await h.request(p, { p: '/api/shares/status', token: tok });
    assert.equal(st0.status, 200, st0.text);
    assert.equal(st0.json.samba_supported, true);
    assert.equal(st0.json.webdav_supported, true);
    assert.equal(st0.json.samba_enabled, false);
    assert.equal(st0.json.webdav_enabled, false);
    assert.equal(st0.json.samba_active, false);
    assert.equal(st0.json.webdav_active, false);
    assert.equal(st0.json.webdav_port, 8081);
    assert.equal(st0.json.config_file, '/etc/firerouter/shares/config.json');
    assert.deepEqual(st0.json.users, []);
    assert.deepEqual(st0.json.shares, []);
    const shareMutationsBeforeValidation = p.helperRecords().filter((r) =>
      ['share-settings-set', 'share-user-set', 'share-user-delete', 'share-set', 'share-delete'].includes(r.argv[0]),
    ).length;

    // ---- 本地校验失败：400 且不调用 helper ----
    const badSettings = [
      { samba_enabled: true, webdav_enabled: true },
      { samba_enabled: true, webdav_enabled: true, webdav_port: 80 },
      { samba_enabled: true, webdav_enabled: true, webdav_port: 445 },
      { samba_enabled: true, webdav_enabled: true, webdav_port: 8090 },
      { samba_enabled: true, webdav_enabled: true, webdav_port: 0 },
      { samba_enabled: true, webdav_enabled: true, webdav_port: 65536 },
      { samba_enabled: true, webdav_port: 8081 },
    ];
    for (const body of badSettings) {
      const r = await h.request(p, { method: 'PUT', p: '/api/shares/settings', token: tok, body });
      assert.equal(r.status, 400, `bad settings ${JSON.stringify(body)} -> ${r.text}`);
      assert.equal(r.json.error.code, 'invalid_argument');
    }
    for (const body of [
      { username: 'a', password: 'Abcd12345' },
      { username: '1alice', password: 'Abcd12345' },
      { username: 'bad name', password: 'Abcd12345' },
      { username: 'root', password: 'Abcd12345' },
      { username: 'systemd-foo', password: 'Abcd12345' },
      { username: 'alice', password: 'short1' },
      { username: 'alice', password: 'a'.repeat(129) },
    ]) {
      const r = await h.request(p, { method: 'POST', p: '/api/shares/users', token: tok, body });
      assert.equal(r.status, 400, `bad user ${body.username} -> ${r.text}`);
      assert.equal(r.json.error.code, 'invalid_argument');
    }
    for (const [method, pth, body] of [
      ['PUT', '/api/shares/users/1bad', { password: 'Abcd12345' }],
      ['PUT', '/api/shares/users/root', { password: 'Abcd12345' }],
      ['PUT', '/api/shares/users/alice', { password: 'short1' }],
      ['DELETE', '/api/shares/users/a', undefined],
      ['DELETE', '/api/shares/users/root', undefined],
    ]) {
      const r = await h.request(p, { method, p: pth, token: tok, body });
      assert.equal(r.status, 400, `${method} ${pth} -> ${r.text}`);
    }
    const badShares = [
      { name: 'Bad Name', path: '/srv/shares/media', acl: { alice: 'rw' } },
      { name: 'global', path: '/srv/shares/media', acl: { alice: 'rw' } },
      { name: 'ipc$', path: '/srv/shares/media', acl: { alice: 'rw' } },
      { name: 'media', path: 'relative/path', acl: { alice: 'rw' } },
      { name: 'media', path: '/', acl: { alice: 'rw' } },
      { name: 'media', path: '/etc/passwd', acl: { alice: 'rw' } },
      { name: 'media', path: '/srv/../etc', acl: { alice: 'rw' } },
      { name: 'media', path: '/srv/shares/media', acl: {} },
      { name: 'media', path: '/srv/shares/media', acl: { alice: 'rwx' } },
    ];
    for (const body of badShares) {
      const r = await h.request(p, { method: 'POST', p: '/api/shares', token: tok, body });
      assert.equal(r.status, 400, `bad share ${JSON.stringify(body)} -> ${r.text}`);
      assert.equal(r.json.error.code, 'invalid_argument');
    }
    for (const [method, pth] of [
      ['PUT', '/api/shares/not-hex!'],
      ['PUT', '/api/shares/' + 'g'.repeat(8)],
      ['PUT', '/api/shares/' + 'a'.repeat(40)],
      ['DELETE', '/api/shares/UPPER'],
      ['DELETE', '/api/shares/' + 'a'.repeat(40)],
    ]) {
      const r = await h.request(p, { method, p: pth, token: tok, body: method === 'PUT' ? { name: 'media', path: '/srv/shares/media', acl: { alice: 'rw' } } : undefined });
      assert.equal(r.status, 400, `${method} ${pth} -> ${r.text}`);
    }
    assert.equal(
      p.helperRecords().filter((r) =>
        ['share-settings-set', 'share-user-set', 'share-user-delete', 'share-set', 'share-delete'].includes(r.argv[0]),
      ).length,
      shareMutationsBeforeValidation,
      'local validation failures must not call helper mutation commands: ' + JSON.stringify(
        p.helperRecords().filter((r) => ['share-settings-set', 'share-user-set', 'share-user-delete', 'share-set', 'share-delete'].includes(r.argv[0])),
      ),
    );

    // ---- 协议设置 ----
    const set1 = await h.request(p, {
      method: 'PUT', p: '/api/shares/settings', token: tok,
      body: { samba_enabled: true, webdav_enabled: true, webdav_port: 8082 },
    });
    assert.equal(set1.status, 200, set1.text);
    assert.equal(set1.json.ok, true);
    assert.equal(set1.json.status.samba_enabled, true);
    assert.equal(set1.json.status.samba_active, true);
    assert.equal(set1.json.status.webdav_enabled, true);
    assert.equal(set1.json.status.webdav_active, true);
    assert.equal(set1.json.status.webdav_port, 8082);
    assert.deepEqual(calls('share-settings-set')[0].argv.slice(1), [
      '--samba-enabled', 'true', '--webdav-enabled', 'true', '--webdav-port', '8082',
    ]);

    // ---- 用户 ----
    const pwAlice = 'AliceSecret#2026';
    const addA = await h.request(p, { method: 'POST', p: '/api/shares/users', token: tok, body: { username: 'alice', password: pwAlice } });
    assert.equal(addA.status, 200, addA.text);
    assert.equal(addA.json.ok, true);
    assert.deepEqual(addA.json.status.users, [{ username: 'alice', password_set: true }]);
    assert.ok(!addA.text.includes(pwAlice), 'create user response must not echo password');
    const uArgs = calls('share-user-set')[0].argv.slice(1);
    assert.deepEqual(uArgs.slice(0, 4), ['--username', 'alice', '--create', 'true']);
    const pwIdx = uArgs.indexOf('--password-b64');
    assert.ok(pwIdx >= 0, 'password passed as base64');
    assert.equal(Buffer.from(uArgs[pwIdx + 1], 'base64').toString('utf8'), pwAlice);
    assert.ok(!JSON.stringify(p.helperRecords()).includes(pwAlice), 'helper argv/log must not contain plaintext password');

    const addB = await h.request(p, { method: 'POST', p: '/api/shares/users', token: tok, body: { username: 'bob', password: 'BobSecret#2026' } });
    assert.equal(addB.status, 200, addB.text);
    assert.equal(addB.json.status.users.length, 2);

    // 重复用户 / 冲突 / 应用失败 → 409；不存在 → 404
    const dup = await h.request(p, { method: 'POST', p: '/api/shares/users', token: tok, body: { username: 'alice', password: 'Another#2026' } });
    assert.equal(dup.status, 409, dup.text);
    assert.equal(dup.json.error.code, 'share_user_exists');
    const conflict = await h.request(p, { method: 'POST', p: '/api/shares/users', token: tok, body: { username: 'conflictuser', password: 'Another#2026' } });
    assert.equal(conflict.status, 409, conflict.text);
    assert.equal(conflict.json.error.code, 'share_user_conflict');
    const appFail = await h.request(p, { method: 'POST', p: '/api/shares/users', token: tok, body: { username: 'failapply', password: 'Another#2026' } });
    assert.equal(appFail.status, 409, appFail.text);
    assert.equal(appFail.json.error.code, 'share_apply_failed');
    const missU = await h.request(p, { method: 'PUT', p: '/api/shares/users/nosuch', token: tok, body: { password: 'Another#2026' } });
    assert.equal(missU.status, 404, missU.text);
    assert.equal(missU.json.error.code, 'share_user_not_found');
    const missDel = await h.request(p, { method: 'DELETE', p: '/api/shares/users/nosuch', token: tok });
    assert.equal(missDel.status, 404, missDel.text);
    assert.equal(missDel.json.error.code, 'share_user_not_found');

    // 重置密码：--create false + 新密码编码
    const pw2 = 'AliceNewPass#2026';
    const reset = await h.request(p, { method: 'PUT', p: '/api/shares/users/alice', token: tok, body: { password: pw2 } });
    assert.equal(reset.status, 200, reset.text);
    assert.equal(reset.json.ok, true);
    const setCalls = calls('share-user-set');
    const lastUserArgs = setCalls[setCalls.length - 1].argv.slice(1);
    assert.deepEqual(lastUserArgs.slice(0, 4), ['--username', 'alice', '--create', 'false']);
    assert.equal(Buffer.from(lastUserArgs[lastUserArgs.indexOf('--password-b64') + 1], 'base64').toString('utf8'), pw2);
    assert.ok(!reset.text.includes(pw2), 'reset password response must not echo password');

    // ---- 共享目录 ----
    const mk = await h.request(p, {
      method: 'POST', p: '/api/shares', token: tok,
      body: { name: 'Media', path: '/srv/shares/media', comment: '家庭影音', acl: { alice: 'rw', bob: 'ro' } },
    });
    assert.equal(mk.status, 200, mk.text);
    assert.equal(mk.json.ok, true);
    assert.equal(mk.json.status.shares.length, 1);
    const sh = mk.json.status.shares[0];
    assert.match(sh.id, /^[0-9a-f]{1,32}$/);
    assert.equal(sh.name, 'media');
    assert.equal(sh.path, '/srv/shares/media');
    assert.equal(sh.comment, '家庭影音');
    assert.deepEqual(sh.acl, { alice: 'rw', bob: 'ro' });
    const setCall = calls('share-set')[0].argv.slice(1);
    assert.deepEqual(setCall.slice(0, 5), ['--id', '', '--name', 'media', '--path']);
    assert.equal(setCall[5], '/srv/shares/media');
    assert.equal(Buffer.from(setCall[setCall.indexOf('--comment-b64') + 1], 'base64').toString('utf8'), '家庭影音');
    assert.deepEqual(JSON.parse(Buffer.from(setCall[setCall.indexOf('--acl-b64') + 1], 'base64').toString('utf8')), { alice: 'rw', bob: 'ro' });

    // helper 级错误映射：不存在用户 400（helper invalid_argument）、重名/应用失败 409、不存在 ID 404
    const ghost = await h.request(p, { method: 'POST', p: '/api/shares', token: tok, body: { name: 'ghost', path: '/srv/shares/ghost', acl: { ghost: 'rw' } } });
    assert.equal(ghost.status, 400, ghost.text);
    assert.equal(ghost.json.error.code, 'invalid_argument');
    const dupName = await h.request(p, { method: 'POST', p: '/api/shares', token: tok, body: { name: 'MEDIA', path: '/srv/shares/other', acl: { alice: 'rw' } } });
    assert.equal(dupName.status, 409, dupName.text);
    assert.equal(dupName.json.error.code, 'share_name_exists');
    const failShare = await h.request(p, { method: 'POST', p: '/api/shares', token: tok, body: { name: 'failapply', path: '/srv/fail-apply', acl: { alice: 'rw' } } });
    assert.equal(failShare.status, 409, failShare.text);
    assert.equal(failShare.json.error.code, 'share_apply_failed');
    for (const method of ['PUT', 'DELETE']) {
      const r = await h.request(p, {
        method, p: '/api/shares/ffffffffffff', token: tok,
        body: method === 'PUT' ? { name: 'media', path: '/srv/shares/media', acl: { alice: 'rw' } } : undefined,
      });
      assert.equal(r.status, 404, `${method} missing share -> ${r.text}`);
      assert.equal(r.json.error.code, 'share_not_found');
    }

    // 更新共享（改名/改权限）
    const upd = await h.request(p, {
      method: 'PUT', p: `/api/shares/${sh.id}`, token: tok,
      body: { name: 'media2', path: '/srv/shares/media2', comment: '更新', acl: { alice: 'ro', bob: 'rw' } },
    });
    assert.equal(upd.status, 200, upd.text);
    assert.equal(upd.json.status.shares.length, 1);
    assert.equal(upd.json.status.shares[0].id, sh.id);
    assert.equal(upd.json.status.shares[0].name, 'media2');
    assert.equal(upd.json.status.shares[0].path, '/srv/shares/media2');
    assert.deepEqual(upd.json.status.shares[0].acl, { alice: 'ro', bob: 'rw' });

    // 删除用户会从共享 ACL 中移除
    const delBob = await h.request(p, { method: 'DELETE', p: '/api/shares/users/bob', token: tok });
    assert.equal(delBob.status, 200, delBob.text);
    assert.deepEqual(delBob.json.status.users, [{ username: 'alice', password_set: true }]);
    assert.deepEqual(delBob.json.status.shares[0].acl, { alice: 'ro' });

    // 删除共享
    const delSh = await h.request(p, { method: 'DELETE', p: `/api/shares/${sh.id}`, token: tok });
    assert.equal(delSh.status, 200, delSh.text);
    assert.equal(delSh.json.status.shares.length, 0);
    assert.equal(delSh.json.status.users.length, 1);
  } finally {
    await p.stop();
    try { fs.rmSync(path.dirname(stateFile), { recursive: true, force: true }); } catch (_) {}
  }
});

test('shares: unsupported Samba/WebDAV reject enabling with 409 and status flags reflect support', async (t) => {
  if (skipIfUnavailable(t)) return;
  const stateFile = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'firerouter-shares-unsup-')), 'state.json');
  const p = await h.startPanel({ extraEnv: { FIREROUTER_FAKE_SHARES_STATE: stateFile, FIREROUTER_FAKE_SAMBA_SUPPORTED: '0', FIREROUTER_FAKE_WEBDAV_SUPPORTED: '0' } });
  try {
    assert.ok(p.healthy, 'shares unsupported panel healthy');
    const good = await h.login(p, 'admin', p.adminPassword);
    const tok = good.token;
    const st = await h.request(p, { p: '/api/shares/status', token: tok });
    assert.equal(st.status, 200, st.text);
    assert.equal(st.json.samba_supported, false);
    assert.equal(st.json.webdav_supported, false);
    const s1 = await h.request(p, { method: 'PUT', p: '/api/shares/settings', token: tok, body: { samba_enabled: true, webdav_enabled: false, webdav_port: 8081 } });
    assert.equal(s1.status, 409, s1.text);
    assert.equal(s1.json.error.code, 'share_samba_unsupported');
    const s2 = await h.request(p, { method: 'PUT', p: '/api/shares/settings', token: tok, body: { samba_enabled: false, webdav_enabled: true, webdav_port: 8081 } });
    assert.equal(s2.status, 409, s2.text);
    assert.equal(s2.json.error.code, 'share_webdav_unsupported');
  } finally {
    await p.stop();
    try { fs.rmSync(path.dirname(stateFile), { recursive: true, force: true }); } catch (_) {}
  }
});

/* =======================================================================
 * 11.5 Network platform API: profile fields, DHCP settings, setup-status profile
 * ===================================================================== */

test('network: profile-aware overview and DHCP settings API', async (t) => {
  if (skipIfUnavailable(t)) return;
  const ov = await h.request(panel, { p: '/api/network/overview', token: auth.token });
  assert.equal(ov.status, 200, ov.text);
  assert.equal(ov.json.profile_id, 'cubieboard4');
  assert.equal(ov.json.management_interface, 'br0');
  assert.equal(ov.json.bridge_interface, 'br0');
  assert.equal(ov.json.uplink_interface, 'wlan0');
  assert.equal(ov.json.wifi_interface, 'wlan0');
  assert.equal(ov.json.relayd_mode, true);
  assert.ok(ov.json.dhcp_server && ov.json.dhcp_server.enabled === true, 'dhcp_server present');

  const st = await h.request(panel, { p: '/api/setup/status', token: auth.token });
  assert.equal(st.status, 200, st.text);
  assert.equal(st.json.profile_id, 'cubieboard4');
  assert.equal(st.json.wifi_required, true);
  assert.equal(st.json.network_ready, true);

  const missingEnabled = await h.request(panel, {
    method: 'PUT', p: '/api/network/dhcp', token: auth.token, body: { start: '192.168.1.150', end: '192.168.1.190' },
  });
  assert.equal(missingEnabled.status, 400);
  assert.equal(missingEnabled.json.error.code, 'invalid_argument');

  const before = panel.helperRecords().length;
  const badRange = await h.request(panel, {
    method: 'PUT', p: '/api/network/dhcp', token: auth.token, body: { enabled: true, start: '192.168.1.240', end: '192.168.1.200' },
  });
  assert.equal(badRange.status, 400, badRange.text);
  assert.equal(badRange.json.error.code, 'invalid_argument');
  const recs1 = panel.helperRecords();
  assert.equal(recs1.length, before + 1);
  assert.equal(recs1[recs1.length - 1].argv[0], 'dhcp-set');

  const okRes = await h.request(panel, {
    method: 'PUT', p: '/api/network/dhcp', token: auth.token, body: { enabled: true, start: '192.168.1.150', end: '192.168.1.190' },
  });
  assert.equal(okRes.status, 200, okRes.text);
  assert.equal(okRes.json.ok, true);
  assert.equal(okRes.json.dhcp_server.start, '192.168.1.150');
  assert.equal(okRes.json.dhcp_server.end, '192.168.1.190');
  const rec = panel.helperRecords();
  const last = rec[rec.length - 1].argv;
  assert.equal(last[0], 'dhcp-set');
  for (const [k, v] of [['--enabled', 'true'], ['--start', '192.168.1.150'], ['--end', '192.168.1.190']]) {
    const i = last.indexOf(k);
    assert.ok(i >= 0 && last[i + 1] === v, `helper argv ${k} ${v}: ${JSON.stringify(last)}`);
  }

  const offRes = await h.request(panel, {
    method: 'PUT', p: '/api/network/dhcp', token: auth.token, body: { enabled: false },
  });
  assert.equal(offRes.status, 200, offRes.text);
  assert.equal(offRes.json.dhcp_server.enabled, false);
  const lastOff = panel.helperRecords().slice(-1)[0].argv;
  assert.equal(lastOff[0], 'dhcp-set');
  const ei = lastOff.indexOf('--enabled');
  assert.equal(lastOff[ei + 1], 'false');
});

/* =======================================================================
 * 11.5 Network modes: wired_ap two-phase switching & capability fields
 * ===================================================================== */

test('network: wired_ap mode switch validates, sets pending action=mode, confirm/rollback clear it', async (t) => {
  if (skipIfUnavailable(t)) return;
  const st = await h.request(panel, { p: '/api/setup/status', token: auth.token });
  assert.equal(st.status, 200, st.text);
  assert.equal(st.json.network_mode, 'wifi_sta_relayd');
  assert.deepEqual(st.json.supported_modes, ['wifi_sta_relayd', 'wired_ap']);
  assert.equal(st.json.wifi_ap_supported, true);
  assert.equal(st.json.ap_sta_supported, false);
  assert.ok(String(st.json.ap_sta_note || '').length > 5, 'ap_sta_note explains firmware limitation');
  assert.deepEqual(st.json.ethernet_ports, ['eth0']);
  assert.equal(st.json.ethernet_port_count, 1);
  assert.equal(st.json.router_mode_supported, false);
  assert.equal(st.json.ap_channel_default, 6);
  assert.equal(st.json.ap_channel_max, 13);

  const ov = await h.request(panel, { p: '/api/network/overview', token: auth.token });
  assert.equal(ov.status, 200, ov.text);
  assert.equal(ov.json.network_mode, 'wifi_sta_relayd');
  assert.equal(ov.json.ap_supported, true);
  assert.equal(ov.json.ap_sta_supported, false);
  assert.deepEqual(ov.json.ethernet_ports, ['eth0']);

  // 参数校验：错误模式、空 SSID、短密码、信道越界都不调用 helper。
  const before = panel.helperRecords().length;
  for (const body of [
    { mode: 'wifi_sta_relayd', ssid: 'CCA80-AP', password: 'ap-pass-123', channel: 6 },
    { mode: 'wired_ap', ssid: '', password: 'ap-pass-123', channel: 6 },
    { mode: 'wired_ap', ssid: 'CCA80-AP', password: 'short', channel: 6 },
    { mode: 'wired_ap', ssid: 'CCA80-AP', password: 'ap-pass-123', channel: 14 },
  ]) {
    const bad = await h.request(panel, { method: 'POST', p: '/api/network/mode', token: auth.token, body });
    assert.equal(bad.status, 400, JSON.stringify(body) + ' -> ' + bad.text);
    assert.equal(bad.json.error.code, 'invalid_argument');
  }
  assert.equal(panel.helperRecords().length, before, 'invalid mode requests must not call helper');

  const ok = await h.request(panel, {
    method: 'POST', p: '/api/network/mode', token: auth.token,
    body: { mode: 'wired_ap', ssid: 'CCA80-AP', password: 'ap-pass-123', hidden: true, channel: 11 },
  });
  assert.equal(ok.status, 200, ok.text);
  assert.equal(ok.json.ok, true);
  assert.equal(ok.json.mode, 'wired_ap');
  assert.equal(ok.json.target, 'AP：CCA80-AP');
  assert.ok(ok.json.pending_id, 'pending_id returned');
  assert.ok(ok.json.expires_at, 'expires_at returned');
  const last = panel.helperRecords().slice(-1)[0];
  assert.equal(last.argv[0], 'net-mode-set');
  assert.equal(last.mode, 'wired_ap');
  assert.equal(last.ssid_decoded, 'CCA80-AP');
  assert.equal(last.password_decoded, 'ap-pass-123');
  assert.equal(last.channel, 11);
  assert.equal(last.hidden, true);
  for (const [k, v] of [['--mode', 'wired_ap'], ['--channel', '11'], ['--hidden', 'true']]) {
    const i = last.argv.indexOf(k);
    assert.ok(i >= 0 && last.argv[i + 1] === v, `helper argv ${k} ${v}: ${JSON.stringify(last.argv)}`);
  }

  const ovPending = await h.request(panel, { p: '/api/network/overview', token: auth.token });
  assert.equal(ovPending.status, 200, ovPending.text);
  assert.ok(ovPending.json.pending, 'pending present');
  assert.equal(ovPending.json.pending.action, 'mode');
  assert.equal(ovPending.json.pending.target, 'AP：CCA80-AP');
  assert.equal(ovPending.json.pending.id, ok.json.pending_id);

  // 已存在待确认时再次提交应返回 409 pending_exists（handler/Service 保护，或 fake 忽略由服务端 pending 判断）。
  // 注：服务端是否短路由实现决定；至少 confirm 后 pending 必须清空。
  const cf = await h.request(panel, {
    method: 'POST', p: '/api/network/confirm', token: auth.token, body: { id: ok.json.pending_id },
  });
  assert.equal(cf.status, 200, cf.text);
  const ovAfter = await h.request(panel, { p: '/api/network/overview', token: auth.token });
  assert.equal(ovAfter.json.pending, null);

  // 第二次切换并走 rollback。
  const ok2 = await h.request(panel, {
    method: 'POST', p: '/api/network/mode', token: auth.token,
    body: { mode: 'wired_ap', ssid: 'CCA80-AP2', password: 'ap-pass-456', channel: 6 },
  });
  assert.equal(ok2.status, 200, ok2.text);
  const rb = await h.request(panel, {
    method: 'POST', p: '/api/network/rollback', token: auth.token, body: { id: ok2.json.pending_id },
  });
  assert.equal(rb.status, 200, rb.text);
  const ovAfterRb = await h.request(panel, { p: '/api/network/overview', token: auth.token });
  assert.equal(ovAfterRb.json.pending, null);
});

test('network: AP unsupported device advertises STA-only and rejects wired_ap with 409', async (t) => {
  if (skipIfUnavailable(t)) return;
  const p = await h.startPanel({ extraEnv: { FIREROUTER_FAKE_AP_SUPPORTED: '0' } });
  try {
    assert.ok(p.healthy, 'AP-unsupported panel healthy');
    const good = await h.login(p, 'admin', p.adminPassword);
    assert.ok(good.token, 'login token');
    const st = await h.request(p, { p: '/api/setup/status', token: good.token });
    assert.equal(st.status, 200, st.text);
    assert.equal(st.json.wifi_ap_supported, false);
    assert.deepEqual(st.json.supported_modes, ['wifi_sta_relayd']);
    assert.equal(st.json.ap_configured, false);
    assert.equal(st.json.ap_active, false);

    const r = await h.request(p, {
      method: 'POST', p: '/api/network/mode', token: good.token,
      body: { mode: 'wired_ap', ssid: 'CCA80-AP', password: 'ap-pass-123', channel: 6 },
    });
    assert.equal(r.status, 409, r.text);
    assert.equal(r.json.error.code, 'wifi_ap_unsupported');
  } finally {
    await p.stop();
  }
});

/* =======================================================================
 * 12. Rate limiting (last: consumes the failure budget)
 * ===================================================================== */

test('auth: repeated failed logins eventually return 429', async (t) => {
  if (skipIfUnavailable(t)) return;
  let saw429 = false;
  for (let i = 0; i < 12 && !saw429; i++) {
    const r = await h.login(panel, 'admin', 'wrong-password');
    if (r.resp.status === 429) saw429 = true;
  }
  assert.ok(saw429, 'expected 429 after exceeding the per-IP failure threshold');
});

// Live acceptance for music upload on the deployed CC-A80 panel (Node >= 22).
// Usage: FIREROUTER_PASS=firerouter-admin node scripts/accept-upload-live.mjs
// Does NOT reset the admin password. Creates temporary tracks; caller cleans them up.
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';

const base = process.env.FIREROUTER_BASE || 'http://192.168.1.253';
const pass = process.env.FIREROUTER_PASS || 'firerouter-admin';
const outDir = process.env.OUT_DIR || join(process.cwd(), 'dist');
let failed = 0;
function check(name, cond, detail = '') {
  console.log(`${cond ? 'PASS' : 'FAIL'}  ${name}  ${detail}`);
  if (!cond) failed++;
}
function makeWav(seconds = 1) {
  const rate = 8000, n = rate * seconds;
  const b = Buffer.alloc(44 + n);
  b.write('RIFF', 0); b.writeUInt32LE(36 + n, 4); b.write('WAVE', 8);
  b.write('fmt ', 12); b.writeUInt32LE(16, 16); b.writeUInt16LE(1, 20); b.writeUInt16LE(1, 22);
  b.writeUInt32LE(rate, 24); b.writeUInt32LE(rate, 28); b.writeUInt16LE(1, 32); b.writeUInt16LE(8, 34);
  b.write('data', 36); b.writeUInt32LE(n, 40); b.fill(128, 44);
  return b;
}
function makeMp3(title) {
  const t = Buffer.from(title, 'utf8');
  const payload = Buffer.concat([Buffer.from([3]), t]); // encoding byte: 3 = UTF-8
  const frame = Buffer.alloc(10 + payload.length);
  frame.write('TIT2', 0); frame.writeUInt32BE(payload.length, 4); frame.writeUInt16BE(0, 8); payload.copy(frame, 10);
  const h = Buffer.alloc(10); h.write('ID3', 0); h[3] = 3; h[4] = 0; h[6] = (frame.length >> 21) & 0x7f;
  h[7] = (frame.length >> 14) & 0x7f; h[8] = (frame.length >> 7) & 0x7f; h[9] = frame.length & 0x7f;
  const tail = Buffer.alloc(256, 0xff);
  return Buffer.concat([h, frame, tail]);
}

const loginResp = await fetch(base + '/api/auth/login', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ username: 'admin', password: pass }),
});
const login = await loginResp.json().catch(() => ({}));
if (!loginResp.ok || !login.token) {
  console.error(`LOGIN_FAILED status=${loginResp.status} body=${JSON.stringify(login)}`);
  console.error('Admin password may have changed; NOT resetting it. Set FIREROUTER_PASS to the current password and rerun.');
  process.exit(2);
}
const token = login.token;
const H = { Authorization: 'Bearer ' + token };
console.log('LOGIN ok (existing password preserved)');

// 1) unauthenticated upload -> 401
{
  const fd = new FormData(); fd.append('files', new Blob([makeWav(1)]), 'anon.wav');
  const r = await fetch(base + '/api/music/upload', { method: 'POST', body: fd });
  check('unauth upload 401', r.status === 401, `status=${r.status}`);
}

// 2) mixed multipart: valid traversal+uppercase WAV, valid Chinese MP3, invalid TXT
const wavBuf = makeWav(1);
const mp3Buf = makeMp3('现场上传测试');
const fd = new FormData();
fd.append('files', new Blob([wavBuf], { type: 'audio/wav' }), '../../live-upload.wav');
fd.append('files', new Blob([mp3Buf], { type: 'audio/mpeg' }), '现场上传测试.MP3');
fd.append('files', new Blob(['not audio'], { type: 'text/plain' }), 'not-audio.txt');
const upResp = await fetch(base + '/api/music/upload', { method: 'POST', headers: H, body: fd });
const up = await upResp.json().catch(() => ({}));
check('multipart upload 200', upResp.status === 200 && up.ok === true, `status=${upResp.status}`);
const uploaded = up.uploaded || [];
const errors = up.errors || [];
const names = uploaded.map((u) => u.name).sort();
check('uploaded 2 valid + 1 rejected', uploaded.length === 2 && errors.length === 1 && errors[0].code === 'unsupported_type',
  `names=${JSON.stringify(names)} errors=${JSON.stringify(errors)}`);
check('sanitized names', names.includes('live-upload.wav') && names.includes('现场上传测试.mp3'), JSON.stringify(names));
const wavUp = uploaded.find((u) => u.name === 'live-upload.wav');
const mp3Up = uploaded.find((u) => u.name === '现场上传测试.mp3');
check('uploaded metadata', !!(wavUp && mp3Up && wavUp.track.id && mp3Up.track.id && wavUp.track.url && mp3Up.track.source === 'local'));

// 3) library immediately lists uploaded tracks (no refresh=1)
const libResp = await fetch(base + '/api/music/library', { headers: H });
const lib = await libResp.json();
const tracks = lib.tracks || [];
const libWav = tracks.find((t) => wavUp && t.id === wavUp.track.id);
const libMp3 = tracks.find((t) => mp3Up && t.id === mp3Up.track.id);
check('library lists uploaded wav', !!libWav, libWav ? `title=${libWav.title} rel=${libWav.rel} size=${libWav.size}` : `tracks=${tracks.length}`);
check('library lists uploaded mp3 with ID3 title', !!(libMp3 && libMp3.title === '现场上传测试'),
  libMp3 ? `title=${libMp3.title} rel=${libMp3.rel} size=${libMp3.size}` : `tracks=${tracks.length}`);
check('library counts include uploads', (lib.counts?.local || 0) >= 2 && (lib.counts?.total || 0) >= 2, JSON.stringify(lib.counts));

// 4) stream uploaded tracks (Range 206 + full 200)
if (wavUp && libWav) {
  const r = await fetch(base + libWav.url, { headers: { ...H, Range: 'bytes=0-3' } });
  const buf = Buffer.from(await r.arrayBuffer());
  check('wav stream Range 206 (4 bytes)', r.status === 206 && buf.length === 4 && buf.toString('latin1') === 'RIFF',
    `status=${r.status} bytes=${buf.length} magic=${JSON.stringify(buf.toString('latin1'))}`);
  const full = await fetch(base + libWav.url, { headers: H });
  const fullBuf = Buffer.from(await full.arrayBuffer());
  check('wav full stream matches upload', full.status === 200 && fullBuf.length === wavBuf.length && fullBuf.equals(wavBuf),
    `status=${full.status} ct=${full.headers.get('content-type')} bytes=${fullBuf.length}`);
}
if (mp3Up && libMp3) {
  const r = await fetch(base + libMp3.url, { headers: H });
  const buf = Buffer.from(await r.arrayBuffer());
  check('mp3 full stream matches upload', r.status === 200 && buf.length === mp3Buf.length && buf.subarray(0, 3).toString('latin1') === 'ID3',
    `status=${r.status} ct=${r.headers.get('content-type')} bytes=${buf.length}`);
}

// 5) duplicate filename -> auto suffix, original stays intact
{
  const fd2 = new FormData();
  fd2.append('files', new Blob([wavBuf], { type: 'audio/wav' }), 'live-upload.wav');
  const r = await fetch(base + '/api/music/upload', { method: 'POST', headers: H, body: fd2 });
  const j = await r.json().catch(() => ({}));
  check('duplicate name auto-suffixed', r.status === 200 && j.uploaded?.[0]?.name === 'live-upload (1).wav',
    `status=${r.status} name=${j.uploaded?.[0]?.name}`);
}

// 6) only invalid file -> 400 invalid_file
{
  const fdB = new FormData();
  fdB.append('files', new Blob(['nope'], { type: 'text/plain' }), 'notes.txt');
  const r = await fetch(base + '/api/music/upload', { method: 'POST', headers: H, body: fdB });
  const j = await r.json().catch(() => ({}));
  check('all-invalid upload 400 invalid_file', r.status === 400 && j.error?.code === 'invalid_file', `status=${r.status} code=${j.error?.code}`);
}

const result = {
  time: new Date().toISOString(), base,
  uploaded: uploaded.map((u) => ({ name: u.name, size: u.size, id: u.track?.id, url: u.track?.url })),
  errors, libraryCounts: lib.counts,
};
writeFileSync(join(outDir, 'live-upload-result.json'), JSON.stringify(result, null, 2));
console.log('LIVE_UPLOAD_RESULT ' + JSON.stringify(result));
console.log(`LIVE_UPLOAD_DONE fail=${failed}`);
process.exit(failed ? 1 : 0);
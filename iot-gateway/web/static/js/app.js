// 应用入口：路由、外壳布局、SSE 实时通道、鉴权守卫。
// 单登录：控制台经面板 80 /iot/ 进入，面板反代注入 SSO 头；页面启动即请求
// /api/auth/me，200 直接进控制台（#/login、空 hash、#/ 自动落 #/devices），
// 不出现 IoT 登录页；仅 401 unauthorized（板端回环 fallback / 旧环境）才回退 IoT 登录。
import { api, getToken, apiUrl, isSsoRedirecting, redirectToPanelLogin } from './api.js';
import { store } from './store.js';
import { el, btn, toast } from './ui.js';
import * as auth from './views/auth.js';
import * as devices from './views/devices.js';
import * as rules from './views/rules.js';
import { view as logsView } from './views/logs.js';
import { view as settingsView } from './views/settings.js';
import { view as systemView } from './views/system.js';

const NAV_ITEMS = [
  ['#/devices', '设备', '📡'],
  ['#/rules', '规则', '🧩'],
  ['#/logs', '日志', '📋'],
  ['#/settings', '设置', '🛠'],
  ['#/system', '系统', '🖥'],
];

let currentView = null;
let shellBuilt = false;
let es = null;
let ssoCheckTimer = null;

// isSSO：当前会话是否由面板代理 SSO 建立（/api/auth/me 返回 sso:true）。
function isSSO() {
  return !!(store.state.me && store.state.me.sso);
}

function parseHash() {
  const h = (location.hash || '#/').replace(/^#/, '');
  const parts = h.split('/').filter(Boolean);
  return { h, parts };
}

function destroyCurrent() {
  if (currentView && typeof currentView.destroy === 'function') currentView.destroy();
  currentView = null;
}

// ---------- 外壳 ----------

function renderShell() {
  if (shellBuilt) return;
  shellBuilt = true;
  const app = document.getElementById('app');
  app.innerHTML = '';

  const shell = el('div', { class: 'app-shell' });

  const sidebar = el('aside', { class: 'sidebar' });
  const brand = el('div', { class: 'sidebar-brand' });
  brand.appendChild(el('img', { src: './favicon.svg', width: 26, height: 26, alt: '' }));
  brand.appendChild(el('span', { text: store.state.settings && store.state.settings.site_name ? store.state.settings.site_name : 'firerouterIoT' }));
  sidebar.appendChild(brand);

  const nav = el('nav', { class: 'nav' });
  for (const [href, label, icon] of NAV_ITEMS) {
    const a = el('a', { href, 'data-route': href });
    a.appendChild(el('span', { class: 'nav-icon', text: icon }));
    a.appendChild(el('span', { text: label }));
    nav.appendChild(a);
  }
  sidebar.appendChild(nav);

  const foot = el('div', { class: 'sidebar-foot' });
  const me = store.state.me;
  foot.appendChild(el('div', { text: '用户：' + (me ? me.username : '—') }));
  const logoutSide = btn('退出登录', { sm: true, onClick: logout });
  foot.appendChild(logoutSide);
  sidebar.appendChild(foot);

  const mainWrap = el('div', { class: 'main-wrap' });
  const topbar = el('header', { class: 'topbar' });
  const menuBtn = btn('☰', { classes: 'menu-btn', onClick: () => document.body.classList.toggle('nav-open') });
  const pageTitle = el('div', { class: 'page-title', id: 'page-title' });
  const right = el('div', { class: 'topbar-right' });
  const conn = el('span', { class: 'conn' });
  const connDot = el('span', { class: 'dot muted', id: 'conn-dot' });
  const connText = el('span', { text: '实时通道' });
  conn.append(connDot, connText);
  const logoutTop = btn('退出', { sm: true, ghost: true, onClick: logout });
  right.append(conn, logoutTop);
  topbar.append(menuBtn, pageTitle, right);

  const view = el('div', { class: 'view', id: 'view' });
  mainWrap.append(topbar, view);
  const backdrop = el('div', { class: 'nav-backdrop', onClick: () => document.body.classList.remove('nav-open') });

  shell.append(sidebar, mainWrap);
  app.append(shell, backdrop);
}

function markActive(route) {
  document.querySelectorAll('.nav a').forEach((a) => {
    const r = a.dataset.route.replace(/^#\//, '');
    a.classList.toggle('active', route === r || (r !== 'devices' && route.startsWith(r)));
  });
  const titles = { devices: '设备', rules: '规则', logs: '日志', settings: '设置', system: '系统', password: '修改密码' };
  const titleEl = document.getElementById('page-title');
  if (titleEl) titleEl.textContent = titles[route] || 'firerouterIoT';
}

// ---------- 路由 ----------

async function route() {
  let { parts } = parseHash();
  const app = document.getElementById('app');
  const authed = !!store.state.token || !!store.state.me;
  const sso = isSSO();

  if (!authed) {
    destroyCurrent();
    shellBuilt = false;
    document.body.classList.remove('nav-open');
    auth.login(app);
    return;
  }

  // 已登录（含 SSO）访问 #/login、空 hash 或 #/ —— 不再显示登录表单，直接落到设备页。
  // SSO 模式下 IoT 自己的改密页（#/password）同样停用，统一回设备页。
  if (!parts[0] || parts[0] === 'login' || (sso && parts[0] === 'password')) {
    if (location.hash !== '#/devices') history.replaceState(null, '', '#/devices');
    parts = ['devices'];
  }

  const mustPw = !sso && store.state.me && store.state.me.must_change_password;
  if (mustPw && parts[0] !== 'password') {
    location.hash = '#/password';
    return;
  }

  if (!es) connectSSE();
  renderShell();
  document.body.classList.remove('nav-open');
  const viewEl = document.getElementById('view');
  destroyCurrent();
  markActive(parts[0] || 'devices');

  if (parts[0] === 'password') { currentView = auth.changePassword(viewEl); return; }
  if (parts[0] === 'devices') {
    if (parts[1]) currentView = devices.detail(viewEl, decodeURIComponent(parts[1]));
    else currentView = devices.list(viewEl);
    return;
  }
  if (parts[0] === 'rules') {
    if (parts[1] === 'new') currentView = rules.editor(viewEl, null);
    else if (parts[1]) currentView = rules.editor(viewEl, decodeURIComponent(parts[1]));
    else currentView = rules.list(viewEl);
    return;
  }
  if (parts[0] === 'logs') { currentView = logsView(viewEl); return; }
  if (parts[0] === 'settings') { currentView = settingsView(viewEl); return; }
  if (parts[0] === 'system') { currentView = systemView(viewEl); return; }
  currentView = devices.list(viewEl);
}

// ---------- SSE ----------

function connectSSE() {
  if (es) { es.close(); es = null; }
  if (isSSO()) {
    // SSO：没有 IoT token。EventSource 走同源 Cookie（面板会话），面板反代在
    // /iot/api/events/stream 上同样注入 X-FireRouter-* 头，IoT 后端按 SSO 放行。
    es = new EventSource(apiUrl('/api/events/stream'));
  } else {
    const token = getToken();
    if (!token) return;
    es = new EventSource(apiUrl('/api/events/stream?token=' + encodeURIComponent(token)));
  }

  es.addEventListener('hello', () => { store.setSseConnected(true); updateConnDot(); });

  const eventNames = [
    'telemetry', 'device_state', 'device_availability', 'device_event',
    'device_changed', 'rule_triggered', 'rule_log', 'mqtt_client', 'ble_status',
  ];
  for (const ev of eventNames) {
    es.addEventListener(ev, (e) => {
      let data = null;
      try { data = JSON.parse(e.data); } catch { data = null; }
      handleEvent(ev, data);
    });
  }
  es.onerror = () => {
    store.setSseConnected(false);
    updateConnDot();
    // SSO 模式下实时通道断开（多半是面板会话过期/面板重启）：探一次 /api/auth/me，
    // 401（sso_required / auth-expired / unauthorized）会触发整页跳面板登录，避免卡死。
    if (isSSO()) verifySSOStillValid();
  };
}

function verifySSOStillValid() {
  if (ssoCheckTimer) return;
  ssoCheckTimer = setTimeout(() => {
    ssoCheckTimer = null;
    api.get('/api/auth/me').then((me) => { if (me) store.setMe(me); }).catch(() => { /* 401 已由 api.js / auth-expired 处理 */ });
  }, 1500);
}

function updateConnDot() {
  const dot = document.getElementById('conn-dot');
  if (!dot) return;
  dot.className = 'dot ' + (store.state.sse.connected ? 'ok' : 'err');
}

function handleEvent(type, data) {
  if (!data) return;
  switch (type) {
    case 'telemetry': {
      const d = store.device(data.device_id);
      if (d) {
        d.state = d.state || {};
        const prev = d.state[data.key] || {};
        d.state[data.key] = { key: data.key, value: data.value, unit: data.unit || prev.unit, ts: data.ts };
        store.upsertDevice(d);
      }
      break;
    }
    case 'device_state': {
      const d = store.device(data.device_id);
      if (d) {
        if (data.state) d.state = data.state;
        if (data.online !== undefined) d.online = data.online;
        if (data.last_seen) d.last_seen = data.last_seen;
        if (data.rssi !== undefined) d.rssi = data.rssi;
        if (data.battery !== undefined) d.battery = data.battery;
        store.upsertDevice(d);
      }
      break;
    }
    case 'device_availability': {
      const d = store.device(data.device_id);
      if (d) {
        d.online = !!data.online;
        d.last_seen = data.ts || d.last_seen;
        store.upsertDevice(d);
      }
      break;
    }
    case 'device_event':
      store.pushDeviceEvent(data);
      break;
    case 'device_changed': {
      if (data.action === 'deleted') store.removeDevice(data.device_id);
      else if (data.device) store.upsertDevice(data.device);
      break;
    }
    case 'rule_triggered':
      if (data.log) store.pushRuleLog(data.log);
      break;
    case 'rule_log':
      store.pushRuleLog(data);
      break;
    case 'mqtt_client':
      // 客户端连接事件：设置页按需刷新状态
      break;
    case 'ble_status':
      store.setBleStatus(data.status || data);
      break;
  }
  if (currentView && typeof currentView.onEvent === 'function') currentView.onEvent(type, data);
}

// ---------- 退出 / 鉴权事件 ----------

async function logout() {
  if (isSSO()) {
    // SSO 模式：IoT 没有本地会话，退出 = 注销面板会话（同源裸 POST /api/auth/logout，
    // 不带 Authorization / X-CSRF；面板侧接受后清面板 Cookie 并 302/204），再整页回 /login。
    try {
      await fetch('/api/auth/logout', { method: 'POST', credentials: 'same-origin' });
    } catch { /* 注销请求失败也回登录页 */ }
    store.setToken('');
    store.setMe(null);
    if (es) { es.close(); es = null; }
    location.assign('/login');
    return;
  }
  try { await api.post('/api/auth/logout', {}); } catch { /* 忽略 */ }
  store.setToken('');
  store.setMe(null);
  if (es) { es.close(); es = null; }
  location.hash = '#/login';
  location.reload();
}

window.addEventListener('auth-expired', (ev) => {
  // 面板代理（SSO）：/iot/ 下任何 401 都不再显示 IoT 登录页。
  // sso_required / auth-expired 已在 api.js 里整页跳转；其余（如面板未注入 SSO 头时
  // IoT 回 401 unauthorized）同样走面板登录页，避免卡在登录表单或循环。
  const code = (ev && ev.detail && ev.detail.code) || '';
  if (isSSO() || code === 'sso_required') {
    redirectToPanelLogin();
    return;
  }
  if (location.hash !== '#/login') location.hash = '#/login';
});

window.addEventListener('must-change-password', () => {
  if (isSSO()) return; // SSO 模式不需要（也不提供）IoT 改密页
  if (store.state.me) store.state.me.must_change_password = true;
  if (location.hash !== '#/password') location.hash = '#/password';
});

// ---------- 启动 ----------

async function bootstrap() {
  // 单登录：即使本地没有 IoT token 也先请求 /api/auth/me（面板代理已注入 SSO 头 → 200）。
  let me = null;
  try {
    me = await api.get('/api/auth/me');
    if (me && me.sso) {
      // SSO 会话不需要（也不该带）IoT 本地 token：清掉可能残留的旧 token
      store.setToken('');
    }
    store.setMe(me);
  } catch (e) {
    // sso_required / auth-expired：api.js 已触发整页跳面板登录 → 立即停止，不渲染 IoT 登录页
    if (isSsoRedirecting()) return;
    if (e && e.status === 401) { store.setToken(''); store.setMe(null); }
  }
  if (store.state.token || store.state.me) connectSSE();
  window.addEventListener('hashchange', route);
  await route();
}

bootstrap();

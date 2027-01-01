// API 封装：鉴权头、错误解析。路径与字段严格对齐 docs/CONTRACT.md。
//
// 子路径挂载：控制台唯一入口是管理面板 80 端口反代的 http://<board>/iot/#/login
// （/iot/ 前缀挂载，见 docs/CONTRACT.md §1）。服务端已移除 8090 根路径独立控制台：
// 只有 /iot/ 下才提供控制台与 /iot/api/**，根路径 / 与根级 /api/** 一律 404。
// 所有 API 调用都经本模块发出，这里按 location.pathname 判断当前是否位于 /iot/ 下：
// 是则给 /api/... 加 /iot 前缀；非 /iot/ 的分支只在离线单测/本地静态托管时才会走到。
//
// 单登录（面板代理 SSO，见 docs/CONTRACT.md "SSO 单登录契约"）：
//  - 面板 80 反代在同源请求上注入 X-FireRouter-User / X-FireRouter-Auth（HMAC-SHA256），
//    IoT 后端只认回环来的合法签名，映射为 admin 并返回 /api/auth/me {"sso": true}。
//  - 面板会话缺失/过期时，面板对 API 返回 401 JSON {"error":{"code":"sso_required"}}；
//    本模块在 /iot/ 下把 401 sso_required / auth-expired 统一整页跳转到
//    面板登录页 /login?redirect=<encodeURIComponent('/iot/')>，不显示 IoT 登录页。
//  - 401 unauthorized（板端回环 fallback / 旧环境无面板 SSO）保留原有 IoT 登录页。

const TOKEN_KEY = 'firerouteriot_token';
const MOUNT_PREFIX = '/iot';

// 面板侧表示"面板会话缺失/过期、请去面板登录"的 401 error.code。
const SSO_REDIRECT_CODES = ['sso_required', 'auth-expired', 'auth_expired'];

// 已触发整页跳转到面板登录页（此后当前页面即将卸载，不再渲染 IoT 登录页）。
let ssoRedirecting = false;

// panelLoginUrl 返回面板登录页地址，登录后回跳 /iot/。
export function panelLoginUrl() {
  return '/login?redirect=' + encodeURIComponent(MOUNT_PREFIX + '/');
}

// isSsoRedirecting 为 true 表示本页正在整页跳转到面板登录页。
export function isSsoRedirecting() {
  return ssoRedirecting;
}

// redirectToPanelLogin 在 /iot/ 挂载下整页跳转到面板登录页，返回是否已触发跳转
// （非 /iot/ 上下文——本地静态调试/离线单测——返回 false，由调用方走 IoT 登录 fallback）。
export function redirectToPanelLogin() {
  if (ssoRedirecting) return true;
  const p = (typeof location !== 'undefined' && location.pathname) || '';
  if (p !== MOUNT_PREFIX && !p.startsWith(MOUNT_PREFIX + '/')) return false;
  if (typeof location.assign !== 'function') return false;
  ssoRedirecting = true;
  location.assign(panelLoginUrl());
  return true;
}

// apiBase 返回当前页面的挂载前缀：在 /iot 或 /iot/... 下返回 '/iot'，否则返回 ''。
// 正式运行恒为 '/iot'（根路径不提供控制台）。
export function apiBase() {
  const p = (typeof location !== 'undefined' && location.pathname) || '/';
  if (p === MOUNT_PREFIX || p.startsWith(MOUNT_PREFIX + '/')) return MOUNT_PREFIX;
  return '';
}

// apiUrl 把以 '/' 开头的站内路径（/api/...）转换为当前部署下可直接请求的 URL。
export function apiUrl(path) {
  if (typeof path !== 'string' || !path.startsWith('/')) return path;
  const base = apiBase();
  if (!base) return path;
  if (path === base || path.startsWith(base + '/')) return path; // 已带前缀，避免重复
  return base + path;
}

export function getToken() {
  try { return localStorage.getItem(TOKEN_KEY) || ''; } catch { return ''; }
}

export function setToken(t) {
  try {
    if (t) localStorage.setItem(TOKEN_KEY, t);
    else localStorage.removeItem(TOKEN_KEY);
  } catch { /* localStorage 不可用时忽略 */ }
}

export class ApiError extends Error {
  constructor(status, code, message, details) {
    super(message || code || '请求失败');
    this.status = status;
    this.code = code;
    this.details = details || null;
  }
}

async function request(method, path, body) {
  const headers = {};
  const token = getToken();
  if (token) headers['Authorization'] = 'Bearer ' + token;
  if (body !== undefined && body !== null) headers['Content-Type'] = 'application/json';
  if (method !== 'GET') headers['X-CSRF'] = '1';

  let resp;
  try {
    resp = await fetch(apiUrl(path), {
      method,
      headers,
      credentials: 'same-origin', // 同时兼容 Cookie 鉴权
      body: body !== undefined && body !== null ? JSON.stringify(body) : undefined,
    });
  } catch (e) {
    throw new ApiError(0, 'network_error', '网络不可达：' + (e && e.message ? e.message : e));
  }

  let data = null;
  const text = await resp.text();
  if (text) {
    try { data = JSON.parse(text); } catch { data = { raw: text }; }
  }

  if (!resp.ok) {
    const err = (data && data.error) || {};
    if (resp.status === 401) {
      const code = err.code || '';
      // 单登录（面板代理 SSO）：401 sso_required / auth-expired 在 /iot/ 下整页跳面板登录页。
      // 其余 401（unauthorized：板端回环 fallback / 旧环境）保持原有 IoT 登录 fallback。
      if (SSO_REDIRECT_CODES.indexOf(code) >= 0 && redirectToPanelLogin()) {
        // 已触发整页跳转：不再清 token / 派发事件，页面随即卸载
      } else {
        setToken('');
        window.dispatchEvent(new CustomEvent('auth-expired', { detail: { code } }));
      }
    }
    if (resp.status === 403 && err.code === 'password_change_required') {
      window.dispatchEvent(new CustomEvent('must-change-password'));
    }
    throw new ApiError(resp.status, err.code, err.message, err.details);
  }
  return data;
}

export const api = {
  get: (p) => request('GET', p, null),
  post: (p, body) => request('POST', p, body),
  put: (p, body) => request('PUT', p, body),
  patch: (p, body) => request('PATCH', p, body),
  del: (p) => request('DELETE', p, null),
};

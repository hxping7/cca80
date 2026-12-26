// 面板内嵌 firerouterIoT 模块 API 封装。
//
// 来源：复制自 iot-gateway/web/static/js/api.js，按面板集成契约改造：
//  - 去掉 IoT 本地 token / Authorization（面板单登录由 80 端口 /iot 代理校验面板会话并注入 SSO HMAC 头）；
//  - 所有请求统一走同源 /iot/api/...，credentials: 'same-origin'，非 GET 请求附加 X-CSRF: 1；
//  - 401（sso_required 等）清理面板登录态并通知面板 Layout 跳转 /login?redirect=<当前路径>；
//  - 错误对象继续提供 status / code / message / details 字段供原有视图使用。

import { authState } from '../state/auth.js'

let lastUnauthorizedAt = 0

// currentPanelPath 返回当前面板站内路径（history 模式，用于登录后回跳）。
export function currentPanelPath() {
  if (typeof location === 'undefined') return '/'
  const p = (location.pathname || '/') + (location.search || '')
  if (!p.startsWith('/') || p.startsWith('//') || p.startsWith('/login')) return '/'
  return p
}

// apiUrl 把以 '/' 开头的站内 API 路径统一映射到面板 80 端口的 /iot/api/...。
export function apiUrl(path) {
  if (typeof path !== 'string' || !path.startsWith('/')) return path
  if (path === '/iot' || path.startsWith('/iot/')) return path
  return '/iot' + path
}

export class ApiError extends Error {
  constructor(status, code, message, details) {
    super(message || code || '请求失败')
    this.status = status
    this.code = code
    this.details = details || null
  }
}

// handleUnauthorized 供普通 API 与 SSE 共用：清除面板登录态并通知路由跳登录页（带当前路径 redirect）。
export function handleUnauthorized() {
  const now = Date.now()
  if (now - lastUnauthorizedAt < 400) return
  lastUnauthorizedAt = now
  authState.token = ''
  authState.username = ''
  authState.loggedIn = false
  const redirect = currentPanelPath()
  window.dispatchEvent(new CustomEvent('auth-401', { detail: { redirect } }))
}

async function request(method, path, body) {
  const headers = {}
  if (body !== undefined && body !== null) headers['Content-Type'] = 'application/json'
  if (method !== 'GET') headers['X-CSRF'] = '1'

  let resp
  try {
    resp = await fetch(apiUrl(path), {
      method,
      headers,
      credentials: 'same-origin',
      body: body !== undefined && body !== null ? JSON.stringify(body) : undefined
    })
  } catch (e) {
    throw new ApiError(0, 'network_error', '网络不可达：' + (e && e.message ? e.message : e))
  }

  let data = null
  const text = await resp.text()
  if (text) {
    try { data = JSON.parse(text) } catch { data = { raw: text } }
  }

  if (!resp.ok) {
    const err = (data && data.error) || {}
    if (resp.status === 401) {
      handleUnauthorized()
    }
    throw new ApiError(resp.status, err.code, err.message, err.details)
  }
  return data
}

export const api = {
  get: (p) => request('GET', p, null),
  post: (p, body) => request('POST', p, body),
  put: (p, body) => request('PUT', p, body),
  patch: (p, body) => request('PATCH', p, body),
  del: (p) => request('DELETE', p, null)
}
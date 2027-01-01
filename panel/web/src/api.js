// 统一 API 封装：所有请求走同源相对路径 /api/...，credentials 默认 same-origin。
// 登录后依赖 HttpOnly Cookie；内存中保留 token 并附带 Bearer 头，便于兼容两种鉴权方式。

import { authState } from './state/auth.js'

export class ApiError extends Error {
  constructor(status, code, message, body) {
    super(message || code || '请求失败')
    this.status = status
    this.code = code
    this.body = body
  }
}

async function parseJson(resp) {
  const ct = resp.headers.get('content-type') || ''
  if (ct.includes('application/json')) {
    return resp.json().catch(() => null)
  }
  return null
}

export async function request(method, path, body, opts = {}) {
  const headers = {}
  if (body !== undefined && !(body instanceof FormData)) {
    headers['Content-Type'] = 'application/json; charset=utf-8'
  }
  if (authState.token) {
    headers['Authorization'] = 'Bearer ' + authState.token
  }

  let resp
  try {
    resp = await fetch(path, {
      method,
      credentials: 'same-origin',
      headers,
      body: body instanceof FormData
        ? body
        : body === undefined
          ? undefined
          : JSON.stringify(body)
    })
  } catch (e) {
    throw new ApiError(0, 'network', '无法连接面板服务，请确认后端已启动且网络可达。')
  }

  const data = await parseJson(resp)
  if (resp.status === 401) {
    // 会话失效：清理本地状态并通知路由跳回登录页。
    authState.token = ''
    authState.username = ''
    authState.loggedIn = false
    window.dispatchEvent(new CustomEvent('auth-401'))
  }
  if (!resp.ok) {
    const err = data && data.error
    throw new ApiError(
      resp.status,
      err && err.code ? err.code : 'http_' + resp.status,
      err && err.message ? err.message : '请求失败（HTTP ' + resp.status + '）',
      data
    )
  }
  return data
}

// 鉴权
export const authApi = {
  login: (username, password) => request('POST', '/api/auth/login', { username, password }),
  logout: () => request('POST', '/api/auth/logout'),
  me: () => request('GET', '/api/auth/me'),
  changePassword: (old_password, new_password) =>
    request('POST', '/api/auth/password', { old_password, new_password })
}

// 系统
export const systemApi = {
  status: () => request('GET', '/api/system/status')
}

// 首启初始化向导
export const setupApi = {
  status: () => request('GET', '/api/setup/status'),
  complete: () => request('POST', '/api/setup/complete', {})
}

// 固件升级（OTA）：上传走 XMLHttpRequest 以获得大文件上传进度。
export const otaApi = {
  status: () => request('GET', '/api/ota/status'),
  uploadProgress: () => request('GET', '/api/ota/upload-progress'),
  upload: (file, sha256, onProgress, onXhr) => new Promise((resolve, reject) => {
    const fd = new FormData()
    fd.append('file', file, file.name)
    const qs = sha256 ? '?sha256=' + encodeURIComponent(sha256) : ''
    const xhr = new XMLHttpRequest()
    xhr.open('POST', '/api/ota/upload' + qs)
    xhr.withCredentials = true
    if (authState.token) xhr.setRequestHeader('Authorization', 'Bearer ' + authState.token)
    if (typeof onXhr === 'function') onXhr(xhr)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && typeof onProgress === 'function') {
        onProgress(Math.min(99, Math.round((e.loaded / e.total) * 100)))
      }
    }
    xhr.onerror = () => reject(new ApiError(0, 'network', '上传失败：无法连接面板服务，请确认网络可达。'))
    xhr.onabort = () => reject(new ApiError(0, 'aborted', '上传已取消'))
    xhr.onload = () => {
      let data = null
      try { data = xhr.responseText ? JSON.parse(xhr.responseText) : null } catch (_) { data = null }
      if (xhr.status === 401) {
        authState.token = ''
        authState.username = ''
        authState.loggedIn = false
        window.dispatchEvent(new CustomEvent('auth-401'))
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        if (typeof onProgress === 'function') onProgress(100)
        resolve(data)
        return
      }
      const err = data && data.error
      reject(new ApiError(
        xhr.status,
        err && err.code ? err.code : 'http_' + xhr.status,
        err && err.message ? err.message : '上传失败（HTTP ' + xhr.status + '）',
        data
      ))
    }
    xhr.send(fd)
  }),
  flash: (sha256, img_sha256) =>
    request('POST', '/api/ota/flash', { sha256, img_sha256, confirm: 'UPGRADE' }),
  disarm: () => request('POST', '/api/ota/disarm', {}),
  deleteFirmware: () => request('DELETE', '/api/ota/firmware')
}

// SSH 配置
// 共享管理（统一 Samba / WebDAV 用户、共享目录与权限）
export const sharesApi = {
  status: () => request('GET', '/api/shares/status'),
  setSettings: (payload) => request('PUT', '/api/shares/settings', payload),
  createUser: (username, password) => request('POST', '/api/shares/users', { username, password }),
  updateUser: (username, password) => request('PUT', `/api/shares/users/${encodeURIComponent(username)}`, { password }),
  deleteUser: (username) => request('DELETE', `/api/shares/users/${encodeURIComponent(username)}`),
  createShare: (payload) => request('POST', '/api/shares', payload),
  updateShare: (id, payload) => request('PUT', `/api/shares/${encodeURIComponent(id)}`, payload),
  deleteShare: (id) => request('DELETE', `/api/shares/${encodeURIComponent(id)}`)
}

export const sshApi = {
  status: () => request('GET', '/api/ssh/status'),
  setConfig: (payload) => request('PUT', '/api/ssh/config', payload),
  addKey: (key) => request('POST', '/api/ssh/authorized-keys', { key }),
  removeKey: (fingerprint) => request('DELETE', '/api/ssh/authorized-keys', { fingerprint }),
  service: (action) => request('POST', '/api/ssh/service', { action }),
  setRootPassword: (password) => request('POST', '/api/ssh/root-password', { password })
}

// 网络
export const networkApi = {
  overview: () => request('GET', '/api/network/overview'),
  wifiStatus: () => request('GET', '/api/network/wifi/status'),
  wifiScan: () => request('GET', '/api/network/wifi/scan'),
  wifiConnect: (payload) => request('POST', '/api/network/wifi/connect', payload),
  setMode: (payload) => request('POST', '/api/network/mode', payload),
  confirm: (id) => request('POST', '/api/network/confirm', { id }),
  rollback: (id) => request('POST', '/api/network/rollback', id ? { id } : {}),
  setExtra: (addresses) => request('PUT', '/api/network/extra', { addresses }),
  setMgmtIP: (cidr) => request('PUT', '/api/network/mgmt-ip', { cidr }),
  setDHCP: (payload) => request('PUT', '/api/network/dhcp', payload)
}

// 蓝牙
export const bluetoothApi = {
  status: () => request('GET', '/api/bluetooth/status'),
  power: (on) => request('POST', '/api/bluetooth/power', { on }),
  scan: (seconds) => request('POST', '/api/bluetooth/scan', { seconds: seconds || 8 }),
  devices: () => request('GET', '/api/bluetooth/devices'),
  pair: (mac) => request('POST', '/api/bluetooth/pair', { mac }),
  connect: (mac) => request('POST', '/api/bluetooth/connect', { mac }),
  disconnect: (mac) => request('POST', '/api/bluetooth/disconnect', { mac }),
  remove: (mac) => request('POST', '/api/bluetooth/remove', { mac })
}

// NatHub
export const nathubApi = {
  get: () => request('GET', '/api/nathub'),
  save: (web_url, api_url) => request('PUT', '/api/nathub', { web_url, api_url }),
  status: () => request('GET', '/api/nathub/status')
}

// IoT 网关（同源 /iot/ 反代；healthz 公开接口，不附带面板凭据，失败时由调用方优雅降级）
export const iotApi = {
  health: async () => {
    try {
      const resp = await fetch('/iot/api/healthz', { credentials: 'same-origin' })
      if (!resp.ok) return null
      return await parseJson(resp)
    } catch {
      return null
    }
  }
}

// 代理
export const proxyApi = {
  overview: () => request('GET', '/api/proxy/overview'),
  addSubscriptionUrl: (name, url) => request('POST', '/api/proxy/subscriptions', { name, url }),
  addSubscriptionContent: (name, content) =>
    request('POST', '/api/proxy/subscriptions/import', { name, content }),
  refreshSubscription: (id) => request('POST', '/api/proxy/subscriptions/' + id + '/refresh'),
  deleteSubscription: (id) => request('DELETE', '/api/proxy/subscriptions/' + id),
  nodes: () => request('GET', '/api/proxy/nodes'),
  addNode: (payload) => request('POST', '/api/proxy/nodes', payload),
  updateNode: (id, payload) => request('PUT', '/api/proxy/nodes/' + id, payload),
  deleteNode: (id) => request('DELETE', '/api/proxy/nodes/' + id),
  activateNode: (id) => request('POST', '/api/proxy/nodes/' + id + '/activate'),
  speedtest: (node_ids, timeout_ms) =>
    request('POST', '/api/proxy/speedtest', { node_ids, timeout_ms }),
  saveSettings: (payload) => request('PUT', '/api/proxy/settings', payload),
  rules: () => request('GET', '/api/proxy/rules'),
  addRule: (payload) => request('POST', '/api/proxy/rules', payload),
  updateRule: (id, payload) => request('PUT', '/api/proxy/rules/' + id, payload),
  deleteRule: (id) => request('DELETE', '/api/proxy/rules/' + id),
  generate: () => request('POST', '/api/proxy/generate'),
  start: () => request('POST', '/api/proxy/start'),
  stop: () => request('POST', '/api/proxy/stop'),
  restart: () => request('POST', '/api/proxy/restart')
}

// 站点
export const siteApi = {
  overview: () => request('GET', '/api/site/overview'),
  pages: () => request('GET', '/api/site/pages'),
  addPage: (payload) => request('POST', '/api/site/pages', payload),
  updatePage: (id, payload) => request('PUT', '/api/site/pages/' + id, payload),
  deletePage: (id) => request('DELETE', '/api/site/pages/' + id),
  files: () => request('GET', '/api/site/files'),
  uploadFile: (formData) => request('POST', '/api/site/files', formData),
  deleteFile: (name) => request('DELETE', '/api/site/files/' + encodeURIComponent(name))
}

// 音乐
export const musicApi = {
  library: (q, source, refresh) => {
    const params = new URLSearchParams()
    if (q) params.set('q', q)
    if (source && source !== 'all') params.set('source', source)
    if (refresh) params.set('refresh', '1')
    const qs = params.toString()
    return request('GET', '/api/music/library' + (qs ? '?' + qs : ''))
  },
  // 音频上传走 XMLHttpRequest 以获得上传进度；同源 Cookie + Bearer 双兼容。
  upload: (files, onProgress) => new Promise((resolve, reject) => {
    const fd = new FormData()
    for (const f of files) fd.append('files', f, f.name)
    const xhr = new XMLHttpRequest()
    xhr.open('POST', '/api/music/upload')
    xhr.withCredentials = true
    if (authState.token) xhr.setRequestHeader('Authorization', 'Bearer ' + authState.token)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && typeof onProgress === 'function') {
        onProgress(Math.min(99, Math.round((e.loaded / e.total) * 100)))
      }
    }
    xhr.onerror = () => reject(new ApiError(0, 'network', '上传失败：无法连接面板服务，请确认网络可达。'))
    xhr.onabort = () => reject(new ApiError(0, 'aborted', '上传已取消'))
    xhr.onload = () => {
      let data = null
      try { data = xhr.responseText ? JSON.parse(xhr.responseText) : null } catch (_) { data = null }
      if (xhr.status === 401) {
        authState.token = ''
        authState.username = ''
        authState.loggedIn = false
        window.dispatchEvent(new CustomEvent('auth-401'))
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        if (typeof onProgress === 'function') onProgress(100)
        resolve(data)
        return
      }
      const err = data && data.error
      reject(new ApiError(
        xhr.status,
        err && err.code ? err.code : 'http_' + xhr.status,
        err && err.message ? err.message : '上传失败（HTTP ' + xhr.status + '）',
        data
      ))
    }
    xhr.send(fd)
  }),
  playlists: () => request('GET', '/api/music/playlists'),
  addPlaylist: (name, track_ids) => request('POST', '/api/music/playlists', { name, track_ids }),
  updatePlaylist: (id, payload) => request('PUT', '/api/music/playlists/' + id, payload),
  deletePlaylist: (id) => request('DELETE', '/api/music/playlists/' + id),
  radios: () => request('GET', '/api/music/radios'),
  addRadio: (payload) => request('POST', '/api/music/radios', payload),
  updateRadio: (id, payload) => request('PUT', '/api/music/radios/' + id, payload),
  deleteRadio: (id) => request('DELETE', '/api/music/radios/' + id),
  // 自建电台（播放列表驱动的服务端统一时间线）
  stations: () => request('GET', '/api/music/stations'),
  addStation: (payload) => request('POST', '/api/music/stations', payload),
  updateStation: (id, payload) => request('PUT', '/api/music/stations/' + id, payload),
  deleteStation: (id) => request('DELETE', '/api/music/stations/' + id),
  startStation: (id) => request('POST', '/api/music/stations/' + id + '/start'),
  stopStation: (id) => request('POST', '/api/music/stations/' + id + '/stop'),
  stationStatus: (id) => request('GET', '/api/music/stations/' + id + '/status'),
  outputs: () => request('GET', '/api/music/outputs'),
  saveOutput: (mode) => request('PUT', '/api/music/outputs', { mode }),
  localStatus: () => request('GET', '/api/music/local-status'),
  localPlay: (payload) => request('POST', '/api/music/local-play', payload),
  localStop: () => request('POST', '/api/music/local-stop')
}

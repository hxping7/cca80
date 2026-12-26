// 面板内嵌 firerouterIoT 模块的 SSE 实时通道。
// 来源：迁移自 iot-gateway/web/static/js/app.js 的 connectSSE / handleEvent / verifySSOStillValid。
// 面板内嵌改造：
//  - 由 Layout 在面板登录态下连接同源 /iot/api/events/stream（Cookie 会话；80 代理继续注入 SSO 头）；
//  - 事件先更新 IoT store，再转发给当前激活的 IoT 视图 onEvent(type, data)；
//  - 断开时探活 /iot/api/auth/me，401 由 iot/api.js 清理面板登录态并跳 /login?redirect=<当前路径>；
//  - 退出登录 / Layout 卸载时 close，避免重复连接。

import { api, handleUnauthorized } from './api.js'
import { store } from './store.js'

let es = null
let activeView = null
let verifyTimer = null

export function setActiveIotView(view) {
  activeView = view || null
}

export function isIoTSSEConnected() {
  return !!(store.state.sse && store.state.sse.connected)
}

function updateConn() {
  // store.setSseConnected 会 emit，Layout 订阅后刷新“已连接/未连接”状态。
  store.setSseConnected(false)
}

function handleEvent(type, data) {
  if (!data) return
  switch (type) {
    case 'telemetry': {
      const d = store.device(data.device_id)
      if (d) {
        d.state = d.state || {}
        const prev = d.state[data.key] || {}
        d.state[data.key] = { key: data.key, value: data.value, unit: data.unit || prev.unit, ts: data.ts }
        store.upsertDevice(d)
      }
      break
    }
    case 'device_state': {
      const d = store.device(data.device_id)
      if (d) {
        if (data.state) d.state = data.state
        if (data.online !== undefined) d.online = data.online
        if (data.last_seen) d.last_seen = data.last_seen
        if (data.rssi !== undefined) d.rssi = data.rssi
        if (data.battery !== undefined) d.battery = data.battery
        store.upsertDevice(d)
      }
      break
    }
    case 'device_availability': {
      const d = store.device(data.device_id)
      if (d) {
        d.online = !!data.online
        d.last_seen = data.ts || d.last_seen
        store.upsertDevice(d)
      }
      break
    }
    case 'device_event':
      store.pushDeviceEvent(data)
      break
    case 'device_changed': {
      if (data.action === 'deleted') store.removeDevice(data.device_id)
      else if (data.device) store.upsertDevice(data.device)
      break
    }
    case 'rule_triggered':
      if (data.log) store.pushRuleLog(data.log)
      break
    case 'rule_log':
      store.pushRuleLog(data)
      break
    case 'mqtt_client':
      // 客户端连接事件：设置页按需刷新状态
      break
    case 'ble_status':
      store.setBleStatus(data.status || data)
      break
  }
  if (activeView && typeof activeView.onEvent === 'function') {
    try { activeView.onEvent(type, data) } catch { /* 单视图异常不影响 SSE 循环 */ }
  }
}

async function verifySession() {
  if (verifyTimer) return
  verifyTimer = setTimeout(async () => {
    verifyTimer = null
    try {
      const me = await api.get('/api/auth/me')
      if (me) store.setMe(me)
    } catch (e) {
      if (e && e.status === 401) {
        // api.js 已清理面板登录态并派发 auth-401；确保实时通道停止重连。
        closeIoTSSE()
        handleUnauthorized()
      }
    }
  }, 1500)
}

export function connectIoTSSE() {
  if (typeof EventSource === 'undefined') return
  if (es) return // 避免重复连接
  es = new EventSource('/iot/api/events/stream', { withCredentials: true })

  es.addEventListener('hello', () => {
    store.setSseConnected(true)
  })

  const eventNames = [
    'telemetry', 'device_state', 'device_availability', 'device_event',
    'device_changed', 'rule_triggered', 'rule_log', 'mqtt_client', 'ble_status'
  ]
  for (const ev of eventNames) {
    es.addEventListener(ev, (e) => {
      let data = null
      try { data = JSON.parse(e.data) } catch { data = null }
      handleEvent(ev, data)
    })
  }

  es.onopen = () => {
    // 真正已连接以 hello 事件为准；此处仅确保之前断线状态被刷新。
  }
  es.onerror = () => {
    updateConn()
    // 面板会话过期/面板重启：探一次 /iot/api/auth/me（401 触发面板登录跳转）。
    verifySession()
  }
}

export function closeIoTSSE() {
  if (verifyTimer) {
    clearTimeout(verifyTimer)
    verifyTimer = null
  }
  if (es) {
    try { es.close() } catch { /* ignore */ }
    es = null
  }
  if (store.state.sse && store.state.sse.connected) store.setSseConnected(false)
}
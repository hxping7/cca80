// 前端内存状态：设备 / 规则 / 设置 / SSE 状态 / 缓存的事件与日志。
import { getToken, setToken } from './api.js';

const state = {
  token: getToken(),
  me: null, // { username, must_change_password, expires_at, token_expires_at }
  devices: new Map(),
  rules: new Map(),
  settings: null,
  mqttUsers: [],
  mqttStatus: null,
  bleStatus: null,
  deviceEvents: new Map(), // device_id -> [DeviceEvent]
  ruleLogs: [],           // 最近一条规则日志缓存（列表视图自行拉取）
  sse: { connected: false, lastAt: 0 },
};

const listeners = new Set();

export function onStoreChange(cb) {
  listeners.add(cb);
  return () => { listeners.delete(cb); };
}

function emit() {
  for (const cb of listeners) {
    try { cb(state); } catch { /* 单个监听异常不影响其它 */ }
  }
}

export const store = {
  get state() { return state; },

  setToken(t) { state.token = t; setToken(t); },
  setMe(me) { state.me = me; },

  setDevices(list) { state.devices = new Map(list.map((d) => [d.id, d])); emit(); },
  upsertDevice(d) { if (d && d.id) { state.devices.set(d.id, d); emit(); } },
  removeDevice(id) { state.devices.delete(id); emit(); },
  device(id) { return state.devices.get(id) || null; },
  deviceList() { return Array.from(state.devices.values()); },

  setRules(list) { state.rules = new Map(list.map((r) => [r.id, r])); emit(); },
  upsertRule(r) { if (r && r.id) { state.rules.set(r.id, r); emit(); } },
  removeRule(id) { state.rules.delete(id); emit(); },
  rule(id) { return state.rules.get(id) || null; },
  ruleList() { return Array.from(state.rules.values()); },

  setSettings(s) { state.settings = s; emit(); },
  setMqttUsers(list) { state.mqttUsers = list || []; emit(); },
  setMqttStatus(s) { state.mqttStatus = s; emit(); },
  setBleStatus(s) { state.bleStatus = s; emit(); },

  pushDeviceEvent(ev) {
    if (!ev || !ev.device_id) return;
    const list = state.deviceEvents.get(ev.device_id) || [];
    list.unshift(ev);
    if (list.length > 50) list.length = 50;
    state.deviceEvents.set(ev.device_id, list);
    emit();
  },
  deviceEvents(id) { return state.deviceEvents.get(id) || []; },

  pushRuleLog(log) {
    if (!log) return;
    const idx = state.ruleLogs.findIndex((x) => x.id === log.id);
    if (idx >= 0) state.ruleLogs[idx] = log;
    else state.ruleLogs.unshift(log);
    if (state.ruleLogs.length > 100) state.ruleLogs.length = 100;
    emit();
  },

  setSseConnected(v) {
    state.sse.connected = v;
    state.sse.lastAt = Date.now();
    emit();
  },
};

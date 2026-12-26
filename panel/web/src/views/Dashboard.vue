<template>
  <div>
    <div class="page-head">
      <div>
        <h1>磁贴桌面</h1>
        <div class="sub">firerouter 设备总览 · 数据来自各状态接口</div>
      </div>
      <button class="btn" @click="loadAll" :disabled="loading">
        <span v-if="loading" class="spinner"></span> 刷新
      </button>
    </div>

    <!-- 概览卡 -->
    <div class="card" v-if="summary">
      <div class="grid-3">
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">主机名 / 系统</div>
          <div style="font-weight:600;margin-top:4px">{{ summary.hostname || '—' }}</div>
          <div class="hint">{{ summary.os || '—' }}</div>
          <div class="hint mono">{{ summary.kernel || '' }}</div>
        </div>
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">管理地址 / 运行时长</div>
          <div style="font-weight:600;margin-top:4px" class="mono">{{ mgmtIp || '—' }}</div>
          <div class="hint">已运行 {{ uptimeText }}</div>
        </div>
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">服务状态</div>
          <div class="svc-row">
            <span v-for="(v, k) in summary.services" :key="k" class="badge" :class="svcClass(v)">
              <span class="dot" :class="svcDot(v)"></span>{{ k }} · {{ v }}
            </span>
          </div>
        </div>
      </div>
    </div>

    <div class="tile-grid" style="margin-top:16px">
      <router-link to="/system" class="tile">
        <div class="tile-head">
          <div class="tile-icon">⚙</div>
          <span class="badge" :class="svcClass(summary && summary.services && summary.services.panel)">面板</span>
        </div>
        <div class="tile-title">系统状态</div>
        <div class="tile-desc">CPU / 内存 / 磁盘 / 服务</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>负载</span><b>{{ loadText }}</b></div>
          <div class="tile-stat"><span>温度</span><b>{{ tempText }}</b></div>
          <div class="tile-stat"><span>内存</span><b>{{ memText }}</b></div>
        </div>
      </router-link>

      <router-link to="/network" class="tile">
        <div class="tile-head">
          <div class="tile-icon">🌐</div>
          <span class="badge" :class="wifi.connected ? 'ok' : 'muted'">
            {{ wifi.connected ? '已连接' : '未连接' }}
          </span>
        </div>
        <div class="tile-title">网络与 WiFi</div>
        <div class="tile-desc">接口 / 路由 / DNS / 额外 IP</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>管理 IP</span><b class="mono">{{ mgmtIp || '—' }}</b></div>
          <div class="tile-stat"><span>SSID</span><b>{{ wifi.ssid || '—' }}</b></div>
          <div class="tile-stat"><span>信号</span><b>{{ wifi.signal_dbm != null ? wifi.signal_dbm + ' dBm' : '—' }}</b></div>
        </div>
      </router-link>

      <router-link to="/bluetooth" class="tile">
        <div class="tile-head">
          <div class="tile-icon">✱</div>
          <span class="badge" :class="bt.available ? (bt.powered ? 'ok' : 'warn') : 'err'">
            {{ bt.available ? (bt.powered ? '已开启' : '已关闭') : '不可用' }}
          </span>
        </div>
        <div class="tile-title">蓝牙</div>
        <div class="tile-desc">控制器 / 配对设备</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>控制器</span><b>{{ bt.hci || '—' }}</b></div>
          <div class="tile-stat"><span>名称</span><b>{{ bt.name || '—' }}</b></div>
        </div>
      </router-link>

      <router-link to="/shares" class="tile" data-shares-tile>
        <div class="tile-head">
          <div class="tile-icon">🗂</div>
          <span class="badge" :class="sharesBadge.class">{{ sharesBadge.text }}</span>
        </div>
        <div class="tile-title">共享管理</div>
        <div class="tile-desc">一次配置 · Samba (SMB) + WebDAV</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>共享用户</span><b>{{ shares.users }}</b></div>
          <div class="tile-stat"><span>共享目录</span><b>{{ shares.shares }}</b></div>
        </div>
      </router-link>

      <router-link to="/nathub" class="tile">
        <div class="tile-head">
          <div class="tile-icon">⬡</div>
          <span class="badge" :class="nathubBadge.class">{{ nathubBadge.text }}</span>
        </div>
        <div class="tile-title">NatHub</div>
        <div class="tile-desc">设备互联平台入口</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>Web</span><b>{{ nathub.webText }}</b></div>
          <div class="tile-stat"><span>API</span><b>{{ nathub.apiText }}</b></div>
        </div>
      </router-link>

      <!-- firerouterIoT 已整合进面板 SPA：使用 Vue Router 进入 /iot/devices，不再整页跳独立 IoT 页面。 -->
      <router-link to="/iot/devices" class="tile" data-iot-tile>
        <div class="tile-head">
          <div class="tile-icon">◈</div>
          <span class="badge" :class="iotBadge.class">{{ iotBadge.text }}</span>
        </div>
        <div class="tile-title">firerouterIoT</div>
        <div class="tile-desc">设备 / 规则 / 日志 / 设置 / 系统 · 已整合进 firerouter</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>状态</span><b>{{ iot.online ? '运行中' : '离线' }}</b></div>
          <div class="tile-stat"><span>版本</span><b>{{ iot.version || '—' }}</b></div>
        </div>
      </router-link>

      <router-link to="/proxy" class="tile">
        <div class="tile-head">
          <div class="tile-icon">⇄</div>
          <span class="badge" :class="proxy.status.running ? 'ok' : 'muted'">
            {{ proxy.status.running ? '运行中' : '已停止' }}
          </span>
        </div>
        <div class="tile-title">代理管理</div>
        <div class="tile-desc">订阅 / 节点 / 规则 / 核心</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>激活节点</span><b>{{ activeNodeName }}</b></div>
          <div class="tile-stat"><span>核心</span><b>{{ proxy.status.core || proxy.core_selected || '—' }}</b></div>
          <div class="tile-stat"><span>节点 / 订阅</span><b>{{ proxy.nodes.length }} / {{ proxy.subscriptions.length }}</b></div>
        </div>
      </router-link>

      <router-link to="/site" class="tile">
        <div class="tile-head">
          <div class="tile-icon">❖</div>
          <span class="badge accent">公开站点</span>
        </div>
        <div class="tile-title">个人站点</div>
        <div class="tile-desc">页面 / 静态文件</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>页面</span><b>{{ site.pages_count ?? '—' }}</b></div>
          <div class="tile-stat"><span>文件</span><b>{{ site.files_count ?? '—' }}</b></div>
        </div>
      </router-link>

      <router-link to="/music" class="tile">
        <div class="tile-head">
          <div class="tile-icon">♪</div>
          <span class="badge accent">本地 / USB</span>
        </div>
        <div class="tile-title">音乐</div>
        <div class="tile-desc">曲库 / 播放列表 / 电台</div>
        <div class="tile-stats">
          <div class="tile-stat"><span>曲目</span><b>{{ music.counts.total ?? '—' }}</b></div>
          <div class="tile-stat"><span>电台</span><b>{{ music.radios.length }}</b></div>
        </div>
      </router-link>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { systemApi, networkApi, bluetoothApi, nathubApi, proxyApi, siteApi, musicApi, iotApi, sharesApi } from '../api.js'

const loading = ref(false)
const summary = ref(null)
const mgmtIp = ref('')
const wifi = reactive({ connected: false, ssid: '', signal_dbm: null, ip: '' })
const bt = reactive({ available: false, powered: false, hci: '', name: '' })
const nathub = reactive({ webText: '未配置', apiText: '未配置', web: null, api: null })
const iot = reactive({ online: false, version: '', status: '' })
const proxy = reactive({
  subscriptions: [], nodes: [], rules: [], core_selected: '',
  status: { running: false, core: '', active_node_id: '', last_error: '' }
})
const site = reactive({ pages_count: null, files_count: null, home_slug: '' })
const music = reactive({ counts: { local: 0, usb: 0, total: 0 }, radios: [] })
const shares = reactive({ sambaEnabled: false, webdavEnabled: false, sambaSupported: false, webdavSupported: false, users: 0, shares: 0 })
const sharesBadge = computed(() => {
  const s = shares
  if (s.sambaEnabled && s.webdavEnabled) return { text: 'SMB + WebDAV', class: 'ok' }
  if (s.sambaEnabled) return { text: '仅 SMB', class: 'info' }
  if (s.webdavEnabled) return { text: '仅 WebDAV', class: 'info' }
  return { text: '未启用', class: 'muted' }
})

async function safe(p) {
  try { return await p } catch (e) { return null }
}

async function loadAll() {
  loading.value = true
  const [sys, ov, wf, btSt, nhSt, px, st, lib, radios, iotHz, shSt] = await Promise.all([
    safe(systemApi.status()),
    safe(networkApi.overview()),
    safe(networkApi.wifiStatus()),
    safe(bluetoothApi.status()),
    safe(nathubApi.status()),
    safe(proxyApi.overview()),
    safe(siteApi.overview()),
    safe(musicApi.library('', 'all', false)),
    safe(musicApi.radios()),
    safe(iotApi.health()),
    safe(sharesApi.status())
  ])
  if (sys) summary.value = sys
  if (ov) mgmtIp.value = ov.management_ip || ''
  if (wf) Object.assign(wifi, {
    connected: !!wf.connected, ssid: wf.ssid || '', signal_dbm: wf.signal_dbm ?? null, ip: wf.ip || ''
  })
  if (btSt) Object.assign(bt, {
    available: !!btSt.available, powered: !!btSt.powered, hci: btSt.hci || '', name: btSt.name || ''
  })
  if (nhSt) {
    nathub.web = nhSt.web
    nathub.api = nhSt.api
    nathub.webText = nhSt.web && nhSt.web.configured ? (nhSt.web.reachable ? '可达 ' + (nhSt.web.latency_ms ?? '') + 'ms' : '不可达') : '未配置'
    nathub.apiText = nhSt.api && nhSt.api.configured ? (nhSt.api.reachable ? '可达 ' + (nhSt.api.latency_ms ?? '') + 'ms' : '不可达') : '未配置'
  }
  if (px) {
    proxy.subscriptions = Array.isArray(px.subscriptions) ? px.subscriptions : []
    proxy.nodes = Array.isArray(px.nodes) ? px.nodes : []
    proxy.rules = Array.isArray(px.rules) ? px.rules : []
    proxy.core_selected = px.core_selected || ''
    proxy.status = {
      running: false, core: '', active_node_id: '', last_error: '',
      ...(px.status && typeof px.status === 'object' ? px.status : {})
    }
  }
  if (st) Object.assign(site, st)
  if (lib) music.counts = lib.counts || { local: 0, usb: 0, total: 0 }
  if (radios) music.radios = Array.isArray(radios.radios) ? radios.radios : []
  iot.online = !!(iotHz && iotHz.status === 'ok')
  iot.version = (iotHz && iotHz.version) || ''
  iot.status = (iotHz && iotHz.status) || ''
  if (shSt) Object.assign(shares, {
    sambaEnabled: !!shSt.samba_enabled,
    webdavEnabled: !!shSt.webdav_enabled,
    sambaSupported: !!shSt.samba_supported,
    webdavSupported: !!shSt.webdav_supported,
    users: Array.isArray(shSt.users) ? shSt.users.length : 0,
    shares: Array.isArray(shSt.shares) ? shSt.shares.length : 0
  })
  loading.value = false
}

const uptimeText = computed(() => {
  const s = summary.value && summary.value.uptime_seconds
  if (!s) return '—'
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60)
  return (d ? d + '天 ' : '') + h + '时 ' + m + '分'
})
const loadText = computed(() => {
  const l = summary.value && summary.value.load
  return l && l.length ? l.join(' / ') : '—'
})
const tempText = computed(() => {
  const t = summary.value && summary.value.cpu_temp_c
  return t == null ? '—' : t.toFixed(1) + ' ℃'
})
const memText = computed(() => {
  const m = summary.value && summary.value.memory
  return m ? m.percent.toFixed(1) + '%' : '—'
})

const activeNodeName = computed(() => {
  const id = proxy.status.active_node_id || proxy.active_node_id
  if (!id) return '未激活'
  const n = proxy.nodes.find(x => x.id === id)
  return n ? n.name : '已激活'
})

const iotBadge = computed(() => iot.online
  ? { text: '运行中', class: 'ok' }
  : { text: '离线', class: 'muted' })

const nathubBadge = computed(() => {
  const w = nathub.web, a = nathub.api
  if (!w || !w.configured) return { text: '未配置', class: 'muted' }
  if (w.reachable && (!a || a.reachable)) return { text: '可达', class: 'ok' }
  return { text: '部分不可达', class: 'warn' }
})

function svcClass(v) {
  if (v === 'active') return 'ok'
  if (v === 'inactive' || v === 'failed') return 'err'
  return 'warn'
}
function svcDot(v) { return v === 'active' ? 'ok' : v === 'unknown' ? 'muted' : 'err' }

onMounted(loadAll)
</script>

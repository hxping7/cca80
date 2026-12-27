<template>
  <div>
    <div class="page-head">
      <div>
        <h1>网络与 WiFi</h1>
        <div class="sub">接口、路由、DNS、WiFi 连接、管理 IP、DHCP 服务器与额外静态 IP（拓扑与接口来自当前设备 profile）</div>
      </div>
      <div class="btn-row">
        <button class="btn" @click="loadAll()" :disabled="loading"><span v-if="loading" class="spinner"></span> 刷新</button>
      </div>
    </div>

    <!-- 两阶段确认横幅 -->
    <div v-if="pending" class="alert warn">
      <div class="alert-title">
        ⚠ 网络配置待确认（{{ pendingLabel }}<template v-if="pendingTarget">：{{ pendingTarget }}</template>）· 剩余 {{ remainText }}
      </div>
      <div v-if="pending.action === 'mgmt'">
        管理 IP 已切换到 <b class="mono">{{ pendingTarget || mgmtCidr }}</b>；请在倒计时内从新地址访问面板并登录，再点击「确认保持」。
        超时未确认将自动回滚到原管理 IP（自动回滚由 systemd timer 执行，即使当前连接已断开也会生效）。
      </div>
      <div v-else>
        配置已应用但尚未确认；超时后系统将自动回滚并重启 relayd。请确认当前管理链路（{{ mgmtIp || mgmtCidr || '—' }}）仍可访问后，再保持该配置。
      </div>
      <div class="btn-row" style="margin-top:10px">
        <button class="btn btn-primary" @click="doConfirm" :disabled="busy">确认保持当前配置</button>
        <button class="btn btn-danger" @click="doRollback" :disabled="busy">立即回滚</button>
      </div>
    </div>

    <div class="alert info">
      <div class="alert-title">受保护项</div>
      <template v-if="relaydMode">relayd 伪桥规则仍不直接修改；</template>管理 IP、WiFi 与额外静态 IP 变更采用两阶段待确认 + 超时自动回滚保护；所有网络变更均先备份、校验并支持自动回滚。
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>

    <!-- 管理 IP（主地址） -->
    <div class="card" data-mgmt-card>
      <div class="card-title">管理 IP（{{ mgmtInterface }} 主地址）</div>
      <div class="hint" style="margin-bottom:12px">
        当前管理地址：<b class="mono">{{ mgmtCidr || '—' }}</b>（接口 <span class="mono">{{ mgmtInterface }}</span><template v-if="mgmtLabel">，label <span class="mono">{{ mgmtLabel }}</span></template>）。可改为同网段或跨网段地址，例如
        <span class="mono">192.168.1.252/24</span>、<span class="mono">192.168.10.253/24</span>、<span class="mono">192.168.11.253/24</span>；
        也可直接填写裸 IPv4（默认按 /24 处理，如 <span class="mono">192.168.10.253</span> → <span class="mono">192.168.10.253/24</span>）。
      </div>
      <div class="form-row">
        <div class="form-group" style="max-width:360px">
          <label>新的管理 IP（CIDR）</label>
          <input v-model="mgmtText" data-mgmt-input placeholder="192.168.10.253/24" autocomplete="off" />
        </div>
      </div>
      <div class="btn-row" style="margin-top:8px">
        <button class="btn btn-primary" data-mgmt-save @click="saveMgmt" :disabled="busy || mgmtSaving || !!pending">
          {{ mgmtSaving ? '提交中…' : '保存管理 IP（待确认）' }}
        </button>
        <span class="hint">当前：<span class="mono">{{ mgmtCidr || '—' }}</span></span>
      </div>
      <div class="hint" style="margin-top:10px">
        注意：修改会移除原管理地址并断开当前连接；提交后进入倒计时待确认（管理 IP 为 180 秒），请在倒计时内从<b>新地址</b>访问面板并登录、点击「确认保持」，否则自动回滚到原管理 IP。
        新地址需当前电脑可达（同网段，或接 {{ bridgeInterface || mgmtInterface }} 对应网段等）；跨网段变更若无法从新地址访问，将自动回滚。
      </div>
    </div>

    <!-- DHCP 服务器 -->
    <div class="card" data-dhcp-card>
      <div class="card-title">
        DHCP 服务器
        <span class="badge" :class="dhcpServer.active ? 'ok' : 'muted'">
          {{ dhcpServer.active ? '运行中' : '已停止' }}
        </span>
      </div>
      <div class="hint" style="margin-bottom:12px">
        绑定接口：<span class="mono">{{ dhcpServer.interface || managementInterface || '—' }}</span>；
        <template v-if="dhcpServer.auto">当前为自动模式：仅初始化期间运行，向导完成后或 WiFi 配置后自动停止。保存下面的设置会切换为显式模式（由你决定是否常驻开启）。</template>
        <template v-else>当前为显式模式：关闭后不会自动启动；开启后保持常驻，不受 WiFi 与向导状态影响。</template>
      </div>
      <div class="form-row">
        <div class="form-group" style="max-width:220px">
          <label>启用状态</label>
          <label class="inline-check" style="margin-top:8px">
            <input type="checkbox" v-model="dhcpForm.enabled" data-dhcp-enabled /> 启用管理面 DHCP
          </label>
        </div>
        <div class="form-group">
          <label>地址池起始</label>
          <input v-model="dhcpForm.start" data-dhcp-start placeholder="192.168.1.200" autocomplete="off" />
        </div>
        <div class="form-group">
          <label>地址池结束</label>
          <input v-model="dhcpForm.end" data-dhcp-end placeholder="192.168.1.240" autocomplete="off" />
        </div>
        <div class="form-group">
          <label>网关（自动）</label>
          <input :value="dhcpServer.gateway || mgmtIp || ''" disabled />
        </div>
      </div>
      <div class="btn-row" style="margin-top:8px">
        <button class="btn btn-primary" data-dhcp-save @click="saveDHCP" :disabled="busy || dhcpSaving || !!pending">
          {{ dhcpSaving ? '保存中…' : '保存 DHCP 设置' }}
        </button>
        <span class="hint">DNS：<span class="mono">{{ (dhcpServer.dns || []).join(', ') || '—' }}</span>；地址池须与管理网段 <span class="mono">{{ mgmtCidr || '—' }}</span> 同网段，且不能包含网关或管理 IP。</span>
      </div>
    </div>

    <!-- WiFi 状态（仅 profile 启用 WiFi 时显示） -->
    <div v-if="showWifi" class="grid-2">
      <div class="card">
        <div class="card-title">
          WiFi 状态（{{ wifiInterface }}）
          <span class="badge" :class="wifi && wifi.connected ? 'ok' : 'muted'">
            {{ wifi && wifi.connected ? '已连接' : '未连接' }}
          </span>
        </div>
        <dl class="kv" v-if="wifi">
          <dt>SSID</dt><dd>{{ wifi.ssid || '—' }}</dd>
          <dt>BSSID</dt><dd class="mono">{{ wifi.bssid || '—' }}</dd>
          <dt>频段 / 信号</dt><dd>{{ wifi.freq_mhz ? wifi.freq_mhz + ' MHz' : '—' }} · {{ wifi.signal_dbm != null ? wifi.signal_dbm + ' dBm' : '—' }}</dd>
          <dt>IP 地址</dt><dd class="mono">{{ wifi.ip || '—' }}</dd>
          <dt>网关</dt><dd class="mono">{{ wifi.gateway || '—' }}</dd>
          <dt>DNS</dt><dd class="mono">{{ (wifi.dns || []).join(', ') || '—' }}</dd>
          <dt v-if="wifi.error">错误</dt><dd v-if="wifi.error" class="badge err">{{ wifi.error }}</dd>
        </dl>
        <div v-else class="empty">暂无 WiFi 状态数据</div>
      </div>

      <div class="card">
        <div class="card-title">
          连接新 WiFi
          <button class="btn btn-sm" @click="doScan" :disabled="scanning">
            {{ scanning ? '扫描中…' : '扫描周边网络' }}
          </button>
        </div>
        <form v-if="connectForm.visible" @submit.prevent="doConnect">
          <div class="form-row">
            <div class="form-group">
              <label>SSID</label>
              <input v-model="connectForm.ssid" required maxlength="32" />
            </div>
            <div class="form-group">
              <label>密码（开放网络留空）</label>
              <input v-model="connectForm.password" type="password" autocomplete="off" />
            </div>
          </div>
          <div class="btn-row">
            <label class="inline-check"><input type="checkbox" v-model="connectForm.hidden" /> 隐藏网络</label>
            <button class="btn btn-primary" type="submit" :disabled="busy || !!pending">应用并进入待确认</button>
          </div>
          <div class="hint">提交后会进入两阶段确认：先校验配置，确认无误后请在上方横幅保持；失败将自动回滚。</div>
        </form>
        <div v-if="scanList.length" class="table-wrap" style="margin-top:10px">
          <table class="table">
            <thead><tr><th>SSID</th><th>信号</th><th>信道 / 频段</th><th>加密</th><th></th></tr></thead>
            <tbody>
              <tr v-for="n in scanList" :key="n.bssid + n.ssid">
                <td>{{ n.ssid || '(隐藏网络)' }}</td>
                <td>{{ n.signal_dbm != null ? n.signal_dbm + ' dBm' : '—' }}</td>
                <td>{{ n.channel || '—' }} · {{ n.freq_mhz ? n.freq_mhz + ' MHz' : '—' }}</td>
                <td>{{ n.security || '开放' }}</td>
                <td>
                  <button class="btn btn-sm" @click="pickNetwork(n)" :disabled="n.connected">
                    {{ n.connected ? '当前网络' : '连接' }}
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="empty">点击「扫描周边网络」列出可用 WiFi</div>
      </div>
    </div>

    <!-- 接口 / 路由 / DNS -->
    <div class="card">
      <div class="card-title">接口地址</div>
      <div class="table-wrap" v-if="overview && overview.interfaces.length">
        <table class="table">
          <thead><tr><th>接口</th><th>MAC</th><th>状态</th><th>MTU</th><th>地址</th></tr></thead>
          <tbody>
            <tr v-for="it in overview.interfaces" :key="it.name">
              <td class="mono">{{ it.name }}</td>
              <td class="mono">{{ it.mac || '—' }}</td>
              <td><span class="badge" :class="it.state === 'UP' ? 'ok' : 'muted'">{{ it.state }}</span></td>
              <td>{{ it.mtu }}</td>
              <td>
                <div v-for="a in it.addresses" :key="a.cidr" class="mono">
                  {{ a.cidr }}<span v-if="a.label" class="hint">（{{ a.label }}）</span>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty">暂无接口数据</div>
    </div>

    <div class="grid-2">
      <div class="card">
        <div class="card-title">路由表</div>
        <div class="table-wrap" v-if="overview && overview.routes.length">
          <table class="table">
            <thead><tr><th>目标</th><th>网关</th><th>设备</th><th>度量</th><th>表</th></tr></thead>
            <tbody>
              <tr v-for="(r, i) in overview.routes" :key="i">
                <td class="mono">{{ r.dst }}</td>
                <td class="mono">{{ r.gateway || '—' }}</td>
                <td class="mono">{{ r.dev }}</td>
                <td>{{ r.metric }}</td>
                <td class="mono">{{ r.table ? r.table : 'main' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="empty">暂无路由数据</div>
      </div>

      <div class="card">
        <div class="card-title">{{ relaydMode ? 'DNS 与 relayd' : 'DNS' }}</div>
        <dl class="kv">
          <dt>DNS 服务器</dt>
          <dd class="mono">{{ (overview && overview.dns || []).join(', ') || '—' }}</dd>
          <template v-if="relaydMode">
            <dt>relayd 运行</dt>
            <dd><span class="badge" :class="overview && overview.relayd && overview.relayd.active ? 'ok' : 'err'">
              {{ overview && overview.relayd && overview.relayd.active ? 'active' : 'inactive' }}
            </span></dd>
            <dt>规则 / 路由</dt>
            <dd>
              <span class="badge" :class="overview && overview.relayd && overview.relayd.rules_ok ? 'ok' : 'err'">规则 {{ overview && overview.relayd && overview.relayd.rules_ok ? '正常' : '异常' }}</span>
              <span class="badge" :class="overview && overview.relayd && overview.relayd.route_ok ? 'ok' : 'err'" style="margin-left:6px">路由 {{ overview && overview.relayd && overview.relayd.route_ok ? '正常' : '异常' }}</span>
            </dd>
          </template>
        </dl>
      </div>
    </div>

    <!-- 额外静态 IP -->
    <div class="card" data-extra-card>
      <div class="card-title">{{ mgmtInterface }} 额外静态 IP（CIDR）</div>
      <div class="hint" style="margin-bottom:12px">
        每行一个，或用逗号分隔；格式如 <span class="mono">192.168.1.250/24</span>。最多 4 个；不能与当前管理 IP（<span class="mono">{{ mgmtIp || mgmtCidr || '—' }}</span>）重复，也不能重复填写同一地址。提交后同样进入两阶段待确认。
      </div>
      <textarea v-model="extraText" data-extra-input rows="3" placeholder="192.168.1.250/24"></textarea>
      <div class="btn-row" style="margin-top:12px">
        <button class="btn btn-primary" @click="saveExtra" :disabled="busy || extraSaving || !!pending">
          {{ extraSaving ? '提交中…' : '保存额外 IP（待确认）' }}
        </button>
        <span class="hint">当前：{{ (overview && overview.extra_addresses || []).join(', ') || '无' }}</span>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onBeforeUnmount } from 'vue'
import { networkApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const loading = ref(false)
const scanning = ref(false)
const busy = ref(false)
const extraSaving = ref(false)
const mgmtSaving = ref(false)
const dhcpSaving = ref(false)
const error = ref('')
const overview = ref(null)
const wifi = ref(null)
const scanList = ref([])
const now = ref(Date.now())
const mgmtText = ref('')
const extraText = ref('')
const dhcpForm = reactive({ enabled: true, start: '', end: '' })
const SWITCH_HINT = '网络地址切换中，若当前页面失去连接请稍后尝试原/新地址'

const connectForm = reactive({ ssid: '', password: '', hidden: false, visible: false })

let timer = null

const pending = computed(() => (overview.value && overview.value.pending) || null)
const mgmtIp = computed(() => (overview.value && overview.value.management_ip) || '')
const mgmtCidr = computed(() => {
  const o = overview.value
  return (o && (o.management_cidr || (o.management_ip ? o.management_ip + '/24' : ''))) || ''
})
const mgmtInterface = computed(() => (overview.value && overview.value.management_interface) || 'br0')
const managementInterface = computed(() => mgmtInterface.value)
const mgmtLabel = computed(() => (overview.value && overview.value.management_label) || '')
const bridgeInterface = computed(() => (overview.value && overview.value.bridge_interface) || mgmtInterface.value)
const wifiInterface = computed(() => (overview.value && overview.value.wifi_interface) || '')
const showWifi = computed(() => !!wifiInterface.value)
const relaydMode = computed(() => !!(overview.value && overview.value.relayd_mode))
const dhcpServer = computed(() => Object.assign(
  { enabled: true, auto: true, active: false, interface: mgmtInterface.value, start: '', end: '', gateway: '', dns: [] },
  (overview.value && overview.value.dhcp_server) || {}
))

const pendingLabel = computed(() => {
  const a = pending.value && pending.value.action
  if (a === 'wifi') return 'WiFi'
  if (a === 'extra') return '额外静态 IP'
  if (a === 'mgmt') return '管理 IP'
  return a || '网络配置'
})
const pendingTarget = computed(() => (pending.value && pending.value.target) || '')

const remainText = computed(() => {
  if (!pending.value || !pending.value.expires_at) return ''
  const ms = new Date(pending.value.expires_at).getTime() - now.value
  if (ms <= 0) return '即将超时'
  const s = Math.floor(ms / 1000)
  return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0')
})

async function safe(p) { try { return await p } catch (e) { error.value = e.message; return null } }

function syncInputsFromOverview() {
  const o = overview.value
  if (!o) return
  mgmtText.value = o.management_cidr || (o.management_ip ? o.management_ip + '/24' : '')
  extraText.value = (o.extra_addresses || []).join('\n')
  const d = dhcpServer.value
  dhcpForm.enabled = !!d.enabled
  dhcpForm.start = d.start || ''
  dhcpForm.end = d.end || ''
}

async function loadAll(opts = {}) {
  const quiet = !!(opts && opts.quiet)
  loading.value = true
  if (!quiet) error.value = ''
  let ov = null
  try {
    ov = await networkApi.overview()
  } catch (e) {
    if (!quiet) error.value = e.message
  }
  if (ov) {
    overview.value = ov
    syncInputsFromOverview()
    if (showWifi.value) {
      try {
        wifi.value = await networkApi.wifiStatus()
      } catch (e) {
        if (!quiet) error.value = e.message
      }
    } else {
      wifi.value = null
    }
  }
  loading.value = false
}

async function doScan() {
  scanning.value = true
  try {
    const res = await networkApi.wifiScan()
    scanList.value = res.networks || []
  } catch (e) { errToast(e) } finally { scanning.value = false }
}

function pickNetwork(n) {
  connectForm.visible = true
  connectForm.ssid = n.ssid || ''
  connectForm.password = ''
  connectForm.hidden = !n.ssid
}

async function doConnect() {
  busy.value = true
  try {
    const payload = { ssid: connectForm.ssid.trim(), hidden: connectForm.hidden }
    if (connectForm.password) payload.password = connectForm.password
    const res = await networkApi.wifiConnect(payload)
    toast(res.message || '已应用，等待确认', 'ok')
    connectForm.visible = false
    await loadAll({ quiet: true })
  } catch (e) { errToast(e) } finally { busy.value = false }
}

function isNetworkSwitchError(e) {
  return !e || e.status === 0 || e.code === 'network'
}

async function doConfirm() {
  if (!pending.value) return
  const wasMgmt = pending.value.action === 'mgmt'
  busy.value = true
  try {
    await networkApi.confirm(pending.value.id)
    toast(wasMgmt ? '配置已保持；若当前页面连接异常请稍后重新访问面板' : '配置已保持', 'ok', wasMgmt ? 6000 : 3200)
  } catch (e) {
    // 管理 IP 切换时请求可能因地址变化/连接中断而失败：不要误报为操作失败。
    if (wasMgmt && isNetworkSwitchError(e)) {
      toast(SWITCH_HINT, 'info', 7000)
    } else {
      errToast(e)
    }
    busy.value = false
    return
  }
  try {
    await loadAll({ quiet: wasMgmt })
  } finally {
    busy.value = false
  }
}

async function doRollback() {
  const wasMgmt = pending.value && pending.value.action === 'mgmt'
  busy.value = true
  try {
    await networkApi.rollback(pending.value ? pending.value.id : null)
    toast(wasMgmt ? '已请求回滚，地址切换中；若当前连接断开请稍后访问原管理地址' : '已回滚到备份配置', 'ok', wasMgmt ? 6000 : 3200)
  } catch (e) {
    if (wasMgmt && isNetworkSwitchError(e)) {
      toast(SWITCH_HINT, 'info', 7000)
    } else {
      errToast(e)
    }
    busy.value = false
    return
  }
  try {
    await loadAll({ quiet: wasMgmt })
  } finally {
    busy.value = false
  }
}

function parseCidrs() {
  return extraText.value
    .split(/[\n,]/)
    .map(s => s.trim())
    .filter(Boolean)
}

async function saveExtra() {
  const addresses = parseCidrs()
  extraSaving.value = true
  try {
    const res = await networkApi.setExtra(addresses)
    toast('额外 IP 已应用，等待确认', 'ok')
    await loadAll({ quiet: true })
  } catch (e) { errToast(e) } finally { extraSaving.value = false }
}

async function saveMgmt() {
  const cidr = mgmtText.value.trim()
  if (!cidr) { toast('请输入管理 IP（CIDR 或裸 IPv4）', 'err'); return }
  mgmtSaving.value = true
  try {
    const res = await networkApi.setMgmtIP(cidr)
    if (res && res.unchanged) {
      toast(res.message || '管理 IP 未变化', 'ok')
    } else {
      if (res && res.target) mgmtText.value = res.target
      toast(res.message || '管理 IP 已应用，请在倒计时内从新地址访问面板并确认保持', 'ok', 7000)
    }
    await loadAll({ quiet: true })
  } catch (e) {
    // 地址切换会断开当前连接：请求可能未收到响应，不能直接判定失败。
    if (isNetworkSwitchError(e)) {
      toast(SWITCH_HINT + '（若已提交成功，请从新地址访问并确认保持；否则等待自动回滚或回到原地址）', 'info', 9000)
    } else {
      errToast(e)
    }
  } finally { mgmtSaving.value = false }
}

async function saveDHCP() {
  dhcpSaving.value = true
  try {
    const res = await networkApi.setDHCP({
      enabled: !!dhcpForm.enabled,
      start: dhcpForm.start.trim(),
      end: dhcpForm.end.trim()
    })
    toast((res && res.message) || 'DHCP 设置已保存', 'ok')
    await loadAll({ quiet: true })
  } catch (e) { errToast(e) } finally { dhcpSaving.value = false }
}

onMounted(() => {
  loadAll()
  timer = setInterval(() => { now.value = Date.now() }, 1000)
})
onBeforeUnmount(() => clearInterval(timer))
</script>
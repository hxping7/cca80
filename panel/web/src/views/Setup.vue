<template>
  <div class="setup-page" data-setup-page>
    <div class="page-head">
      <div>
        <h1>初始化向导</h1>
        <div class="sub">首次使用只需三步：设置管理员密码（可跳过）、配置网络 / 连接 WiFi、完成并进入面板。</div>
      </div>
      <div class="btn-row">
        <button class="btn" @click="loadAll()" :disabled="loading">
          <span v-if="loading" class="spinner"></span> 刷新状态
        </button>
      </div>
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>

    <!-- 网络配置两阶段确认横幅 -->
    <div v-if="pending" class="alert warn" data-setup-pending>
      <div class="alert-title">
        ⚠ {{ pendingLabel }}配置待确认<template v-if="pendingTarget">：{{ pendingTarget }}</template> · 剩余 {{ remainText }}
      </div>
      <div v-if="pending.action === 'mgmt'">
        管理 IP 已切换到 <b class="mono">{{ pendingTarget || mgmtCidr }}</b>。请在倒计时内从<b>新地址</b>访问并登录面板，再点击「确认保持」；
        超时（180 秒）将自动回滚到原管理 IP。
      </div>
      <div v-else-if="pending.action === 'wifi'">
        WiFi 已连接并通过校验，但尚未确认。请点击「确认保持」；若超时（120 秒）未确认，系统会自动回滚到原配置。
      </div>
      <div v-else>
        网络配置已应用但尚未确认。请在倒计时内确认当前管理链路仍可访问后点击「确认保持」，否则超时自动回滚。
      </div>
      <div class="btn-row" style="margin-top:10px">
        <button class="btn btn-primary" data-setup-confirm @click="doConfirm" :disabled="busy">确认保持</button>
        <button class="btn btn-danger" data-setup-rollback @click="doRollback" :disabled="busy">立即回滚</button>
      </div>
    </div>

    <!-- 步骤指示 -->
    <div class="setup-steps" role="list">
      <button type="button" class="setup-step" :class="{ active: step === 1, done: step > 1 }" data-setup-step-tab="1" @click="goStep(1)">
        <span class="setup-step-num">{{ step > 1 ? '✓' : '1' }}</span>
        <span class="setup-step-text"><b>管理员密码</b><small>可跳过，保持默认密码</small></span>
      </button>
      <span class="setup-step-line" :class="{ done: step > 1 }"></span>
      <button type="button" class="setup-step" :class="{ active: step === 2, done: step > 2 }" data-setup-step-tab="2" @click="goStep(2)">
        <span class="setup-step-num">{{ step > 2 ? '✓' : '2' }}</span>
        <span class="setup-step-text">
          <b>{{ wifiRequired ? '连接 WiFi' : '网络配置' }}</b>
          <small>{{ wifiRequired ? '管理地址、DHCP 与上游 WiFi' : '管理地址与 DHCP' }}</small>
        </span>
      </button>
      <span class="setup-step-line" :class="{ done: step > 2 }"></span>
      <button type="button" class="setup-step" :class="{ active: step === 3, done: canFinishWifi && step === 3 }" data-setup-step-tab="3" @click="goStep(3)">
        <span class="setup-step-num">3</span>
        <span class="setup-step-text"><b>完成</b><small>确认并进入面板</small></span>
      </button>
    </div>

    <div v-if="loading && !setup" class="loading"><span class="spinner"></span> 正在读取初始化状态…</div>

    <!-- 步骤 1：管理员密码 -->
    <section v-if="step === 1" class="card" data-setup-step="password">
      <div class="card-title">设置管理员密码</div>
      <div class="alert info">
        当前账号为 <b>admin</b>，默认密码为 <b class="mono">cca80-admin</b>。可以直接跳过保持默认密码，也可以在这里立即修改。
      </div>
      <form @submit.prevent="savePassword" style="max-width:560px">
        <div class="form-group">
          <label>当前密码</label>
          <input v-model="pwd.old" data-setup-pwd-old type="password" autocomplete="current-password" placeholder="默认 cca80-admin" required />
        </div>
        <div class="form-row">
          <div class="form-group">
            <label>新密码（≥ 6 位）</label>
            <input v-model="pwd.next" data-setup-pwd-new type="password" autocomplete="new-password" minlength="6" required />
          </div>
          <div class="form-group">
            <label>确认新密码</label>
            <input v-model="pwd.confirm" data-setup-pwd-confirm type="password" autocomplete="new-password" minlength="6" required />
          </div>
        </div>
        <div class="btn-row" style="margin-top:8px">
          <button class="btn btn-primary" data-setup-pwd-save type="submit" :disabled="busy">保存新密码并继续</button>
          <button class="btn" data-setup-pwd-skip type="button" @click="goStep(2)" :disabled="busy">跳过，稍后修改</button>
        </div>
      </form>
    </section>

    <!-- 步骤 2：网络配置 + WiFi -->
    <template v-if="step === 2">
      <div data-setup-step="wifi">
        <!-- 管理地址与 DHCP（对所有 profile 可用；修改管理 IP 为两阶段待确认） -->
        <div class="card" data-setup-network-card style="margin-bottom:16px">
          <div class="card-title">
            管理地址与 DHCP
            <span class="badge muted">{{ profileLabel }}</span>
          </div>
          <div class="hint" style="margin-bottom:12px">
            管理接口：<b class="mono">{{ mgmtInterface }}</b>；当前管理地址：
            <b class="mono">{{ mgmtCidr || mgmtIp || '—' }}</b>。
            可改为静态 IP（如 <span class="mono">192.168.10.253/24</span> 或裸 IPv4 <span class="mono">192.168.10.253</span>）；
            修改后进入 180 秒待确认，需从新地址访问并点击「确认保持」，否则自动回滚。
          </div>
          <div class="form-row">
            <div class="form-group" style="max-width:360px">
              <label>管理 IP（CIDR 或裸 IPv4）</label>
              <input v-model="netForm.mgmt" data-setup-mgmt-input placeholder="192.168.1.253/24" autocomplete="off" />
            </div>
          </div>
          <div class="btn-row" style="margin-top:8px">
            <button class="btn btn-primary" data-setup-mgmt-save @click="saveMgmt" :disabled="busy || netBusy || !!pending">
              {{ netBusy === 'mgmt' ? '提交中…' : '保存管理 IP（待确认）' }}
            </button>
            <span class="hint">当前：<span class="mono">{{ mgmtCidr || '—' }}</span></span>
          </div>

          <hr style="border:0;border-top:1px solid var(--border);margin:16px 0" />

          <div class="form-row">
            <div class="form-group" style="max-width:220px">
              <label>管理面 DHCP 服务</label>
              <label class="inline-check" style="margin-top:8px">
                <input type="checkbox" v-model="netForm.dhcpEnabled" data-setup-dhcp-enabled /> 启用 DHCP 服务器
              </label>
            </div>
            <div class="form-group">
              <label>地址池起始</label>
              <input v-model="netForm.dhcpStart" data-setup-dhcp-start placeholder="192.168.1.200" autocomplete="off" />
            </div>
            <div class="form-group">
              <label>地址池结束</label>
              <input v-model="netForm.dhcpEnd" data-setup-dhcp-end placeholder="192.168.1.240" autocomplete="off" />
            </div>
          </div>
          <div class="btn-row" style="margin-top:8px">
            <button class="btn btn-primary" data-setup-dhcp-save @click="saveDHCP" :disabled="busy || netBusy || !!pending">
              {{ netBusy === 'dhcp' ? '保存中…' : '保存 DHCP 设置' }}
            </button>
            <span class="hint">
              状态：
              <span class="badge" :class="dhcpActive ? 'ok' : 'muted'">{{ dhcpActive ? '运行中' : '已停止' }}</span>
              <template v-if="dhcpServer.auto">（自动模式：向导完成或 WiFi 配置后自动停止，之后可由上游 DHCP 接管；可随时在此显式开启/关闭）</template>
              <template v-else>（显式模式：已关闭时不会自动启动；开启后保持常驻，不受 WiFi/向导状态影响）</template>
            </span>
          </div>
          <div class="hint" style="margin-top:8px">
            DHCP 网关自动使用管理地址（{{ mgmtIp || '—' }}）；地址池必须与管理地址同网段且不能包含网关。
          </div>
        </div>

        <div v-if="wifiSupported" class="grid-2">
          <div class="card">
            <div class="card-title">
              WiFi 状态（{{ wifiInterface }}）
              <span class="badge" :class="wifiConnected ? 'ok' : (wifiConfigured ? 'warn' : 'muted')">
                {{ wifiConnected ? '已连接' : (wifiConfigured ? '已配置但未连接' : '未配置') }}
              </span>
            </div>
            <dl class="kv">
              <dt>当前 SSID</dt><dd>{{ currentSsid || '—' }}</dd>
              <dt>{{ wifiInterface }} IP 地址</dt><dd class="mono">{{ currentWifiIp || '—' }}</dd>
              <dt>管理地址</dt><dd class="mono">{{ mgmtCidr || mgmtIp || '—' }}</dd>
              <dt>网口 DHCP</dt>
              <dd>
                <span class="badge" :class="setup && setup.setup_dhcp_active ? 'info' : 'muted'">
                  {{ setup && setup.setup_dhcp_active ? '运行中' : '已关闭' }}
                  <template v-if="dhcpRangeText">（{{ dhcpRangeText }}）</template>
                </span>
              </dd>
              <dt v-if="relaydMode">relayd 业务转发</dt>
              <dd v-if="relaydMode">
                <span class="badge" :class="setup && setup.relayd_active ? 'ok' : 'muted'">
                  {{ setup && setup.relayd_active ? '运行中' : '未运行' }}
                </span>
              </dd>
            </dl>
            <div v-if="wifiRequired && !wifiConfigured" class="hint" style="margin-top:12px">
              当前处于首启向导模式：电脑接网口（{{ bridgeInterface }} 对应 LAN）可自动获得
              <span class="mono">{{ dhcpRangeText || '首启 DHCP 地址池' }}</span> 的临时地址，
              直接打开 <span class="mono">http://{{ mgmtIp || '192.168.1.253' }}/</span> 即可完成配置。
              <template v-if="relaydMode">配置并确认 WiFi 后，网口客户端将由上游路由器经 relayd 下发地址。</template>
            </div>
            <div v-else class="hint" style="margin-top:12px">
              WiFi 已配置，可在此重新连接新的 WiFi；提交后仍需在倒计时内点击「确认保持」。
            </div>
          </div>

          <div class="card">
            <div class="card-title">
              连接 WiFi
              <button class="btn btn-sm" @click="doScan" :disabled="scanning || busy" data-setup-scan>
                {{ scanning ? '扫描中…' : '扫描周边 WiFi' }}
              </button>
            </div>
            <form @submit.prevent="doConnect" data-setup-wifi-form>
              <div class="form-group">
                <label>SSID</label>
                <input v-model="form.ssid" data-setup-ssid maxlength="32" placeholder="从扫描结果选择，或手动输入隐藏 WiFi" required />
              </div>
              <div class="form-group">
                <label>密码（开放网络留空）</label>
                <input v-model="form.password" data-setup-password type="password" autocomplete="off" placeholder="8–63 位" />
              </div>
              <div class="btn-row">
                <label class="inline-check"><input type="checkbox" v-model="form.hidden" /> 隐藏网络</label>
                <button class="btn btn-primary" data-setup-connect type="submit" :disabled="busy || connecting || !!pending">
                  {{ connecting ? '正在连接并验证…' : '连接并验证 WiFi' }}
                </button>
              </div>
              <div v-if="connecting" class="hint">
                正在应用 netplan、等待 {{ wifiInterface }} 获取地址<template v-if="relaydMode">并启动 relayd</template>，约 10–30 秒，请保持当前页面打开…
              </div>
              <div v-else class="hint">
                提交后会先尝试连接并校验；成功后出现上方待确认横幅，请在倒计时内点击「确认保持」，超时自动回滚。
              </div>
            </form>

            <div v-if="scanList.length" class="table-wrap" style="margin-top:12px">
              <table class="table">
                <thead><tr><th>SSID</th><th>信号</th><th>加密</th><th></th></tr></thead>
                <tbody>
                  <tr v-for="n in scanList" :key="n.bssid + n.ssid">
                    <td>{{ n.ssid || '(隐藏网络)' }}</td>
                    <td>{{ n.signal_dbm != null ? n.signal_dbm + ' dBm' : '—' }}</td>
                    <td>{{ n.security || '开放' }}</td>
                    <td>
                      <button class="btn btn-sm" type="button" @click="pickNetwork(n)" :disabled="busy || connecting || !!pending">选择</button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <div v-else class="empty">点击「扫描周边 WiFi」列出可用网络</div>
          </div>
        </div>
        <div v-else class="alert info">
          当前设备 profile（{{ profileLabel }}）未启用 WiFi，无需配置无线网络；请确认上方管理地址与 DHCP 后继续完成向导。
        </div>
      </div>

      <div class="setup-foot btn-row">
        <button class="btn" @click="goStep(1)" :disabled="busy || connecting">上一步：管理员密码</button>
        <button class="btn btn-primary" data-setup-next @click="goStep(3)" :disabled="busy || connecting || !!pending || !canFinishWifi" :title="nextButtonTitle">
          下一步：完成
        </button>
        <button class="btn" data-setup-skip @click="skipWizard" :disabled="busy || connecting || !!pending">暂时跳过向导，直接进入面板</button>
      </div>
    </template>

    <!-- 步骤 3：完成 -->
    <section v-if="step === 3" class="card" data-setup-step="done">
      <div class="card-title">初始化完成</div>
      <div v-if="!canFinishWifi" class="alert warn">
        {{ wifiRequired ? '尚未检测到已连接的 WiFi。请返回上一步完成 WiFi 连接并点击「确认保持」，或使用「暂时跳过向导」。' : '请先确认当前没有待确认的网络变更。' }}
      </div>
      <dl class="kv">
        <dt v-if="wifiSupported">WiFi 配置</dt>
        <dd v-if="wifiSupported"><span class="badge" :class="wifiConfigured ? 'ok' : (wifiRequired ? 'warn' : 'muted')">{{ wifiConfigured ? '已配置' : (wifiRequired ? '未配置' : '未使用（可选）') }}</span></dd>
        <template v-if="wifiSupported && wifiConfigured">
          <dt>当前 SSID</dt><dd>{{ currentSsid || '—' }}</dd>
          <dt>{{ wifiInterface }} IP 地址</dt><dd class="mono">{{ currentWifiIp || '—' }}</dd>
        </template>
        <dt>管理地址</dt><dd class="mono">{{ mgmtCidr || mgmtIp || '—' }}</dd>
        <dt>DHCP 服务</dt>
        <dd>
          <span class="badge" :class="setup && setup.setup_dhcp_active ? 'info' : 'muted'">
            {{ setup && setup.setup_dhcp_active ? '运行中' : '已关闭' }}
            <template v-if="dhcpRangeText">（{{ dhcpRangeText }}）</template>
          </span>
        </dd>
        <template v-if="relaydMode">
          <dt>relayd 业务转发</dt>
          <dd>
            <span class="badge" :class="setup && setup.relayd_active ? 'ok' : 'muted'">
              {{ setup && setup.relayd_active ? '运行中' : '未运行' }}
            </span>
          </dd>
        </template>
      </dl>
      <div class="alert info" style="margin-top:14px">
        完成向导后，面板管理地址保持 <span class="mono">{{ mgmtCidr || mgmtIp || '—' }}</span>。
        <template v-if="relaydMode">
          接在 LAN（桥接口 <span class="mono">{{ bridgeInterface }}</span>）的电脑将由上游路由器经 relayd 下发地址；
        </template>
        后续可在「网络与 WiFi」页修改管理 IP、DHCP 范围与开关、额外静态 IP，或重新配置 WiFi。
      </div>
      <div class="btn-row">
        <button class="btn btn-primary" data-setup-finish @click="finish" :disabled="busy || finishing || !canFinishWifi">
          {{ finishing ? '正在完成…' : '完成并进入面板' }}
        </button>
        <button class="btn" @click="goStep(2)" :disabled="busy || finishing">返回{{ wifiRequired ? ' WiFi 设置' : '网络设置' }}</button>
        <button class="btn" @click="loadAll()" :disabled="loading">重新检查状态</button>
        <button class="btn" data-setup-skip @click="skipWizard" :disabled="busy || finishing">暂时跳过向导</button>
      </div>
    </section>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { setupApi, networkApi } from '../api.js'
import { changePassword } from '../state/auth.js'
import { toast, errToast } from '../utils/toast.js'

const router = useRouter()

const loading = ref(false)
const error = ref('')
const setup = ref(null)
const overview = ref(null)
const wifi = ref(null)
const scanList = ref([])
const scanning = ref(false)
const busy = ref(false)
const connecting = ref(false)
const finishing = ref(false)
const netBusy = ref('')
const step = ref(1)
const stepTouched = ref(false)
const initialized = ref(false)
const now = ref(Date.now())

const form = reactive({ ssid: '', password: '', hidden: false })
const pwd = reactive({ old: '', next: '', confirm: '' })
const netForm = reactive({ mgmt: '', dhcpEnabled: true, dhcpStart: '', dhcpEnd: '' })

let clockTimer = null
let pollTimer = null

const SWITCH_HINT = '管理地址切换中，若当前页面失去连接请稍后尝试原/新地址'

const pending = computed(() => (overview.value && overview.value.pending) || null)
const pendingTarget = computed(() => (pending.value && pending.value.target) || form.ssid || '')
const pendingLabel = computed(() => {
  const a = pending.value && pending.value.action
  if (a === 'wifi') return 'WiFi '
  if (a === 'mgmt') return '管理 IP '
  if (a === 'extra') return '额外静态 IP '
  return '网络'
})
const remainText = computed(() => {
  if (!pending.value || !pending.value.expires_at) return ''
  const ms = new Date(pending.value.expires_at).getTime() - now.value
  if (ms <= 0) return '即将超时'
  const s = Math.floor(ms / 1000)
  return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0')
})
const wifiRequired = computed(() => (setup.value ? setup.value.wifi_required !== false : true))
const wifiConfigured = computed(() => !!(setup.value && setup.value.wifi_configured))
const wifiConnected = computed(() => !!(setup.value && setup.value.wifi_connected) || !!(wifi.value && wifi.value.connected))
const canFinishWifi = computed(() => !wifiRequired.value || (wifiConfigured.value && wifiConnected.value))
const wifiSupported = computed(() => !!(overview.value && overview.value.wifi_interface) || !!wifiRequired.value || !!wifiConfigured.value)
const relaydMode = computed(() => !!(setup.value && setup.value.relayd_mode) || !!(overview.value && overview.value.relayd_mode))
const profileLabel = computed(() => (setup.value && setup.value.profile_display_name) || (overview.value && overview.value.profile_name) || (setup.value && setup.value.profile_id) || '未知设备')
const wifiInterface = computed(() => (overview.value && overview.value.wifi_interface) || (wifi.value && wifi.value.interface) || 'wlan0')
const mgmtInterface = computed(() => (setup.value && setup.value.management_interface) || (overview.value && overview.value.management_interface) || 'br0')
const bridgeInterface = computed(() => (overview.value && overview.value.bridge_interface) || mgmtInterface.value)
const currentSsid = computed(() => (setup.value && setup.value.ssid) || (wifi.value && wifi.value.ssid) || '')
const currentWifiIp = computed(() => (wifi.value && wifi.value.ip) || (setup.value && setup.value.wifi_ip) || '')
const mgmtIp = computed(() => (setup.value && setup.value.management_ip) || (overview.value && overview.value.management_ip) || '')
const mgmtCidr = computed(() => (setup.value && setup.value.management_cidr) || (overview.value && overview.value.management_cidr) || '')
const dhcpServer = computed(() => {
  const s = (setup.value && setup.value.dhcp_server) || (overview.value && overview.value.dhcp_server) || {}
  return Object.assign({ enabled: true, auto: true, active: false, start: '', end: '', gateway: '' }, s)
})
const dhcpActive = computed(() => !!(setup.value && setup.value.setup_dhcp_active) || !!dhcpServer.value.active)
const dhcpRangeText = computed(() => {
  const d = dhcpServer.value
  if (d.start && d.end) return d.start + ' – ' + d.end
  return ''
})
const nextButtonTitle = computed(() => {
  if (pending.value) return '请先确认或回滚当前待确认的网络变更'
  if (canFinishWifi.value) return wifiRequired.value ? 'WiFi 已连接并确认，可进入完成页' : '网络配置已就绪，可进入完成页'
  return '请先完成 WiFi 连接并点击「确认保持」'
})

function syncNetworkInputs() {
  if (pending.value) return
  const cidr = mgmtCidr.value
  if (cidr) netForm.mgmt = cidr
  const d = dhcpServer.value
  netForm.dhcpEnabled = !!d.enabled
  if (d.start) netForm.dhcpStart = d.start
  if (d.end) netForm.dhcpEnd = d.end
}

async function loadAll(opts = {}) {
  const quiet = !!(opts && opts.quiet)
  if (!quiet) loading.value = true
  if (!quiet) error.value = ''
  try {
    const [st, ov] = await Promise.all([setupApi.status(), networkApi.overview()])
    if (st) setup.value = st
    if (ov) overview.value = ov
    syncNetworkInputs()
    // 首屏步骤只由 setup/overview 决定；不要等下方较慢的 wifiStatus 返回后再初始化，
    // 否则用户已点“跳过”进入第 2 步后，迟到的 wifiStatus 会把步骤重置回第 1 步。
    if (!initialized.value && setup.value) {
      initialized.value = true
      const p = (overview.value && overview.value.pending) || null
      // 若用户在状态返回前已经点了“跳过/下一步”，保留用户选择，不被迟到的初始化覆盖。
      if (!stepTouched.value) step.value = p ? 2 : (setup.value.wifi_configured ? 2 : 1)
    }
  } catch (e) {
    if (!quiet) error.value = e.message
  }
  if (wifiSupported.value) {
    try {
      wifi.value = await networkApi.wifiStatus()
    } catch (e) {
      if (!quiet && !error.value) error.value = e.message
    }
  }
  if (!quiet) loading.value = false
}

function goStep(n) {
  stepTouched.value = true
  if (n === 3 && !canFinishWifi.value) {
    toast(wifiRequired.value ? '请先完成 WiFi 连接并确认保持' : '请先确认当前没有待确认的网络变更', 'warn')
    return
  }
  step.value = n
}

function isNetworkSwitchError(e) {
  return !e || e.status === 0 || e.code === 'network'
}

async function saveMgmt() {
  const cidr = netForm.mgmt.trim()
  if (!cidr) { toast('请输入管理 IP（CIDR 或裸 IPv4）', 'err'); return }
  netBusy.value = 'mgmt'
  try {
    const res = await networkApi.setMgmtIP(cidr)
    if (res && res.unchanged) {
      toast(res.message || '管理 IP 未变化', 'ok')
    } else {
      if (res && res.target) netForm.mgmt = res.target
      toast(res.message || '管理 IP 已应用，请在倒计时内从新地址访问并确认保持', 'ok', 7000)
    }
    await loadAll({ quiet: true })
  } catch (e) {
    if (isNetworkSwitchError(e)) {
      toast(SWITCH_HINT + '（若已提交成功，请从新地址访问并确认保持；否则等待自动回滚或回到原地址）', 'info', 9000)
    } else {
      errToast(e)
    }
  } finally { netBusy.value = '' }
}

async function saveDHCP() {
  netBusy.value = 'dhcp'
  try {
    const res = await networkApi.setDHCP({
      enabled: !!netForm.dhcpEnabled,
      start: netForm.dhcpStart.trim(),
      end: netForm.dhcpEnd.trim()
    })
    toast((res && res.message) || 'DHCP 设置已保存', 'ok')
    await loadAll({ quiet: true })
  } catch (e) {
    errToast(e)
  } finally { netBusy.value = '' }
}

async function doScan() {
  scanning.value = true
  try {
    const res = await networkApi.wifiScan()
    scanList.value = res.networks || []
  } catch (e) {
    errToast(e)
  } finally {
    scanning.value = false
  }
}

function pickNetwork(n) {
  form.ssid = n.ssid || ''
  form.password = ''
  form.hidden = false
}

async function doConnect() {
  const ssid = form.ssid.trim()
  if (!ssid) {
    toast('请输入或选择 WiFi SSID', 'err')
    return
  }
  if (form.password && (form.password.length < 8 || form.password.length > 63)) {
    toast('WiFi 密码长度需为 8–63 位（开放网络请留空）', 'err')
    return
  }
  connecting.value = true
  busy.value = true
  try {
    const payload = { ssid, hidden: !!form.hidden }
    if (form.password) payload.password = form.password
    const res = await networkApi.wifiConnect(payload)
    toast(res.message || 'WiFi 已应用并验证，请在倒计时内确认保持', 'ok', 4000)
    await loadAll({ quiet: true })
  } catch (e) {
    errToast(e)
    await loadAll({ quiet: true })
  } finally {
    connecting.value = false
    busy.value = false
  }
}

async function doConfirm() {
  if (!pending.value) return
  const action = pending.value.action
  const wasMgmt = action === 'mgmt'
  busy.value = true
  try {
    await networkApi.confirm(pending.value.id)
    toast(action === 'wifi' ? 'WiFi 配置已保持' : (wasMgmt ? '管理 IP 配置已保持' : '网络配置已保持'), 'ok', wasMgmt ? 6000 : 3200)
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
  if (canFinishWifi.value) step.value = 3
}

async function doRollback() {
  if (!pending.value) return
  const action = pending.value.action
  const wasMgmt = action === 'mgmt'
  busy.value = true
  try {
    await networkApi.rollback(pending.value.id)
    toast(wasMgmt ? '已请求回滚，地址切换中；若当前连接断开请稍后访问原管理地址' : '已回滚到原配置', 'ok', wasMgmt ? 6000 : 3200)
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

async function savePassword() {
  if (!pwd.old || !pwd.next) {
    toast('请填写当前密码与新密码', 'err')
    return
  }
  if (pwd.next.length < 6) {
    toast('新密码长度不能少于 6 位', 'err')
    return
  }
  if (pwd.next !== pwd.confirm) {
    toast('两次输入的新密码不一致', 'err')
    return
  }
  busy.value = true
  try {
    await changePassword(pwd.old, pwd.next)
    toast('管理员密码已更新', 'ok')
    pwd.old = ''
    pwd.next = ''
    pwd.confirm = ''
    stepTouched.value = true
    step.value = 2
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = false
  }
}

async function finish() {
  if (!canFinishWifi.value) {
    toast(wifiRequired.value ? '请先完成 WiFi 连接并确认保持' : '请先确认当前没有待确认的网络变更', 'warn')
    return
  }
  finishing.value = true
  busy.value = true
  try {
    await setupApi.complete()
    toast('初始化完成，正在进入面板', 'ok')
    router.push('/')
  } catch (e) {
    errToast(e)
    finishing.value = false
    busy.value = false
  }
}

async function skipWizard() {
  if (pending.value) {
    toast('请先确认或回滚当前的网络配置', 'warn')
    return
  }
  busy.value = true
  try {
    await setupApi.complete()
    toast('已跳过初始化向导，可随时在「系统设置 → 初始化向导」重新打开', 'ok', 3600)
    router.push('/')
  } catch (e) {
    errToast(e)
    busy.value = false
  }
}

onMounted(() => {
  loadAll()
  clockTimer = setInterval(() => { now.value = Date.now() }, 1000)
  // 待确认期间每 3 秒静默刷新一次，倒计时超时自动回滚后页面自动恢复未配置状态。
  pollTimer = setInterval(() => {
    if (pending.value && !busy.value && !connecting.value) loadAll({ quiet: true })
  }, 3000)
})

onBeforeUnmount(() => {
  clearInterval(clockTimer)
  clearInterval(pollTimer)
})
</script>

<style scoped>
.setup-steps {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}
.setup-step {
  display: flex;
  align-items: center;
  gap: 10px;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 10px 14px;
  color: var(--text-dim);
  cursor: pointer;
  flex: 1 1 190px;
  text-align: left;
  font-family: inherit;
  transition: border-color .15s, background .15s;
}
.setup-step:hover { border-color: #33466b; }
.setup-step.active { border-color: var(--accent-2); background: var(--card-2); color: var(--text); }
.setup-step.done .setup-step-num { background: var(--ok); color: #052e23; }
.setup-step-num {
  width: 30px;
  height: 30px;
  border-radius: 50%;
  background: var(--bg-2);
  border: 1px solid var(--border);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 700;
  color: var(--text);
  flex: 0 0 auto;
}
.setup-step.active .setup-step-num { background: var(--accent-2); border-color: var(--accent-2); color: #04211d; }
.setup-step-text { display: flex; flex-direction: column; min-width: 0; }
.setup-step-text b { font-size: 13.5px; color: var(--text); }
.setup-step-text small { font-size: 11.5px; color: var(--text-faint); margin-top: 1px; }
.setup-step-line { flex: 0 1 28px; height: 2px; background: var(--border); border-radius: 2px; }
.setup-step-line.done { background: var(--ok); }
.setup-foot {
  margin-top: 16px;
  padding: 12px 14px;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
@media (max-width: 700px) {
  .setup-steps { flex-direction: column; align-items: stretch; }
  .setup-step-line { display: none; }
  .setup-step { flex-basis: auto; width: 100%; }
  .setup-foot .btn { width: 100%; }
}
</style>
<template>
  <div class="setup-page" data-setup-page>
    <div class="page-head">
      <div>
        <h1>初始化向导</h1>
        <div class="sub">首次使用只需三步：设置管理员密码（可跳过）、连接 WiFi、完成并进入面板。</div>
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
        ⚠ WiFi 配置待确认<template v-if="pendingTarget">：{{ pendingTarget }}</template> · 剩余 {{ remainText }}
      </div>
      <div>
        WiFi 已连接并通过校验，但尚未确认。请点击「确认保持」；若超时（120 秒）未确认，系统会自动回滚到原配置并恢复网口的首启 DHCP。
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
        <span class="setup-step-text"><b>连接 WiFi</b><small>扫描并连接上游 WiFi</small></span>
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

    <!-- 步骤 2：WiFi -->
    <template v-if="step === 2">
      <div class="grid-2" data-setup-step="wifi">
        <div class="card">
          <div class="card-title">
            WiFi 状态（wlan0）
            <span class="badge" :class="wifiConnected ? 'ok' : (wifiConfigured ? 'warn' : 'muted')">
              {{ wifiConnected ? '已连接' : (wifiConfigured ? '已配置但未连接' : '未配置') }}
            </span>
          </div>
          <dl class="kv">
            <dt>当前 SSID</dt><dd>{{ currentSsid || '—' }}</dd>
            <dt>wlan0 IP 地址</dt><dd class="mono">{{ currentWifiIp || '—' }}</dd>
            <dt>管理地址</dt><dd class="mono">{{ mgmtCidr || mgmtIp || '—' }}</dd>
            <dt>网口临时 DHCP</dt>
            <dd>
              <span class="badge" :class="setup && setup.setup_dhcp_active ? 'info' : 'muted'">
                {{ setup && setup.setup_dhcp_active ? '运行中（192.168.1.200-240）' : '已关闭' }}
              </span>
            </dd>
            <dt>relayd 业务转发</dt>
            <dd>
              <span class="badge" :class="setup && setup.relayd_active ? 'ok' : 'muted'">
                {{ setup && setup.relayd_active ? '运行中' : '未运行' }}
              </span>
            </dd>
          </dl>
          <div v-if="!wifiConfigured" class="hint" style="margin-top:12px">
            当前处于首启向导模式：电脑接网口（eth0）会自动获得 <span class="mono">192.168.1.200-240</span> 的临时地址，
            直接打开 <span class="mono">http://{{ mgmtIp || '192.168.1.253' }}/</span> 即可完成配置。配置并确认 WiFi 后，
            网口客户端将由上游路由器经 relayd 下发地址，临时 DHCP 自动关闭。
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
              正在应用 netplan、等待 wlan0 获取地址并启动 relayd，约 10–30 秒，请保持当前页面打开…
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

      <div class="setup-foot btn-row">
        <button class="btn" @click="goStep(1)" :disabled="busy || connecting">上一步：管理员密码</button>
        <button class="btn btn-primary" data-setup-next @click="goStep(3)" :disabled="busy || connecting || !!pending || !canFinishWifi" title="连接 WiFi 并确认保持后可进入完成页">
          下一步：完成
        </button>
        <button class="btn" data-setup-skip @click="skipWizard" :disabled="busy || connecting || !!pending">暂时跳过向导，直接进入面板</button>
      </div>
    </template>

    <!-- 步骤 3：完成 -->
    <section v-if="step === 3" class="card" data-setup-step="done">
      <div class="card-title">初始化完成</div>
      <div v-if="!canFinishWifi" class="alert warn">
        尚未检测到已连接的 WiFi。请返回上一步完成 WiFi 连接并点击「确认保持」，或使用「暂时跳过向导」。
      </div>
      <dl class="kv">
        <dt>WiFi 配置</dt>
        <dd><span class="badge" :class="wifiConfigured ? 'ok' : 'warn'">{{ wifiConfigured ? '已配置' : '未配置' }}</span></dd>
        <dt>当前 SSID</dt><dd>{{ currentSsid || '—' }}</dd>
        <dt>wlan0 IP 地址</dt><dd class="mono">{{ currentWifiIp || '—' }}</dd>
        <dt>管理地址</dt><dd class="mono">{{ mgmtCidr || mgmtIp || '—' }}</dd>
        <dt>网口临时 DHCP</dt>
        <dd>
          <span class="badge" :class="setup && setup.setup_dhcp_active ? 'info' : 'muted'">
            {{ setup && setup.setup_dhcp_active ? '运行中（首启向导模式）' : '已关闭（由上游 DHCP 接管）' }}
          </span>
        </dd>
        <dt>relayd 业务转发</dt>
        <dd>
          <span class="badge" :class="setup && setup.relayd_active ? 'ok' : 'muted'">
            {{ setup && setup.relayd_active ? '运行中' : '未运行' }}
          </span>
        </dd>
      </dl>
      <div class="alert info" style="margin-top:14px">
        完成向导后，接在 eth0 的电脑会从上游路由器经 relayd 获取 <span class="mono">192.168.1.0/24</span> 地址；
        面板管理地址保持 <span class="mono">{{ mgmtCidr || mgmtIp || '192.168.1.253/24' }}</span>。
        后续可在「网络与 WiFi」页修改管理 IP、额外静态 IP，或重新配置 WiFi。
      </div>
      <div class="btn-row">
        <button class="btn btn-primary" data-setup-finish @click="finish" :disabled="busy || finishing || !canFinishWifi">
          {{ finishing ? '正在完成…' : '完成并进入面板' }}
        </button>
        <button class="btn" @click="goStep(2)" :disabled="busy || finishing">返回 WiFi 设置</button>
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
const step = ref(1)
const stepTouched = ref(false)
const initialized = ref(false)
const now = ref(Date.now())

const form = reactive({ ssid: '', password: '', hidden: false })
const pwd = reactive({ old: '', next: '', confirm: '' })

let clockTimer = null
let pollTimer = null

const pending = computed(() => (overview.value && overview.value.pending) || null)
const pendingTarget = computed(() => (pending.value && pending.value.target) || form.ssid || '')
const remainText = computed(() => {
  if (!pending.value || !pending.value.expires_at) return ''
  const ms = new Date(pending.value.expires_at).getTime() - now.value
  if (ms <= 0) return '即将超时'
  const s = Math.floor(ms / 1000)
  return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0')
})
const wifiConfigured = computed(() => !!(setup.value && setup.value.wifi_configured))
const wifiConnected = computed(() => !!(setup.value && setup.value.wifi_connected) || !!(wifi.value && wifi.value.connected))
const canFinishWifi = computed(() => wifiConfigured.value && wifiConnected.value)
const currentSsid = computed(() => (setup.value && setup.value.ssid) || (wifi.value && wifi.value.ssid) || '')
const currentWifiIp = computed(() => (wifi.value && wifi.value.ip) || (setup.value && setup.value.wifi_ip) || '')
const mgmtIp = computed(() => (setup.value && setup.value.management_ip) || (overview.value && overview.value.management_ip) || '')
const mgmtCidr = computed(() => (setup.value && setup.value.management_cidr) || (overview.value && overview.value.management_cidr) || '')

async function loadAll(opts = {}) {
  const quiet = !!(opts && opts.quiet)
  if (!quiet) loading.value = true
  if (!quiet) error.value = ''
  try {
    const [st, ov] = await Promise.all([setupApi.status(), networkApi.overview()])
    if (st) setup.value = st
    if (ov) overview.value = ov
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
  try {
    wifi.value = await networkApi.wifiStatus()
  } catch (e) {
    if (!quiet && !error.value) error.value = e.message
  }
  if (!quiet) loading.value = false
}

function goStep(n) {
  stepTouched.value = true
  if (n === 3 && !canFinishWifi.value) {
    toast('请先完成 WiFi 连接并确认保持', 'warn')
    return
  }
  step.value = n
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
  busy.value = true
  try {
    await networkApi.confirm(pending.value.id)
    toast('WiFi 配置已保持', 'ok')
  } catch (e) {
    errToast(e)
    busy.value = false
    return
  }
  try {
    await loadAll({ quiet: true })
  } finally {
    busy.value = false
  }
  if (canFinishWifi.value) step.value = 3
}

async function doRollback() {
  if (!pending.value) return
  busy.value = true
  try {
    await networkApi.rollback(pending.value.id)
    toast('已回滚到原配置，网口首启 DHCP 已恢复', 'ok')
  } catch (e) {
    errToast(e)
    busy.value = false
    return
  }
  try {
    await loadAll({ quiet: true })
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
    toast('请先完成 WiFi 连接并确认保持', 'warn')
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
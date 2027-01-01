<template>
  <div class="ota-page" data-ota-page>
    <div class="page-head">
      <div>
        <h1>固件升级（OTA）</h1>
        <div class="sub">选择升级包并点击「升级」，系统会自动完成上传、校验、重启写入和恢复，升级完成后自动重启，等待重新登录即可。</div>
      </div>
      <div class="btn-row">
        <button class="btn" data-ota-refresh @click="loadStatus()" :disabled="loading || running">
          <span v-if="loading" class="spinner"></span> 刷新状态
        </button>
      </div>
    </div>

    <div v-if="error" class="alert err" data-ota-error>
      <div class="alert-title">{{ errorTitle }}</div>{{ error }}
    </div>

    <div v-if="status && status.pending_armed && !running" class="alert warn" data-ota-armed>
      <div class="alert-title">⏳ 升级已排队，设备正在等待重启执行</div>
      <div>
        升级标记已写入；设备重启后会自动完成写入并再次重启，随后进入登录页。
        如果设备长时间没有自动重启，请断电重新上电一次。
      </div>
    </div>

    <div v-if="status && status.last_restore && !running" class="alert" :class="status.last_restore.status === 'ok' ? 'info' : 'warn'" data-ota-restore-result>
      <div class="alert-title">{{ restoreTitle(status.last_restore) }}</div>
      <div>{{ restoreDetail(status.last_restore) }}</div>
    </div>

    <!-- 升级进度：上传 / 校验 / 重启 / 写入，全程无需用户操作 -->
    <section v-if="running" class="card ota-progress-card" data-ota-progress>
      <div class="card-title">
        升级进度
        <span class="badge ok" data-ota-stage-badge>{{ stageLabel }}</span>
      </div>
      <div class="ota-progress-bar" :class="{ 'ota-progress-indeterminate': indeterminate }" data-ota-progress-bar>
        <div class="ota-progress-fill" :style="indeterminate ? {} : { width: progressPct + '%' }"></div>
      </div>
      <div class="ota-stage-text" data-ota-stage-text>{{ stageText }}</div>
      <div v-if="stageHint" class="hint" data-ota-stage-hint>{{ stageHint }}</div>
      <div class="hint" style="margin-top:8px">
        升级期间无需任何操作，请保持设备供电并保持当前页面打开；升级完成后会自动重启并跳转到登录页。
      </div>
    </section>

    <!-- 一键升级入口 -->
    <section v-if="!running && stage !== 'done'" class="card ota-upload-card">
      <div class="card-title">选择升级包</div>
      <div v-if="status && !status.supported" class="alert warn" data-ota-unsupported>
        <div class="alert-title">当前系统未启用 OTA 写入支持</div>
        <div>
          缺少 initramfs OTA 钩子（/etc/firerouter/ota/initrd-ready 或 /boot/uInitrd 不存在）。请先通过烧录方式升级到支持 OTA 的新镜像，之后即可在网页内升级。
        </div>
      </div>
      <div class="form-group">
        <label>
          固件包（支持整盘 <span class="mono">.img.gz</span> / 仅 rootfs <span class="mono">.rootfs.img.gz</span> /
          仅 kernel <span class="mono">.kernel.tar.gz</span> / 仅 bootloader <span class="mono">.boot.img.gz</span>，
          最大 {{ maxUploadLabel }}）
        </label>
        <input
          ref="fileInput"
          type="file"
          accept=".gz,.img.gz,.rootfs.img.gz,.kernel.tar.gz,.boot.img.gz,application/gzip"
          data-ota-file
          :disabled="!canUpgrade || running"
          @change="onSelectFile"
        />
      </div>
      <div v-if="selectedFile" class="ota-selected" data-ota-selected>
        <div><b>已选择：</b>{{ selectedFile.name }}</div>
        <div class="hint">大小：{{ formatBytes(selectedFile.size) }} · 类型：{{ selectedKindLabel }}</div>
      </div>
      <div class="btn-row">
        <button
          class="btn btn-primary ota-start-btn"
          data-ota-upgrade
          :disabled="!selectedFile || !canUpgrade || running"
          @click="startUpgrade"
        >
          {{ stage === 'error' ? '重新升级' : '升级' }}
        </button>
      </div>
      <div class="hint ota-note">
        点击「升级」后无需其他操作：系统会自动上传并校验固件包、写入升级标记并重启，在升级模式中完成系统写入与配置/数据恢复，随后自动重启进入新系统；完成后页面会自动跳转到登录页。
        整盘/rootfs 升级会保留用户配置和用户数据（独立数据分区）；整个过程约 2–5 分钟，期间请保持供电，切勿断电或关闭页面。
      </div>
    </section>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRouter, onBeforeRouteLeave } from 'vue-router'
import { otaApi } from '../api.js'
import { logout } from '../state/auth.js'
import { toast, errToast } from '../utils/toast.js'

const router = useRouter()

const KIND_META = {
  full: {
    label: '完整镜像（U-Boot/SPL + MBR + rootfs）',
    short: '整盘镜像升级',
    overwritesRootfs: true,
  },
  rootfs: {
    label: '仅 rootfs 分区（p1，保留 U-Boot/SPL 与 MBR）',
    short: '仅 rootfs 升级',
    overwritesRootfs: true,
  },
  kernel: {
    label: '仅 kernel（内核 + DTB + initrd + 模块）',
    short: '仅 kernel 升级',
    overwritesRootfs: false,
  },
  boot: {
    label: '仅 bootloader（U-Boot/SPL raw 区）',
    short: '仅 bootloader 升级',
    overwritesRootfs: false,
  },
}

function kindFromName(name) {
  const n = String(name || '').toLowerCase()
  if (n.endsWith('.rootfs.img.gz')) return 'rootfs'
  if (n.endsWith('.kernel.tar.gz')) return 'kernel'
  if (n.endsWith('.boot.img.gz')) return 'boot'
  if (n.endsWith('.img.gz')) return 'full'
  return ''
}
function metaFor(kind) {
  return KIND_META[kind] || KIND_META.full
}

const status = ref(null)
const loading = ref(false)
const error = ref('')
const errorTitle = ref('加载失败')

const fileInput = ref(null)
const selectedFile = ref(null)

// 阶段：idle / uploading / validating / arming / rebooting / writing / done / error
const stage = ref('idle')
const uploadPct = ref(0)
const validatePct = ref(0)
const validateBytes = ref(0)
const validateTotal = ref(0)
const validateElapsedMs = ref(0)
const upgradingKind = ref('full')
const beforeRestoreKey = ref('')

let currentXhr = null
let progressTimer = null
let progressSeq = 0
let progressPolling = false
let pollTimer = null
let monitorBusy = false
let sawOffline = false
let monitorStartedAt = 0

const running = computed(() => ['uploading', 'validating', 'arming', 'rebooting', 'writing'].includes(stage.value))
const canUpgrade = computed(() => !!status.value && status.value.supported && !status.value.pending_armed)
const selectedKindLabel = computed(() => selectedFile.value ? metaFor(kindFromName(selectedFile.value.name)).short : '—')
const maxUploadLabel = computed(() => formatBytes(status.value ? status.value.max_upload_bytes : 1536 * 1024 * 1024))
const indeterminate = computed(() => ['arming', 'rebooting', 'writing'].includes(stage.value))
const progressPct = computed(() => {
  if (stage.value === 'uploading') return uploadPct.value
  if (stage.value === 'validating') return validatePct.value
  return 100
})
const stageLabel = computed(() => {
  switch (stage.value) {
    case 'uploading': return '上传中 ' + uploadPct.value + '%'
    case 'validating': return '校验中 ' + validatePct.value + '%'
    case 'arming': return '准备升级'
    case 'rebooting': return '重启中'
    case 'writing': return '写入中'
    case 'done': return '已完成'
    default: return ''
  }
})
const stageText = computed(() => {
  switch (stage.value) {
    case 'uploading': return '正在上传升级包 ' + uploadPct.value + '%'
    case 'validating': return '正在校验升级包 ' + validatePct.value + '%'
    case 'arming': return '校验通过，正在准备升级并写入升级标记…'
    case 'rebooting': return '升级准备完成，系统正在重启进入升级模式…'
    case 'writing': return '设备正在写入新系统并恢复配置与数据，请保持供电…'
    default: return ''
  }
})
const validateEtaText = computed(() => {
  if (stage.value !== 'validating') return ''
  if (!validateElapsedMs.value || validateBytes.value <= 0 || validateTotal.value <= validateBytes.value) return ''
  const rate = validateBytes.value / (validateElapsedMs.value / 1000)
  if (!isFinite(rate) || rate <= 0) return ''
  const sec = Math.ceil((validateTotal.value - validateBytes.value) / rate)
  if (sec <= 1) return '不到 1 秒'
  if (sec < 60) return sec + ' 秒'
  return Math.floor(sec / 60) + ' 分 ' + (sec % 60) + ' 秒'
})
const stageHint = computed(() => {
  const kindMeta = metaFor(upgradingKind.value)
  switch (stage.value) {
    case 'uploading':
      if (uploadPct.value >= 99) return '压缩包上传完成，等待板端开始解压校验…'
      return '上传完成后会自动校验并继续升级，无需其他操作。'
    case 'validating': {
      let s = ''
      if (validateTotal.value > 0) {
        s += '已读取 ' + formatBytes(validateBytes.value) + ' / ' + formatBytes(validateTotal.value)
      }
      if (validateEtaText.value) s += (s ? ' · ' : '') + '预计还需 ' + validateEtaText.value
      else if (!s) s = '整盘/rootfs 大包在 A80 上约需 5–10 分钟'
      return s + ' · 校验完成后将自动重启升级，请保持页面打开。'
    }
    case 'arming':
      return '正在板端重新校验暂存包并写入升级标记（约 1–2 分钟），随后会自动重启。'
    case 'rebooting':
      return '设备即将离线并进入升级模式，请耐心等待。'
    case 'writing':
      return '设备已离线进入升级流程（' + kindMeta.short + '），预计 2–5 分钟；完成后会自动重启并跳转到登录页。'
    default:
      return ''
  }
})

function formatBytes(n) {
  if (n == null || n < 0 || !isFinite(Number(n))) return '—'
  const v = Number(n)
  if (v < 1024) return v + ' B'
  if (v < 1024 * 1024) return (v / 1024).toFixed(1) + ' KiB'
  if (v < 1024 * 1024 * 1024) return (v / (1024 * 1024)).toFixed(1) + ' MiB'
  return (v / (1024 * 1024 * 1024)).toFixed(2) + ' GiB'
}

function formatTime(s) {
  if (!s) return '—'
  const d = new Date(s)
  return isNaN(d.getTime()) ? s : d.toLocaleString()
}

function restoreKey(r) {
  if (!r) return ''
  return [r.time || '', r.status || '', r.mode || '', r.kernel_release || '', String(r.restored_files || 0), r.data_preserved ? '1' : '0'].join('|')
}

function restoreTitle(r) {
  const mode = r.mode || 'full'
  if (r.status === 'ok') {
    if (mode === 'kernel') return '✅ 上次升级：内核已更新' + (r.kernel_release ? '（' + r.kernel_release + '）' : '')
    if (mode === 'boot') return '✅ 上次升级：bootloader 已更新'
    if (mode === 'rootfs') return r.data_preserved ? '✅ 上次升级：rootfs 已更新，用户配置与数据已保留' : '✅ 上次升级：rootfs 已更新，用户配置已保留'
    return r.data_preserved ? '✅ 上次升级：用户配置与数据已无损保留' : '✅ 上次升级：用户配置已保留'
  }
  if (mode === 'kernel') return '⚠ 上次升级：内核更新失败（已回滚旧内核）'
  if (mode === 'boot') return '⚠ 上次升级：bootloader 更新失败（已尝试保留旧 bootloader）'
  return '⚠ 上次升级：用户配置恢复失败'
}

function restoreDetail(r) {
  const mode = r.mode || 'full'
  const t = formatTime(r.time)
  if (r.status === 'ok') {
    if (mode === 'kernel') {
      return '已应用内核/DTB/initrd/模块' + (r.kernel_release ? ' ' + r.kernel_release : '') + '；rootfs 其余文件与用户配置未改动，无需恢复配置。时间：' + t
    }
    if (mode === 'boot') {
      return '已更新 raw bootloader 区域（sector 16..8191），MBR 分区表、rootfs 与用户配置均未改动。时间：' + t
    }
    const prefix = mode === 'rootfs' ? '新 rootfs 已写入，并' : ''
    const dataNote = r.data_preserved
      ? '；共享文件、站点附件、音乐音频、备份、代理运行数据已无损保留在独立数据分区 ' + (r.data_mount || '/mnt/firerouter-data') + ' 并自动挂回原路径'
      : ''
    return prefix + '已从升级前系统恢复 ' + r.restored_files + ' 项配置（WiFi/管理 IP/面板账号/SSH/共享/IoT/代理/蓝牙/站点与音乐设置等）' + dataNote + '。恢复时间：' + t
  }
  if (mode === 'kernel' || mode === 'boot') {
    return '旧系统/旧内核/旧 bootloader 已保留，设备按原系统启动；失败原因：' + (r.error || '未知错误') + '。时间：' + t
  }
  return '新系统已按默认配置启动；恢复错误：' + (r.error || '未知错误') + '。时间：' + t
}

async function loadStatus(opts = {}) {
  const quiet = !!(opts && opts.quiet)
  if (!quiet) {
    loading.value = true
    if (!error.value) errorTitle.value = '加载失败'
  }
  try {
    const st = await otaApi.status()
    status.value = st
  } catch (e) {
    if (!quiet && !running.value) {
      errorTitle.value = '加载失败'
      error.value = e.message
    }
  } finally {
    if (!quiet) loading.value = false
  }
}

function onSelectFile(ev) {
  const f = (ev.target.files && ev.target.files[0]) || null
  if (!f) {
    selectedFile.value = null
    return
  }
  if (!kindFromName(f.name)) {
    toast('仅支持 .img.gz / .rootfs.img.gz / .kernel.tar.gz / .boot.img.gz 升级包', 'err')
    selectedFile.value = null
    if (fileInput.value) fileInput.value.value = ''
    return
  }
  if (status.value && f.size > status.value.max_upload_bytes) {
    toast('升级包超过大小上限（' + formatBytes(status.value.max_upload_bytes) + '）', 'err')
    selectedFile.value = null
    if (fileInput.value) fileInput.value.value = ''
    return
  }
  error.value = ''
  selectedFile.value = f
}

function resetUploadProgress() {
  uploadPct.value = 0
  validatePct.value = 0
  validateBytes.value = 0
  validateTotal.value = 0
  validateElapsedMs.value = 0
}

function stopUploadProgressPoll() {
  progressSeq++
  if (progressTimer) {
    clearInterval(progressTimer)
    progressTimer = null
  }
  progressPolling = false
}

async function pollUploadProgress(seq) {
  if (progressPolling) return
  progressPolling = true
  try {
    const p = await otaApi.uploadProgress()
    if (seq !== progressSeq || !p) return
    if (p.phase === 'validating' || p.phase === 'finishing' || p.phase === 'done') {
      if (stage.value === 'uploading' || stage.value === 'validating') stage.value = 'validating'
      validateBytes.value = Number(p.bytes) || 0
      validateTotal.value = Number(p.total) || 0
      validateElapsedMs.value = Number(p.elapsed_ms) || 0
      validatePct.value = p.phase === 'done' ? 100 : Math.max(0, Math.min(100, Number(p.percent) || 0))
    }
  } catch (_) {
    // 轮询失败不打断上传；XHR 请求会返回真实错误
  } finally {
    progressPolling = false
  }
}

function startUploadProgressPoll(seq) {
  if (progressTimer) return
  progressTimer = setInterval(() => {
    if (seq === progressSeq) pollUploadProgress(seq)
  }, 1000)
  pollUploadProgress(seq)
}

async function startUpgrade() {
  if (!selectedFile.value || running.value) {
    toast('请先选择升级包文件', 'warn')
    return
  }
  if (!status.value || !status.value.supported) {
    toast('当前系统未启用 OTA 写入支持', 'err')
    return
  }
  if (status.value.pending_armed) {
    toast('已有待执行的升级标记，请等待设备重启执行', 'warn')
    return
  }
  const kind = kindFromName(selectedFile.value.name)
  if (!kind) {
    toast('仅支持 .img.gz / .rootfs.img.gz / .kernel.tar.gz / .boot.img.gz 升级包', 'err')
    return
  }
  const before = status.value.last_restore
  beforeRestoreKey.value = restoreKey(before)
  upgradingKind.value = kind
  error.value = ''
  errorTitle.value = '升级失败'
  stopUploadProgressPoll()
  resetUploadProgress()
  const seq = ++progressSeq
  stage.value = 'uploading'

  let staged = null
  try {
    const res = await otaApi.upload(
      selectedFile.value,
      '',
      (p) => {
        uploadPct.value = p
        if (p >= 99) startUploadProgressPoll(seq)
      },
      (xhr) => { currentXhr = xhr }
    )
    stopUploadProgressPoll()
    staged = res && res.staged
    if (!staged || !staged.sha256 || !staged.img_sha256) {
      throw new Error('上传响应缺少暂存固件信息，请重试')
    }
    upgradingKind.value = staged.kind || kind
    // 上传与校验已通过：自动写入升级标记并触发重启，无需用户再次确认。
    stage.value = 'arming'
    await otaApi.flash(staged.sha256, staged.img_sha256)
    selectedFile.value = null
    if (fileInput.value) fileInput.value.value = ''
    stage.value = 'rebooting'
    startMonitor()
  } catch (e) {
    stopUploadProgressPoll()
    if (e && e.code === 'aborted') toast('已取消上传', 'warn')
    else errToast(e)
    errorTitle.value = '升级失败'
    error.value = (e && e.message) || '升级失败，请重试'
    stage.value = 'error'
  } finally {
    currentXhr = null
  }
}

function stopMonitor() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  monitorBusy = false
}

function startMonitor() {
  stopMonitor()
  sawOffline = false
  monitorStartedAt = Date.now()
  pollTimer = setInterval(monitorTick, 2000)
  monitorTick()
}

function setLoginNotice() {
  try {
    sessionStorage.setItem('firerouter_login_notice', '固件升级完成，设备已重新上线，请重新登录。')
  } catch (_) {}
}

async function finishSuccess() {
  stopMonitor()
  stage.value = 'done'
  setLoginNotice()
  await logout()
  router.replace('/login')
}

async function monitorTick() {
  if (monitorBusy || !running.value) return
  if (stage.value !== 'rebooting' && stage.value !== 'writing') return
  monitorBusy = true
  try {
    let st
    try {
      st = await otaApi.status()
    } catch (e) {
      if (e && e.status === 401) {
        // 新系统会话失效：页面会由全局 401 处理跳转登录，这里补上完成提示。
        setLoginNotice()
        stopMonitor()
        stage.value = 'done'
        return
      }
      // 重启/写入期间连接失败属于预期，标记已进入离线写入阶段并继续等待。
      sawOffline = true
      if (stage.value === 'rebooting' || stage.value === 'writing') stage.value = 'writing'
      return
    }
    if (!sawOffline) {
      // 仍是重启前旧系统：等待它真正离线。
      if (Date.now() - monitorStartedAt > 45000) {
        if (restoreKey(st && st.last_restore) !== beforeRestoreKey.value && st && !st.pending_armed) {
          await finishSuccess()
          return
        }
        errorTitle.value = '升级失败'
        error.value = '设备未按预期进入升级重启，请检查设备状态后重试。'
        stage.value = 'error'
        stopMonitor()
      }
      return
    }
    // 设备重新上线：核对是否产生了新的升级结果。
    const newResult = st && st.last_restore && restoreKey(st.last_restore) !== beforeRestoreKey.value
    if (newResult && !st.pending_armed) {
      await finishSuccess()
      return
    }
    errorTitle.value = '升级失败'
    error.value = '设备已重新上线，但未检测到本次升级完成结果；请查看设备状态后重新升级。'
    stage.value = 'error'
    stopMonitor()
    status.value = st
  } finally {
    monitorBusy = false
  }
}

function beforeUnloadHandler(e) {
  if (running.value) {
    e.preventDefault()
    e.returnValue = ''
  }
}

onBeforeRouteLeave(() => {
  if (running.value) {
    toast('固件升级进行中，请等待完成后再离开此页面', 'warn')
    return false
  }
  return true
})

onMounted(() => {
  loadStatus()
  window.addEventListener('beforeunload', beforeUnloadHandler)
})

onBeforeUnmount(() => {
  stopMonitor()
  stopUploadProgressPoll()
  if (currentXhr) {
    try { currentXhr.abort() } catch (_) {}
  }
  window.removeEventListener('beforeunload', beforeUnloadHandler)
})
</script>

<style scoped>
.ota-progress-card { margin-top: 16px; }
.ota-progress-bar {
  height: 10px;
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: 6px;
  overflow: hidden;
  margin-top: 6px;
}
.ota-progress-fill {
  height: 100%;
  background: var(--accent-2);
  transition: width .2s ease;
}
.ota-progress-indeterminate .ota-progress-fill {
  width: 38%;
  transition: none;
  animation: ota-indeterminate 1.2s ease-in-out infinite;
}
@keyframes ota-indeterminate {
  0% { transform: translateX(-120%); }
  100% { transform: translateX(320%); }
}
.ota-stage-text {
  margin-top: 12px;
  font-weight: 600;
  line-height: 1.6;
}
.ota-upload-card { margin-top: 16px; }
.ota-selected {
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 8px 10px;
  margin-bottom: 12px;
  word-break: break-all;
}
.ota-start-btn {
  min-width: 132px;
  min-height: 40px;
  font-weight: 600;
}
.ota-note { margin-top: 12px; line-height: 1.7; }
@media (max-width: 760px) {
  .ota-start-btn { width: 100%; }
}
</style>

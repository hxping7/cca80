<template>
  <div class="ota-page" data-ota-page>
    <div class="page-head">
      <div>
        <h1>固件升级（OTA）</h1>
        <div class="sub">上传 .img.gz 固件包 → 校验镜像 → 写入 eMMC 并重启，无需拆机或串口。</div>
      </div>
      <div class="btn-row">
        <button class="btn" data-ota-refresh @click="loadStatus()" :disabled="loading || uploading || flashing || rebooting">
          <span v-if="loading" class="spinner"></span> 刷新状态
        </button>
      </div>
    </div>

    <div v-if="error" class="alert err" data-ota-error>
      <div class="alert-title">加载失败</div>{{ error }}
    </div>

    <div v-if="rebooting" class="alert warn" data-ota-rebooting>
      <div class="alert-title">⏳ 正在重启并写入固件…</div>
      <div>
        升级标记已写入。系统重启后会由 initramfs 校验并写入 eMMC，写入期间<b>严禁断电或拔卡</b>。
        完成后会自动重启进入新系统，面板会暂时失联；页面正在等待设备重新上线…
      </div>
    </div>
    <div v-if="reconnected" class="alert info" data-ota-reconnected>
      <div class="alert-title">面板已重新连接</div>
      设备已完成重启并重新上线。请确认系统状态正常；若长时间无法启动，需通过 FEL/串口重新烧录固件。
    </div>
    <div v-if="status && status.last_restore" class="alert" :class="status.last_restore.status === 'ok' ? 'info' : 'warn'" data-ota-restore-result>
      <div class="alert-title">{{ status.last_restore.status === 'ok' ? '✅ 上次升级：用户配置已保留' : '⚠ 上次升级：用户配置恢复失败' }}</div>
      <div v-if="status.last_restore.status === 'ok'">
        已从升级前系统恢复 {{ status.last_restore.restored_files }} 项配置（WiFi/管理 IP/面板账号/SSH/共享/IoT/代理/蓝牙/站点与音乐设置等）。恢复时间：{{ formatTime(status.last_restore.time) }}
      </div>
      <div v-else>
        新系统已按默认配置启动；恢复错误：{{ status.last_restore.error || '未知错误' }}。时间：{{ formatTime(status.last_restore.time) }}
      </div>
    </div>

    <div v-if="status && status.pending_armed" class="alert warn" data-ota-armed>
      <div class="alert-title">⚠ 已写入待执行标记：下次重启将写入 eMMC</div>
      <div>
        重启后系统不会挂载当前根文件系统，而是由 initramfs 将已上传的固件写入整个 eMMC 并再次重启。
        如不想升级，请在重启前点击「解除写入标记」。
      </div>
      <div class="btn-row" style="margin-top:10px">
        <button class="btn btn-danger" data-ota-disarm @click="doDisarm" :disabled="busy || flashing">
          {{ busy ? '处理中…' : '解除写入标记' }}
        </button>
      </div>
    </div>

    <div v-if="status && !status.supported" class="alert warn" data-ota-unsupported>
      <div class="alert-title">当前系统未启用 OTA 写入支持</div>
      <div>
        缺少 initramfs OTA 钩子（/etc/cca80-ota/initrd-ready 或 /boot/uInitrd 不存在）。请先通过烧录方式升级到支持 OTA 的新镜像，之后即可在网页内升级。
      </div>
    </div>

    <div class="grid-2 ota-top">
      <!-- 系统与支持状态 -->
      <section class="card">
        <div class="card-title">
          设备状态
          <span v-if="status" class="badge" :class="status.supported ? 'ok' : 'warn'" data-ota-supported>
            {{ status.supported ? '支持 OTA' : '未启用 OTA' }}
          </span>
        </div>
        <dl class="kv">
          <dt>系统版本</dt><dd>{{ (sys && sys.os) || '—' }}</dd>
          <dt>内核</dt><dd class="mono">{{ (sys && sys.kernel) || '—' }}</dd>
          <dt>面板版本</dt><dd class="mono">{{ (sys && sys.panel && sys.panel.version) || '—' }}</dd>
          <dt>eMMC 容量</dt><dd>{{ formatBytes(status && status.disk_bytes) }}</dd>
          <dt>暂存区可用空间</dt><dd data-ota-free>{{ formatBytes(status && status.free_bytes) }}</dd>
          <dt>待写入标记</dt>
          <dd>
            <span class="badge" :class="status && status.pending_armed ? 'warn' : 'muted'">
              {{ status && status.pending_armed ? '已写入（待重启执行）' : '未写入' }}
            </span>
          </dd>
        </dl>
        <div class="hint" style="margin-top:12px">
          上传的固件暂存在板载 eMMC 的 <span class="mono">/var/lib/cca80-ota/</span>，上传完成后立即校验，重启后才真正写入。
        </div>
      </section>

      <!-- 上传固件 -->
      <section class="card">
        <div class="card-title">第一步：上传固件包</div>
        <div class="alert warn ota-risk">
          <b>单分区升级（无 A/B 回滚）：</b>写入过程会覆盖整个 eMMC，期间断电或镜像异常可能导致无法启动，需要 FEL/串口重新烧录。升级会自动备份并恢复用户配置（WiFi/管理 IP/面板账号/SSH/共享/IoT/代理/NatHub/蓝牙/站点与音乐设置等）；<b>共享目录文件、站点附件、音乐音频等数据文件不会保留</b>。请确认固件来源可靠并保持供电稳定。
        </div>
        <div class="form-group">
          <label>固件文件（仅支持 <span class="mono">.img.gz</span>，最大 {{ status ? Math.floor(status.max_upload_bytes / 1073741824) : 1.5 }} GiB）</label>
          <input
            ref="fileInput"
            type="file"
            accept=".gz,.img.gz,application/gzip"
            data-ota-file
            :disabled="uploading || flashing || rebooting || !canUpload"
            @change="onSelectFile"
          />
        </div>
        <div v-if="selectedFile" class="ota-selected" data-ota-selected>
          <div><b>已选择：</b>{{ selectedFile.name }}</div>
          <div class="hint">大小：{{ formatBytes(selectedFile.size) }}</div>
        </div>
        <div class="form-group">
          <label>期望的 sha256（可选；填了会与上传文件比对）</label>
          <input
            v-model.trim="expectedSha"
            data-ota-expected-sha
            class="mono"
            maxlength="64"
            placeholder="64 位十六进制，用于校验上传完整性"
            :disabled="uploading || flashing || rebooting || !canUpload"
          />
        </div>
        <div class="btn-row">
          <button
            class="btn btn-primary"
            data-ota-upload
            :disabled="!selectedFile || uploading || flashing || rebooting || !canUpload"
            @click="startUpload"
          >
            {{ uploading ? '正在上传并校验…' : '上传并校验固件' }}
          </button>
          <button v-if="uploading" class="btn" data-ota-cancel-upload @click="cancelUpload">取消上传</button>
          <span v-if="uploadPhase" class="hint" data-ota-upload-phase>{{ uploadPhase }}</span>
        </div>
        <div v-if="uploading || uploadPct > 0" class="ota-progress-wrap" data-ota-progress>
          <div class="ota-progress-bar"><div class="ota-progress-fill" :style="{ width: uploadPct + '%' }"></div></div>
          <div class="hint">{{ uploadPct }}% · 压缩包上传完成后还需在板端解压校验镜像（约 1–2 分钟）</div>
        </div>
        <div class="hint" style="margin-top:8px">
          可用 <span class="mono">gzip -1 -c firmware.img &gt; firmware.img.gz</span> 压缩镜像；上传过程中请保持当前页面打开。
        </div>
      </section>
    </div>

    <!-- 已上传固件 + 写入 -->
    <section v-if="status && status.staged" class="card ota-staged" data-ota-staged>
      <div class="card-title">
        第二步：已上传固件（校验通过）
        <span class="badge ok">就绪</span>
      </div>
      <dl class="kv">
        <dt>文件名</dt><dd>{{ status.staged.filename }}</dd>
        <dt>压缩包大小</dt><dd>{{ formatBytes(status.staged.size) }}</dd>
        <dt>压缩包 sha256</dt><dd class="mono ota-sha" data-ota-staged-sha>{{ status.staged.sha256 }}</dd>
        <dt>解压后镜像大小</dt><dd>{{ formatBytes(status.staged.img_size) }}</dd>
        <dt>镜像 sha256</dt><dd class="mono ota-sha">{{ status.staged.img_sha256 }}</dd>
        <dt>上传时间</dt><dd>{{ formatTime(status.staged.uploaded_at) }}</dd>
      </dl>
      <div class="alert info" style="margin-top:12px">
        点击「写入 eMMC 并重启」后：系统会先把当前用户配置快照到内存，写入升级标记并在约 1–2 秒后重启；initramfs 把固件流式写入 eMMC 后，再挂载新系统并把配置恢复进去，最后自动重启。
        全程约 2–5 分钟，<b>期间严禁断电</b>。
      </div>
      <div class="btn-row">
        <button
          class="btn btn-danger"
          data-ota-flash
          :disabled="busy || flashing || rebooting || uploading || !status.supported || status.pending_armed"
          @click="openFlash"
        >
          写入 eMMC 并重启…
        </button>
        <button
          class="btn"
          data-ota-delete
          :disabled="busy || flashing || rebooting || uploading || status.pending_armed"
          @click="doDelete"
        >
          删除已上传固件
        </button>
      </div>
    </section>
    <section v-else class="card ota-empty">
      <div class="card-title">第二步：写入 eMMC</div>
      <div class="empty">尚未上传固件。上传并通过校验后，可在这里确认并写入 eMMC。</div>
    </section>

    <!-- 二次确认弹窗 -->
    <div v-if="modalOpen" class="modal-mask" @click.self="closeFlash" data-ota-modal>
      <div class="modal ota-modal">
        <h3>确认写入 eMMC 并重启？</h3>
        <div class="alert warn">
          <div class="alert-title">⚠ 此操作将覆盖整个 eMMC，不可撤销</div>
          <ul class="ota-warn-list">
            <li>系统将重启进入 initramfs，把解压后的镜像写入 eMMC（单分区，无 A/B 回滚分区）。</li>
            <li>写入前会自动把当前用户配置快照到内存，写入后恢复到新系统：WiFi、管理 IP、面板账号、SSH 公钥/端口、共享配置与账号、IoT、代理、NatHub、蓝牙配对、站点与音乐设置等保留；共享文件、站点附件、音乐音频等数据文件不保留。</li>
            <li>配置保留依赖板端已安装新版 OTA initramfs（含配置快照/恢复）；从旧版本首次升级前请先部署一次新版 initramfs，否则会恢复默认配置。</li>
            <li>写入过程约 2–4 分钟，<b>严禁断电、断电重启或拔掉电源</b>；写入完成后会自动重启。</li>
            <li>重启期间面板/SSH 会断开，WiFi 不会广播；属于正常现象，请等待设备重新上线。</li>
            <li>若写入中断或镜像异常，设备可能无法启动，需要 FEL/串口重新烧录。</li>
          </ul>
        </div>
        <dl class="kv">
          <dt>固件包</dt><dd>{{ status && status.staged && status.staged.filename }}</dd>
          <dt>压缩包 sha256</dt><dd class="mono ota-sha">{{ status && status.staged && status.staged.sha256 }}</dd>
        </dl>
        <div class="form-group" style="margin-top:12px">
          <label>请输入 <b class="mono">UPGRADE</b> 以确认写入</label>
          <input
            v-model="confirmText"
            data-ota-confirm-input
            class="mono"
            placeholder="UPGRADE"
            autocomplete="off"
            :disabled="flashing"
            @keyup.enter="doFlash"
          />
        </div>
        <div class="modal-actions">
          <button type="button" class="btn" data-ota-confirm-cancel @click="closeFlash" :disabled="flashing">取消</button>
          <button
            type="button"
            class="btn btn-danger"
            data-ota-confirm-ok
            :disabled="flashing || confirmText.trim() !== 'UPGRADE'"
            @click="doFlash"
          >
            {{ flashing ? '正在写入升级标记…' : '确认写入并重启' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { otaApi, systemApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const status = ref(null)
const sys = ref(null)
const loading = ref(false)
const error = ref('')

const fileInput = ref(null)
const selectedFile = ref(null)
const expectedSha = ref('')
const uploading = ref(false)
const uploadPct = ref(0)
const uploadPhase = ref('')

const busy = ref(false)
const modalOpen = ref(false)
const confirmText = ref('')
const flashing = ref(false)
const rebooting = ref(false)
const reconnected = ref(false)

let currentXhr = null
let pollTimer = null

const canUpload = computed(() => !!status.value && status.value.supported && !status.value.pending_armed)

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

async function loadStatus(opts = {}) {
  const quiet = !!(opts && opts.quiet)
  if (!quiet) {
    loading.value = true
    error.value = ''
  }
  let st = null
  let sysErr = null
  try {
    st = await otaApi.status()
    status.value = st
    if (rebooting.value) {
      // 设备重新上线：退出等待状态并停止轮询。
      rebooting.value = false
      flashing.value = false
      reconnected.value = true
      stopPoll()
      toast('设备已重新上线，请确认升级结果', 'ok', 4500)
    }
  } catch (e) {
    if (!quiet) error.value = e.message
    if (rebooting.value) return // 重启期间连接失败属于预期，继续轮询
  }
  if (!quiet) {
    try {
      sys.value = await systemApi.status()
    } catch (e) {
      sysErr = e
    }
    if (sysErr && !error.value && !status.value) error.value = sysErr.message
  }
  if (!quiet) loading.value = false
}

function onSelectFile(ev) {
  const f = (ev.target.files && ev.target.files[0]) || null
  if (!f) {
    selectedFile.value = null
    return
  }
  if (!/\.gz$/i.test(f.name)) {
    toast('仅支持 .img.gz 压缩固件包', 'err')
    selectedFile.value = null
    if (fileInput.value) fileInput.value.value = ''
    return
  }
  if (status.value && f.size > status.value.max_upload_bytes) {
    toast('固件包超过大小上限（' + formatBytes(status.value.max_upload_bytes) + '）', 'err')
    selectedFile.value = null
    if (fileInput.value) fileInput.value.value = ''
    return
  }
  selectedFile.value = f
}

async function startUpload() {
  if (!selectedFile.value) {
    toast('请先选择 .img.gz 固件文件', 'warn')
    return
  }
  const expected = expectedSha.value.trim().toLowerCase()
  if (expected && !/^[0-9a-f]{64}$/.test(expected)) {
    toast('期望的 sha256 需为 64 位十六进制字符串', 'err')
    return
  }
  uploading.value = true
  uploadPct.value = 0
  uploadPhase.value = '正在上传固件包…'
  try {
    await otaApi.upload(
      selectedFile.value,
      expected,
      (p) => {
        uploadPct.value = p
        if (p >= 99) uploadPhase.value = '上传完成，正在解压校验镜像（约 1–2 分钟）…'
      },
      (xhr) => { currentXhr = xhr }
    )
    toast('固件上传并校验通过，可继续写入 eMMC', 'ok', 4500)
    selectedFile.value = null
    expectedSha.value = ''
    if (fileInput.value) fileInput.value.value = ''
    uploadPhase.value = ''
    await loadStatus({ quiet: true })
  } catch (e) {
    if (e && e.code === 'aborted') toast('已取消上传', 'warn')
    else errToast(e)
    uploadPhase.value = ''
  } finally {
    uploading.value = false
    currentXhr = null
  }
}

function cancelUpload() {
  if (currentXhr) {
    try { currentXhr.abort() } catch (_) {}
  }
}

function openFlash() {
  if (!status.value || !status.value.staged) return
  confirmText.value = ''
  modalOpen.value = true
}

function closeFlash() {
  if (flashing.value) return
  modalOpen.value = false
}

async function doFlash() {
  if (!status.value || !status.value.staged) return
  if (confirmText.value.trim() !== 'UPGRADE') {
    toast('请输入 UPGRADE 确认写入', 'warn')
    return
  }
  flashing.value = true
  try {
    await otaApi.flash(status.value.staged.sha256, status.value.staged.img_sha256)
    modalOpen.value = false
    rebooting.value = true
    reconnected.value = false
    toast('升级标记已写入，系统即将重启并写入 eMMC，请勿断电', 'ok', 5000)
    startPoll()
  } catch (e) {
    errToast(e)
    flashing.value = false
  }
  // 成功后保持 flashing=true 直到重启/刷新，避免重复提交
}

async function doDisarm() {
  busy.value = true
  try {
    await otaApi.disarm()
    toast('已解除固件写入标记', 'ok')
    await loadStatus({ quiet: true })
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = false
  }
}

async function doDelete() {
  if (!window.confirm('确定删除已上传的固件？删除后需要重新上传。')) return
  busy.value = true
  try {
    await otaApi.deleteFirmware()
    toast('已删除已上传固件', 'ok')
    await loadStatus({ quiet: true })
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = false
  }
}

function startPoll() {
  stopPoll()
  pollTimer = setInterval(() => {
    if (rebooting.value) loadStatus({ quiet: true })
  }, 5000)
}

function stopPoll() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function beforeUnloadHandler(e) {
  if (uploading.value) {
    e.preventDefault()
    e.returnValue = ''
  }
}

onMounted(() => {
  loadStatus()
  window.addEventListener('beforeunload', beforeUnloadHandler)
})

onBeforeUnmount(() => {
  stopPoll()
  if (currentXhr) {
    try { currentXhr.abort() } catch (_) {}
  }
  window.removeEventListener('beforeunload', beforeUnloadHandler)
})
</script>

<style scoped>
.ota-top { align-items: start; }
.ota-top .card { margin-top: 0; height: 100%; box-sizing: border-box; }
.ota-risk { margin-bottom: 14px; }
.ota-selected {
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 8px 10px;
  margin-bottom: 12px;
  word-break: break-all;
}
.ota-progress-wrap { margin-top: 12px; }
.ota-progress-bar {
  height: 8px;
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: 6px;
  overflow: hidden;
}
.ota-progress-fill {
  height: 100%;
  background: var(--accent-2);
  transition: width .2s ease;
}
.ota-sha {
  font-size: 12px;
  word-break: break-all;
  line-height: 1.5;
}
.ota-staged .kv dd { word-break: break-word; }
.ota-empty { margin-top: 16px; }
.ota-modal { max-width: 620px; width: 92vw; }
.ota-warn-list { margin: 8px 0 0 18px; padding: 0; line-height: 1.75; }
@media (max-width: 760px) {
  .ota-top .card { height: auto; }
  .ota-sha { font-size: 11px; }
}
</style>
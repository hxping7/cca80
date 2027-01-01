<template>
  <div class="ota-page" data-ota-page>
    <div class="page-head">
      <div>
        <h1>固件升级（OTA）</h1>
        <div class="sub">按部件/分区升级：整盘镜像、仅 rootfs、仅 kernel、仅 bootloader（均支持网页上传与校验，无需拆机或串口）。</div>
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
      <div class="alert-title">⏳ 正在重启并执行升级…</div>
      <div>
        升级标记已写入。系统重启后会由 initramfs 校验并执行「{{ rebootingKindLabel }}」，升级期间<b>严禁断电或拔卡</b>。
        完成后会自动重启进入系统，面板会暂时失联；页面正在等待设备重新上线…
      </div>
    </div>
    <div v-if="reconnected" class="alert info" data-ota-reconnected>
      <div class="alert-title">面板已重新连接</div>
      设备已完成重启并重新上线。请确认系统状态正常；若长时间无法启动，需通过 FEL/串口重新烧录固件。
    </div>
    <div v-if="status && status.last_restore" class="alert" :class="status.last_restore.status === 'ok' ? 'info' : 'warn'" data-ota-restore-result>
      <div class="alert-title">{{ restoreTitle(status.last_restore) }}</div>
      <div>{{ restoreDetail(status.last_restore) }}</div>
    </div>

    <div v-if="status && status.pending_armed" class="alert warn" data-ota-armed>
      <div class="alert-title">⚠ 已写入待执行标记：下次重启将执行「{{ stagedKind.label }}」</div>
      <div>
        重启后系统不会挂载当前根文件系统，而是由 initramfs 按升级类型执行写入并再次重启。
        <template v-if="stagedKind.overwritesRootfs">当前模式会替换 rootfs 并自动快照/恢复用户配置；共享文件、站点附件、音乐音频等数据文件不保留。</template>
        <template v-else>当前模式不会覆盖 rootfs 与用户配置，配置与数据文件保持不变。</template>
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
          上传的升级包暂存在板载 eMMC 的 <span class="mono">/var/lib/cca80-ota/</span>，上传完成后立即校验，重启后才真正执行。
        </div>
      </section>

      <!-- 上传固件 -->
      <section class="card">
        <div class="card-title">第一步：上传升级包</div>
        <div class="alert warn ota-risk">
          <b>单分区升级（无 A/B 回滚）：</b>支持多种升级方式：整盘镜像 / 仅 rootfs / 仅 kernel / 仅 bootloader。整盘与仅 rootfs 会替换 rootfs（U-Boot/SPL：整盘模式会更新，仅 rootfs 模式保留）并自动快照/恢复用户配置；仅 kernel 与仅 bootloader 不覆盖 rootfs 与用户配置。升级期间断电或镜像异常可能导致无法启动，需要 FEL/串口重新烧录。整盘/rootfs 模式<b>不保留共享目录文件、站点附件、音乐音频等数据文件</b>；请确认固件来源可靠并保持供电稳定。
        </div>
        <div class="ota-modes">
          <div class="ota-mode-item"><b>整盘</b><span class="mono">.img.gz</span>：整个 eMMC（U-Boot/SPL + MBR + rootfs），自动保留配置</div>
          <div class="ota-mode-item"><b>仅 rootfs</b><span class="mono">.rootfs.img.gz</span>：只写 p1 分区，保留 U-Boot/SPL 与 MBR 分区表，自动保留配置</div>
          <div class="ota-mode-item"><b>仅 kernel</b><span class="mono">.kernel.tar.gz</span>：只替换内核/DTB/initrd/模块与启动链接，rootfs 配置不动</div>
          <div class="ota-mode-item"><b>仅 bootloader</b><span class="mono">.boot.img.gz</span>：只写 raw bootloader（sector 16..8191），MBR 与 rootfs 不动</div>
        </div>
        <div class="form-group">
          <label>升级包文件（支持 <span class="mono">.img.gz</span> / <span class="mono">.rootfs.img.gz</span> / <span class="mono">.kernel.tar.gz</span> / <span class="mono">.boot.img.gz</span>，最大 {{ status ? Math.floor(status.max_upload_bytes / 1073741824) : 1.5 }} GiB）</label>
          <input
            ref="fileInput"
            type="file"
            accept=".gz,.img.gz,.rootfs.img.gz,.kernel.tar.gz,.boot.img.gz,application/gzip"
            data-ota-file
            :disabled="uploading || flashing || rebooting || !canUpload"
            @change="onSelectFile"
          />
        </div>
        <div v-if="selectedFile" class="ota-selected" data-ota-selected>
          <div><b>已选择：</b>{{ selectedFile.name }}</div>
          <div class="hint">大小：{{ formatBytes(selectedFile.size) }} · 类型：{{ selectedKindLabel }}</div>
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
            {{ uploading ? '正在上传并校验…' : '上传并校验升级包' }}
          </button>
          <button v-if="uploading" class="btn" data-ota-cancel-upload @click="cancelUpload">取消上传</button>
          <span v-if="uploadPhase" class="hint" data-ota-upload-phase>{{ uploadPhase }}</span>
        </div>
        <div v-if="uploading" class="ota-progress-wrap" data-ota-progress>
          <div class="ota-progress-bar" data-ota-upload-bar>
            <div class="ota-progress-fill" :style="{ width: displayPct + '%' }"></div>
          </div>
          <div class="hint" data-ota-progress-text>{{ progressHint }}</div>
        </div>
        <div class="hint" style="margin-top:8px">
          升级包由 <span class="mono">build/build-image.sh</span> 自动生成（整盘 <span class="mono">*.img.gz</span>、rootfs <span class="mono">*.rootfs.img.gz</span>、kernel <span class="mono">*.kernel.tar.gz</span>、boot <span class="mono">*.boot.img.gz</span>）；上传及板端解压校验期间请保持当前页面打开。
        </div>
      </section>
    </div>

    <!-- 已上传固件 + 写入 -->
    <section v-if="status && status.staged" class="card ota-staged" data-ota-staged>
      <div class="card-title">
        第二步：已上传升级包（校验通过）
        <span class="badge ok">就绪</span>
        <span class="badge muted" data-ota-staged-kind>{{ stagedKind.label }}</span>
      </div>
      <dl class="kv">
        <dt>升级类型</dt><dd>{{ stagedKind.label }}</dd>
        <dt>文件名</dt><dd>{{ status.staged.filename }}</dd>
        <template v-if="status.staged.kernel_release">
          <dt>内核版本</dt><dd class="mono">{{ status.staged.kernel_release }}</dd>
        </template>
        <dt>压缩包大小</dt><dd>{{ formatBytes(status.staged.size) }}</dd>
        <dt>压缩包 sha256</dt><dd class="mono ota-sha" data-ota-staged-sha>{{ status.staged.sha256 }}</dd>
        <dt>解压后载荷大小</dt><dd>{{ formatBytes(status.staged.img_size) }}</dd>
        <dt>载荷 sha256</dt><dd class="mono ota-sha">{{ status.staged.img_sha256 }}</dd>
        <dt>上传时间</dt><dd>{{ formatTime(status.staged.uploaded_at) }}</dd>
      </dl>
      <div class="alert info" style="margin-top:12px" data-ota-flow-text>
        {{ stagedKind.flowText }}
      </div>
      <div class="btn-row">
        <button
          class="btn btn-danger"
          data-ota-flash
          :disabled="busy || flashing || rebooting || uploading || !status.supported || status.pending_armed"
          @click="openFlash"
        >
          {{ stagedKind.flashBtn }}
        </button>
        <button
          class="btn"
          data-ota-delete
          :disabled="busy || flashing || rebooting || uploading || status.pending_armed"
          @click="doDelete"
        >
          删除已上传升级包
        </button>
      </div>
    </section>
    <section v-else class="card ota-empty">
      <div class="card-title">第二步：执行升级</div>
      <div class="empty">尚未上传升级包。上传并通过校验后，可在这里确认并执行升级。</div>
    </section>

    <!-- 二次确认弹窗 -->
    <div v-if="modalOpen" class="modal-mask" @click.self="closeFlash" data-ota-modal>
      <div class="modal ota-modal">
        <h3>{{ stagedKind.modalTitle }}</h3>
        <div class="alert warn">
          <div class="alert-title">{{ stagedKind.modalHead }}</div>
          <ul class="ota-warn-list">
            <li v-for="(line, idx) in stagedKind.modalBullets" :key="idx">{{ line }}</li>
          </ul>
        </div>
        <dl class="kv">
          <dt>升级类型</dt><dd>{{ stagedKind.label }}</dd>
          <dt>升级包</dt><dd>{{ status && status.staged && status.staged.filename }}</dd>
          <template v-if="status && status.staged && status.staged.kernel_release">
            <dt>内核版本</dt><dd class="mono">{{ status.staged.kernel_release }}</dd>
          </template>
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
        <div v-if="flashing" class="ota-flash-progress" data-ota-flash-progress>
          <div class="ota-progress-bar ota-progress-indeterminate" data-ota-flash-bar>
            <div class="ota-progress-fill"></div>
          </div>
          <div class="hint" data-ota-flash-progress-text>
            正在板端重新校验暂存包 sha256 并写入升级标记… 已等待 {{ flashElapsed }} 秒
            <template v-if="isLargeStaged">（整盘/rootfs 大包在 A80 上约需 1–3 分钟，请勿关闭页面或断电）</template>
            <template v-else>（请勿关闭页面或断电）</template>
          </div>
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

const KIND_META = {
  full: {
    label: '完整镜像（U-Boot/SPL + MBR + rootfs）',
    short: '整盘镜像升级',
    overwritesRootfs: true,
    flashBtn: '写入 eMMC 并重启…',
    modalTitle: '确认写入 eMMC 并重启？',
    modalHead: '⚠ 此操作将覆盖整个 eMMC，不可撤销',
    flowText: '点击「写入 eMMC 并重启…」后：系统会先把当前用户配置快照到内存，写入升级标记并在约 1–2 秒后重启；initramfs 把固件流式写入整个 eMMC 后，再挂载新系统并把配置恢复进去，最后自动重启。全程约 2–5 分钟，期间严禁断电。',
    modalBullets: [
      '系统将重启进入 initramfs，把解压后的镜像写入整个 eMMC（单分区，无 A/B 回滚分区）。',
      '写入前会自动把当前用户配置快照到内存，写入后恢复到新系统：WiFi、管理 IP、面板账号、SSH 公钥/端口、共享配置与账号、IoT、代理、NatHub、蓝牙配对、站点与音乐设置等保留；共享文件、站点附件、音乐音频等数据文件不保留。',
      '配置保留依赖板端已安装新版 OTA initramfs（含配置快照/恢复）；从旧版本首次升级前请先部署一次新版 initramfs，否则会恢复默认配置。',
      '写入过程约 2–4 分钟，严禁断电、断电重启或拔掉电源；写入完成后会自动重启。',
      '重启期间面板/SSH 会断开，WiFi 不会广播；属于正常现象，请等待设备重新上线。',
      '若写入中断或镜像异常，设备可能无法启动，需要 FEL/串口重新烧录。',
    ],
  },
  rootfs: {
    label: '仅 rootfs 分区（p1，保留 U-Boot/SPL 与 MBR）',
    short: '仅 rootfs 升级',
    overwritesRootfs: true,
    flashBtn: '写入 rootfs 分区并重启…',
    modalTitle: '确认仅写入 rootfs 分区并重启？',
    modalHead: '⚠ 此操作仅覆盖 rootfs 分区（p1），不可撤销',
    flowText: '点击「写入 rootfs 分区并重启…」后：系统先把当前用户配置快照到内存，写入升级标记并在约 1–2 秒后重启；initramfs 仅把镜像写入 p1 rootfs 分区，不触碰 raw bootloader（U-Boot/SPL）与 MBR 分区表，再挂载新 rootfs 并把配置恢复进去，最后自动重启。全程约 2–5 分钟，期间严禁断电。',
    modalBullets: [
      '系统将重启进入 initramfs，只把 .rootfs.img.gz 解压写入 p1 rootfs 分区；raw bootloader（U-Boot/SPL）与 MBR 分区表保持不变（单分区布局，无 A/B 回滚分区）。',
      '写入前会自动把当前用户配置快照到内存，写入后恢复到新 rootfs：WiFi、管理 IP、面板账号、SSH 公钥/端口、共享配置与账号、IoT、代理、NatHub、蓝牙配对、站点与音乐设置等保留；共享文件、站点附件、音乐音频等数据文件不保留。',
      '配置保留依赖板端已安装新版 OTA initramfs（含配置快照/恢复）；从旧版本首次升级前请先部署一次新版 initramfs，否则会恢复默认配置。',
      '写入过程约 2–4 分钟，严禁断电、断电重启或拔掉电源；写入完成后会自动重启。',
      '重启期间面板/SSH 会断开，WiFi 不会广播；属于正常现象，请等待设备重新上线。',
      '若写入中断或镜像异常，设备可能无法启动，需要 FEL/串口重新烧录。',
    ],
  },
  kernel: {
    label: '仅 kernel（内核 + DTB + initrd + 模块）',
    short: '仅 kernel 升级',
    overwritesRootfs: false,
    flashBtn: '升级 kernel 并重启…',
    modalTitle: '确认仅升级 kernel 并重启？',
    modalHead: '⚠ 此操作仅替换内核组件，不可撤销',
    flowText: '点击「升级 kernel 并重启…」后：系统写入升级标记并在约 1–2 秒后重启；initramfs 把 kernel 升级包解压到 p1 临时目录并逐项替换 /boot 内核/DTB/initrd 与 /lib/modules/<kver>，原子切换 zImage/uInitrd/dtb 符号链接后自动重启。rootfs 其余文件与用户配置完全不动。全程约 1–2 分钟，期间严禁断电。',
    modalBullets: [
      '系统将重启进入 initramfs，仅把内核/DTB/initrd 与 /lib/modules/<kver> 替换到 p1 分区，并切换 boot/zImage、boot/uInitrd、boot/dtb 符号链接；rootfs 其余文件保持不变（单分区，无 A/B 回滚分区）。',
      '不会覆盖用户配置、共享数据、站点或音乐文件：WiFi/管理 IP/面板账号/SSH/共享/IoT/代理/蓝牙等配置完全保留。',
      '升级前会校验内核包结构与 sha256，替换失败会自动回滚旧内核；若新内核无法启动，需要串口/FEL 恢复（无 A/B 启动回退）。',
      '升级过程约 1–2 分钟，严禁断电、断电重启或拔掉电源；完成后会自动重启。',
      '若写入中断或镜像异常，设备可能无法启动，需要 FEL/串口重新烧录。',
    ],
  },
  boot: {
    label: '仅 bootloader（U-Boot/SPL raw 区）',
    short: '仅 bootloader 升级',
    overwritesRootfs: false,
    flashBtn: '升级 bootloader 并重启…',
    modalTitle: '确认仅升级 bootloader 并重启？',
    modalHead: '⚠ 此操作仅更新 raw bootloader 区域，不可撤销',
    flowText: '点击「升级 bootloader 并重启…」后：系统写入升级标记并在约 1–2 秒后重启；initramfs 校验 sha256 后仅写入 raw bootloader 区域（sector 16..8191），不改动 MBR 分区表与 rootfs，完成后自动重启。全程约 10–30 秒，期间严禁断电。',
    modalBullets: [
      '系统将重启进入 initramfs，仅更新 raw bootloader 区域（sector 16..8191，约 4 MiB）；MBR 分区表（sector 0）与 p1 rootfs 保持不变。',
      '不会改动 rootfs 与用户配置/数据文件：WiFi、管理 IP、面板账号、SSH、共享、IoT、代理、蓝牙等全部保留。',
      '升级前会校验载荷结构与 sha256，写入失败会尝试恢复旧 bootloader；若 bootloader 损坏或无法启动，需要 FEL/串口重新烧录（单分区无 A/B 回滚）。',
      '过程约 10–30 秒，严禁断电、断电重启或拔掉电源；完成后会自动重启。',
    ],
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
const sys = ref(null)
const loading = ref(false)
const error = ref('')

const fileInput = ref(null)
const selectedFile = ref(null)
const expectedSha = ref('')
const uploading = ref(false)
const uploadPct = ref(0)
const uploadPhase = ref('')
const uploadStage = ref('upload') // upload | validate
const validatePct = ref(0)
const validateBytes = ref(0)
const validateTotal = ref(0)
const validateElapsedMs = ref(0)

const busy = ref(false)
const modalOpen = ref(false)
const confirmText = ref('')
const flashing = ref(false)
const flashElapsed = ref(0)
const rebooting = ref(false)
const reconnected = ref(false)
const rebootingKindLabel = ref('升级')

let currentXhr = null
let pollTimer = null
let progressTimer = null
let progressPolling = false
let flashTimer = null

const canUpload = computed(() => !!status.value && status.value.supported && !status.value.pending_armed)
const stagedKind = computed(() => metaFor(status.value && status.value.staged && status.value.staged.kind))
const isLargeStaged = computed(() => {
  const k = status.value && status.value.staged && status.value.staged.kind
  return k === 'full' || k === 'rootfs'
})
const selectedKindLabel = computed(() => selectedFile.value ? metaFor(kindFromName(selectedFile.value.name)).short : '—')
const displayPct = computed(() => uploadStage.value === 'validate' ? validatePct.value : uploadPct.value)
const validateEtaText = computed(() => {
  if (uploadStage.value !== 'validate') return ''
  if (!validateElapsedMs.value || validateBytes.value <= 0 || validateTotal.value <= validateBytes.value) return ''
  const rate = validateBytes.value / (validateElapsedMs.value / 1000)
  if (!isFinite(rate) || rate <= 0) return ''
  const sec = Math.ceil((validateTotal.value - validateBytes.value) / rate)
  if (sec <= 1) return '不到 1 秒'
  if (sec < 60) return sec + ' 秒'
  return Math.floor(sec / 60) + ' 分 ' + (sec % 60) + ' 秒'
})
const progressHint = computed(() => {
  if (uploadStage.value === 'validate') {
    let s = '板端解压校验 ' + validatePct.value + '%'
    if (validateTotal.value > 0) {
      s += ' · 已读取 ' + formatBytes(validateBytes.value) + ' / ' + formatBytes(validateTotal.value)
    }
    if (validateEtaText.value) s += ' · 预计还需 ' + validateEtaText.value
    else s += ' · 整盘/rootfs 大包在 A80 上约需 5–10 分钟，请保持页面打开'
    return s
  }
  if (uploadPct.value >= 99) return '压缩包上传完成，等待板端开始解压校验…'
  return uploadPct.value + '% · 正在上传压缩包（上传完成后将在板端解压校验整包）'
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

function restoreTitle(r) {
  const mode = r.mode || 'full'
  if (r.status === 'ok') {
    if (mode === 'kernel') return '✅ 上次升级：内核已更新' + (r.kernel_release ? '（' + r.kernel_release + '）' : '')
    if (mode === 'boot') return '✅ 上次升级：bootloader 已更新'
    if (mode === 'rootfs') return '✅ 上次升级：rootfs 已更新，用户配置已保留'
    return '✅ 上次升级：用户配置已保留'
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
    return prefix + '已从升级前系统恢复 ' + r.restored_files + ' 项配置（WiFi/管理 IP/面板账号/SSH/共享/IoT/代理/蓝牙/站点与音乐设置等）。恢复时间：' + t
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
  selectedFile.value = f
}

function resetUploadProgress() {
  uploadPct.value = 0
  uploadStage.value = 'upload'
  validatePct.value = 0
  validateBytes.value = 0
  validateTotal.value = 0
  validateElapsedMs.value = 0
}

let progressSeq = 0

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
    if (p.phase === 'validating' || p.phase === 'finishing' || (p.phase === 'done' && uploadStage.value === 'validate')) {
      if (uploadStage.value !== 'validate') {
        uploadStage.value = 'validate'
        uploadPhase.value = '上传完成，正在板端解压校验升级包…'
      }
      validateBytes.value = Number(p.bytes) || 0
      validateTotal.value = Number(p.total) || 0
      validateElapsedMs.value = Number(p.elapsed_ms) || 0
      validatePct.value = p.phase === 'done' ? 100 : Math.max(0, Math.min(100, Number(p.percent) || 0))
    } else if (p.phase === 'error' && uploadStage.value === 'validate') {
      uploadPhase.value = '升级包校验失败：' + (p.error || p.message || '未知错误')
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

async function startUpload() {
  if (!selectedFile.value) {
    toast('请先选择升级包文件', 'warn')
    return
  }
  const expected = expectedSha.value.trim().toLowerCase()
  if (expected && !/^[0-9a-f]{64}$/.test(expected)) {
    toast('期望的 sha256 需为 64 位十六进制字符串', 'err')
    return
  }
  const kind = kindFromName(selectedFile.value.name)
  uploading.value = true
  stopUploadProgressPoll()
  const seq = ++progressSeq
  resetUploadProgress()
  uploadPhase.value = '正在上传升级包…'
  try {
    await otaApi.upload(
      selectedFile.value,
      expected,
      (p) => {
        uploadPct.value = p
        if (p >= 99) {
          startUploadProgressPoll(seq)
          if (uploadStage.value !== 'validate') {
            uploadPhase.value = kind === 'kernel'
              ? '上传完成，正在校验内核升级包…'
              : (kind === 'boot' ? '上传完成，正在校验 bootloader 载荷…' : '上传完成，正在板端解压校验升级包…')
          }
        }
      },
      (xhr) => { currentXhr = xhr }
    )
    stopUploadProgressPoll()
    toast('升级包上传并校验通过，可继续执行升级', 'ok', 4500)
    selectedFile.value = null
    expectedSha.value = ''
    if (fileInput.value) fileInput.value.value = ''
    uploadPhase.value = ''
    resetUploadProgress()
    await loadStatus({ quiet: true })
  } catch (e) {
    if (e && e.code === 'aborted') toast('已取消上传', 'warn')
    else errToast(e)
    uploadPhase.value = ''
    resetUploadProgress()
  } finally {
    stopUploadProgressPoll()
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

function stopFlashTimer() {
  if (flashTimer) {
    clearInterval(flashTimer)
    flashTimer = null
  }
}

async function doFlash() {
  if (!status.value || !status.value.staged) return
  if (confirmText.value.trim() !== 'UPGRADE') {
    toast('请输入 UPGRADE 确认写入', 'warn')
    return
  }
  const meta = metaFor(status.value.staged.kind)
  flashing.value = true
  flashElapsed.value = 0
  stopFlashTimer()
  flashTimer = setInterval(() => { flashElapsed.value++ }, 1000)
  try {
    await otaApi.flash(status.value.staged.sha256, status.value.staged.img_sha256)
    stopFlashTimer()
    modalOpen.value = false
    rebootingKindLabel.value = meta.label
    rebooting.value = true
    reconnected.value = false
    toast('升级标记已写入，系统即将重启并执行「' + meta.short + '」，请勿断电', 'ok', 5000)
    startPoll()
  } catch (e) {
    stopFlashTimer()
    errToast(e)
    flashing.value = false
  }
  // 成功后保持 flashing=true 直到重启/刷新，避免重复提交
}

async function doDisarm() {
  busy.value = true
  try {
    await otaApi.disarm()
    toast('已解除升级标记', 'ok')
    await loadStatus({ quiet: true })
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = false
  }
}

async function doDelete() {
  if (!window.confirm('确定删除已上传的升级包？删除后需要重新上传。')) return
  busy.value = true
  try {
    await otaApi.deleteFirmware()
    toast('已删除已上传升级包', 'ok')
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
  if (uploading.value || flashing.value) {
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
  stopUploadProgressPoll()
  stopFlashTimer()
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
.ota-modes {
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 8px 10px;
  margin-bottom: 12px;
  display: grid;
  gap: 5px;
  font-size: 12px;
  line-height: 1.55;
}
.ota-mode-item { display: flex; flex-wrap: wrap; gap: 6px; align-items: baseline; }
.ota-mode-item b { flex: 0 0 auto; }
.ota-mode-item span { word-break: break-all; }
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
.ota-flash-progress {
  margin-top: 12px;
  padding: 10px 12px;
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: var(--radius);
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
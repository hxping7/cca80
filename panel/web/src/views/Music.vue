<template>
  <div>
    <div class="page-head">
      <div>
        <h1>音乐</h1>
        <div class="sub">自建电台（播放列表驱动）· 上传 · 曲库 · 播放列表 · 兼容旧公网电台</div>
      </div>
      <div class="btn-row">
        <button class="btn btn-primary" @click="pickFiles" :disabled="upload.busy">
          <span v-if="upload.busy" class="spinner"></span> {{ upload.busy ? '上传中…' : '上传音乐' }}
        </button>
        <button class="btn" @click="loadLibrary" :disabled="loading"><span v-if="loading" class="spinner"></span> 刷新曲库</button>
      </div>
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>

    <!-- 自建电台（主入口） -->
    <div class="card station-main">
      <div class="card-title">
        <span class="station-heading">自建电台 <span class="badge accent">主入口</span></span>
        <div class="btn-row">
          <button class="btn btn-sm btn-primary" type="button" @click="openStationForm()">＋ 新建电台</button>
          <button class="btn btn-sm" type="button" @click="refreshStations" :disabled="stationsLoading">刷新状态</button>
        </div>
      </div>
      <div class="hint" style="margin-top:0;margin-bottom:12px">
        用曲库播放列表驱动电台：服务端统一时间线与「正在播放」状态，所有听众共享同一进度，自动切下一首并循环。
        提供稳定的 MP3 连续流（<code>audio/mpeg</code>）与 <code>.m3u</code>，浏览器 / VLC / mpv 均可长期收听。
        当前仅支持 MP3 曲目（避免混合容器硬拼破音），非 MP3 会被自动忽略并提示。
      </div>

      <form v-if="stationForm.open" class="station-form" @submit.prevent="saveStation">
        <div class="form-row">
          <div class="form-group">
            <label>电台名称</label>
            <input v-model="stationForm.name" required maxlength="80" placeholder="例如：午后电台 / 机房 BGM" />
          </div>
          <div class="form-group">
            <label>播放模式</label>
            <select v-model="stationForm.mode">
              <option value="sequential">顺序循环（一轮播完从头再来）</option>
              <option value="random">随机播放（每轮洗牌，轮内不重复）</option>
              <option value="loop">单曲循环（始终重复当前曲目）</option>
            </select>
          </div>
        </div>
        <div class="form-group">
          <label>曲目来源</label>
          <div class="btn-row" style="margin-bottom:8px">
            <label class="inline-check"><input type="radio" value="playlists" v-model="stationForm.source" /> 指定播放列表</label>
            <label class="inline-check"><input type="radio" value="all" v-model="stationForm.source" /> 全部曲库</label>
          </div>
          <div v-if="stationForm.source === 'playlists'" class="pl-picker">
            <label v-for="p in playlists" :key="p.id" class="inline-check pl-check">
              <input type="checkbox" :value="p.id" v-model="stationForm.playlist_ids" />
              <span>{{ p.name }}</span>
              <span class="hint" style="margin:0">（{{ (p.track_ids || []).length }} 首）</span>
            </label>
            <div v-if="!playlists.length" class="hint">还没有播放列表，请先在下方「播放列表」中创建并加入曲目。</div>
          </div>
          <div v-else class="hint">使用曲库中的全部曲目（自动过滤非 MP3 与无法解析的文件）。</div>
        </div>
        <div class="form-row">
          <div class="form-group">
            <label>描述（可选）</label>
            <input v-model="stationForm.description" maxlength="500" placeholder="一句话介绍这个电台" />
          </div>
          <div class="form-group" v-if="!stationForm.id">
            <label>创建后</label>
            <label class="inline-check" style="padding-top:8px"><input type="checkbox" v-model="stationForm.autostart" /> 立即开播</label>
          </div>
        </div>
        <div class="btn-row">
          <button class="btn btn-primary" type="submit" :disabled="stationForm.saving">
            {{ stationForm.saving ? '保存中…' : (stationForm.id ? '保存修改' : '创建电台') }}
          </button>
          <button class="btn" type="button" @click="stationForm.open = false">取消</button>
        </div>
      </form>

      <div v-if="!stations.length && !stationsLoading" class="empty">
        还没有自建电台。先上传音乐并创建播放列表，然后点击「新建电台」开始广播。
      </div>

      <div v-for="s in stations" :key="s.id" class="station-item">
        <div class="station-title-wrap">
          <div class="station-name">{{ s.name }}</div>
          <div class="station-tags">
            <span class="badge" :class="s.running ? 'ok' : 'muted'">{{ s.running ? '● 运行中' : '○ 已停播' }}</span>
            <span class="badge info">{{ modeLabel(s.mode) }}</span>
            <span class="badge accent">听众 {{ s.listeners || 0 }}</span>
            <span class="badge muted">{{ sourceLabel(s) }} · {{ s.track_count || 0 }} 首 MP3</span>
            <span v-if="s.excluded_non_mp3 > 0" class="badge warn">已忽略 {{ s.excluded_non_mp3 }} 首非 MP3</span>
          </div>
          <div v-if="s.description" class="station-desc">{{ s.description }}</div>
        </div>

        <div v-if="s.running && s.current" class="now-box">
          <div class="now-label">
            正在播放 <span v-if="s.queue_length">· 第 {{ s.current.position }} / {{ s.queue_length }} 首</span>
          </div>
          <div class="now-title">{{ s.current.title || '未知曲目' }}</div>
          <div class="now-sub">{{ [s.current.artist, s.current.album].filter(Boolean).join(' · ') || '未知艺术家' }}</div>
          <div class="progress" style="margin-top:8px">
            <div class="bar" :style="{ width: stationProgress(s) + '%' }"></div>
          </div>
          <div class="now-meta">
            <span>{{ formatTime(stationElapsed(s)) }} / {{ formatTime(s.current.duration_sec) }}</span>
            <span>剩余 {{ formatTime(Math.max(0, (s.current.duration_sec || 0) - stationElapsed(s))) }}</span>
          </div>
          <div v-if="s.next" class="now-next">
            下一首：<strong>{{ s.next.title || '未知曲目' }}</strong><span v-if="s.next.artist"> - {{ s.next.artist }}</span>
          </div>
        </div>
        <div v-else class="now-box stopped">
          <div class="now-label">已停播</div>
          <div class="now-sub">{{ s.last_error || '点击「启动」开始广播；所有听众共享服务端时间线。' }}</div>
        </div>

        <div class="station-cols">
          <div>
            <div class="mini-title">待播队列</div>
            <ol v-if="s.upcoming && s.upcoming.length" class="mini-list">
              <li v-for="(u, i) in s.upcoming.slice(0, 5)" :key="i">
                {{ u.title || '未知曲目' }}<span v-if="u.artist" class="hint"> - {{ u.artist }}</span>
              </li>
            </ol>
            <div v-else class="hint">暂无</div>
          </div>
          <div>
            <div class="mini-title">最近播出</div>
            <ul v-if="s.history && s.history.length" class="mini-list">
              <li v-for="(h, i) in s.history.slice(0, 5)" :key="i">
                {{ h.title || '未知曲目' }}<span v-if="h.artist" class="hint"> - {{ h.artist }}</span>
              </li>
            </ul>
            <div v-else class="hint">暂无历史</div>
          </div>
        </div>

        <div class="station-actions">
          <template v-if="s.running">
            <button class="btn btn-sm btn-primary" type="button" @click="playStationNow(s)" :disabled="!s.current">▶ 站内播放</button>
            <button class="btn btn-sm" type="button" @click="stopStation(s)" :disabled="stationBusyId === s.id">停止</button>
          </template>
          <template v-else>
            <button class="btn btn-sm btn-primary" type="button" @click="startStation(s)" :disabled="stationBusyId === s.id">启动</button>
            <button class="btn btn-sm" type="button" disabled title="请先启动电台">▶ 站内播放</button>
          </template>
          <button class="btn btn-sm" type="button" @click="copyStream(s)">复制流地址</button>
          <a class="btn btn-sm" :href="s.m3u_url" target="_blank" rel="noopener">下载 .m3u</a>
          <a class="btn btn-sm" :href="s.page_url" target="_blank" rel="noopener">播放页</a>
          <button class="btn btn-sm" type="button" @click="openStationForm(s)">编辑</button>
          <button class="btn btn-sm btn-danger" type="button" @click="deleteStation(s)">删除</button>
        </div>
        <div class="stream-url-row">
          <span class="hint" style="margin:0">公开流地址：</span>
          <code class="mono stream-url">{{ absUrl(s.stream_url) }}</code>
        </div>
      </div>
      <div class="hint" v-if="stations.length">
        流地址无需登录即可被外部播放器或 <code>&lt;audio&gt;</code> 直接播放；播放列表 / 曲库变动后，重启或编辑对应电台生效。
      </div>
    </div>

    <!-- 上传音乐 -->
    <div class="card">
      <div class="card-title">上传音乐到本地曲库</div>
      <input
        id="music-upload-input"
        ref="fileInput"
        class="file-hidden"
        type="file"
        multiple
        accept=".mp3,.flac,.wav,.m4a,.ogg,.aac,.opus,audio/mpeg,audio/flac,audio/wav,audio/mp4,audio/ogg,audio/aac"
        @change="onPick"
      />
      <label
        for="music-upload-input"
        class="upload-drop"
        :class="{ dragging: dragOver, disabled: upload.busy }"
        @dragover.prevent="onDragOver"
        @dragenter.prevent="onDragOver"
        @dragleave.prevent="onDragLeave"
        @drop.prevent="onDrop"
      >
        <div class="upload-arrow" aria-hidden="true">⇪</div>
        <div class="upload-title"><strong>点击选择音频文件</strong>，或拖拽文件到此处</div>
        <div class="hint">支持 mp3 / flac / wav / m4a / ogg / aac / opus，可多选；单文件 ≤100MB，单次最多 20 个</div>
      </label>

      <div v-if="upload.busy || upload.percent > 0 || upload.saved.length || upload.errors.length" class="upload-status">
        <div v-if="upload.busy" class="hint upload-progress-text">
          正在上传 {{ upload.total }} 个文件… {{ upload.percent }}%
        </div>
        <div v-if="upload.busy || upload.percent > 0" class="progress" style="margin-bottom:10px">
          <div class="bar" :style="{ width: upload.percent + '%' }"></div>
        </div>
        <div v-if="!upload.busy && (upload.saved.length || upload.errors.length)" class="upload-result-head">
          <span v-if="upload.saved.length" class="badge ok">成功 {{ upload.saved.length }} 首</span>
          <span v-if="upload.errors.length" class="badge err">失败 {{ upload.errors.length }} 个</span>
          <button class="btn btn-sm" type="button" @click="clearUploadResult">清除结果</button>
        </div>
        <div v-if="upload.saved.length" class="upload-names">
          <span v-for="n in upload.saved" :key="n" class="badge muted">{{ n }}</span>
        </div>
        <div v-if="upload.errors.length" class="alert" :class="upload.saved.length ? 'warn' : 'err'" style="margin-top:10px">
          <div class="alert-title">以下文件未上传</div>
          <div v-for="(e, i) in upload.errors" :key="i" class="upload-err-row">
            <span class="upload-err-name">{{ e.filename || '上传请求' }}</span>
            <span>{{ e.message }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 曲库 -->
    <div class="card">
      <div class="card-title">
        曲库（{{ counts.total }} 首 · 本地 {{ counts.local }} · USB {{ counts.usb }}）
        <div class="btn-row">
          <select v-model="source" @change="loadLibrary">
            <option value="all">全部来源</option>
            <option value="local">本地</option>
            <option value="usb">USB</option>
          </select>
          <input type="text" v-model="q" placeholder="搜索标题 / 艺术家 / 专辑" @keyup.enter="loadLibrary" style="max-width:220px" />
          <button class="btn btn-sm" @click="loadLibrary">搜索</button>
          <button class="btn btn-sm" @click="loadLibraryRefresh">强制扫描</button>
        </div>
      </div>

      <div v-if="!tracks.length && !loading" class="empty">曲库为空，可点击「上传音乐」或在板端放入音频文件后点击「强制扫描」</div>

      <div class="table-wrap" v-if="tracks.length">
        <table class="table">
          <thead><tr><th>标题</th><th>艺术家</th><th>专辑</th><th>来源</th><th>时长</th><th style="width:180px">操作</th></tr></thead>
          <tbody>
            <tr v-for="t in tracks" :key="t.id">
              <td>{{ t.title }}</td>
              <td>{{ t.artist || '—' }}</td>
              <td>{{ t.album || '—' }}</td>
              <td><span class="badge" :class="t.source === 'usb' ? 'info' : 'muted'">{{ t.source === 'usb' ? 'USB' : '本地' }}</span></td>
              <td>{{ formatTime(t.duration) }}</td>
              <td>
                <button class="btn btn-sm" @click="play(tracks, t)">播放</button>
                <select class="btn-sm" style="width:auto" @change="addToPlaylist($event, t.id)">
                  <option value="">加入列表…</option>
                  <option v-for="p in playlists" :key="p.id" :value="p.id">{{ p.name }}</option>
                </select>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 播放列表 -->
    <div class="card">
      <div class="card-title">
        播放列表
        <button class="btn btn-sm btn-primary" @click="openPlaylistForm">新建列表</button>
      </div>
      <div class="hint" style="margin-top:0;margin-bottom:10px">在曲库中把曲目加入播放列表；自建电台可直接绑定一个或多个播放列表。</div>
      <form v-if="plForm.open" @submit.prevent="savePlaylist" class="form-row">
        <div class="form-group" style="margin-bottom:0">
          <input v-model="plForm.name" placeholder="列表名称" required maxlength="80" />
        </div>
        <div class="form-group" style="margin-bottom:0">
          <button class="btn btn-sm btn-primary" type="submit">保存</button>
          <button class="btn btn-sm" type="button" @click="plForm.open = false">取消</button>
        </div>
      </form>

      <div v-if="playlists.length" class="table-wrap" style="margin-top:10px">
        <table class="table">
          <thead><tr><th>名称</th><th>曲目</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="p in playlists" :key="p.id">
              <td>{{ p.name }}</td>
              <td>{{ (p.track_ids || []).length }}</td>
              <td>
                <button class="btn btn-sm" @click="playPlaylist(p)">播放</button>
                <button class="btn btn-sm" @click="openManage(p)">管理</button>
                <button class="btn btn-sm" @click="renamePlaylist(p)">重命名</button>
                <button class="btn btn-sm btn-danger" @click="deletePlaylist(p)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty">暂无播放列表</div>
    </div>

    <!-- 输出模式 -->
    <div class="card">
      <div class="card-title">输出模式</div>
      <div class="btn-row" style="margin-bottom:12px">
        <label v-for="m in (outputs && outputs.modes) || []" :key="m" class="inline-check">
          <input type="radio" :name="outMode" :value="m" v-model="outMode" @change="saveOutput" />
          {{ modeText(m) }}
        </label>
      </div>
      <div class="grid-3" v-if="outputs">
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">浏览器播放</div>
          <span class="badge" :class="outputs.browser && outputs.browser.available ? 'ok' : 'muted'">
            {{ outputs.browser && outputs.browser.available ? '可用' : '不可用' }}
          </span>
        </div>
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">USB / 声卡输出</div>
          <span class="badge" :class="outputs.usb && outputs.usb.available ? 'ok' : 'muted'">
            {{ outputs.usb && outputs.usb.available ? '可用' : '不可用' }}
          </span>
          <div class="hint" v-if="outputs.usb">{{ (outputs.usb.cards || []).length }} 张声卡</div>
        </div>
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">蓝牙音频</div>
          <span class="badge" :class="btBadge.class">{{ btBadge.text }}</span>
          <div class="hint" v-if="outputs.bluetooth && outputs.bluetooth.note">{{ outputs.bluetooth.note }}</div>
        </div>
      </div>
      <div class="hint" style="margin-top:10px">
        本页面通过浏览器 <code>&lt;audio&gt;</code> 播放；USB / 蓝牙本机直出需板端安装 mpv 与 A2DP sink 支持
        <span v-if="outputs && outputs.local_player">（检测到本机播放器：{{ outputs.local_player.path }}）</span>，
        否则仅浏览器播放可用。
      </div>
    </div>

    <!-- 旧公网电台代理（兼容保留，折叠非主入口） -->
    <details class="card legacy-card">
      <summary class="legacy-summary">
        兼容：公网电台代理（旧） <span class="badge muted">{{ radios.length }} 个</span>
      </summary>
      <div class="hint" style="margin-top:8px">
        旧版公网电台反代仍保留兼容（原 API 与数据不变），不作为主入口；自建电台无需填写公网 URL。
      </div>
      <div class="card-title" style="margin-top:12px">
        <span>公网电台</span>
        <button class="btn btn-sm" type="button" @click="openRadioForm">添加电台</button>
      </div>
      <form v-if="radioForm.open" @submit.prevent="saveRadio">
        <div class="form-group">
          <label>名称</label>
          <input v-model="radioForm.name" required maxlength="80" />
        </div>
        <div class="form-group">
          <label>流地址（http/https，由后端反代）</label>
          <input v-model="radioForm.url" placeholder="https://example.com/stream" required />
        </div>
        <div class="form-group">
          <label>描述（可选）</label>
          <input v-model="radioForm.description" />
        </div>
        <div class="btn-row">
          <button class="btn btn-sm btn-primary" type="submit">保存</button>
          <button class="btn btn-sm" type="button" @click="radioForm.open = false">取消</button>
        </div>
      </form>

      <div v-if="radios.length" class="table-wrap" style="margin-top:10px">
        <table class="table">
          <thead><tr><th>名称</th><th>描述</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="r in radios" :key="r.id">
              <td>{{ r.name }}</td>
              <td class="hint">{{ r.description || '—' }}</td>
              <td>
                <button class="btn btn-sm" @click="playRadio(r)">播放</button>
                <button class="btn btn-sm" @click="stopRadio">停止</button>
                <button class="btn btn-sm" @click="openRadioEdit(r)">编辑</button>
                <button class="btn btn-sm btn-danger" @click="deleteRadio(r)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty" style="padding:16px 10px">暂无公网电台</div>
    </details>

    <!-- 播放列表管理弹窗 -->
    <div v-if="managePl.open" class="modal-mask" @click.self="managePl.open = false">
      <div class="modal" style="max-width:560px">
        <h3>管理「{{ managePl.name }}」</h3>
        <div class="table-wrap">
          <table class="table">
            <thead><tr><th>标题</th><th>艺术家</th><th>状态</th><th>操作</th></tr></thead>
            <tbody>
              <tr v-for="t in managePl.tracks" :key="t.id">
                <td>{{ t.found ? t.title : t.id }}</td>
                <td>{{ t.found ? (t.artist || '—') : '曲库未找到' }}</td>
                <td><span class="badge" :class="t.found ? 'ok' : 'warn'">{{ t.found ? '在曲库' : '未找到' }}</span></td>
                <td>
                  <button class="btn btn-sm" :disabled="!t.found" @click="playManage(t)">播放</button>
                  <button class="btn btn-sm btn-danger" @click="removeFromPlaylist(t.id)">移除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="!managePl.tracks.length" class="empty">列表为空</div>
        <div class="modal-actions">
          <button class="btn" @click="managePl.open = false">关闭</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onUnmounted } from 'vue'
import { musicApi } from '../api.js'
import { playerState, playTrack, playRadio as playRadioState, playStation as playStationState, stopAll, formatTime } from '../state/player.js'
import { toast, errToast } from '../utils/toast.js'

const loading = ref(false)
const error = ref('')
const tracks = ref([])
const counts = reactive({ local: 0, usb: 0, total: 0 })
const q = ref('')
const source = ref('all')
const playlists = ref([])
const radios = ref([])
const outputs = ref(null)
const outMode = ref('browser')

// 自建电台状态
const stations = ref([])
const stationsLoading = ref(false)
const stationBusyId = ref('')
const stationForm = reactive({
  open: false, id: '', name: '', description: '', source: 'playlists',
  playlist_ids: [], mode: 'sequential', autostart: true, saving: false
})
const nowTick = ref(Date.now() / 1000)
let clockOffset = 0
let pollTimer = null
let tickTimer = null
let pollBusy = false
let unmounted = false

const plForm = reactive({ open: false, id: '', name: '' })
const radioForm = reactive({ open: false, id: '', name: '', url: '', description: '' })
const managePl = reactive({ open: false, id: '', name: '', tracks: [] })

// 上传状态
const fileInput = ref(null)
const dragOver = ref(false)
const ALLOWED_EXTS = ['mp3', 'flac', 'wav', 'm4a', 'ogg', 'aac', 'opus']
const MAX_UPLOAD_FILE = 100 * 1024 * 1024
const MAX_UPLOAD_FILES = 20
const upload = reactive({ busy: false, percent: 0, total: 0, saved: [], errors: [] })

function pickFiles() {
  if (upload.busy || !fileInput.value) return
  fileInput.value.value = ''
  fileInput.value.click()
}
function onPick(ev) {
  const files = Array.from(ev.target.files || [])
  ev.target.value = ''
  if (!upload.busy) startUpload(files)
}
function onDragOver() {
  if (!upload.busy) dragOver.value = true
}
function onDragLeave(ev) {
  if (!ev.currentTarget.contains(ev.relatedTarget)) dragOver.value = false
}
function onDrop(ev) {
  dragOver.value = false
  if (upload.busy) return
  const files = Array.from((ev.dataTransfer && ev.dataTransfer.files) || [])
  if (!files.length) return
  startUpload(files)
}
function clearUploadResult() {
  if (upload.busy) return
  upload.percent = 0
  upload.total = 0
  upload.saved = []
  upload.errors = []
}

async function startUpload(files) {
  if (!files.length) return
  const valid = []
  const errs = []
  const seen = new Set()
  for (const f of files) {
    const ext = (f.name.includes('.') ? f.name.split('.').pop() : '').toLowerCase()
    if (!ALLOWED_EXTS.includes(ext)) {
      errs.push({ filename: f.name, message: '不支持的音频格式（仅支持 mp3/flac/wav/m4a/ogg/aac/opus）' })
      continue
    }
    if (f.size === 0) {
      errs.push({ filename: f.name, message: '文件为空' })
      continue
    }
    if (f.size > MAX_UPLOAD_FILE) {
      errs.push({ filename: f.name, message: '文件超过 100MB 限制' })
      continue
    }
    const key = f.name + '|' + f.size + '|' + f.lastModified
    if (seen.has(key)) continue
    seen.add(key)
    if (valid.length >= MAX_UPLOAD_FILES) {
      errs.push({ filename: f.name, message: '单次最多上传 20 个文件，已忽略' })
      continue
    }
    valid.push(f)
  }

  upload.percent = 0
  upload.total = valid.length
  upload.saved = []
  upload.errors = errs
  if (!valid.length) {
    if (errs.length) toast('没有可上传的音频文件', 'warn')
    return
  }

  upload.busy = true
  try {
    const res = await musicApi.upload(valid, (p) => { upload.percent = p })
    upload.percent = 100
    const uploaded = (res && res.uploaded) || []
    upload.saved = uploaded.map(x => x.name)
    upload.errors = [...errs, ...(((res && res.errors) || []).map(e => ({
      filename: e.filename || '',
      message: e.message || '上传失败',
    })))]
    if (q.value || source.value !== 'all') {
      q.value = ''
      source.value = 'all'
    }
    await loadLibrary()
    if (upload.saved.length) {
      toast(`上传成功 ${upload.saved.length} 首` + (upload.errors.length ? `，${upload.errors.length} 个失败` : ''), upload.errors.length ? 'warn' : 'ok')
    } else {
      toast('没有文件上传成功', 'err')
    }
  } catch (e) {
    upload.errors = [...errs, { filename: '', message: e.message || '上传失败' }]
    errToast(e)
  } finally {
    upload.busy = false
  }
}

async function safe(p) { try { return await p } catch (e) { error.value = e.message; return null } }

async function loadLibrary(refresh = false) {
  loading.value = true
  error.value = ''
  const lib = await safe(musicApi.library(q.value.trim(), source.value, refresh))
  if (lib) {
    tracks.value = lib.tracks || []
    counts.local = (lib.counts && lib.counts.local) || 0
    counts.usb = (lib.counts && lib.counts.usb) || 0
    counts.total = (lib.counts && lib.counts.total) || 0
  }
  loading.value = false
}
function loadLibraryRefresh() { return loadLibrary(true) }

async function loadPlaylists() {
  const res = await safe(musicApi.playlists())
  if (res) playlists.value = res.playlists || []
}
async function loadRadios() {
  const res = await safe(musicApi.radios())
  if (res) radios.value = res.radios || []
}
async function loadOutputs() {
  const res = await safe(musicApi.outputs())
  if (res) { outputs.value = res; outMode.value = res.mode || 'browser' }
}

// ---------------- 自建电台 ----------------
async function loadStations(silent = false) {
  if (pollBusy && silent) return
  if (!silent) stationsLoading.value = true
  pollBusy = true
  try {
    const res = await musicApi.stations()
    if (unmounted) return
    const list = (res && res.stations) || []
    stations.value = list
    if (list.length && list[0].server_time_unix) {
      clockOffset = list[0].server_time_unix - Date.now() / 1000
    }
  } catch (e) {
    if (!silent) error.value = e.message
  } finally {
    pollBusy = false
    if (!silent) stationsLoading.value = false
  }
}
function refreshStations() { return loadStations(false) }

function modeLabel(m) {
  return m === 'random' ? '随机播放' : m === 'loop' ? '单曲循环' : '顺序循环'
}
function sourceLabel(s) {
  if (s.source === 'all') return '全部曲库'
  const names = s.playlist_names || []
  return '歌单：' + (names.length ? names.join('、') : '未选择')
}
function absUrl(path) {
  if (!path) return ''
  return location.origin + path
}
function stationElapsed(s) {
  const t = nowTick.value + clockOffset // 读取 nowTick 以驱动响应式刷新
  if (!s || !s.current) return 0
  const dur = s.current.duration_sec || 0
  let e = t - (s.current.started_at_unix || 0)
  if (!isFinite(e) || e < 0) e = 0
  if (dur > 0 && e > dur) e = dur
  return e
}
function stationProgress(s) {
  const dur = (s && s.current && s.current.duration_sec) || 0
  if (dur <= 0) return 0
  return Math.min(100, Math.max(0, (stationElapsed(s) / dur) * 100)).toFixed(1)
}

function openStationForm(s) {
  if (s) {
    stationForm.id = s.id
    stationForm.name = s.name || ''
    stationForm.description = s.description || ''
    stationForm.source = s.source || 'playlists'
    stationForm.playlist_ids = [...(s.playlist_ids || [])]
    stationForm.mode = s.mode || 'sequential'
    stationForm.autostart = false
  } else {
    stationForm.id = ''
    stationForm.name = ''
    stationForm.description = ''
    stationForm.source = playlists.value.length ? 'playlists' : 'all'
    stationForm.playlist_ids = playlists.value.length ? [playlists.value[0].id] : []
    stationForm.mode = 'sequential'
    stationForm.autostart = true
  }
  stationForm.open = true
}

async function saveStation() {
  if (stationForm.saving) return
  if (!stationForm.name.trim()) { toast('请填写电台名称', 'warn'); return }
  if (stationForm.source === 'playlists' && !stationForm.playlist_ids.length) {
    toast('请至少选择一个播放列表', 'warn')
    return
  }
  const payload = {
    name: stationForm.name.trim(),
    description: stationForm.description.trim(),
    source: stationForm.source,
    playlist_ids: stationForm.source === 'playlists' ? stationForm.playlist_ids : [],
    mode: stationForm.mode,
  }
  stationForm.saving = true
  try {
    let res
    if (stationForm.id) res = await musicApi.updateStation(stationForm.id, payload)
    else res = await musicApi.addStation({ ...payload, autostart: stationForm.autostart })
    const warnings = (res && res.warnings) || []
    if (warnings.length) toast('电台已保存；' + warnings.join('；'), 'warn')
    else toast(stationForm.id ? '电台已更新' : '电台已创建', 'ok')
    stationForm.open = false
    await loadStations(true)
  } catch (e) { errToast(e) } finally { stationForm.saving = false }
}

async function startStation(s) {
  if (stationBusyId.value) return
  stationBusyId.value = s.id
  try {
    const res = await musicApi.startStation(s.id)
    const warnings = (res && res.warnings) || []
    if (warnings.length) toast(`「${s.name}」已开播；` + warnings.join('；'), 'warn')
    else toast(`「${s.name}」已开播`, 'ok')
    await loadStations(true)
  } catch (e) { errToast(e) } finally { stationBusyId.value = '' }
}
async function stopStation(s) {
  if (stationBusyId.value) return
  stationBusyId.value = s.id
  try {
    await musicApi.stopStation(s.id)
    if (playerState.source && playerState.source.kind === 'station' && playerState.source.id === s.id) stopAll()
    toast(`「${s.name}」已停播`, 'ok')
    await loadStations(true)
  } catch (e) { errToast(e) } finally { stationBusyId.value = '' }
}
async function deleteStation(s) {
  if (!confirm('删除电台「' + s.name + '」？')) return
  try {
    await musicApi.deleteStation(s.id)
    if (playerState.source && playerState.source.kind === 'station' && playerState.source.id === s.id) stopAll()
    toast('电台已删除', 'ok')
    await loadStations(true)
  } catch (e) { errToast(e) }
}
function playStationNow(s) {
  playStationState(s)
  toast(`正在播放电台「${s.name}」`, 'ok')
}
function fallbackCopy(text) {
  const ta = document.createElement('textarea')
  ta.value = text
  ta.style.position = 'fixed'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  ta.select()
  let ok = false
  try { ok = document.execCommand('copy') } catch (_) { ok = false }
  document.body.removeChild(ta)
  return ok
}
function copyStream(s) {
  const text = absUrl(s.stream_url)
  let done = false
  if (navigator.clipboard && window.isSecureContext) {
    navigator.clipboard.writeText(text).then(() => {
      toast('已复制流地址', 'ok')
    }, () => {
      if (fallbackCopy(text)) toast('已复制流地址', 'ok')
      else toast('复制失败，请手动复制下方地址', 'warn')
    })
    done = true
  }
  if (!done) {
    if (fallbackCopy(text)) toast('已复制流地址', 'ok')
    else toast('复制失败，请手动复制下方地址', 'warn')
  }
}

function play(list, t) { playTrack(t, list) }

async function fetchAllTracks() {
  const lib = await safe(musicApi.library('', 'all', false))
  return lib ? (lib.tracks || []) : []
}

async function playPlaylist(p) {
  const all = await fetchAllTracks()
  const items = all.filter(t => (p.track_ids || []).includes(t.id))
  if (!items.length) { toast('列表内曲目不在曲库中', 'warn'); return }
  playTrack(items[0], items)
}

async function openManage(p) {
  managePl.open = true
  managePl.id = p.id
  managePl.name = p.name
  managePl.tracks = []
  const all = await fetchAllTracks()
  managePl.tracks = (p.track_ids || []).map(id => {
    const t = all.find(x => x.id === id)
    return t ? { ...t, found: true } : { id, found: false }
  })
}

function playManage(t) {
  const list = managePl.tracks.filter(x => x.found)
  playTrack(t, list)
}

async function removeFromPlaylist(trackId) {
  const pl = playlists.value.find(x => x.id === managePl.id)
  if (!pl) return
  const ids = (pl.track_ids || []).filter(x => x !== trackId)
  try {
    await musicApi.updatePlaylist(pl.id, { track_ids: ids })
    managePl.tracks = managePl.tracks.filter(t => t.id !== trackId)
    await loadPlaylists()
    await loadStations(true)
    toast('已移除', 'ok')
  } catch (e) { errToast(e) }
}

function addToPlaylist(ev, trackId) {
  const plId = ev.target.value
  ev.target.value = ''
  if (!plId) return
  const pl = playlists.value.find(p => p.id === plId)
  if (!pl) return
  const ids = [...new Set([...(pl.track_ids || []), trackId])]
  musicApi.updatePlaylist(plId, { track_ids: ids })
    .then(() => { toast('已加入「' + pl.name + '」', 'ok'); loadPlaylists() })
    .catch(errToast)
}

function openPlaylistForm() { plForm.open = true; plForm.id = ''; plForm.name = '' }
function renamePlaylist(p) {
  plForm.open = true
  plForm.id = p.id
  plForm.name = p.name
}
async function savePlaylist() {
  try {
    if (plForm.id) await musicApi.updatePlaylist(plForm.id, { name: plForm.name })
    else await musicApi.addPlaylist(plForm.name, [])
    toast('播放列表已保存', 'ok')
    plForm.open = false
    await loadPlaylists()
  } catch (e) { errToast(e) }
}
async function deletePlaylist(p) {
  if (!confirm('删除播放列表「' + p.name + '」？')) return
  try {
    await musicApi.deletePlaylist(p.id)
    toast('列表已删除', 'ok')
    await loadPlaylists()
    await loadStations(true)
  } catch (e) { errToast(e) }
}

function openRadioForm() { radioForm.open = true; radioForm.id = ''; radioForm.name = ''; radioForm.url = ''; radioForm.description = '' }
function openRadioEdit(r) {
  radioForm.open = true
  radioForm.id = r.id
  radioForm.name = r.name
  radioForm.url = r.url || ''
  radioForm.description = r.description || ''
}
async function saveRadio() {
  try {
    const payload = { name: radioForm.name, url: radioForm.url, description: radioForm.description }
    if (radioForm.id) await musicApi.updateRadio(radioForm.id, payload)
    else await musicApi.addRadio(payload)
    toast('电台已保存', 'ok')
    radioForm.open = false
    await loadRadios()
  } catch (e) { errToast(e) }
}
async function deleteRadio(r) {
  if (!confirm('删除电台「' + r.name + '」？')) return
  try { await musicApi.deleteRadio(r.id); toast('电台已删除', 'ok'); await loadRadios() }
  catch (e) { errToast(e) }
}

function playRadio(r) { playRadioState(r) }
function stopRadio() { stopAll() }

async function saveOutput() {
  try { await musicApi.saveOutput(outMode.value); toast('输出模式已保存', 'ok') }
  catch (e) { errToast(e) }
}

const btBadge = computed(() => {
  const b = outputs.value && outputs.value.bluetooth
  if (!b || !b.available) return { text: '不可用', class: 'muted' }
  if (b.a2dp_ready) return { text: 'A2DP 就绪', class: 'ok' }
  return { text: b.powered ? '已开启 · 待配对' : '已关闭', class: 'warn' }
})

function modeText(m) { return m === 'browser' ? '浏览器' : m === 'usb' ? 'USB / 声卡' : '蓝牙' }

onMounted(() => {
  loadStations()
  loadLibrary()
  loadPlaylists()
  loadRadios()
  loadOutputs()
  pollTimer = setInterval(() => {
    if (document.visibilityState === 'visible') loadStations(true)
  }, 2000)
  tickTimer = setInterval(() => { nowTick.value = Date.now() / 1000 }, 500)
})
onUnmounted(() => {
  unmounted = true
  if (pollTimer) clearInterval(pollTimer)
  if (tickTimer) clearInterval(tickTimer)
})
</script>

<style scoped>
.station-main { border-color: rgba(45, 212, 191, .32); }
.station-main .card-title { flex-wrap: wrap; }
.station-heading { font-size: 16px; }
.station-form {
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 14px;
  margin-bottom: 14px;
}
.pl-picker {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 180px;
  overflow: auto;
  background: var(--bg-2);
  border: 1px solid var(--border);
  border-radius: 9px;
  padding: 10px;
}
.pl-check { font-size: 13px; color: var(--text); cursor: pointer; flex-wrap: wrap; }
.station-item {
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 14px;
  background: var(--card-2);
  margin-top: 12px;
  min-width: 0;
}
.station-title-wrap { min-width: 0; }
.station-name { font-size: 16px; font-weight: 700; word-break: break-word; }
.station-tags { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 6px; }
.station-desc { color: var(--text-dim); font-size: 13px; margin-top: 6px; white-space: pre-wrap; word-break: break-word; }
.now-box {
  margin-top: 12px;
  padding: 12px;
  border-radius: 10px;
  background: var(--bg-2);
  border: 1px solid var(--border);
  min-width: 0;
}
.now-box.stopped { opacity: .88; }
.now-label { font-size: 12px; color: var(--text-dim); }
.now-title { font-size: 16px; font-weight: 700; margin-top: 4px; word-break: break-word; }
.now-sub { color: var(--text-dim); font-size: 13px; margin-top: 2px; word-break: break-word; }
.now-meta { display: flex; justify-content: space-between; gap: 8px; font-size: 12px; color: var(--text-dim); margin-top: 4px; flex-wrap: wrap; }
.now-next { margin-top: 8px; font-size: 13px; color: var(--text-dim); word-break: break-word; }
.now-next strong { color: var(--text); }
.station-cols { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; margin-top: 12px; min-width: 0; }
.mini-title { font-size: 12px; color: var(--text-dim); margin-bottom: 4px; font-weight: 600; }
.mini-list { margin: 0; padding-left: 18px; font-size: 12.5px; color: var(--text); line-height: 1.7; word-break: break-word; }
.station-actions { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 12px; align-items: center; }
a.btn { text-decoration: none; }
a.btn:hover { text-decoration: none; }
.stream-url-row { display: flex; flex-wrap: wrap; gap: 4px 6px; align-items: baseline; margin-top: 10px; min-width: 0; }
.stream-url { color: var(--accent); word-break: break-all; overflow-wrap: anywhere; }
.legacy-card summary { cursor: pointer; font-weight: 600; font-size: 15px; display: flex; align-items: center; gap: 8px; flex-wrap: wrap; list-style: none; }
.legacy-card summary::-webkit-details-marker { display: none; }
.legacy-summary::before { content: '▸'; color: var(--text-dim); }
details[open] .legacy-summary::before { content: '▾'; }
@media (max-width: 700px) {
  .station-cols { grid-template-columns: 1fr; }
  .station-actions .btn { flex: 1 1 auto; }
  .station-item { padding: 12px; }
}
.file-hidden {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
  overflow: hidden;
  pointer-events: none;
}
.upload-drop {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 22px 16px;
  text-align: center;
  border: 1px dashed var(--border);
  border-radius: var(--radius);
  background: var(--bg-2);
  cursor: pointer;
  transition: border-color .15s, background .15s;
  -webkit-tap-highlight-color: transparent;
  touch-action: manipulation;
}
.upload-drop:hover,
.upload-drop.dragging {
  border-color: var(--accent);
  background: rgba(45, 212, 191, .07);
}
.upload-drop.disabled {
  opacity: .55;
  cursor: not-allowed;
  pointer-events: none;
}
.upload-arrow {
  font-size: 24px;
  line-height: 1;
  color: var(--accent);
}
.upload-title { font-size: 14px; color: var(--text-dim); }
.upload-title strong { color: var(--text); }
.upload-status { margin-top: 12px; }
.upload-progress-text { margin-bottom: 6px; }
.upload-result-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}
.upload-names {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.upload-err-row {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 10px;
  font-size: 12.5px;
  margin-top: 4px;
}
.upload-err-name { font-weight: 600; word-break: break-all; }
@media (max-width: 600px) {
  .upload-drop { padding: 18px 12px; }
  .upload-title { font-size: 13px; }
}
</style>
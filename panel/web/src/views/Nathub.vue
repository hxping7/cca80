<template>
  <div>
    <div class="page-head">
      <div>
        <h1>NatHub</h1>
        <div class="sub">设备互联平台入口配置与连通性检测</div>
      </div>
      <div class="btn-row">
        <button class="btn" @click="loadStatus" :disabled="checking"><span v-if="checking" class="spinner"></span> 检测连通性</button>
      </div>
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>

    <div class="grid-2">
      <div class="card">
        <div class="card-title">地址配置</div>
        <form @submit.prevent="save">
          <div class="form-group">
            <label>Web 控制台地址（http:// 或 https://，可留空）</label>
            <input v-model="form.web_url" placeholder="https://hub.example.com" />
          </div>
          <div class="form-group">
            <label>API 地址（http:// 或 https://，可留空）</label>
            <input v-model="form.api_url" placeholder="https://api.example.com" />
          </div>
          <div class="btn-row">
            <button class="btn btn-primary" type="submit" :disabled="busy">保存配置</button>
          </div>
          <div class="hint">保存后可点击「检测连通性」查看 Web / API 是否可达。</div>
        </form>
      </div>

      <div class="card">
        <div class="card-title">连通性检测</div>
        <template v-if="status">
          <div class="metric">
            <div class="metric-head"><span>Web 控制台</span><span>{{ reachText(status.web) }}</span></div>
            <div class="kv" style="margin-top:6px">
              <dt>地址</dt><dd class="mono">{{ status.web.url || '未配置' }}</dd>
              <dt>HTTP 状态</dt><dd>{{ status.web.http_status || '—' }}</dd>
              <dt>延迟</dt><dd>{{ status.web.latency_ms != null ? status.web.latency_ms + ' ms' : '—' }}</dd>
              <dt v-if="status.web.error">错误</dt><dd v-if="status.web.error" class="badge err">{{ status.web.error }}</dd>
            </div>
          </div>
          <div class="metric">
            <div class="metric-head"><span>API</span><span>{{ reachText(status.api) }}</span></div>
            <div class="kv" style="margin-top:6px">
              <dt>地址</dt><dd class="mono">{{ status.api.url || '未配置' }}</dd>
              <dt>HTTP 状态</dt><dd>{{ status.api.http_status || '—' }}</dd>
              <dt>延迟</dt><dd>{{ status.api.latency_ms != null ? status.api.latency_ms + ' ms' : '—' }}</dd>
              <dt v-if="status.api.error">错误</dt><dd v-if="status.api.error" class="badge err">{{ status.api.error }}</dd>
            </div>
          </div>
        </template>
        <div v-else class="empty">尚未检测</div>
      </div>
    </div>

    <div class="card">
      <div class="card-title">
        内嵌访问
        <div class="btn-row">
          <button class="btn btn-sm" :disabled="!embedUrl" @click="openExternal">新窗口打开</button>
          <button class="btn btn-sm" :disabled="!embedUrl" @click="reloadFrame">刷新</button>
          <button class="btn btn-sm" :disabled="!embedUrl" @click="fullscreen">全屏</button>
        </div>
      </div>
      <div ref="frameBox" class="frame-box">
        <iframe v-if="embedUrl" :key="frameKey" :src="embedUrl" class="frame" title="NatHub Web" allow="clipboard-read; clipboard-write"></iframe>
        <div v-else class="empty frame-empty">
          {{ placeholderText }}
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { nathubApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const busy = ref(false)
const checking = ref(false)
const error = ref('')
const form = reactive({ web_url: '', api_url: '' })
const status = ref(null)
const frameKey = ref(0)
const frameBox = ref(null)

const embedUrl = computed(() => {
  if (status.value && status.value.web && status.value.web.configured && status.value.web.reachable) {
    return status.value.web.url
  }
  return ''
})

const placeholderText = computed(() => {
  if (!status.value || !status.value.web || !status.value.web.configured) return '尚未配置 NatHub Web 地址，保存配置后可在此内嵌访问。'
  if (!status.value.web.reachable) return 'Web 地址当前不可达（' + (status.value.web.error || '网络错误') + '），未加载内嵌页面。'
  return ''
})

function reachText(s) {
  if (!s || !s.configured) return '未配置'
  return s.reachable ? '可达 ' + (s.latency_ms != null ? s.latency_ms + 'ms' : '') : '不可达'
}

async function loadConfig() {
  try {
    const cfg = await nathubApi.get()
    form.web_url = cfg.web_url || ''
    form.api_url = cfg.api_url || ''
  } catch (e) { error.value = e.message }
}

async function loadStatus() {
  checking.value = true
  error.value = ''
  try {
    status.value = await nathubApi.status()
  } catch (e) { error.value = e.message } finally { checking.value = false }
}

async function save() {
  busy.value = true
  try {
    await nathubApi.save(form.web_url.trim(), form.api_url.trim())
    toast('NatHub 配置已保存', 'ok')
    await loadStatus()
  } catch (e) { errToast(e) } finally { busy.value = false }
}

function openExternal() { if (embedUrl.value) window.open(embedUrl.value, '_blank', 'noopener') }
function reloadFrame() { frameKey.value++ }
function fullscreen() {
  if (frameBox.value && frameBox.value.requestFullscreen) frameBox.value.requestFullscreen()
}

onMounted(async () => { await loadConfig(); await loadStatus() })
</script>

<style scoped>
.frame-box {
  border: 1px solid var(--border); border-radius: 12px; overflow: hidden;
  background: var(--bg-2); min-height: 420px; position: relative;
}
.frame { width: 100%; height: 420px; border: none; background: #fff; }
.frame-empty { display: flex; align-items: center; justify-content: center; min-height: 420px; padding: 20px; }
</style>

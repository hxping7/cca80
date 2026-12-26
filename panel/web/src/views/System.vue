<template>
  <div>
    <div class="page-head">
      <div>
        <h1>系统状态</h1>
        <div class="sub">CPU、内存、交换分区、磁盘与服务运行情况</div>
      </div>
      <button class="btn" @click="load" :disabled="loading">
        <span v-if="loading" class="spinner"></span> 刷新
      </button>
    </div>

    <div v-if="error" class="alert err">
      <div class="alert-title">加载失败</div>{{ error }}
    </div>

    <div v-if="loading && !data" class="loading"><span class="spinner"></span> 正在读取系统状态…</div>

    <template v-else-if="data">
      <div class="grid-2">
        <div class="card">
          <div class="card-title">处理器</div>
          <div class="metric">
            <div class="metric-head"><span>负载均衡（1 / 5 / 15 分钟）</span><span>{{ loadText }}</span></div>
            <div class="progress"><div class="bar" :style="{ width: loadWidth }"></div></div>
          </div>
          <div class="metric">
            <div class="metric-head"><span>CPU 温度</span><span>{{ tempText }}</span></div>
            <div class="progress"><div class="bar" :class="tempClass" :style="{ width: tempWidth }"></div></div>
          </div>
          <dl class="kv" style="margin-top:16px">
            <dt>主机名</dt><dd>{{ data.hostname }}</dd>
            <dt>系统</dt><dd>{{ data.os }}</dd>
            <dt>内核</dt><dd class="mono">{{ data.kernel }}</dd>
            <dt>架构</dt><dd class="mono">{{ data.arch }}</dd>
            <dt>运行时长</dt><dd>{{ uptimeText }}</dd>
            <dt>当前时间</dt><dd class="mono">{{ data.time }}</dd>
          </dl>
        </div>

        <div class="card">
          <div class="card-title">内存 / 交换 / 磁盘</div>
          <div class="metric">
            <div class="metric-head"><span>内存</span><span>{{ memText }}</span></div>
            <div class="progress"><div class="bar" :class="barClass(data.memory.percent)" :style="{ width: data.memory.percent + '%' }"></div></div>
          </div>
          <div class="metric">
            <div class="metric-head"><span>交换分区</span><span>{{ swapText }}</span></div>
            <div class="progress"><div class="bar" :class="barClass(data.swap.percent)" :style="{ width: data.swap.percent + '%' }"></div></div>
          </div>
          <div class="metric">
            <div class="metric-head"><span>磁盘（{{ data.disk.path }}）</span><span>{{ diskText }}</span></div>
            <div class="progress"><div class="bar" :class="barClass(data.disk.percent)" :style="{ width: data.disk.percent + '%' }"></div></div>
          </div>
          <dl class="kv" style="margin-top:16px">
            <dt>内存可用</dt><dd>{{ fmtBytes(data.memory.available, memoryUnit) }} / {{ fmtBytes(data.memory.total, memoryUnit) }}</dd>
            <dt>磁盘可用</dt><dd>{{ fmtBytes(data.disk.available, diskUnit) }} / {{ fmtBytes(data.disk.total, diskUnit) }}</dd>
          </dl>
        </div>
      </div>

      <div class="card">
        <div class="card-title">服务状态</div>
        <div class="table-wrap">
          <table class="table">
            <thead>
              <tr><th>服务</th><th>状态</th><th>说明</th></tr>
            </thead>
            <tbody>
              <tr v-for="(v, k) in data.services" :key="k">
                <td class="mono">{{ k }}</td>
                <td><span class="badge" :class="svcClass(v)"><span class="dot" :class="svcDot(v)"></span>{{ v }}</span></td>
                <td>{{ svcDesc(k) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="card">
        <div class="card-title">面板信息</div>
        <dl class="kv">
          <dt>版本</dt><dd>{{ data.panel.version }}</dd>
          <dt>进程 PID</dt><dd class="mono">{{ data.panel.pid }}</dd>
          <dt>启动时间</dt><dd class="mono">{{ data.panel.started_at }}</dd>
        </dl>
      </div>
    </template>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { systemApi } from '../api.js'
import { fmtBytes, sizeUnit } from '../utils/format.js'

const loading = ref(false)
const data = ref(null)
const error = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    data.value = await systemApi.status()
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

const loadText = computed(() => {
  const l = data.value && data.value.load
  return l && l.length ? l.join(' / ') : '—'
})
const loadWidth = computed(() => {
  const l = data.value && data.value.load
  if (!l || !l.length) return '0%'
  const max = Math.max(...l, 1)
  return Math.min(100, max * 100) + '%'
})
const tempText = computed(() => {
  const t = data.value && data.value.cpu_temp_c
  return t == null ? '未读取到温度传感器' : t.toFixed(1) + ' ℃'
})
const tempWidth = computed(() => {
  const t = data.value && data.value.cpu_temp_c
  return t == null ? '0%' : Math.min(100, (t / 90) * 100) + '%'
})
const tempClass = computed(() => {
  const t = data.value && data.value.cpu_temp_c
  if (t == null) return ''
  return t >= 80 ? 'err' : t >= 65 ? 'warn' : ''
})
const uptimeText = computed(() => {
  const s = data.value && data.value.uptime_seconds
  if (!s) return '—'
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60)
  return (d ? d + ' 天 ' : '') + h + ' 时 ' + m + ' 分'
})
const memText = computed(() => data.value ? data.value.memory.percent.toFixed(1) + '%' : '—')
const swapText = computed(() => data.value ? data.value.swap.percent.toFixed(1) + '%' : '—')
const diskText = computed(() => data.value ? data.value.disk.percent.toFixed(1) + '%' : '—')

// 内存、磁盘按“总量”选单位，可用/总量两处用同一单位显示
const memoryUnit = computed(() => data.value ? sizeUnit(data.value.memory.total) : 0)
const diskUnit = computed(() => data.value ? sizeUnit(data.value.disk.total) : 0)
function barClass(p) { return p >= 90 ? 'err' : p >= 75 ? 'warn' : '' }
function svcClass(v) { return v === 'active' ? 'ok' : v === 'unknown' ? 'warn' : 'err' }
function svcDot(v) { return v === 'active' ? 'ok' : v === 'unknown' ? 'muted' : 'err' }
function svcDesc(k) {
  const map = {
    panel: '本管理面板进程',
    relayd: '三地址伪桥 relayd（伪桥规则不直接修改；管理 IP 可在「网络与 WiFi」页配置）',
    networkd: '系统网络服务',
    bluetooth: '蓝牙服务',
    proxy: '代理核心进程'
  }
  return map[k] || ''
}

onMounted(load)
</script>

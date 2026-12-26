<template>
  <div>
    <div class="page-head">
      <div>
        <h1>蓝牙</h1>
        <div class="sub">控制器电源、扫描，以及在列表中配对 / 连接 / 断开 / 移除配对</div>
      </div>
      <button class="btn" @click="load" :disabled="loading || scanning || !!actingMac"><span v-if="loading" class="spinner"></span> 刷新</button>
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>

    <div class="grid-2">
      <div class="card">
        <div class="card-title">
          控制器状态
          <span class="badge" :class="status && status.available ? (status.powered ? 'ok' : 'warn') : 'err'">
            {{ status && status.available ? (status.powered ? '已开启' : '已关闭') : '不可用' }}
          </span>
        </div>
        <template v-if="status">
          <dl class="kv">
            <dt>适配器</dt><dd class="mono">{{ status.hci || '—' }}</dd>
            <dt>名称</dt><dd>{{ status.name || '—' }}</dd>
            <dt>地址</dt><dd class="mono">{{ status.address || '—' }}</dd>
            <dt>正在扫描</dt><dd>{{ status.discovering ? '是' : '否' }}</dd>
            <dt v-if="status.error">错误</dt>
            <dd v-if="status.error" class="badge err">{{ status.error }}</dd>
          </dl>
          <div class="btn-row" style="margin-top:16px">
            <label class="switch">
              <input type="checkbox" :checked="status.powered" :disabled="!status.available || busy || scanning || !!actingMac" @change="onPower" />
              <span class="slider"></span>
            </label>
            <span>{{ status.powered ? '蓝牙已开启' : '蓝牙已关闭' }}</span>
          </div>
          <div v-if="!status.available" class="alert err" style="margin-top:14px">
            蓝牙控制器不可用：{{ status.error || '未检测到 hci 控制器或固件缺失' }}
          </div>
        </template>
        <div v-else class="empty">暂无状态数据</div>
      </div>

      <div class="card">
        <div class="card-title">
          设备列表
          <button class="btn btn-sm" @click="doScan" :disabled="actionBlocked">
            {{ scanning ? '扫描中…' : '扫描周边设备' }}
          </button>
        </div>
        <div class="hint" style="margin-bottom:10px">
          扫描结果包含已配对与周边可发现设备；可在列表直接<strong>配对 / 连接 / 断开 / 移除配对</strong>。配对成功后会自动信任设备；需要输入配对码或人工确认的设备若配对失败，请用 SSH 执行 <code>bluetoothctl</code> 交互配对。
          <span v-if="status && status.available && !status.powered">请先在左侧开启蓝牙电源后再扫描或操作设备。</span>
          <span v-else-if="status && !status.available">控制器不可用，无法扫描或操作设备。</span>
        </div>
        <div v-if="devices.length" class="table-wrap bt-table-wrap">
          <table class="table bt-device-table">
            <thead><tr><th>名称</th><th>MAC</th><th>状态</th><th>操作</th></tr></thead>
            <tbody>
              <tr v-for="d in devices" :key="d.mac">
                <td>{{ d.name || '(未命名)' }}</td>
                <td class="mono">{{ d.mac }}</td>
                <td>
                  <span v-if="d.connected" class="badge ok">已连接</span>
                  <span v-else-if="d.paired" class="badge info">已配对</span>
                  <span v-else class="badge muted">周边设备</span>
                </td>
                <td>
                  <div class="bt-actions">
                    <span v-if="actingMac === d.mac" class="bt-working" :data-action="actingAction">处理中…</span>
                    <template v-else>
                      <button v-if="!d.paired" class="btn btn-sm" :disabled="actionBlocked" @click="doPair(d)">配对</button>
                      <template v-else-if="!d.connected">
                        <button class="btn btn-sm" :disabled="actionBlocked" @click="doConnect(d)">连接</button>
                        <button class="btn btn-sm btn-danger" :disabled="actionBlocked" @click="doRemove(d)">移除配对</button>
                      </template>
                      <template v-else>
                        <button class="btn btn-sm" :disabled="actionBlocked" @click="doDisconnect(d)">断开</button>
                        <button class="btn btn-sm btn-danger" :disabled="actionBlocked" @click="doRemove(d)">移除配对</button>
                      </template>
                    </template>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="empty">暂无设备，点击「扫描周边设备」</div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { bluetoothApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const loading = ref(false)
const scanning = ref(false)
const busy = ref(false)
const actingMac = ref('')
const actingAction = ref('')
const error = ref('')
const status = ref(null)
const devices = ref([])

const actionBlocked = computed(() =>
  !status.value || !status.value.available || !status.value.powered || scanning.value || busy.value || !!actingMac.value
)

async function safe(p) { try { return await p } catch (e) { error.value = e.message; return null } }

async function load() {
  loading.value = true
  error.value = ''
  status.value = await safe(bluetoothApi.status())
  const dev = await safe(bluetoothApi.devices())
  if (dev) devices.value = dev.devices || []
  loading.value = false
}

async function onPower(e) {
  const on = e.target.checked
  busy.value = true
  try {
    const res = await bluetoothApi.power(on)
    status.value = res.status || res
    toast(on ? '蓝牙已开启' : '蓝牙已关闭', 'ok')
  } catch (err) { errToast(err) } finally { busy.value = false }
}

async function doScan() {
  scanning.value = true
  try {
    const res = await bluetoothApi.scan(8)
    devices.value = res.devices || []
    if (res.status) status.value = res.status
    toast('扫描完成，发现 ' + devices.value.length + ' 个设备', 'ok')
  } catch (e) { errToast(e) } finally { scanning.value = false }
}

function applyResult(res, fallbackMessage) {
  if (res && Array.isArray(res.devices)) devices.value = res.devices
  if (res && res.status) status.value = res.status
  toast((res && res.message) || fallbackMessage, 'ok')
}

async function runAction(kind, d, fn, fallbackMessage) {
  if (actingMac.value) return
  actingMac.value = d.mac
  actingAction.value = kind
  try {
    const res = await fn(d.mac)
    applyResult(res, fallbackMessage)
  } catch (e) {
    errToast(e)
  } finally {
    actingMac.value = ''
    actingAction.value = ''
  }
}

function doPair(d) {
  return runAction('pair', d, bluetoothApi.pair, '配对成功，已自动信任')
}

function doConnect(d) {
  return runAction('connect', d, bluetoothApi.connect, '连接成功')
}

function doDisconnect(d) {
  return runAction('disconnect', d, bluetoothApi.disconnect, '已断开连接')
}

function doRemove(d) {
  const label = d.name || d.mac
  if (!window.confirm(`确定移除配对设备「${label}」吗？\n移除后需要重新配对才能连接。`)) return
  return runAction('remove', d, bluetoothApi.remove, '已移除配对')
}

onMounted(load)
</script>

<style scoped>
.bt-table-wrap { max-width: 100%; overflow-x: auto; }
.bt-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; min-width: 120px; }
.bt-working { font-size: 12px; color: var(--text-dim); white-space: nowrap; }
@media (max-width: 700px) {
  .bt-device-table { min-width: 560px; }
}
</style>
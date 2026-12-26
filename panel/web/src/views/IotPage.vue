<template>
  <div class="iot-embed" ref="embedRoot" data-iot-embed>
    <div class="iot-view-host" ref="host"></div>
  </div>
</template>

<script setup>
// firerouterIoT 内嵌页面通用包装器：按当前 /iot/* 路由挂载对应的 vanilla 视图模块，
// 负责设置 Toast/弹窗挂载根、注册当前视图给 SSE 事件分发、以及卸载时 destroy/清理残留浮层。
import { ref, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import * as devices from '../iot/views/devices.js'
import * as rules from '../iot/views/rules.js'
import { view as logsView } from '../iot/views/logs.js'
import { view as settingsView } from '../iot/views/settings.js'
import { view as systemView } from '../iot/views/system.js'
import { setEmbedRoot, cleanupOverlays } from '../iot/ui.js'
import { setActiveIotView } from '../iot/sse.js'
import { store } from '../iot/store.js'
import { api } from '../iot/api.js'

const route = useRoute()
const embedRoot = ref(null)
const host = ref(null)
let currentView = null

function destroyCurrent() {
  if (currentView && typeof currentView.destroy === 'function') {
    try { currentView.destroy() } catch { /* ignore */ }
  }
  currentView = null
  setActiveIotView(null)
  cleanupOverlays(embedRoot.value)
}

function mountView() {
  if (!host.value) return
  destroyCurrent()
  const path = route.path
  let view = null
  if (path === '/iot/devices') {
    view = devices.list(host.value)
  } else if (/^\/iot\/devices\/[^/]+$/.test(path)) {
    view = devices.detail(host.value, String(route.params.id || ''))
  } else if (path === '/iot/rules') {
    view = rules.list(host.value)
  } else if (path === '/iot/rules/new') {
    view = rules.editor(host.value, null)
  } else if (/^\/iot\/rules\/[^/]+$/.test(path)) {
    view = rules.editor(host.value, String(route.params.id || ''))
  } else if (path === '/iot/logs') {
    view = logsView(host.value)
  } else if (path === '/iot/settings') {
    view = settingsView(host.value)
  } else if (path === '/iot/system') {
    view = systemView(host.value)
  } else {
    view = devices.list(host.value)
  }
  currentView = view || null
  setActiveIotView(currentView)
}

onMounted(async () => {
  setEmbedRoot(embedRoot.value)
  mountView()
  // 种子 store.me（SSO 会话信息），供系统/设置等视图展示；401 会触发面板登录跳转。
  try {
    const me = await api.get('/api/auth/me')
    if (me) store.setMe(me)
  } catch { /* 401 已由 api.js 处理 */ }
})

watch(
  () => route.fullPath,
  () => {
    if (!embedRoot.value) return
    nextTick(() => {
      if (!host.value) return
      setEmbedRoot(embedRoot.value)
      mountView()
    })
  }
)

onBeforeUnmount(() => {
  destroyCurrent()
  if (embedRoot.value) cleanupOverlays(embedRoot.value)
  setEmbedRoot(null)
  if (host.value) host.value.innerHTML = ''
})
</script>
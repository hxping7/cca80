<template>
  <div class="app-shell">
    <aside class="sidebar" :class="{ open: menuOpen }">
      <div class="brand">
        <img class="brand-logo" src="/icons/firerouter-mark.svg" alt="firerouter logo" width="34" height="34" />
        <div class="brand-text">
          <div class="brand-name">firerouter</div>
          <div class="brand-sub">Armbian 设备管理控制台</div>
        </div>
      </div>
      <nav class="nav">
        <template v-for="item in nav" :key="item.to || item.key">
          <div v-if="item.children" class="nav-subgroup">
            <button
              type="button"
              class="nav-subtoggle"
              :class="{ 'has-active': isGroupActive(item) }"
              :aria-expanded="isGroupOpen(item)"
              @click="toggleGroup(item)"
            >
              <span class="nav-icon">{{ item.icon }}</span>
              <span class="nav-subgroup-name">{{ item.label }}</span>
              <span class="nav-caret" :class="{ open: isGroupOpen(item) }" aria-hidden="true">▸</span>
            </button>
            <div v-show="isGroupOpen(item)" class="nav-subitems">
              <router-link
                v-for="child in item.children"
                :key="child.to"
                :to="child.to"
                custom
                v-slot="{ navigate }"
              >
                <a :href="child.to" :class="{ active: isPathActive(child.to) }" @click="go($event, navigate)">
                  <span class="nav-icon">{{ child.icon }}</span>{{ child.label }}
                </a>
              </router-link>
            </div>
          </div>
          <router-link
            v-else
            :to="item.to"
            custom
            v-slot="{ navigate }"
          >
            <a :href="item.to" :class="{ active: isPathActive(item.to) }" @click="go($event, navigate)">
              <span class="nav-icon">{{ item.icon }}</span>{{ item.label }}
            </a>
          </router-link>
        </template>
        <!-- firerouterIoT 已整合进面板 SPA：使用 router-link 进入同一套壳，不再整页跳独立 IoT 页面。 -->
        <div class="nav-group" aria-label="firerouterIoT 导航">
          <div class="nav-group-title">
            <span class="nav-icon">◈</span><span class="nav-group-name">firerouterIoT</span>
          </div>
          <router-link
            v-for="item in iotNav"
            :key="item.to"
            :to="item.to"
            custom
            v-slot="{ navigate }"
          >
            <a :href="item.to" :class="{ active: isPathActive(item.to) }" @click="go($event, navigate)">
              <span class="nav-icon">{{ item.icon }}</span>{{ item.label }}
            </a>
          </router-link>
        </div>
      </nav>
      <div class="sidebar-foot">
        <div>主机：{{ hostname || '—' }}</div>
        <div style="margin-top:4px">版本：{{ panelVersion || 'dev' }}</div>
      </div>
    </aside>

    <div class="app-main-wrap">
      <header class="topbar">
        <div class="topbar-left">
          <button class="btn btn-ghost menu-btn" @click="menuOpen = !menuOpen" aria-label="菜单">☰</button>
          <div style="font-weight: 600">{{ route.meta.title || '控制台' }}</div>
        </div>
        <div class="topbar-right">
          <span v-if="isIoTPage" id="iot-sse-status" class="iot-sse-pill" :class="sseConnected ? 'ok' : 'err'" :title="sseConnected ? 'firerouterIoT 实时通道已连接' : 'firerouterIoT 实时通道未连接'">
            <span class="iot-sse-dot" :class="sseConnected ? 'ok' : 'err'"></span>firerouterIoT 实时 · {{ sseConnected ? '已连接' : '未连接' }}
          </span>
          <span class="clock">{{ clock }}</span>
          <span>{{ authState.username }}</span>
          <button class="btn btn-sm" @click="openPwd">修改密码</button>
          <button class="btn btn-sm btn-danger" @click="doLogout">退出</button>
        </div>
      </header>

      <main class="app-main">
        <router-view />
      </main>

      <PlayerBar />
    </div>
  </div>

  <!-- 修改密码弹窗 -->
  <div v-if="pwdOpen" class="modal-mask" @click.self="pwdOpen = false">
    <div class="modal">
      <h3>修改密码</h3>
      <form @submit.prevent="submitPwd">
        <div class="form-group">
          <label>当前密码</label>
          <input type="password" v-model="pwd.old" autocomplete="current-password" required />
        </div>
        <div class="form-group">
          <label>新密码（≥ 6 位）</label>
          <input type="password" v-model="pwd.next" autocomplete="new-password" minlength="6" required />
        </div>
        <div class="form-group">
          <label>确认新密码</label>
          <input type="password" v-model="pwd.confirm" autocomplete="new-password" minlength="6" required />
        </div>
        <div v-if="pwdErr" class="alert err">{{ pwdErr }}</div>
        <div class="modal-actions">
          <button type="button" class="btn" @click="pwdOpen = false">取消</button>
          <button type="submit" class="btn btn-primary" :disabled="pwdBusy">保存</button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onBeforeUnmount, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { authState, logout, changePassword } from '../state/auth.js'
import { systemApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'
import PlayerBar from './PlayerBar.vue'
import { store, onStoreChange } from '../iot/store.js'
import { connectIoTSSE, closeIoTSSE } from '../iot/sse.js'

const route = useRoute()
const router = useRouter()

const nav = [
  { to: '/', icon: '▦', label: '磁贴桌面' },
  { to: '/system', icon: '⚙', label: '系统状态' },
  {
    key: 'settings', icon: '🛠', label: '系统设置',
    children: [
      { to: '/setup', icon: '✨', label: '初始化向导' },
      { to: '/ota', icon: '⤴', label: '固件升级' },
      { to: '/network', icon: '🌐', label: '网络与 WiFi' },
      { to: '/bluetooth', icon: '✱', label: '蓝牙' },
      { to: '/ssh', icon: '⌨', label: 'SSH 配置' }
    ]
  },
  { to: '/nathub', icon: '⬡', label: 'NatHub' },
  { to: '/shares', icon: '🗂', label: '共享管理' },
  { to: '/proxy', icon: '⇄', label: '代理管理' },
  { to: '/site', icon: '❖', label: '个人站点' },
  { to: '/music', icon: '♪', label: '音乐' }
]

const iotNav = [
  { to: '/iot/devices', icon: '📡', label: '设备' },
  { to: '/iot/rules', icon: '🧩', label: '规则' },
  { to: '/iot/logs', icon: '📋', label: '日志' },
  { to: '/iot/settings', icon: '🛠', label: '设置' },
  { to: '/iot/system', icon: '🖥', label: '系统' }
]

function isPathActive(to) {
  if (to === '/') return route.path === '/'
  return route.path === to || route.path.startsWith(to + '/')
}

// 子菜单展开状态：默认展开，进入子路由时自动展开，点击分组标题可折叠。
const openGroups = reactive({ settings: true })
function isGroupOpen(item) { return openGroups[item.key] !== false }
function toggleGroup(item) { openGroups[item.key] = !isGroupOpen(item) }
function isGroupActive(item) { return !!item.children && item.children.some((c) => isPathActive(c.to)) }
watch(() => route.path, () => {
  for (const item of nav) {
    if (isGroupActive(item)) openGroups[item.key] = true
  }
}, { immediate: true })

const isIoTPage = computed(() => route.path === '/iot' || route.path.startsWith('/iot/'))
const sseConnected = ref(!!(store.state.sse && store.state.sse.connected))
let unsubStore = null

const menuOpen = ref(false)
const hostname = ref('')
const panelVersion = ref('')
const clock = ref('')

let timer = null
function tick() {
  const d = new Date()
  clock.value = d.toLocaleTimeString('zh-CN', { hour12: false })
}

async function loadHost() {
  try {
    const s = await systemApi.status()
    hostname.value = s.hostname || ''
    panelVersion.value = (s.panel && s.panel.version) || ''
  } catch (e) {
    // 后端未就绪时顶栏保留默认值
  }
}

function closeMenu() { menuOpen.value = false }

// SPA 侧栏入口：普通左键走 Vue Router（不整页刷新），修饰键/中键保留浏览器新标签行为。
function go(e, navigate) {
  if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return
  e.preventDefault()
  navigate()
  closeMenu()
}

const pwdOpen = ref(false)
const pwdBusy = ref(false)
const pwdErr = ref('')
const pwd = reactive({ old: '', next: '', confirm: '' })

function openPwd() {
  pwd.old = ''; pwd.next = ''; pwd.confirm = ''
  pwdErr.value = ''
  pwdOpen.value = true
}

async function submitPwd() {
  if (pwd.next !== pwd.confirm) {
    pwdErr.value = '两次输入的新密码不一致'
    return
  }
  pwdBusy.value = true
  pwdErr.value = ''
  try {
    await changePassword(pwd.old, pwd.next)
    toast('密码已更新', 'ok')
    pwdOpen.value = false
  } catch (e) {
    pwdErr.value = e.message
    errToast(e)
  } finally {
    pwdBusy.value = false
  }
}

async function doLogout() {
  closeIoTSSE()
  await logout()
  store.reset()
  router.push('/login')
}

onMounted(() => {
  tick()
  timer = setInterval(tick, 1000)
  loadHost()
  window.addEventListener('auth-401', on401)
  sseConnected.value = !!(store.state.sse && store.state.sse.connected)
  unsubStore = onStoreChange((s) => { sseConnected.value = !!(s.sse && s.sse.connected) })
  // 仅在 firerouterIoT 路由建立 SSE，离开后关闭，避免长期占用浏览器同源连接（HTTP/1.1 每源 6 条）。
  syncIoTSSE(isIoTPage.value)
  stopSSEWatch = watch(isIoTPage, (on) => syncIoTSSE(on))
  // 整页跳转 / 进入 bfcache 时主动关闭 SSE，释放连接；从 bfcache 恢复时重新连接。
  window.addEventListener('pagehide', onPageHide)
  window.addEventListener('pageshow', onPageShow)
})
onBeforeUnmount(() => {
  clearInterval(timer)
  window.removeEventListener('auth-401', on401)
  window.removeEventListener('pagehide', onPageHide)
  window.removeEventListener('pageshow', onPageShow)
  if (stopSSEWatch) { stopSSEWatch(); stopSSEWatch = null }
  if (unsubStore) { unsubStore(); unsubStore = null }
  closeIoTSSE()
})

let stopSSEWatch = null
function syncIoTSSE(active) {
  if (active) connectIoTSSE()
  else closeIoTSSE()
}
function onPageHide() { closeIoTSSE() }
function onPageShow(ev) {
  if (ev && ev.persisted && isIoTPage.value) connectIoTSSE()
}

function on401(ev) {
  closeIoTSSE()
  authState.token = ''
  authState.username = ''
  authState.loggedIn = false
  let target = ev && ev.detail && typeof ev.detail.redirect === 'string' ? ev.detail.redirect : ''
  if (!target || !target.startsWith('/') || target.startsWith('//') || target.startsWith('/login')) {
    target = route.fullPath && route.fullPath !== '/' && !route.fullPath.startsWith('/login') ? route.fullPath : ''
  }
  const query = target && target !== '/' ? { redirect: target } : {}
  router.push({ path: '/login', query })
}
</script>

<style scoped>
.app-main-wrap {
  display: flex;
  flex-direction: column;
  min-height: 100vh;
}
.clock { font-variant-numeric: tabular-nums; }
.nav-group {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
/* 系统设置：可折叠子菜单（与 firerouterIoT 的 .nav-group 区分，避免影响既有冒烟断言） */
.nav-subgroup { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.nav-subtoggle {
  display: flex; align-items: center; gap: 11px; width: 100%;
  padding: 10px 12px; border-radius: 10px; border: 0;
  background: transparent; color: var(--text-dim); font-size: 13.5px;
  font-family: inherit; line-height: inherit; text-align: left; cursor: pointer;
}
.nav-subtoggle:hover { background: var(--card-2); color: var(--text); }
.nav-subtoggle.has-active { color: var(--accent); }
.nav-subtoggle .nav-icon { width: 20px; text-align: center; flex: 0 0 20px; }
.nav-subgroup-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.nav-caret { font-size: 12px; color: var(--text-dim); transition: transform .15s; flex: 0 0 auto; }
.nav-caret.open { transform: rotate(90deg); }
.nav-subitems {
  display: flex; flex-direction: column; gap: 4px;
  margin-left: 10px; padding-left: 10px;
  border-left: 1px dashed var(--border);
}
.nav-subitems a { padding: 8px 12px; font-size: 13px; }
.nav-group-title {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 6px 12px 4px;
  color: var(--accent);
  font-size: 12px;
  font-weight: 700;
  letter-spacing: .2px;
  min-width: 0;
}
.nav-group-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.nav-group-title .nav-icon { width: 20px; text-align: center; flex: 0 0 20px; }
.iot-sse-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 10px;
  border-radius: 999px;
  border: 1px solid var(--border);
  font-size: 12px;
  color: var(--text-dim);
  white-space: nowrap;
}
.iot-sse-pill.ok { color: var(--ok); border-color: rgba(52, 211, 153, .35); background: rgba(52, 211, 153, .08); }
.iot-sse-pill.err { color: var(--err); border-color: rgba(248, 113, 113, .35); background: rgba(248, 113, 113, .08); }
.iot-sse-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--text-faint); display: inline-block; }
.iot-sse-dot.ok { background: var(--ok); }
.iot-sse-dot.err { background: var(--err); }
@media (max-width: 900px) {
  .clock { display: none; }
}
/* 侧栏条目增多后允许纵向滚动，避免小屏（390px）溢出或裁切；保持 232px 宽度不横向溢出。 */
.sidebar { overflow-y: auto; overflow-x: hidden; }
</style>

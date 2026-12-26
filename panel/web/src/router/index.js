import { createRouter, createWebHistory } from 'vue-router'
import { authState, restoreSession } from '../state/auth.js'

import Layout from '../components/Layout.vue'
import Login from '../views/Login.vue'
import Dashboard from '../views/Dashboard.vue'
import System from '../views/System.vue'
import Network from '../views/Network.vue'
import Setup from '../views/Setup.vue'
import Ota from '../views/Ota.vue'
import Bluetooth from '../views/Bluetooth.vue'
import Ssh from '../views/Ssh.vue'
import Shares from '../views/Shares.vue'
import Nathub from '../views/Nathub.vue'
import Proxy from '../views/Proxy.vue'
import Site from '../views/Site.vue'
import Music from '../views/Music.vue'
import IotPage from '../views/IotPage.vue'

// 登录后站内回跳目标：保留 Login.vue 的安全校验规则，并把 /iot、/iot/（含旧 #/login）
// 归一为整合后的 /iot/devices。
function safeLoginRedirect(raw) {
  if (typeof raw !== 'string') return '/'
  const s = raw.trim()
  if (!s || !s.startsWith('/') || s.startsWith('//') || s.includes('\\') || /[\u0000-\u001f\u007f]/.test(s)) return '/'
  try {
    const u = new URL(s, window.location.origin)
    if (u.origin !== window.location.origin || u.pathname === '/login') return '/'
    if (u.pathname === '/iot' || u.pathname === '/iot/') return '/iot/devices' + u.search
    return u.pathname + u.search + u.hash
  } catch {
    return '/'
  }
}

const routes = [
  { path: '/login', name: 'login', component: Login, meta: { public: true, title: '登录' } },
  {
    path: '/',
    component: Layout,
    children: [
      { path: '', name: 'dashboard', component: Dashboard, meta: { title: '磁贴桌面' } },
      { path: 'system', name: 'system', component: System, meta: { title: '系统状态' } },
      { path: 'setup', name: 'setup', component: Setup, meta: { title: '初始化向导' } },
      { path: 'ota', name: 'ota', component: Ota, meta: { title: '固件升级' } },
      { path: 'network', name: 'network', component: Network, meta: { title: '网络与 WiFi' } },
      { path: 'bluetooth', name: 'bluetooth', component: Bluetooth, meta: { title: '蓝牙' } },
      { path: 'ssh', name: 'ssh', component: Ssh, meta: { title: 'SSH 配置' } },
      { path: 'shares', name: 'shares', component: Shares, meta: { title: '共享管理' } },
      { path: 'nathub', name: 'nathub', component: Nathub, meta: { title: 'NatHub' } },
      { path: 'proxy', name: 'proxy', component: Proxy, meta: { title: '代理管理' } },
      { path: 'site', name: 'site', component: Site, meta: { title: '个人站点' } },
      { path: 'music', name: 'music', component: Music, meta: { title: '音乐' } },
      // firerouterIoT：从独立 IoT 页面整合进面板 SPA 的五个模块（设备/规则/日志/设置/系统）。
      { path: 'iot', redirect: '/iot/devices' },
      { path: 'iot/devices', name: 'iot-devices', component: IotPage, meta: { title: 'firerouterIoT 设备', iotView: 'devices' } },
      { path: 'iot/devices/:id', name: 'iot-device-detail', component: IotPage, meta: { title: 'firerouterIoT 设备详情', iotView: 'device-detail' } },
      { path: 'iot/rules', name: 'iot-rules', component: IotPage, meta: { title: 'firerouterIoT 规则', iotView: 'rules' } },
      { path: 'iot/rules/new', name: 'iot-rule-new', component: IotPage, meta: { title: 'firerouterIoT 新建规则', iotView: 'rule-new' } },
      { path: 'iot/rules/:id', name: 'iot-rule-edit', component: IotPage, meta: { title: 'firerouterIoT 编辑规则', iotView: 'rule-edit' } },
      { path: 'iot/logs', name: 'iot-logs', component: IotPage, meta: { title: 'firerouterIoT 日志', iotView: 'logs' } },
      { path: 'iot/settings', name: 'iot-settings', component: IotPage, meta: { title: 'firerouterIoT 设置', iotView: 'settings' } },
      { path: 'iot/system', name: 'iot-system', component: IotPage, meta: { title: 'firerouterIoT 系统', iotView: 'system' } }
    ]
  },
  { path: '/:pathMatch(.*)*', redirect: '/' }
]

const router = createRouter({
  history: createWebHistory('/'),
  routes
})

let restoring = null

router.beforeEach(async (to) => {
  if (!authState.ready) {
    if (!restoring) restoring = restoreSession()
    await restoring
  }
  if (to.meta.public) {
    if (authState.loggedIn && to.name === 'login') {
      return safeLoginRedirect(typeof to.query.redirect === 'string' ? to.query.redirect : '/')
    }
    return true
  }
  if (!authState.loggedIn) {
    return { path: '/login', query: to.fullPath !== '/' ? { redirect: to.fullPath } : {} }
  }
  return true
})

router.afterEach((to) => {
  const page = to.meta && to.meta.title
  document.title = page ? `firerouter · ${page}` : 'firerouter · Armbian 设备管理控制台'
})

export default router

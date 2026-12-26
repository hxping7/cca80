// 面板内嵌 firerouterIoT 模块的站内导航桥。
// 原 IoT 独立页面使用 hash 路由（#/devices、#/rules/...）；整合进面板后统一走 Vue Router 的
// /iot/devices、/iot/rules、/iot/rules/new、/iot/rules/:id 等路径，不再使用 location.hash。

let navigator = null

// setIotNavigator 由面板 main.js 注入 router.push，避免模块之间循环依赖。
export function setIotNavigator(fn) {
  navigator = typeof fn === 'function' ? fn : null
}

// navigatePanel 通过面板 router 导航到站内路径。
export function navigatePanel(path) {
  if (!path) return
  if (navigator) {
    navigator(path)
    return
  }
  // 极端兜底（单测/未初始化时）：用 History API，不改变 hash。
  if (typeof window !== 'undefined' && window.history) {
    window.history.pushState({}, '', path)
    window.dispatchEvent(new PopStateEvent('popstate'))
  }
}

// legacyPath 把原 IoT hash 路径映射为面板路由路径。
export function legacyPath(hash) {
  let h = String(hash || '').trim()
  if (h.startsWith('#')) h = h.slice(1)
  if (!h.startsWith('/')) h = '/' + h
  if (h === '/devices') return '/iot/devices'
  if (h.startsWith('/devices/')) return '/iot/devices/' + h.slice('/devices/'.length)
  if (h === '/rules') return '/iot/rules'
  if (h === '/rules/new') return '/iot/rules/new'
  if (h.startsWith('/rules/')) return '/iot/rules/' + h.slice('/rules/'.length)
  if (h === '/logs') return '/iot/logs'
  if (h === '/settings') return '/iot/settings'
  if (h === '/system') return '/iot/system'
  return '/iot/devices'
}

// navigateLegacy 兼容视图内旧的 location.hash 跳转调用。
export function navigateLegacy(hash) {
  navigatePanel(legacyPath(hash))
}

// legacyHref 为 <a> 提供真实的面板路由 href（可右键/新标签打开）。
export function legacyHref(hash) {
  return legacyPath(hash)
}
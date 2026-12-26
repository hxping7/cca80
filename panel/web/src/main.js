import { createApp } from 'vue'
import App from './App.vue'
import router from './router/index.js'
import { setIotNavigator } from './iot/nav.js'
import './styles/global.css'
import './styles/iot-embed.css'

// firerouterIoT 内嵌视图的导航统一走面板 Vue Router（不再用 hash 路由）。
setIotNavigator((path) => router.push(path))

createApp(App).use(router).mount('#app')

// PWA Service Worker：仅生产构建且浏览器支持时注册；开发态不注册以免干扰热更新。
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => {})
  })
}

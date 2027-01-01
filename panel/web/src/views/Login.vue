<template>
  <div class="login-page">
    <div class="login-card card">
      <img class="brand-logo" src="/icons/firerouter-mark.svg" alt="firerouter logo" width="56" height="56" />
      <h1 class="brand-wordmark"><span class="fire">fire</span><span class="router">router</span></h1>
      <p class="sub">Armbian 设备管理控制台</p>
      <div v-if="notice" class="alert info login-notice" data-login-notice>{{ notice }}</div>
      <form @submit.prevent="submit">
        <div class="form-group">
          <label>用户名</label>
          <input v-model="username" type="text" autocomplete="username" required autofocus />
        </div>
        <div class="form-group">
          <label>密码</label>
          <input v-model="password" type="password" autocomplete="current-password" required />
        </div>
        <div v-if="error" class="alert err">{{ error }}</div>
        <button class="btn btn-primary login-btn" :disabled="busy">
          {{ busy ? '登录中…' : '登 录' }}
        </button>
      </form>
      <p class="foot-hint">默认账号 admin；首次登录后请及时在顶部修改密码</p>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { login } from '../state/auth.js'
import { setupApi } from '../api.js'
import { errToast } from '../utils/toast.js'

const route = useRoute()
const router = useRouter()

const username = ref('admin')
const password = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')

onMounted(() => {
  try {
    const msg = sessionStorage.getItem('firerouter_login_notice') || ''
    if (msg) {
      notice.value = msg
      sessionStorage.removeItem('firerouter_login_notice')
    }
  } catch (_) {}
})

// 只接受站内相对路径，拒绝外站、协议相对地址（//evil）、反斜杠与控制字符，避免开放重定向。
function safeRedirect(raw) {
  if (typeof raw !== 'string') return '/'
  const s = raw.trim()
  if (!s || !s.startsWith('/') || s.startsWith('//') || s.includes('\\') || /[\u0000-\u001f\u007f]/.test(s)) return '/'
  try {
    const u = new URL(s, window.location.origin)
    if (u.origin !== window.location.origin || u.pathname === '/login') return '/'
    // firerouterIoT 已整合进面板 SPA：/iot、/iot/（以及旧的 /iot/#/login）统一落到 /iot/devices。
    if (u.pathname === '/iot' || u.pathname === '/iot/') return '/iot/devices' + u.search
    return u.pathname + u.search + u.hash
  } catch {
    return '/'
  }
}

async function submit() {
  busy.value = true
  error.value = ''
  try {
    await login(username.value.trim(), password.value)
    let redirect = safeRedirect(typeof route.query.redirect === 'string' ? route.query.redirect : '/')
    // 通用首启镜像尚未配置 WiFi 时，首次登录默认落到初始化向导。
    if (redirect === '/') {
      try {
        const st = await setupApi.status()
        if (st && st.setup_required) redirect = '/setup'
      } catch (e) {
        // 状态接口异常不阻塞登录，用户仍可进入面板手动打开初始化向导
      }
    }
    // 面板内所有站内页面（含 /iot/*）统一走 Vue Router，不再整页跳转独立 IoT 页面。
    router.push(redirect || '/')
  } catch (e) {
    error.value = e.message
    errToast(e)
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.login-page {
  min-height: 100vh;
  display: flex; align-items: center; justify-content: center;
  background: radial-gradient(1200px 700px at 70% -10%, #16263d 0%, var(--bg) 55%);
  padding: 20px;
}
.login-card {
  width: 100%; max-width: 380px;
  box-sizing: border-box;
  text-align: center; padding: 30px 26px;
}
.login-card .brand-logo {
  display: block;
  width: 56px; height: 56px; border-radius: 14px; margin: 0 auto 14px;
  background: transparent;
  box-shadow: 0 8px 24px rgba(251, 146, 60, 0.18), 0 0 0 1px rgba(45, 212, 191, 0.18);
}
.login-card h1.brand-wordmark {
  font-size: 30px; font-weight: 700; line-height: 1.15; letter-spacing: -0.6px;
  margin-bottom: 5px;
}
.brand-wordmark .fire {
  background: linear-gradient(135deg, #ffd166 0%, #fb923c 55%, #f43f5e 100%);
  -webkit-background-clip: text; background-clip: text;
  color: transparent;
}
.brand-wordmark .router { color: #eef4ff; }
.login-card .sub { color: var(--text-dim); font-size: 13px; margin-bottom: 22px; }
.login-notice { margin-bottom: 14px; text-align: left; }
.login-card form { text-align: left; }
.login-card label { display: block; text-align: left; }
/* 用户名与密码框统一走同一套盒模型，避免浏览器默认 input 样式造成宽度/高度错位 */
.login-card input {
  display: block;
  width: 100%;
  box-sizing: border-box;
  height: 40px;
  padding: 9px 11px;
  border: 1px solid var(--border);
  border-radius: 9px;
  font-family: inherit;
  font-size: 13.5px;
  line-height: 20px;
  color: var(--text);
  background: var(--bg-2);
}
.login-card input:focus {
  outline: none;
  border-color: var(--accent-2);
  box-shadow: 0 0 0 3px rgba(20, 184, 166, 0.18);
}
.login-btn { width: 100%; box-sizing: border-box; min-height: 40px; margin-top: 6px; padding: 10px; }
.foot-hint {
  margin: 16px auto 0;
  max-width: 100%;
  font-size: 12px;
  line-height: 1.65;
  color: var(--text-faint);
  text-align: center;
  overflow-wrap: anywhere;
  word-break: break-word;
}
</style>

import { reactive } from 'vue'
import { authApi, ApiError } from '../api.js'

// 认证状态：token 仅存内存；Cookie 由后端 HttpOnly 下发，刷新页面后通过 /api/auth/me 恢复会话。
export const authState = reactive({
  token: '',
  username: '',
  ready: false,   // 是否已完成启动期会话恢复
  loggedIn: false
})

export async function login(username, password) {
  const data = await authApi.login(username, password)
  authState.token = data.token || ''
  authState.username = (data.user && data.user.username) || username
  authState.loggedIn = true
  return data
}

export async function restoreSession() {
  try {
    const me = await authApi.me()
    authState.username = me.username || ''
    authState.loggedIn = true
  } catch (e) {
    authState.token = ''
    authState.username = ''
    authState.loggedIn = false
  } finally {
    authState.ready = true
  }
}

export async function logout() {
  try {
    await authApi.logout()
  } catch (e) {
    // 忽略登出接口异常，本地状态仍清理
  }
  authState.token = ''
  authState.username = ''
  authState.loggedIn = false
}

export async function changePassword(oldPassword, newPassword) {
  await authApi.changePassword(oldPassword, newPassword)
}

export { ApiError }

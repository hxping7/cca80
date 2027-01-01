<template>
  <div class="shares-page" data-shares-page>
    <div class="page-head">
      <div>
        <h1>共享管理</h1>
        <div class="sub">统一配置共享用户、共享目录与权限：<b>配置一次，Samba（SMB）与 WebDAV 同时生效</b>。</div>
      </div>
      <button class="btn" data-shares-refresh @click="load" :disabled="loading || !!busy">
        <span v-if="loading" class="spinner"></span> 刷新
      </button>
    </div>

    <div v-if="error" class="alert err" data-shares-error>
      <div class="alert-title">加载失败</div>{{ error }}
    </div>

    <div class="alert info shares-intro">
      <div class="alert-title">一套账号与目录，两种访问协议</div>
      在下方添加的「共享用户」（同一用户名 + 密码）和「共享目录」（名称即 SMB 共享名与 WebDAV 路径）会同时用于 Samba 与 WebDAV，无需分别配置。
      <ul class="shares-intro-list">
        <li><b>Samba（SMB）</b>：Windows 资源管理器访问 <span class="mono">\\{{ host }}\&lt;共享名&gt;</span>；macOS 访达「前往 → 连接服务器」输入 <span class="mono">smb://{{ host }}/&lt;共享名&gt;</span>。</li>
        <li><b>WebDAV</b>：客户端访问 <span class="mono">http://{{ host }}:{{ webdavPort }}/&lt;共享名&gt;/</span>（HTTP Basic 认证，账号密码同上；HTTP 为明文传输，建议仅在可信内网使用）。</li>
        <li>配置文件仅保存密码的加盐哈希（<span class="mono">{{ (status && status.config_file) || '/etc/firerouter/shares/config.json' }}</span>），不保存也不回显明文密码。</li>
      </ul>
    </div>

    <div v-if="status && status.error" class="alert warn" data-shares-status-warning>
      <div class="alert-title">共享配置状态提示</div>{{ status.error }}
    </div>

    <!-- 协议与运行状态 -->
    <section class="card">
      <div class="card-title">
        协议与运行状态
        <span v-if="status" class="badge" :class="statusBadge.class" data-shares-overall-badge>{{ statusBadge.text }}</span>
      </div>
      <template v-if="status">
        <div class="grid-2 shares-proto-grid">
          <div class="shares-proto-box">
            <div class="shares-proto-head">
              <div class="shares-proto-name">Samba（SMB）</div>
              <span class="badge" :class="status.samba_supported ? (status.samba_active ? 'ok' : 'warn') : 'err'" data-shares-samba-badge>
                {{ !status.samba_supported ? '未安装' : (status.samba_active ? '运行中' : (status.samba_enabled ? '已启用未运行' : '已停止')) }}
              </span>
            </div>
            <label class="shares-switch-line">
              <input v-model="settings.samba_enabled" type="checkbox" data-shares-samba-enabled :disabled="!status.samba_supported || !!busy" />
              <span>启用 Samba 共享（端口 445，由 <span class="mono">smbd</span> 提供）</span>
            </label>
            <div v-if="!status.samba_supported" class="hint">当前系统未安装 Samba（smbd / pdbedit / testparm），请先在板端安装 <span class="mono">samba</span> 与 <span class="mono">samba-common-bin</span>。</div>
            <div v-else class="hint">Samba 配置由面板托管到 <span class="mono">/etc/samba/smb.conf</span>，仅开放 SMB2+，禁止匿名/来宾访问。</div>
          </div>

          <div class="shares-proto-box">
            <div class="shares-proto-head">
              <div class="shares-proto-name">WebDAV</div>
              <span class="badge" :class="status.webdav_supported ? (status.webdav_active ? 'ok' : 'warn') : 'err'" data-shares-webdav-badge>
                {{ !status.webdav_supported ? '未安装' : (status.webdav_active ? '运行中' : (status.webdav_enabled ? '已启用未运行' : '已停止')) }}
              </span>
            </div>
            <label class="shares-switch-line">
              <input v-model="settings.webdav_enabled" type="checkbox" data-shares-webdav-enabled :disabled="!status.webdav_supported || !!busy" />
              <span>启用独立 WebDAV 服务（<span class="mono">firerouter-webdav</span>）</span>
            </label>
            <div v-if="!status.webdav_supported" class="hint">未找到 WebDAV 服务程序（<span class="mono">/opt/firerouter/panel/firerouter-webdav</span>），请重新安装/升级面板固件。</div>
            <div v-else class="hint">与 Samba 共用同一批用户、共享目录与只读/读写权限；修改配置后服务自动重载。</div>
          </div>
        </div>

        <form class="shares-settings-form" @submit.prevent="saveSettings">
          <div class="form-group shares-port-group">
            <label>WebDAV 监听端口（1–65535；避免 22 / 53 / 80 / 137–139 / 443 / 445 / 1883 / 1900 / 5353 / 8090）</label>
            <input
              v-model.number="settings.webdav_port"
              type="number"
              min="1"
              max="65535"
              step="1"
              data-shares-webdav-port
              :disabled="!status.webdav_supported || !!busy"
            />
          </div>
          <div class="btn-row">
            <button class="btn btn-primary" type="submit" data-shares-settings-save :disabled="!!busy || !status.samba_supported && !status.webdav_supported">
              {{ busy === 'settings' ? '正在应用…' : '保存协议设置' }}
            </button>
            <span class="hint">保存后会校验配置并启动/停止或重载对应服务；失败时自动回滚到原配置。</span>
          </div>
        </form>
      </template>
      <div v-else class="empty">暂无状态数据</div>
    </section>

    <!-- 共享用户 -->
    <section class="card" style="margin-top:16px">
      <div class="card-title">
        <span>共享用户 <span class="badge" :class="users.length ? 'ok' : 'muted'" data-shares-users-count>{{ users.length }} 个</span></span>
        <button class="btn btn-primary btn-sm" data-shares-user-add :disabled="!!busy" @click="openCreateUser">＋ 添加用户</button>
      </div>
      <div class="hint" style="margin-bottom:10px">
        同一账号同时用于 Samba 与 WebDAV 登录。用户名须以小写字母开头（2–32 位，可含小写字母、数字、<span class="mono">_</span>、<span class="mono">-</span>），密码 8–128 位；密码只写入系统哈希库，不会回显。
      </div>
      <div v-if="users.length" class="table-wrap shares-table-wrap">
        <table class="table shares-user-table">
          <thead>
            <tr><th>用户名</th><th>密码</th><th>已授权共享</th><th>操作</th></tr>
          </thead>
          <tbody>
            <tr v-for="u in users" :key="u.username" :data-share-user-row="u.username">
              <td>
                <span class="badge accent">{{ u.username }}</span>
                <span class="hint shares-inline-hint">SMB + WebDAV</span>
              </td>
              <td>
                <span class="badge" :class="u.password_set ? 'ok' : 'warn'">{{ u.password_set ? '已设置' : '未设置' }}</span>
              </td>
              <td>
                <span v-if="userShareNames(u.username).length" class="shares-tags">
                  <span v-for="s in userShareNames(u.username)" :key="s" class="badge info">{{ s }}</span>
                </span>
                <span v-else class="hint">未加入任何共享</span>
              </td>
              <td>
                <div class="btn-row shares-actions">
                  <button class="btn btn-sm" :data-share-user-password="u.username" :disabled="!!busy" @click="openResetPassword(u)">重置密码</button>
                  <button class="btn btn-sm btn-danger" :data-share-user-delete="u.username" :disabled="!!busy" @click="removeUser(u)">删除</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty" data-shares-users-empty>尚未添加共享用户。添加用户后即可为其分配共享目录的只读/读写权限。</div>
    </section>

    <!-- 共享目录 -->
    <section class="card" style="margin-top:16px">
      <div class="card-title">
        <span>共享目录 <span class="badge" :class="shares.length ? 'ok' : 'muted'" data-shares-shares-count>{{ shares.length }} 个</span></span>
        <button class="btn btn-primary btn-sm" data-share-add :disabled="!!busy" @click="openCreateShare">＋ 新建共享</button>
      </div>
      <div class="hint" style="margin-bottom:10px">
        每个共享会同时发布为 Samba 共享（<span class="mono">\\{{ host }}\&lt;名称&gt;</span>）和 WebDAV 目录（<span class="mono">http://{{ host }}:{{ webdavPort }}/&lt;名称&gt;/</span>）。
        目录路径必须为绝对路径（例如 <span class="mono">/srv/shares/media</span>，不存在会自动创建）；同一共享可按用户分别设置「只读」或「读写」。
      </div>
      <div v-if="shares.length" class="table-wrap shares-table-wrap">
        <table class="table shares-share-table">
          <thead>
            <tr><th>名称 / 访问地址</th><th>路径</th><th>备注</th><th>用户权限</th><th>操作</th></tr>
          </thead>
          <tbody>
            <tr v-for="sh in shares" :key="sh.id" :data-share-row="sh.name">
              <td class="shares-name-cell">
                <div class="shares-name">{{ sh.name }}</div>
                <div class="mono shares-url-line" :data-share-smb-url="sh.name">\\{{ host }}\{{ sh.name }}</div>
                <div class="mono shares-url-line" :data-share-webdav-url="sh.name">http://{{ host }}:{{ webdavPort }}/{{ sh.name }}/</div>
              </td>
              <td class="mono shares-path-cell">{{ sh.path }}</td>
              <td class="shares-comment-cell">{{ sh.comment || '—' }}</td>
              <td>
                <div class="shares-tags">
                  <span v-for="a in aclList(sh)" :key="a.username" class="badge" :class="a.access === 'rw' ? 'ok' : 'info'" :data-share-acl-badge="sh.name + ':' + a.username">
                    {{ a.username }} · {{ a.access === 'rw' ? '读写' : '只读' }}
                  </span>
                  <span v-if="!aclList(sh).length" class="badge warn">未分配用户</span>
                </div>
              </td>
              <td>
                <div class="btn-row shares-actions">
                  <button class="btn btn-sm" :data-share-edit="sh.name" :disabled="!!busy" @click="openEditShare(sh)">编辑</button>
                  <button class="btn btn-sm btn-danger" :data-share-delete="sh.name" :disabled="!!busy" @click="removeShare(sh)">删除</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty" data-shares-empty>尚未创建共享目录。请先添加共享用户，再点击「新建共享」。</div>
    </section>

    <!-- 用户弹窗：添加 / 重置密码 -->
    <div v-if="userModal.open" class="modal-mask" @click.self="closeUserModal">
      <div class="modal share-modal" role="dialog" aria-modal="true" data-share-user-modal>
        <h3>{{ userModal.mode === 'create' ? '添加共享用户' : '重置密码：' + userModal.username }}</h3>
        <form @submit.prevent="submitUser">
          <div v-if="userModal.mode === 'create'" class="form-group">
            <label>用户名（小写字母开头，2–32 位，可含小写字母、数字、_、-）</label>
            <input
              v-model.trim="userModal.username"
              type="text"
              class="mono"
              autocomplete="off"
              placeholder="例如 alice"
              data-share-user-username
              :disabled="!!busy"
            />
          </div>
          <div v-else class="form-group">
            <label>用户名</label>
            <div><span class="badge accent">{{ userModal.username }}</span></div>
          </div>
          <div class="form-row">
            <div class="form-group">
              <label>{{ userModal.mode === 'create' ? '密码（8–128 位）' : '新密码（8–128 位）' }}</label>
              <input
                v-model="userModal.password"
                type="password"
                autocomplete="new-password"
                placeholder="至少 8 位"
                data-share-user-password-input
                :disabled="!!busy"
              />
            </div>
            <div class="form-group">
              <label>确认密码</label>
              <input
                v-model="userModal.password2"
                type="password"
                autocomplete="new-password"
                placeholder="再次输入"
                data-share-user-password2
                :disabled="!!busy"
              />
            </div>
          </div>
          <div class="hint">该密码同时用于 Samba 与 WebDAV 登录，保存后立即生效；密码不会回显，也不会写入面板日志。</div>
          <div v-if="modalError" class="alert err shares-modal-error" data-share-modal-error>{{ modalError }}</div>
          <div class="modal-actions">
            <button type="button" class="btn" data-share-user-cancel :disabled="!!busy" @click="closeUserModal">取消</button>
            <button type="submit" class="btn btn-primary" data-share-user-submit :disabled="!!busy">
              {{ busy === 'user' ? '正在保存…' : (userModal.mode === 'create' ? '添加用户' : '保存新密码') }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <!-- 共享目录弹窗：新建 / 编辑 -->
    <div v-if="shareModal.open" class="modal-mask" @click.self="closeShareModal">
      <div class="modal share-modal share-modal-wide" role="dialog" aria-modal="true" data-share-modal>
        <h3>{{ shareModal.mode === 'create' ? '新建共享目录' : '编辑共享：' + shareModal.originalName }}</h3>
        <form @submit.prevent="submitShare">
          <div class="form-row">
            <div class="form-group">
              <label>共享名称（小写字母或数字开头，1–32 位，可含小写字母、数字、_、-）</label>
              <input
                v-model.trim="shareModal.name"
                type="text"
                class="mono"
                autocomplete="off"
                placeholder="例如 media"
                data-share-name
                :disabled="!!busy"
                @input="onShareNameInput"
              />
              <div class="hint">名称同时作为 SMB 共享名和 WebDAV URL 路径，创建后也可修改。</div>
            </div>
            <div class="form-group">
              <label>目录路径（绝对路径，不存在会自动创建）</label>
              <input
                v-model.trim="shareModal.path"
                type="text"
                class="mono"
                autocomplete="off"
                placeholder="/srv/shares/media"
                data-share-path
                :disabled="!!busy"
                @input="shareModal.pathTouched = true"
              />
              <div class="hint">禁止根目录及系统目录（<span class="mono">/etc</span>、<span class="mono">/usr</span>、<span class="mono">/var/lib/firerouter/panel</span> 等）。</div>
            </div>
          </div>
          <div class="form-group">
            <label>备注（可选，单行，最多 120 字符）</label>
            <input
              v-model.trim="shareModal.comment"
              type="text"
              maxlength="120"
              autocomplete="off"
              placeholder="例如 家庭影音资料"
              data-share-comment
              :disabled="!!busy"
            />
          </div>

          <div class="form-group">
            <label>用户权限（同一权限同时作用于 Samba 与 WebDAV；至少为 1 个用户分配权限）</label>
            <div v-if="!users.length" class="alert warn shares-modal-note" data-share-no-users>
              还没有共享用户，请先取消并添加共享用户，再创建共享目录。
            </div>
            <div v-else class="table-wrap shares-acl-wrap">
              <table class="table shares-acl-table">
                <thead><tr><th>用户</th><th>权限</th></tr></thead>
                <tbody>
                  <tr v-for="u in users" :key="u.username">
                    <td><span class="badge accent">{{ u.username }}</span></td>
                    <td>
                      <select v-model="shareModal.acl[u.username]" :data-share-acl-select="u.username" :disabled="!!busy">
                        <option value="">无权限</option>
                        <option value="ro">只读（可浏览/下载，不可修改）</option>
                        <option value="rw">读写（可上传/修改/删除）</option>
                      </select>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <div class="hint">「只读」用户仅可使用浏览、读取、下载与列目录；写操作（上传、改名、删除、建目录等）会被 Samba 与 WebDAV 同时拒绝。</div>
          </div>

          <div v-if="modalError" class="alert err shares-modal-error" data-share-modal-error>{{ modalError }}</div>
          <div class="modal-actions">
            <button type="button" class="btn" data-share-cancel :disabled="!!busy" @click="closeShareModal">取消</button>
            <button type="submit" class="btn btn-primary" data-share-submit :disabled="!!busy || !users.length">
              {{ busy === 'share' ? '正在保存…' : (shareModal.mode === 'create' ? '创建共享' : '保存修改') }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { sharesApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const loading = ref(false)
const busy = ref('')
const error = ref('')
const status = ref(null)
const modalError = ref('')

const settings = reactive({ samba_enabled: false, webdav_enabled: false, webdav_port: 8081 })
const userModal = reactive({ open: false, mode: 'create', username: '', password: '', password2: '' })
const shareModal = reactive({
  open: false, mode: 'create', id: '', originalName: '', name: '', path: '', comment: '',
  acl: {}, pathTouched: false
})

const host = computed(() => {
  const h = (typeof window !== 'undefined' && window.location && window.location.hostname) || ''
  return h || '192.168.1.253'
})
const webdavPort = computed(() => {
  const p = status.value && status.value.webdav_port
  if (p) return p
  return Number(settings.webdav_port) || 8081
})
const users = computed(() => (status.value && Array.isArray(status.value.users) ? status.value.users : []))
const shares = computed(() => (status.value && Array.isArray(status.value.shares) ? status.value.shares : []))
const statusBadge = computed(() => {
  const s = status.value
  if (!s) return { text: '未知', class: 'muted' }
  const items = []
  if (s.samba_enabled) items.push({ name: 'SMB', active: s.samba_active, supported: s.samba_supported })
  if (s.webdav_enabled) items.push({ name: 'WebDAV', active: s.webdav_active, supported: s.webdav_supported })
  if (!items.length) return { text: '全部未启用', class: 'muted' }
  if (items.every((x) => x.active && x.supported)) return { text: items.map((x) => x.name).join(' + ') + ' 运行中', class: 'ok' }
  if (items.some((x) => !x.supported || !x.active)) return { text: '部分服务异常', class: 'warn' }
  return { text: '已启用', class: 'info' }
})

function applyStatus(st, syncSettings) {
  if (!st) return
  status.value = st
  if (syncSettings) {
    settings.samba_enabled = !!st.samba_enabled && !!st.samba_supported
    settings.webdav_enabled = !!st.webdav_enabled && !!st.webdav_supported
    settings.webdav_port = st.webdav_port || 8081
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const st = await sharesApi.status()
    applyStatus(st, true)
  } catch (e) {
    error.value = e.message || '无法读取共享管理状态'
  } finally {
    loading.value = false
  }
}

function userShareNames(username) {
  return shares.value
    .filter((s) => s.acl && s.acl[username])
    .map((s) => s.name + '（' + (s.acl[username] === 'rw' ? '读写' : '只读') + '）')
}

function aclList(sh) {
  if (!sh || !sh.acl) return []
  return Object.keys(sh.acl)
    .filter((u) => sh.acl[u] === 'ro' || sh.acl[u] === 'rw')
    .sort()
    .map((u) => ({ username: u, access: sh.acl[u] }))
}

// ---------- 协议设置 ----------
const RESERVED_PORTS = [22, 53, 67, 68, 80, 137, 138, 139, 443, 445, 1883, 1900, 5353, 8090]
async function saveSettings() {
  if (busy.value) return
  const port = Number(settings.webdav_port)
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    errToast(new Error('WebDAV 端口需为 1–65535 的整数'))
    return
  }
  if (RESERVED_PORTS.includes(port)) {
    errToast(new Error('WebDAV 端口不能使用系统/面板保留端口：' + port))
    return
  }
  if (settings.webdav_enabled && status.value && !status.value.webdav_supported) {
    errToast(new Error('当前系统未安装 WebDAV 服务，无法启用'))
    return
  }
  if (settings.samba_enabled && status.value && !status.value.samba_supported) {
    errToast(new Error('当前系统未安装 Samba，无法启用'))
    return
  }
  busy.value = 'settings'
  try {
    const res = await sharesApi.setSettings({
      samba_enabled: !!settings.samba_enabled,
      webdav_enabled: !!settings.webdav_enabled,
      webdav_port: port
    })
    applyStatus(res && res.status, true)
    toast((res && res.message) || '共享协议设置已保存', 'ok')
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = ''
  }
}

// ---------- 用户 ----------
function openCreateUser() {
  modalError.value = ''
  Object.assign(userModal, { open: true, mode: 'create', username: '', password: '', password2: '' })
}
function openResetPassword(u) {
  modalError.value = ''
  Object.assign(userModal, { open: true, mode: 'password', username: u.username, password: '', password2: '' })
}
function closeUserModal() {
  if (busy.value) return
  userModal.open = false
  modalError.value = ''
}
async function submitUser() {
  if (busy.value) return
  modalError.value = ''
  const username = (userModal.username || '').trim()
  if (userModal.mode === 'create' && !/^[a-z][a-z0-9_-]{1,31}$/.test(username)) {
    modalError.value = '用户名须以小写字母开头，2–32 位，仅可包含小写字母、数字、下划线和连字符'
    return
  }
  if (!userModal.password || userModal.password.length < 8) {
    modalError.value = '密码至少 8 位'
    return
  }
  if (userModal.password.length > 128) {
    modalError.value = '密码最多 128 位'
    return
  }
  if (userModal.password !== userModal.password2) {
    modalError.value = '两次输入的密码不一致'
    return
  }
  busy.value = 'user'
  try {
    let res
    if (userModal.mode === 'create') {
      res = await sharesApi.createUser(username, userModal.password)
      toast(res && res.message ? res.message : `共享用户 ${username} 已添加`, 'ok')
    } else {
      res = await sharesApi.updateUser(userModal.username, userModal.password)
      toast(res && res.message ? res.message : `共享用户 ${userModal.username} 的密码已重置`, 'ok')
    }
    applyStatus(res && res.status, false)
    userModal.open = false
    userModal.password = ''
    userModal.password2 = ''
  } catch (e) {
    modalError.value = e.message || '保存用户失败'
    errToast(e)
  } finally {
    busy.value = ''
  }
}
async function removeUser(u) {
  if (busy.value) return
  const used = shares.value.filter((s) => s.acl && s.acl[u.username]).map((s) => s.name)
  const extra = used.length ? `\n该用户当前出现在共享：${used.join('、')}，删除后将同时从这些共享的权限中移除。` : ''
  if (typeof window !== 'undefined' && !window.confirm(`确定删除共享用户「${u.username}」吗？${extra}\n删除后该用户将无法再通过 Samba 或 WebDAV 访问共享。`)) return
  busy.value = 'user-del'
  try {
    const res = await sharesApi.deleteUser(u.username)
    applyStatus(res && res.status, false)
    toast((res && res.message) || `共享用户 ${u.username} 已删除`, 'ok')
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = ''
  }
}

// ---------- 共享目录 ----------
function defaultAcl(existing) {
  const acl = {}
  const src = existing && existing.acl ? existing.acl : {}
  for (const u of users.value) {
    acl[u.username] = src[u.username] === 'rw' || src[u.username] === 'ro' ? src[u.username] : ''
  }
  return acl
}
function openCreateShare() {
  modalError.value = ''
  const acl = {}
  users.value.forEach((u, idx) => { acl[u.username] = idx === 0 ? 'rw' : '' })
  Object.assign(shareModal, {
    open: true, mode: 'create', id: '', originalName: '', name: '', path: '', comment: '',
    acl, pathTouched: false
  })
}
function openEditShare(sh) {
  modalError.value = ''
  Object.assign(shareModal, {
    open: true, mode: 'edit', id: sh.id, originalName: sh.name, name: sh.name, path: sh.path || '', comment: sh.comment || '',
    acl: defaultAcl(sh), pathTouched: true
  })
}
function closeShareModal() {
  if (busy.value) return
  shareModal.open = false
  modalError.value = ''
}
function onShareNameInput() {
  if (shareModal.mode !== 'create' || shareModal.pathTouched) return
  const n = (shareModal.name || '').trim().toLowerCase()
  shareModal.path = /^[a-z0-9][a-z0-9_-]{0,31}$/.test(n) ? `/srv/shares/${n}` : ''
}
async function submitShare() {
  if (busy.value) return
  modalError.value = ''
  const name = (shareModal.name || '').trim().toLowerCase()
  const path = (shareModal.path || '').trim()
  const comment = (shareModal.comment || '').trim()
  if (!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(name)) {
    modalError.value = '共享名称须以小写字母或数字开头，1–32 位，仅可包含小写字母、数字、下划线和连字符'
    return
  }
  if (['global', 'printers', 'homes', 'ipc$'].includes(name)) {
    modalError.value = `共享名称 ${name} 为系统保留名称，请更换`
    return
  }
  if (!path || !path.startsWith('/') || path.includes('..')) {
    modalError.value = '目录路径必须是以 / 开头的绝对路径，且不能包含 ..'
    return
  }
  if (path === '/') {
    modalError.value = '不能将根目录 / 作为共享目录'
    return
  }
  if (comment.length > 120 || /[\r\n]/.test(comment)) {
    modalError.value = '备注须为单行且不超过 120 个字符'
    return
  }
  const acl = {}
  for (const u of users.value) {
    const v = shareModal.acl[u.username]
    if (v === 'ro' || v === 'rw') acl[u.username] = v
  }
  if (!Object.keys(acl).length) {
    modalError.value = '请至少为一个用户分配「只读」或「读写」权限'
    return
  }
  const payload = { name, path, comment, acl }
  busy.value = 'share'
  try {
    let res
    if (shareModal.mode === 'create') {
      res = await sharesApi.createShare(payload)
      toast(res && res.message ? res.message : `共享目录 ${name} 已创建`, 'ok')
    } else {
      res = await sharesApi.updateShare(shareModal.id, payload)
      toast(res && res.message ? res.message : `共享目录 ${name} 已保存`, 'ok')
    }
    applyStatus(res && res.status, false)
    shareModal.open = false
  } catch (e) {
    modalError.value = e.message || '保存共享目录失败'
    errToast(e)
  } finally {
    busy.value = ''
  }
}
async function removeShare(sh) {
  if (busy.value) return
  if (typeof window !== 'undefined' && !window.confirm(`确定删除共享「${sh.name}」吗？\n删除后将同时从 Samba 与 WebDAV 下架；目录 ${sh.path || ''} 内的文件会保留，不会被删除。`)) return
  busy.value = 'share-del'
  try {
    const res = await sharesApi.deleteShare(sh.id)
    applyStatus(res && res.status, false)
    toast((res && res.message) || `共享目录 ${sh.name} 已删除`, 'ok')
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = ''
  }
}

onMounted(load)
</script>

<style scoped>
.shares-page { min-width: 0; }
.shares-intro-list { margin: 8px 0 0; padding-left: 20px; line-height: 1.8; }
.shares-intro-list li { margin: 2px 0; }
.shares-proto-grid { gap: 14px; }
.shares-proto-box {
  background: var(--bg-2); border: 1px solid var(--border);
  border-radius: 10px; padding: 14px; min-width: 0;
}
.shares-proto-head {
  display: flex; align-items: center; justify-content: space-between;
  gap: 8px; margin-bottom: 10px; flex-wrap: wrap;
}
.shares-proto-name { font-weight: 600; font-size: 14px; }
.shares-switch-line {
  display: flex; align-items: flex-start; gap: 8px;
  font-size: 13px; color: var(--text); cursor: pointer; line-height: 1.5;
}
.shares-switch-line input { margin-top: 3px; flex: 0 0 auto; }
.shares-settings-form {
  margin-top: 14px; padding-top: 14px; border-top: 1px solid var(--border);
  display: flex; align-items: flex-end; gap: 14px; flex-wrap: wrap;
}
.shares-port-group { margin-bottom: 0; width: 220px; max-width: 100%; }
.shares-table-wrap { width: 100%; max-width: 100%; overflow-x: auto; -webkit-overflow-scrolling: touch; }
.shares-user-table { min-width: 620px; }
.shares-share-table { min-width: 880px; }
.shares-inline-hint { margin-left: 6px; }
.shares-tags { display: flex; flex-wrap: wrap; gap: 6px; }
.shares-actions { flex-wrap: nowrap; gap: 6px; }
.shares-name-cell { min-width: 210px; }
.shares-name { font-weight: 600; margin-bottom: 3px; }
.shares-url-line { color: var(--text-dim); word-break: break-all; line-height: 1.5; }
.shares-path-cell { word-break: break-all; min-width: 170px; }
.shares-comment-cell { min-width: 110px; max-width: 220px; word-break: break-word; }
.share-modal { max-width: 520px; max-height: 92vh; overflow-y: auto; }
.share-modal-wide { max-width: 660px; }
.shares-modal-error { margin-top: 12px; margin-bottom: 0; }
.shares-modal-note { margin-bottom: 0; }
.shares-acl-wrap { border: 1px solid var(--border); border-radius: 9px; max-height: 240px; overflow-y: auto; }
.shares-acl-table { min-width: 360px; }
.shares-acl-table td { padding: 8px 10px; }
.shares-acl-table select { min-width: 190px; }
@media (max-width: 700px) {
  .shares-settings-form { align-items: stretch; flex-direction: column; }
  .shares-port-group { width: 100%; }
  .share-modal-wide .form-row { grid-template-columns: 1fr; }
}
</style>
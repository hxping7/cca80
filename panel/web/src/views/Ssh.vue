<template>
  <div class="ssh-page" data-ssh-page>
    <div class="page-head">
      <div>
        <h1>SSH 配置</h1>
        <div class="sub">管理 SSH 服务、端口、登录方式、root 授权公钥与 root 密码（镜像不预置任何 SSH 公钥）。</div>
      </div>
      <button class="btn" data-ssh-refresh @click="load" :disabled="loading || !!busy">
        <span v-if="loading" class="spinner"></span> 刷新
      </button>
    </div>

    <div v-if="error" class="alert err" data-ssh-error>
      <div class="alert-title">加载失败</div>{{ error }}
    </div>

    <div class="alert info ssh-intro">
      <div class="alert-title">安全提示</div>
      本固件镜像不含预置的 <span class="mono">/root/.ssh/authorized_keys</span>。首次使用 SSH 请先添加公钥，或设置 root 密码并开启密码登录。
      修改端口/登录方式会校验 <span class="mono">sshd -t</span> 并重启 SSH 服务；当前已建立的 SSH 连接可能断开，但<b>不会影响本网页管理</b>。
    </div>

    <div v-if="status && !status.supported" class="alert warn" data-ssh-unsupported>
      <div class="alert-title">当前系统未安装或未启用 OpenSSH 服务端</div>
      {{ status.error || '未找到 sshd，可先通过系统软件源安装 openssh-server。' }}
    </div>
    <div v-else-if="status && status.error" class="alert warn" data-ssh-status-warning>
      <div class="alert-title">SSH 状态读取提示</div>{{ status.error }}
    </div>

    <div class="grid-2">
      <!-- 服务状态与主机指纹 -->
      <section class="card">
        <div class="card-title">
          SSH 服务状态
          <span v-if="status" class="badge" :class="status.supported ? 'ok' : 'err'" data-ssh-supported>
            {{ status.supported ? '已安装 sshd' : '不可用' }}
          </span>
        </div>
        <template v-if="status">
          <dl class="kv">
            <dt>服务</dt>
            <dd><span class="mono">{{ status.service || 'ssh.service' }}</span></dd>
            <dt>运行状态</dt>
            <dd>
              <span class="badge" :class="status.active ? 'ok' : 'warn'" data-ssh-active>
                {{ status.active ? '运行中（active）' : '已停止（inactive）' }}
              </span>
            </dd>
            <dt>开机自启</dt>
            <dd>
              <span class="badge" :class="status.enabled ? 'info' : 'muted'" data-ssh-enabled>
                {{ status.enabled ? '已启用' : '未启用' }}
              </span>
            </dd>
            <dt>监听端口</dt>
            <dd><span class="mono" data-ssh-current-port>{{ status.port }}</span></dd>
            <dt>配置来源</dt>
            <dd>
              <span class="badge" :class="status.managed ? 'accent' : 'muted'" data-ssh-managed>
                {{ status.managed ? '面板托管的 drop-in' : '系统默认配置' }}
              </span>
            </dd>
            <dt>root 登录策略</dt>
            <dd data-ssh-current-permit>{{ permitLabel(status.permit_root_login) }}</dd>
            <dt>密码登录</dt>
            <dd data-ssh-current-password>{{ status.password_authentication ? '允许' : '禁止' }}</dd>
            <dt>公钥登录</dt>
            <dd data-ssh-current-pubkey>{{ status.pubkey_authentication ? '允许' : '禁止' }}</dd>
            <dt>root 密码</dt>
            <dd>
              <span class="badge" :class="status.root_password_set ? 'ok' : 'warn'" data-ssh-root-pw-state>
                {{ status.root_password_set ? '已设置' : '未设置/已锁定' }}
              </span>
            </dd>
            <dt>配置文件</dt>
            <dd class="mono ssh-path">{{ status.config_file }}</dd>
          </dl>

          <div class="btn-row ssh-service-actions">
            <button class="btn btn-sm" data-ssh-service-start :disabled="!status.supported || status.active || !!busy" @click="doService('start')">启动</button>
            <button class="btn btn-sm" data-ssh-service-stop :disabled="!status.supported || !status.active || !!busy" @click="doService('stop')">停止</button>
            <button class="btn btn-sm" data-ssh-service-restart :disabled="!status.supported || !status.active || !!busy" @click="doService('restart')">重启</button>
            <button
              class="btn btn-sm"
              data-ssh-service-enable-toggle
              :disabled="!status.supported || !!busy"
              @click="doService(status.enabled ? 'disable' : 'enable')"
            >
              {{ status.enabled ? '取消开机自启' : '设为开机自启' }}
            </button>
          </div>
          <div v-if="busy" class="hint" style="margin-top:8px" data-ssh-busy>处理中…</div>

          <div class="ssh-host-keys" v-if="status.host_fingerprints && status.host_fingerprints.length">
            <div class="ssh-subtitle">主机密钥指纹（用于核对客户端 known_hosts）</div>
            <div v-for="h in status.host_fingerprints" :key="h.fingerprint" class="ssh-host-row">
              <span class="badge info">{{ h.type }}</span>
              <span class="mono ssh-fp">{{ h.fingerprint }}</span>
            </div>
          </div>
          <div v-else class="hint" style="margin-top:12px">尚未生成 SSH 主机密钥（首次启动 sshd-keygen 服务后会生成）。</div>
        </template>
        <div v-else class="empty">暂无状态数据</div>
      </section>

      <!-- SSH 参数配置 -->
      <section class="card">
        <div class="card-title">
          登录与端口配置
          <span v-if="status && status.managed" class="badge accent">已接管</span>
        </div>
        <form @submit.prevent="saveConfig">
          <div class="form-group">
            <label>SSH 端口（1–65535；避免 80 / 1883 / 8090）</label>
            <input
              v-model.number="form.port"
              type="number"
              min="1"
              max="65535"
              step="1"
              data-ssh-port
              :disabled="!supported || !!busy"
            />
          </div>
          <div class="form-group">
            <label>允许 root 登录方式（PermitRootLogin）</label>
            <select v-model="form.permit_root_login" data-ssh-permit-root :disabled="!supported || !!busy">
              <option value="prohibit-password">仅公钥登录（prohibit-password，推荐）</option>
              <option value="yes">允许密码 + 公钥登录（yes）</option>
              <option value="no">禁止 root 登录（no）</option>
            </select>
            <div class="hint">
              仅公钥（<span class="mono">prohibit-password</span>）是推荐的 SSH 安全设置；选择「允许密码 + 公钥」需先设置 root 密码。
            </div>
          </div>

          <div class="ssh-check-list">
            <label class="ssh-check">
              <input v-model="form.password_authentication" type="checkbox" data-ssh-password-auth :disabled="!supported || !!busy" />
              <span>允许密码登录（PasswordAuthentication）</span>
            </label>
            <label class="ssh-check">
              <input v-model="form.pubkey_authentication" type="checkbox" data-ssh-pubkey-auth :disabled="!supported || !!busy" />
              <span>允许公钥登录（PubkeyAuthentication）</span>
            </label>
          </div>

          <div v-if="loginRisk" class="alert warn ssh-risk" data-ssh-risk>
            <div class="alert-title">⚠ 登录风险提示</div>{{ loginRisk }}
          </div>

          <div class="btn-row">
            <button class="btn btn-primary" type="submit" data-ssh-save :disabled="!supported || !!busy">
              {{ busy === 'save-config' ? '正在校验并应用…' : '保存 SSH 配置' }}
            </button>
            <span class="hint">保存后执行 <span class="mono">sshd -t</span>，失败会自动恢复原配置。</span>
          </div>
          <div class="hint" style="margin-top:8px">
            面板托管配置写入 <span class="mono">{{ (status && status.config_file) || '/etc/ssh/sshd_config.d/10-firerouter-panel.conf' }}</span>，不直接改写系统主配置。
          </div>
        </form>
      </section>
    </div>

    <!-- 授权公钥 -->
    <section class="card" style="margin-top:16px">
      <div class="card-title">
        授权公钥（root 的 <span class="mono">authorized_keys</span>）
        <span class="badge" :class="keys.length ? 'ok' : 'warn'" data-ssh-keys-count>{{ keys.length }} 个</span>
      </div>
      <div class="hint" style="margin-bottom:10px">
        支持粘贴多行公钥（<span class="mono">ssh-ed25519</span> / <span class="mono">ssh-rsa</span> / <span class="mono">ecdsa-sha2-*</span> 等标准公钥，不含 options 前缀），或上传本地 <span class="mono">.pub</span> 文件。
        重复公钥会自动跳过；删除公钥会立即生效并写入 <span class="mono">/root/.ssh/authorized_keys</span>（0600）。
      </div>
      <div v-if="keys.length" class="table-wrap ssh-key-table-wrap">
        <table class="table ssh-key-table">
          <thead>
            <tr><th>类型</th><th>指纹</th><th>注释</th><th>操作</th></tr>
          </thead>
          <tbody>
            <tr v-for="k in keys" :key="k.fingerprint" :data-ssh-key-row="k.fingerprint">
              <td><span class="badge info">{{ k.type }}</span><span v-if="k.bits" class="hint"> {{ k.bits }} bit</span></td>
              <td><span class="mono ssh-fp">{{ k.fingerprint }}</span></td>
              <td class="ssh-comment">{{ k.comment || '（无注释）' }}</td>
              <td>
                <button class="btn btn-sm btn-danger" :data-ssh-key-remove="k.fingerprint" :disabled="!!busy" @click="removeKey(k)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty" data-ssh-keys-empty>尚未添加任何 SSH 公钥；镜像默认不包含 authorized_keys。</div>

      <div class="ssh-key-add">
        <div class="form-group">
          <label>添加公钥（可粘贴多行）</label>
          <textarea
            v-model="keyInput"
            rows="4"
            class="mono"
            data-ssh-key-input
            placeholder="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA... user@host"
            :disabled="!supported || !!busy"
          ></textarea>
        </div>
        <div class="btn-row">
          <input
            ref="keyFileInput"
            type="file"
            accept=".pub,.txt,text/plain"
            data-ssh-key-file
            :disabled="!supported || !!busy"
            @change="onKeyFile"
          />
          <button class="btn btn-primary" data-ssh-key-add :disabled="!supported || !keyInput.trim() || !!busy" @click="addKey">
            {{ busy === 'add-key' ? '正在添加…' : '添加公钥' }}
          </button>
        </div>
      </div>
    </section>

    <!-- root 密码 -->
    <section class="card" style="margin-top:16px">
      <div class="card-title">
        设置 root 密码
        <span v-if="status" class="badge" :class="status.root_password_set ? 'ok' : 'warn'">{{ status.root_password_set ? '已设置' : '未设置/已锁定' }}</span>
      </div>
      <div class="hint" style="margin-bottom:10px">
        用于 SSH 密码登录（需同时允许密码登录）与串口/本地控制台登录；<b>不会修改面板登录密码</b>。密码至少 8 位，不会回显或写入日志。
      </div>
      <form class="ssh-pw-form" @submit.prevent="submitRootPassword">
        <div class="form-group">
          <label>新 root 密码（至少 8 位）</label>
          <input v-model="rootPw" type="password" autocomplete="new-password" data-ssh-root-pw :disabled="!supported || !!busy" placeholder="至少 8 位" />
        </div>
        <div class="form-group">
          <label>确认新密码</label>
          <input v-model="rootPw2" type="password" autocomplete="new-password" data-ssh-root-pw2 :disabled="!supported || !!busy" placeholder="再次输入" />
        </div>
        <div class="btn-row">
          <button class="btn btn-primary" type="submit" data-ssh-root-pw-submit :disabled="!supported || !rootPw || !!busy">
            {{ busy === 'root-password' ? '正在设置…' : '设置 root 密码' }}
          </button>
          <span v-if="pwHint" class="hint ssh-pw-hint" data-ssh-root-pw-hint>{{ pwHint }}</span>
        </div>
      </form>
    </section>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { sshApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const loading = ref(false)
const error = ref('')
const busy = ref('')
const status = ref(null)
const form = reactive({
  port: 22,
  permit_root_login: 'prohibit-password',
  password_authentication: true,
  pubkey_authentication: true
})
const keyInput = ref('')
const keyFileInput = ref(null)
const rootPw = ref('')
const rootPw2 = ref('')

const supported = computed(() => !!(status.value && status.value.supported))
const keys = computed(() => (status.value && Array.isArray(status.value.authorized_keys) ? status.value.authorized_keys : []))
const loginRisk = computed(() => {
  if (!supported.value) return ''
  if (form.permit_root_login === 'no') {
    return '已选择禁止 root 登录；当前系统仅 root 可作为 SSH 登录用户，保存后 SSH 将无法登录（仍可回到本页改回并重启服务）。'
  }
  if (!form.password_authentication && form.pubkey_authentication && keys.value.length === 0) {
    return '当前尚未添加任何公钥且关闭了密码登录，保存后 SSH 将无法登录，直到在本页添加公钥；请确认是否需要如此配置。'
  }
  if (!form.password_authentication && !form.pubkey_authentication) {
    return '密码登录与公钥登录均已关闭，保存后 SSH 将无法登录。'
  }
  return ''
})
const pwHint = computed(() => {
  if (!rootPw.value) return ''
  if (rootPw.value.length < 8) return '密码至少 8 位'
  if (rootPw2.value && rootPw.value !== rootPw2.value) return '两次输入的密码不一致'
  return ''
})

function permitLabel(v) {
  switch (v) {
    case 'yes': return '允许密码 + 公钥（yes）'
    case 'no': return '禁止 root 登录（no）'
    default: return '仅公钥登录（prohibit-password）'
  }
}

function syncForm(st) {
  if (!st) return
  form.port = Number(st.port) || 22
  form.permit_root_login = st.permit_root_login || 'prohibit-password'
  form.password_authentication = !!st.password_authentication
  form.pubkey_authentication = !!st.pubkey_authentication
}

function applyStatus(st, sync = false) {
  if (!st) return
  status.value = st
  if (sync) syncForm(st)
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const st = await sshApi.status()
    applyStatus(st, true)
  } catch (e) {
    error.value = e.message || '加载失败'
  } finally {
    loading.value = false
  }
}

async function runMutation(label, fn, syncFormAfter = false) {
  if (busy.value) return
  busy.value = label
  try {
    const res = await fn()
    if (res && res.status) applyStatus(res.status, syncFormAfter)
    toast((res && res.message) || '操作成功', 'ok')
    return res
  } catch (e) {
    errToast(e)
    return null
  } finally {
    busy.value = ''
  }
}

function saveConfig() {
  const port = Number(form.port)
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    errToast({ message: 'SSH 端口需为 1–65535 的整数' })
    return
  }
  return runMutation('save-config', () => sshApi.setConfig({
    port,
    permit_root_login: form.permit_root_login,
    password_authentication: !!form.password_authentication,
    pubkey_authentication: !!form.pubkey_authentication
  }), true)
}

function doService(action) {
  return runMutation('service-' + action, () => sshApi.service(action), false)
}

function onKeyFile(e) {
  const f = e.target.files && e.target.files[0]
  if (!f) return
  if (f.size > 64 * 1024) {
    errToast({ message: '公钥文件过大（上限 64 KiB）' })
    e.target.value = ''
    return
  }
  const reader = new FileReader()
  reader.onload = () => {
    keyInput.value = String(reader.result || '').trim()
  }
  reader.onerror = () => errToast({ message: '读取公钥文件失败' })
  reader.readAsText(f)
}

async function addKey() {
  const text = keyInput.value.trim()
  if (!text) {
    errToast({ message: '请粘贴 SSH 公钥内容' })
    return
  }
  const res = await runMutation('add-key', () => sshApi.addKey(text), false)
  if (res) {
    keyInput.value = ''
    if (keyFileInput.value) keyFileInput.value.value = ''
  }
}

async function removeKey(k) {
  if (!window.confirm(`确定删除该 SSH 公钥吗？\n\n${k.type} ${k.fingerprint}\n${k.comment || '（无注释）'}\n\n删除后使用该密钥的客户端将无法再登录。`)) return
  await runMutation('remove-key', () => sshApi.removeKey(k.fingerprint), false)
}

async function submitRootPassword() {
  if (rootPw.value.length < 8) {
    errToast({ message: 'root 密码至少 8 位' })
    return
  }
  if (rootPw.value !== rootPw2.value) {
    errToast({ message: '两次输入的 root 密码不一致' })
    return
  }
  const res = await runMutation('root-password', () => sshApi.setRootPassword(rootPw.value), false)
  if (res) {
    rootPw.value = ''
    rootPw2.value = ''
  }
}

onMounted(load)
</script>

<style scoped>
.ssh-page { min-width: 0; }
.ssh-intro { margin-bottom: 16px; }
.ssh-path { word-break: break-all; }
.ssh-service-actions { margin-top: 14px; }
.ssh-host-keys { margin-top: 16px; }
.ssh-subtitle { font-size: 12px; color: var(--text-dim); margin-bottom: 8px; }
.ssh-host-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 6px; }
.ssh-fp { word-break: break-all; overflow-wrap: anywhere; font-size: 12px; }
.ssh-check-list { display: flex; flex-direction: column; gap: 10px; margin: 14px 0; }
.ssh-check { display: flex; align-items: center; gap: 8px; cursor: pointer; font-size: 13px; }
.ssh-check input { width: auto; margin: 0; }
.ssh-risk { margin: 12px 0; }
.ssh-key-table-wrap { max-width: 100%; overflow-x: auto; }
.ssh-key-table td { vertical-align: middle; }
.ssh-comment { word-break: break-word; max-width: 260px; }
.ssh-key-add { margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--border); }
.ssh-key-add textarea { width: 100%; min-height: 96px; }
.ssh-pw-form { display: grid; grid-template-columns: 1fr 1fr; gap: 12px 16px; align-items: start; }
.ssh-pw-form .btn-row { grid-column: 1 / -1; }
.ssh-pw-hint { color: var(--warn); }
@media (max-width: 700px) {
  .ssh-key-table { min-width: 620px; }
  .ssh-pw-form { grid-template-columns: 1fr; }
  .ssh-comment { max-width: none; }
}
</style>
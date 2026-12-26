<template>
  <div>
    <div class="page-head">
      <div>
        <h1>代理管理</h1>
        <div class="sub">订阅、节点、路由规则、核心配置与启停</div>
      </div>
      <div class="btn-row">
        <button class="btn" @click="load" :disabled="loading"><span v-if="loading" class="spinner"></span> 刷新</button>
        <button class="btn" :disabled="!ov || !ov.status.running" @click="doAction('restart')">重启</button>
        <button class="btn btn-primary" :disabled="!ov || ov.status.running" @click="doAction('start')">启动</button>
        <button class="btn btn-danger" :disabled="!ov || !ov.status.running" @click="doAction('stop')">停止</button>
      </div>
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>
    <div v-if="ov && ov.status.last_error" class="alert err">
      <div class="alert-title">代理错误</div>{{ ov.status.last_error }}
    </div>

    <!-- 概览 / 核心 -->
    <div class="card">
      <div class="card-title">运行状态与核心检测</div>
      <div class="grid-3">
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">状态</div>
          <span class="badge" :class="ov && ov.status.running ? 'ok' : 'muted'" style="margin-top:6px">
            {{ ov && ov.status.running ? '运行中' : '已停止' }}
          </span>
        </div>
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">核心 / PID</div>
          <div style="margin-top:6px">{{ (ov && ov.status.core) || '—' }} <span class="hint mono">PID {{ (ov && ov.status.pid) || '—' }}</span></div>
        </div>
        <div>
          <div class="metric-head" style="color:var(--text-dim);font-size:12.5px">监听端口</div>
          <div style="margin-top:6px" class="mono">SOCKS {{ ov && ov.socks_port }} · HTTP {{ ov && ov.http_port }}</div>
        </div>
      </div>
      <div class="table-wrap" style="margin-top:14px">
        <table class="table">
          <thead><tr><th>核心</th><th>已安装</th><th>路径</th><th>版本</th></tr></thead>
          <tbody>
            <tr v-for="c in coreRows" :key="c.key">
              <td class="mono">{{ c.label }}</td>
              <td><span class="badge" :class="c.installed ? 'ok' : 'muted'">{{ c.installed ? '是' : '否' }}</span></td>
              <td class="mono">{{ c.path || '—' }}</td>
              <td>{{ c.version || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 订阅 -->
    <div class="card">
      <div class="card-title">订阅导入</div>
      <div class="grid-2">
        <form @submit.prevent="addSubUrl">
          <div class="form-group">
            <label>订阅名称（可选）</label>
            <input v-model="subUrl.name" placeholder="我的订阅" />
          </div>
          <div class="form-group">
            <label>订阅 URL</label>
            <input v-model="subUrl.url" placeholder="https://example.com/sub" required />
          </div>
          <button class="btn btn-primary" type="submit" :disabled="busy">拉取并导入</button>
        </form>
        <form @submit.prevent="addSubContent">
          <div class="form-group">
            <label>名称（可选）</label>
            <input v-model="subContent.name" placeholder="离线导入" />
          </div>
          <div class="form-group">
            <label>分享链接 / Base64 文本</label>
            <textarea v-model="subContent.content" rows="3" placeholder="vmess://… / vless://… / trojan://… / ss://…，或整段 Base64"></textarea>
          </div>
          <button class="btn" type="submit" :disabled="busy">按文本导入</button>
        </form>
      </div>

      <div class="table-wrap" style="margin-top:16px" v-if="ov.subscriptions.length">
        <table class="table">
          <thead><tr><th>名称</th><th>URL</th><th>节点数</th><th>更新时间</th><th>错误</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="s in ov.subscriptions" :key="s.id">
              <td>{{ s.name || '—' }}</td>
              <td class="mono" style="max-width:260px;overflow:hidden;text-overflow:ellipsis">{{ s.url }}</td>
              <td>{{ s.node_count }}</td>
              <td class="hint">{{ s.updated_at || '—' }}</td>
              <td><span v-if="s.last_error" class="badge err">{{ s.last_error }}</span></td>
              <td>
                <button class="btn btn-sm" @click="refreshSub(s.id)" :disabled="busy">刷新</button>
                <button class="btn btn-sm btn-danger" @click="deleteSub(s.id)" :disabled="busy">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty">暂无订阅，可通过 URL 或文本导入</div>
    </div>

    <!-- 节点 -->
    <div class="card">
      <div class="card-title">
        节点列表
        <div class="btn-row">
          <button class="btn btn-sm" @click="speedtestAll" :disabled="!ov.nodes.length || busy">全部测速</button>
        </div>
      </div>
      <form @submit.prevent="addNodeByLink" class="form-row" style="margin-bottom:14px">
        <div class="form-group" style="margin-bottom:0">
          <input v-model="nodeLink" placeholder="粘贴分享链接：vmess / vless / trojan / ss / hysteria2 / tuic" />
        </div>
        <div class="form-group" style="margin-bottom:0">
          <button class="btn btn-primary" type="submit" :disabled="busy">手动添加节点</button>
        </div>
      </form>

      <div class="table-wrap" v-if="ov.nodes.length">
        <table class="table">
          <thead><tr><th>名称</th><th>协议</th><th>服务器</th><th>延迟</th><th>状态</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="n in ov.nodes" :key="n.id">
              <td>{{ n.name }}</td>
              <td><span class="badge accent">{{ n.protocol }}</span></td>
              <td class="mono">{{ n.server }}:{{ n.port }}</td>
              <td>{{ latencyText(n.id) }}</td>
              <td>
                <span v-if="ov.active_node_id === n.id" class="badge ok">激活</span>
                <span v-else class="badge muted">未激活</span>
              </td>
              <td>
                <button class="btn btn-sm" @click="activate(n.id)" :disabled="busy">激活</button>
                <button class="btn btn-sm" @click="speedtestOne(n.id)" :disabled="busy">测速</button>
                <button class="btn btn-sm" @click="openEditNode(n)" :disabled="busy">编辑</button>
                <button class="btn btn-sm btn-danger" @click="deleteNode(n.id)" :disabled="busy">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty">暂无节点，请先导入订阅或手动添加</div>
    </div>

    <!-- 设置 -->
    <div class="card">
      <div class="card-title">路由与核心设置</div>
      <form @submit.prevent="saveSettings">
        <div class="form-row">
          <div class="form-group">
            <label>路由模式</label>
            <select v-model="settings.routing_mode">
              <option value="rule">规则分流</option>
              <option value="global">全局代理</option>
              <option value="direct">全局直连</option>
            </select>
          </div>
          <div class="form-group">
            <label>核心</label>
            <select v-model="settings.core">
              <option value="auto">自动（sing-box 优先）</option>
              <option value="sing-box">sing-box</option>
              <option value="xray">xray</option>
            </select>
          </div>
          <div class="form-group">
            <label>SOCKS 端口</label>
            <input type="number" v-model.number="settings.socks_port" min="1024" max="65535" />
          </div>
          <div class="form-group">
            <label>HTTP 端口</label>
            <input type="number" v-model.number="settings.http_port" min="1024" max="65535" />
          </div>
        </div>
        <button class="btn btn-primary" type="submit" :disabled="busy">保存设置</button>
      </form>
    </div>

    <!-- 规则 -->
    <div class="card">
      <div class="card-title">分流规则</div>
      <form @submit.prevent="saveRule" class="form-row">
        <div class="form-group">
          <label>类型</label>
          <select v-model="ruleForm.type">
            <option value="domain">域名精确</option>
            <option value="domain_suffix">域名后缀</option>
            <option value="ip_cidr">IP CIDR</option>
            <option value="port">端口（含 a-b 范围）</option>
          </select>
        </div>
        <div class="form-group">
          <label>匹配值</label>
          <input v-model="ruleForm.value" placeholder="example.com / 1.2.3.0/24 / 443" required />
        </div>
        <div class="form-group">
          <label>动作</label>
          <select v-model="ruleForm.action">
            <option value="direct">直连</option>
            <option value="proxy">代理</option>
            <option value="block">阻断</option>
          </select>
        </div>
        <div class="form-group" style="display:flex;align-items:flex-end">
          <button class="btn btn-primary" type="submit" :disabled="busy">{{ editingRule ? '保存修改' : '新增规则' }}</button>
          <button v-if="editingRule" class="btn btn-ghost" type="button" @click="resetRuleForm" style="margin-left:8px">取消</button>
        </div>
      </form>

      <div class="table-wrap" v-if="ov.rules.length">
        <table class="table">
          <thead><tr><th>类型</th><th>匹配值</th><th>动作</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="r in ov.rules" :key="r.id">
              <td class="mono">{{ r.type }}</td>
              <td class="mono">{{ r.value }}</td>
              <td><span class="badge" :class="actionClass(r.action)">{{ actionText(r.action) }}</span></td>
              <td>
                <button class="btn btn-sm" @click="editRule(r)" :disabled="busy">编辑</button>
                <button class="btn btn-sm btn-danger" @click="deleteRule(r.id)" :disabled="busy">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty">暂无分流规则</div>
    </div>

    <!-- 配置生成与预览 -->
    <div class="card">
      <div class="card-title">配置生成与预览</div>
      <div class="btn-row">
        <button class="btn btn-primary" @click="generate" :disabled="busy">生成配置</button>
      </div>
      <div v-if="generated" style="margin-top:14px">
        <div class="hint">选中核心：{{ generated.selected_core || '—' }}</div>
        <details v-if="singBoxText" open style="margin-top:10px">
          <summary>sing-box 配置（{{ generated.configs.sing_box.path }}）</summary>
          <pre class="code">{{ singBoxText }}</pre>
        </details>
        <details v-if="xrayText" open style="margin-top:10px">
          <summary>xray 配置（{{ generated.configs.xray.path }}）</summary>
          <pre class="code">{{ xrayText }}</pre>
        </details>
        <div v-if="xrayErrorText" class="alert warn" style="margin-top:10px">{{ xrayErrorText }}</div>
        <div v-else-if="generated.configs && !generated.configs.xray" class="alert info" style="margin-top:10px">
          当前未生成 xray 配置。
        </div>
      </div>
    </div>

    <!-- 节点编辑弹窗 -->
    <div v-if="nodeEditor.open" class="modal-mask" @click.self="nodeEditor.open = false">
      <div class="modal" style="max-width:560px">
        <h3>编辑节点</h3>
        <form @submit.prevent="saveNode">
          <div class="form-row">
            <div class="form-group">
              <label>名称</label>
              <input v-model="nodeEditor.name" />
            </div>
            <div class="form-group">
              <label>协议</label>
              <input :value="nodeEditor.protocol" disabled />
            </div>
          </div>
          <div class="form-row">
            <div class="form-group">
              <label>服务器</label>
              <input v-model="nodeEditor.server" required />
            </div>
            <div class="form-group">
              <label>端口</label>
              <input type="number" v-model.number="nodeEditor.port" min="1" max="65535" required />
            </div>
          </div>
          <div class="form-row">
            <div class="form-group">
              <label>SNI</label>
              <input v-model="nodeEditor.sni" />
            </div>
            <div class="form-group">
              <label>Host</label>
              <input v-model="nodeEditor.host" />
            </div>
          </div>
          <div class="form-row">
            <div class="form-group">
              <label>路径 (path)</label>
              <input v-model="nodeEditor.path" />
            </div>
            <div class="form-group">
              <label class="inline-check" style="margin-top:26px"><input type="checkbox" v-model="nodeEditor.tls" /> TLS</label>
            </div>
          </div>
          <div class="form-row" v-if="showUuid">
            <div class="form-group">
              <label>UUID</label>
              <input v-model="nodeEditor.uuid" />
            </div>
          </div>
          <div class="form-row" v-if="showPassword">
            <div class="form-group">
              <label>密码</label>
              <input v-model="nodeEditor.password" />
            </div>
          </div>
          <div class="form-row" v-if="nodeEditor.protocol === 'shadowsocks'">
            <div class="form-group">
              <label>加密方式 (method)</label>
              <input v-model="nodeEditor.method" />
            </div>
          </div>
          <div v-if="nodeErr" class="alert err">{{ nodeErr }}</div>
          <div class="modal-actions">
            <button type="button" class="btn" @click="nodeEditor.open = false">取消</button>
            <button type="submit" class="btn btn-primary" :disabled="busy">保存</button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { proxyApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const loading = ref(false)
const busy = ref(false)
const error = ref('')

// 后端空库/旧数据可能返回 null 集合；这里统一归一化为数组/对象，避免模板访问 .length 时渲染中断。
function normalizeOverview(data) {
  const src = data && typeof data === 'object' ? data : {}
  const status = src.status && typeof src.status === 'object' ? src.status : {}
  return {
    ...src,
    subscriptions: Array.isArray(src.subscriptions) ? src.subscriptions : [],
    nodes: Array.isArray(src.nodes) ? src.nodes : [],
    rules: Array.isArray(src.rules) ? src.rules : [],
    cores: src.cores && typeof src.cores === 'object' ? src.cores : {},
    status: {
      running: false, core: '', core_path: '', pid: 0, active_node_id: '', last_error: '', updated_at: '',
      ...status
    }
  }
}

const ov = ref(normalizeOverview({
  active_node_id: '', routing_mode: 'rule', core: 'auto', socks_port: 1080, http_port: 1081, core_selected: ''
}))
const generated = ref(null)
const speedResults = reactive({})

const subUrl = reactive({ name: '', url: '' })
const subContent = reactive({ name: '', content: '' })
const nodeLink = ref('')

const nodeEditor = reactive({
  open: false, id: '', name: '', protocol: '', server: '', port: 0,
  tls: false, sni: '', host: '', path: '', uuid: '', password: '', method: ''
})
const nodeErr = ref('')

const showUuid = computed(() => ['vmess', 'vless', 'tuic'].includes(nodeEditor.protocol))
const showPassword = computed(() => ['trojan', 'hysteria2', 'shadowsocks'].includes(nodeEditor.protocol))

const settings = reactive({ routing_mode: 'rule', core: 'auto', socks_port: 1080, http_port: 1081 })
const ruleForm = reactive({ type: 'domain_suffix', value: '', action: 'direct' })
const editingRule = ref(null)

const coreRows = computed(() => {
  const c = (ov.value && ov.value.cores) || {}
  return [
    { key: 'sing_box', label: 'sing-box', installed: !!(c.sing_box && c.sing_box.installed), path: (c.sing_box && c.sing_box.path) || '', version: (c.sing_box && c.sing_box.version) || '' },
    { key: 'xray', label: 'xray', installed: !!(c.xray && c.xray.installed), path: (c.xray && c.xray.path) || '', version: (c.xray && c.xray.version) || '' }
  ]
})

const singBoxText = computed(() => {
  const c = generated.value && generated.value.configs && generated.value.configs.sing_box
  return c && c.config ? JSON.stringify(c.config, null, 2) : ''
})
const xrayText = computed(() => {
  const c = generated.value && generated.value.configs && generated.value.configs.xray
  return c && c.config ? JSON.stringify(c.config, null, 2) : ''
})
const xrayError = computed(() =>
  (generated.value && generated.value.configs && generated.value.configs.xray && generated.value.configs.xray.xray_error) ||
  (generated.value && generated.value.xray_error) || ''
)
const xrayErrorText = computed(() => {
  if (!xrayError.value) return ''
  if (xrayError.value === 'xray_unsupported_protocol') return '当前节点协议不被 xray 支持，请改用 sing-box。'
  return xrayError.value
})

async function safe(p) { try { return await p } catch (e) { error.value = e.message; return null } }

async function load() {
  loading.value = true
  error.value = ''
  const data = await safe(proxyApi.overview())
  if (data) {
    const next = normalizeOverview(data)
    ov.value = next
    settings.routing_mode = next.routing_mode || 'rule'
    settings.core = next.core || 'auto'
    settings.socks_port = next.socks_port || 1080
    settings.http_port = next.http_port || 1081
  }
  loading.value = false
}

async function addSubUrl() {
  busy.value = true
  try {
    const res = await proxyApi.addSubscriptionUrl(subUrl.name || '', subUrl.url.trim())
    toast('已导入 ' + (res.nodes || []).length + ' 个节点', 'ok')
    subUrl.name = ''; subUrl.url = ''
    await load()
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function addSubContent() {
  busy.value = true
  try {
    const res = await proxyApi.addSubscriptionContent(subContent.name || '', subContent.content)
    toast('已导入 ' + (res.nodes || []).length + ' 个节点', 'ok')
    subContent.name = ''; subContent.content = ''
    await load()
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function refreshSub(id) {
  busy.value = true
  try { await proxyApi.refreshSubscription(id); toast('订阅已刷新', 'ok'); await load() }
  catch (e) { errToast(e) } finally { busy.value = false }
}

async function deleteSub(id) {
  if (!confirm('删除该订阅及其节点？')) return
  busy.value = true
  try { await proxyApi.deleteSubscription(id); toast('订阅已删除', 'ok'); await load() }
  catch (e) { errToast(e) } finally { busy.value = false }
}

async function addNodeByLink() {
  busy.value = true
  try {
    await proxyApi.addNode({ link: nodeLink.value.trim() })
    toast('节点已添加', 'ok')
    nodeLink.value = ''
    await load()
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function deleteNode(id) {
  if (!confirm('删除该节点？')) return
  busy.value = true
  try { await proxyApi.deleteNode(id); toast('节点已删除', 'ok'); await load() }
  catch (e) { errToast(e) } finally { busy.value = false }
}

function openEditNode(n) {
  nodeErr.value = ''
  Object.assign(nodeEditor, {
    open: true, id: n.id, name: n.name, protocol: n.protocol, server: n.server, port: n.port,
    tls: !!n.tls, sni: n.sni || '', host: n.host || '', path: n.path || '',
    uuid: n.uuid || '', password: n.password || '', method: n.method || ''
  })
}

async function saveNode() {
  busy.value = true
  nodeErr.value = ''
  try {
    const original = (ov.value?.nodes || []).find(x => x.id === nodeEditor.id)
    const payload = {
      ...original,
      name: nodeEditor.name,
      server: nodeEditor.server.trim(),
      port: nodeEditor.port,
      tls: nodeEditor.tls,
      sni: nodeEditor.sni,
      host: nodeEditor.host,
      path: nodeEditor.path,
      uuid: nodeEditor.uuid,
      password: nodeEditor.password,
      method: nodeEditor.method
    }
    await proxyApi.updateNode(nodeEditor.id, payload)
    toast('节点已保存', 'ok')
    nodeEditor.open = false
    await load()
  } catch (e) { nodeErr.value = e.message; errToast(e) } finally { busy.value = false }
}

async function activate(id) {
  busy.value = true
  try { await proxyApi.activateNode(id); toast('节点已激活', 'ok'); await load() }
  catch (e) { errToast(e) } finally { busy.value = false }
}

function latencyText(id) {
  const r = speedResults[id]
  if (!r) return '—'
  return r.ok ? r.latency_ms + ' ms' : (r.error || '失败')
}

async function speedtestOne(id) {
  busy.value = true
  try {
    const res = await proxyApi.speedtest([id], 3000)
    ;(res.results || []).forEach(r => { speedResults[r.node_id] = r })
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function speedtestAll() {
  const ids = (ov.value?.nodes || []).map(n => n.id)
  if (!ids.length) return
  busy.value = true
  try {
    const res = await proxyApi.speedtest(ids, 3000)
    ;(res.results || []).forEach(r => { speedResults[r.node_id] = r })
    toast('测速完成', 'ok')
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function saveSettings() {
  busy.value = true
  try {
    await proxyApi.saveSettings({ ...settings })
    toast('设置已保存', 'ok')
    await load()
  } catch (e) { errToast(e) } finally { busy.value = false }
}

function actionClass(a) { return a === 'direct' ? 'ok' : a === 'block' ? 'err' : 'info' }
function actionText(a) { return a === 'direct' ? '直连' : a === 'proxy' ? '代理' : '阻断' }

function resetRuleForm() {
  ruleForm.type = 'domain_suffix'; ruleForm.value = ''; ruleForm.action = 'direct'
  editingRule.value = null
}

function editRule(r) {
  editingRule.value = r.id
  ruleForm.type = r.type; ruleForm.value = r.value; ruleForm.action = r.action
}

async function saveRule() {
  busy.value = true
  try {
    const payload = { type: ruleForm.type, value: ruleForm.value.trim(), action: ruleForm.action }
    if (editingRule.value) await proxyApi.updateRule(editingRule.value, payload)
    else await proxyApi.addRule(payload)
    toast('规则已保存', 'ok')
    resetRuleForm()
    await load()
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function deleteRule(id) {
  if (!confirm('删除该规则？')) return
  busy.value = true
  try { await proxyApi.deleteRule(id); toast('规则已删除', 'ok'); await load() }
  catch (e) { errToast(e) } finally { busy.value = false }
}

async function generate() {
  busy.value = true
  try {
    generated.value = await proxyApi.generate()
    toast('配置已生成', 'ok')
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function doAction(act) {
  busy.value = true
  try {
    const res = await proxyApi[act]()
    if (res && res.status) ov.value.status = res.status
    toast(act === 'start' ? '代理已启动' : act === 'stop' ? '代理已停止' : '代理已重启', 'ok')
    await load()
  } catch (e) { errToast(e); await load() } finally { busy.value = false }
}

onMounted(load)
</script>

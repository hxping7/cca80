<template>
  <div>
    <div class="page-head">
      <div>
        <h1>个人站点</h1>
        <div class="sub">页面内容与静态文件管理（公开访问路径 /site/）</div>
      </div>
      <div class="btn-row">
        <a class="btn" href="/site/" target="_blank" rel="noopener">前台首页 ↗</a>
        <button class="btn" @click="load" :disabled="loading"><span v-if="loading" class="spinner"></span> 刷新</button>
      </div>
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>

    <div class="grid-2">
      <div class="card">
        <div class="card-title">
          页面
          <button class="btn btn-sm btn-primary" @click="openNewPage">新建页面</button>
        </div>
        <div class="table-wrap" v-if="pages.length">
          <table class="table">
            <thead><tr><th>标题</th><th>Slug</th><th>状态</th><th>更新时间</th><th>操作</th></tr></thead>
            <tbody>
              <tr v-for="p in pages" :key="p.id">
                <td>{{ p.title }}</td>
                <td class="mono">{{ p.slug }}</td>
                <td><span class="badge" :class="p.published ? 'ok' : 'muted'">{{ p.published ? '已发布' : '草稿' }}</span></td>
                <td class="hint">{{ p.updated_at || '—' }}</td>
                <td>
                  <button class="btn btn-sm" @click="openEdit(p)">编辑</button>
                  <button class="btn btn-sm" @click="openPage(p)">查看</button>
                  <button class="btn btn-sm btn-danger" @click="deletePage(p)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="empty">暂无页面</div>
      </div>

      <div class="card">
        <div class="card-title">静态文件</div>
        <form @submit.prevent="upload" class="btn-row">
          <input type="file" ref="fileInput" />
          <button class="btn btn-primary" type="submit" :disabled="busy">上传</button>
        </form>
        <div class="hint" style="margin-top:8px">
          支持 html/css/js/json/txt/md/图片/pdf/音视频等；单文件 ≤10MB；同名覆盖。
        </div>
        <div class="table-wrap" style="margin-top:12px" v-if="files.length">
          <table class="table">
            <thead><tr><th>文件名</th><th>大小</th><th>更新时间</th><th>操作</th></tr></thead>
            <tbody>
              <tr v-for="f in files" :key="f.name">
                <td class="mono">{{ f.name }}</td>
                <td>{{ sizeText(f.size) }}</td>
                <td class="hint">{{ f.updated_at || '—' }}</td>
                <td>
                  <a class="btn btn-sm" :href="f.url" target="_blank" rel="noopener">下载</a>
                  <button class="btn btn-sm btn-danger" @click="deleteFile(f.name)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="empty">暂无文件</div>
      </div>
    </div>

    <!-- 页面编辑器弹窗 -->
    <div v-if="editor.open" class="modal-mask" @click.self="editor.open = false">
      <div class="modal" style="max-width:640px">
        <h3>{{ editor.id ? '编辑页面' : '新建页面' }}</h3>
        <form @submit.prevent="savePage">
          <div class="form-row">
            <div class="form-group">
              <label>Slug（a-z 0-9 -）</label>
              <input v-model="editor.slug" required pattern="^[a-z0-9][a-z0-9-]{0,63}$" />
            </div>
            <div class="form-group">
              <label>标题</label>
              <input v-model="editor.title" required maxlength="120" />
            </div>
          </div>
          <div class="form-group">
            <label>HTML 内容</label>
            <textarea v-model="editor.content_html" rows="10" required></textarea>
          </div>
          <div class="btn-row">
            <label class="inline-check"><input type="checkbox" v-model="editor.published" /> 发布</label>
          </div>
          <div v-if="pageErr" class="alert err" style="margin-top:10px">{{ pageErr }}</div>
          <div class="modal-actions">
            <button type="button" class="btn" @click="editor.open = false">取消</button>
            <button type="submit" class="btn btn-primary" :disabled="busy">保存</button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, onMounted } from 'vue'
import { siteApi } from '../api.js'
import { toast, errToast } from '../utils/toast.js'

const loading = ref(false)
const busy = ref(false)
const error = ref('')
const pages = ref([])
const files = ref([])
const fileInput = ref(null)
const pageErr = ref('')

const editor = reactive({ id: '', slug: '', title: '', content_html: '', published: true, open: false })

async function safe(p) { try { return await p } catch (e) { error.value = e.message; return null } }

async function load() {
  loading.value = true
  error.value = ''
  const [pg, fl] = await Promise.all([safe(siteApi.pages()), safe(siteApi.files())])
  if (pg) pages.value = pg.pages || []
  if (fl) files.value = fl.files || []
  loading.value = false
}

function openNewPage() {
  editor.id = ''; editor.slug = ''; editor.title = ''; editor.content_html = ''
  editor.published = true; editor.open = true; pageErr.value = ''
}

function openEdit(p) {
  editor.id = p.id; editor.slug = p.slug; editor.title = p.title
  editor.content_html = p.content_html || ''; editor.published = !!p.published
  editor.open = true; pageErr.value = ''
}

function openPage(p) { window.open('/site/' + p.slug, '_blank', 'noopener') }

async function savePage() {
  busy.value = true
  pageErr.value = ''
  try {
    const payload = {
      slug: editor.slug.trim(),
      title: editor.title.trim(),
      content_html: editor.content_html,
      published: editor.published
    }
    if (editor.id) await siteApi.updatePage(editor.id, payload)
    else await siteApi.addPage(payload)
    toast('页面已保存', 'ok')
    editor.open = false
    await load()
  } catch (e) { pageErr.value = e.message; errToast(e) } finally { busy.value = false }
}

async function deletePage(p) {
  if (!confirm('删除页面「' + p.title + '」？')) return
  busy.value = true
  try { await siteApi.deletePage(p.id); toast('页面已删除', 'ok'); await load() }
  catch (e) { errToast(e) } finally { busy.value = false }
}

async function upload() {
  const f = fileInput.value && fileInput.value.files[0]
  if (!f) return
  busy.value = true
  try {
    const fd = new FormData()
    fd.append('file', f)
    await siteApi.uploadFile(fd)
    toast('文件已上传', 'ok')
    if (fileInput.value) fileInput.value.value = ''
    await load()
  } catch (e) { errToast(e) } finally { busy.value = false }
}

async function deleteFile(name) {
  if (!confirm('删除文件 ' + name + '？')) return
  busy.value = true
  try { await siteApi.deleteFile(name); toast('文件已删除', 'ok'); await load() }
  catch (e) { errToast(e) } finally { busy.value = false }
}

function sizeText(n) {
  if (n == null) return '—'
  if (n < 1024) return n + ' B'
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB'
  return (n / 1024 / 1024).toFixed(1) + ' MB'
}

onMounted(load)
</script>

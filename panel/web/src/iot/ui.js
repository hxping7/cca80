// DOM 辅助、Toast、弹窗、格式化与通用渲染件。所有动态文本均走 textContent，避免 XSS。

// 创建元素：attrs 支持 class / text / dataset / 事件 onXxx / 表单属性
export function el(tag, attrs = {}, children = []) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === null || v === undefined) continue;
    if (k === 'class') node.className = v;
    else if (k === 'text') node.textContent = v;
    else if (k === 'dataset') Object.assign(node.dataset, v);
    else if (k.startsWith('on') && typeof v === 'function') node.addEventListener(k.slice(2).toLowerCase(), v);
    else if (k === 'checked' || k === 'disabled' || k === 'readonly' || k === 'multiple') {
      if (v) node.setAttribute(k, '');
    } else {
      node.setAttribute(k, v);
    }
  }
  for (const c of [].concat(children)) {
    if (c === null || c === undefined) continue;
    node.appendChild(typeof c === 'string' || typeof c === 'number' ? document.createTextNode(String(c)) : c);
  }
  return node;
}

export function btn(label, opts = {}) {
  const classes = ['btn'];
  if (opts.classes) classes.push(opts.classes);
  if (opts.sm) classes.push('btn-sm');
  const b = el('button', { class: classes.join(' '), type: 'button' });
  if (opts.title) b.title = opts.title;
  if (opts.disabled) b.disabled = true;
  if (opts.onClick) b.addEventListener('click', opts.onClick);
  b.appendChild(document.createTextNode(label));
  return b;
}

// 来源：复制自 iot-gateway/web/static/js/ui.js；面板内嵌改造：
// Toast / 弹窗挂载到当前内嵌视图的 .iot-embed 根容器（而非 document.body），
// 视图卸载时由 cleanupOverlays(root) 清理残留节点，避免跨页面泄漏。

let embedRoot = null

// setEmbedRoot 由 IotPage 在挂载/卸载时调用，指定 Toast 与弹窗的挂载容器。
export function setEmbedRoot(root) {
  embedRoot = root || null
  if (toastRoot && (!embedRoot || !embedRoot.contains(toastRoot))) toastRoot = null
}

function overlayHost() {
  return embedRoot || document.body
}

// cleanupOverlays 清理指定容器（默认当前 embedRoot）内的残留 modal/toast。
export function cleanupOverlays(root = embedRoot) {
  if (!root) return
  root.querySelectorAll('.modal-overlay, .toast-root').forEach((n) => n.remove())
  if (toastRoot && (toastRoot === root || root.contains(toastRoot) || !toastRoot.isConnected)) toastRoot = null
}

// ---------- Toast ----------
let toastRoot = null
export function toast(msg, type = 'info') {
  if (toastRoot && !toastRoot.isConnected) toastRoot = null
  if (!toastRoot) {
    toastRoot = el('div', { class: 'toast-root' })
    overlayHost().appendChild(toastRoot)
  }
  const t = el('div', { class: 'toast ' + type }, msg)
  toastRoot.appendChild(t)
  requestAnimationFrame(() => t.classList.add('show'))
  setTimeout(() => {
    t.classList.add('hide')
    setTimeout(() => t.remove(), 300)
  }, 3200)
}

// ---------- 弹窗 ----------
export function openModal(content, opts = {}) {
  const overlay = el('div', { class: 'modal-overlay' })
  const box = el('div', { class: 'modal' + (opts.large ? ' modal-lg' : '') })
  box.appendChild(content)
  overlay.appendChild(box)
  const close = () => { overlay.remove(); if (opts.onClose) opts.onClose(); }
  overlay.addEventListener('click', (e) => { if (e.target === overlay) close(); })
  overlayHost().appendChild(overlay)
  return { close, overlay }
}

export function confirmDialog({ title, message, okText = '确认', danger = true }) {
  return new Promise((resolve) => {
    const box = el('div');
    box.appendChild(el('h3', { text: title }));
    if (message) box.appendChild(el('p', { class: 'modal-msg', text: message }));
    const row = el('div', { class: 'btn-row' });
    const cancel = btn('取消', { onClick: () => { close(); resolve(false); } });
    const ok = btn(okText, { classes: danger ? 'btn-danger' : 'btn-primary', onClick: () => { close(); resolve(true); } });
    row.append(cancel, ok);
    box.appendChild(row);
    const m = openModal(box);
    const close = m.close;
  });
}

// ---------- 格式化 ----------
function pad(n) { return String(n).padStart(2, '0'); }

export function fmtTime(ms) {
  if (!ms) return '—';
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return '—';
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function fmtTimeShort(ms) {
  if (!ms) return '—';
  const d = new Date(ms);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function fmtUptime(sec) {
  if (sec === null || sec === undefined) return '—';
  sec = Math.floor(Number(sec) || 0);
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (d > 0) return `${d}天 ${h}时 ${m}分`;
  if (h > 0) return `${h}时 ${m}分 ${s}秒`;
  if (m > 0) return `${m}分 ${s}秒`;
  return `${s}秒`;
}

export function fmtMB(mb) {
  if (mb === null || mb === undefined) return '—';
  const v = Number(mb);
  if (v >= 1024) return (v / 1024).toFixed(2) + ' GB';
  return v.toFixed(1) + ' MB';
}

// ---------- 通用渲染件 ----------
export function emptyState(text = '暂无数据') {
  return el('div', { class: 'empty' }, text);
}

export function loadingState(text = '加载中…') {
  return el('div', { class: 'loading' }, text);
}

export function errorBox(err) {
  const box = el('div', { class: 'error-box' });
  box.appendChild(el('div', { text: err && err.message ? err.message : '加载失败' }));
  if (err && err.code) box.appendChild(el('div', { class: 'detail mono', text: 'code: ' + err.code }));
  return box;
}

export function badge(text, kind = '') {
  return el('span', { class: 'badge' + (kind ? ' ' + kind : '') }, text);
}

export function makeSelect(options, opts = {}) {
  // options: [{ value, label }]；opts.value 选中；opts.onChange
  const sel = el('select');
  if (opts.placeholder) {
    sel.appendChild(el('option', { value: '', text: opts.placeholder }));
  }
  for (const o of options) {
    const opt = el('option', { value: o.value, text: o.label });
    if (opts.value !== undefined && opts.value !== null && String(o.value) === String(opts.value)) opt.selected = true;
    sel.appendChild(opt);
  }
  if (opts.onChange) sel.addEventListener('change', opts.onChange);
  return sel;
}

export function makeField(labelText, inputNode, hint) {
  const g = el('div', { class: 'form-group' });
  if (labelText) g.appendChild(el('label', { text: labelText }));
  g.appendChild(inputNode);
  if (hint) g.appendChild(el('div', { class: 'hint' }, hint));
  return g;
}

// 数值显示：兼容 number/string/bool
export function displayValue(v) {
  if (v === null || v === undefined) return '—';
  if (typeof v === 'boolean') return v ? 'ON' : 'OFF';
  return String(v);
}

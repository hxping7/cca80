// 轻量 Toast 提示：挂到 #toast-box（main.js 中创建容器）。
let box = null

function ensureBox() {
  if (box) return box
  box = document.getElementById('toast-box')
  if (!box) {
    box = document.createElement('div')
    box.id = 'toast-box'
    document.body.appendChild(box)
  }
  return box
}

export function toast(message, type = 'info', timeout = 3200) {
  const el = document.createElement('div')
  el.className = 'toast' + (type === 'err' ? ' err' : type === 'ok' ? ' ok' : '')
  el.textContent = message
  ensureBox().appendChild(el)
  setTimeout(() => {
    el.style.opacity = '0'
    el.style.transition = 'opacity .25s'
    setTimeout(() => el.remove(), 260)
  }, timeout)
}

export function errToast(e) {
  const msg = e && e.message ? e.message : '操作失败'
  toast(msg, 'err', 4200)
}

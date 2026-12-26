// 登录页 / 强制改密页。
// 单登录（面板代理 SSO）下两者都不应出现：已认证时 route() 把 #/login、#/password
// 直接落到 #/devices；登录页只是 401 unauthorized（板端回环 fallback / 旧环境）时的本地回退。
import { api, ApiError, setToken, isSsoRedirecting } from '../api.js';
import { store } from '../store.js';
import { el, btn, makeField, errorBox, toast } from '../ui.js';

function loginForm(container) {
  container.innerHTML = '';
  const wrap = el('div', { class: 'login-wrap' });
  const card = el('div', { class: 'card login-card' });

  const brand = el('div', { class: 'brand' });
  brand.appendChild(el('img', { src: './favicon.svg', alt: '', width: 44, height: 44 }));
  card.appendChild(brand);
  card.appendChild(el('h1', { text: 'firerouterIoT' }));

  const errBox = el('div');
  const usernameInput = el('input', { type: 'text', placeholder: '用户名', autocomplete: 'username' });
  const passwordInput = el('input', { type: 'password', placeholder: '密码', autocomplete: 'current-password' });
  const submit = btn('登 录', { classes: 'btn-primary', onClick: () => doLogin() });
  submit.style.width = '100%';

  const form = el('div');
  form.appendChild(makeField('用户名', usernameInput));
  form.appendChild(makeField('密码', passwordInput));
  form.appendChild(errBox);
  form.appendChild(submit);
  card.appendChild(form);
  wrap.appendChild(card);
  container.appendChild(wrap);

  async function doLogin() {
    errBox.innerHTML = '';
    const username = usernameInput.value.trim();
    const password = passwordInput.value;
    if (!username || !password) {
      errBox.appendChild(errorBox(new ApiError(400, 'missing_fields', '请输入用户名和密码')));
      return;
    }
    submit.disabled = true;
    try {
      const resp = await api.post('/api/auth/login', { username, password });
      if (resp && resp.token) setToken(resp.token);
      const me = (resp && resp.user) || { username, must_change_password: false };
      store.setMe(me);
      if (me.must_change_password) {
        location.hash = '#/password';
      } else {
        location.hash = '#/devices';
      }
    } catch (e) {
      if (isSsoRedirecting()) return; // 401 sso_required：已整页跳面板登录，不再渲染错误
      errBox.appendChild(errorBox(e));
      submit.disabled = false;
    }
  }

  passwordInput.addEventListener('keydown', (e) => { if (e.key === 'Enter') doLogin(); });
  usernameInput.addEventListener('keydown', (e) => { if (e.key === 'Enter') passwordInput.focus(); });
}

function passwordForm(container) {
  // SSO 模式停用 IoT 自己的改密页面（后端同样以 403 sso_managed 拒绝）：
  // 防御性兜底，直接回设备页，绝不渲染改密表单。
  if (store.state.me && store.state.me.sso) {
    location.hash = '#/devices';
    return;
  }
  container.innerHTML = '';
  const wrap = el('div', { class: 'login-wrap' });
  const card = el('div', { class: 'card login-card' });
  card.appendChild(el('h1', { text: '修改密码' }));
  card.appendChild(el('p', { class: 'modal-msg', text: '首次登录或安全策略要求，请先设置新密码。' }));

  const errBox = el('div');
  const oldPw = el('input', { type: 'password', placeholder: '当前密码', autocomplete: 'current-password' });
  const newPw = el('input', { type: 'password', placeholder: '新密码（至少 8 位）', autocomplete: 'new-password' });
  const confirmPw = el('input', { type: 'password', placeholder: '确认新密码', autocomplete: 'new-password' });
  const submit = btn('保存并继续', { classes: 'btn-primary', onClick: () => doSave() });
  submit.style.width = '100%';

  const form = el('div');
  form.appendChild(makeField('当前密码', oldPw));
  form.appendChild(makeField('新密码', newPw));
  form.appendChild(makeField('确认新密码', confirmPw));
  form.appendChild(errBox);
  form.appendChild(submit);
  card.appendChild(form);
  wrap.appendChild(card);
  container.appendChild(wrap);

  async function doSave() {
    errBox.innerHTML = '';
    const oldV = oldPw.value;
    const newV = newPw.value;
    const cfV = confirmPw.value;
    if (newV.length < 8) {
      errBox.appendChild(errorBox(new ApiError(400, 'weak_password', '新密码至少 8 位')));
      return;
    }
    if (newV !== cfV) {
      errBox.appendChild(errorBox(new ApiError(400, 'mismatch', '两次输入的新密码不一致')));
      return;
    }
    if (newV === oldV) {
      errBox.appendChild(errorBox(new ApiError(400, 'same_password', '新密码不能与旧密码相同')));
      return;
    }
    submit.disabled = true;
    try {
      await api.post('/api/auth/password', { old_password: oldV, new_password: newV });
      // 刷新会话信息，清除强制改密标记
      try {
        const me = await api.get('/api/auth/me');
        store.setMe(me);
      } catch { /* 继续 */ }
      toast('密码已更新', 'ok');
      location.hash = '#/devices';
    } catch (e) {
      if (isSsoRedirecting()) return; // 面板会话失效：已整页跳面板登录
      errBox.appendChild(errorBox(e));
      submit.disabled = false;
    }
  }
}

export function login(container) { loginForm(container); return {}; }
export function changePassword(container) {
  if (store.state.me && store.state.me.sso) {
    location.hash = '#/devices';
    return {};
  }
  passwordForm(container);
  return {};
}

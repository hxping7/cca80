// 设置页：MQTT 与账号、通知、留存、通用、BLE。
import { api, ApiError } from '../api.js';
import { store } from '../store.js';
import {
  el, btn, badge, makeSelect, makeField, emptyState, loadingState, errorBox,
  toast, fmtTime, confirmDialog, openModal,
} from '../ui.js';

export function view(container) {
  let settings = null;
  let mqttStatus = null;
  let mqttUsers = [];
  let devices = [];
  let bleStatus = null;
  let bleResults = [];
  let disposed = false;

  container.innerHTML = '';
  container.appendChild(loadingState());

  async function load() {
    if (disposed) return;
    try {
      const [s, mq, us, dv, ble] = await Promise.all([
        api.get('/api/settings'),
        api.get('/api/mqtt/status').catch(() => null),
        api.get('/api/mqtt/users').catch(() => null),
        api.get('/api/devices').catch(() => null),
        api.get('/api/ble/status').catch(() => null),
      ]);
      settings = s;
      mqttStatus = mq;
      mqttUsers = us ? us.items || [] : [];
      devices = dv ? dv.items || [] : [];
      bleStatus = ble;
      store.setSettings(settings);
      store.setMqttUsers(mqttUsers);
      store.setBleStatus(bleStatus);
      await loadBleScan();
      render();
    } catch (e) {
      container.innerHTML = '';
      container.appendChild(errorBox(e));
    }
  }

  async function loadBleScan() {
    try {
      const resp = await api.get('/api/ble/scan');
      bleResults = resp.results || [];
    } catch {
      try {
        const resp = await api.get('/api/ble/devices');
        bleResults = resp || [];
      } catch { bleResults = []; }
    }
  }

  function render() {
    if (disposed || !settings) return;
    container.innerHTML = '';
    const head = el('div', { class: 'page-head' });
    head.appendChild(el('h1', { text: '设置' }));
    container.appendChild(head);

    renderMqtt();
    renderMqttUsers();
    renderNotify();
    renderRetention();
    renderGeneral();
    renderBle();
  }

  // ---------- MQTT Broker ----------
  function renderMqtt() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: 'MQTT Broker' }));

    const m = settings.mqtt || {};
    const enabledCk = el('input', { type: 'checkbox' });
    enabledCk.checked = !!m.enabled;
    const bindI = el('input', { type: 'text', value: m.bind || '' });
    const portI = el('input', { type: 'number', value: m.port ?? 1883 });

    const row = el('div', { class: 'form-row' });
    row.appendChild(makeField('监听地址 bind', bindI));
    row.appendChild(makeField('端口 port', portI));
    card.append(el('label', { class: 'inline-check' }, [enabledCk, '启用 MQTT broker']), row);

    const saveBtn = btn('保存 MQTT 设置', { classes: 'btn-primary', onClick: async () => {
      const body = { mqtt: { enabled: enabledCk.checked, bind: bindI.value.trim(), port: Number(portI.value) || 1883 } };
      await saveSettings(body, saveBtn, (resp) => {
        if (resp && resp.mqtt_restarted) toast('Broker 已热重启', 'warn');
      });
    } });
    card.appendChild(saveBtn);

    // 运行状态
    if (mqttStatus) {
      const info = el('div', { class: 'kv-list', style: 'margin-top:14px;' });
      const rows = [
        ['运行状态', mqttStatus.running ? '运行中' : '已停止'],
        ['监听', `${mqttStatus.bind || '—'}:${mqttStatus.port ?? '—'}`],
        ['客户端', String(mqttStatus.clients ? (mqttStatus.clients.length) : (mqttStatus.stats ? mqttStatus.stats.clients : 0))],
        ['订阅数', String(mqttStatus.stats ? mqttStatus.stats.subscriptions : '—')],
        ['已接收', String(mqttStatus.stats ? mqttStatus.stats.msgs_received : '—')],
        ['已发送', String(mqttStatus.stats ? mqttStatus.stats.msgs_sent : '—')],
      ];
      for (const [k, v] of rows) {
        const kv = el('div', { class: 'kv' });
        kv.appendChild(el('div', { class: 'k', text: k }));
        kv.appendChild(el('div', { class: 'v', text: v }));
        info.appendChild(kv);
      }
      card.appendChild(info);
      if (mqttStatus.error) card.appendChild(el('div', { class: 'error-box', text: mqttStatus.error }));

      const clients = mqttStatus.clients || [];
      if (clients.length) {
        card.appendChild(el('div', { class: 'card-title', text: '已连接客户端' }));
        const wrap = el('div', { class: 'table-wrap' });
        const table = el('table', { class: 'table' });
        const tb = el('tbody');
        for (const c of clients) {
          const tr = el('tr');
          tr.appendChild(el('td', { class: 'mono', text: c.client_id }));
          tr.appendChild(el('td', { class: 'mono', text: c.username || '—' }));
          tr.appendChild(el('td', { text: c.remote || '—' }));
          tr.appendChild(el('td', { class: 'mono', text: (c.subscriptions || []).join(', ') }));
          tr.appendChild(el('td', { text: c.connected_at ? fmtTime(c.connected_at) : '—' }));
          tb.appendChild(tr);
        }
        table.appendChild(tb);
        wrap.appendChild(table);
        card.appendChild(wrap);
      }
    }
    container.appendChild(card);
  }

  // ---------- MQTT 账号 ----------
  function renderMqttUsers() {
    const card = el('div', { class: 'card' });
    const head = el('div', { class: 'card-title' });
    head.appendChild(el('span', { text: 'MQTT 账号' }));
    head.appendChild(btn('新增账号', { onClick: () => openUserForm(null) }));
    card.appendChild(head);

    if (!mqttUsers.length) {
      card.appendChild(emptyState('暂无账号'));
    } else {
      const wrap = el('div', { class: 'table-wrap' });
      const table = el('table', { class: 'table' });
      const thead = el('thead');
      const trh = el('tr');
      ['用户名', '角色', '绑定设备', '主题过滤', '启用', '操作'].forEach((t) => trh.appendChild(el('th', { text: t })));
      thead.appendChild(trh);
      table.appendChild(thead);
      const tb = el('tbody');
      for (const u of mqttUsers) {
        const tr = el('tr');
        tr.appendChild(el('td', { class: 'mono', text: u.username }));
        tr.appendChild(el('td', {}, [badge(u.role, u.role === 'admin' ? 'accent' : u.role === 'readonly' ? 'info' : '')]));
        tr.appendChild(el('td', { class: 'mono', text: u.device_id || '—' }));
        tr.appendChild(el('td', { class: 'mono', text: (u.topics || []).join(', ') || '—' }));
        tr.appendChild(el('td', {}, [u.enabled ? badge('启用', 'ok') : badge('停用', 'warn')]));
        const ops = el('td');
        const row = el('div', { class: 'btn-row' });
        row.appendChild(btn('编辑', { sm: true, onClick: () => openUserForm(u) }));
        row.appendChild(btn('删除', { sm: true, classes: 'btn-danger', onClick: () => removeUser(u) }));
        ops.appendChild(row);
        tr.appendChild(ops);
        tb.appendChild(tr);
      }
      table.appendChild(tb);
      wrap.appendChild(table);
      card.appendChild(wrap);
    }
    container.appendChild(card);
  }

  function openUserForm(user) {
    const isEdit = !!user;
    const form = el('div');
    const errBox = el('div');
    const nameI = el('input', { type: 'text', value: user ? user.username : '', disabled: isEdit ? '1' : '' });
    const pwI = el('input', { type: 'password', placeholder: isEdit ? '留空表示不修改' : '至少 6 位' });
    const roleSel = makeSelect(
      [{ value: 'admin', label: 'admin' }, { value: 'device', label: 'device' }, { value: 'readonly', label: 'readonly' }],
      { value: user ? user.role : 'device' }
    );
    const devSel = makeSelect(
      [{ value: '', label: '—' }].concat(devices.map((d) => ({ value: d.id, label: `${d.name || d.id}（${d.address || d.id}）` }))),
      { value: user ? user.device_id : '' }
    );
    const topicsI = el('input', { type: 'text', value: user ? (user.topics || []).join(',') : '', placeholder: '额外主题过滤，逗号分隔' });
    const enCk = el('input', { type: 'checkbox' });
    enCk.checked = user ? user.enabled : true;

    form.appendChild(makeField('用户名', nameI));
    form.appendChild(makeField('密码', pwI));
    const row = el('div', { class: 'form-row' });
    row.appendChild(makeField('角色', roleSel));
    row.appendChild(makeField('绑定设备（role=device）', devSel));
    form.appendChild(row);
    form.appendChild(makeField('额外主题过滤', topicsI));
    form.appendChild(el('label', { class: 'inline-check' }, [enCk, '启用']));
    form.appendChild(errBox);

    const saveBtn = btn(isEdit ? '保存' : '创建', { classes: 'btn-primary', onClick: save });
    const cancelBtn = btn('取消');
    const footer = el('div', { class: 'btn-row' });
    cancelBtn.addEventListener('click', () => m.close());
    footer.append(saveBtn, cancelBtn);
    form.appendChild(footer);
    const m = openModal(form);

    async function save() {
      errBox.innerHTML = '';
      const body = {
        username: nameI.value.trim(),
        role: roleSel.value,
        device_id: devSel.value,
        topics: topicsI.value.split(',').map((s) => s.trim()).filter(Boolean),
        enabled: enCk.checked,
      };
      if (pwI.value) body.password = pwI.value;
      if (!isEdit && !body.password) { errBox.appendChild(errorBox(new ApiError(400, 'weak_password', '请设置密码'))); return; }
      saveBtn.disabled = true;
      try {
        if (isEdit) await api.put('/api/mqtt/users/' + encodeURIComponent(user.username), body);
        else await api.post('/api/mqtt/users', body);
        toast(isEdit ? '账号已更新' : '账号已创建', 'ok');
        m.close();
        load();
      } catch (e) {
        errBox.appendChild(errorBox(e));
        saveBtn.disabled = false;
      }
    }
  }

  async function removeUser(u) {
    const ok = await confirmDialog({ title: '删除账号', message: `确定删除 MQTT 账号「${u.username}」吗？`, okText: '删除' });
    if (!ok) return;
    try {
      await api.del('/api/mqtt/users/' + encodeURIComponent(u.username));
      toast('账号已删除', 'ok');
      load();
    } catch (e) { toast(e.message, 'err'); }
  }

  // ---------- 通知 ----------
  function renderNotify() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: '通知' }));
    const n = settings.notify || {};
    const enabledCk = el('input', { type: 'checkbox' });
    enabledCk.checked = !!n.enabled;
    const webhookI = el('input', { type: 'text', value: n.webhook_url || '' });
    const ntfyUrlI = el('input', { type: 'text', value: n.ntfy_url || '' });
    const ntfyTopicI = el('input', { type: 'text', value: n.ntfy_topic || '' });
    const ntfyTokenI = el('input', { type: 'password', placeholder: '留空保持不变', value: '' });
    const timeoutI = el('input', { type: 'number', value: n.timeout_sec ?? 8 });

    formRow(card, el('label', { class: 'inline-check' }, [enabledCk, '启用通知']));
    card.appendChild(makeField('Webhook URL', webhookI));
    const row = el('div', { class: 'form-row' });
    row.appendChild(makeField('ntfy URL', ntfyUrlI));
    row.appendChild(makeField('ntfy 主题', ntfyTopicI));
    card.appendChild(row);
    const row2 = el('div', { class: 'form-row' });
    row2.appendChild(makeField('ntfy Token', ntfyTokenI));
    row2.appendChild(makeField('超时秒', timeoutI));
    card.appendChild(row2);

    const btnRow = el('div', { class: 'btn-row' });
    const saveBtn = btn('保存通知设置', { classes: 'btn-primary', onClick: async () => {
      const body = { notify: {
        enabled: enabledCk.checked,
        webhook_url: webhookI.value.trim(),
        ntfy_url: ntfyUrlI.value.trim(),
        ntfy_topic: ntfyTopicI.value.trim(),
        ntfy_token: ntfyTokenI.value.trim() || '__keep__',
        timeout_sec: Number(timeoutI.value) || 8,
      } };
      await saveSettings(body, saveBtn);
    } });
    const testBtn = btn('发送测试', { onClick: testNotify });
    btnRow.append(saveBtn, testBtn);
    card.appendChild(btnRow);

    const testResult = el('div', { style: 'margin-top:10px;' });
    card.appendChild(testResult);
    container.appendChild(card);

    async function testNotify() {
      testResult.innerHTML = '';
      try {
        const resp = await api.post('/api/notify/test', { channel: '', title: '测试通知', message: 'hello from firerouterIoT' });
        const results = resp.results || [];
        if (!results.length) testResult.appendChild(el('div', { class: 'hint', text: resp.ok ? '已发送' : '未发送' }));
        for (const r of results) {
          const line = el('div', { class: 'hint' });
          line.textContent = `${r.channel}: ${r.ok ? '✓' : '✗'} ${r.detail || ''}`;
          testResult.appendChild(line);
        }
        toast('测试通知已提交', 'ok');
      } catch (e) { toast(e.message, 'err'); }
    }
  }

  // ---------- 留存 ----------
  function renderRetention() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: '数据留存' }));
    const r = settings.retention || {};
    const teleDays = el('input', { type: 'number', value: r.telemetry_days ?? 7 });
    const logDays = el('input', { type: 'number', value: r.rule_log_days ?? 14 });
    const evDays = el('input', { type: 'number', value: r.event_days ?? 14 });
    const maxRows = el('input', { type: 'number', value: r.max_telemetry_rows ?? 200000 });
    const maxDb = el('input', { type: 'number', value: r.max_db_size_mb ?? 96 });

    const row = el('div', { class: 'form-row-3' });
    row.append(makeField('遥测保留天数', teleDays), makeField('规则日志天数', logDays), makeField('事件天数', evDays));
    card.appendChild(row);
    const row2 = el('div', { class: 'form-row-3' });
    row2.append(makeField('遥测最大行数', maxRows), makeField('DB 上限 MB', maxDb), el('div'));
    card.appendChild(row2);
    const saveBtn = btn('保存留存设置', { classes: 'btn-primary', onClick: async () => {
      const body = { retention: {
        telemetry_days: Number(teleDays.value) || 7,
        rule_log_days: Number(logDays.value) || 14,
        event_days: Number(evDays.value) || 14,
        max_telemetry_rows: Number(maxRows.value) || 200000,
        max_db_size_mb: Number(maxDb.value) || 96,
      } };
      await saveSettings(body, saveBtn);
    } });
    card.appendChild(saveBtn);
    container.appendChild(card);
  }

  // ---------- 通用 ----------
  function renderGeneral() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: '通用' }));
    // firerouterIoT 品牌统一：旧库若仍保存旧站点名（CC-A80 IoT…），界面仅显示 firerouterIoT；
// 后续 IoT 团队把默认/数据库 site_name 改为 firerouterIoT 后此兜底不再触发。
const shownSiteName = (!settings.site_name || /^CC-A80\s*IoT/i.test(String(settings.site_name).trim()))
    ? 'firerouterIoT'
    : settings.site_name;
  const siteI = el('input', { type: 'text', value: shownSiteName });
    const autoCk = el('input', { type: 'checkbox' });
    autoCk.checked = !!settings.auto_register;
    const timeoutI = el('input', { type: 'number', value: settings.online_timeout_sec ?? 300 });
    card.appendChild(makeField('站点名称', siteI));
    card.appendChild(el('label', { class: 'inline-check' }, [autoCk, '自动注册未知设备（auto_register）']));
    card.appendChild(makeField('离线超时秒（online_timeout_sec，0=禁用）', timeoutI));
    const saveBtn = btn('保存通用设置', { classes: 'btn-primary', onClick: async () => {
      const body = {
        site_name: siteI.value.trim(),
        auto_register: autoCk.checked,
        online_timeout_sec: Number(timeoutI.value) || 0,
      };
      await saveSettings(body, saveBtn);
    } });
    card.appendChild(saveBtn);
    container.appendChild(card);
  }

  // ---------- BLE ----------
  function renderBle() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: '蓝牙（BLE）' }));
    const b = settings.ble || {};
    const enabledCk = el('input', { type: 'checkbox' });
    enabledCk.checked = !!b.enabled;
    const periodCk = el('input', { type: 'checkbox' });
    periodCk.checked = !!b.periodic_scan;
    const durI = el('input', { type: 'number', value: b.scan_duration_sec ?? 8 });
    const intervalI = el('input', { type: 'number', value: b.scan_interval_sec ?? 60 });
    const timeoutI = el('input', { type: 'number', value: b.online_timeout_sec ?? 90 });

    card.appendChild(el('label', { class: 'inline-check' }, [enabledCk, '启用 BLE 适配器']));
    card.appendChild(el('label', { class: 'inline-check' }, [periodCk, '周期被动扫描（periodic_scan）']));
    const row = el('div', { class: 'form-row-3' });
    row.append(makeField('扫描时长秒', durI), makeField('扫描间隔秒', intervalI), makeField('在线超时秒', timeoutI));
    card.appendChild(row);

    const saveBtn = btn('保存 BLE 设置', { classes: 'btn-primary', onClick: async () => {
      const body = { ble: {
        enabled: enabledCk.checked,
        periodic_scan: periodCk.checked,
        scan_duration_sec: Number(durI.value) || 8,
        scan_interval_sec: Number(intervalI.value) || 60,
        online_timeout_sec: Number(timeoutI.value) || 90,
      } };
      await saveSettings(body, saveBtn);
    } });
    card.appendChild(saveBtn);

    // 状态与操作
    if (bleStatus) {
      const st = bleStatus;
      const info = el('div', { class: 'kv-list', style: 'margin-top:14px;' });
      const rows = [
        ['状态', st.state || '—'],
        ['控制器', st.controller ? st.controller.hci : (st.controller || '—')],
        ['地址', st.controller ? (st.controller.address || '—') : '—'],
        ['已通电', st.controller && st.controller.powered ? '是' : '否'],
        ['扫描中', st.controller && st.controller.discovering ? '是' : '否'],
        ['发现设备数', String(st.discovered_count ?? bleResults.length)],
      ];
      for (const [k, v] of rows) {
        const kv = el('div', { class: 'kv' });
        kv.appendChild(el('div', { class: 'k', text: k }));
        kv.appendChild(el('div', { class: 'v', text: v }));
        info.appendChild(kv);
      }
      card.appendChild(info);
      if (st.error) card.appendChild(el('div', { class: 'error-box', text: st.error }));

      const opRow = el('div', { class: 'btn-row', style: 'margin-top:12px;' });
      const scanBtn = btn('立即扫描', { onClick: startScan });
      const stopBtn = btn('停止扫描', { onClick: stopScan });
      const recoverBtn = btn('软件恢复', { classes: 'btn-danger', onClick: recover });
      opRow.append(scanBtn, stopBtn, recoverBtn);
      card.appendChild(opRow);

      const actionResult = el('div', { style: 'margin-top:10px;' });
      card.appendChild(actionResult);
    }

    // 发现的设备
    if (bleResults.length) {
      card.appendChild(el('div', { class: 'card-title', text: '发现的蓝牙设备' }));
      const wrap = el('div', { class: 'table-wrap' });
      const table = el('table', { class: 'table' });
      const tb = el('tbody');
      for (const d of bleResults) {
        const tr = el('tr');
        tr.appendChild(el('td', { class: 'mono', text: d.address }));
        tr.appendChild(el('td', { text: d.name || '—' }));
        tr.appendChild(el('td', { text: String(d.rssi ?? '—') }));
        tr.appendChild(el('td', { text: d.connectable ? '可连接' : '不可连接' }));
        const ops = el('td');
        if (d.imported_device_id) {
          ops.appendChild(badge('已导入', 'ok'));
        } else {
          ops.appendChild(btn('导入', { sm: true, onClick: () => importBle(d) }));
        }
        tr.appendChild(ops);
        tb.appendChild(tr);
      }
      table.appendChild(tb);
      wrap.appendChild(table);
      card.appendChild(wrap);
    }

    container.appendChild(card);
  }

  async function saveSettings(body, btnRef, after) {
    btnRef.disabled = true;
    try {
      const resp = await api.put('/api/settings', body);
      settings = resp.settings || settings;
      store.setSettings(settings);
      toast('设置已保存', 'ok');
      if (after) after(resp);
      load();
    } catch (e) {
      toast(e.message, 'err');
    } finally {
      btnRef.disabled = false;
    }
  }

  async function startScan() {
    try {
      const dur = settings && settings.ble ? settings.ble.scan_duration_sec : 8;
      await api.post('/api/ble/scan', { duration_sec: dur });
      toast('扫描已开始', 'ok');
      setTimeout(loadBleScanThenRender, 1500);
    } catch (e) { toast(e.message, 'err'); }
  }
  async function stopScan() {
    try { await api.post('/api/ble/scan/stop', {}); toast('已停止扫描', 'ok'); }
    catch (e) { toast(e.message, 'err'); }
  }
  async function recover() {
    try {
      const resp = await api.post('/api/ble/recover', {});
      const result = resp.result || {};
      const steps = result.steps || [];
      const box = el('div');
      box.appendChild(el('div', { class: 'modal-msg', text: result.success ? '恢复成功' : '恢复未完全成功' }));
      const ul = el('ul', { class: 'steps-list' });
      for (const s of steps) {
        const li = el('li');
        li.appendChild(el('span', { class: s.ok ? 'step-ok' : 'step-fail', text: (s.ok ? '✓ ' : '✗ ') + s.name }));
        if (s.detail) li.appendChild(el('div', { class: 'hint mono', text: s.detail }));
        ul.appendChild(li);
      }
      box.appendChild(ul);
      if (result.error) box.appendChild(el('div', { class: 'error-box', text: result.error }));
      openModal(box, { large: true });
      load();
    } catch (e) { toast(e.message, 'err'); }
  }

  async function importBle(d) {
    const name = await promptName(d.name || d.address);
    if (name === null) return;
    try {
      await api.post('/api/ble/import', { address: d.address, name: name, room: '', device_id: '' });
      toast('已导入为设备', 'ok');
      load();
    } catch (e) { toast(e.message, 'err'); }
  }

  function promptName(defaultName) {
    return new Promise((resolve) => {
      const form = el('div');
      const nameI = el('input', { type: 'text', value: defaultName });
      form.appendChild(makeField('设备名称', nameI));
      const errBox = el('div');
      form.appendChild(errBox);
      const ok = btn('导入', { classes: 'btn-primary', onClick: () => m.close() });
      const cancel = btn('取消', { onClick: () => { m.close(); resolve(null); } });
      form.appendChild(el('div', { class: 'btn-row' }, [ok, cancel]));
      const m = openModal(form);
      ok.addEventListener('click', () => resolve(nameI.value.trim() || defaultName));
    });
  }

  function loadBleScanThenRender() { loadBleScan().then(() => render()); }

  function onEvent(type, data) {
    if (type === 'ble_status') {
      if (data && data.status) store.setBleStatus(data.status);
      loadBleScan().then(() => { if (!disposed) render(); });
    }
  }

  load();
  return { onEvent, destroy: () => { disposed = true; } };
}

function formRow(parent, node) { parent.appendChild(node); }

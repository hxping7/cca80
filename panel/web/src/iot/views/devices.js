// 设备列表与设备详情。
// 来源：复制自 iot-gateway/web/static/js/views/devices.js；面板内嵌改造：
//  - location.hash 跳转改为 navigateLegacy（面板 router 导航到 /iot/devices[/:id]）；
//  - 业务逻辑与视图结构保持不变。
import { api, ApiError } from '../api.js';
import { navigateLegacy } from '../nav.js';
import { store } from '../store.js';
import {
  el, btn, badge, makeSelect, makeField, emptyState, loadingState, errorBox,
  toast, fmtTime, displayValue, confirmDialog, openModal,
} from '../ui.js';

// ================= 设备列表 =================

export function list(container) {
  let filters = { room: '', protocol: '', online: '', q: '' };
  let rooms = [];
  let items = [];
  let disposed = false;

  container.innerHTML = '';
  container.appendChild(loadingState());

  const head = el('div', { class: 'page-head' });
  const headTitle = el('div');
  headTitle.appendChild(el('h1', { text: '设备' }));
  headTitle.appendChild(el('div', { class: 'sub', text: 'MQTT / BLE 设备列表' }));
  const addBtn = btn('新增设备', { classes: 'btn-primary', onClick: () => openDeviceForm({ onSaved: () => reload() }) });
  head.append(headTitle, addBtn);

  const filterBar = el('div', { class: 'filter-bar' });
  const roomSel = makeSelect([], { placeholder: '全部房间' });
  const protocolSel = makeSelect(
    [{ value: 'mqtt', label: 'MQTT' }, { value: 'ble', label: 'BLE' }],
    { placeholder: '全部协议' }
  );
  const onlineSel = makeSelect(
    [{ value: '1', label: '在线' }, { value: '0', label: '离线' }],
    { placeholder: '全部状态' }
  );
  const qInput = el('input', { type: 'text', placeholder: '搜索名称 / 地址…' });
  qInput.classList.add('grow');

  [roomSel, protocolSel, onlineSel].forEach((sel) => {
    sel.addEventListener('change', () => {
      filters.room = roomSel.value;
      filters.protocol = protocolSel.value;
      filters.online = onlineSel.value;
      reload();
    });
  });
  let qTimer = null;
  qInput.addEventListener('input', () => {
    clearTimeout(qTimer);
    qTimer = setTimeout(() => { filters.q = qInput.value.trim(); reload(); }, 250);
  });

  filterBar.append(roomSel, protocolSel, onlineSel, qInput);

  const grid = el('div', { class: 'device-grid' });
  container.append(head, filterBar, grid);

  async function reload() {
    if (disposed) return;
    try {
      const qs = new URLSearchParams();
      if (filters.room) qs.set('room', filters.room);
      if (filters.protocol) qs.set('protocol', filters.protocol);
      if (filters.online) qs.set('online', filters.online);
      if (filters.q) qs.set('q', filters.q);
      const resp = await api.get('/api/devices' + (qs.toString() ? '?' + qs.toString() : ''));
      items = resp.items || [];
      if (!rooms.length) {
        const r = await api.get('/api/rooms');
        rooms = r.items || [];
        roomSel.innerHTML = '';
        roomSel.appendChild(el('option', { value: '', text: '全部房间' }));
        for (const rm of rooms) roomSel.appendChild(el('option', { value: rm.name, text: `${rm.name}（${rm.online}/${rm.count}）` }));
      }
      renderGrid();
    } catch (e) {
      grid.innerHTML = '';
      grid.appendChild(errorBox(e));
    }
  }

  function renderGrid() {
    grid.innerHTML = '';
    if (!items.length) {
      grid.appendChild(emptyState('暂无设备，点击右上角「新增设备」添加'));
      return;
    }
    for (const d of items) grid.appendChild(deviceCard(d));
  }

  function deviceCard(d) {
    const card = el('div', { class: 'device-card' });
    const headRow = el('div', { class: 'dc-head' });
    const name = el('div', { class: 'dc-name' });
    const dot = el('span', { class: 'dot ' + (d.online ? 'ok' : 'muted') });
    name.append(dot, el('span', { class: 'nm', text: d.name || d.id }));
    headRow.append(name, badge(d.protocol === 'ble' ? 'BLE' : 'MQTT', d.protocol === 'ble' ? 'info' : 'accent'));

    const meta = el('div', { class: 'dc-meta' });
    if (d.room) meta.appendChild(el('span', { text: '房间：' + d.room }));
    if (d.address) meta.appendChild(el('span', { class: 'mono', text: d.address }));
    if (d.model) meta.appendChild(el('span', { text: d.model }));

    const states = el('div', { class: 'dc-states' });
    const stateEntries = Object.values(d.state || {}).slice(0, 4);
    for (const p of stateEntries) {
      const chip = el('span', { class: 'state-chip' });
      chip.appendChild(el('span', { text: p.key + ': ' }));
      const b = el('b', { text: displayValue(p.value) });
      chip.appendChild(b);
      if (p.unit) chip.appendChild(el('span', { text: ' ' + p.unit }));
      states.appendChild(chip);
    }

    const foot = el('div', { class: 'dc-meta', style: 'margin-top:10px;' });
    foot.appendChild(el('span', { text: d.online ? '在线' : '离线' }));
    if (d.last_seen) foot.appendChild(el('span', { text: '最近：' + fmtTime(d.last_seen) }));
    if (d.rssi !== undefined && d.rssi !== null) foot.appendChild(el('span', { text: 'RSSI ' + d.rssi }));
    if (d.battery !== undefined && d.battery !== null) foot.appendChild(el('span', { text: '电池 ' + d.battery + '%' }));

    card.append(headRow, meta, states, foot);
    card.addEventListener('click', () => { navigateLegacy('#/devices/' + encodeURIComponent(d.id)); });
    return card;
  }

  function onEvent(type, data) {
    if (disposed) return;
    if (type === 'device_changed') { reload(); return; }
    if (data && data.device_id) {
      const idx = items.findIndex((x) => x.id === data.device_id);
      if (idx >= 0) {
        const cur = store.device(data.device_id);
        if (cur) { items[idx] = cur; renderGrid(); }
      }
    }
  }

  reload();
  return { onEvent, destroy: () => { disposed = true; } };
}

// ================= 设备详情 =================

export function detail(container, id) {
  let device = null;
  let telemetry = [];
  let events = [];
  let telemetryKey = '';
  let gattResult = null;
  let disposed = false;

  container.innerHTML = '';
  container.appendChild(loadingState());

  async function load() {
    if (disposed) return;
    try {
      device = await api.get('/api/devices/' + encodeURIComponent(id));
      await Promise.all([loadTelemetry(), loadEvents()]);
      render();
    } catch (e) {
      if (disposed) return;
      container.innerHTML = '';
      container.appendChild(errorBox(e));
    }
  }

  async function loadTelemetry() {
    try {
      const qs = new URLSearchParams();
      qs.set('limit', '50');
      if (telemetryKey) qs.set('key', telemetryKey);
      const resp = await api.get('/api/devices/' + encodeURIComponent(device.id) + '/telemetry?' + qs.toString());
      telemetry = resp.items || [];
    } catch { telemetry = []; }
  }

  async function loadEvents() {
    try {
      const resp = await api.get('/api/devices/' + encodeURIComponent(device.id) + '/events?limit=50');
      events = resp.items || [];
    } catch { events = []; }
  }

  function render() {
    if (disposed || !device) return;
    container.innerHTML = '';
    renderHeader();
    renderHints();
    renderProps();
    renderTelemetry();
    renderEvents();
    if (device.protocol === 'ble') renderGatt();
  }

  function renderHeader() {
    const card = el('div', { class: 'card' });
    const headRow = el('div', { class: 'page-head' });
    const title = el('div');
    const h = el('h1', { text: device.name || device.id });
    const dot = el('span', { class: 'dot ' + (device.online ? 'ok' : 'muted') });
    h.prepend(dot, ' ');
    title.append(h);
    title.appendChild(el('div', { class: 'sub', text: device.id }));

    const actions = el('div', { class: 'btn-row' });
    actions.appendChild(btn('返回', { onClick: () => { navigateLegacy('#/devices'); } }));
    actions.appendChild(btn('刷新', { onClick: () => load() }));
    actions.appendChild(btn('编辑', { onClick: () => openDeviceForm({ device, onSaved: (d) => { device = d || device; load(); } }) }));
    actions.appendChild(btn('删除', { classes: 'btn-danger', onClick: deleteDevice }));
    headRow.append(title, actions);
    card.appendChild(headRow);

    const meta = el('div', { class: 'kv-list' });
    const metaRows = [
      ['协议', device.protocol === 'ble' ? 'BLE' : 'MQTT'],
      ['房间', device.room || '—'],
      ['地址', device.address || '—'],
      ['型号', device.model || '—'],
      ['厂商', device.vendor || '—'],
      ['固件', device.firmware || '—'],
      ['风格', device.style || '—'],
      ['来源', device.source || '—'],
      ['最近在线', fmtTime(device.last_seen)],
    ];
    if (device.rssi !== undefined && device.rssi !== null) metaRows.push(['RSSI', String(device.rssi)]);
    if (device.battery !== undefined && device.battery !== null) metaRows.push(['电池', device.battery + '%']);
    for (const [k, v] of metaRows) {
      const kv = el('div', { class: 'kv' });
      kv.appendChild(el('div', { class: 'k', text: k }));
      kv.appendChild(el('div', { class: 'v', text: v }));
      meta.appendChild(kv);
    }
    card.appendChild(meta);
    container.appendChild(card);
  }

  function renderHints() {
    if (device.protocol === 'mqtt' && device.address) {
      const card = el('div', { class: 'card' });
      card.appendChild(el('div', { class: 'card-title', text: 'MQTT 接入主题' }));
      const base = 'cca80/' + device.address;
      const topics = ['telemetry', 'state', 'availability', 'event', 'set'].map((t) => base + '/' + t);
      const list = el('div', { class: 'kv-list' });
      for (const t of topics) {
        const kv = el('div', { class: 'kv' });
        kv.appendChild(el('div', { class: 'k', text: t.split('/').pop() }));
        kv.appendChild(el('div', { class: 'v mono', text: t }));
        list.appendChild(kv);
      }
      card.appendChild(list);
      container.appendChild(card);
    }
  }

  function renderProps() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: '属性实时值' }));
    const keys = Object.keys(device.state || {});
    if (!keys.length) {
      card.appendChild(emptyState('暂无属性数据'));
    } else {
      const grid = el('div', { class: 'prop-grid' });
      for (const key of keys.sort()) {
        const prop = device.state[key];
        const cap = capFor(device, key);
        grid.appendChild(propCard(prop, cap));
      }
      card.appendChild(grid);
    }
    container.appendChild(card);
  }

  function propCard(prop, cap) {
    const card = el('div', { class: 'prop-card' });
    card.appendChild(el('div', { class: 'pc-key', text: (cap && cap.label) || prop.key }));
    const valRow = el('div', { class: 'pc-value' });
    valRow.appendChild(document.createTextNode(displayValue(prop.value)));
    if (prop.unit) valRow.appendChild(el('span', { class: 'pc-unit', text: prop.unit }));
    card.appendChild(valRow);
    card.appendChild(el('div', { class: 'pc-ts', text: '更新于 ' + fmtTime(prop.ts) }));
    if (cap && cap.writable) card.appendChild(controlFor(prop, cap));
    return card;
  }

  function controlFor(prop, cap) {
    const wrap = el('div', { class: 'pc-ctrl' });
    const kind = cap.kind || 'text';
    const options = (cap.options && cap.options.length) ? cap.options : [];
    if (kind === 'binary') {
      const lab = el('label', { class: 'switch' });
      const input = el('input', { type: 'checkbox' });
      input.checked = truthy(prop.value);
      lab.append(input, el('span', { class: 'slider' }));
      input.addEventListener('change', () => {
        sendCommand(device, cap.command || 'set', { [prop.key]: input.checked ? 'ON' : 'OFF' });
      });
      wrap.appendChild(lab);
    } else if (options.length) {
      const sel = makeSelect(options.map((o) => ({ value: o, label: o })), { value: String(prop.value ?? '') });
      sel.addEventListener('change', () => sendCommand(device, cap.command || 'set', { [prop.key]: sel.value }));
      wrap.appendChild(sel);
    } else if (kind === 'number') {
      const row = el('div', { class: 'btn-row' });
      const input = el('input', { type: 'number', value: prop.value ?? '' });
      const send = btn('发送', { sm: true, onClick: () => sendCommand(device, cap.command || 'set', { [prop.key]: input.value }) });
      row.append(input, send);
      wrap.appendChild(row);
    } else if (kind === 'button') {
      wrap.appendChild(btn('执行', { sm: true, onClick: () => sendCommand(device, cap.command || cap.key || 'read', {}) }));
    } else {
      const row = el('div', { class: 'btn-row' });
      const input = el('input', { type: 'text', value: displayValue(prop.value) });
      const send = btn('发送', { sm: true, onClick: () => sendCommand(device, cap.command || 'set', { [prop.key]: input.value }) });
      row.append(input, send);
      wrap.appendChild(row);
    }
    return wrap;
  }

  async function sendCommand(dev, command, params) {
    try {
      const resp = await api.post(`/api/devices/${encodeURIComponent(dev.id)}/command`, { command, params });
      const r = resp && resp.result;
      if (r && r.ok) toast(r.message || '命令已下发', 'ok');
      else toast((r && r.message) || '命令未成功', 'warn');
      return r;
    } catch (e) {
      toast(e.message, 'err');
      throw e;
    }
  }

  function renderTelemetry() {
    const card = el('div', { class: 'card' });
    const head = el('div', { class: 'card-title' });
    head.appendChild(el('span', { text: '遥测历史' }));
    const keys = Object.keys(device.state || {});
    if (keys.length) {
      const sel = makeSelect(keys.map((k) => ({ value: k, label: k })), { value: telemetryKey || keys[0] });
      sel.addEventListener('change', async () => { telemetryKey = sel.value; await loadTelemetry(); renderTelemetry(); });
      head.appendChild(sel);
    }
    card.appendChild(head);

    const points = telemetry.filter((p) => !telemetryKey || p.key === telemetryKey);
    const numeric = points.filter((p) => !Number.isNaN(Number(p.value)));
    if (numeric.length >= 2) card.appendChild(sparkline(numeric));

    const wrap = el('div', { class: 'table-wrap' });
    const table = el('table', { class: 'table' });
    const thead = el('thead');
    const trh = el('tr');
    ['时间', '键', '值', '单位'].forEach((t) => trh.appendChild(el('th', { text: t })));
    thead.appendChild(trh);
    table.appendChild(thead);
    const tbody = el('tbody');
    for (const p of points.slice(0, 15)) {
      const tr = el('tr');
      tr.appendChild(el('td', { text: fmtTime(p.ts) }));
      tr.appendChild(el('td', { class: 'mono', text: p.key }));
      tr.appendChild(el('td', { text: displayValue(p.value) }));
      tr.appendChild(el('td', { text: p.unit || '—' }));
      tbody.appendChild(tr);
    }
    table.appendChild(tbody);
    wrap.appendChild(table);
    if (!points.length) card.appendChild(emptyState('暂无遥测数据'));
    else card.appendChild(wrap);
    container.appendChild(card);
  }

  function renderEvents() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: '事件' }));
    if (!events.length) {
      card.appendChild(emptyState('暂无事件'));
    } else {
      const wrap = el('div', { class: 'table-wrap' });
      const table = el('table', { class: 'table' });
      const tbody = el('tbody');
      for (const ev of events.slice(0, 30)) {
        const tr = el('tr');
        tr.appendChild(el('td', { text: fmtTime(ev.ts) }));
        tr.appendChild(el('td', { text: ev.type || '—' }));
        tr.appendChild(el('td', { class: 'mono', text: ev.name || '—' }));
        const dataCell = el('td', { class: 'mono' });
        dataCell.textContent = ev.data ? JSON.stringify(ev.data) : '—';
        tr.appendChild(dataCell);
        tbody.appendChild(tr);
      }
      table.appendChild(tbody);
      wrap.appendChild(table);
      card.appendChild(wrap);
    }
    container.appendChild(card);
  }

  function renderGatt() {
    const card = el('div', { class: 'card' });
    const head = el('div', { class: 'card-title' });
    head.appendChild(el('span', { text: 'BLE GATT 读取' }));
    head.appendChild(btn('读取 GATT', { classes: 'btn-primary', onClick: readGatt }));
    card.appendChild(head);

    if (gattResult) {
      if (gattResult.error) card.appendChild(el('div', { class: 'error-box', text: gattResult.error }));
      if (gattResult.name) card.appendChild(el('div', { class: 'hint', text: `名称：${gattResult.name}　RSSI：${gattResult.rssi ?? '—'}　连接：${gattResult.connected ? '是' : '否'}` }));

      const readings = gattResult.readings || {};
      const rKeys = Object.keys(readings);
      if (rKeys.length) {
        card.appendChild(el('div', { class: 'card-title', text: '读数' }));
        const grid = el('div', { class: 'prop-grid' });
        for (const k of rKeys) {
          const p = el('div', { class: 'prop-card' });
          p.appendChild(el('div', { class: 'pc-key', text: k }));
          p.appendChild(el('div', { class: 'pc-value', text: displayValue(readings[k]) }));
          grid.appendChild(p);
        }
        card.appendChild(grid);
      }

      const services = gattResult.services || [];
      if (services.length) {
        card.appendChild(el('div', { class: 'card-title', text: '服务与特征' }));
        for (const svc of services) {
          const svcCard = el('div', { class: 'rule-section' });
          svcCard.appendChild(el('div', { class: 'mono', text: '服务 ' + svc.uuid }));
          const chars = svc.characteristics || [];
          for (const ch of chars) {
            const line = el('div', { class: 'hint' });
            const chVal = (ch.value_text || ch.value_hex || ch.value_num) ?? '—';
            line.textContent = `特征 ${ch.uuid}　值: ${chVal}${ch.known ? '　(' + ch.known + ')' : ''}`;
            svcCard.appendChild(line);
          }
          card.appendChild(svcCard);
        }
      }

      const meta = gattResult.meta || {};
      const mKeys = Object.keys(meta);
      if (mKeys.length) {
        card.appendChild(el('div', { class: 'card-title', text: '设备元数据' }));
        const kv = el('div', { class: 'kv-list' });
        for (const k of mKeys) {
          const item = el('div', { class: 'kv' });
          item.appendChild(el('div', { class: 'k', text: k }));
          item.appendChild(el('div', { class: 'v', text: String(meta[k]) }));
          kv.appendChild(item);
        }
        card.appendChild(kv);
      }
    } else {
      card.appendChild(emptyState('点击「读取 GATT」连接并读取蓝牙设备服务'));
    }
    container.appendChild(card);
  }

  async function readGatt() {
    try {
      gattResult = await api.post('/api/ble/devices/' + encodeURIComponent(device.address) + '/read', {});
      renderGatt();
      toast('GATT 读取完成', 'ok');
    } catch (e) {
      toast(e.message, 'err');
    }
  }

  async function deleteDevice() {
    const ok = await confirmDialog({ title: '删除设备', message: `确定删除「${device.name || device.id}」吗？其遥测与事件将一并删除。`, okText: '删除' });
    if (!ok) return;
    try {
      await api.del('/api/devices/' + encodeURIComponent(device.id));
      toast('设备已删除', 'ok');
      navigateLegacy('#/devices');
    } catch (e) { toast(e.message, 'err'); }
  }

  function onEvent(type, data) {
    if (disposed || !data) return;
    if (data.device_id && data.device_id !== device.id) return;
    if (type === 'device_changed' && data.action === 'deleted') {
      navigateLegacy('#/devices');
      return;
    }
    const cur = store.device(device.id);
    if (cur) device = cur;
    if (type === 'device_event') {
      events.unshift(data);
      if (events.length > 50) events.length = 50;
      renderEvents();
      return;
    }
    loadTelemetry().then(() => { if (!disposed) render(); });
  }

  load();
  return { onEvent, destroy: () => { disposed = true; } };
}

// ---------- 设备新增 / 编辑弹窗（共用） ----------

function openDeviceForm({ device, onSaved }) {
  const isEdit = !!device;
  const errBox = el('div');
  const form = el('div');

  const nameI = el('input', { type: 'text', value: device ? device.name : '' });
  const roomI = el('input', { type: 'text', value: device ? device.room : '' });
  const protocolSel = makeSelect(
    [{ value: 'mqtt', label: 'MQTT' }, { value: 'ble', label: 'BLE' }],
    { value: device ? device.protocol : 'mqtt' }
  );
  const addressI = el('input', { type: 'text', value: device ? device.address : '' });
  const styleSel = makeSelect(
    [{ value: 'cca80', label: 'cca80' }, { value: 'tasmota', label: 'tasmota' }, { value: 'esphome', label: 'esphome' }],
    { value: device ? device.style || 'cca80' : 'cca80' }
  );
  const modelI = el('input', { type: 'text', value: device ? device.model || '' : '' });
  const vendorI = el('input', { type: 'text', value: device ? device.vendor || '' : '' });
  const firmwareI = el('input', { type: 'text', value: device ? device.firmware || '' : '' });
  const enabledCk = el('input', { type: 'checkbox' });
  enabledCk.checked = device ? device.enabled : true;

  const styleRow = makeField('设备风格', styleSel, '仅 MQTT 设备：cca80 / tasmota / esphome');
  protocolSel.addEventListener('change', () => {
    styleRow.style.display = protocolSel.value === 'mqtt' ? '' : 'none';
  });
  if (protocolSel.value !== 'mqtt') styleRow.style.display = 'none';

  form.appendChild(makeField('名称 *', nameI));
  form.appendChild(makeField('房间', roomI));
  const row1 = el('div', { class: 'form-row' });
  row1.appendChild(makeField('协议', protocolSel));
  row1.appendChild(makeField('地址', addressI, device && device.protocol === 'ble' ? 'MAC 地址，如 AA:BB:CC:DD:EE:FF' : 'MQTT 命名空间，字母数字 _ . -'));
  form.appendChild(row1);
  form.appendChild(styleRow);
  const row2 = el('div', { class: 'form-row' });
  row2.appendChild(makeField('型号', modelI));
  row2.appendChild(makeField('厂商', vendorI));
  form.appendChild(row2);
  form.appendChild(makeField('固件', firmwareI));
  form.appendChild(el('label', { class: 'inline-check' }, [enabledCk, '启用']));

  // 能力（capabilities）编辑器
  const capSection = el('div', { class: 'rule-section' });
  capSection.appendChild(el('div', { class: 'card-title', text: '能力 / 属性' }));
  const capRows = el('div');
  const capRowsState = [];
  const initialCaps = (device && device.capabilities) || [];
  for (const c of initialCaps) addCapRow(c);

  function addCapRow(cap) {
    const row = el('div', { class: 'action-row' });
    const keyI = el('input', { type: 'text', value: cap ? cap.key : '', placeholder: 'key' });
    const kindSel = makeSelect(
      [{ value: 'sensor', label: 'sensor' }, { value: 'binary', label: 'binary' }, { value: 'enum', label: 'enum' },
       { value: 'number', label: 'number' }, { value: 'text', label: 'text' }, { value: 'button', label: 'button' }],
      { value: cap ? cap.kind : 'sensor' }
    );
    const unitI = el('input', { type: 'text', value: cap ? cap.unit || '' : '', placeholder: '单位' });
    const writableCk = el('input', { type: 'checkbox' });
    writableCk.checked = !!(cap && cap.writable);
    const optionsI = el('input', { type: 'text', value: cap && cap.options ? cap.options.join(',') : '', placeholder: '枚举选项，逗号分隔' });
    const del = btn('删除', { sm: true, classes: 'btn-danger', onClick: () => { row.remove(); } });
    const r = el('div', { class: 'form-row-3' });
    r.append(makeField('key', keyI), makeField('类型', kindSel), makeField('单位', unitI));
    row.appendChild(r);
    const r2 = el('div', { class: 'form-row' });
    r2.appendChild(makeField('选项', optionsI));
    const wLab = el('label', { class: 'inline-check' }, [writableCk, '可写（可控制）']);
    r2.appendChild(wLab);
    row.append(r2, del);
    capRows.appendChild(row);
    capRowsState.push({ keyI, kindSel, unitI, writableCk, optionsI });
  }

  const addCapBtn = btn('添加能力', { sm: true, onClick: () => addCapRow(null) });
  capSection.append(capRows, addCapBtn);
  form.appendChild(capSection);
  form.appendChild(errBox);

  const saveBtn = btn(isEdit ? '保存修改' : '创建设备', { classes: 'btn-primary', onClick: save });
  const cancelBtn = btn('取消');
  const footer = el('div', { class: 'btn-row' });
  cancelBtn.addEventListener('click', () => m.close());
  footer.append(saveBtn, cancelBtn);
  form.appendChild(footer);

  const m = openModal(form, { large: true });

  async function save() {
    errBox.innerHTML = '';
    const name = nameI.value.trim();
    if (!name) { errBox.appendChild(errorBox(new ApiError(400, 'invalid_name', '名称必填'))); return; }
    const capabilities = capRowsState.map((c) => {
      const cap = { key: c.keyI.value.trim(), kind: c.kindSel.value, writable: c.writableCk.checked };
      if (c.unitI.value.trim()) cap.unit = c.unitI.value.trim();
      const opts = c.optionsI.value.split(',').map((s) => s.trim()).filter(Boolean);
      if (opts.length) cap.options = opts;
      return cap;
    }).filter((c) => c.key);

    const body = {
      name,
      room: roomI.value.trim(),
      protocol: protocolSel.value,
      address: addressI.value.trim(),
      style: styleSel.value,
      model: modelI.value.trim(),
      vendor: vendorI.value.trim(),
      firmware: firmwareI.value.trim(),
      enabled: enabledCk.checked,
      capabilities,
    };
    saveBtn.disabled = true;
    try {
      let resp;
      if (isEdit) resp = await api.patch('/api/devices/' + encodeURIComponent(device.id), body);
      else resp = await api.post('/api/devices', body);
      toast(isEdit ? '设备已更新' : '设备已创建', 'ok');
      m.close();
      if (onSaved) onSaved(resp);
    } catch (e) {
      errBox.appendChild(errorBox(e));
      saveBtn.disabled = false;
    }
  }
}

function capFor(dev, key) {
  return (dev.capabilities || []).find((c) => c.key === key);
}

function truthy(v) {
  if (typeof v === 'boolean') return v;
  if (v === null || v === undefined) return false;
  const s = String(v).toLowerCase();
  return s === 'on' || s === 'true' || s === '1' || s === 'yes';
}

function sparkline(points) {
  const w = 220, h = 40;
  const svg = el('svg', { class: 'spark', width: String(w), height: String(h), viewBox: `0 0 ${w} ${h}` });
  const nums = points.map((p) => Number(p.value));
  const min = Math.min(...nums), max = Math.max(...nums);
  const span = max - min || 1;
  const step = w / Math.max(points.length - 1, 1);
  const coords = points.map((p, i) => {
    const x = i * step;
    const y = h - 4 - ((Number(p.value) - min) / span) * (h - 8);
    return [x, y];
  });
  svg.appendChild(el('polyline', {
    fill: 'none', stroke: '#2dd4bf', 'stroke-width': '1.5',
    points: coords.map((c) => c.join(',')).join(' '),
  }));
  return svg;
}

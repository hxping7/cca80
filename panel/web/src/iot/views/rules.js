// 规则列表与规则编辑器。
// 来源：复制自 iot-gateway/web/static/js/views/rules.js；面板内嵌改造：
//  - location.hash 与 href="#/rules/..." 改为面板 router 导航（/iot/rules、/iot/rules/new、/iot/rules/:id）；
//  - 业务逻辑与视图结构保持不变。
import { api, ApiError } from '../api.js';
import { navigateLegacy, legacyHref } from '../nav.js';
import {
  el, btn, badge, makeSelect, makeField, emptyState, loadingState, errorBox,
  toast, fmtTime, confirmDialog, openModal,
} from '../ui.js';

const DAY_LABELS = ['日', '一', '二', '三', '四', '五', '六'];

// ================= 规则列表 =================

export function list(container) {
  let rules = [];
  let disposed = false;

  container.innerHTML = '';
  container.appendChild(loadingState());

  const head = el('div', { class: 'page-head' });
  const title = el('div');
  title.appendChild(el('h1', { text: '规则与自动化' }));
  title.appendChild(el('div', { class: 'sub', text: '触发条件 → 动作序列' }));
  const newBtn = btn('新建规则', { classes: 'btn-primary', onClick: () => { navigateLegacy('#/rules/new'); } });
  head.append(title, newBtn);

  const wrap = el('div', { class: 'table-wrap' });
  const table = el('table', { class: 'table' });
  const thead = el('thead');
  const trh = el('tr');
  ['名称', '启用', '触发条件', '动作', '上次触发', '操作'].forEach((t) => trh.appendChild(el('th', { text: t })));
  thead.appendChild(trh);
  table.appendChild(thead);
  const tbody = el('tbody');
  table.appendChild(tbody);
  wrap.appendChild(table);
  container.append(head, wrap);

  async function reload() {
    if (disposed) return;
    try {
      const resp = await api.get('/api/rules');
      rules = resp.items || [];
      render();
    } catch (e) {
      tbody.innerHTML = '';
      tbody.appendChild(errorBox(e));
    }
  }

  function render() {
    tbody.innerHTML = '';
    if (!rules.length) {
      const tr = el('tr');
      const td = el('td', { colspan: '6' });
      td.appendChild(emptyState('暂无规则，点击右上角「新建规则」'));
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }
    for (const r of rules) tbody.appendChild(row(r));
  }

  function row(r) {
    const tr = el('tr');
    const nameTd = el('td');
    const ruleHash = '#/rules/' + encodeURIComponent(r.id);
    const nameLink = el('a', {
      text: r.name,
      href: legacyHref(ruleHash),
      onClick: (e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
        e.preventDefault();
        navigateLegacy(ruleHash);
      },
    });
    nameTd.appendChild(nameLink);
    if (r.description) nameTd.appendChild(el('div', { class: 'hint', text: r.description }));
    tr.appendChild(nameTd);

    const enTd = el('td');
    const lab = el('label', { class: 'switch' });
    const ck = el('input', { type: 'checkbox' });
    ck.checked = !!r.enabled;
    lab.append(ck, el('span', { class: 'slider' }));
    ck.addEventListener('change', () => toggleEnabled(r, ck.checked));
    enTd.appendChild(lab);
    tr.appendChild(enTd);

    tr.appendChild(el('td', { class: 'mono', text: triggerSummary(r.trigger) }));
    tr.appendChild(el('td', { text: String((r.actions || []).length) }));
    tr.appendChild(el('td', { text: r.last_triggered_at ? fmtTime(r.last_triggered_at) : '—' }));

    const ops = el('td');
    const opsRow = el('div', { class: 'btn-row' });
    opsRow.appendChild(btn('编辑', { sm: true, onClick: () => { navigateLegacy('#/rules/' + encodeURIComponent(r.id)); } }));
    opsRow.appendChild(btn('执行', { sm: true, onClick: () => runNow(r) }));
    opsRow.appendChild(btn('日志', { sm: true, onClick: () => showLogs(r) }));
    opsRow.appendChild(btn('删除', { sm: true, classes: 'btn-danger', onClick: () => removeRule(r) }));
    ops.appendChild(opsRow);
    tr.appendChild(ops);
    return tr;
  }

  async function toggleEnabled(rule, enabled) {
    const body = rulePayload(rule);
    body.enabled = enabled;
    try {
      await api.put('/api/rules/' + encodeURIComponent(rule.id), body);
      rule.enabled = enabled;
      toast(enabled ? '规则已启用' : '规则已停用', 'ok');
      reload();
    } catch (e) {
      toast(e.message, 'err');
      reload();
    }
  }

  async function runNow(rule) {
    try {
      const resp = await api.post('/api/rules/' + encodeURIComponent(rule.id) + '/run', {});
      const log = resp && resp.log;
      if (log) toast('手动执行完成：' + statusText(log.status), log.status === 'success' ? 'ok' : 'warn');
      reload();
    } catch (e) { toast(e.message, 'err'); }
  }

  async function showLogs(rule) {
    const box = el('div');
    box.appendChild(el('div', { class: 'modal-msg', text: `规则「${rule.name}」最近执行日志` }));
    try {
      const resp = await api.get('/api/rules/' + encodeURIComponent(rule.id) + '/logs?limit=50');
      const items = resp.items || [];
      if (!items.length) box.appendChild(emptyState('暂无日志'));
      else {
        const wrap = el('div', { class: 'table-wrap' });
        const table = el('table', { class: 'table' });
        const tb = el('tbody');
        for (const l of items) {
          const tr = el('tr');
          tr.appendChild(el('td', { text: fmtTime(l.ts) }));
          tr.appendChild(el('td', {}, [badge(statusText(l.status), statusKind(l.status))]));
          tr.appendChild(el('td', { class: 'mono', text: l.trigger || '—' }));
          tr.appendChild(el('td', { text: l.duration_ms + ' ms' }));
          tb.appendChild(tr);
        }
        table.appendChild(tb);
        wrap.appendChild(table);
        box.appendChild(wrap);
      }
    } catch (e) { box.appendChild(errorBox(e)); }
    openModal(box, { large: true });
  }

  async function removeRule(rule) {
    const ok = await confirmDialog({ title: '删除规则', message: `确定删除规则「${rule.name}」吗？`, okText: '删除' });
    if (!ok) return;
    try {
      await api.del('/api/rules/' + encodeURIComponent(rule.id));
      toast('规则已删除', 'ok');
      reload();
    } catch (e) { toast(e.message, 'err'); }
  }

  function onEvent(type) {
    if (type === 'rule_triggered' || type === 'rule_log') reload();
  }

  reload();
  return { onEvent, destroy: () => { disposed = true; } };
}

// ================= 规则编辑器 =================

export function editor(container, ruleId) {
  let rule = null;
  let devices = [];
  let disposed = false;
  const isNew = !ruleId;

  container.innerHTML = '';
  container.appendChild(loadingState());

  async function load() {
    if (disposed) return;
    try {
      const devResp = await api.get('/api/devices');
      devices = devResp.items || [];
      if (!isNew) {
        rule = await api.get('/api/rules/' + encodeURIComponent(ruleId));
      } else {
        rule = { name: '', description: '', enabled: true, cooldown_sec: 0, trigger: { type: 'threshold' }, actions: [] };
      }
      render();
    } catch (e) {
      container.innerHTML = '';
      container.appendChild(errorBox(e));
    }
  }

  function deviceOptions(allowAny) {
    const opts = devices.map((d) => ({ value: d.id, label: `${d.name || d.id}（${d.address || d.id}）` }));
    if (allowAny) opts.unshift({ value: '', label: '任意设备' });
    return opts;
  }

  function render() {
    if (disposed) return;
    container.innerHTML = '';

    const head = el('div', { class: 'page-head' });
    const h = el('h1', { text: isNew ? '新建规则' : '编辑规则' });
    const back = btn('返回', { onClick: () => { navigateLegacy('#/rules'); } });
    head.append(h, back);
    container.appendChild(head);

    const errBox = el('div');

    // 基本信息
    const basic = el('div', { class: 'card' });
    basic.appendChild(el('div', { class: 'card-title', text: '基本信息' }));
    const nameI = el('input', { type: 'text', value: rule.name || '' });
    const descI = el('input', { type: 'text', value: rule.description || '' });
    const enCk = el('input', { type: 'checkbox' });
    enCk.checked = rule.enabled !== false;
    const coolI = el('input', { type: 'number', value: rule.cooldown_sec ?? 0 });
    coolI.min = '0';
    basic.appendChild(makeField('名称 *', nameI));
    basic.appendChild(makeField('描述', descI));
    const row = el('div', { class: 'form-row' });
    row.appendChild(makeField('冷却秒（cooldown_sec）', coolI, '距上次触发不足 N 秒时跳过'));
    row.appendChild(el('label', { class: 'inline-check' }, [enCk, '启用规则']));
    basic.appendChild(row);
    container.appendChild(basic);

    // 触发条件
    const trigCard = el('div', { class: 'card' });
    trigCard.appendChild(el('div', { class: 'card-title', text: '触发条件' }));
    const tTypeSel = makeSelect(
      [{ value: 'threshold', label: 'threshold：数值阈值' },
       { value: 'state', label: 'state：状态 / 属性变化' },
       { value: 'event', label: 'event：设备事件' },
       { value: 'schedule', label: 'schedule：定时' }],
      { value: rule.trigger.type || 'threshold' }
    );
    trigCard.appendChild(makeField('触发类型', tTypeSel));
    const trigBody = el('div');
    trigCard.appendChild(trigBody);
    container.appendChild(trigCard);

    const t = rule.trigger || {};
    let modeSel = null;
    const state = {
      type: t.type || 'threshold',
      device_id: t.device_id || '',
      key: t.key || '',
      op: t.op || '>',
      value: t.value !== undefined && t.value !== null ? String(t.value) : '',
      for_sec: t.for_sec ?? 0,
      hysteresis: t.hysteresis ?? 0,
      at: t.at || '',
      days: Array.isArray(t.days) ? t.days : [],
      every_sec: t.every_sec ?? 60,
    };

    function renderTrigBody() {
      trigBody.innerHTML = '';
      const devSel = makeSelect(deviceOptions(true), { value: state.device_id });
      devSel.addEventListener('change', () => { state.device_id = devSel.value; });
      const keyInput = el('input', { type: 'text', value: state.key, list: 'key-list' });
      const keyList = el('datalist', { id: 'key-list' });
      const selDev = devices.find((d) => d.id === state.device_id);
      if (selDev) {
        const keys = new Set([...Object.keys(selDev.state || {}), ...(selDev.capabilities || []).map((c) => c.key)]);
        for (const k of keys) keyList.appendChild(el('option', { value: k }));
      }
      keyInput.addEventListener('input', () => { state.key = keyInput.value.trim(); });

      if (state.type === 'threshold') {
        const opSel = makeSelect(
          ['>', '>=', '<', '<=', '==', '!='].map((o) => ({ value: o, label: o })),
          { value: state.op }
        );
        opSel.addEventListener('change', () => { state.op = opSel.value; });
        const valI = el('input', { type: 'text', value: state.value });
        valI.addEventListener('input', () => { state.value = valI.value; });
        const forI = el('input', { type: 'number', value: state.for_sec });
        forI.min = '0';
        forI.addEventListener('input', () => { state.for_sec = Number(forI.value) || 0; });
        const hystI = el('input', { type: 'number', step: '0.1', value: state.hysteresis });
        hystI.min = '0';
        hystI.addEventListener('input', () => { state.hysteresis = Number(hystI.value) || 0; });

        trigBody.appendChild(makeField('设备', devSel));
        const r1 = el('div', { class: 'form-row-3' });
        r1.appendChild(makeField('属性 key', keyInput));
        r1.appendChild(makeField('运算符', opSel));
        r1.appendChild(makeField('阈值', valI));
        trigBody.appendChild(r1);
        const r2 = el('div', { class: 'form-row' });
        r2.appendChild(makeField('持续秒（for_sec）', forI));
        r2.appendChild(makeField('滞回（hysteresis）', hystI));
        trigBody.appendChild(r2);
        trigBody.appendChild(keyList);
      } else if (state.type === 'state') {
        const valI = el('input', { type: 'text', value: state.value, placeholder: 'online / offline 或属性期望值' });
        valI.addEventListener('input', () => { state.value = valI.value; });
        trigBody.appendChild(makeField('设备', devSel));
        const r1 = el('div', { class: 'form-row' });
        r1.appendChild(makeField('属性 key（online/offline 或属性名）', keyInput));
        r1.appendChild(makeField('期望值', valI));
        trigBody.appendChild(r1);
        trigBody.appendChild(keyList);
      } else if (state.type === 'event') {
        const nameI = el('input', { type: 'text', value: state.key, placeholder: '事件名，留空 = 任意事件' });
        nameI.addEventListener('input', () => { state.key = nameI.value.trim(); });
        trigBody.appendChild(makeField('设备（可空=任意设备）', devSel));
        trigBody.appendChild(makeField('事件名', nameI));
      } else if (state.type === 'schedule') {
        modeSel = makeSelect(
          [{ value: 'every', label: '每 N 秒' }, { value: 'at', label: '每天固定时间' }],
          { value: state.every_sec ? 'every' : 'at' }
        );
        const everyI = el('input', { type: 'number', value: state.every_sec });
        everyI.min = '5';
        const atI = el('input', { type: 'time', value: state.at });
        const daysBox = el('div', { class: 'btn-row' });
        const dayCks = [];
        DAY_LABELS.forEach((lb, i) => {
          const lab = el('label', { class: 'inline-check' });
          const ck = el('input', { type: 'checkbox' });
          ck.checked = state.days.includes(i);
          ck.addEventListener('change', () => {
            if (ck.checked) { if (!state.days.includes(i)) state.days.push(i); }
            else state.days = state.days.filter((x) => x !== i);
          });
          dayCks.push(ck);
          lab.append(ck, lb);
          daysBox.appendChild(lab);
        });
        const fieldWrap = (node) => (node && node.closest ? (node.closest('.form-group') || node) : node);
        const syncMode = () => {
          // 修正：输入框/日期容器需隐藏各自的 .form-group，而不是整个 trigBody，否则调度字段会被一起隐藏。
          fieldWrap(everyI).style.display = modeSel.value === 'every' ? '' : 'none';
          fieldWrap(atI).style.display = modeSel.value === 'at' ? '' : 'none';
          fieldWrap(daysBox).style.display = modeSel.value === 'at' ? '' : 'none';
        };
        modeSel.addEventListener('change', () => { syncMode(); });
        everyI.addEventListener('input', () => { state.every_sec = Number(everyI.value) || 60; });
        atI.addEventListener('input', () => { state.at = atI.value; });
        trigBody.appendChild(makeField('调度方式', modeSel));
        trigBody.appendChild(makeField('每 N 秒（≥5）', everyI));
        trigBody.appendChild(makeField('每天时间', atI));
        trigBody.appendChild(makeField('星期（空=每天）', daysBox));
        syncMode();
      }
    }

    tTypeSel.addEventListener('change', () => {
      state.type = tTypeSel.value;
      renderTrigBody();
    });
    renderTrigBody();

    // 动作列表
    const actCard = el('div', { class: 'card' });
    actCard.appendChild(el('div', { class: 'card-title', text: '动作序列（按顺序执行）' }));
    const actList = el('div');
    const actions = (rule.actions || []).map((a) => ({
      type: a.type || 'device_command',
      device_id: a.device_id || '',
      command: a.command || '',
      params: a.params || {},
      channel: a.channel || '',
      title: a.title || '',
      message: a.message || '',
      delay_sec: a.delay_sec ?? 1,
    }));

    function renderActions() {
      actList.innerHTML = '';
      actions.forEach((a, idx) => actList.appendChild(actionRow(a, idx)));
    }

    function actionRow(a, idx) {
      const row = el('div', { class: 'action-row' });
      const headRow = el('div', { class: 'ar-head' });
      const typeSel = makeSelect(
        [{ value: 'device_command', label: 'device_command：下发命令' },
         { value: 'notify', label: 'notify：通知' },
         { value: 'delay', label: 'delay：延时' }],
        { value: a.type }
      );
      typeSel.addEventListener('change', () => { a.type = typeSel.value; renderActions(); });
      const ops = el('div', { class: 'act-actions' });
      const up = btn('↑', { sm: true, title: '上移', onClick: () => { if (idx > 0) { [actions[idx - 1], actions[idx]] = [actions[idx], actions[idx - 1]]; renderActions(); } } });
      const down = btn('↓', { sm: true, title: '下移', onClick: () => { if (idx < actions.length - 1) { [actions[idx + 1], actions[idx]] = [actions[idx], actions[idx + 1]]; renderActions(); } } });
      const del = btn('删除', { sm: true, classes: 'btn-danger', onClick: () => { actions.splice(idx, 1); renderActions(); } });
      ops.append(up, down, del);
      headRow.append(typeSel, ops);
      row.appendChild(headRow);
      const body = el('div');

      if (a.type === 'device_command') {
        const devSel = makeSelect(deviceOptions(true), { value: a.device_id });
        devSel.addEventListener('change', () => { a.device_id = devSel.value; });
        const cmdI = el('input', { type: 'text', value: a.command, placeholder: '如 set / read' });
        cmdI.addEventListener('input', () => { a.command = cmdI.value.trim(); });
        const paramsI = el('textarea', { placeholder: 'params JSON，如 {\"power\":\"ON\"}' });
        paramsI.value = Object.keys(a.params || {}).length ? JSON.stringify(a.params) : '';
        paramsI.addEventListener('input', () => {
          try { a.params = paramsI.value.trim() ? JSON.parse(paramsI.value) : {}; } catch { /* 保留，保存时校验 */ }
        });
        body.appendChild(makeField('目标设备（空=触发设备）', devSel));
        body.appendChild(makeField('命令', cmdI));
        body.appendChild(makeField('params（JSON）', paramsI, '支持模板 {{value}} {{key}} {{device.name}}'));
      } else if (a.type === 'notify') {
        const chSel = makeSelect(
          [{ value: '', label: '默认渠道' }, { value: 'webhook', label: 'webhook' }, { value: 'ntfy', label: 'ntfy' }],
          { value: a.channel }
        );
        chSel.addEventListener('change', () => { a.channel = chSel.value; });
        const titleI = el('input', { type: 'text', value: a.title, placeholder: '通知标题' });
        titleI.addEventListener('input', () => { a.title = titleI.value; });
        const msgI = el('textarea', { placeholder: '通知正文' });
        msgI.value = a.message || '';
        msgI.addEventListener('input', () => { a.message = msgI.value; });
        body.appendChild(makeField('渠道', chSel));
        body.appendChild(makeField('标题', titleI));
        body.appendChild(makeField('正文', msgI, '可用模板：{{device.name}} {{value}} {{key}} {{rule.name}} {{time}}'));
      } else {
        const dI = el('input', { type: 'number', value: a.delay_sec });
        dI.min = '1'; dI.max = '300';
        dI.addEventListener('input', () => { a.delay_sec = Number(dI.value) || 1; });
        body.appendChild(makeField('延时秒（1..300）', dI));
      }
      row.appendChild(body);
      return row;
    }

    const addAct = btn('添加动作', { sm: true, onClick: () => { actions.push({ type: 'device_command', device_id: '', command: '', params: {}, channel: '', title: '', message: '', delay_sec: 1 }); renderActions(); } });
    actCard.append(actList, addAct);
    container.appendChild(actCard);
    renderActions();

    // 保存区
    const saveCard = el('div', { class: 'card' });
    saveCard.appendChild(errBox);
    const saveRow = el('div', { class: 'btn-row' });
    const saveBtn = btn(isNew ? '创建规则' : '保存修改', { classes: 'btn-primary', onClick: save });
    const cancelBtn = btn('取消', { onClick: () => { navigateLegacy('#/rules'); } });
    saveRow.append(saveBtn, cancelBtn);
    saveCard.appendChild(saveRow);
    container.appendChild(saveCard);

    function validate() {
      if (!nameI.value.trim()) return '名称必填';
      if (state.type === 'threshold') {
        if (!state.device_id) return 'threshold 触发需选择设备';
        if (!state.key) return 'threshold 触发需填写属性 key';
        if (state.value === '') return 'threshold 触发需填写阈值';
        if (Number.isNaN(Number(state.value))) return '阈值必须为数值';
      }
      if (state.type === 'state') {
        if (!state.device_id) return 'state 触发需选择设备';
        if (!state.key) return 'state 触发需填写属性 key';
      }
      if (state.type === 'schedule') {
        if (modeSel.value === 'every' && (!(state.every_sec >= 5))) return '周期调度每 N 秒须 ≥ 5';
        if (modeSel.value === 'at' && !state.at) return '请填写每天触发时间';
      }
      for (const a of actions) {
        if (a.type === 'device_command') {
          if (!a.command) return 'device_command 动作需填写命令';
          if (a.params && typeof a.params === 'string') return 'params 不是合法 JSON';
        }
        if (a.type === 'delay' && (a.delay_sec < 1 || a.delay_sec > 300)) return '延时须在 1..300 秒之间';
      }
      return null;
    }

    async function save() {
      errBox.innerHTML = '';
      const v = validate();
      if (v) { errBox.appendChild(errorBox(new ApiError(400, 'invalid_rule', v))); return; }

      const trigger = { type: state.type };
      if (state.device_id) trigger.device_id = state.device_id;
      if (state.key) trigger.key = state.key;
      if (state.type === 'threshold') {
        trigger.op = state.op;
        trigger.value = Number(state.value);
        if (state.for_sec) trigger.for_sec = state.for_sec;
        if (state.hysteresis) trigger.hysteresis = state.hysteresis;
      } else if (state.type === 'state') {
        if (state.value !== '') trigger.value = state.value;
      } else if (state.type === 'schedule') {
        if (modeSel.value === 'every') trigger.every_sec = state.every_sec;
        else { trigger.at = state.at; if (state.days.length) trigger.days = state.days; }
      }

      const body = {
        name: nameI.value.trim(),
        description: descI.value.trim(),
        enabled: enCk.checked,
        cooldown_sec: Number(coolI.value) || 0,
        trigger,
        actions: actions.map((a) => {
          const out = { type: a.type };
          if (a.type === 'device_command') {
            if (a.device_id) out.device_id = a.device_id;
            out.command = a.command;
            out.params = a.params || {};
          } else if (a.type === 'notify') {
            if (a.channel) out.channel = a.channel;
            out.title = a.title;
            out.message = a.message;
          } else {
            out.delay_sec = a.delay_sec;
          }
          return out;
        }),
      };

      saveBtn.disabled = true;
      try {
        if (isNew) await api.post('/api/rules', body);
        else await api.put('/api/rules/' + encodeURIComponent(ruleId), body);
        toast(isNew ? '规则已创建' : '规则已保存', 'ok');
        navigateLegacy('#/rules');
      } catch (e) {
        errBox.appendChild(errorBox(e));
        saveBtn.disabled = false;
      }
    }
  }

  load();
  return { destroy: () => { disposed = true; } };
}

// ---------- 辅助 ----------

function rulePayload(rule) {
  return JSON.parse(JSON.stringify(rule));
}

function triggerSummary(t) {
  if (!t) return '—';
  const dev = t.device_id || '任意设备';
  switch (t.type) {
    case 'threshold': return `当 ${dev} / ${t.key} ${t.op} ${t.value}${t.for_sec ? `（持续 ${t.for_sec}s）` : ''}`;
    case 'state': return `当 ${dev} / ${t.key} = ${t.value !== undefined && t.value !== null ? t.value : '在线'}`;
    case 'event': return `事件 ${dev}：${t.key || '任意事件'}`;
    case 'schedule':
      if (t.every_sec) return `每 ${t.every_sec} 秒`;
      return `每天 ${t.at || '--:--'}${t.days && t.days.length ? '（周' + t.days.map((d) => DAY_LABELS[d]).join('、') + '）' : ''}`;
    default: return '—';
  }
}

function statusText(s) {
  return { success: '成功', partial: '部分成功', failed: '失败', skipped: '跳过' }[s] || s;
}

function statusKind(s) {
  return { success: 'ok', partial: 'warn', failed: 'err', skipped: 'info' }[s] || '';
}

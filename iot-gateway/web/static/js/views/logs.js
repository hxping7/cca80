// 规则执行日志页（#/logs）。
import { api } from '../api.js';
import {
  el, btn, badge, makeSelect, emptyState, loadingState, errorBox,
  fmtTime,
} from '../ui.js';

export function view(container) {
  let logs = [];
  let rules = [];
  let ruleId = '';
  let status = '';
  let disposed = false;
  let pollTimer = null;

  container.innerHTML = '';
  container.appendChild(loadingState());

  const head = el('div', { class: 'page-head' });
  const title = el('div');
  title.appendChild(el('h1', { text: '规则日志' }));
  title.appendChild(el('div', { class: 'sub', text: '规则执行记录与步骤明细' }));
  head.appendChild(title);

  const filterBar = el('div', { class: 'filter-bar' });
  const ruleSel = makeSelect([], { placeholder: '全部规则' });
  const statusSel = makeSelect(
    [{ value: 'success', label: '成功' }, { value: 'partial', label: '部分成功' },
     { value: 'failed', label: '失败' }, { value: 'skipped', label: '跳过' }],
    { placeholder: '全部状态' }
  );
  const refreshBtn = btn('刷新', { onClick: reload });
  ruleSel.addEventListener('change', () => { ruleId = ruleSel.value; reload(); });
  statusSel.addEventListener('change', () => { status = statusSel.value; reload(); });
  filterBar.append(ruleSel, statusSel, refreshBtn);

  const wrap = el('div', { class: 'table-wrap' });
  const table = el('table', { class: 'table' });
  const thead = el('thead');
  const trh = el('tr');
  ['时间', '规则', '状态', '触发摘要', '耗时', '步骤'].forEach((t) => trh.appendChild(el('th', { text: t })));
  thead.appendChild(trh);
  table.appendChild(thead);
  const tbody = el('tbody');
  table.appendChild(tbody);
  wrap.appendChild(table);
  container.append(head, filterBar, wrap);

  async function reload() {
    if (disposed) return;
    try {
      const qs = new URLSearchParams();
      qs.set('limit', '100');
      if (ruleId) qs.set('rule_id', ruleId);
      if (status) qs.set('status', status);
      const resp = await api.get('/api/rule-logs?' + qs.toString());
      logs = resp.items || [];
      if (!rules.length) {
        const r = await api.get('/api/rules');
        rules = r.items || [];
        ruleSel.innerHTML = '';
        ruleSel.appendChild(el('option', { value: '', text: '全部规则' }));
        for (const rl of rules) ruleSel.appendChild(el('option', { value: rl.id, text: rl.name }));
      }
      render();
    } catch (e) {
      tbody.innerHTML = '';
      tbody.appendChild(errorBox(e));
    }
  }

  function render() {
    tbody.innerHTML = '';
    if (!logs.length) {
      const tr = el('tr');
      const td = el('td', { colspan: '6' });
      td.appendChild(emptyState('暂无日志'));
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }
    for (const l of logs) tbody.appendChild(row(l));
  }

  function row(l) {
    const tr = el('tr');
    tr.appendChild(el('td', { text: fmtTime(l.ts) }));
    tr.appendChild(el('td', { text: l.rule_name || l.rule_id || '—' }));
    tr.appendChild(el('td', {}, [badge(statusText(l.status), statusKind(l.status))]));
    tr.appendChild(el('td', { class: 'mono', text: l.trigger || '—' }));
    tr.appendChild(el('td', { text: (l.duration_ms ?? 0) + ' ms' }));
    const steps = l.steps || [];
    const td = el('td');
    if (steps.length) {
      const toggle = btn(steps.length + ' 步', { sm: true, onClick: () => detailRow.classList.toggle('hidden') });
      td.appendChild(toggle);
    } else {
      td.appendChild(el('span', { text: '—' }));
    }
    tr.appendChild(td);

    const detailRow = el('tr');
    detailRow.classList.add('hidden');
    const detailTd = el('td', { colspan: '6' });
    const stepsList = el('ul', { class: 'steps-list' });
    for (const s of steps) {
      const li = el('li');
      const cls = s.ok ? 'step-ok' : 'step-fail';
      li.appendChild(el('span', { class: cls, text: (s.ok ? '✓ ' : '✗ ') + s.type + (s.target ? ' → ' + s.target : '') }));
      if (s.detail) li.appendChild(el('div', { class: 'hint mono', text: s.detail }));
      stepsList.appendChild(li);
    }
    if (l.message) detailTd.appendChild(el('div', { class: 'hint', text: l.message }));
    detailTd.appendChild(stepsList);
    detailRow.appendChild(detailTd);
    tr.after(detailRow);
    return tr;
  }

  function onEvent(type) {
    if (type === 'rule_log' || type === 'rule_triggered') reload();
  }

  reload();
  pollTimer = setInterval(() => { if (!disposed) reload(); }, 10000);

  return {
    onEvent,
    destroy: () => { disposed = true; clearInterval(pollTimer); },
  };
}

function statusText(s) {
  return { success: '成功', partial: '部分成功', failed: '失败', skipped: '跳过' }[s] || s;
}
function statusKind(s) {
  return { success: 'ok', partial: 'warn', failed: 'err', skipped: 'info' }[s] || '';
}

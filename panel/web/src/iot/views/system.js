// 系统状态页：全量状态展示 + 审计日志。
import { api } from '../api.js';
import { store } from '../store.js';
import {
  el, emptyState, loadingState, errorBox, fmtTime, fmtUptime, fmtMB,
} from '../ui.js';

export function view(container) {
  let status = null;
  let audit = [];
  let disposed = false;
  let pollTimer = null;

  container.innerHTML = '';
  container.appendChild(loadingState());

  async function load() {
    if (disposed) return;
    try {
      const [s, a] = await Promise.all([
        api.get('/api/system/status'),
        api.get('/api/audit?limit=30').catch(() => ({ items: [] })),
      ]);
      status = s;
      audit = a.items || [];
      render();
    } catch (e) {
      if (disposed) return;
      container.innerHTML = '';
      container.appendChild(errorBox(e));
    }
  }

  function render() {
    if (disposed || !status) return;
    container.innerHTML = '';
    const head = el('div', { class: 'page-head' });
    const t = el('div');
    t.appendChild(el('h1', { text: '系统状态' }));
    const sse = store.state.sse;
    t.appendChild(el('div', { class: 'sub' }, [
      el('span', { class: 'dot ' + (sse.connected ? 'ok' : 'err') }),
      ' 实时通道：' + (sse.connected ? '已连接' : '已断开') + (sse.lastAt ? '（最近 ' + fmtTime(sse.lastAt) + '）' : ''),
    ]));
    head.appendChild(t);
    container.appendChild(head);

    // 构建 / 主机
    section('构建与主机', [
      ['版本', status.version || '—'],
      ['Commit', status.commit || '—'],
      ['构建时间', status.build_time || '—'],
      ['Go 版本', status.go_version || '—'],
      ['主机', status.hostname || '—'],
      ['内核', status.kernel || '—'],
      ['OS / 架构', `${status.os || '—'} / ${status.arch || '—'}`],
      ['CPU 核数', String(status.cpus ?? '—')],
      ['运行时间', fmtUptime(status.uptime_sec)],
      ['启动时间', fmtTime(status.started_at)],
    ]);

    // 进程资源
    section('进程资源', [
      ['RSS', fmtMB(status.rss_mb), '峰值 ' + fmtMB(status.rss_peak_mb)],
      ['堆内存', fmtMB(status.heap_mb)],
      ['系统占用', fmtMB(status.sys_mb)],
      ['Goroutine', String(status.goroutines ?? '—')],
      ['GC 次数', String(status.num_gc ?? '—')],
      ['CPU 温度', status.cpu_temp_c !== undefined && status.cpu_temp_c !== null ? status.cpu_temp_c + ' °C' : '—'],
    ]);

    // 内存
    if (status.mem) {
      const m = status.mem;
      section('系统内存', [
        ['总量', fmtMB(m.total_mb)],
        ['已用', fmtMB(m.used_mb)],
        ['可用', fmtMB(m.available_mb)],
        ['Swap 总量', fmtMB(m.swap_total_mb)],
        ['Swap 已用', fmtMB(m.swap_used_mb)],
      ]);
    }

    // 负载 / 磁盘
    if (status.load) {
      section('负载', [
        ['1 分钟', String(status.load.load1 ?? '—')],
        ['5 分钟', String(status.load.load5 ?? '—')],
        ['15 分钟', String(status.load.load15 ?? '—')],
      ]);
    }
    if (status.disk) {
      const d = status.disk;
      section('磁盘', [
        ['总量', fmtMB(d.total_mb)],
        ['已用', fmtMB(d.used_mb)],
        ['可用', fmtMB(d.avail_mb)],
        ['使用率', (d.use_percent ?? '—') + '%'],
      ]);
    }

    // 存储 / 计数
    section('存储与计数', [
      ['数据目录', status.data_dir || '—'],
      ['目录占用', fmtMB(status.data_dir_mb)],
      ['DB 大小', fmtMB(status.db_mb)],
      ['WAL 大小', fmtMB(status.wal_mb)],
    ]);
    if (status.counts) {
      section('对象计数', [
        ['设备', String(status.counts.devices ?? '—')],
        ['在线', String(status.counts.online ?? '—')],
        ['规则', String(status.counts.rules ?? '—')],
        ['启用规则', String(status.counts.enabled_rules ?? '—')],
        ['MQTT 账号', String(status.counts.mqtt_users ?? '—')],
        ['BLE 设备', String(status.counts.ble_devices ?? '—')],
      ]);
    }

    // 总线
    if (status.bus) {
      section('事件总线', [
        ['订阅者', String(status.bus.subscribers ?? '—')],
        ['已发布', String(status.bus.published ?? '—')],
        ['丢弃', String(status.bus.dropped ?? '—')],
        ['最近事件', fmtTime(status.bus.last_event)],
      ]);
    }

    // MQTT / BLE 摘要
    if (status.mqtt) {
      const q = status.mqtt;
      section('MQTT 摘要', [
        ['状态', q.running ? '运行中' : '已停止'],
        ['监听', `${q.bind || '—'}:${q.port ?? '—'}`],
        ['客户端', String(q.clients ?? '—')],
        ['订阅数', String(q.subscriptions ?? '—')],
        ['已接收', String(q.msgs_received ?? '—')],
        ['已发送', String(q.msgs_sent ?? '—')],
      ], q.error || '');
    }
    if (status.ble) {
      const b = status.ble;
      section('BLE 摘要', [
        ['可用', b.available ? '是' : '否'],
        ['状态', b.state || '—'],
        ['控制器', b.controller ? b.controller.hci : '—'],
        ['后端', b.backend || '—'],
      ], b.error || '');
    }

    // 服务
    if (status.services) {
      const svc = status.services;
      const rows = Object.entries(svc).map(([k, v]) => [k, v]);
      section('系统服务', rows);
    }

    renderAudit();
  }

  function section(title, rows, error) {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: title }));
    const grid = el('div', { class: 'grid-3' });
    for (const [k, v, sub] of rows) {
      const item = el('div', { class: 'stat-item' });
      item.appendChild(el('div', { class: 'si-label', text: k }));
      item.appendChild(el('div', { class: 'si-value', text: String(v) }));
      if (sub) item.appendChild(el('div', { class: 'si-sub', text: sub }));
      grid.appendChild(item);
    }
    card.appendChild(grid);
    if (error) card.appendChild(el('div', { class: 'error-box', text: error }));
    container.appendChild(card);
  }

  function renderAudit() {
    const card = el('div', { class: 'card' });
    card.appendChild(el('div', { class: 'card-title', text: '审计日志（最近 30 条）' }));
    if (!audit.length) {
      card.appendChild(emptyState('暂无审计日志'));
    } else {
      const wrap = el('div', { class: 'table-wrap' });
      const table = el('table', { class: 'table' });
      const thead = el('thead');
      const trh = el('tr');
      ['时间', '用户', '动作', '目标', '详情', 'IP'].forEach((x) => trh.appendChild(el('th', { text: x })));
      thead.appendChild(trh);
      table.appendChild(thead);
      const tb = el('tbody');
      for (const a of audit) {
        const tr = el('tr');
        tr.appendChild(el('td', { text: fmtTime(a.ts) }));
        tr.appendChild(el('td', { text: a.username || '—' }));
        tr.appendChild(el('td', { class: 'mono', text: a.action || '—' }));
        tr.appendChild(el('td', { class: 'mono', text: a.target || '—' }));
        tr.appendChild(el('td', { text: a.detail || '—' }));
        tr.appendChild(el('td', { class: 'mono', text: a.ip || '—' }));
        tb.appendChild(tr);
      }
      table.appendChild(tb);
      wrap.appendChild(table);
      card.appendChild(wrap);
    }
    container.appendChild(card);
  }

  load();
  pollTimer = setInterval(() => { if (!disposed) load(); }, 10000);

  return { destroy: () => { disposed = true; clearInterval(pollTimer); } };
}

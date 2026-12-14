/* 服务进程：全部进程 / 需要关注 / 开机自启 */
'use strict';

function svcTabFromHash() {
  const m = (location.hash || '').match(/[?&]tab=([a-z]+)/);
  const t = m ? m[1] : 'all';
  return ['all', 'attention', 'auto'].includes(t) ? t : 'all';
}

function svcState() {
  if (!S.svc) S.svc = { tab: svcTabFromHash(), q: '', sortKey: 'cpu', sortDir: -1, autoTab: 'all', detail: null };
  S.svc.tab = svcTabFromHash();
  return S.svc;
}

/* 进程头像：认识的给图标，不认识的给首字母色块（参考应用用的是应用图标，这里不依赖图标包） */
function svcAvatar(p, big) {
  const c = (p.comm || '').toLowerCase();
  let kind = 'sys', glyph = '';
  if (p.app_kind === '容器' || c.includes('docker') || c.includes('containerd')) { kind = 'docker'; glyph = ico('docker', big ? 17 : 12); }
  else if (p.app_kind === '应用') { kind = 'app'; glyph = ico('grid', big ? 16 : 12); }
  else if (c.startsWith('trim') || c.startsWith('fn')) { kind = 'fnos'; glyph = ico('server', big ? 16 : 12); }
  else if (c.startsWith('ssh')) { kind = 'ssh'; glyph = ico('terminal', big ? 16 : 12); }
  else if (c.includes('nginx') || c.includes('caddy')) { kind = 'web'; glyph = ico('globe', big ? 16 : 12); }
  else glyph = `<i>${esc((p.comm || '?')[0].toUpperCase())}</i>`;
  return `<span class="svc-av k-${kind} ${big ? 'lg' : ''}">${glyph}</span>`;
}

function svcStateDot(st) {
  const lv = st === 'R' ? 'run' : (st === 'D' || st === 'T') ? 'warn' : st === 'Z' ? 'danger' : '';
  return `<span class="pr-state ${lv ? 'is-' + lv : ''}" title="${esc(svcStateName(st))}"></span>`;
}

function svcStateName(st) {
  return { R: '运行中', S: '休眠（等待事件）', D: '不可中断（IO 等待）', T: '已暂停', Z: '僵尸进程', I: '空闲内核线程' }[st] || st || '—';
}

function svcRate(v) { return v > 0 ? fmtBytes(v) + '/s' : '—'; }

function svcSortArrow(k) {
  const s = svcState();
  if (s.sortKey !== k) return '<span class="sort-arrow"></span>';
  return `<span class="sort-arrow on">${s.sortDir > 0 ? ico('up', 10) : ico('down', 10)}</span>`;
}

PAGES.services = async (view) => {
  const st = svcState();
  view.innerHTML = `
    <div class="sf-bar svc-bar">
      <div class="sf-host">
        <span class="sf-ico">${ico('chart', 16)}</span>
        <span class="sf-name">服务进程</span>
        <span class="sf-11" id="svcMeta">正在读取进程…</span>
      </div>
      <div class="sf-acts">
        <div class="svc-q">
          <span class="svc-q-ico">${ico('search', 14, 1.9)}</span>
          <input id="svcQ" type="search" placeholder="搜进程 / PID / 端口 / 用户" value="${esc(st.q)}" spellcheck="false" autocomplete="off">
        </div>
        <span class="pr-updated" id="svcUpd"></span>
        <button class="sf-btn" data-act="svc-refresh">${ico('refresh', 13)}刷新</button>
      </div>
    </div>
    <div class="stat-grid sec" id="svcStats">
      ${[0, 1, 2, 3].map(() => '<div class="stat"><div class="stat-k">&nbsp;</div><div class="stat-v">—</div><div class="stat-f">&nbsp;</div></div>').join('')}
    </div>
    <div class="card sec svc-card">
      <div class="tabs svc-tabs" id="svcTabs"></div>
      <div id="svcBody"><div class="empty">正在读取…</div></div>
    </div>
    <div id="svcModal"></div>`;

  const load = async () => {
    try {
      const d = await api('/api/services');
      if (view.dataset.page !== 'services') return;
      S.svcData = d;
      svcDraw();
    } catch (e) {
      const b = $('#svcBody');
      if (b) b.innerHTML = `<div class="empty">读取失败：${esc(e.message)}（自动重试中）</div>`;
    }
  };
  await load();
  if (view.dataset.page !== 'services') return;
  S.timer = setInterval(() => {
    if (view.dataset.page !== 'services' || document.hidden) return;
    load();
  }, 6000);

  const q = $('#svcQ');
  if (q) q.addEventListener('input', (e) => { svcState().q = e.target.value; svcPaint(); });
};

/* 只重画数据区，输入框不重建，光标不会丢 */
function svcDraw() {
  const d = S.svcData;
  if (!d) return;
  const meta = $('#svcMeta');
  if (meta) meta.textContent = `${svcState().q ? '匹配 ' + svcMatch().length + ' / ' : ''}共 ${d.total} 个进程 · 每 6 秒刷新`;
  const upd = $('#svcUpd');
  if (upd) upd.textContent = '更新于 ' + d.updated_at;
  const stats = $('#svcStats');
  if (stats) {
    stats.innerHTML = `
      ${statCard('进程总数', String(d.total || 0), '个', 'CPU ' + (d.cpu || 0).toFixed(1) + '%', 'activity')}
      ${statCard('内存', (d.mem.percent || 0).toFixed(1), '%', fmtBytes(d.mem.used) + ' / ' + fmtBytes(d.mem.total), 'memory')}
      ${statCard(d.unit_kind && d.unit_kind !== 'systemd' ? '开机自启' : '系统服务',
        String(d.running || 0), '个运行',
        d.unit_kind === 'launchd' && !(d.running || 0)
          ? '共 ' + (d.units || 0) + ' 项 · 运行状态要 root 才看得全'
          : '共 ' + (d.units || 0) + ' 个服务单元', 'layers')}
      ${statCard('失败服务', String((d.failed || []).length), '个',
        (d.failed || [])[0] || (d.unit_kind && d.unit_kind !== 'systemd' ? '没有失败的单元' : 'systemd 状态正常'), 'alert')}`;
  }
  svcPaint();
}

function svcMatch() {
  const d = S.svcData || {};
  const q = (svcState().q || '').trim().toLowerCase();
  const list = d.procs || [];
  if (!q) return list;
  return list.filter((p) =>
    (p.comm || '').toLowerCase().includes(q) ||
    (p.args || '').toLowerCase().includes(q) ||
    String(p.pid).includes(q) ||
    (p.user || '').toLowerCase().includes(q) ||
    (p.ports || []).some((x) => String(x).includes(q)));
}

function svcAutoRows() {
  const d = S.svcData || {};
  const st = svcState();
  const q = (st.q || '').trim().toLowerCase();
  return (d.auto || []).filter((a) => {
    if (st.autoTab !== 'all' && a.kind !== st.autoTab) return false;
    if (!q) return true;
    return (a.name || '').toLowerCase().includes(q) || (a.what || '').toLowerCase().includes(q);
  });
}

function svcPaint() {
  const d = S.svcData;
  if (!d) return;
  const st = svcState();
  const meta = $('#svcMeta');
  if (meta) meta.textContent = `${st.q ? '匹配 ' + svcMatch().length + ' / ' : ''}共 ${d.total} 个进程 · 每 6 秒刷新`;
  const tabs = $('#svcTabs');
  if (tabs) {
    tabs.innerHTML = [
      ['all', '全部进程', d.total, 'list'],
      ['attention', '需要关注', d.attention, 'alert'],
      ['auto', '开机自启', (d.auto || []).length, 'refresh'],
    ].map(([k, n, cnt, ic]) => `<div class="tab ${st.tab === k ? 'active' : ''}" data-act="svc-tab" data-tab="${k}">
        ${ico(ic, 13)}<span>${n}（${cnt}）</span></div>`).join('');
  }
  const body = $('#svcBody');
  if (body) body.innerHTML = st.tab === 'attention' ? svcAttentionHtml() : st.tab === 'auto' ? svcAutoHtml() : svcTableHtml();
  svcModalPaint();
}

function svcTableHtml() {
  const list = svcMatch().slice();
  const st = svcState();
  const k = st.sortKey;
  const dir = st.sortDir;
  list.sort((a, b) => {
    let x = a[k], y = b[k];
    if (k === 'comm') return dir * String(x).localeCompare(String(y));
    x = Number(x) || 0; y = Number(y) || 0;
    if (x === y) return (b.cpu || 0) - (a.cpu || 0);
    return dir * (x - y);
  });
  if (!list.length) {
    return `<div class="state-box">
      <div class="state-ico">${ico('list', 22)}</div>
      <div class="state-title">没有匹配的进程</div>
      <div class="state-desc">换个关键词（进程名 / PID / 端口 / 用户）试试，或清空搜索框看全部 ${S.svcData.total} 个进程。</div>
    </div>`;
  }
  const th = (key, label, cls) => `<th class="${cls || ''} pr-sort" data-act="svc-sort" data-k="${key}">${label} ${svcSortArrow(key)}</th>`;
  return `<div class="table-scroll svc-tablewrap">
    <table class="pr-table">
      <thead><tr>
        ${th('comm', '进程')}
        <th style="width:82px">用户</th>
        ${th('cpu', 'CPU')}
        ${th('rss_mb', '内存')}
        ${th('disk_read', '读', 'pr-num')}
        ${th('disk_write', '写', 'pr-num')}
        ${th('net_up', '上传', 'pr-num')}
        ${th('net_down', '下载', 'pr-num')}
        ${th('uptime_sec', '已运行')}
        <th style="width:132px">端口</th>
      </tr></thead>
      <tbody>
      ${list.map((p) => `<tr class="${(p.alerts || []).length ? 'pr-row-warn' : ''}" data-act="svc-detail" data-pid="${p.pid}">
        <td>
          <div class="pr-name-cell">
            ${svcAvatar(p)}
            ${svcStateDot(p.state)}
            <span class="strong" title="${esc(p.comm)}">${esc(p.comm)}</span>
            <span class="pr-pid">PID ${p.pid}</span>
          </div>
        </td>
        <td class="pr-user" title="${esc(p.user)}">${esc(p.user || '—')}</td>
        <td>${(p.cpu || 0).toFixed(1)}%</td>
        <td>${p.rss_mb} MB</td>
        <td class="pr-num">${svcRate(p.disk_read)}</td>
        <td class="pr-num">${svcRate(p.disk_write)}</td>
        <td class="pr-num">${svcRate(p.net_up)}</td>
        <td class="pr-num">${svcRate(p.net_down)}</td>
        <td class="muted">${esc(p.uptime || '—')}</td>
        <td>${svcPortsCell(p)}</td>
      </tr>`).join('')}
      </tbody>
    </table>
  </div>`;
}

function svcPortsCell(p) {
  const ports = p.ports || [];
  if (!ports.length) return '<span class="muted">—</span>';
  const shown = ports.slice(0, 2).map((pt) => {
    const href = svcPortHref(pt);
    return href
      ? `<a class="pr-port pr-port-a" href="${href}" target="_blank" rel="noreferrer" title="打开 ${href}">${pt}</a>`
      : `<em class="pr-port" title="端口 ${pt} 不是网页服务，不能直接跳转">${pt}</em>`;
  }).join('');
  const more = ports.length > 2 ? `<button class="pr-port-more" data-act="svc-detail" data-pid="${p.pid}">+${ports.length - 2}</button>` : '';
  return shown + more;
}

function svcPortHref(pt) {
  if (![80, 443, 3000, 5000, 5666, 8080, 8081, 8090, 8443, 9000].includes(pt)) return '';
  const proto = pt === 443 || pt === 8443 ? 'https' : 'http';
  return `${proto}://${location.hostname}:${pt}/`;
}

function svcAttentionHtml() {
  const list = (S.svcData.procs || []).filter((p) => (p.alerts || []).length);
  if (!S.svcData.procs || !S.svcData.procs.length) {
    return `<div class="state-box"><div class="state-ico">${ico('list', 22)}</div>
      <div class="state-title">未读取到进程信息</div>
      <div class="state-desc">可能正在采集，或当前权限读不到 /proc 明细。稍等几秒再刷新一次。</div></div>`;
  }
  if (!list.length) {
    return `<div class="state-box"><div class="state-ico ok">${ico('check', 22)}</div>
      <div class="state-title">所有进程运行正常</div>
      <div class="state-desc">${S.svcData.total} 个进程里没有 CPU / 内存异常、僵尸进程或长时间 IO 等待，不需要处理。</div></div>`;
  }
  return list.map((p) => `<div class="pr-card" data-act="svc-detail" data-pid="${p.pid}">
    <span class="pr-av">${svcAvatar(p, true)}</span>
    <div class="pr-body">
      <div class="pr-r1">
        <span class="pr-name">${esc(p.comm)}</span>
        ${p.app ? `<span class="chip plain">${esc(p.app_kind)} · ${esc(p.app)}</span>` : ''}
        <span class="pr-up">已运行 ${esc(p.uptime)}</span>
      </div>
      <div class="pr-r2" title="${esc(p.args)}">${esc(p.args || '—')}</div>
      <div class="pr-mt">
        <span>CPU <b>${(p.cpu || 0).toFixed(1)}%</b></span>
        <span>内存 <b>${p.rss_mb} MB</b></span>
        <span>占整机 <b>${(p.mem || 0).toFixed(1)}%</b></span>
        <span>PID <b>${p.pid}</b></span>
      </div>
      <div class="pr-mt pr-mt2">
        ${p.disk_read + p.disk_write > 0 ? `<span>磁盘 <b class="pr-rd">↓ ${svcRate(p.disk_read)}</b><b class="pr-wr">↑ ${svcRate(p.disk_write)}</b></span>` : ''}
        ${(p.net_up + p.net_down) > 0 ? `<span>网络 <b class="pr-rd">↓ ${svcRate(p.net_down)}</b><b class="pr-wr">↑ ${svcRate(p.net_up)}</b></span>` : ''}
        ${(p.ports || []).length ? `<span class="pr-ports">端口 ${(p.ports || []).map((pt) => `<em class="pr-port">${pt}</em>`).join('')}</span>` : ''}
      </div>
      ${(p.alerts || []).map((a) => `<div class="pr-alert">${esc(a.text)}</div>`).join('')}
    </div>
  </div>`).join('');
}

function svcAutoHtml() {
  const d = S.svcData;
  const st = svcState();
  const list = svcAutoRows();
  const tabs = d.auto_tabs || [];
  return `
    <div class="hint" style="margin-bottom:12px">被关掉的服务会继续留在列表里（显示为关闭），随时可以重新打开；SSH、网络、共享这类关键服务不允许在此禁用，避免 NAS 失联。</div>
    <div class="auto-tabs">
      ${tabs.map((t) => `<button class="auto-tab ${st.autoTab === t.k ? 'on' : ''}" data-act="svc-autotab" data-k="${t.k}">${esc(t.t)}<b>${t.n}</b></button>`).join('')}
    </div>
    ${!list.length ? `<div class="state-box"><div class="state-ico">${ico('clock', 22)}</div>
      <div class="state-title">${st.q ? '没有匹配的自启项' : '未读取到自启项'}</div>
      <div class="state-desc">${st.q ? '换个关键词试试。' : '当前环境没有可管理的 systemd 服务或容器自启配置，也可能是权限不足。'}</div></div>`
      : list.map((a) => `<div class="auto-row">
        <span class="auto-ico k-${esc(a.kind)}">${a.kind === 'docker' ? ico('docker', 14) : ico('settings', 13)}</span>
        <div class="auto-main">
          <div class="auto-line">
            ${a.important ? `<span class="auto-imp" title="关掉会影响系统或核心功能">${ico('alert', 12)}</span>` : ''}
            <b class="auto-name">${esc(a.name)}</b>
            ${a.advice === 'disable' ? '<span class="chip warn">建议禁用</span>' : ''}
            <span class="chip plain">${a.type === 'docker' ? '容器' : '服务'}</span>
            ${a.state === 'failed' ? '<span class="chip danger">启动失败</span>'
              : a.state === 'active' || a.state === 'running' ? ''
              : a.state === 'unknown' ? '<span class="chip plain" title="当前账号看不到它的运行状态（系统级守护项要 root）">状态未知</span>'
              : a.state ? '<span class="chip plain">未运行</span>' : ''}
            <span class="auto-desc" title="${esc(a.what || '')}">${esc(a.what || '')}</span>
          </div>
        </div>
        ${a.type !== 'docker' ? `<div class="auto-acts">
          <button class="svc-ico" title="启动" data-act="svc-unit" data-op="start" data-name="${esc(a.name)}">${ico('play', 12)}</button>
          <button class="svc-ico" title="重启" data-act="svc-unit" data-op="restart" data-name="${esc(a.name)}">${ico('restart', 12)}</button>
          <button class="svc-ico stop" title="停止" data-act="svc-unit" data-op="stop" data-name="${esc(a.name)}">${ico('stop', 12)}</button>
        </div>` : ''}
        <div class="switch ${a.enabled ? 'on' : ''} ${a.important ? 'locked' : ''}" title="${a.important ? '关键服务，不允许在此关闭' : a.enabled ? '已开机自启，点击关闭' : '未设置自启，点击开启'}"
             data-act="svc-toggle" data-name="${esc(a.name)}" data-type="${a.type}" data-on="${a.enabled ? 1 : 0}"></div>
      </div>`).join('')}`;
}

/* ---------------- 详情弹层 ---------------- */
function svcModalPaint() {
  const box = $('#svcModal');
  if (!box) return;
  const st = svcState();
  const p = (S.svcData && S.svcData.procs || []).find((x) => x.pid === st.detail);
  if (!p) { box.innerHTML = ''; return; }
  box.innerHTML = `<div class="mask" data-act="svc-mask">
    <div class="modal" data-stop="1">
      <div class="modal-h">${svcAvatar(p)} <span style="margin-left:8px">${esc(p.comm)} · PID ${p.pid}</span></div>
      <div class="modal-b">
        ${kvRow('归属', esc(p.app || p.app_kind || '系统'))}
        ${kvRow('运行用户', esc(p.user || '—'))}
        ${kvRow('运行时长', esc(p.uptime))}
        ${kvRow('累计 CPU', esc(p.cpu_time || '—'))}
        ${kvRow('线程数', String(p.threads || '—'))}
        ${kvRow('父进程', String(p.ppid || '—'))}
        ${kvRow('状态', esc(p.state_text))}
        ${kvRow('CPU', (p.cpu || 0).toFixed(1) + '%（占整机）')}
        ${kvRow('内存', p.rss_mb + ' MB（占整机 ' + (p.mem || 0).toFixed(1) + '%）')}
        ${p.disk_read + p.disk_write > 0 ? kvRow('磁盘', '读 ' + svcRate(p.disk_read) + ' · 写 ' + svcRate(p.disk_write)) : ''}
        ${p.net_down + p.net_up > 0 ? kvRow('网络', '下载 ' + svcRate(p.net_down) + ' · 上传 ' + svcRate(p.net_up)) : ''}
        ${(p.ports || []).length ? kvRow('监听端口', (p.ports || []).map((pt) => `<em class="pr-port">${pt}</em>`).join(' ')) : ''}
        <div class="svc-cmd-t">完整命令</div>
        <pre class="pr-cmd-full">${esc(p.args || '—')}</pre>
      </div>
      <div class="modal-f">
        <button class="btn btn-sm btn-danger" data-act="svc-kill" data-pid="${p.pid}" data-comm="${esc(p.comm)}">结束进程</button>
        <div style="flex:1"></div>
        <button class="btn btn-sm" data-act="svc-close">关闭</button>
      </div>
    </div>
  </div>`;
}

/* ---------------- 交互 ---------------- */
document.addEventListener('click', async (e) => {
  if (S.page !== 'services') return;
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (act.indexOf('svc-') !== 0) return;
  const st = svcState();

  if (act === 'svc-tab') {
    e.preventDefault();
    st.tab = el.dataset.tab;
    const h = '#/services?tab=' + st.tab;
    if (location.hash !== h) history.replaceState(null, '', h);
    svcPaint();
    return;
  }
  if (act === 'svc-autotab') {
    st.autoTab = el.dataset.k;
    svcPaint();
    return;
  }
  if (act === 'svc-sort') {
    const k = el.dataset.k;
    if (st.sortKey === k) st.sortDir = -st.sortDir;
    else { st.sortKey = k; st.sortDir = k === 'comm' ? 1 : -1; }
    svcPaint();
    return;
  }
  if (act === 'svc-detail') {
    e.preventDefault();
    st.detail = +el.dataset.pid;
    svcModalPaint();
    return;
  }
  if (act === 'svc-mask' || act === 'svc-close') {
    // 点遮罩或「关闭」按钮才关；点弹层内部不关
    if (act === 'svc-mask' && e.target.closest('.modal')) return;
    st.detail = null;
    svcModalPaint();
    return;
  }
  if (act === 'svc-refresh') {
    el.disabled = true;
    try { S.svcData = await api('/api/services'); svcDraw(); toast('已刷新'); } catch (err) { toast('刷新失败：' + err.message); }
    el.disabled = false;
    return;
  }
  if (act === 'svc-kill') {
    const pid = +el.dataset.pid;
    if (!confirm(`确定结束「${el.dataset.comm}」（PID ${pid}）？\n\n会先发 SIGTERM，进程可能由 systemd/docker 自动拉起。`)) return;
    try {
      await api('/api/services/act', { method: 'POST', body: JSON.stringify({ action: 'kill', pid }) });
      toast('已发送结束信号');
      st.detail = null;
      setTimeout(async () => { try { S.svcData = await api('/api/services'); svcDraw(); } catch (err) {} }, 800);
    } catch (err) { toast('操作失败：' + err.message); }
    return;
  }
  if (act === 'svc-unit') {
    const op = el.dataset.op, name = el.dataset.name;
    const word = { start: '启动', stop: '停止', restart: '重启' }[op];
    if (op === 'stop' && !confirm(`确定停止「${name}」？\n\n停止后依赖它的功能会不可用。`)) return;
    try {
      await api('/api/services/act', { method: 'POST', body: JSON.stringify({ action: op, name, type: 'systemd' }) });
      toast(`已${word} ${name}`);
      S.svcData = await api('/api/services');
      svcDraw();
    } catch (err) { toast('操作失败：' + err.message); }
    return;
  }
  if (act === 'svc-toggle') {
    if (el.classList.contains('locked')) { toast('关键服务不允许在此关闭'); return; }
    const on = el.dataset.on === '1';
    const name = el.dataset.name, type = el.dataset.type;
    try {
      await api('/api/services/act', { method: 'POST', body: JSON.stringify({ action: 'toggle', name, type, enabled: !on }) });
      toast((!on ? '已设为开机自启：' : '已取消开机自启：') + name);
      S.svcData = await api('/api/services');
      svcDraw();
    } catch (err) { toast('操作失败：' + err.message); }
  }
});

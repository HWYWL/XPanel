/* 通知中心：五格概况 / 通知记录 / 发什么发给谁（对齐牛管家结构） */
'use strict';

function nfcState() {
  if (!S.nfc) S.nfc = { filter: 'all', limit: 40, modal: false, sel: { all: false, danger: false, warn: false, ok: false, unread: false } };
  return S.nfc;
}

/* 后端 level 是 danger / warn / ok，前端统一成三档筛选键 */
function nfcLevelKey(lv) {
  return lv === 'danger' ? 'danger' : lv === 'warn' ? 'warn' : 'ok';
}
function nfcLevelName(lv) {
  return lv === 'danger' ? '严重' : lv === 'warn' ? '警告' : '提示';
}
function nfcFilterName(f) {
  return { all: '全部', unread: '未读', danger: '严重', warning: '警告', info: '提示', todo: '要你做' }[f] || f;
}

function nfcFiltered() {
  const d = S.nfcData;
  if (!d) return [];
  const st = nfcState();
  const list = d.events || [];
  if (st.filter === 'unread') return list.filter((e) => !e.read);
  if (st.filter === 'danger') return list.filter((e) => e.level === 'danger');
  if (st.filter === 'warning') return list.filter((e) => e.level === 'warn');
  if (st.filter === 'info') return list.filter((e) => e.level !== 'danger' && e.level !== 'warn');
  if (st.filter === 'todo') return list.filter((e) => !e.processed && (e.level === 'danger' || e.level === 'warn'));
  return list;
}

/* 清理预览：勾了什么就数什么，多条件是并集 */
function nfcClearCount() {
  const d = S.nfcData, st = nfcState();
  if (!d) return 0;
  const sel = st.sel;
  if (sel.all) return (d.events || []).length;
  let n = 0;
  for (const e of d.events || []) {
    if (sel[nfcLevelKey(e.level)] || (sel.unread && !e.read)) n++;
  }
  return n;
}

/* ---------------- 渲染 ---------------- */
function nfcPaint() {
  const d = S.nfcData;
  const host = $('#nfcBody');
  if (!d || !host) return;
  const st = nfcState();
  const c = d.counts || {};
  const evs = d.events || [];
  const filtered = nfcFiltered();
  const shown = filtered.slice(0, st.limit);
  const p = d.policy || {};
  const chs = d.channels || [];

  const meta = `共 ${c.all || 0} 条 · 未读 ${c.unread || 0}${c.danger ? ' · ' + c.danger + ' 条严重' : ''}`;
  const m = $('#nfcMeta');
  if (m) m.textContent = meta;

  /* 顶部按钮跟着数据变：没未读就不能点「全部已读」，没有待处理就不能点「全部标记已处理」 */
  const bRead = document.querySelector('[data-act="nfc-read-all"]');
  if (bRead) bRead.disabled = !(c.unread);
  const bProc = document.querySelector('[data-act="nfc-process-all"]');
  if (bProc) {
    bProc.disabled = !(c.todo);
    bProc.textContent = `全部标记已处理${c.todo ? '（' + c.todo + '）' : ''}`;
  }
  const bClear = document.querySelector('[data-act="nfc-clear"]');
  if (bClear) bClear.disabled = !(c.all);

  const tiles = [
    { k: 'danger', label: '严重', cls: 'bad', v: c.danger || 0, unit: '', foot: '点一下只看这一类', mark: (c.danger ? '需处理' : '') },
    { k: 'warning', label: '警告', cls: 'warn', v: c.warning || 0, unit: '', foot: '值得看一眼', mark: '' },
    { k: 'info', label: '提示', cls: 'info', v: c.info || 0, unit: '', foot: '知道就好', mark: '' },
    { k: 'unread', label: '未读', cls: '', v: c.unread || 0, unit: '条', foot: `共 ${c.all || 0} 条`, mark: '' },
    { k: 'all', label: '全部', cls: '', v: c.all || 0, unit: '条', foot: `已处理 ${c.processed || 0} 条`, mark: '' },
  ];

  const rowHTML = (e) => {
    const lk = nfcLevelKey(e.level);
    const lvCls = lk === 'ok' ? 'info' : lk;
    const ic = e.level === 'danger' ? 'alert' : e.level === 'warn' ? 'alert' : 'check';
    const cnt = Number(e.count) > 1 ? `<em class="nfc-cnt" title="同类合并：一共发生 ${e.count} 次，这里显示最近一次">×${e.count}</em>` : '';
    const done = e.processed ? '<em class="nfc-badge">已处理</em>' : '';
    const canGo = !!e.page;
    return `<div class="nfc-row ${e.read ? '' : 'unread'}">
      <span class="nfc-ico ${lvCls}">${ico(ic, 14, 2)}</span>
      <div class="nfc-main">
        <div class="nfc-t ${canGo ? 'link' : ''}" ${canGo ? `data-act="nav" data-page="${esc(e.page)}" title="点一下去这条通知对应的页面"` : ''}>
          ${e.read ? '' : '<span class="nfc-dot"></span>'}${esc(e.title)}${cnt}${done}
        </div>
        <div class="nfc-d">${esc(e.body || '')}</div>
      </div>
      <div class="nfc-acts">
        ${canGo ? `<a class="nfc-go" data-act="nav" data-page="${esc(e.page)}">去看明细 ›</a>` : ''}
        ${e.processed ? '' : `<button class="sf-act" data-act="nfc-process" data-id="${esc(e.id)}">已处理</button>`}
      </div>
      <div class="nfc-time">${timeAgo(e.time)}</div>
    </div>`;
  };

  host.innerHTML = `
    <div class="card sec nfc-card">
      <div class="nfc-tiles">
        ${tiles.map((t) => `
          <div class="nfc-tile ${st.filter === t.k ? 'on' : ''}" data-act="nfc-filter" data-f="${t.k}">
            <div class="nfc-th"><span class="nfc-ti">${ico(t.k === 'unread' ? 'bell' : t.k === 'all' ? 'list' : t.k === 'danger' ? 'alert' : 'info', 13, 1.8)}</span>${t.label}${t.mark ? `<em class="bad">${t.mark}</em>` : ''}</div>
            <div class="nfc-tv">${t.v}<small>${t.unit}</small></div>
            <div class="nfc-tb"><i class="${t.cls}" style="width:${t.k === 'unread' ? (c.all ? Math.round((c.unread || 0) / c.all * 100) : 0) : (t.v > 0 ? 100 : 0)}%"></i></div>
            <div class="nfc-tf">${t.foot}</div>
          </div>`).join('')}
      </div>
    </div>

    <div class="card sec nfc-card">
      <div class="nfc-sech">
        <span class="nfc-sect">${ico('bell', 14)}通知记录</span>
        ${st.filter !== 'all' ? `<span class="nfc-secs">当前筛选：${nfcFilterName(st.filter)} · ${filtered.length} 条</span>` : `<span class="nfc-secs">按时间倒序，同类事件自动合并</span>`}
        <span class="sp"></span>
        <button class="sf-act ${st.filter === 'todo' ? 'is-on' : ''}" data-act="nfc-todo" title="只看还没处理的严重和警告项">要你做 ${c.todo || 0}</button>
        ${st.filter !== 'all' ? '<button class="sf-act" data-act="nfc-clear-filter">清除筛选</button>' : ''}
        <button class="sf-act" data-act="nfc-refresh">刷新</button>
      </div>
      ${evs.length ? (filtered.length ? `
        <div class="nfc-list">${shown.map(rowHTML).join('')}</div>
        ${filtered.length > st.limit ? `<div class="nfc-pager">
          <span class="nfc-pgnote">已显示 ${shown.length} / ${filtered.length} 条</span>
          <button class="sf-act" data-act="nfc-more">加载更多</button>
        </div>` : ''}
      ` : '<div class="empty">这个筛选下没有通知</div>')
      : `<div class="state-box">
          <div class="state-ico">${ico('bell', 22, 1.7)}</div>
          <div class="state-title">暂无通知</div>
          <div class="state-desc">体检、清理与告警事件会记录在这里。跑一次「一键体检」就会产生第一条记录。</div>
          <div style="margin-top:14px"><button class="btn btn-primary btn-sm" data-act="nav" data-page="checkup">去做一次体检</button></div>
        </div>`}
    </div>

    <div class="card sec nfc-card">
      <div class="nfc-sech">
        <span class="nfc-sect">${ico('upload', 14)}发什么、发给谁</span>
        <span class="nfc-secs">这些规则在「软件设置」里改</span>
        <span class="sp"></span>
        <button class="sf-act" data-act="nav" data-page="settings">去设置 ›</button>
      </div>
      <div class="nfc-kv">
        <div class="nfc-kvr"><span>推送渠道</span><b>${chs.filter((x) => x.on).length} 个已启用 · 共 ${chs.length} 个</b></div>
        <div class="nfc-kvr"><span>免打扰</span><b>${p.quiet_on ? `${esc(p.quiet_start)} 至 ${esc(p.quiet_end)}${p.quiet_break ? '（严重级别照常推送）' : ''}` : '未开启'}</b></div>
        <div class="nfc-kvr"><span>可通知分类</span><b>${(d.categories || []).length} 类 · 已产生 ${d.seen_categories || 0} 类</b></div>
        <div class="nfc-kvr"><span>实时推送</span><b>${p.realtime_on ? `开 · 温度 ≥${p.temp_warn}℃ / 磁盘 ≥${p.disk_warn}% / 内存 ≥${p.mem_warn}%` : '关（只记录，不推送）'}</b></div>
      </div>
    </div>`;

  nfcModalPaint();
}

/* ---------------- 清理弹窗 ---------------- */
function nfcModalPaint() {
  const box = $('#nfcModal');
  if (!box) return;
  const d = S.nfcData, st = nfcState();
  if (!st.modal || !d) { box.innerHTML = ''; return; }
  const c = d.counts || {};
  const sel = st.sel;
  const n = nfcClearCount();
  const item = (k, name, desc, on, dis) => `<label class="nfc-clr-item ${on && !dis ? 'on' : ''} ${dis ? 'dis' : ''}">
    <input type="checkbox" data-k="${k}" ${on || dis ? 'checked' : ''} ${dis ? 'disabled' : ''}>
    <span class="nfc-clr-main"><span class="nfc-clr-name">${name}</span><span class="nfc-clr-desc">${desc}</span></span>
  </label>`;
  box.innerHTML = `<div class="mask" data-act="nfc-mask">
    <div class="modal" data-stop="1">
      <div class="modal-h">通知清理</div>
      <div class="modal-b">
        <div class="nfc-clr-tip">选择要清理的记录，清理后不可恢复。</div>
        <div class="nfc-clr-list" id="nfcClrList">
          ${item('all', '全部', `清空所有 ${c.all || 0} 条记录`, sel.all, false)}
          ${item('danger', '严重', `${c.danger || 0} 条 · 需要处理的告警`, sel.danger, sel.all)}
          ${item('warn', '警告', `${c.warning || 0} 条 · 值得看一眼`, sel.warn, sel.all)}
          ${item('ok', '提示', `${c.info || 0} 条 · 知道就好`, sel.ok, sel.all)}
          ${item('unread', '未读', `${c.unread || 0} 条 · 只清还没看过的`, sel.unread, sel.all)}
        </div>
        <div class="nfc-clr-pre ${n ? '' : 'zero'}">${n ? `将清理 <b>${n}</b> 条通知记录 · 此操作不可撤销` : '当前条件下没有可清理的记录'}</div>
      </div>
      <div class="modal-f">
        <button class="btn btn-sm" data-act="nfc-close">取消</button>
        <button class="btn btn-sm btn-danger" data-act="nfc-clear-do" ${n ? '' : 'disabled'}>清理</button>
      </div>
    </div>
  </div>`;
}

/* ---------------- 数据 ---------------- */
async function nfcLoad(silent) {
  try {
    const d = await api('/api/notify');
    S.nfcData = d;
    S.unread = d.unread || 0;
    renderNav();
    nfcPaint();
  } catch (err) {
    if (!silent) toast('读取失败：' + err.message);
  }
}

PAGES.notify = async (view) => {
  nfcState().filter = 'all';
  nfcState().modal = false;
  view.innerHTML = `
    <div class="sf-bar nfc-bar">
      <div class="sf-host">
        <span class="sf-ico">${ico('bell', 16)}</span>
        <span class="sf-name">通知中心</span>
        <span class="sf-11" id="nfcMeta">正在读取…</span>
      </div>
      <div class="sf-acts" id="nfcActs">
        <button class="sf-btn icon" title="通知设置" data-act="nav" data-page="settings">${ico('settings', 14)}</button>
        <button class="sf-btn icon" title="通知清理" data-act="nfc-clear">${ico('trash', 14)}</button>
        <button class="sf-btn" data-act="nfc-read-all">全部已读</button>
        <button class="sf-btn primary" data-act="nfc-process-all">全部标记已处理</button>
      </div>
    </div>
    <div id="nfcBody"><div class="card"><div class="empty">正在读取通知…</div></div></div>
    <div id="nfcModal"></div>`;
  await nfcLoad();
};

/* ---------------- 交互 ---------------- */
document.addEventListener('click', async (e) => {
  if (S.page !== 'notify') return;
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (act.indexOf('nfc-') !== 0) return;
  const st = nfcState();
  const d = S.nfcData || { counts: {} };

  if (act === 'nfc-filter') {
    const f = el.dataset.f || 'all';
    st.filter = st.filter === f ? 'all' : f;
    st.limit = 40;
    nfcPaint();
    return;
  }
  if (act === 'nfc-todo') {
    st.filter = st.filter === 'todo' ? 'all' : 'todo';
    st.limit = 40;
    nfcPaint();
    return;
  }
  if (act === 'nfc-clear-filter') { st.filter = 'all'; st.limit = 40; nfcPaint(); return; }
  if (act === 'nfc-more') { st.limit += 40; nfcPaint(); return; }
  if (act === 'nfc-refresh') { await nfcLoad(); return; }

  if (act === 'nfc-read-all') {
    if (!(d.counts || {}).unread) return;
    try { await api('/api/notify/read?all=1', { method: 'POST' }); toast('已全部标为已读'); await nfcLoad(true); } catch (err) { toast('操作失败：' + err.message); }
    return;
  }
  if (act === 'nfc-process') {
    const id = el.dataset.id;
    try { await api('/api/notify/process?id=' + encodeURIComponent(id), { method: 'POST' }); await nfcLoad(true); } catch (err) { toast('操作失败：' + err.message); }
    return;
  }
  if (act === 'nfc-process-all') {
    if (!(d.counts || {}).todo) return;
    try {
      await api('/api/notify/process?all=1', { method: 'POST' });
      toast('已标记 ' + d.counts.todo + ' 条为已处理');
      await nfcLoad(true);
    } catch (err) { toast('操作失败：' + err.message); }
    return;
  }

  if (act === 'nfc-clear') {
    if (!(d.counts || {}).all) return;
    st.modal = true;
    st.sel = { all: false, danger: false, warn: false, ok: false, unread: false };
    nfcModalPaint();
    return;
  }
  if (act === 'nfc-close') { st.modal = false; nfcModalPaint(); return; }
  if (act === 'nfc-mask') {
    /* 点遮罩才关；点弹层内部（复选框、文字）不关——要用 e.target 判断，el 此时是遮罩本身 */
    if (e.target.closest('.modal')) return;
    st.modal = false;
    nfcModalPaint();
    return;
  }
  if (act === 'nfc-clear-do') {
    const n = nfcClearCount();
    if (!n) return;
    const q = [];
    if (st.sel.all) q.push('all=1');
    const lv = ['danger', 'warn', 'ok'].filter((k) => st.sel[k]);
    if (lv.length) q.push('lv=' + lv.join(','));
    if (st.sel.unread) q.push('unread=1');
    try {
      const res = await api('/api/notify/clear?' + q.join('&'), { method: 'POST' });
      st.modal = false;
      toast('已清理 ' + ((res && res.removed) || n) + ' 条通知');
      await nfcLoad(true);
    } catch (err) { toast('清理失败：' + err.message); }
    return;
  }
});

document.addEventListener('change', (e) => {
  if (S.page !== 'notify') return;
  const cb = e.target.closest('#nfcClrList input[data-k]');
  if (!cb) return;
  const st = nfcState();
  const k = cb.dataset.k;
  if (k === 'all') {
    const on = cb.checked;
    st.sel = { all: on, danger: false, warn: false, ok: false, unread: false };
  } else {
    st.sel[k] = cb.checked;
    st.sel.all = false;
  }
  nfcModalPaint();
});

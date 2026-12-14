/* XPanel · 我的主机（客户端的第一屏）
   一台机器一行：名字、地址、CPU / 内存 / 磁盘 / 网络速率，5 秒刷新一次。
   点某一行就把数据源切到那台机器、进它的面板；面板顶栏有「我的主机」可以退回来。

   刷新只重画 #hcList 里的卡片，绝不整页重画 —— 添加主机的表单在列表外面，
   一旦跟着一起重画，正在输入的地址/密码每 5 秒被清空一次，这就是之前
   「首页一直在刷新、填不进 SSH 信息」的根因。 */
'use strict';

const HC = { list: [], at: 0, busy: false };

function hcClientMode() { return SRC.local_ok === false; }

function hcBar(p, warn, danger) {
  const lv = levelOf(p, warn || 70, danger || 88);
  return `<span class="hc-bar lv-${lv}"><i style="width:${Math.max(0, Math.min(100, p || 0)).toFixed(1)}%"></i></span>`;
}

function hcColor(lv) {
  return lv === 'danger' ? 'var(--danger)' : lv === 'warn' ? 'var(--warn)' : 'var(--brand)';
}

// 行尾的编辑 / 删除：内置「本机」改不了也删不掉，那两格就不出现
function hcActs(h) {
  if (h.kind === 'local') return '';
  return `<div class="hc-acts">
    <button class="hc-ib" data-act="hc-edit" data-id="${esc(h.id)}" title="编辑这台主机">${ico('pencil', 13)}</button>
    <button class="hc-ib del" data-act="hc-del" data-id="${esc(h.id)}" title="删除这台主机">${ico('trash', 13)}</button>
  </div>`;
}

// 一行的内容部分（名字那栏单独画，免得刷新时头像和当前标记跟着闪）
function hcBody(h) {
  if (!h.online) {
    const err = (h.err || '连接失败').replace(/\s+/g, ' ').trim();
    return `<div class="hc-off" title="${esc(err)}">
      ${ico('alert', 14)}<span>连不上：${esc(err.length > 96 ? err.slice(0, 96) + '…' : err)}</span>
      <button class="btn btn-sm" data-act="hc-retry" data-id="${esc(h.id)}">重试</button>
    </div>${hcActs(h)}`;
  }
  const cpu = Number(h.cpu || 0);
  const mem = Number(h.mem_pct || 0);
  const disks = (h.disks || []).slice(0, 2);
  const worst = disks.reduce((a, b) => (b.percent > a.percent ? b : a), { percent: 0 });

  const diskBlock = disks.length
    ? disks.map((d) => `<div class="hc-disk">
        <span class="hc-dm mono">${esc(d.mount)}${d.parts > 1 ? ` <em class="hc-dp">${d.parts} 分区</em>` : ''}</span>
        ${hcBar(d.percent)}
        <span class="hc-dv">${fmtBytes(d.used)} / ${fmtBytes(d.total)}</span>
      </div>`).join('')
    : '<div class="hc-cf">没有可读的挂载点</div>';

  return `<div class="hc-cols">
    <div class="hc-col">
      <div class="hc-ch"><span>CPU</span><b style="color:${hcColor(levelOf(cpu))}">${cpu.toFixed(0)}%</b></div>
      ${hcBar(cpu)}
      <div class="hc-cf">${h.load ? '负载 ' + esc(h.load) : ''}</div>
    </div>
    <div class="hc-col">
      <div class="hc-ch"><span>内存</span><b style="color:${hcColor(levelOf(mem))}">${mem.toFixed(0)}%</b></div>
      ${hcBar(mem)}
      <div class="hc-cf">${fmtBytes(h.mem_used)} / ${fmtBytes(h.mem_total)}</div>
    </div>
    <div class="hc-col hc-col-disk">
      <div class="hc-ch"><span>磁盘</span><b style="color:${hcColor(levelOf(worst.percent))}">${worst.percent.toFixed(0)}%</b>
        ${h.disks_n > 1 ? `<em class="hc-mounts">${h.disks_n} 块盘</em>` : ''}</div>
      ${diskBlock}
    </div>
    <div class="hc-col">
      <div class="hc-ch"><span>网络</span></div>
      <div class="hc-nr"><em class="down">↓</em>${fmtRate(h.rx)}</div>
      <div class="hc-nr"><em class="up">↑</em>${fmtRate(h.tx)}</div>
    </div>
  </div>
  ${hcActs(h)}`;
}

function hcRowClass(h) {
  return 'hc' + (h.online ? '' : ' off') + (h.current ? ' cur' : '');
}

// 头像：发行版官方图标 + 底下那行短版本（后端认不出来时一律按 Linux 处理）
function hcOSBlock(h) {
  const os = h.os || 'linux';
  const tip = h.os_name || os;
  return `<span class="hc-osb" title="${esc(tip)}">
      <span class="hc-av"><img src="assets/os/${esc(os)}.svg" alt="" width="22" height="22"></span>
      ${h.os_ver ? `<span class="hc-ver">${esc(h.os_ver)}</span>` : ''}
    </span>`;
}

function hcRowInner(h) {
  return `<div class="hc-lead">
      ${hcOSBlock(h)}
      <span class="hc-id">
        <b class="hc-name">${esc(h.name)}</b>
        <em class="hc-addr mono">${esc(h.addr)}${h.current ? '<span class="chip ok hc-cur">当前</span>' : ''}</em>
      </span>
    </div>
    ${hcBody(h)}`;
}

function hcEmpty() {
  return `<div class="card hc-empty">
    <div class="row">${ico('terminal', 16)}<b>还没有主机</b></div>
    <div class="tiny muted" style="margin:10px 0 16px;line-height:1.95">
      填一台 Linux 服务器的 SSH 账号就能开始 —— 那台机器上不用装任何东西，开着
      <span class="mono">sshd</span> 就行。凭据只存在这台电脑上。
    </div>
    <button class="btn btn-primary" data-act="hc-add">添加第一台主机</button>
  </div>`;
}

function hcFormHTML() {
  return `<form class="card hc-form" id="hcForm" hidden>
    <div class="row" style="justify-content:space-between">
      <b>添加主机</b>
      <button type="button" class="btn btn-sm" data-act="hc-cancel">收起</button>
    </div>
    <div class="hc-fgrid">
      <label class="hc-f"><span>名称（可留空）</span>
        <input class="inp" id="hcName" placeholder="如 家里的 NAS" autocomplete="off"></label>
      <label class="hc-f"><span>地址</span>
        <input class="inp" id="hcAddr" placeholder="192.168.1.10 或 10.0.0.5:2222" autocomplete="off" required></label>
      <label class="hc-f hc-f-narrow"><span>端口</span>
        <input class="inp" id="hcPort" value="22" placeholder="22" inputmode="numeric" autocomplete="off"></label>
      <label class="hc-f"><span>用户名</span>
        <input class="inp" id="hcUser" value="root" placeholder="root" autocomplete="off" required></label>
      <label class="hc-f"><span>密码</span>
        <input class="inp" id="hcPass" type="password" placeholder="登录密码" autocomplete="new-password"></label>
    </div>
    <label class="hc-key"><input type="checkbox" id="hcUseKey"> 用私钥登录（不填密码）</label>
    <div class="hc-fgrid" id="hcKeyBox" hidden>
      <label class="hc-f"><span>私钥路径</span>
        <input class="inp" id="hcKeyPath" placeholder="C:\\Users\\me\\.ssh\\id_rsa" autocomplete="off"></label>
      <label class="hc-f"><span>私钥口令（没有可留空）</span>
        <input class="inp" id="hcPhrase" type="password" autocomplete="new-password"></label>
    </div>
    <div class="row" style="gap:10px;margin-top:14px">
      <button class="btn btn-primary" type="submit" id="hcGo">连接</button>
      <span class="tiny muted" id="hcTip"></span>
    </div>
  </form>`;
}

function hcPaint(view) {
  const list = view.querySelector('#hcList');
  const sub = view.querySelector('#hcSub');
  if (!list) return;
  const hosts = HC.list || [];
  const online = hosts.filter((h) => h.online).length;

  if (sub) {
    sub.textContent = hosts.length
      ? `${online} / ${hosts.length} 台在线 · ${new Date(HC.at * 1000).toLocaleTimeString('zh-CN', { hour12: false })} 更新`
      : '还没有添加主机';
  }
  if (!hosts.length) {
    // 表单已经展开时不再重复给「添加第一台主机」的卡片
    const form = view.querySelector('#hcForm');
    list.innerHTML = (form && !form.hidden) ? '' : hcEmpty();
    return;
  }
  // 首屏垫的骨架条要在这里清掉，否则它们会一直挂在列表下面当两块空白
  Array.prototype.forEach.call(list.querySelectorAll('.hc-skel'), (el) => el.remove());

  // 以 id 为键就地更新：整块重画会让这一行每 5 秒闪一下，滚动位置也会跳
  const seen = new Set();
  hosts.forEach((h, i) => {
    let el = list.querySelector(`.hc[data-id="${h.id}"]`);
    if (!el) {
      el = document.createElement('div');
      el.dataset.id = h.id;
      el.dataset.act = 'hc-open';
      el.setAttribute('role', 'button');
      el.setAttribute('tabindex', '0');
    }
    el.className = hcRowClass(h);
    el.innerHTML = hcRowInner(h);
    if (list.children[i] !== el) list.insertBefore(el, list.children[i] || null);
    seen.add(h.id);
  });
  Array.prototype.forEach.call(list.querySelectorAll('.hc'), (el) => {
    if (!seen.has(el.dataset.id)) el.remove();
  });
}

async function hcRefresh(view, first) {
  if (HC.busy) return;
  HC.busy = true;
  try {
    const d = await api('/api/hosts/overview');
    if (view.dataset.page !== 'hosts') return;
    HC.list = d.hosts || [];
    HC.at = d.at || Math.floor(Date.now() / 1000);
    hcPaint(view);
  } catch (e) {
    if (first) {
      const list = view.querySelector('#hcList');
      if (list) list.innerHTML = `<div class="card"><div class="row">${ico('alert', 16)}<b>读取主机列表失败</b></div>
        <div class="tiny muted" style="margin-top:8px">${esc(e.message)}</div></div>`;
    }
  } finally {
    HC.busy = false;
  }
}

/* 保存并进入：先存主机，再切数据源，最后整页重载（各页缓存与采样基线都是上一台的，重载最干净） */
async function hcConnect(view) {
  const el = (s) => view.querySelector(s);
  const tip = (m) => { const t = el('#hcTip'); if (t) t.textContent = m; };
  const btn = el('#hcGo');
  if (!btn || btn.disabled) return;

  const raw = (el('#hcAddr').value || '').trim();
  const user = (el('#hcUser').value || '').trim();
  if (!raw) { tip('先填服务器地址'); el('#hcAddr').focus(); return; }
  if (!user) { tip('还要填用户名'); el('#hcUser').focus(); return; }

  let host = raw;
  let port = parseInt((el('#hcPort').value || '').trim(), 10) || 22;
  const m = raw.match(/^\[(.+)\]:(\d+)$/) || raw.match(/^([^:]+):(\d+)$/);
  if (m) { host = m[1]; port = parseInt(m[2], 10); }

  const useKey = el('#hcUseKey').checked;
  const keyPath = (el('#hcKeyPath').value || '').trim();
  if (useKey && !keyPath) { tip('填一下私钥路径'); el('#hcKeyPath').focus(); return; }
  const pass = el('#hcPass').value;

  const name = (el('#hcName').value || '').trim() || user + '@' + host;
  const body = { name, host, port, user, auth: useKey ? 'key' : 'password' };
  if (useKey) { body.key_path = keyPath; body.passphrase = el('#hcPhrase').value; } else { body.password = pass; }

  btn.disabled = true;
  tip('正在连接 ' + host + '…');
  loadShow('正在连接 ' + host + '…');
  let saved;
  try {
    saved = await api('/api/ssh/host/save', { method: 'POST', body: JSON.stringify(body) });
  } catch (err) {
    loadHide();
    btn.disabled = false;
    tip('保存失败：' + err.message);
    return;
  }
  try {
    await api('/api/host/select', { method: 'POST', body: JSON.stringify({ id: saved.id }) });
  } catch (err) {
    loadHide();
    btn.disabled = false;
    // 主机已经存下了，只是这次没连上：卡片会以「连不上」出现，可以点重试
    tip('保存了，但连不上：' + err.message);
    await hcRefresh(view, false);
    return;
  }
  location.hash = '#/home';
  location.reload();
}

/* ---------------- 页面 ---------------- */
PAGES.hosts = async (view) => {
  view.innerHTML = `<div class="sf-bar">
    <div class="sf-host"><span class="sf-name" style="font-size:15px">我的主机</span>
      <span class="sf-11" id="hcSub">正在读取…</span></div>
    <div class="sf-acts">
      <button class="btn btn-sm" data-act="hc-refresh">${ico('refresh', 13)}刷新</button>
      <button class="btn btn-primary btn-sm" data-act="hc-add">${ico('terminal', 13)}添加主机</button>
    </div>
  </div>
  ${hcFormHTML()}
  <div class="hc-list" id="hcList"><div class="hc-skel"></div><div class="hc-skel"></div></div>`;

  const form = view.querySelector('#hcForm');
  form.addEventListener('submit', (ev) => { ev.preventDefault(); hcConnect(view); });
  view.querySelector('#hcUseKey').addEventListener('change', (ev) => {
    view.querySelector('#hcKeyBox').hidden = !ev.target.checked;
    view.querySelector('#hcPass').disabled = ev.target.checked;
    if (ev.target.checked) view.querySelector('#hcKeyPath').focus();
  });

  await hcRefresh(view, true);
  // 首次进来且一台主机都没有：直接把表单打开，省得再点一次
  if (!HC.list.length) hcShowForm(view, true);

  pollStart('hosts', 5000, () => {
    if (view.dataset.page === 'hosts') hcRefresh(view, false);
  });
};

function hcShowForm(view, show) {
  const f = view.querySelector('#hcForm');
  if (!f) return;
  f.hidden = !show;
  if (show) {
    const empty = view.querySelector('#hcList .hc-empty');
    if (empty) empty.remove(); // 表单就在下面，空态卡片只会让人多点一次
    const a = view.querySelector('#hcAddr');
    if (a) a.focus();
  }
}

/* 编辑：卡片上只有地址和用户名，表单要的是 host/port/auth 这些原始字段，
   所以按 id 去主机簿里取一条完整的再交给终端页那套表单（tmOpenForm），省得两份表单各写一遍。 */
async function hcEdit(id) {
  let h = null;
  try {
    const d = await api('/api/ssh/hosts');
    h = (d.hosts || []).find((x) => x.id === id) || null;
  } catch (err) {
    toast('读主机配置失败：' + err.message, 3600);
    return;
  }
  if (!h) { toast('这台主机已经不在列表里了', 3000); await hcRefresh($('#view'), false); return; }
  if (h.kind === 'local') return;
  if (typeof tmOpenForm !== 'function') { toast('编辑表单没加载出来，刷新一下页面', 3200); return; }
  tmOpenForm(h);
}

/* 编辑保存后的回调（term.js 的 tmSave 会调）：列表里那台要重画；
   改的是当前数据源那台，还要按新地址/新密码重新连一次，否则面板还在用旧连接。 */
async function hcHostSaved(id) {
  const view = $('#view');
  if (!view || view.dataset.page !== 'hosts') return;
  const cur = (HC.list || []).find((h) => h.id === id && h.current);
  if (cur) {
    try {
      await api('/api/host/select', { method: 'POST', body: JSON.stringify({ id }) });
      location.reload();
      return;
    } catch (err) {
      toast('存下了，但按新配置连不上：' + err.message, 5200);
    }
  }
  await hcRefreshWait(view);
}

// 5 秒轮询正好在跑的时候 hcRefresh 会直接放弃（防并发），等这一轮结束再补一次
async function hcRefreshWait(view) {
  for (let i = 0; i < 8 && HC.busy; i++) await new Promise((r) => setTimeout(r, 150));
  await hcRefresh(view, false);
}

// 删除确认：卡片上的数据是缓存来的，名字用缓存里的就够，点下去再让后端判存在与否
function hcAskDelete(id) {
  const h = (HC.list || []).find((x) => x.id === id);
  if (!h) return;
  if (h.kind === 'local') { toast('内置的「本机」不能删除', 3000); return; }
  const root = document.querySelector('#modalRoot');
  const warn = h.current
    ? '<div class="tiny" style="margin-top:8px;color:var(--danger-ink)">这台是当前数据源，删掉后面板会切回本机。</div>'
    : '';
  root.innerHTML = `<div class="mask"><div class="modal">
    <div class="modal-h">删除主机</div>
    <div class="modal-b">确定删除「${esc(h.name)}」（${esc(h.addr)}${h.user ? ' · ' + esc(h.user) : ''}）？
      只删这条配置和本机保存的凭据，不影响远端机器。${warn}</div>
    <div class="modal-f">
      <button class="btn" data-act="hc-del-cancel">取消</button>
      <button class="btn btn-danger" data-act="hc-del-ok" data-id="${esc(h.id)}">删除</button>
    </div></div></div>`;
  root.querySelector('.mask').addEventListener('click', (ev) => {
    if (ev.target.classList.contains('mask')) root.innerHTML = '';
  });
  const ok = root.querySelector('[data-act="hc-del-ok"]');
  if (ok) ok.focus();
}

async function hcDoDelete(id, btn) {
  const view = $('#view');
  const cur = (HC.list || []).find((h) => h.id === id && h.current);
  if (btn) btn.disabled = true;
  try {
    await api('/api/ssh/host/delete', { method: 'POST', body: JSON.stringify({ id }) });
  } catch (err) {
    if (btn) btn.disabled = false;
    toast('删除失败：' + err.message, 3600);
    return;
  }
  const root = document.querySelector('#modalRoot');
  if (root) root.innerHTML = '';
  toast('已删除');
  if (cur) { location.reload(); return; } // 后端已经把数据源切回本机，重载最干净
  if (view && view.dataset.page === 'hosts') await hcRefreshWait(view);
}

/* ---------------- 交互 ---------------- */
async function hcOpen(id, page, btn) {
  if (!id) return;
  const h = (HC.list || []).find((x) => x.id === id);
  // 切数据源要真去 SSH 连一次（远端首次 1 秒上下），这段时间屏幕上得有个动静；
  // 之后的整页重载会把遮罩带到新页面，由 boot()/render() 接着用。
  loadShow(h ? '正在连接「' + h.name + '」…' : '正在连接主机…');
  if (btn) btn.disabled = true;
  try {
    await api('/api/host/select', { method: 'POST', body: JSON.stringify({ id }) });
  } catch (err) {
    loadHide();
    if (btn) btn.disabled = false;
    toast('连不上：' + err.message, 4600);
    return;
  }
  location.hash = '#/' + (page || 'home');
  location.reload();
}

document.addEventListener('click', async (e) => {
  const t = e.target.closest('[data-act]');
  if (!t) return;
  const act = t.dataset.act;

  if (act === 'hc-add') {
    const view = $('#view');
    hcShowForm(view, true);
    return;
  }
  if (act === 'hc-cancel') {
    hcShowForm($('#view'), false);
    return;
  }
  if (act === 'hc-refresh') {
    const view = $('#view');
    if (view.dataset.page === 'hosts') {
      // 手动刷新要给反馈：5 秒轮询那趟不转，免得列表一直在闪
      loadShow('正在刷新主机状态…');
      hcRefresh(view, false).finally(() => loadHide());
    }
    return;
  }
  if (act === 'hc-open') {
    hcOpen(t.dataset.id, 'home', t);
    return;
  }
  // 编辑 / 删除在卡片里面，得先拦下来，不然会被当成「点这一行 = 切到这台机器」
  if (act === 'hc-edit') {
    e.stopPropagation();
    hcEdit(t.dataset.id);
    return;
  }
  if (act === 'hc-del') {
    e.stopPropagation();
    hcAskDelete(t.dataset.id);
    return;
  }
  if (act === 'hc-del-cancel') {
    const root = document.querySelector('#modalRoot');
    if (root) root.innerHTML = '';
    return;
  }
  if (act === 'hc-del-ok') {
    await hcDoDelete(t.dataset.id, t);
    return;
  }
  if (act === 'hc-retry') {
    const h = (HC.list || []).find((x) => x.id === t.dataset.id);
    loadShow(h ? '正在连接「' + h.name + '」…' : '正在连接主机…');
    t.disabled = true;
    try {
      await api('/api/host/select', { method: 'POST', body: JSON.stringify({ id: t.dataset.id }) });
      location.hash = '#/home';
      location.reload();
    } catch (err) {
      loadHide();
      t.disabled = false;
      toast('还是连不上：' + err.message, 4600);
      const view = $('#view');
      if (view.dataset.page === 'hosts') await hcRefresh(view, false);
    }
  }
});

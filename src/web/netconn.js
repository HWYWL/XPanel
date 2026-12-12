/* 网络连接：活跃服务 / 全部连接 / 疑似异常 / 威胁
   四页签结构对齐参考应用（牛管家），数据全部来自本机 ss。 */

const NC_TABS = [
  ['active', '活跃服务', 'server'],
  ['all', '全部连接', 'swap'],
  ['susp', '疑似异常', 'alert'],
  ['threat', '威胁', 'shield'],
];

const NC_REACH = {
  public: { txt: '对外监听', cls: 'is-pub' },
  lan: { txt: '仅局域网', cls: 'is-lan' },
  local: { txt: '仅本机', cls: 'is-local' },
  none: { txt: '未在监听', cls: 'is-local' },
};

function ncState() {
  if (!S.net) S.net = {};
  const n = S.net;
  if (!n.tab) n.tab = 'active';
  if (!n.exp) n.exp = 0;
  if (n.only == null) n.only = false;
  if (!n.sortKey) n.sortKey = 'active';
  if (!n.sortDir) n.sortDir = -1;
  if (!n.sub) n.sub = 'pending';
  if (!n.ck) n.ck = { k: 'direction', d: 1 };
  return n;
}

function ncIco(name, size) {
  return ico(name, size || 14, 1.7);
}

function ncSvcIco(kind, proc) {
  const k = String(kind || '') + ' ' + String(proc || '').toLowerCase();
  let name = 'server';
  let cls = 'sv-blue';
  if (/ssh/.test(k)) { name = 'terminal'; cls = 'sv-green'; }
  else if (/web|nginx|http|caddy/.test(k)) { name = 'globe'; cls = 'sv-green'; }
  else if (/dns/.test(k)) { name = 'wifi'; cls = 'sv-purple'; }
  else if (/smb|samba/.test(k)) { name = 'folder'; cls = 'sv-orange'; }
  else if (/数据|mysql|redis|postgre/.test(k)) { name = 'database'; cls = 'sv-orange'; }
  else if (/管理|面板/.test(k)) { name = 'gauge'; cls = 'sv-blue'; }
  return `<span class="nc-svico ${cls}">${ncIco(name, 13)}</span>`;
}

function ncName(g) {
  return g.process || '未知进程';
}

function ncReach(g) {
  const r = NC_REACH[g.reach] || NC_REACH.local;
  const n = g.pub_inbound || 0;
  if (g.reach === 'public') {
    return {
      txt: n > 0 ? '对外监听' : '监听所有网卡', cls: 'is-pub',
      tip: n > 0 ? `监听在所有网卡上，已有 ${n} 条公网来源的连接` : '监听在所有网卡上，公网能否访问取决于路由器端口映射和防火墙',
    };
  }
  return { ...r, tip: g.reach === 'lan' ? '只绑在内网地址上，外网连不到' : '只绑 127.0.0.1，只有本机自己能连' };
}

function ncVerdict(rep) {
  const live = (rep.port_groups || []).filter((g) => g.active > 0);
  const label = (g) => ncName(g) + ':' + ((g.ports && g.ports[0]) || g.port);
  const list = (arr) => arr.slice(0, 3).map(label).join('、') + (arr.length > 3 ? ` 等 ${arr.length} 个` : '');
  const pubIn = live.filter((g) => (g.pub_inbound || 0) > 0);
  const danger = live.filter((g) => g.risk === 'danger');
  const hitSusp = pubIn.filter((g) => (g.suspicious || 0) > 0);
  if (danger.length) return { level: 'danger', title: `${danger.length} 个服务用的是高危端口`, body: list(danger) + (danger[0].risk_note ? ' —— ' + danger[0].risk_note : '') };
  if (hitSusp.length) return { level: 'danger', title: `公网来源正在访问 ${hitSusp.length} 个可疑服务`, body: list(hitSusp) + ' —— 这些端口确实对公网开着，而且连进来的来源行为异常', go: 'susp', cta: '看疑似异常' };
  if (pubIn.length) return { level: 'warn', title: `${pubIn.length} 个服务正在被公网来源访问`, body: list(pubIn) + ' —— 这些端口确实对公网开着（路由器映射 / IPv6 防火墙放行）；不是你自己开的就要留意', go: 'remote', cta: '看访问总览' };
  const warn = live.filter((g) => g.risk === 'warning');
  if (warn.length) return { level: 'warn', title: `${warn.length} 个易被爆破的端口开着`, body: list(warn) + (warn[0].risk_note ? ' —— ' + warn[0].risk_note : '') + '；目前没有公网来源的连接' };
  if (!live.length) return { level: 'ok', title: '当前没有服务在被访问', body: '有连接进来时，这里会先说哪扇门开着、外面有没有人进来。' };
  const pubReach = live.filter((g) => g.reach === 'public');
  if (pubReach.length) return { level: 'ok', title: '没有公网暴露的连接', body: `${live.length} 个活跃服务里 ${pubReach.length} 个监听在所有网卡上（${list(pubReach)}），公网能否访问取决于路由器端口映射和防火墙` };
  return { level: 'ok', title: '没有服务对外监听', body: `${live.length} 个活跃服务都只在本机或局域网可达。` };
}

/* ---------------- 页面 ---------------- */

function ncTabFromHash() {
  const q = (location.hash.split('?')[1] || '');
  return new URLSearchParams(q).get('tab') || '';
}

PAGES.network = async (view) => {
  const n = ncState();
  const want = ncTabFromHash();
  if (want && ['active', 'all', 'susp', 'threat'].includes(want)) n.tab = want;
  view.innerHTML = `<div id="ncWrap" class="nc-wrap"><div class="card nc-main"><div class="empty">正在采集网络连接…</div></div></div>`;
  pollStop("net-live"); pollStop("net-hist"); pollStop("net-threats");

  const loadMain = async () => {
    try {
      const d = await api('/api/net/conns');
      if (view.dataset.page !== 'network') return;
      S.netRep = d;
      ncDraw();
    } catch (e) {
      if (view.dataset.page === 'network') ncFail(e);
    }
  };
  const loadHist = async () => {
    try { S.netHist = await api('/api/net/hist'); if (view.dataset.page === 'network') ncDraw(); } catch (e) {}
  };
  const loadThreats = async () => {
    try { S.netTh = await api('/api/net/threats?sub=' + ncState().sub); if (view.dataset.page === 'network') ncDraw(); } catch (e) {}
  };
  const loadBans = async () => {
    try { S.netBans = await api('/api/net/bans'); if (view.dataset.page === 'network') ncDraw(); } catch (e) {}
  };
  S.netLoad = { loadMain, loadHist, loadThreats, loadBans };

  await loadMain();
  if (view.dataset.page !== 'network') return;
  loadHist(); loadThreats(); loadBans();
  pollStart('net-live', 2000, () => {
    if (view.dataset.page !== 'network') return;
    loadMain();
  });
  pollStart('net-hist', 30000, () => {
    if (view.dataset.page !== 'network') return;
    loadHist();
  });
  pollStart('net-threats', 10000, () => {
    if (view.dataset.page !== 'network') return;
    loadThreats(); loadBans();
  });

};

document.addEventListener('click', (e) => {
  if (S.page !== 'network') return;
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act || '';
  if (act.indexOf('nc-') !== 0) return;
  e.preventDefault();
  ncClick(e, null);
});

document.addEventListener('change', (e) => {
  const t = e.target;
  if (!t || !t.dataset || t.dataset.act !== 'nc-only') return;
  if (S.page !== 'network') return;
  ncState().only = t.checked;
  ncDraw();
});

function ncFail(e) {
  const w = $('#ncWrap');
  if (w) w.innerHTML = `<div class="card"><div class="empty">读取失败：${esc(e && e.message ? e.message : String(e))}（自动重试中）</div></div>`;
}

function ncClick(e, view) {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const n = ncState();
  const act = el.dataset.act;
  if (act === 'nc-tab') {
    n.tab = el.dataset.tab; n.exp = 0;
    const h = '#/network?tab=' + n.tab;
    if (location.hash !== h) history.replaceState(null, '', h);
    if (n.tab === 'threat' && S.netLoad) S.netLoad.loadThreats();
    ncDraw();
  } else if (act === 'nc-port') {
    const p = +el.dataset.port;
    n.exp = n.exp === p ? 0 : p;
    ncDraw();
  } else if (act === 'nc-sort') {
    const k = el.dataset.sort;
    if (n.sortKey === k) n.sortDir = -n.sortDir;
    else { n.sortKey = k; n.sortDir = -1; }
    ncDraw();
  } else if (act === 'nc-csort') {
    const k = el.dataset.sort;
    if (n.ck.k === k) n.ck.d = -n.ck.d;
    else { n.ck = { k, d: 1 }; }
    ncDraw();
  } else if (act === 'nc-sub') {
    n.sub = el.dataset.sub;
    history.replaceState(null, '', '#/network?tab=threat');
    S.netLoad && S.netLoad.loadThreats();
    ncDraw();
  } else if (act === 'nc-ban' || act === 'nc-ignore' || act === 'nc-white' || act === 'nc-unban') {
    const ip = el.dataset.ip;
    const action = act === 'nc-ban' ? (el.dataset.temp === '1' ? 'ban1h' : 'ban')
      : act === 'nc-unban' ? 'unban' : act === 'nc-white' ? 'white' : 'ignore';
    const body = { ip, action, country: el.dataset.country || '', reason: el.dataset.reason || '' };
    el.disabled = true;
    api('/api/net/dispose', { method: 'POST', body: JSON.stringify(body) }).then(() => {
      ncToast(action === 'ban1h' ? `${ip} 已封禁 1 小时` : action === 'ban' ? `${ip} 已封禁` : action === 'unban' ? `${ip} 已解封` : action === 'white' ? `${ip} 已加入白名单` : `${ip} 已忽略`);
      S.netLoad && (S.netLoad.loadMain(), S.netLoad.loadThreats(), S.netLoad.loadBans());
    }).catch((err) => ncToast('操作失败：' + (err.message || err))).finally(() => { el.disabled = false; });
  } else if (act === 'nc-ban-all') {
    const list = (S.netTh && S.netTh.threats) || [];
    if (!list.length) return;
    Promise.all(list.map((t) => api('/api/net/dispose', {
      method: 'POST',
      body: JSON.stringify({ ip: t.ip, action: 'ban', country: t.country, reason: t.reason }),
    }).catch(() => null))).then(() => {
      ncToast(`已封禁 ${list.length} 个来源`);
      S.netLoad && (S.netLoad.loadMain(), S.netLoad.loadThreats(), S.netLoad.loadBans());
    });
  } else if (act === 'nc-clear') {
    api('/api/net/threats/clear', { method: 'POST', body: '{}' }).then(() => {
      ncToast('威胁记录已清空');
      S.netLoad && (S.netLoad.loadMain(), S.netLoad.loadThreats());
    });
  } else if (act === 'nc-goto') {
    go(el.dataset.page);
  } else if (act === 'nc-all-port') {
    n.tab = 'all'; ncDraw();
  }
}

function ncToast(msg) {
  const box = document.createElement('div');
  box.className = 'nc-toast';
  box.textContent = msg;
  document.body.appendChild(box);
  setTimeout(() => box.remove(), 2200);
}

/* ---------------- 绘制 ---------------- */

function ncDraw() {
  const wrap = $('#ncWrap');
  if (!wrap) return;
  const rep = S.netRep;
  if (!rep) return;
  const n = ncState();
  const y = window.scrollY;
  const th = S.netTh || { counts: {} };
  const bans = S.netBans || { bans: [], white: [] };
  const susp = (rep.points || []).filter((p) => p.suspicious);
  const tabs = [
    ['active', (rep.port_groups || []).length],
    ['all', rep.total_conns || 0],
    ['susp', susp.length],
    ['threat', th.counts && th.counts.pending || 0],
  ];
  const cnt = {};
  tabs.forEach(([k, v]) => { cnt[k] = v; });

  let body = '';
  if (n.tab === 'active') body = ncActive(rep, n);
  else if (n.tab === 'all') body = ncAll(rep, n);
  else if (n.tab === 'susp') body = ncSusp(rep, susp);
  else body = ncThreat(th, n);

  const hist = S.netHist;
  const extra = n.tab === 'active' ? `
    <div class="nc-two">
      ${ncTrendCard(hist, rep)}
      ${ncFlowCard(rep)}
    </div>
    ${ncAttention(rep, susp, th, bans)}` : '';

  wrap.innerHTML = `
    <div class="card nc-main">
      <div class="nc-toolbar">
        <div class="nc-tabs">
          ${NC_TABS.map(([k, t, ic]) => `<div class="nc-tab ${n.tab === k ? 'on' : ''}" data-act="nc-tab" data-tab="${k}">
            ${ncIco(ic, 14)}<span>${t}</span><em class="nc-badge ${k === 'threat' && cnt[k] > 0 ? 'hot' : k === 'susp' && cnt[k] > 0 ? 'hot' : ''}">${cnt[k] || 0}</em>
          </div>`).join('')}
        </div>
        <div class="nc-meta">
          ${ncLocalBase(rep)}
          ${rep.public_ip ? `<span class="nc-mi">出口 <b>${esc(rep.public_ip)}</b></span>` : ''}
          <span class="nc-mi"><button class="nc-link" data-act="nc-bans-open">封禁 ${(bans.bans || []).length}</button></span>
        </div>
      </div>
      ${body}
    </div>
    ${extra}`;
  window.scrollTo(0, y);
}

function ncLocalBase(rep) {
  const b = rep.local_base || {};
  if (!b.country) return '';
  const parts = [b.country, b.region, b.city].filter(Boolean);
  return `<span class="nc-mi"><i class="nc-dot"></i>${esc(parts.join('·'))}</span>`;
}

/* ---- 活跃服务 ---- */

function ncActive(rep, n) {
  const v = ncVerdict(rep);
  const all = (rep.port_groups || []).filter((g) => (g.active || 0) > 0);
  let groups = all.slice();
  if (n.only) groups = groups.filter((g) => g.reach === 'public' || g.reach === 'lan' || g.risk);
  const val = (g) => (n.sortKey === 'port' ? ((g.ports && g.ports[0]) || g.port) : (g[n.sortKey] || 0));
  groups.sort((a, b) => (val(a) - val(b)) * n.sortDir);

  const arrow = (k) => (n.sortKey === k ? `<i class="nc-ar">${n.sortDir === -1 ? '↓' : '↑'}</i>` : '');
  const rows = groups.map((g) => {
    const r = ncReach(g);
    const open = n.exp === g.port;
    const conns = (rep.conns || []).filter((c) => c.lport === g.port && c.direction !== 'OUT');
    return `
      <div class="nc-row ${open ? 'is-open' : ''} ${g.suspicious > 0 ? 'is-susp' : ''}" data-act="nc-port" data-port="${g.port}">
        <span class="nc-port">${(g.ports && g.ports[0]) || g.port}${(g.ports || []).length > 1 ? `<em class="nc-more">+${g.ports.length - 1}</em>` : ''}</span>
        <span class="nc-svc">
          <span class="nc-svc-main">
            ${ncSvcIco(g.kind, g.process)}
            <span class="nc-svc-name">${esc(ncName(g))}</span>
          </span>
          <span class="nc-svc-sub">
            <em class="nc-exp ${r.cls}" title="${esc(r.tip)}">${r.txt}</em>
            ${g.risk === 'danger' ? `<em class="nc-exp is-bad" title="${esc(g.risk_note || '')}">高危端口</em>` : g.risk === 'warning' ? `<em class="nc-exp is-warn" title="${esc(g.risk_note || '')}">风险端口</em>` : ''}
            ${g.kind && !['其他', '已结束', '容器'].includes(g.kind) ? `<em class="nc-kind">${esc(g.kind)}</em>` : ''}
          </span>
        </span>
        <span class="nc-ips">${g.ips} 个 IP</span>
        <span class="nc-ctry">${(g.countries || []).slice(0, 3).map((c) => `<em>${esc(c)}</em>`).join('') || '—'}</span>
        <span class="nc-r nc-strong">${g.active}</span>
        <span class="nc-r nc-total">${g.total}</span>
        <span class="nc-r nc-when">${esc(g.last_active || '—')}</span>
        <span class="nc-r">${g.suspicious > 0 ? `<em class="nc-badge2 is-warn">${g.suspicious} 可疑</em>` : g.pub_inbound > 0 ? `<em class="nc-badge2 is-in">公网来访</em>` : `<em class="nc-badge2 is-ok">正常</em>`}</span>
      </div>
      ${open ? ncDetail(conns) : ''}`;
  }).join('');

  const hidden = (rep.port_groups || []).length - all.length;
  return `
    <div class="nc-verdict is-${v.level}">
      <span class="nc-vi">${ncIco(v.level === 'danger' ? 'alert' : v.level === 'warn' ? 'info' : 'shield', 17)}</span>
      <div class="nc-vb">
        <div class="nc-vt">${esc(v.title)}</div>
        <div class="nc-vs">${esc(v.body)}</div>
      </div>
      ${v.go ? `<button class="nc-vgo" data-act="nc-goto" data-page="${v.go}">${v.cta} →</button>` : ''}
      <label class="nc-switch"><input type="checkbox" data-act="nc-only" ${n.only ? 'checked' : ''}>只看对外的</label>
    </div>
    ${groups.length ? `
      <div class="nc-list">
        <div class="nc-head">
          <span class="nc-sortalign" data-act="nc-sort" data-sort="port">端口${arrow('port')}</span>
          <span>服务</span>
          <span class="nc-sortalign" data-act="nc-sort" data-sort="ips">来源${arrow('ips')}</span>
          <span>归属地</span>
          <span class="nc-r nc-sortalign" data-act="nc-sort" data-sort="active">现在${arrow('active')}</span>
          <span class="nc-r nc-sortalign" data-act="nc-sort" data-sort="total">累计${arrow('total')}</span>
          <span class="nc-r">最近活动</span>
          <span class="nc-r">状态</span>
        </div>
        ${rows}
      </div>` : `<div class="empty" style="padding:26px 0">${n.only ? '没有对外监听的服务，把「只看对外的」关掉可以看全部' : '当前没有活跃的入站连接'}</div>`}
    ${hidden > 0 ? `<div class="nc-hint">另有 ${hidden} 个端口只有已结束的连接，已折叠。要逐条查看请切到「全部连接」。</div>` : ''}`;
}

function ncDetail(conns) {
  const list = conns.slice(0, 12);
  return `<div class="nc-detail">
    <div class="nc-dhead"><span>来源 IP</span><span>本机端口</span><span>归属地</span><span>状态</span><span>进程</span></div>
    ${list.map((c) => `<div class="nc-ditem">
      <span class="mono ${c.suspicious ? 'nc-warn' : ''}" title="${esc(c.remote)}">${esc(ncAddr(c.remote))}</span>
      <span>${c.lport}</span>
      <span class="nc-dgeo">${esc(ncGeoText(c))}${c.isp ? `<em>${esc(c.isp)}</em>` : ''}</span>
      <span class="${ncStCls(c.state)}">${esc(ncStText(c.state))}</span>
      <span class="ellip">${esc(c.process || '已退出')}</span>
    </div>`).join('')}
    <div class="nc-dfoot">
      ${conns.length > 12 ? `<span class="tiny muted">仅显示前 12 条，共 ${conns.length} 条</span>` : '<span></span>'}
      <button class="nc-dall" data-act="nc-all-port">查看全部 ${conns.length} 条 →</button>
    </div>
  </div>`;
}

/* ---- 全部连接 ---- */

function ncAll(rep, n) {
  const list = (rep.conns || []).slice();
  const k = n.ck.k;
  const d = n.ck.d;
  const v = (c) => {
    if (k === 'pcount') return c.pcount || 1;
    if (k === 'rate') return (c.rate_up || 0) + (c.rate_down || 0);
    if (k === 'remote_ip') return c.remote_ip || '';
    if (k === 'local') return c.local || '';
    return String(c[k] || '');
  };
  list.sort((a, b) => {
    const x = v(a), y = v(b);
    if (typeof x === 'number' && typeof y === 'number') return (x - y) * d;
    return String(x).localeCompare(String(y)) * d;
  });
  const ar = (key) => (k === key ? `<i class="nc-ar">${d === 1 ? '↑' : '↓'}</i>` : '');
  const th = (key, label, cls) => `<th class="${cls || ''} nc-ths" data-act="nc-csort" data-sort="${key}">${label}${ar(key)}</th>`;
  return `
    <div class="nc-tablewrap">
      <table class="nc-table">
        <thead><tr>
          ${th('direction', '方向', 'w60')}${th('kind', '类别')}<th>协议</th>
          ${th('local', '本地地址')}${th('remote_ip', '远端地址')}${th('country', '归属地')}
          ${th('rate', '流量', 'w120')}${th('pcount', '连接数', 'w76')}${th('state', '状态')}${th('process', '进程')}
        </tr></thead>
        <tbody>${list.map((c) => `<tr class="${c.suspicious ? 'row-susp' : ''}">
          <td><em class="nc-dir d-${(c.direction || 'LOCAL').toLowerCase()}">${c.direction === 'IN' ? '入站' : c.direction === 'OUT' ? '出站' : '内网'}</em></td>
          <td><em class="nc-kindtag">${esc(c.kind || '其他')}</em></td>
          <td class="mono">${esc(c.proto)}</td>
          <td class="mono ellip" title="${esc(c.local)}">${esc(ncAddr(c.local))}</td>
          <td class="mono ellip strong" title="${esc(c.remote)}">${esc(ncAddr(c.remote))}${c.suspicious ? '<em class="nc-tag danger">疑似</em>' : ''}${c.self ? '<em class="nc-tag">本机</em>' : ''}${c.is_new ? '<em class="nc-tag">新</em>' : ''}</td>
          <td class="ellip">${esc(ncGeoText(c))}</td>
          <td class="nc-flow">${ncFlowText(c)}</td>
          <td>${c.pcount || 1} 连</td>
          <td class="${ncStCls(c.state)}">${esc(ncStText(c.state))}</td>
          <td class="ellip">${esc(c.process || '—')}${c.pid ? `<span class="nc-pid"> #${c.pid}</span>` : ''}</td>
        </tr>`).join('') || '<tr><td colspan="10" class="empty">暂无连接</td></tr>'}</tbody>
      </table>
    </div>
    <div class="nc-foot-note">共 ${list.length} 条 · 每 2 秒自动刷新</div>`;
}

/* ---- 疑似异常 ---- */

function ncSusp(rep, susp) {
  return `
    <div class="nc-rule"><b>疑似异常的判定依据：</b>① 单 IP 摸了 5 个以上不同端口（端口扫描特征）；② 单 IP 有 10 条以上连接；③ 单 IP 有 3 条以上半开连接（SYN 未完成）。满足任一即标记，并注明命中的是哪一条。内网地址不参与判定。</div>
    ${susp.length ? `<div class="nc-susplist">${susp.map((p) => `
      <div class="nc-susp">
        <div class="nc-sl1">
          <span class="nc-sip">${esc(p.ip)}${p.self ? '<em class="nc-tag">本机</em>' : ''}</span>
          <span class="nc-sgeo">${esc(p.country || '公网')}${p.region && p.region !== '—' ? ' · ' + esc(p.region) : ''}</span>
          ${p.is_new ? '<em class="nc-tag new">新</em>' : ''}
          <span class="nc-scnt">${p.count} 条连接</span>
          <span class="nc-sacts">
            <button class="btn btn-sm" data-act="nc-ban" data-temp="1" data-ip="${esc(p.ip)}" data-country="${esc(p.country || '')}" data-reason="${esc(p.susp_reason || '可疑连接')}">封 1 小时</button>
            <button class="btn btn-sm btn-danger" data-act="nc-ban" data-ip="${esc(p.ip)}" data-country="${esc(p.country || '')}" data-reason="${esc(p.susp_reason || '可疑连接')}">永久封禁</button>
            <button class="btn btn-sm btn-ghost" data-act="nc-white" data-ip="${esc(p.ip)}" data-reason="${esc(p.susp_reason || '可疑连接')}">加白</button>
            <button class="btn btn-sm btn-ghost" data-act="nc-ignore" data-ip="${esc(p.ip)}">忽略</button>
          </span>
        </div>
        <div class="nc-sl2">
          <span class="nc-sreason">${esc(p.susp_reason || '命中异常规则')}</span>
          ${(p.local_ports || []).length ? `<span>访问端口 ${(p.local_ports || []).join(' / ')}</span>` : ''}
          ${(p.procs || []).length ? `<span>涉及进程 ${(p.procs || []).join(' / ')}</span>` : ''}
        </div>
      </div>`).join('')}</div>` : '<div class="empty" style="padding:26px 0">当前没有疑似异常来源</div>'}`;
}

/* ---- 威胁 ---- */

function ncThreat(th, n) {
  const list = th.threats || [];
  const c = th.counts || {};
  return `
    <div class="nc-subtabs">
      <div class="nc-subtab ${n.sub === 'pending' ? 'on' : ''}" data-act="nc-sub" data-sub="pending">未处理（${c.pending || 0}）</div>
      <div class="nc-subtab ${n.sub === 'banned' ? 'on' : ''}" data-act="nc-sub" data-sub="banned">已封禁（${c.banned || 0}）</div>
    </div>
    ${n.sub === 'pending' && list.length ? `<div class="nc-thacts">
      <button class="btn btn-sm btn-danger" data-act="nc-ban-all">全部封禁（${list.length}）</button>
      <button class="btn btn-sm" data-act="nc-clear" title="判定规则调整后，历史误报可以一键清掉">清空记录</button>
      <span class="tiny muted">封禁写入 iptables 立即生效</span>
    </div>` : ''}
    ${list.length ? list.map((t) => `<div class="nc-trow">
      <em class="nc-lv ${t.level === 'danger' ? 'lv-danger' : 'lv-warn'}">${t.level === 'danger' ? '危险' : '注意'}</em>
      <span class="nc-tip">${esc(t.ip)}${t.self ? '<em class="nc-tag">本机</em>' : ''}</span>
      <span class="nc-tctry">${esc(t.country || '—')}</span>
      <span class="nc-treason">${esc(t.reason || '命中异常规则')}</span>
      <span class="nc-tcount">累计 ${t.hits} 次 · 最近 ${esc(t.last_seen || '')}</span>
      <span class="nc-tacts">
        ${n.sub === 'pending'
          ? `<button class="btn btn-sm" data-act="nc-ban" data-temp="1" data-ip="${esc(t.ip)}" data-country="${esc(t.country || '')}" data-reason="${esc(t.reason || '')}">封 1 小时</button>
             <button class="btn btn-sm btn-danger" data-act="nc-ban" data-ip="${esc(t.ip)}" data-country="${esc(t.country || '')}" data-reason="${esc(t.reason || '')}">封禁</button>
             <button class="btn btn-sm btn-ghost" data-act="nc-ignore" data-ip="${esc(t.ip)}">忽略</button>`
          : `<button class="btn btn-sm" data-act="nc-unban" data-ip="${esc(t.ip)}">解封</button>`}
      </span>
    </div>`).join('') : `<div class="empty" style="padding:26px 0">${n.sub === 'pending' ? '暂无未处理威胁，NAS 很安全 🎉' : '暂无已封禁记录'}</div>`}`;
}

/* ---- 趋势 / 流量 / 注意事项 ---- */

function ncTrendCard(hist, rep) {
  const pts = (hist && hist.points) || [];
  const last = (hist && hist.last) || {};
  const geom = ncTrendGeom(pts, (hist && hist.max) || 0);
  const hint = ncTrendHint(hist);
  const ax = ncTrendAxis(pts);
  return `<div class="card nc-trend">
    <div class="nc-sech">
      <span class="nc-sect">${ncIco('trend', 14)}24 小时连接趋势</span>
      <span class="nc-secs">每 5 分钟采一次 · 只统计外部连接</span>
      <span class="nc-secr">${last.at ? '最近 ' + esc(String(last.at).slice(11)) : '正在积累'}</span>
    </div>
    <div class="nc-tbody">
      <div class="nc-nums">
        <div class="nc-n is-now"><b>${last.active || 0}</b><small>当前</small></div>
        <div class="nc-n"><b>${(hist && hist.max) || 0}</b><small>峰值</small></div>
        <div class="nc-n"><b>${(hist && hist.avg) || 0}</b><small>平均</small></div>
        <div class="nc-n"><b>${last.ips || 0}</b><small>独立来源</small></div>
      </div>
      <div class="nc-chart">
        ${geom ? `<span class="nc-y top">${(hist && hist.max) || 0}</span><span class="nc-y bot">0</span>
        <svg viewBox="0 0 600 90" preserveAspectRatio="none" class="nc-svg">
          <defs><linearGradient id="ncg" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="#2563eb" stop-opacity="0.18"/><stop offset="100%" stop-color="#2563eb" stop-opacity="0"/>
          </linearGradient></defs>
          <line x1="6" y1="6" x2="594" y2="6" stroke="#f4f6f9" stroke-width="1" vector-effect="non-scaling-stroke"/>
          <line x1="6" y1="45" x2="594" y2="45" stroke="#f4f6f9" stroke-width="1" vector-effect="non-scaling-stroke"/>
          <line x1="6" y1="84" x2="594" y2="84" stroke="#f4f6f9" stroke-width="1" vector-effect="non-scaling-stroke"/>
          ${geom.susp ? `<path d="${geom.susp}" fill="none" stroke="#d98324" stroke-width="1.6" stroke-dasharray="3 3" vector-effect="non-scaling-stroke" stroke-linejoin="round"/>` : ''}
          ${pts.length >= 6 ? `<path d="${geom.area}" fill="url(#ncg)"/>` : ''}
          <path d="${geom.path}" fill="none" stroke="#2563eb" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linejoin="round" stroke-linecap="round"/>
          ${geom.peak ? `<circle cx="${geom.peak.x}" cy="${geom.peak.y}" r="3" fill="#2563eb"/>` : ''}
        </svg>
        <div class="nc-axis">${ax.map((t) => `<span>${t}</span>`).join('')}</div>`
      : `<div class="nc-tempty">正在积累数据，5 分钟一个点，几小时后就能看出规律</div>`}
      </div>
    </div>
    <div class="nc-tfoot">
      <span class="nc-lg"><i class="l-active"></i>活跃连接</span>
      <span class="nc-lg"><i class="l-susp"></i>可疑来源</span>
      ${hint ? `<span class="nc-thint">${esc(hint)}</span>` : ''}
    </div>
  </div>`;
}

function ncTrendGeom(pts, max) {
  if (!pts || pts.length < 2) return null;
  const n = pts.length;
  const top = 6, bot = 84, left = 6, right = 594;
  const mx = Math.max(1, max || 1);
  const x = (i) => left + (i * (right - left)) / (n - 1);
  const y = (v) => bot - (Math.max(0, Math.min(v, mx)) / mx) * (bot - top);
  const line = (key) => pts.map((p, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(p[key] || 0).toFixed(1)}`).join(' ');
  const path = line('active');
  const area = `${path} L${right},${bot} L${left},${bot} Z`;
  const maxV = Math.max(...pts.map((p) => p.active || 0));
  let peak = null;
  if (maxV > 0) {
    const i = pts.findIndex((p) => (p.active || 0) === maxV);
    peak = { x: x(i).toFixed(1), y: y(maxV).toFixed(1) };
  }
  const hasSusp = pts.some((p) => (p.susp || 0) > 0);
  return { path, area, peak, susp: hasSusp ? line('susp') : '' };
}

function ncTrendAxis(pts) {
  if (!pts || !pts.length) return [];
  const out = [];
  const n = pts.length;
  for (let i = 0; i < 6; i++) {
    const p = pts[Math.min(n - 1, Math.round((i * (n - 1)) / 5))];
    out.push(String(p.at || '').slice(11));
  }
  return out;
}

function ncTrendHint(hist) {
  const t = hist || {};
  const pts = t.points || [];
  if (pts.length < 2) return '';
  const now = (t.last && t.last.active) || 0;
  const max = t.max || 0;
  if (pts.length < 12) return `已采 ${pts.length} 个点，攒够一小时才能判断趋势；后台每 5 分钟自动采一次。`;
  if (max >= 20 && now <= max * 0.4) return `今天最高 ${max} 条（${String(t.peak_at || '').slice(11)}），当前是峰值的 ${Math.round((now / max) * 100)}%，那一波已经过去。`;
  if (now >= max * 0.9 && now > 0) return `当前 ${now} 条，正处在今天的最高位。持续冲高多半是被扫描或下载跑满。`;
  return `24 小时最高 ${max} 条，平均 ${t.avg || 0} 条，整体平稳。`;
}

function ncFlowCard(rep) {
  const NOISE = /^(mainthread|thread[-_]?\d+|pool[-_]?\d+|kworker.*|jbd2.*|kthreadd|rcu_.*)$/i;
  const list = ((rep.outbound_rank || [])
    .filter((f) => !NOISE.test(String(f.name || '').trim()))
    .filter((f) => (f.rate_up || 0) + (f.rate_down || 0) > 0)).slice(0, 6);
  const max = Math.max(1, ...list.map((f) => (f.rate_up || 0) + (f.rate_down || 0)));
  return `<div class="card nc-flow">
    <div class="nc-sech">
      <span class="nc-sect">${ncIco('swap', 14)}谁在占流量</span>
      <span class="nc-secs">按进程聚合 · 每 10 秒从连接字节差分，只算非内网连接</span>
    </div>
    ${list.length ? `<div class="nc-flowlist">${list.map((f) => {
      const v = (f.rate_up || 0) + (f.rate_down || 0);
      return `<div class="nc-flowit">
        ${ncSvcIco(f.kind, f.name)}
        <span class="nc-fn ellip" title="${esc(f.name)}">${esc(f.name)}</span>
        <span class="nc-fb"><i style="width:${Math.max(4, (v / max) * 100).toFixed(1)}%"></i></span>
        <span class="nc-fv">${fmtRate(v)}</span>
      </div>`;
    }).join('')}</div>` : '<div class="nc-tempty">当前没有正在传输的流量</div>'}
  </div>`;
}

function ncAttention(rep, susp, th, bans) {
  const pending = (th.counts && th.counts.pending) || 0;
  const total = susp.length + pending;
  const first = susp[0];
  const hasBan = (bans.bans || []).length || (bans.white || []).length;
  if (!total && !hasBan) {
    return `<div class="card nc-note">
      <div class="nc-sech">
        <span class="nc-sect">${ncIco('alert', 14)}需要注意</span>
        <span class="nc-secs">单 IP 摸 5 个以上端口、或 10 条以上连接时会在这里出现</span>
      </div>
      <div class="nc-tempty">当前没有需要处理的连接，也没有封禁记录。</div>
    </div>`;
  }
  return `<div class="card nc-note">
    <div class="nc-sech">
      <span class="nc-sect">${ncIco('alert', 14)}需要注意</span>
      <span class="nc-secs ${total ? 'is-warn' : ''}">${total ? `有 ${total} 项需要处理` : '网络状态正常'}</span>
    </div>
    <div class="nc-vs2">${total
      ? `共 ${rep.total_conns || 0} 个连接${susp.length ? `，${susp.length} 个来源行为异常（访问端口过多或连接数异常）` : ''}${pending ? `，${pending} 个威胁待处理` : ''}`
      : `共 ${rep.total_conns || 0} 个连接，全部来自局域网和已知应用，没有发现异常外联`}</div>
    ${first ? `<div class="nc-attn">
      <span class="nc-dotw"></span>
      <div class="nc-am">
        <div class="nc-at">${esc(first.ip)} · ${esc(first.susp_reason || '可疑连接')}</div>
        <div class="nc-ad">${esc(first.country || '公网')}${first.city ? ' · ' + esc(first.city) : ''} · ${first.count} 条连接</div>
      </div>
      <span class="nc-sacts">
        <button class="btn btn-sm" data-act="nc-ban" data-temp="1" data-ip="${esc(first.ip)}" data-country="${esc(first.country || '')}" data-reason="${esc(first.susp_reason || '')}">封 1 小时</button>
        <button class="btn btn-sm btn-danger" data-act="nc-ban" data-ip="${esc(first.ip)}" data-country="${esc(first.country || '')}" data-reason="${esc(first.susp_reason || '')}">永久封禁</button>
      </span>
    </div>` : ''}
    ${total > 1 ? `<div class="nc-tempty">另有 ${total - 1} 个待处理，见上方「疑似异常」「威胁」页签。</div>` : !first && !total ? `<div class="nc-tempty">当前没有需要注意的连接，规则见「疑似异常」页签。</div>` : ''}
    ${ncBanList(bans)}
  </div>`;
}

function ncBanList(bans) {
  const list = bans.bans || [];
  const white = bans.white || [];
  if (!list.length && !white.length) return '';
  const now = bans.now || '';
  const left = (b) => {
    if (!b.until) return '永久';
    const t = ncParseTime(b.until);
    const n = ncParseTime(now);
    if (!t || !n) return b.until;
    const min = Math.round((t - n) / 60000);
    return min > 0 ? `${min} 分钟后解封` : '已到期';
  };
  return `<div class="nc-bansec">
    <div class="nc-sech"><span class="nc-sect">封禁管理</span><span class="nc-secs">生效于 iptables INPUT 链 · 临时封禁到期自动解封</span></div>
    <div class="nc-blist">
      ${list.length ? `<div class="nc-bhead"><span>IP</span><span>归属地</span><span>原因</span><span>时长</span><span>封禁时间</span><span></span></div>` : ''}
      ${list.map((b) => `<div class="nc-brow">
        <span class="mono">${esc(b.ip)}</span>
        <span>${esc(b.country || '—')}</span>
        <span class="ellip" title="${esc(b.reason || '')}">${esc(b.reason || '—')}</span>
        <span class="${b.until ? 'is-temp' : ''}">${left(b)}</span>
        <span class="tiny muted">${esc(b.at)}</span>
        <span><button class="btn btn-sm btn-ghost" data-act="nc-unban" data-ip="${esc(b.ip)}">解封</button></span>
      </div>`).join('')}
    </div>
    ${white.length ? `<div class="nc-whitelist"><span class="tiny muted">白名单：</span>${white.map((w) => `<em class="nc-wtag" title="${esc(w.reason || '')}">${esc(w.ip)}</em>`).join('')}</div>` : ''}
  </div>`;
}

/* ---------------- 小工具 ---------------- */

function ncAddr(a) {
  return String(a || '').replace(/%[^:\]]+/g, '');
}

function ncGeoText(c) {
  if (!c) return '—';
  if (c.self || c.country === '本机') return '本机';
  if (c.country === '局域网') return c.city || '局域网';
  const bits = [c.country, c.region, c.city].filter((x) => x && x !== '—');
  return bits.length ? Array.from(new Set(bits)).join('·') : (c.country || '公网');
}

function ncStText(s) {
  const m = {
    ESTAB: '已建立', ESTABLISHED: '已建立', 'TIME-WAIT': '等待关闭',
    'SYN-SENT': '半开·发送中', 'SYN-RECV': '半开·接收中',
    'FIN-WAIT-1': '关闭中', 'FIN-WAIT-2': '关闭中', 'CLOSE-WAIT': '待本端关闭',
    'LAST-ACK': '关闭中', CLOSE: '已关闭', LISTEN: '监听中', UNCONN: '未连接',
  };
  return m[s] || s || '—';
}

function ncStCls(s) {
  if (s === 'ESTAB' || s === 'ESTABLISHED') return 'nc-st ok';
  if (s === 'SYN-SENT' || s === 'SYN-RECV') return 'nc-st warn';
  return 'nc-st muted';
}

function ncFlowText(c) {
  const up = c.rate_up || 0;
  const down = c.rate_down || 0;
  if (up < 1 && down < 1) return '<span class="nc-dim">—</span>';
  return `<span class="nc-up">↑${fmtRate(up)}</span> <span class="nc-down">↓${fmtRate(down)}</span>`;
}

function ncParseTime(s) {
  const m = String(s || '').match(/(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})/);
  if (m) return new Date(+m[1], +m[2] - 1, +m[3], +m[4], +m[5]).getTime();
  const m2 = String(s || '').match(/(\d{2})-(\d{2})\s+(\d{2}):(\d{2})/);
  if (m2) return new Date(new Date().getFullYear(), +m2[1] - 1, +m2[2], +m2[3], +m2[4]).getTime();
  return 0;
}

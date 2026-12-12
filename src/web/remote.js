/* XPanel · 远程访问三页（访问总览 / 公网直连 / 内网穿透）
   数据来自 /api/remote/overview：网关配置、证书清单、nginx 转发规则、今日访问日志、穿透组件状态。 */

let RM = null;
let rmAt = 0;
let rmRetryTimer = null;

/* 公网 IP 是后台探测的：首屏可能还没回来，3 秒后自动补一次 */
function rmRetryWan(page) {
  clearTimeout(rmRetryTimer);
  rmRetryTimer = setTimeout(async () => {
    if (!rmGuard(page)) return;
    const d = await rmLoad(true);
    if (d && (d.wan || {}).v4 && rmGuard(page)) render();
  }, 3000);
}

async function rmLoad(force) {
  if (!force && RM && Date.now() - rmAt < 8000) return RM;
  RM = await api('/api/remote/overview');
  rmAt = Date.now();
  return RM;
}

function rmGuard(page) {
  return document.querySelector('#view').dataset.page === page;
}

function rmAgo(ts) {
  if (!ts) return '—';
  const s = Math.floor(Date.now() / 1000 - ts);
  if (s < 60) return s + ' 秒前';
  if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
  if (s < 86400) return Math.floor(s / 3600) + ' 小时前';
  return Math.floor(s / 86400) + ' 天前';
}

function rmDoor(d) {
  const cls = d.status === 'ok' ? 'ok' : d.status === 'warn' ? 'warn' : 'plain';
  return `<div class="rm-door ${cls}" data-act="nav" data-page="${esc(d.go)}">
    <div class="h">${ico(d.ico, 13)}<b>${esc(d.name)}</b><span class="rm-pill ${cls}">${esc(d.pill)}</span></div>
    <div class="v${String(d.value).length > 16 ? ' sm' : ''}">${esc(d.value)}${d.unit ? `<small>${esc(d.unit)}</small>` : ''}</div>
    <div class="s">${esc(d.s1)}</div>
    <div class="s">${esc(d.s2)}</div>
    <div class="go">${esc(d.go_t)} ›</div>
  </div>`;
}

/* 24 小时请求柱状图：纯 CSS 高度，不需要 canvas */
function rmHourChart(hours) {
  const max = Math.max.apply(null, hours.concat([1]));
  const nowH = new Date().getHours();
  return `<div class="rm-chart">
    ${hours.map((v, i) => `<div class="rm-bar${i === nowH ? ' now' : ''}" title="${i}:00 · ${v} 次">
      <i style="height:${Math.round((v / max) * 100)}%"></i></div>`).join('')}
  </div>
  <div class="rm-xaxis">${[0, 4, 8, 12, 16, 20].map((h) => `<span>${h}:00</span>`).join('')}<span class="grow"></span><span>现在</span></div>`;
}

function rmTraffic(t) {
  const ips = (t.top_ips || []).slice(0, 6);
  const paths = (t.top_paths || []).slice(0, 6);
  const topReq = ips.length ? ips[0].req : 1;
  return `<div class="panel" style="margin-top:12px"><div class="panel-body">
    <div class="row between" style="margin-bottom:2px">
      <b style="font-size:14px">今天</b>
      <span class="tiny muted">网关 access.log · 只统计今天</span>
    </div>
    <div class="rm-nums">
      <div><b>${t.req}</b><span>请求</span></div>
      <div><b class="${t.blocked ? 'warn' : ''}">${t.blocked}</b><span>被拦</span></div>
      <div><b>${t.visitors}</b><span>访客 · 内网 ${t.lan} / 外网 ${t.wan}</span></div>
      <div><b>${fmtBytes(t.bytes || 0)}</b><span>出流量</span></div>
    </div>
    <div class="rm-codes">${(t.codes || []).map((c) => `<span class="rm-cc${c.k[0] === '2' ? '' : c.k[0] === '4' ? ' w' : c.k[0] === '5' ? ' d' : ''}">${esc(c.k)} <b>${c.v}</b></span>`).join('')}</div>
    ${rmHourChart(t.hours || [])}
    <div class="rm-two">
      <div>
        <div class="rm-sub">谁连得最多</div>
        ${ips.length ? ips.map((r, i) => `<div class="rm-rank">
          <span class="n">${i + 1}</span>
          <span class="name mono">${esc(r.ip)}${r.lan ? '<span class="rm-tag">内网</span>' : ''}</span>
          <span class="bar"><i style="width:${Math.max(6, Math.round((r.req / topReq) * 100))}%"></i></span>
          <span class="c num">${r.req}</span>
          <span class="t">${rmAgo(r.last)}</span>
        </div>`).join('') : '<div class="rm-empty-sm">今天还没有人来</div>'}
      </div>
      <div>
        <div class="rm-sub">热门路径</div>
        ${paths.length ? paths.map((r, i) => `<div class="rm-rank">
          <span class="n">${i + 1}</span>
          <span class="name mono">${esc(r.k)}</span>
          <span class="c num">${r.v}</span>
        </div>`).join('') : '<div class="rm-empty-sm">今天没有别的路径被访问</div>'}
      </div>
    </div>
  </div></div>`;
}

function rmProxyTable(list) {
  if (!list.length) {
    return '<div class="rm-empty-sm">没有扫到转发规则：网关 conf.d 里没有 location + proxy_pass</div>';
  }
  const shown = list.slice(0, 12);
  const more = list.length > shown.length
    ? `<div class="rm-empty-sm">还有 ${list.length - shown.length} 条没列出来（都是 fnOS 自带服务）</div>` : '';
  return `<table class="tb rm-tb"><thead><tr><th>对外路径</th><th>转到</th><th>协议</th><th>来源文件</th></tr></thead><tbody>
    ${shown.map((r) => `<tr><td class="mono">${esc(r.loc)}</td>
      <td class="mono tiny">${esc(r.upstream)}</td>
      <td><span class="chip ${r.proto === 'HTTPS' ? 'ok' : 'plain'}">${esc(r.proto)}</span></td>
      <td class="tiny muted">${esc(r.source)} · ${esc(r.file)}</td></tr>`).join('')}
  </tbody></table>${more}`;
}

function rmCertTable(certs) {
  if (!certs.length) return '<div class="rm-empty-sm">还没有证书。fnOS 的证书放在 /usr/trim/var/trim_connect/ssls 下，从「设置 → 安全性 → 证书」上传后这里会自动出现。</div>';
  return `<table class="tb rm-tb"><thead><tr><th>域名</th><th>管哪些</th><th>签发</th><th class="num">到期</th><th>状态</th></tr></thead><tbody>
    ${certs.map((c) => `<tr>
      <td class="mono">${esc(c.domain)}</td>
      <td class="tiny muted">${esc(c.scope)}</td>
      <td class="tiny">${esc(c.vendor)}</td>
      <td class="num"><span class="chip ${c.level}">${c.days < 0 ? '已过期' : c.days + ' 天'}</span></td>
      <td><span class="rm-dot ${c.used ? 'ok' : 'info'}"></span><span class="tiny">${esc(c.state)}</span>
        <div class="tiny muted">${esc(c.sub)}</div></td></tr>`).join('')}
  </tbody></table>`;
}

/* ---------------- 访问总览 ---------------- */

PAGES.remote = async (view) => {
  const page = 'remote';
  view.innerHTML = pageHead('访问总览', '从外面怎么进来：公网 IP、域名、证书、反向代理、穿透', '') +
    `<div class="panel" style="border-radius:0 0 8px 8px;border-top:none"><div class="panel-body" id="rmBody">
      <div class="empty">正在读网关与访问日志…</div></div></div>`;
  const d = await rmLoad();
  if (!rmGuard(page)) return;
  const box = $('#rmBody');
  if (!box) return;
  const gw = d.gateway || {};
  const wan = d.wan || { ifaces: [] };
  box.innerHTML = `
    <div class="rm-sumbar">
      <i class="rm-live"></i>
      <div class="grow"><b>${esc(d.summary)}</b>
        <span class="tiny muted" style="margin-left:8px">网关 ${gw.http} / ${gw.https}${gw.force_https ? ' · 强制 HTTPS' : ''}</span></div>
      <span class="tiny muted">同步于 ${new Date().toLocaleTimeString('zh-CN', { hour12: false })}</span>
      <button class="btn btn-sm" data-act="rm-refresh">刷新</button>
    </div>
    ${(d.todos || []).length ? `<div class="rm-todo">
      <span class="tiny">${d.todos.length} 件事待处理：</span>
      ${d.todos.map((t) => `<a data-act="nav" data-page="${esc(t.go)}">${esc(t.t)}</a>`).join('')}
    </div>` : ''}
    <div class="rm-doors">${(d.doors || []).map(rmDoor).join('')}</div>

    <div class="panel" style="margin-top:12px"><div class="panel-body">
      <div class="row between" style="margin-bottom:4px"><b style="font-size:14px">公网地址 · 网卡</b>
        <span class="tiny muted">IPv4 走多源探测，IPv6 取网卡全局地址</span></div>
      <div class="rm-ln"><span class="k">公网 IPv4</span>
        ${wan.v4 ? `<span class="mono v">${esc(wan.v4)}</span>
          <span class="rm-st2">${wan.on_iface ? '就在网卡上' : '路由器后面（NAT）'}</span>
          <span class="tiny muted">${wan.v4_at ? rmAgo(wan.v4_at) + '探测' : ''}</span>`
      : '<span class="v mute">没探到</span>'}
      </div>
      <div class="rm-ln"><span class="k">公网 IPv6</span>
        ${wan.v6 ? `<span class="mono v">${esc(wan.v6)}</span>` : '<span class="v mute">没有（运营商没给 / 没开）</span>'}</div>
      ${(wan.ifaces || []).map((i) => `<div class="rm-ln">
        <span class="k">${esc(i.name)}</span>
        <span class="mono v">${esc(i.v4 || '没有 IPv4')}</span>
        ${i.v6 ? `<span class="mono tiny muted">${esc(i.v6)}</span>` : ''}
        <span class="rm-st2">${i.up ? '通' : '没插好'}</span>
        ${i.primary ? '<span class="rm-tag">公网就在这</span>' : ''}
      </div>`).join('')}
    </div></div>

    ${rmTraffic(d.traffic || { hours: [], codes: [], top_ips: [], top_paths: [] })}

    <div class="panel" style="margin-top:12px"><div class="panel-body">
      <div class="row between" style="margin-bottom:10px"><b style="font-size:14px">反向代理</b>
        <span class="tiny muted">${(d.proxy || {}).engine || ''} · ${((d.proxy || {}).rules || []).length} 条转发</span></div>
      ${rmProxyTable((d.proxy || {}).rules || [])}
    </div></div>

    <div class="panel" style="margin-top:12px"><div class="panel-body">
      <div class="row between" style="margin-bottom:10px"><b style="font-size:14px">证书</b>
        <span class="tiny muted">${(d.certs || []).length} 张 · 由 fnOS 网关管理</span></div>
      ${rmCertTable(d.certs || [])}
      <div class="rm-kv">
        <div><span>网关 HTTP</span><b>${gw.http}</b></div>
        <div><span>网关 HTTPS</span><b>${gw.https}</b></div>
        <div><span>强制 HTTPS</span><b class="${gw.force_https ? '' : 'warn'}">${gw.force_https ? '已开启' : '没开'}</b></div>
        <div><span>HTTP 跳转</span><b>${gw.redirect ? '开启' : '关闭'}</b></div>
        <div><span>主机名</span><b>${esc(d.hostname || '—')}</b></div>
      </div>
    </div></div>`;
  if (!wan.v4) rmRetryWan(page);
};

/* ---------------- 公网直连 ---------------- */
/* 结构照牛管家「有公网」页：三个页签就是三步（1 域名解析 / 2 证书 / 3 反向代理），
   页签右侧统一一个「问 AI」。数据全部来自 /api/remote/overview，只读展示，
   写操作（申请证书、加解析、加反代）在弹窗里指路到飞牛自己的设置，不在面板里假装能改。 */

const RC = { d: null, tab: '', seg: 'all', open: '', more: false, busy: '' };

function rcPickTab() {
  const q = new URLSearchParams(location.hash.split('?')[1] || '').get('tab');
  if (q === 'ddns' || q === 'cert' || q === 'proxy') RC.tab = q;
  else if (S.certTab === 'ddns' || S.certTab === 'cert' || S.certTab === 'proxy') RC.tab = S.certTab;
  else RC.tab = 'ddns';
  S.certTab = RC.tab;
}

function rcSeg(el) {
  history.replaceState(null, '', '#/cert?tab=' + RC.tab);
  document.querySelectorAll('.rc-tabs .tab').forEach((x) => x.classList.toggle('active', x.dataset.tab === RC.tab));
  if (el) el.scrollIntoView({ block: 'nearest', inline: 'center' });
}

PAGES.cert = async (view) => {
  const page = 'cert';
  rcPickTab();
  view.innerHTML = pageHead('公网直连', '域名 → 证书 → 反向代理，三步从外网访问', '') +
    `<div class="panel rc-panel">
      <div class="rc-tabs">
        <div class="tabs">
          ${[['ddns', '1', '域名解析 · DDNS'], ['cert', '2', '证书管理'], ['proxy', '3', '反向代理']].map(([k, n, t]) =>
      `<div class="tab${RC.tab === k ? ' active' : ''}" data-act="rc-tab" data-tab="${k}"><span class="rc-step">${n}</span>${t}</div>`).join('')}
        </div>
        <div class="rc-tabs-acts">
          <button class="sf-btn" data-act="rc-ai" title="问 AI：已把这一页的数据一起带上">${ico('spark', 13)}<span class="rc-ai-lbl">问 AI</span></button>
        </div>
      </div>
      <div class="rc-body" id="rcBody"><div class="empty">正在读网关配置…</div></div>
    </div>`;
  const d = await rmLoad();
  if (!rmGuard(page)) return;
  RC.d = d;
  RC.open = '';
  RC.more = false;
  rcPaint();
};

function rcPaint() {
  const box = $('#rcBody');
  if (!box || !RC.d) return;
  document.querySelectorAll('.rc-tabs .tab').forEach((x) => x.classList.toggle('active', x.dataset.tab === RC.tab));
  box.innerHTML = RC.tab === 'ddns' ? rcDDNS(RC.d) : RC.tab === 'cert' ? rcCerts(RC.d) : rcProxyTab(RC.d);
}

/* ---- 页签 1：域名解析 ---- */

function rcDDNS(d) {
  const w = d.wan || {};
  const recs = d.ddns_records || [];
  const tool = (d.tools || []).find((t) => t.key === 'ddns') || {};
  const connect = recs.filter((r) => r.kind === 'connect');
  const own = recs.filter((r) => r.kind !== 'connect');

  let bannerCls = 'warn', bannerT = '', bannerS = '';
  if (!w.v4) {
    bannerT = '还没探到公网 IPv4';
    bannerS = '本机可能没有 IPv4 出口，或者外网查询被拦。没有公网地址时，下面的域名帮不上忙，走「内网穿透」。';
  } else if (!recs.length) {
    bannerT = '没有任何域名指向这台机器';
    bannerS = '公网 IP 会变，地址记不住；给它绑一个域名（或打开飞牛 Connect），外面才有一个固定入口。';
  } else if (!own.length) {
    bannerT = '只有飞牛 Connect 的中转域名';
    bannerS = '开箱可用、地址固定，但流量走飞牛中转。要真正走公网直连，得有自己的域名 + DDNS（下面第 2 步）。';
  } else {
    bannerCls = 'ok';
    bannerT = 'DDNS 在托管 ' + own.length + ' 个域名';
    bannerS = '公网 IP 变了，域名会跟着改；外面始终用同一个地址进来。';
  }

  const rows = recs.map((r) => {
    const chip = r.status === '已托管' ? 'chip ok' : r.status === '中转' ? 'chip plain' : 'chip warn';
    return `<tr>
      <td><span class="mono rc-dm-t">${esc(r.domain)}</span></td>
      <td class="tiny">${esc(r.provider)}</td>
      <td class="mono tiny">${esc(r.target || '—')}</td>
      <td><span class="${chip}">${esc(r.status)}</span></td>
      <td class="rc-ops"><button class="rc-op" title="复制域名" data-act="rc-copy" data-copy="${esc(r.domain)}">${ico('copy', 14)}</button></td>
    </tr>`;
  }).join('');

  return `
    <div class="rc-head">
      <div class="rc-head-l">
        <div class="rc-title">${ico('globe', 15)}域名解析</div>
        <div class="rc-sub">${recs.length ? recs.length + ' 个域名 · ' + connect.length + ' 个飞牛中转 / ' + own.length + ' 个自有域名' : '还没有配置域名'}</div>
      </div>
      <div class="rc-acts">
        <button class="sf-btn" data-act="rc-ip">${ico('refresh', 13)}立即探测</button>
        <button class="sf-btn primary" data-act="rc-ddns-add">${ico('plus', 13)}添加域名</button>
      </div>
    </div>

    <div class="rc-iprow">
      <span class="rc-k">公网 IP</span>
      <span class="rc-ip mono">${w.v4 ? esc(w.v4) : '还没探到'}</span>
      ${w.v4 ? `<button class="rc-op" data-act="rc-copy" data-copy="${esc(w.v4)}" title="复制 IPv4">${ico('copy', 14)}</button>` : ''}
      ${w.v6 ? `<span class="rc-ip6 mono" title="IPv6">${esc(w.v6)}</span>` : ''}
      <span class="rc-hint">${w.v4_at ? rmAgo(w.v4_at) + '探测到' : '后台正在探测'} · 每 10 分钟自动重探</span>
    </div>

    <div class="rm-banner ${bannerCls} rc-banner">
      <span class="rm-bico">${ico(bannerCls === 'ok' ? 'check' : 'alert', 14)}</span>
      <div class="grow"><b>${esc(bannerT)}</b><div class="tiny">${esc(bannerS)}</div></div>
    </div>

    ${recs.length ? `<div class="rc-tblwrap"><table class="tb rc-tb">
      <colgroup><col style="width:36%"><col style="width:18%"><col style="width:24%"><col style="width:14%"><col style="width:8%"></colgroup>
      <thead><tr><th>域名</th><th>服务商</th><th>指向</th><th>状态</th><th class="rc-th-ops"></th></tr></thead>
      <tbody>${rows}</tbody>
    </table></div>` : `<div class="rc-empty">还没有域名。飞牛自带 Connect 域名的话，打开「桌面 → 设置 → 远程访问」启用后会出现在这里。</div>`}

    <div class="rc-two">
      <div class="rc-box">
        <div class="rc-box-h">${ico('link', 14)}自有域名怎么接</div>
        <ol class="rc-steps">
          <li>域名 A 记录指向 <b class="mono">${esc(w.v4 || '当前公网 IP')}</b></li>
          <li>装 DDNS 客户端（应用中心搜 ddns-go，或按下面的命令跑容器）</li>
          <li>填服务商密钥，勾 IPv4，域名填你自己的</li>
          <li>刷新间隔 5 分钟；IP 变了它自动改记录</li>
        </ol>
        <div class="rc-code">docker run -d --name ddns-go --net=host --restart=always \\
  -v /vol1/@appdata/ddns-go:/root jeessy/ddns-go -f 300</div>
        <div class="rc-box-f">面板默认在 :9876，配完记得改密码。${
    tool.installed ? ` 当前：${esc(tool.detail)}` : ' 本机还没装 ddns-go。'}</div>
      </div>
      <div class="rc-box">
        <div class="rc-box-h">${ico('info', 14)}面板管到哪一步</div>
        <ul class="rc-plain">
          <li><b>只读展示</b>：域名、证书、转发规则都是读飞牛网关的真实配置，DNS 密钥不进面板。</li>
          <li><b>飞牛 Connect</b> 属于中转，不用自己的域名也能用，但带宽和稳定性受飞牛服务影响。</li>
          <li><b>要直连</b>：自有域名 + DDNS + 证书 + 路由器端口映射（80/443 或自定义端口），四样都要。</li>
          <li>运营商封 80/443 时，直连走不通，改用「内网穿透」。</li>
        </ul>
      </div>
    </div>`;
}

/* ---- 页签 2：证书 ---- */

function rcCerts(d) {
  const certs = d.certs || [];
  const cnt = { all: certs.length, ok: 0, warn: 0, bad: 0 };
  certs.forEach((c) => { if (c.level === 'ok') cnt.ok++; else if (c.level === 'warn') cnt.warn++; else cnt.bad++; });
  const segs = [['all', '全部', cnt.all], ['ok', '有效', cnt.ok], ['warn', '临期', cnt.warn], ['bad', '过期', cnt.bad]];
  const list = RC.seg === 'all' ? certs : certs.filter((c) => (RC.seg === 'bad' ? c.level === 'danger' : c.level === RC.seg));
  const used = certs.find((c) => c.used);

  const body = list.map((c) => {
    const open = RC.open === c.domain;
    const st = c.days < 0 ? ['danger', '已过期'] : c.days < 15 ? ['warn', '临期'] : ['ok', '有效'];
    const till = c.not_after ? new Date(c.not_after * 1000).toISOString().slice(0, 10) : '—';
    const sans = (c.san || []).filter((x) => x && x !== c.domain);
    return `<tr class="rc-row${open ? ' open' : ''}" data-act="rc-cert-row" data-domain="${esc(c.domain)}">
      <td>
        <div class="rc-dm"><span class="rc-caret">${ico('down', 12)}</span><span class="mono rc-dm-t">${esc(c.domain)}</span>
          ${c.domain.indexOf('*.') === 0 ? '<span class="chip plain">泛解析</span>' : ''}
          ${c.used ? '<span class="chip brand">网关在用</span>' : ''}</div>
        <div class="rc-s">${esc(c.vendor || '—')}${sans.length ? ' · 另含 ' + sans.length + ' 个域名' : ''}</div>
      </td>
      <td><span class="chip ${st[0]}">${st[1]}</span></td>
      <td class="num">${c.days < 0 ? '<span class="chip danger">已过期</span>' : `<b>${c.days}</b> 天<div class="rc-s">到 ${till}</div>`}</td>
      <td class="tiny">${c.used ? '网关 HTTPS' : '备用'}</td>
      <td class="rc-ops">
        <button class="rc-op" title="导出证书（含私钥）" data-act="rc-cert-export" data-domain="${esc(c.domain)}">${ico('download', 14)}</button>
        <button class="rc-op" title="复制证书路径" data-act="rc-copy" data-copy="${esc(c.path || '')}">${ico('copy', 14)}</button>
      </td>
    </tr>
    ${open ? `<tr class="rc-subrow"><td colspan="5"><div class="rc-detail">
      <div class="rc-kv2"><span>管哪些域名</span><div class="mono">${esc([c.domain].concat(sans).join('  '))}</div></div>
      <div class="rc-kv2"><span>签发方</span><div>${esc(c.issuer || '—')}</div></div>
      <div class="rc-kv2"><span>有效期</span><div>${till}${c.days >= 0 ? '（还剩 ' + c.days + ' 天）' : '（已过期）'}</div></div>
      <div class="rc-kv2"><span>来源</span><div>${esc(c.vendor || '—')}</div></div>
      <div class="rc-kv2"><span>被谁用</span><div>${c.used ? '飞牛网关 HTTPS 正在用这张' : '没有绑定到网关，只在证书列表里'}</div></div>
      <div class="rc-kv2"><span>证书文件</span><div class="mono tiny">${esc(c.path || '—')}</div></div>
      <div class="rc-kv2"><span>换证书</span><div>桌面 → 设置 → 安全性 → 证书 → 添加（支持 Let's Encrypt 申请或上传），选好域名后勾「用作网关证书」。面板不代签，也不用在这里存 DNS 密钥。</div></div>
    </div></td></tr>` : ''}`;
  }).join('');

  return `
    <div class="rc-head">
      <div class="rc-head-l">
        <div class="rc-title">${ico('key', 15)}证书</div>
        <div class="rc-sub">${certs.length ? certs.length + ' 张证书' + (used ? ' · 网关在用 ' + esc(used.domain) : ' · 没有绑定到网关') : '还没有证书，只能用 HTTP'}</div>
        ${certs.length ? `<div class="tabs rc-segs">${segs.map(([k, n, c]) =>
    `<div class="tab${RC.seg === k ? ' active' : ''}" data-act="rc-cert-seg" data-seg="${k}">${n}${c ? ' ' + c : ''}</div>`).join('')}</div>` : ''}
      </div>
      <div class="rc-acts">
        <button class="sf-act" data-act="rc-cert-import">${ico('upload', 13)}导入证书</button>
        <button class="sf-btn primary" data-act="rc-cert-apply">${ico('plus', 13)}申请证书</button>
      </div>
    </div>

    ${list.length ? `<div class="rc-tblwrap"><table class="tb rc-tb rc-cert-tb">
      <colgroup><col style="width:36%"><col style="width:12%"><col style="width:16%"><col style="width:28%"><col style="width:8%"></colgroup>
      <thead><tr><th>域名</th><th>状态</th><th class="num">有效期</th><th>用在哪</th><th class="rc-th-ops"></th></tr></thead>
      <tbody>${body}</tbody>
    </table></div>` : `<div class="rc-empty">${certs.length ? '「' + (segs.find((s) => s[0] === RC.seg) || [])[1] + '」里没有证书' : '还没有证书。没有证书只能用 HTTP，登录密码是明文传的。'}
      <div class="rc-empty-a"><button class="sf-btn primary" data-act="rc-cert-apply">${ico('plus', 13)}申请证书</button>
      <button class="sf-act" data-act="rc-cert-import">导入已有证书</button></div></div>`}

    <div class="rc-box rc-box-wide">
      <div class="rc-box-h">${ico('info', 14)}为什么证书总在到期前才想起来</div>
      <ul class="rc-plain">
        <li>飞牛 Connect 的域名签的是 90 天短期证书，到期前 30 天自动续；自有域名要看你在证书页有没有开自动续期。</li>
        <li>这张表读的是网关的证书清单（<span class="mono">/usr/trim/etc/network_cert_all.conf</span>），换完证书刷新本页就更新。</li>
        <li>${(d.gateway || {}).force_https ? '网关已经强制 HTTPS，密码不会走明文。' : '网关还没强制 HTTPS：没开的话，浏览器可能用 http 打开，密码是明文——去「桌面 → 设置 → 安全性」把它打开。'}</li>
      </ul>
    </div>`;
}

/* ---- 页签 3：反向代理 ---- */

function rcProxyTab(d) {
  const p = d.proxy || {};
  const all = p.rules || [];
  const rules = RC.more ? all : all.slice(0, 12);
  const gw = d.gateway || {};
  const rows = rules.map((r) => {
    const key = 'p:' + r.file + ':' + r.loc;
    const open = RC.open === key;
    return `<tr class="rc-row${open ? ' open' : ''}" data-act="rc-proxy-row" data-key="${esc(key)}">
      <td><div class="rc-dm"><span class="rc-caret">${ico('down', 12)}</span><span class="mono rc-dm-t">${esc(r.loc)}</span></div>
        <div class="rc-s">${esc(r.file)}</div></td>
      <td class="mono tiny">${esc(r.upstream)}</td>
      <td><span class="chip ${r.proto === 'HTTPS' ? 'ok' : 'plain'}">${esc(r.proto)}</span></td>
      <td class="tiny">${esc(r.source)}</td>
      <td class="rc-ops"><button class="rc-op" title="复制目标地址" data-act="rc-copy" data-copy="${esc(r.upstream)}">${ico('copy', 14)}</button></td>
    </tr>
    ${open ? `<tr class="rc-subrow"><td colspan="5"><div class="rc-detail">
      <div class="rc-kv2"><span>来源文件</span><div class="mono tiny">/usr/trim/nginx/conf/conf.d/${esc(r.file)}</div></div>
      <div class="rc-kv2 rc-kv2-col"><span>配置片段</span><pre class="rc-snippet">${esc(r.snippet || ('location ' + r.loc + ' {\n    proxy_pass ' + r.upstream + ';\n}'))}</pre></div>
    </div></td></tr>` : ''}`;
  }).join('');

  return `
    <div class="rc-head">
      <div class="rc-head-l">
        <div class="rc-title">${ico('layers', 15)}反向代理</div>
        <div class="rc-sub">${all.length} 条路径转发 · ${esc(p.engine || 'nginx（fnOS 网关）')}${p.running ? ' · 网关在跑' : ' · 网关没在跑'}</div>
      </div>
      <div class="rc-acts">
        <button class="sf-btn" data-act="rc-refresh">${ico('refresh', 13)}重新读取</button>
      </div>
    </div>

    ${rules.length ? `<div class="rc-tblwrap"><table class="tb rc-tb">
      <colgroup><col style="width:29%"><col style="width:33%"><col style="width:10%"><col style="width:20%"><col style="width:8%"></colgroup>
      <thead><tr><th>对外路径</th><th>转到</th><th>协议</th><th>来源</th><th class="rc-th-ops"></th></tr></thead>
      <tbody>${rows}</tbody>
    </table></div>${all.length > 12 ? `<button class="rc-more" data-act="rc-proxy-more">${RC.more ? '收起' : `展开全部 ${all.length} 条转发`}${ico(RC.more ? 'up' : 'down', 12)}</button>` : ''}` : `<div class="rc-empty">网关 conf.d 里没有扫到 location + proxy_pass。</div>`}

    <div class="rc-two">
      <div class="rc-box">
        <div class="rc-box-h">${ico('plus', 14)}自己的服务怎么对外</div>
        <ol class="rc-steps">
          <li>桌面 → 设置 → 远程访问 → <b>反向代理</b> → 新增</li>
          <li>域名填解析到这台机器的那个，目标填 <span class="mono">http://127.0.0.1:端口</span></li>
          <li>到「证书管理」页签确认这个域名有证书，并勾了「用作网关证书」</li>
          <li>路由器把 <span class="mono">${gw.http}/${gw.https}</span> 映射到本机，外面就能打开</li>
        </ol>
      </div>
      <div class="rc-box">
        <div class="rc-box-h">${ico('info', 14)}这张表里为什么都是内置服务</div>
        <ul class="rc-plain">
          <li>列出来的是飞牛网关自带的 location 转发（应用中心、影视、Docker 面板、下载等），不是你手写的规则。</li>
          <li>面板只读，不去改 nginx 配置——改坏了整个桌面都进不去。</li>
          <li>要停用某条内置转发，用飞牛自己的设置；面板不越权删配置。</li>
        </ul>
      </div>
    </div>`;
}

/* ---------------- 内网穿透 ---------------- */

const RT = { d: null, tab: 'frp', err: '', busy: false };

async function rtLoad() {
  RT.err = '';
  try {
    RT.d = await api('/api/remote/tunnels');
  } catch (e) {
    RT.err = e.message;
  }
  if (document.querySelector('#view').dataset.page !== 'proxy') return;
  rtPaint();
}

PAGES.proxy = async (view) => {
  const q = new URLSearchParams(location.hash.split('?')[1] || '').get('tab');
  if (q === 'frp' || q === 'cloudflared') RT.tab = q;
  view.innerHTML = pageHead('内网穿透', '没有公网 IP 时，用隧道把服务带出去', '') +
    `<div class="panel rc-panel">
      <div class="rc-tabs">
        <div class="tabs">
          <div class="tab${RT.tab === 'frp' ? ' active' : ''}" data-act="rt-tab" data-tab="frp">${ico('tunnel', 14)}<span>FRP 内网穿透</span></div>
          <div class="tab${RT.tab === 'cloudflared' ? ' active' : ''}" data-act="rt-tab" data-tab="cloudflared">${ico('globe', 14)}<span>Cloudflared 穿透</span></div>
        </div>
        <div class="rc-tabs-acts">
          <button class="sf-btn" data-act="rt-refresh">${ico('refresh', 13)}刷新</button>
          <button class="sf-btn" data-act="rt-ai" title="问 AI：已把这一页的数据一起带上">${ico('spark', 13)}<span class="rc-ai-lbl">问 AI</span></button>
        </div>
      </div>
      <div class="rc-body" id="rtBody"><div class="empty">正在检查穿透组件…</div></div>
    </div>`;
  await rtLoad();
};

function rtPaint() {
  const box = $('#rtBody');
  if (!box) return;
  document.querySelectorAll('.rc-tabs .tab').forEach((x) => x.classList.toggle('active', x.dataset.tab === RT.tab));
  if (RT.err) {
    box.innerHTML = `<div class="rm-errbar"><span class="rm-errbar-t">读不到穿透配置：${esc(RT.err)}</span>
      <button class="sf-act" data-act="rt-refresh">重试</button></div>`;
    return;
  }
  const t = RT.d && RT.d[RT.tab];
  if (!t) { box.innerHTML = '<div class="empty">没有数据</div>'; return; }
  box.innerHTML = rtTool(t);
}

function rtTool(t) {
  const isFrp = t.key === 'frp';
  const state = t.running ? ['ok', '运行中'] : t.state === 'failed' ? ['danger', '启动失败'] : t.installed ? ['warn', '已装未跑'] : ['plain', '未安装'];
  const rel = isFrp ? 'https://github.com/fatedier/frp/releases' : 'https://github.com/cloudflare/cloudflared/releases';

  const install = t.installed
    ? `<div class="rc-install is-ok"><span class="rc-install-i">${ico('check', 15)}</span>
        <div class="grow"><b>${esc(t.bin || t.cmd)} 已就绪</b>
          <div class="rc-s">${esc(t.bin || '')}${t.version ? ' · ' + esc(t.version) : ''}${t.unit ? ' · systemd 单元 ' + esc(t.unit) : ' · 没有 systemd 单元'}</div></div>
        <button class="sf-act" data-act="rc-copy" data-copy="${esc(t.bin || t.cmd)}">${ico('copy', 13)}复制路径</button></div>`
    : `<div class="rc-install is-miss"><span class="rc-install-i">${ico('alert', 15)}</span>
        <div class="grow"><b>还没装 ${esc(t.cmd)}</b>
          <div class="rc-s">下载对应架构的二进制放进 PATH，再写一份 systemd 单元让它开机自启；也可以直接用 Docker 跑。</div></div>
        <a class="sf-btn" href="${rel}" target="_blank" rel="noopener">${ico('external', 13)}发布页</a>
        <button class="sf-btn primary" data-act="rt-how" data-tool="${t.key}">怎么装</button></div>`;

  const kv = isFrp
    ? `${t.server_addr ? `<div><span>服务端</span><b class="mono">${esc(t.server_addr)}:${t.server_port || 7000}</b></div>` : '<div><span>服务端</span><b class="muted">还没填</b></div>'}
       <div><span>Token</span><b>${t.token_set ? '已设置（不显示明文）' : '没设置'}</b></div>
       ${t.user ? `<div><span>用户名</span><b class="mono">${esc(t.user)}</b></div>` : ''}
       <div><span>配置文件</span><b class="mono tiny">${esc(t.config)}${t.config_exists ? '' : '（没有这个文件）'}</b></div>`
    : `<div><span>模式</span><b>${t.mode === 'token' ? 'Token（地址固定）' : t.mode === 'quick' ? '快速（临时地址）' : '还没配置'}</b></div>
       ${t.tunnel_id ? `<div><span>隧道 ID</span><b class="mono tiny">${esc(t.tunnel_id)}</b></div>` : ''}
       <div><span>配置文件</span><b class="mono tiny">${esc(t.config)}${t.config_exists ? '' : '（没有这个文件）'}</b></div>`;

  const proxies = (t.proxies || []).length
    ? `<div class="rc-tblwrap"><table class="tb rc-tb">
        <colgroup><col style="width:24%"><col style="width:12%"><col style="width:14%"><col style="width:4%"><col style="width:30%"><col style="width:16%"></colgroup>
        <thead><tr><th>名字</th><th>类型</th><th class="num">本地端口</th><th></th><th class="num">VPS 端口 / 域名</th><th>状态</th></tr></thead>
        <tbody>${t.proxies.map((p) => `<tr>
          <td>${esc(p.name || '（自动命名）')}</td>
          <td><span class="chip plain">${esc(p.type || 'tcp')}</span></td>
          <td class="num mono">${p.local_port || '—'}</td>
          <td class="rc-arrow">→</td>
          <td class="num mono">${esc(p.domains || (p.remote_port ? String(p.remote_port) : '—'))}</td>
          <td>${p.enabled ? '<span class="chip ok">启用</span>' : '<span class="chip plain">停用</span>'}</td>
        </tr>`).join('')}</tbody></table></div>`
    : `<div class="rc-empty">还没有配映射。在 <span class="mono">${esc(t.config)}</span> 里加一段 <span class="mono">[[proxies]]</span>，保存后重启 ${esc(t.cmd)}。</div>`;

  const hosts = (t.hosts || []);
  const addrBlock = t.mode === 'token'
    ? (hosts.length
      ? `<div class="rc-quick">${hosts.map((h) => `<div class="rc-quick-i">
          <a class="mono" href="https://${esc(h)}" target="_blank" rel="noopener">https://${esc(h)}</a>
          <button class="rc-op" data-act="rc-copy" data-copy="https://${esc(h)}" title="复制">${ico('copy', 14)}</button></div>`).join('')}
          <div class="rc-s">来自配置文件的 ingress；外面访问这个地址就进到对应的本地服务。</div></div>`
      : `<div class="rc-empty">Token 模式的对外地址在 Cloudflare 那条隧道的「路由」里配，配置文件里没读到 hostname。</div>`)
    : ((t.quick_urls || []).length
      ? `<div class="rc-quick">${t.quick_urls.map((u) => `<div class="rc-quick-i">
          <a class="mono" href="${esc(u)}" target="_blank" rel="noopener">${esc(u)}</a>
          <button class="rc-op" data-act="rc-copy" data-copy="${esc(u)}" title="复制">${ico('copy', 14)}</button></div>`).join('')}
          <div class="rc-s">快速模式的地址每次重启都会变；要固定地址用 Token 模式。</div></div>`
      : `<div class="rc-empty">没有读到 <span class="mono">trycloudflare.com</span> 地址。快速模式启动后日志里会出现一条，复制出去就能用。</div>`);

  const logs = (t.logs || []).length
    ? `<pre class="rc-log">${esc(t.logs.join('\n'))}</pre>`
    : `<div class="rc-empty">${esc(t.log_err || (t.unit ? '还没有日志：服务启动后这里会显示它说了什么。' : '没有 systemd 单元，读不到日志。'))}</div>`;

  return `
    <div class="rc-head">
      <div class="rc-head-l">
        <div class="rc-title">${ico(isFrp ? 'tunnel' : 'globe', 15)}${esc(t.name)}<span class="chip ${state[0]}">${state[1]}</span>
          ${t.since ? `<span class="rc-sub-inline">${rmAgo(t.since)}启动</span>` : ''}</div>
        <div class="rc-sub">${esc(t.note)}</div>
      </div>

    </div>

    ${install}

    <div class="rc-sec">
      <div class="rc-sec-h"><b>${isFrp ? '服务端' : '隧道'}</b><span>${isFrp ? '你那台有公网 IP 的 VPS 上的 frps' : 'Cloudflare 那边的隧道'}</span></div>
      <div class="rc-kvlist">${kv}</div>
    </div>

    <div class="rc-sec">
      <div class="rc-sec-h"><b>${isFrp ? '要映射出去的服务' : (t.mode === 'token' ? '对外地址' : '临时地址')}</b>
        <span>${isFrp ? '本地端口 → VPS 端口' : (t.mode === 'token' ? 'Cloudflare 隧道里配的域名' : '快速模式给的 trycloudflare 地址')}</span></div>
      ${isFrp ? proxies : addrBlock}
    </div>

    <div class="rc-sec">
      <div class="rc-sec-h"><b>日志</b><span>最后 ${(t.logs || []).length} 行${t.unit ? ' · ' + esc(t.unit) : ''}</span>
        <button class="sf-act" data-act="rt-refresh">${ico('refresh', 13)}刷新</button></div>
      ${logs}
    </div>

    <div class="rc-foot-note">面板只读：改配置请编辑 <span class="mono">${esc(t.config)}</span>，存盘后执行
      <span class="mono">systemctl restart ${esc(t.unit || t.cmd)}</span> 生效。面板不动系统文件，也不代你启动服务。
    </div>`;
}

/* ---------------- 弹窗与动作 ---------------- */

function rcDialog(title, body, foot) {
  const root = $('#modalRoot');
  if (!root) return;
  root.innerHTML = `<div class="mask"><div class="modal">
    <div class="modal-h">${esc(title)}</div>
    <div class="modal-b">${body}</div>
    <div class="modal-f">${foot || '<button class="btn" data-act="rc-dlg-close">关闭</button>'}</div>
  </div></div>`;
  root.querySelector('.mask').addEventListener('click', (e) => {
    if (e.target.classList.contains('mask')) root.innerHTML = '';
  });
}

const RC_AI_CTX = () => {
  const d = RC.d || {};
  const L = [];
  const w = d.wan || {};
  L.push('公网 IPv4：' + (w.v4 || '没探到'));
  (d.ddns_records || []).forEach((r) => L.push('域名 ' + r.domain + '（' + r.provider + '，' + r.status + '）'));
  (d.certs || []).slice(0, 6).forEach((c) => L.push('证书 ' + c.domain + '：剩 ' + c.days + ' 天，' + (c.used ? '网关在用' : '备用')));
  const rules = ((d.proxy || {}).rules || []);
  L.push('网关转发规则 ' + rules.length + ' 条');
  const gw = d.gateway || {};
  L.push('网关端口 HTTP ' + gw.http + ' / HTTPS ' + gw.https + '，强制 HTTPS：' + (gw.force_https ? '开' : '关'));
  return L.join('\n');
};

document.addEventListener('click', async (e) => {
  const t = e.target.closest('[data-act]');
  if (!t) return;
  const act = t.dataset.act;
  if (act.indexOf('rc-') !== 0 && act.indexOf('rt-') !== 0) return;

  if (act === 'rc-tab') {
    RC.tab = t.dataset.tab;
    S.certTab = RC.tab;
    rcSeg(t);
    rcPaint();
    return;
  }
  if (act === 'rc-cert-seg') {
    RC.seg = t.dataset.seg;
    RC.open = '';
    rcPaint();
    return;
  }
  if (act === 'rc-refresh') {
    RM = null;
    const d = await rmLoad(true);
    RC.d = d;
    rcPaint();
    toast('已重新读取网关配置');
    return;
  }
  if (act === 'rc-copy') {
    const txt = t.dataset.copy || '';
    if (!txt) return;
    const okCopy = await abCopy(txt);
    toast(okCopy ? '已复制' : '复制失败，请手动选中');
    return;
  }
  if (act === 'rc-ip') {
    const btn = $('#rcIpBtn') || t;
    btn.disabled = true;
    const old = btn.textContent;
    btn.textContent = '探测中…';
    try {
      const r = await api('/api/remote/ip/refresh', { method: 'POST' });
      if (RC.d) {
        RC.d.wan = RC.d.wan || {};
        RC.d.wan.v4 = r.v4 || RC.d.wan.v4;
        RC.d.wan.v4_at = r.at || RC.d.wan.v4_at;
      }
      rcPaint();
      toast(r.v4 ? '公网 IPv4：' + r.v4 : '这次没探到公网 IP，可能外网不通');
    } catch (err) {
      toast('探测失败：' + err.message);
      btn.disabled = false;
      btn.textContent = old;
    }
    return;
  }
  if (act === 'rc-cert-row') {
    const k = t.dataset.domain;
    RC.open = RC.open === k ? '' : k;
    rcPaint();
    return;
  }
  if (act === 'rc-proxy-more') {
    RC.more = !RC.more;
    rcPaint();
    return;
  }
  if (act === 'rc-proxy-row') {
    const k = t.dataset.key;
    RC.open = RC.open === k ? '' : k;
    rcPaint();
    return;
  }
  if (act === 'rc-cert-export') {
    const domain = t.dataset.domain;
    const c = ((RC.d || {}).certs || []).find((x) => x.domain === domain) || {};
    rcDialog('导出证书', `
      <div>把 <b class="mono">${esc(domain)}</b> 的证书和私钥合并成一个 <span class="mono">.pem</span> 下载。</div>
      <div class="hint hint-warn" style="margin-top:12px">私钥就在这个文件里，别发群、别放网盘。导完建议直接存进密码管理器或加密盘。</div>
      <div class="rc-dlg-kv">
        <div><span>证书文件</span><b class="mono tiny">${esc(c.path || '—')}</b></div>
        <div><span>签发方</span><b>${esc(c.issuer || '—')}</b></div>
        <div><span>到期</span><b>${c.days != null ? (c.days < 0 ? '已过期' : c.days + ' 天后') : '—'}</b></div>
      </div>`,
      `<a class="btn btn-primary" href="${API_BASE}/api/remote/cert/export?domain=${encodeURIComponent(domain)}" download>${ico('download', 13)}下载 .pem</a>
       <button class="btn" data-act="rc-dlg-close">取消</button>`);
    return;
  }
  if (act === 'rc-cert-apply' || act === 'rc-cert-import') {
    const apply = act === 'rc-cert-apply';
    rcDialog(apply ? '申请证书' : '导入证书', apply ? `
      <div>面板不代签证书，也不在这里存 DNS 密钥。证书在飞牛自己的设置里申请，签完这里会自动出现：</div>
      <ol class="rc-steps rc-steps-sm">
        <li>桌面 → 设置 → 安全性 → 证书 → 添加</li>
        <li>选 <b>Let's Encrypt</b>（域名要解析到这台机器）或上传已有证书</li>
        <li>填域名，验证方式选 DNS 或 HTTP，按提示加记录</li>
        <li>签好后勾「用作网关证书」，回到这一页刷新</li>
      </ol>
      <div class="hint">域名在别家 DNS 托管时，把 NS 指到你在用的服务商，否则验证记录加了也不生效。</div>` : `
      <div>导入走飞牛自己的证书页，导入后这里能读到：</div>
      <ol class="rc-steps rc-steps-sm">
        <li>桌面 → 设置 → 安全性 → 证书 → 添加 → 上传</li>
        <li>证书 PEM 与私钥 PEM 各贴一份（或选文件）</li>
        <li>导入后勾「用作网关证书」</li>
      </ol>
      <div class="hint">导入的证书不能自动续期，到期前记得换。</div>`);
    return;
  }
  if (act === 'rc-ddns-add') {
    rcDialog('添加域名', `
      <div class="rc-dlg-sec"><b>路线一：飞牛 Connect（不用自己的域名）</b>
        <div>桌面 → 设置 → 远程访问 → 打开飞牛 Connect。它给一个 <span class="mono">*.fnos.net</span> 域名，开箱可用，但走飞牛中转。</div></div>
      <div class="rc-dlg-sec"><b>路线二：自己的域名（真直连）</b>
        <ol class="rc-steps rc-steps-sm">
          <li>域名 A 记录指向当前公网 IP</li>
          <li>装 ddns-go（应用中心或 Docker），填服务商密钥</li>
          <li>勾 IPv4，域名填你的，间隔 5 分钟</li>
          <li>回来这页刷新，域名会出现在表里</li>
        </ol></div>
      <div class="hint">面板不接管 DNS 密钥：ddns-go 自己存密钥，面板只读它配好的域名。</div>`);
    return;
  }
  if (act === 'rt-tab') {
    RT.tab = t.dataset.tab;
    history.replaceState(null, '', '#/proxy' + (RT.tab === 'cloudflared' ? '?tab=cloudflared' : ''));
    rtSeg(t);
    rtPaint();
    return;
  }
  if (act === 'rt-refresh') {
    t.disabled = true;
    await rtLoad();
    toast('已刷新');
    return;
  }
  if (act === 'rt-how') {
    const frp = (t.dataset.tool || 'frp') === 'frp';
    rcDialog(frp ? 'FRP 怎么配' : 'Cloudflared 怎么配', frp ? `
      <div class="rc-dlg-sec"><b>① 装 frpc</b>
        <div>到 <a href="https://github.com/fatedier/frp/releases" target="_blank" rel="noopener">frp 发布页</a>下对应架构的包，解压后把 <span class="mono">frpc</span> 放到 <span class="mono">/usr/local/bin/</span>，<span class="mono">chmod +x</span>。</div></div>
      <div class="rc-dlg-sec"><b>② 写 frpc.toml</b>
        <pre class="rc-snippet">serverAddr = "你的 VPS IP"
serverPort = 7000
auth.token = "和 frps.toml 里一致"

[[proxies]]
name = "fnos"
type = "tcp"
localIP = "127.0.0.1"
localPort = 5666
remotePort = 15666</pre></div>
      <div class="rc-dlg-sec"><b>③ 常驻</b>
        <div>写一个 systemd 单元 <span class="mono">frpc.service</span>（ExecStart=/usr/local/bin/frpc -c /etc/frp/frpc.toml），
        <span class="mono">systemctl enable --now frpc</span>。VPS 上先跑 frps，端口和 token 对上。</div></div>
      <div class="hint">只映射要用的端口；别把 5666 管理页和 SSH 直接开到公网。</div>` : `
      <div class="rc-dlg-sec"><b>① 装 cloudflared</b>
        <div>到 <a href="https://github.com/cloudflare/cloudflared/releases" target="_blank" rel="noopener">发布页</a>取对应架构的二进制，放到 <span class="mono">/usr/local/bin/cloudflared</span>。</div></div>
      <div class="rc-dlg-sec"><b>② 快速模式（不要账号）</b>
        <pre class="rc-snippet">cloudflared tunnel --url http://127.0.0.1:5666</pre>
        <div>日志里会出现一条 <span class="mono">https://xxx.trycloudflare.com</span>，重启就换地址。</div></div>
      <div class="rc-dlg-sec"><b>③ Token 模式（地址固定）</b>
        <div>Cloudflare 控制台 → Networking → Tunnels 建隧道，复制 token，写进 systemd 单元：</div>
        <pre class="rc-snippet">cloudflared tunnel run --token 你的token</pre></div>
      <div class="hint">两种模式别同时跑；跑起来后回到这一页刷新，状态和日志都会读到。</div>`);
    return;
  }
  if (act === 'rt-ai') {
    const t = RT.d && RT.d[RT.tab];
    const L = [];
    if (t) {
      L.push(t.name + '：' + (t.running ? '运行中' : t.installed ? '已装未跑' : '未安装'));
      if (t.server_addr) L.push('服务端 ' + t.server_addr + ':' + t.server_port);
      if (t.proxies && t.proxies.length) L.push('映射 ' + t.proxies.length + ' 条');
      if (t.quick_urls && t.quick_urls.length) L.push('临时地址 ' + t.quick_urls.join(' '));
      if (t.logs && t.logs.length) L.push('日志最后几行：' + t.logs.slice(-6).join(' | '));
    }
    aiAskDialog('chat', '内网穿透现状：\n' + (L.join('\n') || '这台机器上没装 frpc / cloudflared'), '问 AI · 内网穿透');
    return;
  }
  if (act === 'rc-ai') {
    const ai = (S.settings && S.settings.ai) || {};
    if (!ai.enabled) { toast('AI 助手没启用，去「软件设置 → AI 助手」打开'); return; }
    aiAskDialog('chat', '公网直连这一页的数据：\n' + RC_AI_CTX(), '问 AI · 公网直连');
    return;
  }
  if (act === 'rc-dlg-close') {
    const root = $('#modalRoot');
    if (root) root.innerHTML = '';
    return;
  }
});

function rtSeg(el) {
  document.querySelectorAll('.rc-tabs .tab').forEach((x) => x.classList.toggle('active', x.dataset.tab === RT.tab));
  if (el) el.scrollIntoView({ block: 'nearest', inline: 'center' });
}

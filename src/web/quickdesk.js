/* 快捷桌面：飞牛桌面上那些「点一下就打开」的图标（容器入口 + 自定义地址）的集中管理
   数据不在本应用的库里，而在飞牛自己的 trim_sac（entry / user_desktop_entry），
   后端 /api/docker/desktop* 负责读写；本页只管「看得见、改得动、加得上」。
   样式前缀 qd-，与参考应用同名页一一对应。 */
'use strict';

/* 首字母方块底色：按名字哈希取固定一组浅色（同一图标每次进来颜色都一样） */
const QD_TINTS = [
  { bg: '#eaf0fd', fg: '#2563eb' },
  { bg: '#e8f6ee', fg: '#14713f' },
  { bg: '#fdf3e6', fg: '#9a5a11' },
  { bg: '#f1eefc', fg: '#6f5ce8' },
  { bg: '#e6f7f8', fg: '#0f7b86' },
  { bg: '#fdeceb', fg: '#a83090' },
  { bg: '#eef0f4', fg: '#4a5361' },
  { bg: '#fdf3e6', fg: '#9a5a11' },
];

const QD_IMG_RE = /\.(png|jpe?g|webp|gif|bmp|ico)$/i;
const QD_ICON_HINT = '要看到桌面上的新图标，请点右上角「重开飞牛桌面」重新打开一次';

/* ---------------- 状态 ---------------- */

function qdBlankForm() {
  return {
    show: false,
    mode: 'container',        // container | custom | edit
    service: '',
    cSearch: '',
    cname: '', cid: '', cimage: '',
    rows: [], portsLoading: false, portsErr: '', existing: [],
    title: '', addr: '', nasIp: '', iconUrl: '', pickErr: '',
    openType: 'url', allUsers: true,
    baseTitle: '',
    iconPick: { kind: 'auto', preview: '', name: '', file: null },
    iconBroken: false, iconLoading: false,
    saving: false, err: '', failed: [],
  };
}

function qdBlankIcon() {
  return {
    show: false, service: '', title: '', url: '', broken: false,
    busy: '', err: '',
    nas: { show: false, path: '/vol1', parent: '/', entries: [], loading: false, err: '' },
  };
}

function qdState() {
  if (!S.qd) {
    S.qd = {
      items: [], strays: [], loading: true, err: '', uid: '', busy: '',
      cls: [], clsAt: 0, clsLoading: false, clsErr: '',
      broken: {},
      form: qdBlankForm(),
      icon: qdBlankIcon(),
    };
  }
  return S.qd;
}

/* ---------------- 地址 / 图标小工具 ---------------- */

function qdHostName() {
  try {
    if (location && location.hostname) return location.hostname;
  } catch (e) { /* 无 location 的极端环境退化成占位 */ }
  return 'nas.local';
}

/* 拼打开地址：协议不认识的一律当 http，端口按协议补默认值 */
function qdBuildUrl(protocol, port, path, host) {
  const proto = protocol === 'https' ? 'https' : 'http';
  let p = Number(port) || 0;
  if (p <= 0) p = proto === 'https' ? 443 : 80;
  let tail = String(path == null ? '/' : path).trim();
  if (!tail) tail = '/';
  if (tail.charAt(0) !== '/') tail = '/' + tail;
  return proto + '://' + (host || qdHostName()) + ':' + p + tail;
}

/* 把用户填的地址拆成 协议 / 主机 / 端口 / 路径；?query 与 #fragment 都保留 */
function qdParseAddr(raw) {
  let s = String(raw || '').trim();
  if (!s) return { ok: false, err: '' };
  s = s.replace(/：/g, ':').replace(/＃/g, '#').replace(/？/g, '?');
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) {
    if (/^[a-z][a-z0-9+.-]*:/i.test(s)) return { ok: false, err: '只支持 http:// 或 https:// 开头的地址' };
    s = 'http://' + s;
  }
  let u;
  try { u = new URL(s); } catch (e) { return { ok: false, err: '地址格式不对，比如 http://192.168.10.2:8096/' }; }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') return { ok: false, err: '只支持 http / https 的地址' };
  const protocol = u.protocol.slice(0, -1);
  const host = String(u.hostname || '').replace(/^\[|\]$/g, '').toLowerCase();
  if (!host) return { ok: false, err: '地址里缺少主机（域名或 IP）' };
  if (host === '169.254.169.254') return { ok: false, err: '这个地址不允许添加' };
  const port = u.port ? Number(u.port) : (protocol === 'https' ? 443 : 80);
  const path = (u.pathname || '/') + (u.search || '') + (u.hash || '');
  return { ok: true, protocol, host, port, path, err: '' };
}

/* 图标地址：只有 /api/ 开头的才需要拼应用前缀，静态资源原样用 */
function qdResolveIcon(raw) {
  const u = String(raw || '').trim();
  if (!u) return '';
  if (/^(https?:|data:|blob:)/i.test(u)) return u;
  if (u.indexOf('/app-center-static/') === 0) return u;
  if (u.indexOf('/api/') === 0) return API_BASE + u.slice(1);
  if (u.charAt(0) === '/') return u;
  return API_BASE + u;
}

function qdHash(s) {
  let h = 0;
  const t = String(s || '');
  for (let i = 0; i < t.length; i += 1) h = (h * 31 + t.charCodeAt(i)) % 100000;
  return h;
}

function qdTint(it) {
  const t = QD_TINTS[qdHash((it && (it.service || it.title)) || '') % QD_TINTS.length];
  return 'background:' + t.bg + ';color:' + t.fg;
}

function qdInitial(it) {
  const n = String((it && it.title) || (it && it.container) || '?').trim();
  return (n.charAt(0) || '?').toUpperCase();
}

function qdUrlOf(it) {
  return qdBuildUrl(it && it.protocol, it && it.port, it && it.path, it && it.host);
}

function qdKindOf(it) { return it && it.kind === 'custom' ? 'custom' : 'container'; }

function qdSourceText(it) {
  return qdKindOf(it) === 'custom' ? '自定义' : ((it && it.container) || '容器');
}

/* 接口报错人话化 */
function qdErrText(e) {
  const msg = String((e && e.message) || '请求失败');
  if (/psql|trim_sac_admin|password|permission denied/i.test(msg)) {
    return '读不到飞牛桌面数据库（需要 root 权限运行，且本机是飞牛 fnOS）：' + msg;
  }
  return msg;
}

/* ---------------- 读清单 ---------------- */

function qdNorm(it) {
  return {
    service: String((it && it.service) || ''),
    kind: (it && (it.kind === 'custom' || !it.container)) ? 'custom' : 'container',
    container: (it && it.container) || '',
    containerId: (it && it.containerId) || '',
    image: (it && it.image) || '',
    title: (it && it.title) || '',
    protocol: (it && it.protocol) === 'https' ? 'https' : 'http',
    host: (it && it.host) || '',
    port: Number((it && it.port) || 0),
    privatePort: Number((it && it.privatePort) || 0),
    path: (it && it.path) || '/',
    openType: (it && it.openType) === 'iframe' ? 'iframe' : 'url',
    iconFile: (it && it.iconFile) || '',
    iconUrl: (it && it.iconUrl) || '',
    iconCustom: !!(it && it.iconCustom),
    uids: (it && it.uids) || [],
    allUsers: (it && typeof it.allUsers === 'boolean') ? it.allUsers : null,
    onDesktop: (it && typeof it.onDesktop === 'boolean') ? it.onDesktop : null,
    createdAt: (it && it.createdAt) || '',
    orphan: !!(it && it.orphan),
    disabled: !!(it && it.disabled),
  };
}

async function qdLoad(silent) {
  const st = qdState();
  if (!silent) { st.loading = true; st.err = ''; qdPaint(); }
  try {
    const d = await api('/api/docker/desktop');
    st.items = ((d && d.items) || []).map(qdNorm);
    st.uid = String((d && d.uid) || '');
    st.strays = (d && d.strays) || [];
    st.broken = {};
    st.err = '';
  } catch (e) {
    st.err = qdErrText(e);
  } finally {
    st.loading = false;
    qdPaint();
  }
}

/* ---------------- 画列表 ---------------- */

PAGES.quickdesk = async (view) => {
  const st = qdState();
  st.form = qdBlankForm();
  st.icon = qdBlankIcon();
  view.innerHTML = `<div class="qd">
    <div class="sf-bar qd-bar">
      <div class="sf-host">
        <span class="sf-dot"></span>
        <span class="qd-hico">${ico('grid', 15)}</span>
        <span class="sf-name" style="font-size:15px">快捷桌面</span>
        <span class="sf-11" id="qdSub">正在读取桌面图标…</span>
      </div>
      <div class="sf-acts">
        <button class="qd-btn" data-act="qd-desktop" title="重新打开一次飞牛桌面。桌面本身没有刷新按钮，新加的图标要重开才出现">${ico('monitor', 14)}重开飞牛桌面</button>
        <button class="qd-btn qd-primary" data-act="qd-add" data-mode="container">${ico('plus', 14)}添加</button>
      </div>
    </div>
    <div class="qd-body" id="qdBody"></div>
    <div id="qdModal"></div>
  </div>`;
  await qdLoad(false);
};

function qdOrphanCount(items) {
  return (items || []).filter((it) => it && it.orphan).length;
}

function qdPaint() {
  const box = document.getElementById('qdBody');
  if (!box) return;
  const st = qdState();
  const sub = document.getElementById('qdSub');
  if (sub) {
    if (st.loading && st.items.length) sub.textContent = '正在刷新列表…';
    else if (st.items.length) {
      sub.textContent = st.items.length + ' 个图标' +
        (qdOrphanCount(st.items) ? ' · 其中 ' + qdOrphanCount(st.items) + ' 个容器已删除' : '');
    } else if (st.loading) sub.textContent = '正在读取桌面图标…';
    else sub.textContent = '飞牛桌面上的自定义图标都在这儿管';
  }

  const errBar = st.err ? `<div class="qd-err">${ico('alert', 15)}<span class="qd-err-t">${esc(st.err)}</span>
      <button class="qd-btn" data-act="qd-reload" ${st.loading ? 'disabled' : ''}>${st.loading ? '重试中…' : '重试'}</button></div>` : '';

  let body = '';
  if (st.loading && !st.items.length) {
    body = '<div class="qd-grid">' + Array.from({ length: 6 }).map(() => `
      <div class="qd-sk"><div class="qd-sk-ico"></div>
        <div class="qd-sk-l"><i></i><i></i><i></i></div></div>`).join('') + '</div>';
  } else if (!st.items.length && !st.err) {
    body = `<div class="qd-empty">
      <div class="qd-empty-ico">${ico('monitor', 24)}</div>
      <div class="qd-empty-t">还没有桌面图标</div>
      <div class="qd-empty-s">把正在运行的容器加进来，一个端口一个图标；也可以自己填一个网址，比如 NAS 上别的服务的端口。</div>
      <div class="qd-empty-acts">
        <button class="qd-btn qd-primary" data-act="qd-add" data-mode="container">从容器添加</button>
        <button class="qd-btn" data-act="qd-add" data-mode="custom">自定义地址</button>
      </div>
    </div>`;
  } else if (st.items.length) {
    const tip = st.items.length < 3 && !st.loading ? `<div class="qd-tip">
        ${ico('plus', 13)}
        桌面图标来自 Docker 容器；还有没加上来的？
        <button class="sf-act" data-act="qd-add" data-mode="container">从容器添加</button>
        <button class="sf-act" data-act="qd-nav" data-page="docker">去 Docker 看看</button>
      </div>` : '';
    body = tip + '<div class="qd-grid">' + st.items.map(qdCard).join('') + '</div>';
  }

  body += qdStrayHtml(st.strays);
  box.innerHTML = errBar + body;
}

function qdCard(it) {
  const icon = qdCardIcon(it);
  return `<article class="qd-card${it.orphan ? ' orphan' : ''}${it.disabled ? ' off' : ''}">
    <div class="qd-card-top">
      <button class="qd-icobtn" data-act="qd-icon" data-svc="${esc(it.service)}" title="更换图标：${esc(it.title || it.service)}">
        <span class="qd-ico" style="${qdTint(it)}">
          ${icon ? `<img src="${esc(icon)}" alt="" data-svc="${esc(it.service)}" onerror="qdIconBroken(this)">`
      : `<span>${esc(qdInitial(it))}</span>`}
        </span>
        <span class="qd-icohov" aria-hidden="true">${ico('camera', 13)}<em>更换</em></span>
        <span class="qd-icodot" aria-hidden="true">${ico('camera', 13)}</span>
      </button>
      <div class="qd-info">
        <div class="qd-name-row">
          <div class="qd-name" title="${esc(it.title || it.service)}">${esc(it.title || '未命名图标')}</div>
          <span class="qd-tools">
            <button class="qd-tool" data-act="qd-edit" data-svc="${esc(it.service)}" title="编辑这个图标（名字、地址、图标都能改）">${ico('pencil', 14)}</button>
            <button class="qd-tool danger" data-act="qd-del" data-svc="${esc(it.service)}" ${qdBusy(it) ? 'disabled' : ''} title="从飞牛桌面删除这个图标">${ico('trash', 14)}</button>
          </span>
        </div>
        <div class="qd-urlrow">
          <a class="qd-url qd-mono" href="${esc(qdUrlOf(it))}" target="_blank" rel="noopener" title="打开 ${esc(qdUrlOf(it))}">${esc(qdUrlOf(it))}</a>
          <button class="qd-tool qd-copy" data-act="qd-copy" data-svc="${esc(it.service)}" title="复制链接">${ico('copy', 13)}</button>
          <button class="qd-sw${it.disabled ? '' : ' on'}" data-act="qd-sw" data-svc="${esc(it.service)}" ${qdBusy(it) ? 'disabled' : ''}
            title="${it.disabled ? '已关闭：点一下重新显示在飞牛桌面上' : '点一下关掉：桌面上不再显示，记录保留'}">
            <span class="qd-switch" aria-hidden="true"><i></i></span>${it.disabled ? '已隐藏' : '桌面显示'}
          </button>
        </div>
        <div class="qd-tags">
          <em class="qd-tag ${qdKindOf(it) === 'custom' ? 'app' : 'ok'}">${esc(qdSourceText(it))}</em>
          <em class="qd-tag mute">${it.openType === 'iframe' ? '内嵌打开' : '新标签打开'}</em>
          ${it.orphan ? '<em class="qd-tag bad">容器已删除</em>' : ''}
          ${it.iconCustom ? '<em class="qd-tag warn">自定义图标</em>' : ''}
          ${qdOffDesk(it) ? `<em class="qd-tag warn">${qdNotMine(it) ? '仅指定用户可见' : '已从桌面移除'}</em>` : ''}
          ${qdOffDesk(it) && !qdNotMine(it) ? `<button type="button" class="qd-linkbtn qd-place" data-act="qd-place" data-svc="${esc(it.service)}" ${qdBusy(it) ? 'disabled' : ''} title="在飞牛桌面上右键移除过的图标：点一下放回你自己的桌面">放回桌面</button>` : ''}
        </div>
      </div>
    </div>
  </article>`;
}

function qdBusy(it) {
  return qdState().busy === (it && it.service);
}

function qdCardIcon(it) {
  const st = qdState();
  if (!it || st.broken[it.service]) return '';
  return qdResolveIcon(it.iconUrl);
}

/* 图标加载失败 / 后端给的是空文件：退首字母方块，绝不显示破图 */
function qdIconBroken(img) {
  const st = qdState();
  const svc = img && img.dataset ? img.dataset.svc : '';
  if (svc) st.broken[svc] = true;
  qdPaint();
}

/* 关掉开关 = 桌面上不显示；在桌面上右键移除过的（onDesktop=false）单独一条标签 */
function qdOffDesk(it) {
  return !!it && it.onDesktop === false && !it.disabled;
}

function qdNotMine(it) {
  const st = qdState();
  const uids = (it && it.uids) || [];
  return !!(it && it.allUsers === false && st.uid && uids.length && uids.indexOf(Number(st.uid)) < 0);
}

function qdStrayHtml(strays) {
  if (!strays || !strays.length) return '';
  return `<div class="qd-stray">
    <div class="qd-stray-h">${ico('alert', 14)}<span>桌面残留 ${strays.length} 个：图标在飞牛桌面上，但本应用没有它的记录</span></div>
    ${strays.map((st, i) => `<div class="qd-stray-row">
      <div class="qd-stray-main"><b>${esc(st.title || st.service)}</b><span>${esc(st.url || st.service)}</span></div>
      <button class="sf-act" data-act="qd-stray-del" data-svc="${esc(st.service)}" data-i="${i}">移除</button>
    </div>`).join('')}
    <div class="qd-stray-f">移除只撤掉桌面图标，不动容器和数据。</div>
  </div>`;
}

/* ---------------- 弹窗：添加 / 编辑 ---------------- */

function qdFormRender() {
  const st = qdState();
  const root = document.getElementById('qdModal');
  if (!root) return;
  root.innerHTML = (st.form.show ? qdFormHtml() : '') + (st.icon.show ? qdIconHtml() : '');
  if (st.form.show) {
    const f = st.form;
    const addr = document.getElementById('qdFAddr');
    if (addr) {
      addr.addEventListener('input', () => {
        f.addr = addr.value;
        qdAddrSync();
      });
    }
    const search = document.getElementById('qdFSearch');
    if (search) {
      search.addEventListener('input', () => {
        f.cSearch = search.value;
        const list = document.getElementById('qdClist');
        if (list) list.innerHTML = qdContainersHtml();
      });
    }
    // 名称 / 打开方式 / 可见范围都跟着输入走：弹窗里任何一次局部重绘都不能把用户填的东西弄丢
    const nameEl = document.getElementById('qdFName');
    if (nameEl) {
      nameEl.addEventListener('input', () => {
        if (f.mode === 'container') f.baseTitle = nameEl.value;
        else f.title = nameEl.value;
        qdAddrSync();
      });
    }
    document.querySelectorAll('input[name="qdOpen"]').forEach((el) => {
      el.addEventListener('change', () => {
        if (el.checked) f.openType = el.value === 'iframe' ? 'iframe' : 'url';
      });
    });
    const allEl = document.getElementById('qdAllUsers');
    if (allEl) allEl.addEventListener('change', () => { f.allUsers = !!allEl.checked; });
    qdAddrSync();
  }
}

/* 地址栏旁边的实时校验 / 预览 / 提交按钮可用性 */
function qdAddrSync() {
  const st = qdState();
  const f = st.form;
  if (!f.show) return;
  const r = qdParseAddr(f.addr);
  const hint = document.getElementById('qdAddrHint');
  const prev = document.getElementById('qdPrev');
  const chips = document.getElementById('qdChips');
  const btn = document.getElementById('qdSubmit');
  if (hint) {
    if (f.addr && !r.ok) hint.innerHTML = `<div class="qd-hint bad">${esc(r.err)}</div>`;
    else if (f.mode === 'container' && f.cname && f.portsLoading) hint.innerHTML = '<div class="qd-hint">正在探测这个容器的端口，探测完自动把地址填好（最多等十几秒）…</div>';
    else if (f.mode === 'container' && f.cname && f.portsErr) hint.innerHTML = `<div class="qd-hint bad">${esc(f.portsErr)}</div>`;
    else if (f.mode === 'container' && f.cname && !f.rows.length) hint.innerHTML = '<div class="qd-hint">这个容器没有对外端口，地址只填了 NAS 的 IP，端口请自己补上。</div>';
    else hint.innerHTML = '';
  }
  if (chips) chips.innerHTML = qdChipsHtml();
  if (prev) {
    if (r.ok) {
      prev.style.display = '';
      prev.innerHTML = '会打开：<span class="qd-mono">' + esc(qdBuiltFrom(r)) + '</span>';
    } else {
      prev.style.display = 'none';
    }
  }
  if (btn) {
    const title = (document.getElementById('qdFName') || {}).value || f.title || '';
    btn.disabled = !qdCanSubmit(r, title);
  }
}

function qdBuiltFrom(r) {
  return qdBuildUrl(r.protocol, r.port, r.path, r.host);
}

function qdCanSubmit(r, title) {
  const f = qdState().form;
  if (f.mode === 'container') return !!f.cname && r.ok && r.port >= 1 && r.port <= 65535;
  const t = String(title || '').trim();
  if (!t || t.length > 200) return false;
  return r.ok;
}

function qdChipsHtml() {
  const f = qdState().form;
  if (f.mode !== 'container' || !f.cname) return '';
  const r = qdParseAddr(f.addr);
  const cur = r.ok ? r.port : 0;
  const others = (f.rows || []).filter((p) => p.kind !== 'closed' && p.port !== cur);
  if (!others.length) return '';
  return '<div class="qd-chips"><span class="qd-hint">换端口：</span>' +
    others.map((p) => `<button type="button" class="qd-chip qd-mono${cur === p.port ? ' on' : ''}"
      data-act="qd-port" data-port="${p.port}" title="${esc((p.label || qdKindText(p)) + (p.https ? '（https）' : ''))}">
      ${p.port}${p.label ? `<em>${esc(p.label)}</em>` : ''}</button>`).join('') + '</div>';
}

function qdKindText(p) {
  const m = { html: '网页', redirect: '跳转登录', json: '接口', other: '非网页', closed: '未响应' };
  if (p && p.label === '仅 https') return '仅 https';
  return m[(p && p.kind) || ''] || '非网页';
}

function qdContainersHtml() {
  const st = qdState();
  const f = st.form;
  if (st.clsLoading) return '<div class="qd-tip">正在读取容器列表…</div>';
  if (st.clsErr) {
    return `<div class="qd-tip bad">${esc(st.clsErr)} <button class="qd-btn" style="margin-left:8px" data-act="qd-cls">重试</button></div>`;
  }
  const q = String(f.cSearch || '').trim().toLowerCase();
  const hit = !q ? st.cls : st.cls.filter((c) => String(c.name || '').toLowerCase().indexOf(q) >= 0 ||
    String(c.image || '').toLowerCase().indexOf(q) >= 0);
  const list = hit.slice(0, 200);
  if (!list.length) return '<div class="qd-tip">没有匹配的容器</div>';
  return list.map((c) => `<button class="qd-crow${f.cname === c.name ? ' on' : ''}"
      data-act="qd-pick" data-name="${esc(c.name)}" data-cid="${esc(c.id || '')}" data-image="${esc(c.image || '')}">
      <span class="qd-crow-ico">${(c.name || '?').charAt(0).toUpperCase()}</span>
      <span class="qd-crow-txt"><span class="qd-crow-n">${esc(c.name)}</span>
        <span class="qd-crow-i qd-mono">${esc(c.image)}</span></span>
    </button>`).join('');
}

function qdFormHtml() {
  const st = qdState();
  const f = st.form;
  const isEdit = f.mode === 'edit';
  const blank = qdFormIconBlank();
  const src = qdFormIconSrc();
  const iconSlot = `<button class="qd-icobtn big${blank ? ' emptyslot' : ''}" type="button" data-act="qd-pickfile"
      title="${isEdit ? '点一下换一张图片当图标' : '点一下选一张图片当图标；不选就跟着容器 / 网址走'}">
      <span class="qd-ico" style="${blank ? '' : qdTint({ service: f.service || f.cname || f.title })}">
        ${f.iconLoading ? '<i class="qd-icoload" aria-hidden="true"></i>' : ''}
        ${src ? `<img src="${esc(src)}" alt="">` : '<span class="qd-plus" aria-hidden="true"></span>'}
      </span>
      <span class="qd-icodot" aria-hidden="true">${ico('camera', 13)}</span>
    </button>`;

  const nameField = isEdit || f.mode === 'custom'
    ? `<label class="qd-formtop-name">
        <span class="qd-lbl">名称<span class="qd-hint">必填，最多 200 字</span></span>
        <input class="qd-input" id="qdFName" maxlength="200" value="${esc(f.title)}" placeholder="比如 Jellyfin 影音">
      </label>`
    : `<label class="qd-formtop-name">
        <span class="qd-lbl">名称<span class="qd-hint">不填就用容器名</span></span>
        <input class="qd-input" id="qdFName" maxlength="200" value="${esc(f.baseTitle)}" placeholder="${esc(f.cname || '图标名称')}">
      </label>`;

  const containerPart = f.mode === 'container' ? `
    <div class="qd-lab">选择容器</div>
    <input class="qd-input" id="qdFSearch" value="${esc(f.cSearch)}" placeholder="搜索容器名或镜像…" autocomplete="off">
    ${f.pickErr ? `<div class="qd-tip bad">${esc(f.pickErr)}</div>` : ''}
    <div class="qd-clist" id="qdClist">${qdContainersHtml()}</div>
    <input class="qd-file" type="file" accept="image/*" id="qdFile">` : `
    <input class="qd-file" type="file" accept="image/*" id="qdFile">`;

  return `<div class="qd-modal" data-mask="1">
    <div class="qd-box">
      <div class="qd-box-h">
        <b>${isEdit ? '编辑桌面图标' : '添加桌面图标'}</b>
        <button class="qd-ib" data-act="qd-close" ${f.saving ? 'disabled' : ''}>${ico('x', 15)}</button>
      </div>
      ${isEdit ? '' : `<div class="qd-tabs">
        <div class="qd-tab${f.mode === 'container' ? ' on' : ''}" data-act="qd-mode" data-mode="container">从容器添加</div>
        <div class="qd-tab${f.mode === 'custom' ? ' on' : ''}" data-act="qd-mode" data-mode="custom">自定义地址</div>
      </div>`}

      <div class="qd-formtop">${iconSlot}${nameField}</div>
      ${f.iconPick.kind === 'file' ? `<div class="qd-hint qd-iconnote">已选：${esc(f.iconPick.name || '图片')}
        <button type="button" class="qd-linkbtn" data-act="qd-clearpick">清除</button></div>` : ''}

      ${containerPart}

      <div class="qd-lab">地址</div>
      <input class="qd-input qd-mono" id="qdFAddr" value="${esc(f.addr)}" placeholder="http://192.168.10.2:8096/"
        autocomplete="off" spellcheck="false" ${f.mode === 'container' && f.portsLoading ? 'disabled' : ''}>
      <div id="qdAddrHint"></div>
      <div id="qdChips"></div>

      <div class="qd-lab">打开方式</div>
      <label class="qd-check line"><input type="radio" name="qdOpen" value="url" ${f.openType === 'url' ? 'checked' : ''}>在浏览器新标签打开（推荐，兼容性最好）</label>
      <label class="qd-check line"><input type="radio" name="qdOpen" value="iframe" ${f.openType === 'iframe' ? 'checked' : ''}>在飞牛窗口内打开</label>

      <label class="qd-check line qd-allsuer"><input type="checkbox" id="qdAllUsers" ${f.allUsers ? 'checked' : ''}>所有用户可见<span class="qd-hint">关掉就只有你自己能看到这个图标</span></label>

      <div class="qd-prev" id="qdPrev" style="display:none"></div>

      ${f.failed.length ? `<div class="qd-failed"><div class="qd-lab">以下没加上</div>
        ${f.failed.map((x) => `<div class="qd-failrow">端口 <b class="qd-mono">${x.port}</b>：${esc(x.reason)}</div>`).join('')}</div>` : ''}
      ${f.err ? `<div class="qd-hint bad">${esc(f.err)}</div>` : ''}

      <div class="qd-box-f">
        <button class="qd-btn qd-primary" id="qdSubmit" data-act="qd-submit" ${f.saving ? 'disabled' : ''}>
          ${f.saving ? '提交中…' : (isEdit ? '保存' : '添加到飞牛桌面')}</button>
        <button class="qd-btn" data-act="qd-close" ${f.saving ? 'disabled' : ''}>取消</button>
      </div>
    </div>
  </div>`;
}

function qdFormIconSrc() {
  const f = qdState().form;
  if (f.iconPick.kind === 'file') return f.iconPick.preview || '';
  if (f.iconBroken) return '';
  if (f.mode === 'edit') return qdResolveIcon(f.iconUrl || '');
  if (f.mode === 'container' && f.cname) {
    // 容器模式：跟着容器自己的图标（后端按容器名 + 镜像去找）
    return qdResolveIcon('/api/docker/icon?name=' + encodeURIComponent(f.cname) +
      '&image=' + encodeURIComponent(f.cimage || ''));
  }
  return '';
}

function qdFormIconBlank() {
  const f = qdState().form;
  if (qdFormIconSrc()) return false;
  if (f.iconPick.kind === 'file') return true;
  return f.mode !== 'container' || !f.cname;
}

/* ---------------- 弹窗：换图标 ---------------- */

function qdIconHtml() {
  const st = qdState();
  const ic = st.icon;
  const src = ic.broken ? '' : qdResolveIcon(ic.url);
  const initial = String(ic.title || '?').trim().charAt(0).toUpperCase() || '?';
  return `<div class="qd-modal" data-mask="1">
    <div class="qd-box qd-box-sm">
      <div class="qd-box-h">
        <b>换图标 · ${esc(ic.title)}</b>
        <button class="qd-ib" data-act="qd-closeicon" ${ic.busy ? 'disabled' : ''}>${ico('x', 15)}</button>
      </div>
      <div class="qd-icprev">
        <div class="qd-ico lg" style="${qdTint({ service: ic.service || ic.title })}">
          ${src ? `<img src="${esc(src)}" alt="" onerror="qdIconPreviewBroken()">` : `<span>${esc(initial)}</span>`}
        </div>
        <div class="qd-hint">建议正方形的图片（96×96 以上最清晰）。换完要重新打开一次飞牛桌面才看得到新图标。</div>
      </div>
      <div class="qd-icacts">
        <button class="qd-btn qd-primary" data-act="qd-ico-auto" ${ic.busy ? 'disabled' : ''}>${ic.busy === 'auto' ? '抓取中…' : '自动抓取'}</button>
        <button class="qd-btn" data-act="qd-ico-nas" ${ic.busy ? 'disabled' : ''}>${ic.nas.show ? '收起 NAS' : '从 NAS 选择'}</button>
        <button class="qd-btn" data-act="qd-ico-upload" ${ic.busy ? 'disabled' : ''}>${ic.busy === 'upload' ? '上传中…' : '上传图片'}</button>
        <input class="qd-file" type="file" accept="image/*" id="qdIconFile">
      </div>
      <div class="qd-hint">自动抓取：先从这个网址抓 favicon，抓不到就保留当前图标。</div>
      ${ic.nas.show ? `<div class="qd-nas">
        <div class="qd-nas-h">
          <button class="qd-btn" data-act="qd-nas-up" ${ic.nas.path === '/' || ic.nas.loading ? 'disabled' : ''}>上级</button>
          <span class="qd-mono qd-nas-p" title="${esc(ic.nas.path)}">${esc(ic.nas.path)}</span>
        </div>
        <div class="qd-nas-l">
          ${ic.nas.loading ? '<div class="qd-tip">正在读目录…</div>'
      : ic.nas.err ? `<div class="qd-tip bad">${esc(ic.nas.err)}</div>`
        : !ic.nas.entries.length ? '<div class="qd-tip">这个目录里没有子目录，也没有图片</div>'
          : ic.nas.entries.map((e) => `<button class="qd-nas-row${e.is_dir ? ' dir' : ''}" data-act="qd-nas-row"
              data-path="${esc(e.path)}" data-dir="${e.is_dir ? 1 : 0}" ${ic.busy ? 'disabled' : ''}>
              ${ico(e.is_dir ? 'folder' : 'image', 14)}<span class="qd-ellip">${esc(e.name)}</span></button>`).join('')}
        </div>
      </div>` : ''}
      ${ic.err ? `<div class="qd-hint bad">${esc(ic.err)}</div>` : ''}
    </div>
  </div>`;
}

function qdIconPreviewBroken() {
  qdState().icon.broken = true;
  qdFormRender();
}

/* ---------------- 打开 / 关闭弹窗 ---------------- */

async function qdOpenAdd(mode) {
  const st = qdState();
  st.form = qdBlankForm();
  st.form.show = true;
  st.form.mode = mode === 'custom' ? 'custom' : 'container';
  qdFormRender();
  if (Date.now() - (st.clsAt || 0) > 60000) await qdLoadContainers();
  else qdFormRender();
}

function qdOpenEdit(service) {
  const st = qdState();
  const it = (st.items || []).find((x) => x.service === service);
  if (!it) return;
  const f = qdBlankForm();
  f.show = true;
  f.mode = 'edit';
  f.service = it.service;
  f.title = it.title || '';
  f.iconUrl = it.iconUrl || '';
  f.addr = qdBuildUrl(it.protocol, it.port, it.path, it.host);
  f.openType = it.openType === 'iframe' ? 'iframe' : 'url';
  f.allUsers = (it.allUsers === true || it.allUsers === false) ? it.allUsers : (it.uids || []).length > 1;
  st.form = f;
  qdFormRender();
}

function qdCloseForm() {
  const st = qdState();
  if (st.form.saving) return;
  st.form.show = false;
  qdFormRender();
}

function qdCloseIcon() {
  const st = qdState();
  if (st.icon.busy || st.icon.nas.loading) return;
  st.icon.show = false;
  qdFormRender();
}

async function qdLoadContainers() {
  const st = qdState();
  st.clsLoading = true;
  st.clsErr = '';
  qdFormRender();
  try {
    const d = await api('/api/docker/containers');
    const list = ((d && d.containers) || []).filter((c) => c && (c.state === 'running' || c.state === 'restarting'));
    st.cls = list.map((c) => ({ id: c.id || '', name: c.name || '', image: c.image || '', state: c.state || '' }));
    st.clsAt = Date.now();
    if (!st.cls.length) st.clsErr = '没有正在运行的容器。先去 Docker 页把容器启动起来，或者切到「自定义地址」自己填一个。';
  } catch (e) {
    st.clsErr = '读取容器列表失败：' + qdErrText(e);
  } finally {
    st.clsLoading = false;
    qdFormRender();
  }
}

async function qdPickContainer(el) {
  const st = qdState();
  const f = st.form;
  const name = el.dataset.name;
  if (f.cname === name) return;
  f.cname = name;
  f.cid = el.dataset.cid || '';
  f.cimage = el.dataset.image || '';
  f.baseTitle = name;
  f.rows = [];
  f.addr = '';
  f.nasIp = '';
  f.portsErr = '';
  f.pickErr = '';
  f.iconPick = { kind: 'auto', preview: '', name: '', file: null };
  f.iconBroken = false;
  f.iconLoading = true;
  qdFormRender();
  // 图标几秒才抓回来：既不 load 也不 error 时 8 秒后自己收掉占位
  setTimeout(() => { if (st.form === f) { f.iconLoading = false; qdFormRender(); } }, 8000);
  await qdLoadPorts(name);
}

async function qdLoadPorts(name) {
  const st = qdState();
  const f = st.form;
  f.portsLoading = true;
  f.portsErr = '';
  qdFormRender();
  try {
    const d = await api('/api/docker/desktop/ports?name=' + encodeURIComponent(name));
    if (!f.show || f.cname !== name) return;
    f.rows = ((d && d.ports) || []).map((p) => ({
      port: Number((p && p.port) || 0),
      private: Number((p && p.private) || 0),
      proto: (p && p.proto) || 'tcp',
      https: !!(p && p.https),
      kind: (p && p.kind) || 'other',
      frame: (p && p.frame) || 'unknown',
      score: Number((p && p.score) || 0),
      label: (p && p.label) || '',
    }));
    f.nasIp = (d && d.ip) || qdHostName();
    const open = (list) => list.filter((p) => p.kind !== 'closed')[0] || null;
    const rec = (d && d.recommend) || [];
    const pick = open(f.rows.filter((p) => rec.indexOf(p.port) >= 0)) || open(f.rows);
    f.addr = (pick && pick.https ? 'https://' : 'http://') + f.nasIp + (pick ? ':' + pick.port : '') + '/';
  } catch (e) {
    if (!f.show || f.cname !== name) return;
    f.portsErr = '探测端口失败：' + qdErrText(e) + '。可以再点一下这个容器重试。';
    f.addr = 'http://' + (f.nasIp || qdHostName()) + '/';
  } finally {
    if (f.show && f.cname === name) {
      f.portsLoading = false;
      f.iconLoading = false;
      qdFormRender();
    }
  }
}

/* ---------------- 提交 ---------------- */

async function qdSubmit() {
  const st = qdState();
  const f = st.form;
  if (f.saving) return;
  const nameEl = document.getElementById('qdFName');
  const title = nameEl ? String(nameEl.value || '').trim() : String(f.title || '').trim();
  const addr = (document.getElementById('qdFAddr') || {}).value || f.addr;
  const r = qdParseAddr(addr);
  const allUsers = !!(document.getElementById('qdAllUsers') || {}).checked;
  const openEl = document.querySelector('input[name="qdOpen"]:checked');
  const openType = openEl && openEl.value === 'iframe' ? 'iframe' : 'url';
  if (!qdCanSubmit(r, title)) { toast('地址或名称还没填好'); return; }
  f.saving = true;
  f.err = '';
  f.failed = [];
  qdFormRender();

  const fields = { protocol: r.protocol, host: r.host, port: r.port, path: r.path || '/' };
  try {
    if (f.mode === 'edit') {
      await api('/api/docker/desktop?service=' + encodeURIComponent(f.service), {
        method: 'PUT',
        body: JSON.stringify(Object.assign({ title, openType, allUsers }, fields)),
      });
      let warn = '';
      if (f.iconPick.kind === 'file' && f.iconPick.file) {
        try {
          const res = await api('/api/docker/desktop/icon/data', {
            method: 'POST',
            body: JSON.stringify({ service: f.service, data: await qdFileToData(f.iconPick.file) }),
          });
          if (res && res.iconUrl) qdPatchIcon(f.service, res.iconUrl);
        } catch (e2) {
          warn = '；图片没设上（' + qdErrText(e2) + '），可以点卡片上的图标重试';
        }
      }
      f.show = false;
      f.saving = false;
      qdFormRender();
      toast('已保存' + warn + '，重新打开一次飞牛桌面就能看到变化');
      await qdLoad(true);
      return;
    }

    let res;
    if (f.mode === 'container' && f.cname && r.ok) {
      res = await api('/api/docker/desktop', {
        method: 'POST',
        body: JSON.stringify({
          name: f.cname,
          ports: [{ port: r.port, protocol: r.protocol, path: r.path || '/', title: title || f.cname }],
          openType,
          allUsers,
        }),
      });
    } else {
      res = await api('/api/docker/desktop', {
        method: 'POST',
        body: JSON.stringify(Object.assign({ kind: 'custom', title, openType, allUsers }, fields)),
      });
    }
    const created = (res && res.created) || [];
    const failed = (res && res.failed) || [];
    f.saving = false;

    if (failed.length) {
      f.failed = failed.map((x) => ({ port: (x && x.port) || 0, reason: (x && x.reason) || '未知原因' }));
      qdFormRender();
      await qdLoad(true);
      if (created.length) toast('已添加 ' + created.length + ' 个，另有 ' + failed.length + ' 个没加上');
      return;
    }

    // 用户挑了图片：先建再串行写图标
    if (f.iconPick.kind === 'file' && f.iconPick.file) {
      try {
        await api('/api/docker/desktop/icon/data', {
          method: 'POST',
          body: JSON.stringify({ service: created[0].service, data: await qdFileToData(f.iconPick.file) }),
        });
      } catch (e3) {
        f.show = false;
        qdFormRender();
        await qdLoad(true);
        toast('已添加，但图标没设上（' + qdErrText(e3) + '），可以点卡片上的图标重试');
        return;
      }
    }
    f.show = false;
    qdFormRender();
    await qdLoad(true);
    toast('已添加到飞牛桌面。桌面上如果还没看到，点右上角「重开飞牛桌面」（飞牛桌面本身没有刷新按钮，要重新打开一次）');
  } catch (e) {
    f.saving = false;
    f.err = (f.mode === 'edit' ? '保存失败：' : '添加失败：') + qdErrText(e);
    qdFormRender();
  }
}

function qdFileToData(file) {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result || ''));
    fr.onerror = () => reject(new Error('读取图片失败'));
    fr.readAsDataURL(file);
  });
}

function qdPatchIcon(service, url) {
  const st = qdState();
  const it = (st.items || []).find((x) => x.service === service);
  if (it) it.iconUrl = url;
  delete st.broken[service];
  qdPaint();
}

/* ---------------- 卡片上的动作 ---------------- */

async function qdToggle(service) {
  const st = qdState();
  const it = (st.items || []).find((x) => x.service === service);
  if (!it || st.busy) return;
  const on = !!it.disabled;   // 现在是关的 → 这次要打开
  st.busy = service;
  qdPaint();
  try {
    await api('/api/docker/desktop/toggle', { method: 'POST', body: JSON.stringify({ service, on }) });
    toast(on ? '已打开，重新打开一次飞牛桌面就能看到它'
      : '已关闭，重新打开一次飞牛桌面后图标就不显示了；这条记录还在，打开开关就回来');
    await qdLoad(true);
  } catch (e) {
    toast((on ? '打开失败：' : '关闭失败：') + qdErrText(e));
  } finally {
    st.busy = '';
    qdPaint();
  }
}

async function qdPlace(service) {
  const st = qdState();
  if (st.busy) return;
  st.busy = service;
  qdPaint();
  try {
    await api('/api/docker/desktop/place', { method: 'POST', body: JSON.stringify({ service }) });
    toast('已放回，重新打开一次飞牛桌面就能看到它');
    await qdLoad(true);
  } catch (e) {
    toast('放回失败：' + qdErrText(e));
  } finally {
    st.busy = '';
    qdPaint();
  }
}

async function qdRemove(service) {
  const st = qdState();
  const it = (st.items || []).find((x) => x.service === service);
  if (!it || st.busy) return;
  const name = it.title || it.service;
  const u = qdUrlOf(it);
  if (!confirm('「' + name + '」（' + (u || it.service) + '）会从飞牛桌面上移除 —— 重新打开一次飞牛桌面，图标就不见了；' +
    '容器本身和它的数据都不受影响。确定移除？')) return;
  st.busy = service;
  qdPaint();
  try {
    await api('/api/docker/desktop?service=' + encodeURIComponent(service), { method: 'DELETE' });
    toast('已移除，桌面上的图标会在重新打开桌面后消失');
    await qdLoad(true);
  } catch (e) {
    toast('移除失败：' + qdErrText(e));
  } finally {
    st.busy = '';
    qdPaint();
  }
}

async function qdCopy(service) {
  const st = qdState();
  const it = (st.items || []).find((x) => x.service === service);
  if (!it) return;
  const u = qdUrlOf(it);
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(u);
      toast('已复制：' + u);
      return;
    }
  } catch (e) { /* 非安全上下文 / 权限被拒：退回老办法 */ }
  try {
    const ta = document.createElement('textarea');
    ta.value = u;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-1000px';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    const done = document.execCommand('copy');
    document.body.removeChild(ta);
    toast(done ? '已复制：' + u : '复制没成功，请手动选中地址复制');
  } catch (e2) {
    toast('复制没成功，请手动选中地址复制');
  }
}

/* ---------------- 换图标弹窗里的动作 ---------------- */

function qdOpenIcon(service) {
  const st = qdState();
  const it = (st.items || []).find((x) => x.service === service);
  if (!it) return;
  st.icon = qdBlankIcon();
  st.icon.show = true;
  st.icon.service = it.service;
  st.icon.title = it.title || it.container || it.service;
  st.icon.url = it.iconUrl || '';
  qdFormRender();
}

function qdApplyIcon(res, from) {
  const st = qdState();
  const url = (res && res.iconUrl) || '';
  if (!url) return false;
  qdPatchIcon(st.icon.service, url);
  st.icon.url = url;
  st.icon.broken = false;
  st.icon.show = false;
  qdFormRender();
  toast('图标已更新' + (from ? '（' + from + '）' : '') + '。' + QD_ICON_HINT);
  return true;
}

async function qdIconAuto() {
  const st = qdState();
  if (st.icon.busy) return;
  st.icon.busy = 'auto';
  st.icon.err = '';
  qdFormRender();
  try {
    const res = await api('/api/docker/desktop/icon/auto', {
      method: 'POST',
      body: JSON.stringify({ service: st.icon.service }),
    });
    if (res && res.ok && res.iconUrl) qdApplyIcon(res, '从网址抓取');
    else st.icon.err = '没抓到图标：这个网址没给出 favicon。可以「从 NAS 选择」或「上传图片」。';
  } catch (e) {
    st.icon.err = '自动抓取失败：' + qdErrText(e);
  } finally {
    st.icon.busy = '';
    qdFormRender();
  }
}

async function qdNasLoad(path) {
  const st = qdState();
  const n = st.icon.nas;
  const p = String(path || '/vol1');
  if (p.charAt(0) !== '/') return;
  n.loading = true;
  n.err = '';
  qdFormRender();
  try {
    const d = await api('/api/docker/desktop/dirlist?path=' + encodeURIComponent(p));
    n.entries = (d && d.entries) || [];
    n.path = (d && d.path) || p;
    n.parent = (d && d.parent) || '/';
  } catch (e) {
    n.err = '读目录失败：' + qdErrText(e);
  } finally {
    n.loading = false;
    qdFormRender();
  }
}

async function qdIconByPath(path) {
  const st = qdState();
  if (st.icon.busy) return;
  st.icon.busy = 'path';
  st.icon.err = '';
  qdFormRender();
  try {
    const res = await api('/api/docker/desktop/icon/path', {
      method: 'POST',
      body: JSON.stringify({ service: st.icon.service, path }),
    });
    if (res && res.iconUrl) qdApplyIcon(res, '从 NAS 选的图片');
    else st.icon.err = '这个文件用不了（不是图片，或者太大），换一张试试。';
  } catch (e) {
    st.icon.err = '换图标失败：' + qdErrText(e);
  } finally {
    st.icon.busy = '';
    qdFormRender();
  }
}

async function qdIconUpload(file) {
  const st = qdState();
  st.icon.busy = 'upload';
  st.icon.err = '';
  qdFormRender();
  try {
    const res = await api('/api/docker/desktop/icon/data', {
      method: 'POST',
      body: JSON.stringify({ service: st.icon.service, data: await qdFileToData(file) }),
    });
    if (res && res.iconUrl) qdApplyIcon(res, '上传的图片');
    else st.icon.err = '上传没成功：后端没返回图标地址，再试一次。';
  } catch (e) {
    st.icon.err = '上传失败：' + qdErrText(e);
  } finally {
    st.icon.busy = '';
    qdFormRender();
  }
}

/* ---------------- 事件 ---------------- */

document.addEventListener('click', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (!act.startsWith('qd-')) return;
  const st = qdState();

  if (act === 'qd-reload') { await qdLoad(false); return; }
  if (act === 'qd-add') { await qdOpenAdd(el.dataset.mode); return; }
  if (act === 'qd-nav') { go(el.dataset.page); return; }
  if (act === 'qd-desktop') {
    window.open(location.origin + '/', '_blank', 'noopener');
    toast('已重新打开飞牛桌面；新加的图标在那里才会出现');
    return;
  }
  if (act === 'qd-edit') { qdOpenEdit(el.dataset.svc); return; }
  if (act === 'qd-del') { await qdRemove(el.dataset.svc); return; }
  if (act === 'qd-icon') { qdOpenIcon(el.dataset.svc); return; }
  if (act === 'qd-copy') { await qdCopy(el.dataset.svc); return; }
  if (act === 'qd-sw') { await qdToggle(el.dataset.svc); return; }
  if (act === 'qd-place') { await qdPlace(el.dataset.svc); return; }
  if (act === 'qd-stray-del') {
    const svc = el.dataset.svc;
    if (!confirm('「' + svc + '」会从飞牛桌面上移除，重新打开一次飞牛桌面后消失；容器和数据都不受影响。确定移除？')) return;
    try {
      await api('/api/docker/desktop?service=' + encodeURIComponent(svc), { method: 'DELETE' });
      toast('已移除，重新打开桌面后图标就没了');
      await qdLoad(true);
    } catch (err) { toast('移除失败：' + qdErrText(err)); }
    return;
  }
  if (act === 'qd-close') { qdCloseForm(); return; }
  if (act === 'qd-closeicon') { qdCloseIcon(); return; }
  if (act === 'qd-mode') {
    const f = st.form;
    if (f.saving || f.mode === el.dataset.mode || f.mode === 'edit') return;
    f.mode = el.dataset.mode;
    f.err = '';
    f.failed = [];
    f.iconPick = { kind: 'auto', preview: '', name: '', file: null };
    f.iconBroken = false;
    f.iconLoading = false;
    f.pickErr = '';
    qdFormRender();
    if (f.mode === 'container' && !st.cls.length && !st.clsLoading) await qdLoadContainers();
    return;
  }
  if (act === 'qd-pick') { await qdPickContainer(el); return; }
  if (act === 'qd-cls') { await qdLoadContainers(); return; }
  if (act === 'qd-port') {
    const f = st.form;
    const r = qdParseAddr(f.addr);
    const p = Number(el.dataset.port);
    const host = (r.ok && r.host) || f.nasIp || qdHostName();
    const https = (r.ok && r.protocol === 'https') || (f.rows || []).some((x) => x.port === p && x.https);
    f.addr = (https ? 'https://' : 'http://') + host + ':' + p + ((r.ok && r.path) || '/');
    const addrEl = document.getElementById('qdFAddr');
    if (addrEl) addrEl.value = f.addr;
    qdAddrSync();
    return;
  }
  if (act === 'qd-submit') { await qdSubmit(); return; }
  if (act === 'qd-clearpick') {
    st.form.iconPick = { kind: 'auto', preview: '', name: '', file: null };
    qdFormRender();
    return;
  }
  if (act === 'qd-pickfile') {
    const el2 = document.getElementById(st.icon.show ? 'qdIconFile' : 'qdFile');
    if (el2) { el2.value = ''; el2.click(); }
    return;
  }
  if (act === 'qd-ico-auto') { await qdIconAuto(); return; }
  if (act === 'qd-ico-nas') {
    const n = st.icon.nas;
    if (n.show) { n.show = false; qdFormRender(); return; }
    n.show = true;
    qdFormRender();
    if (!n.entries.length) await qdNasLoad(n.path || '/vol1');
    return;
  }
  if (act === 'qd-ico-upload') {
    const el2 = document.getElementById('qdIconFile');
    if (el2) { el2.value = ''; el2.click(); }
    return;
  }
  if (act === 'qd-nas-up') {
    const n = st.icon.nas;
    if (n.loading || n.path === '/') return;
    await qdNasLoad(n.parent && n.parent !== n.path ? n.parent : '/');
    return;
  }
  if (act === 'qd-nas-row') {
    if (el.dataset.dir === '1') await qdNasLoad(el.dataset.path);
    else await qdIconByPath(el.dataset.path);
    return;
  }
});

document.addEventListener('change', async (e) => {
  const el = e.target;
  if (el && el.id === 'qdFile') {
    const st = qdState();
    const file = el.files && el.files[0];
    el.value = '';
    if (!file) return;
    if (file.size > 4 * 1024 * 1024) {
      toast('图片超过 4MB 了，先压小一点再传（图标 96×96 就够）。');
      return;
    }
    let preview = '';
    try { preview = window.URL.createObjectURL(file); } catch (e2) { preview = ''; }
    st.form.iconPick = { kind: 'file', preview, name: file.name || '', file };
    st.form.iconLoading = false;
    qdFormRender();
    toast('图标已选好，点下面的按钮提交时一起设置上去');
    return;
  }
  if (el && el.id === 'qdIconFile') {
    const file = el.files && el.files[0];
    el.value = '';
    if (!file) return;
    if (file.size > 4 * 1024 * 1024) { qdState().icon.err = '图片超过 4MB 了，先压小一点再传。'; qdFormRender(); return; }
    await qdIconUpload(file);
  }
});

document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return;
  const st = qdState();
  if (st.icon.show) qdCloseIcon();
  else if (st.form.show) qdCloseForm();
});

/* ---------------- 窗口内打开（飞牛桌面 ?open=<service>） ---------------- */

async function qdShowViewer(service) {
  // 挂在 body 上：.shell 会被藏起来（这是飞牛桌面的窗口，不该再套一层侧边栏）
  document.body.classList.add('qd-view-on');
  const holder = document.createElement('div');
  holder.id = 'qdViewer';
  document.body.appendChild(holder);
  const root = holder;
  root.innerHTML = `<div class="qdv"><div class="qdv-state"><div class="skel-bar" style="width:120px;height:6px;border-radius:3px"></div>
    <div class="qdv-t">正在打开…</div></div></div>`;
  try {
    const d = await api('/api/docker/desktop/view?service=' + encodeURIComponent(service));
    if (d.frame === 'blocked') {
      root.innerHTML = `<div class="qdv"><div class="qdv-state">
        <div class="qdv-ico bad">${ico('alert', 22)}</div>
        <div class="qdv-t">这个应用不允许被窗口内嵌</div>
        <div class="qdv-s">它自己设了禁止内嵌的响应头，只能在浏览器新标签打开。</div>
        <div class="qdv-acts"><button class="qd-btn qd-primary" id="qdvGo">在新标签打开</button></div>
      </div></div>`;
      const b = document.getElementById('qdvGo');
      if (b) b.onclick = () => window.open(d.url, '_blank', 'noopener');
      return;
    }
    root.innerHTML = `<div class="qdv"><iframe class="qdv-frame" src="${esc(d.url)}" title="${esc(d.title)}"></iframe></div>`;
  } catch (e) {
    root.innerHTML = `<div class="qdv"><div class="qdv-state">
      <div class="qdv-ico bad">${ico('alert', 22)}</div>
      <div class="qdv-t">打不开这个图标</div>
      <div class="qdv-s">${esc(qdErrText(e))}</div>
    </div></div>`;
  }
}

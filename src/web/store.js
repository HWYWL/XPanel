/* XPanel · 应用商店（多软件源）
   数据来自软件源里的 apps.json（默认 conversun/fnos-apps），装包交给 appcenter-cli。
   页面结构照参考实现：应用市场 / 已安装两个页签 + 搜索筛选 + 分类标签 + 方块/列表双视图 + 详情与设置弹窗。 */
'use strict';

const ST_CATS = [
  { id: 'all', label: '全部' },
  { id: 'store', label: '应用中心' },
  { id: 'ai', label: 'AI 智能' },
  { id: 'media', label: '媒体服务' },
  { id: 'download', label: '下载工具' },
  { id: 'content', label: '内容管理' },
  { id: 'automation', label: '媒体自动化' },
  { id: 'system', label: '系统工具' },
  { id: 'network', label: '网络工具' },
  { id: 'browser', label: '浏览器' },
  { id: 'other', label: '其他' },
];
const ST_PAGE_SIZE = 24;

const ST = {
  tab: 'store',
  loading: false, error: '', cached: false,
  apps: [], sources: [], arch: '',
  keyword: '', category: 'all', appType: 'all', platform: 'all',
  view: 'grid', page: 1,
  detail: null,
  installed: {}, installedApps: [], cliAvailable: true, official: {},
  op: { running: false, id: '', pct: 0, msg: '', action: '', slug: '', name: '' },
  opResult: null,
  confirm: null,
  settings: { show: false, saving: false, sources: [], newSource: '', proxyUrl: '', sync: 30, autoDelete: true, autoUpdate: false, err: '' },
};
let stTimer = null;

/* ---------------- 小工具 ---------------- */

function stCatLabel(c) {
  const hit = ST_CATS.find((x) => x.id === c);
  return hit ? hit.label : '其他';
}
function stTypeLabel(t) { return t === 'docker' ? 'Docker' : '原生'; }
function stIconSrc(a) {
  if (!a || !a.icon_url) return '';
  return API_BASE + '/api/appstore/icon?src=' + encodeURIComponent(a.src || '') + '&slug=' + encodeURIComponent(a.slug || '');
}
function stIconErr(img) {
  const ph = document.createElement('span');
  ph.className = 'store-icon store-icon-ph';
  ph.textContent = String(img.getAttribute('data-name') || '?').slice(0, 1).toUpperCase();
  img.replaceWith(ph);
}
window.stIconErr = stIconErr;

// 官方应用中心装的应用：应用中心不允许本地 fpk 覆盖升级，只能去应用中心更新
function stOfficial(a) {
  const k = String(a.appname || a.slug || '').toLowerCase();
  return !!(k && ST.official[k]);
}

function stStatus(a) {
  const key = String(a.appname || a.slug || '').toLowerCase();
  const v = ST.installed[key];
  if (!v) return 'not_installed';
  const remote = a.fpk_version || a.version || '';
  if (remote && v !== remote) return 'update';
  return 'installed';
}
function stReleaseUrl(a) {
  const src = ST.sources.find((s) => s.id === a.src);
  const base = (src && /github\.com/.test(src.url)) ? src.url.replace(/\/+$/, '').replace(/^https?:\/\/github\.com\//, 'https://github.com/') : 'https://github.com/conversun/fnos-apps';
  return base + '/releases?q=' + encodeURIComponent(a.slug || a.appname || '');
}
function stSrcName(a) {
  const s = ST.sources.find((x) => x.id === a.src);
  return (s && s.name) || a.src_name || '';
}

/* ---------------- 数据 ---------------- */

async function stLoad(force) {
  ST.loading = true;
  ST.error = '';
  stPaint();
  try {
    const d = await api('/api/appstore/list' + (force ? '?refresh=1' : ''));
    const cat = d.catalog || {};
    ST.apps = cat.apps || [];
    ST.sources = d.sources || [];
    ST.cached = !!d.cached;
    ST.arch = d.arch || '';
    ST.error = d.error || '';
  } catch (e) {
    ST.error = '应用源读取失败：' + e.message;
  } finally {
    ST.loading = false;
    stPaint();
  }
}

async function stLoadInstalled() {
  try {
    const d = await api('/api/appstore/installed');
    ST.installedApps = d.installed || [];
    ST.installed = d.versions || {};
    ST.cliAvailable = d.available !== false;
    const off = {};
    ST.installedApps.forEach((a) => {
      if (a.official) off[String(a.appname || '').toLowerCase()] = true;
    });
    ST.official = off;
  } catch (e) { /* 静默：已装信息拿不到不影响逛商店 */ }
}

async function stLoadConfig() {
  const d = await api('/api/appstore/config');
  ST.settings.sources = (d.sources || []).map((s) => ({
    id: s.id, name: s.name, url: s.url, enabled: s.enabled !== false,
    count: s.count || 0, ok: !!s.ok, error: s.error || '', fetched_at: s.fetched_at || '',
    builtin: !!s.builtin,
  }));
  ST.settings.proxyUrl = d.proxy_url || '';
  ST.settings.sync = d.sync_interval_mins || 30;
  ST.settings.autoDelete = d.auto_delete_pkg !== false;
  ST.settings.autoUpdate = !!d.auto_update_apps;
}

/* ---------------- 过滤与分页 ---------------- */

function stFiltered() {
  const kw = ST.keyword.trim().toLowerCase();
  return ST.apps.filter((a) => {
    if (ST.category !== 'all' && (a.category || 'other') !== ST.category) return false;
    if (ST.appType !== 'all' && a.app_type !== ST.appType) return false;
    if (ST.platform !== 'all' && !(a.platforms || []).includes(ST.platform)) return false;
    if (kw) {
      const hay = ((a.display_name || '') + ' ' + (a.description || '') + ' ' + (a.slug || '') + ' ' + stSrcName(a)).toLowerCase();
      if (hay.indexOf(kw) < 0) return false;
    }
    return true;
  });
}
function stPageCount(n) { return Math.max(1, Math.ceil(n / ST_PAGE_SIZE)); }
function stPageNow(n) { return Math.min(Math.max(ST.page || 1, 1), stPageCount(n)); }

/* ---------------- 页面 ---------------- */

PAGES.apps = async (view) => {
  ST.page = 1;
  ST.detail = null;
  view.innerHTML = pageHead('应用商店', '软件源里的飞牛应用，装包走应用中心', `
      <button class="btn btn-sm" data-act="st-refresh">${ico('refresh', 13)}刷新清单</button>
      <button class="btn btn-sm" data-act="st-settings">${ico('settings', 13)}软件源</button>`)
    + `<div class="panel" style="border-radius:0 0 8px 8px;border-top:none"><div class="panel-body" id="stBody">
        <div class="tabs" id="stTabs"></div>
        <div id="stTabStore">
          <div class="store-toolbar">
            <div class="store-search">
              ${ico('search', 15)}
              <input type="text" id="stSearch" placeholder="搜索应用名称或描述" value="${esc(ST.keyword)}">
            </div>
            <div class="store-filters">
              <select id="stType">
                <option value="all">全部类型</option>
                <option value="native">原生</option>
                <option value="docker">Docker</option>
              </select>
              <select id="stPlatform">
                <option value="all">全部平台</option>
                <option value="x86">x86</option>
                <option value="arm">arm</option>
              </select>
              <div class="store-view-toggle">
                <button class="view-btn" data-act="st-view" data-view="grid" title="方块视图">${ico('grid', 15)}</button>
                <button class="view-btn" data-act="st-view" data-view="list" title="列表视图">${ico('list', 15)}</button>
              </div>
            </div>
          </div>
          <div class="store-cats" id="stCats"></div>
          <div id="stListWrap"></div>
          <div class="conn-pager" id="stPager"></div>
        </div>
        <div id="stTabInst" style="display:none">
          <div id="stOpBar"></div>
          <div id="stInstWrap"></div>
        </div>
      </div></div><div id="stModal"></div>`;

  $('#stType').value = ST.appType;
  $('#stPlatform').value = ST.platform;
  stPaint();
  await Promise.all([stLoad(false), stLoadInstalled()]);
  // 两个请求并行，谁后回来都得重画一次：否则「已安装」角标会停在 0
  stPaint();
};

function stPaint() {
  const tabs = $('#stTabs');
  if (!tabs) return;
  const storeN = ST.apps.length;
  const instN = stInstalledRows().length;
  tabs.innerHTML = `
    <div class="tab ${ST.tab === 'store' ? 'active' : ''}" data-act="st-tab" data-tab="store">应用市场（${storeN}）</div>
    <div class="tab ${ST.tab === 'installed' ? 'active' : ''}" data-act="st-tab" data-tab="installed">已安装（${instN}）</div>`;
  const boxStore = $('#stTabStore');
  const boxInst = $('#stTabInst');
  if (boxStore) boxStore.style.display = ST.tab === 'store' ? '' : 'none';
  if (boxInst) boxInst.style.display = ST.tab === 'installed' ? '' : 'none';
  document.querySelectorAll('.view-btn').forEach((b) => b.classList.toggle('active', b.dataset.view === ST.view));
  stPaintList();
  stPaintInstalled();
}

function stInstalledRows() {
  const rows = ST.apps.filter((a) => stStatus(a) !== 'not_installed');
  // 软件源里没有、但本机确实装着的应用（自己 sideload 的、系统自带的），也要列出来
  const seen = {};
  rows.forEach((a) => { seen[String(a.appname || a.slug || '').toLowerCase()] = true; });
  const extra = ST.installedApps
    .filter((a) => !seen[String(a.appname || '').toLowerCase()])
    .map((a) => ({
      slug: a.appname, appname: a.appname, display_name: a.display_name || a.appname,
      version: a.version, fpk_version: a.version,
      description: a.status === 'running' ? '正在运行' : '已安装',
      app_type: 'native', icon_url: '', service_port: a.service_port, __local: true,
    }));
  return rows.concat(extra);
}

function stPaintList() {
  const cats = $('#stCats');
  const wrap = $('#stListWrap');
  const pager = $('#stPager');
  if (!cats || !wrap) return;

  if (ST.loading && !ST.apps.length) {
    cats.innerHTML = '';
    wrap.innerHTML = `<div class="state-box"><div class="state-spin"></div>
      <div class="state-title">正在加载软件源…</div>
      <div class="state-desc">首次加载会从软件源拉应用清单，网络慢时可能要几秒。</div></div>`;
    if (pager) pager.innerHTML = '';
    return;
  }

  const counts = {};
  ST.apps.forEach((a) => { const c = a.category || 'other'; counts[c] = (counts[c] || 0) + 1; });
  cats.innerHTML = ST_CATS.map((c) => {
    const n = c.id === 'all' ? ST.apps.length : (counts[c.id] || 0);
    return `<div class="store-cat ${ST.category === c.id ? 'active' : ''}" data-act="st-cat" data-cat="${c.id}">${c.label}<span class="store-cat-count">${n}</span></div>`;
  }).join('');

  const list = stFiltered();
  if (!list.length) {
    wrap.innerHTML = ST.error
      ? `<div class="state-box"><div class="state-ico">${ico('alert', 22)}</div>
          <div class="state-title">应用清单还没拉到</div>
          <div class="state-desc">${esc(ST.error)}</div>
          <div class="state-actions"><button class="btn" data-act="st-refresh">重试</button></div></div>`
      : `<div class="state-box"><div class="state-ico">${ico('search', 22)}</div>
          <div class="state-title">没有符合条件的应用</div>
          <div class="state-desc">试着换个关键词，或把分类 / 类型 / 平台筛选切回「全部」。</div>
          <div class="state-actions"><button class="btn" data-act="st-reset">清空筛选条件</button></div></div>`;
    if (pager) pager.innerHTML = '';
    return;
  }

  const total = stPageCount(list.length);
  const now = stPageNow(list.length);
  const slice = list.slice((now - 1) * ST_PAGE_SIZE, now * ST_PAGE_SIZE);

  wrap.innerHTML = ST.view === 'grid' ? `<div class="store-grid">${slice.map(stCard).join('')}</div>`
    : `<div class="store-list">${slice.map(stRow).join('')}</div>`;
  if (pager) {
    pager.innerHTML = `<span class="list-note">第 ${now} / ${total} 页 · 共 ${list.length} 个应用</span>
      <span class="conn-pager-btns">
        <button class="sf-act" data-act="st-page" data-page="${now - 1}" ${now <= 1 ? 'disabled' : ''}>上一页</button>
        <button class="sf-act" data-act="st-page" data-page="${now + 1}" ${now >= total ? 'disabled' : ''}>下一页</button>
      </span>`;
  }
}

function stTags(a) {
  const out = [];
  const src = stSrcName(a);
  if (src && !a.__local) {
    out.push(`<span class="tag tag-store-src" title="来自软件源 ${esc(src)}">${ico('store', 10)}${esc(src)}</span>`);
  }
  out.push(`<span class="tag tag-plain">${stCatLabel(a.category)}</span>`);
  out.push(`<span class="tag ${a.app_type === 'docker' ? 'tag-warn' : 'tag-brand'}">${stTypeLabel(a.app_type)}</span>`);
  out.push(`<span class="store-ver">v${esc(a.version || '')}</span>`);
  return out.join('');
}

function stOpInline(a) {
  const op = ST.op;
  if (!op.running || op.slug !== a.slug) return '';
  return `<div class="store-op-inline"><div class="progress"><i style="width:${Math.round(op.pct)}%"></i></div>
    <div class="store-op-inline-msg">${Math.round(op.pct)}% · ${esc(op.msg || '')}</div></div>`;
}

function stFootBtn(a) {
  const st = stStatus(a);
  if (!ST.cliAvailable) return '';
  if (st === 'not_installed') {
    return `<button class="btn btn-sm btn-primary" data-act="st-install" data-slug="${esc(a.slug)}" ${ST.op.running ? 'disabled' : ''}>安装</button>`;
  }
  return `<button class="btn btn-sm" data-act="st-uninstall" data-slug="${esc(a.slug)}" ${ST.op.running ? 'disabled' : ''}>卸载</button>`;
}

function stCard(a) {
  const st = stStatus(a);
  const badge = st === 'update' ? '<span class="store-status store-status-update">可更新</span>'
    : st === 'installed' ? '<span class="store-status store-status-installed">已安装</span>' : '';
  const src = stIconSrc(a);
  const icon = src
    ? `<img class="store-icon" src="${esc(src)}" alt="" loading="lazy" data-name="${esc(a.display_name)}" onerror="stIconErr(this)">`
    : `<span class="store-icon store-icon-ph">${esc((a.display_name || '?').slice(0, 1))}</span>`;
  return `<div class="store-card" data-act="st-detail" data-slug="${esc(a.slug)}">
      <div class="store-card-head">${icon}${badge}</div>
      <div class="store-body">
        <div class="store-name">${esc(a.display_name || a.appname)}</div>
        <div class="store-desc">${esc(a.description || '')}</div>
        <div class="store-meta">${stTags(a)}</div>
      </div>
      ${stOpInline(a)}
      <div class="store-foot"><span class="store-dl">↓ ${a.download_count || 0}</span>${stFootBtn(a)}</div>
    </div>`;
}

function stRow(a) {
  const st = stStatus(a);
  const badge = st === 'update' ? '<span class="store-status store-status-update">可更新</span>'
    : st === 'installed' ? '<span class="store-status store-status-installed">已安装</span>' : '';
  const src = stIconSrc(a);
  const icon = src
    ? `<img class="store-icon" src="${esc(src)}" alt="" loading="lazy" data-name="${esc(a.display_name)}" onerror="stIconErr(this)">`
    : `<span class="store-icon store-icon-ph">${esc((a.display_name || '?').slice(0, 1))}</span>`;
  return `<div class="store-row" data-act="st-detail" data-slug="${esc(a.slug)}">
      ${icon}
      <div class="store-row-main">
        <div class="store-row-name">${esc(a.display_name || a.appname)}${badge}${stTags(a)}</div>
        <div class="store-row-desc">${esc(a.description || '')}</div>
        ${stOpInline(a)}
      </div>
      <div class="store-row-side"><span class="store-dl">↓ ${a.download_count || 0}</span>${stFootBtn(a)}</div>
    </div>`;
}

/* ---------------- 已安装页 ---------------- */

function stPaintInstalled() {
  const bar = $('#stOpBar');
  const wrap = $('#stInstWrap');
  if (!wrap) return;
  const rows = stInstalledRows();
  const updAll = ST.apps.filter((a) => stStatus(a) === 'update');
  const upd = updAll.filter((a) => !stOfficial(a));
  const updOff = updAll.length - upd.length;

  if (bar) {
    bar.innerHTML = ST.op.running
      ? `<div class="store-opbar"><span class="store-opbar-t">${esc(ST.op.name || '应用')} · ${esc(stOpMsgClean())}</span>
          <span class="store-opbar-bar"><i style="width:${Math.round(ST.op.pct)}%"></i></span>
          <em>${Math.round(ST.op.pct)}%</em></div>`
      : '';
  }

  if (!rows.length) {
    wrap.innerHTML = `<div class="state-box"><div class="state-ico">${ico('store', 22)}</div>
      <div class="state-title">还没有安装任何应用</div>
      <div class="state-desc">从「应用市场」挑一个应用一键安装，安装记录与可更新状态会显示在这里。</div>
      <div class="state-actions"><button class="btn btn-primary" data-act="st-tab" data-tab="store">去应用市场看看</button></div></div>`;
    return;
  }

  wrap.innerHTML = `
    ${upd.length || updOff ? `<div class="card-head"><span class="card-sub">${upd.length ? `有 ${upd.length} 个应用可更新` : '没有可一键更新的应用'}${updOff ? `<span class="store-off-note">，另有 ${updOff} 个官方应用要到应用中心更新</span>` : ''}</span>
      ${upd.length ? `<button class="btn btn-sm btn-primary" data-act="st-upgrade-all" ${ST.op.running ? 'disabled' : ''}>${ico('down', 13)}一键更新所有（${upd.length}）</button>` : ''}</div>` : ''}
    ${ST.error && !ST.apps.length ? `<div class="hint store-local-hint">软件源暂时连不上（${esc(ST.error)}）。下面是本机已安装的应用，版本对比与更新检查要等源恢复。</div>` : ''}
    <div class="store-list">${rows.map(stInstRow).join('')}</div>`;
}

function stInstRow(a) {
  const st = stStatus(a);
  const off = stOfficial(a);
  const badge = st === 'update' ? '<span class="store-status store-status-update">可更新</span>'
    : st === 'installed' ? '<span class="store-status store-status-installed">已安装</span>' : '';
  const src = stIconSrc(a);
  const icon = src
    ? `<img class="store-icon" src="${esc(src)}" alt="" loading="lazy" data-name="${esc(a.display_name)}" onerror="stIconErr(this)">`
    : `<span class="store-icon store-icon-ph">${esc((a.display_name || '?').slice(0, 1))}</span>`;
  const port = Number(a.service_port) || 0;
  const href = port && [21, 22, 25, 53, 445, 3306, 5432, 6379].indexOf(port) < 0
    ? (port === 443 || port === 8443 ? 'https://' : 'http://') + location.hostname + ':' + port + '/' : '';
  const res = ST.opResult && ST.opResult.slug === a.slug
    ? `<span class="store-opres ${ST.opResult.ok ? 'ok' : 'bad'}">${esc(ST.opResult.text)}<i class="store-opres-x" data-act="st-dismiss">×</i></span>` : '';
  return `<div class="store-row" data-act="${a.__local ? 'st-noop' : 'st-detail'}" data-slug="${esc(a.slug)}">
      ${icon}
      <div class="store-row-main">
        <div class="store-row-name">${esc(a.display_name || a.appname)}
          <span class="tag tag-plain">${stTypeLabel(a.app_type)}</span>${off ? '<span class="tag tag-official" title="由飞牛官方应用中心安装，升级要走应用中心">官方商店</span>' : ''}${badge}
          <span class="store-ver">v${esc(a.fpk_version || a.version || '')}</span></div>
        <div class="store-row-desc">${esc(a.description || '')}</div>
        <div class="store-row-meta">
          ${a.category && /[^\x00-\x7F]/.test(a.category) ? `<span>${esc(a.category)}</span>` : ''}
          ${port ? `<span>端口 ${port}</span>` : ''}
          ${a.updated_at ? `<span>更新于 ${esc(String(a.updated_at).slice(0, 10))}</span>` : ''}
        </div>
        ${stOpInline(a)}
      </div>
      <div class="store-row-actions">
        ${res}
        ${href && !a.__local ? `<a class="btn btn-sm" href="${esc(href)}" target="_blank" rel="noopener" data-act="st-noop">打开</a>` : ''}
        ${st === 'update' ? `<button class="btn btn-sm btn-primary" data-act="st-upgrade" data-slug="${esc(a.slug)}" ${ST.op.running ? 'disabled' : ''}>更新</button>` : ''}
        ${ST.cliAvailable && !a.__local ? `<button class="btn btn-sm btn-danger" data-act="st-uninstall" data-slug="${esc(a.slug)}" ${ST.op.running ? 'disabled' : ''}>卸载</button>` : ''}
      </div>
    </div>`;
}

/* ---------------- 详情 / 设置 / 确认弹窗 ---------------- */

function stFind(slug) { return ST.apps.find((a) => a.slug === slug || a.appname === slug) || null; }

function stPaintModal() {
  const box = $('#stModal');
  if (!box) return;
  box.innerHTML = (ST.detail ? stDetailHtml(stFind(ST.detail)) : '')
    + (ST.settings.show ? stSettingsHtml() : '')
    + (ST.confirm ? stConfirmHtml() : '');
}

function stDetailHtml(a) {
  if (!a) return '';
  const st = stStatus(a);
  const src = stIconSrc(a);
  const icon = src
    ? `<img class="store-icon" src="${esc(src)}" alt="" data-name="${esc(a.display_name)}" onerror="stIconErr(this)">`
    : `<span class="store-icon store-icon-ph">${esc((a.display_name || '?').slice(0, 1))}</span>`;
  const actions = ST.cliAvailable ? `
    ${st === 'not_installed' ? `<button class="btn btn-primary" data-act="st-install" data-slug="${esc(a.slug)}" ${ST.op.running ? 'disabled' : ''}>${ST.op.running && ST.op.action === 'install' && ST.op.slug === a.slug ? '安装中…' : '安装'}</button>` : ''}
    ${st === 'update' ? `<button class="btn btn-primary" data-act="st-upgrade" data-slug="${esc(a.slug)}" ${ST.op.running ? 'disabled' : ''}>更新到 v${esc(a.fpk_version || a.version)}</button>` : ''}
    ${st !== 'not_installed' ? `<button class="btn btn-danger" data-act="st-uninstall" data-slug="${esc(a.slug)}" ${ST.op.running ? 'disabled' : ''}>卸载</button>` : ''}`
    : `<span class="store-cli-warn">当前环境没检测到应用中心命令行，无法在线安装/卸载，请手动到 GitHub 下载 .fpk。</span>`;

  return `<div class="mask" data-act="st-detail-close"><div class="store-detail" data-stop="1">
    <div class="store-detail-head">${icon}
      <div class="store-detail-titles">
        <div class="store-detail-name">${esc(a.display_name || a.appname)}</div>
        <div class="store-detail-ver">版本 ${esc(a.version || '')}${a.fpk_version && a.fpk_version !== a.version ? ` · 安装包 ${esc(a.fpk_version)}` : ''}</div>
      </div>
      <button class="store-detail-close" data-act="st-detail-close">✕</button>
    </div>
    <div class="store-detail-desc">${esc(a.description || '')}</div>
    <div class="store-detail-meta">
      <div class="store-detail-row"><span class="store-detail-key">软件源</span><span>${esc(stSrcName(a) || '内置')}</span></div>
      <div class="store-detail-row"><span class="store-detail-key">分类</span><span class="tag tag-plain">${stCatLabel(a.category)}</span></div>
      <div class="store-detail-row"><span class="store-detail-key">类型</span><span class="tag ${a.app_type === 'docker' ? 'tag-warn' : 'tag-brand'}">${stTypeLabel(a.app_type)}</span></div>
      <div class="store-detail-row"><span class="store-detail-key">平台</span><span>${esc((a.platforms || []).join(' / ').toUpperCase() || '—')}</span></div>
      ${a.service_port ? `<div class="store-detail-row"><span class="store-detail-key">默认端口</span><span>${a.service_port}</span></div>` : ''}
      <div class="store-detail-row"><span class="store-detail-key">下载量</span><span>${a.download_count || 0}</span></div>
    </div>
    ${a.post_install_note ? `<div class="hint hint-warn">${esc(a.post_install_note)}</div>` : ''}
    ${stOfficial(a) ? `<div class="hint hint-warn">这个应用是飞牛官方应用中心安装的。飞牛不允许用本地安装包覆盖升级，更新请到「应用中心 → 已安装」里操作。</div>` : ''}
    ${ST.op.running && ST.op.slug === a.slug ? `<div class="store-op-progress"><div class="progress"><i style="width:${Math.round(ST.op.pct)}%"></i></div>
      <div class="store-op-msg">${Math.round(ST.op.pct)}% · ${esc(ST.op.msg || '')}</div></div>` : ''}
    <div class="store-detail-actions">
      ${actions}
      <a class="btn" href="${esc(stReleaseUrl(a))}" target="_blank" rel="noopener" data-act="st-noop">前往 GitHub</a>
      ${a.homepage_url ? `<a class="btn" href="${esc(a.homepage_url)}" target="_blank" rel="noopener" data-act="st-noop">项目主页</a>` : ''}
    </div>
  </div></div>`;
}

function stSettingsHtml() {
  const s = ST.settings;
  return `<div class="mask" data-act="st-settings-close"><div class="store-detail store-settings" data-stop="1">
    <div class="store-detail-head">
      <div class="store-detail-titles"><div class="store-detail-name">应用商店设置</div></div>
      <button class="store-detail-close" data-act="st-settings-close">✕</button>
    </div>

    <div class="settings-block">
      <div class="settings-label">软件源（可多个）</div>
      <div class="settings-hint" style="margin-bottom:8px">默认内置 fnOS Apps（conversun/fnos-apps），可以停用、删除，也可以再加自己的源。填 github 仓库地址或 apps.json 地址都行。</div>
      ${(s.sources || []).map((src, i) => `
        <div class="st-src ${src.enabled ? '' : 'off'}">
          <div class="st-src-main">
            <div class="st-src-name">${esc(src.name)}${src.builtin ? '<span class="tag tag-plain">内置</span>' : ''}</div>
            <div class="st-src-url">${esc(src.url)}</div>
            <div class="st-src-meta">
              ${src.enabled
                ? (src.ok ? `<span class="ok">${src.count} 个应用</span>` : `<span class="bad">${esc(src.error || '还没拉到清单')}</span>`)
                : '<span class="muted">已停用</span>'}
            </div>
          </div>
          <div class="st-src-acts">
            <div class="switch ${src.enabled ? 'on' : ''}" data-act="st-src-toggle" data-i="${i}"><i></i></div>
            <button class="btn btn-sm" data-act="st-src-del" data-i="${i}">删除</button>
          </div>
        </div>`).join('') || '<div class="settings-hint">还没有软件源</div>'}
      <div class="settings-add">
        <input type="text" id="stNewSrc" placeholder="例如 https://github.com/owner/repo 或 …/apps.json" value="${esc(s.newSource)}">
        <button class="btn btn-sm" data-act="st-src-add">${ico('plus', 13)}添加</button>
      </div>
      ${s.err ? `<div class="hint hint-warn" style="margin-top:8px">${esc(s.err)}</div>` : ''}
    </div>

    <div class="settings-block">
      <div class="settings-label">下载代理地址</div>
      <input type="text" id="stProxy" placeholder="可选，如 http://127.0.0.1:7890" value="${esc(s.proxyUrl)}">
      <div class="settings-hint">留空则直连；拉索引与下安装包都会用它。</div>
    </div>

    <div class="settings-block">
      <div class="settings-label">源同步间隔（分钟）</div>
      <input type="number" id="stSync" min="1" max="1440" value="${s.sync}">
    </div>

    <div class="settings-block settings-switch-row">
      <div><div class="settings-label" style="margin:0">安装后自动删除安装包</div>
        <div class="settings-hint">关闭则把 .fpk 留在数据目录 pkgs/ 下</div></div>
      <div class="switch ${s.autoDelete ? 'on' : ''}" data-act="st-toggle-auto-del"><i></i></div>
    </div>
    <div class="settings-block settings-switch-row">
      <div><div class="settings-label" style="margin:0">应用自动更新</div>
        <div class="settings-hint">开关先留着，自动更新任务后续版本接上；现在只在「已安装」里提示可更新。</div></div>
      <div class="switch ${s.autoUpdate ? 'on' : ''}" data-act="st-toggle-auto-upd"><i></i></div>
    </div>

    <div class="store-detail-actions">
      <button class="btn" data-act="st-settings-close">取消</button>
      <button class="btn btn-primary" data-act="st-settings-save" ${s.saving ? 'disabled' : ''}>${s.saving ? '保存中…' : '保存'}</button>
    </div>
  </div></div>`;
}

function stConfirmHtml() {
  const c = ST.confirm;
  const body = esc(c.text).replace(/\n/g, '<br>');
  const btns = c.tip
    ? `<button class="btn btn-primary" data-act="st-confirm-no">${esc(c.ok || '知道了')}</button>`
    : `<button class="btn" data-act="st-confirm-no">取消</button>
      <button class="btn ${c.danger ? 'btn-danger' : 'btn-primary'}" data-act="st-confirm-yes">确定</button>`;
  return `<div class="mask" data-act="st-confirm-no"><div class="dialog" data-stop="1">
    <div class="dialog-title">${esc(c.title)}</div>
    <div class="dialog-body">${body}</div>
    <div class="dialog-btns">${btns}</div>
  </div></div>`;
}

/* ---------------- 操作 ---------------- */

function stOpMsgClean() {
  return String(ST.op.msg || '').replace(/[\s·]*\d{1,3}%\s*$/, '');
}

async function stRunOp(action, a) {
  if (ST.op.running || !a) return;
  ST.op = { running: true, id: '', pct: 0, msg: '正在提交…', action, slug: a.slug, name: a.display_name };
  ST.opResult = null;
  stPaint();
  stPaintModal();
  const label = { install: '安装', uninstall: '卸载', upgrade: '更新' }[action];
  try {
    const d = await api('/api/appstore/' + action, { method: 'POST', body: JSON.stringify({ slug: a.slug, src: a.src || '' }) });
    ST.op.id = d.task_id;
    await stPoll(d.task_id, (t) => {
      ST.op.pct = t.pct || 0;
      ST.op.msg = t.msg || '';
      stPaintOp();
    });
    ST.opResult = { slug: a.slug, ok: true, text: `${label}成功` };
    toast(`${label}完成：${a.display_name}`);
    ST.detail = null;
    await Promise.all([stLoadInstalled(), stLoad(false)]);
  } catch (e) {
    ST.opResult = { slug: a.slug, ok: false, text: `${label}失败：` + e.message };
    toast(`${label}失败：` + e.message);
  } finally {
    ST.op.running = false;
    stPaint();
    stPaintModal();
    setTimeout(() => {
      if (ST.opResult && ST.opResult.slug === a.slug) { ST.opResult = null; stPaintInstalled(); }
    }, 120000);
  }
}

function stPoll(id, onTick) {
  return new Promise((resolve, reject) => {
    const t0 = Date.now();
    stTimer = setInterval(async () => {
      try {
        const j = await api('/api/appstore/task?id=' + encodeURIComponent(id));
        onTick(j);
        if (j.state === 'done') { clearInterval(stTimer); stTimer = null; resolve(j); return; }
        if (j.state === 'failed') { clearInterval(stTimer); stTimer = null; reject(new Error(j.err || '任务失败')); return; }
      } catch (e) {
        // 单次取不到不算失败，任务进度接口偶尔会被 nginx 缓冲卡住
      }
      if (Date.now() - t0 > 20 * 60 * 1000) {
        clearInterval(stTimer); stTimer = null;
        reject(new Error('任务超时，请到应用中心看结果'));
      }
    }, 1000);
  });
}

function stPaintOp() {
  const bar = $('#stOpBar');
  if (bar && ST.op.running) {
    bar.innerHTML = `<div class="store-opbar"><span class="store-opbar-t">${esc(ST.op.name || '应用')} · ${esc(stOpMsgClean())}</span>
      <span class="store-opbar-bar"><i style="width:${Math.round(ST.op.pct)}%"></i></span>
      <em>${Math.round(ST.op.pct)}%</em></div>`;
  }
  document.querySelectorAll('.store-op-inline').forEach((el) => {
    const card = el.closest('[data-slug]');
    if (!card || card.dataset.slug !== ST.op.slug) return;
    const i = el.querySelector('.progress i');
    const m = el.querySelector('.store-op-inline-msg');
    if (i) i.style.width = Math.round(ST.op.pct) + '%';
    if (m) m.textContent = Math.round(ST.op.pct) + '% · ' + (ST.op.msg || '');
  });
}

/* ---------------- 事件 ---------------- */

document.addEventListener('input', (e) => {
  const t = e.target;
  if (!t || !t.id) return;
  if (t.id === 'stSearch') { ST.keyword = t.value; ST.page = 1; stPaintList(); }
  else if (t.id === 'stNewSrc') { ST.settings.newSource = t.value; }
});

document.addEventListener('change', (e) => {
  const t = e.target;
  if (!t || !t.id) return;
  if (t.id === 'stType') { ST.appType = t.value; ST.page = 1; stPaintList(); }
  else if (t.id === 'stPlatform') { ST.platform = t.value; ST.page = 1; stPaintList(); }
});

document.addEventListener('click', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (!act.startsWith('st-')) return;
  if (act === 'st-noop') return;

  if (act === 'st-tab') {
    ST.tab = el.dataset.tab;
    stPaint();
    return;
  }
  if (act === 'st-view') {
    ST.view = el.dataset.view;
    stPaint();
    return;
  }
  if (act === 'st-cat') {
    ST.category = el.dataset.cat;
    ST.page = 1;
    stPaintList();
    return;
  }
  if (act === 'st-page') {
    ST.page = Math.max(1, parseInt(el.dataset.page, 10) || 1);
    stPaintList();
    return;
  }
  if (act === 'st-reset') {
    ST.keyword = ''; ST.category = 'all'; ST.appType = 'all'; ST.platform = 'all'; ST.page = 1;
    const s = $('#stSearch'); if (s) s.value = '';
    const t = $('#stType'); if (t) t.value = 'all';
    const p = $('#stPlatform'); if (p) p.value = 'all';
    stPaintList();
    return;
  }
  if (act === 'st-refresh') {
    await Promise.all([stLoad(true), stLoadInstalled()]);
    toast('应用清单已刷新');
    return;
  }
  if (act === 'st-detail') {
    const row = e.target.closest('[data-slug]');
    ST.detail = (row && row.dataset.slug) || null;
    stPaintModal();
    return;
  }
  if (act === 'st-detail-close') {
    if (el.classList.contains('mask') && e.target !== el) return;
    ST.detail = null;
    stPaintModal();
    return;
  }
  if (act === 'st-dismiss') {
    ST.opResult = null;
    stPaintInstalled();
    return;
  }
  if (act === 'st-install' || act === 'st-uninstall' || act === 'st-upgrade') {
    const a = stFind(el.dataset.slug);
    if (!a) return;
    const isOff = stOfficial(a);
    if (act === 'st-upgrade' && isOff) {
      // 官方商店装的应用：应用中心一律拒绝本地包覆盖（10371），别让用户白等一场
      ST.confirm = {
        tip: true, ok: '知道了',
        title: '这是官方商店的应用',
        text: `「${a.display_name}」由飞牛官方应用中心安装，飞牛不允许用本地安装包覆盖升级，面板也装不了这个更新。\n请打开飞牛桌面 →「应用中心」→「已安装」，找到它再点更新。`,
      };
    } else if (act === 'st-install') {
      ST.confirm = { title: '安装应用', text: `将下载并安装「${a.display_name}」v${a.fpk_version || a.version}。首次安装约 1~3 分钟，期间请勿关闭页面。确认继续？`, danger: false, run: () => stRunOp('install', a) };
    } else if (act === 'st-upgrade') {
      ST.confirm = { title: '升级应用', text: `将把「${a.display_name}」原地升级到 v${a.fpk_version || a.version}（保留数据）。确认继续？`, danger: false, run: () => stRunOp('upgrade', a) };
    } else {
      ST.confirm = { title: '卸载应用', text: `将卸载「${a.display_name}」。应用数据会保留（要彻底删数据请到飞牛应用中心）。确认卸载？`, danger: true, run: () => stRunOp('uninstall', a) };
    }
    stPaintModal();
    return;
  }
  if (act === 'st-upgrade-all') {
    const list = ST.apps.filter((a) => stStatus(a) === 'update' && !stOfficial(a));
    if (!list.length) { toast('没有可一键更新的应用'); return; }
    ST.confirm = {
      title: '一键更新', text: `将依次更新 ${list.length} 个应用，期间请勿关闭页面。确认继续？`, danger: false,
      run: async () => {
        let ok = 0; let bad = 0;
        for (let i = 0; i < list.length; i += 1) {
          const a = list[i];
          ST.op = { running: true, id: '', pct: 0, msg: `正在更新 ${i + 1}/${list.length}：${a.display_name}`, action: 'upgrade', slug: a.slug, name: a.display_name };
          stPaint();
          try {
            const d = await api('/api/appstore/upgrade', { method: 'POST', body: JSON.stringify({ slug: a.slug, src: a.src || '' }) });
            ST.op.id = d.task_id;
            await stPoll(d.task_id, (t) => {
              ST.op.pct = t.pct || 0;
              ST.op.msg = `更新 ${i + 1}/${list.length}：${a.display_name} · ${t.msg || ''}`;
              stPaintOp();
            });
            ok += 1;
          } catch (err) {
            bad += 1;
            toast(`${a.display_name} 更新失败：` + err.message);
          }
        }
        ST.op.running = false;
        await Promise.all([stLoadInstalled(), stLoad(false)]);
        stPaint();
        toast(`一键更新完成：成功 ${ok} 个${bad ? '，失败 ' + bad + ' 个' : ''}`);
      },
    };
    stPaintModal();
    return;
  }
  if (act === 'st-confirm-yes') {
    const fn = ST.confirm && ST.confirm.run;
    ST.confirm = null;
    stPaintModal();
    if (fn) await fn();
    return;
  }
  if (act === 'st-confirm-no') {
    if (el.classList.contains('mask') && e.target !== el) return;
    ST.confirm = null;
    stPaintModal();
    return;
  }
  if (act === 'st-settings') {
    ST.settings.show = true;
    ST.settings.err = '';
    stPaintModal();
    try {
      await stLoadConfig();
      ST.settings.show = true;
      stPaintModal();
    } catch (err) {
      ST.settings.err = '读取设置失败：' + err.message;
      stPaintModal();
    }
    return;
  }
  if (act === 'st-settings-close') {
    if (el.classList.contains('mask') && e.target !== el) return;
    ST.settings.show = false;
    stPaintModal();
    return;
  }
  if (act === 'st-src-toggle') {
    const i = parseInt(el.dataset.i, 10);
    const s = ST.settings.sources[i];
    if (s) { s.enabled = !s.enabled; stPaintModal(); }
    return;
  }
  if (act === 'st-src-del') {
    const i = parseInt(el.dataset.i, 10);
    ST.settings.sources.splice(i, 1);
    stPaintModal();
    return;
  }
  if (act === 'st-src-add') {
    const inp = $('#stNewSrc');
    const v = (inp && inp.value || '').trim();
    if (!v) { toast('先填一个地址'); return; }
    if (ST.settings.sources.some((s) => s.url === v)) { toast('这个源已经在列表里了'); return; }
    ST.settings.sources.push({ id: '', name: v, url: v, enabled: true, count: 0, ok: false, error: '', builtin: false });
    ST.settings.newSource = '';
    stPaintModal();
    return;
  }
  if (act === 'st-toggle-auto-del') {
    ST.settings.autoDelete = !ST.settings.autoDelete;
    stPaintModal();
    return;
  }
  if (act === 'st-toggle-auto-upd') {
    ST.settings.autoUpdate = !ST.settings.autoUpdate;
    stPaintModal();
    return;
  }
  if (act === 'st-settings-save') {
    ST.settings.saving = true;
    const proxyEl = $('#stProxy');
    const syncEl = $('#stSync');
    if (proxyEl) ST.settings.proxyUrl = proxyEl.value.trim();
    if (syncEl) ST.settings.sync = parseInt(syncEl.value, 10) || 30;
    stPaintModal();
    try {
      await api('/api/appstore/config', {
        method: 'POST',
        body: JSON.stringify({
          sources: ST.settings.sources.map((s) => ({ name: s.name, url: s.url, enabled: !!s.enabled })),
          proxy_url: ST.settings.proxyUrl,
          sync_interval_mins: ST.settings.sync,
          auto_delete_pkg: ST.settings.autoDelete,
          auto_update_apps: ST.settings.autoUpdate,
        }),
      });
      ST.settings.show = false;
      ST.settings.saving = false;
      stPaintModal();
      toast('设置已保存，正在按新源重新拉取');
      await stLoad(true);
    } catch (err) {
      ST.settings.saving = false;
      ST.settings.err = '保存失败：' + err.message;
      stPaintModal();
    }
    return;
  }
});

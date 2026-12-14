/* Docker 管理页：概览 / 容器 / Compose / 镜像 / 网络 / 操作记录 / 设置
   前缀统一用 dkm-，避免和硬盘存储的 dk- 撞样式 */
'use strict';

const DKM_TABS = [
  ['overview', '概览', 'grid'],
  ['containers', '容器', 'layers'],
  ['compose', 'Compose', 'terminal'],
  ['images', '镜像', 'down'],
  ['networks', '网络', 'globe'],
  ['ops', '日志', 'file'],
  ['settings', '设置', 'settings'],
];

const DKM_CATALOG = [
  { n: 'nginx', d: 'Nginx 反向代理', c: '基础', refs: ['nginx:alpine', 'nginx:stable'] },
  { n: 'redis', d: 'Redis 缓存', c: '基础', refs: ['redis:7-alpine', 'redis:latest'] },
  { n: 'mysql', d: 'MySQL 数据库', c: '数据库', refs: ['mysql:8', 'mysql:8.4'] },
  { n: 'postgres', d: 'PostgreSQL', c: '数据库', refs: ['postgres:16-alpine', 'postgres:17'] },
  { n: 'mongo', d: 'MongoDB', c: '数据库', refs: ['mongo:7', 'mongo:latest'] },
  { n: 'mariadb', d: 'MariaDB', c: '数据库', refs: ['mariadb:11'] },
  { n: 'memcached', d: 'Memcached', c: '数据库', refs: ['memcached:alpine'] },
  { n: 'minio', d: 'MinIO 对象存储', c: '存储', refs: ['minio/minio:latest'] },
  { n: 'nextcloud', d: 'Nextcloud 网盘', c: '存储', refs: ['nextcloud:stable'] },
  { n: 'immich', d: 'Immich 相册', c: '媒体', refs: ['ghcr.io/immich-app/immich-server:release'] },
  { n: 'jellyfin', d: 'Jellyfin 影音', c: '媒体', refs: ['jellyfin/jellyfin:latest'] },
  { n: 'emby', d: 'Emby 影音', c: '媒体', refs: ['emby/embyserver:latest'] },
  { n: 'navidrome', d: 'Navidrome 音乐', c: '媒体', refs: ['deluan/navidrome:latest'] },
  { n: 'qbittorrent', d: 'qBittorrent 下载', c: '下载', refs: ['linuxserver/qbittorrent:latest'] },
  { n: 'transmission', d: 'Transmission', c: '下载', refs: ['linuxserver/transmission:latest'] },
  { n: 'alist', d: 'AList 网盘聚合', c: '存储', refs: ['xhofe/alist:latest'] },
  { n: 'homeassistant', d: 'Home Assistant', c: '智能家居', refs: ['homeassistant/home-assistant:stable'] },
  { n: 'nodered', d: 'Node-RED', c: '智能家居', refs: ['nodered/node-red:latest'] },
  { n: 'frigate', d: 'Frigate 监控', c: '监控', refs: ['ghcr.io/blakeblackshear/frigate:stable'] },
  { n: 'portainer', d: 'Portainer 面板', c: '工具', refs: ['portainer/portainer-ce:latest'] },
  { n: 'watchtower', d: 'Watchtower 自动更新', c: '工具', refs: ['containrrr/watchtower:latest'] },
  { n: 'code-server', d: 'code-server', c: '工具', refs: ['codercom/code-server:latest'] },
  { n: 'gitea', d: 'Gitea 代码托管', c: '开发', refs: ['gitea/gitea:latest'] },
  { n: 'mysql-backup', d: '数据库备份', c: '工具', refs: ['databack/mysql-backup:latest'] },
];

function dkTabFromHash() {
  const m = (location.hash || '').match(/[?&]tab=([a-z]+)/);
  const t = m ? m[1] : 'overview';
  return DKM_TABS.some((x) => x[0] === t) ? t : 'overview';
}

function dkmState() {
  if (!S.dkm) {
    S.dkm = {
      tab: dkTabFromHash(),
      q: '',
      filter: 'all',
      sub: 'local',           // 镜像页签：local / catalog
      catQ: '',
      open: {},               // 展开的容器
      detail: {},             // id -> 详情
      projOpen: {},           // 展开的项目
      yaml: {},               // 项目名 -> 草稿
      file: {},               // 项目名 -> 编排文件路径
      data: {},
      pull: null,             // { ref, job, msg, pct, state }
      newCtr: null,           // 新建容器表单
      logs: null,             // { id, name, text }
      mirrorEdit: null,       // { id, name, url }
      confirm: null,          // { title, text, run }
      busy: '',
      err: '',
      at: '',
    };
  }
  S.dkm.tab = dkTabFromHash();
  return S.dkm;
}

/* ---------------- 页面入口 ---------------- */

PAGES.docker = async (view) => {
  const st = dkmState();
  st.err = '';
  view.innerHTML = `
    <div class="sf-bar dkm-head">
      <div class="sf-host">
        <span class="dkm-hico">${ico('docker', 18)}</span>
        <span class="sf-name" style="font-size:15px">Docker</span>
        <span class="sf-11" id="dkmSub">正在读取 Docker 状态…</span>
      </div>
      <div class="sf-acts">
        <button class="sf-btn" data-act="dk-refresh">${ico('refresh', 14)}刷新</button>
      </div>
    </div>
    <div id="dkmTabs" class="dkm-tabs"></div>
    <div id="dkmBody"><div class="card"><div class="empty">正在读取 Docker…</div></div></div>
    <div id="dkmModal"></div>`;
  await dkLoad(true);
  pollStart('docker', 4000, () => {
    if (!document.getElementById('dkmBody')) { pollStop('docker'); return; }
    if (st.tab === 'containers' || st.tab === 'overview') dkTick().catch(() => {});
    if (st.pull && st.pull.job) dkPollPull().catch(() => {});
  });
};

async function dkLoad(full) {
  const st = dkmState();
  try {
    if (st.tab === 'overview') {
      st.data.overview = await api('/api/docker/overview');
    } else if (st.tab === 'containers') {
      st.data.containers = await api('/api/docker/containers');
    } else if (st.tab === 'compose') {
      st.data.projects = await api('/api/docker/projects');
    } else if (st.tab === 'images') {
      st.data.images = await api('/api/docker/images');
    } else if (st.tab === 'networks') {
      st.data.networks = await api('/api/docker/networks');
    } else if (st.tab === 'ops') {
      st.data.ops = await api('/api/docker/ops?limit=80');
    } else if (st.tab === 'settings') {
      st.data.settings = await api('/api/docker/settings');
    }
    if (full) st.at = new Date().toTimeString().slice(0, 8);
    dkPaint();
    // 镜像页的标签来自更新检查：缓存过期就在后台核一轮，不阻塞界面
    if (st.tab === 'images' && st.sub === 'local') dkUpdAuto();
  } catch (e) {
    const box = document.getElementById('dkmBody');
    if (box) box.innerHTML = `<div class="card"><div class="empty">读取失败：${esc(e.message)}</div></div>`;
  }
}

/* 轮询只更新读数，不整页重绘（避免展开状态被重置、输入被打断） */
async function dkTick() {
  const st = dkmState();
  const d = await api('/api/docker/containers');
  st.data.containers = d;
  const sub = document.getElementById('dkmSub');
  if (sub) sub.textContent = dkSubText(d);
  if (st.tab === 'containers') {
    document.querySelectorAll('[data-ck]').forEach((el) => {
      const c = (d.containers || []).find((x) => x.id === el.dataset.ck);
      if (!c) return;
      const k = el.dataset.k;
      if (k === 'cpu') el.innerHTML = dkCpuHtml(c);
      if (k === 'mem') el.innerHTML = dkMemHtml(c);
      if (k === 'net') el.innerHTML = dkNetHtml(c);
      if (k === 'state') el.innerHTML = dkStatePill(c);
    });
  } else {
    st.data.overview = await api('/api/docker/overview');
    dkPaintOverviewNums();
  }
}

function dkSubText(d) {
  const st = dkmState();
  const o = st.data.overview;
  if (o && o.info) {
    const total = (o.info && o.info.containers) || (d && d.total) || 0;
    const running = (o.state && o.state.running) || (d && d.running) || 0;
    return `Engine ${o.info.version} · ${running}/${total} 运行 · ${o.info.images} 镜像`;
  }
  // 读不到 Docker 时不要显示 "undefined/undefined 容器运行中"
  if (o && !o.available) {
    const s = o.dk_state || '';
    return s === 'none' ? '没有安装 Docker' : s === 'deny' ? '当前账号没有 docker.sock 权限' : 'Docker 没有在运行';
  }
  if (d && d.total !== undefined) return `${d.running || 0}/${d.total || 0} 容器运行中`;
  return '';
}

/* ---------------- 渲染骨架 ---------------- */

function dkPaint() {
  const st = dkmState();
  const tabs = document.getElementById('dkmTabs');
  const body = document.getElementById('dkmBody');
  const sub = document.getElementById('dkmSub');
  if (!body) return;
  const o = st.data.overview;
  const c = st.data.containers;
  if (sub) sub.textContent = o ? dkSubText(c) : (c ? dkSubText(c) : dkSubText(null));

  const counts = {
    containers: (c && c.total) || (o && o.info && o.info.containers) || 0,
    compose: (st.data.projects && st.data.projects.count) || (o && o.projects && o.projects.count) || 0,
    images: (st.data.images && st.data.images.count) || (o && o.info && o.info.images) || 0,
  };
  if (tabs) {
    tabs.innerHTML = DKM_TABS.map(([k, name, ic]) => {
      let n = '';
      if (k === 'containers' && counts.containers) n = `<span class="dkm-n">${counts.containers}</span>`;
      if (k === 'compose' && counts.compose) n = `<span class="dkm-n">${counts.compose}</span>`;
      if (k === 'images' && counts.images) n = `<span class="dkm-n">${counts.images}</span>`;
      if (k === 'settings' && o && o.mirrors && o.mirrors.dead) n = `<span class="dkm-n warn">${o.mirrors.dead}</span>`;
      return `<div class="dkm-tab ${st.tab === k ? 'active' : ''}" data-act="dk-tab" data-tab="${k}">${ico(ic, 14)}<span>${name}</span>${n}</div>`;
    }).join('');
  }

  if (st.tab === 'overview') body.innerHTML = dkOverview(st);
  else if (st.tab === 'containers') body.innerHTML = dkContainers(st);
  else if (st.tab === 'compose') body.innerHTML = dkCompose(st);
  else if (st.tab === 'images') body.innerHTML = dkImages(st);
  else if (st.tab === 'networks') body.innerHTML = dkNetworks(st);
  else if (st.tab === 'ops') body.innerHTML = dkOps(st);
  else if (st.tab === 'settings') body.innerHTML = dkSettings(st);
  dkPaintModal();
}

/* ---------------- 概览 ---------------- */

function dkOverview(st) {
  const d = st.data.overview;
  if (!d) return '<div class="card"><div class="empty">正在读取 Docker 概览…</div></div>';
  if (!d.available) return dkNoDocker(d);
  const info = d.info || {};
  const stt = d.state || {};
  const df = d.df || {};
  const proj = d.projects || {};
  const mir = d.mirrors || {};

  const kpiState = stt.unhealthy ? `<em class="warn">${stt.unhealthy} 个不健康</em>`
    : stt.zombie ? `<em class="warn">${stt.zombie} 个未启动</em>`
      : '<em class="ok">正常</em>';

  const kpis = `
    <div class="dkm-kpis">
      <div class="dkm-kpi ${stt.unhealthy || stt.zombie ? 'warn' : ''}">
        <div class="dkm-kpi-h"><span class="dkm-kpi-ic ic-ctr">${ico('layers', 14)}</span>容器${kpiState}</div>
        <div class="dkm-kpi-v">${stt.running || 0}<small>/${info.containers || 0}</small></div>
        <div class="dkm-kpi-f">${stt.stopped ? '已停止 ' + stt.stopped + ' 个' : '全部在运行'}</div>
      </div>
      <div class="dkm-kpi">
        <div class="dkm-kpi-h"><span class="dkm-kpi-ic ic-cmp">${ico('terminal', 14)}</span>编排项目</div>
        <div class="dkm-kpi-v">${proj.count || 0}<small> 个</small></div>
        <div class="dkm-kpi-f">compose ${esc(proj.compose || '未安装')}</div>
      </div>
      <div class="dkm-kpi">
        <div class="dkm-kpi-h"><span class="dkm-kpi-ic ic-img">${ico('down', 14)}</span>镜像${df.images_reclaimable ? `<em>可回收 ${fmtBytes(df.images_reclaimable)}</em>` : ''}</div>
        <div class="dkm-kpi-v">${fmtBytes(df.images || 0)}</div>
        <div class="dkm-kpi-f">${df.image_count || 0} 个镜像</div>
      </div>
      <div class="dkm-kpi">
        <div class="dkm-kpi-h"><span class="dkm-kpi-ic ic-bld">${ico('wrench', 14)}</span>构建缓存${df.build_reclaimable ? `<em>可回收 ${fmtBytes(df.build_reclaimable)}</em>` : ''}</div>
        <div class="dkm-kpi-v">${fmtBytes(df.build_cache || 0)}</div>
        <div class="dkm-kpi-f">不影响正在运行的容器</div>
      </div>
    </div>`;

  const findings = (d.findings || []).length
    ? d.findings.map((f) => `
      <div class="dkm-find-row">
        <span class="dkm-find-ic ${f.level === 'warn' ? 'warn' : 'ok'}">${f.level === 'warn' ? '!' : '✓'}</span>
        <span class="dkm-find-tx">${esc(f.text)}</span>
        <a class="dkm-link" data-act="dk-goto-ctr" data-id="${esc(f.target || '')}" data-tab="${esc(f.tab || 'containers')}">去看看</a>
      </div>`).join('')
    : '<div class="dkm-empty-line">没有需要关注的容器，一切正常</div>';

  const s = d.storage || {};
  const parts = (s.parts || []).filter((p) => p.bytes > 0);
  const total = s.total || 0;
  const bar = parts.map((p) => `<i style="width:${total ? (p.bytes / total * 100).toFixed(2) : 0}%;background:${p.color}" title="${esc(p.label)} ${fmtBytes(p.bytes)}"></i>`).join('');
  const legend = (s.parts || []).map((p) => `<span class="dkm-lg"><i style="background:${p.color}"></i>${esc(p.label)} ${p.bytes ? fmtBytes(p.bytes) : '无'}</span>`).join('');

  const rows = (s.rows || []).map((r) => `
    <div class="dkm-st-row">
      <span class="dkm-st-k">${esc(r.label)}</span>
      <span class="dkm-st-v">${r.size ? fmtBytes(r.size) : '—'}</span>
      <span class="dkm-st-r">${r.reclaim ? fmtBytes(r.reclaim) : '—'}</span>
      <span class="dkm-st-n">${esc(r.note)}</span>
    </div>`).join('');

  const upd = d.updates || {};
  // 更新检查结果：每行一个镜像，右侧是状态标签，悬停看原因与用的哪个源
  const updTag = {
    latest: ['ok', '最新'], update: ['warn', '有更新'],
    local: ['plain', '本地'], unreachable: ['bad', '连不上'], auth: ['blue', '需登录'],
  };
  const updRows = (upd.detail || []).map((it) => {
    const [cls, txt] = updTag[it.status] || ['plain', it.status || '未知'];
    const tip = [it.note, it.source ? '源：' + it.source : '', it.ms ? it.ms + ' ms' : '']
      .filter(Boolean).join(' · ');
    return `<div class="dkm-upd-row" title="${esc(tip)}">
      <span class="dkm-upd-ref mono">${esc(it.ref)}</span>
      ${it.source ? `<span class="dkm-upd-src">${esc(it.source)}</span>` : ''}
      <span class="dkm-state ${cls}"><i></i>${txt}</span>
    </div>`;
  }).join('');
  const updSum = [
    upd.update ? `${upd.update} 个有更新` : '',
    upd.latest ? `${upd.latest} 个最新` : '',
    upd.local ? `${upd.local} 个本地` : '',
    upd.unreachable ? `${upd.unreachable} 个连不上` : '',
    upd.auth ? `${upd.auth} 个需登录` : '',
  ].filter(Boolean).join(' · ');
  const updHtml = updRows ? `<div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('down', 14)}镜像更新</div>
        <div class="dkm-sec-sub">${esc(updSum)} · ${esc(upd.checked_at || '')} 检查</div>
      </div>
      <div class="dkm-upd-list">${updRows}</div>
    </div>` : '';
  const ops = (d.ops || []).slice(0, 5);
  const opsHtml = ops.length ? ops.map((o) => `
    <div class="dkm-op-row">
      <span class="dkm-op-ic ${o.state === 'failed' ? 'bad' : ''}">${ico(o.kind === 'image' ? 'down' : o.kind === 'project' ? 'terminal' : o.kind === 'settings' ? 'settings' : 'layers', 13)}</span>
      <span class="dkm-op-tx">${esc(o.text)}</span>
      <span class="dkm-op-at">${dkWhen(o.ts)}</span>
    </div>`).join('') : '<div class="dkm-empty-line">还没有操作记录，启停容器、拉取镜像后会出现在这里</div>';

  return `
    ${kpis}
    <div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('alert', 14)}值得看一眼</div>
        <div class="dkm-sec-sub">⚠ 是需要处理的 · ✓ 只是信息，点右边箭头跳过去</div>
      </div>
      ${findings}
    </div>
    <div class="dkm-grid2">
      <div class="dkm-sec">
        <div class="dkm-sec-h">
          <div class="dkm-sec-t">${ico('database', 14)}存储占用<span class="dkm-mono">${esc(s.root || '')}</span></div>
          <div class="dkm-sec-sub">共 ${fmtBytes(total)}</div>
        </div>
        <div class="dkm-bar">${bar}</div>
        <div class="dkm-lgs">${legend}</div>
        <div class="dkm-st-tb">
          <div class="dkm-st-row hd"><span class="dkm-st-k"></span><span class="dkm-st-v">占用</span><span class="dkm-st-r">可回收</span><span class="dkm-st-n"></span></div>
          ${rows}
        </div>
        <div class="dkm-sec-acts">
          <a class="dkm-link" data-act="dk-prune" data-kind="dangling">清理悬空镜像</a>
          <a class="dkm-link" data-act="dk-prune" data-kind="build">清理构建缓存</a>
        </div>
      </div>
      <div class="dkm-sec">
        <div class="dkm-sec-h">
          <div class="dkm-sec-t">${ico('bolt', 14)}加速源与更新</div>
        </div>
        <div class="dkm-kvlist">
          <div class="dkm-kv-row"><span>镜像加速源</span><b>${mir.on || 0}/${mir.total || 0} 启用${mir.dead ? `<em class="bad">${mir.dead} 个失败</em>` : ''}</b></div>
          <div class="dkm-kv-row"><span>自动更新</span><b>${(d.auto_ctrs || []).length ? (d.auto_ctrs || []).length + ' 个容器已勾选' : '没有勾选任何容器'}</b></div>
          <div class="dkm-kv-row"><span>Compose</span><b>${proj.count || 0} 个项目 · ${esc(proj.compose || '—')}</b></div>
          <div class="dkm-kv-row"><span>Docker 环境</span><b>${esc(info.driver || '—')} · API ${esc(info.api || '—')} · ${info.cpu || '—'} 核 · ${fmtBytes(info.mem_total || 0)}</b></div>
        </div>
        <div class="dkm-acts">
          <button class="btn btn-sm btn-primary" data-act="dk-check-update">全部镜像更新</button>
          <button class="btn btn-sm" data-act="dk-tab" data-tab="settings">管理加速源</button>
        </div>
        <div class="dkm-note">检查过 ${esc(upd.checked_at || '还没有检查')}；先看本地 RepoDigests，没有远端仓库的算「本地」，不计失败。只有拉过 tag 的镜像能判断有没有新版本。</div>
      </div>
    </div>
    ${updHtml}
    <div class="dkm-grid2">
      <div class="dkm-sec">
        <div class="dkm-sec-h">
          <div class="dkm-sec-t">${ico('history', 14)}最近操作</div>
          <a class="dkm-link" data-act="dk-tab" data-tab="ops">全部记录 ›</a>
        </div>
        ${opsHtml}
      </div>
      <div class="dkm-sec">
        <div class="dkm-sec-h"><div class="dkm-sec-t">${ico('grid', 14)}常用操作</div></div>
        <div class="dkm-acts">
          <button class="btn btn-sm" data-act="dk-check-update">检查镜像更新</button>
          <button class="btn btn-sm" data-act="dk-prune" data-kind="dangling">清理悬空镜像</button>
          <button class="btn btn-sm" data-act="dk-tab" data-tab="settings">管理加速源</button>
          <button class="btn btn-sm" data-act="dk-tab" data-tab="containers">容器列表</button>
        </div>
        <div class="dkm-note">镜像 ${df.image_count || 0} 个，可回收 ${fmtBytes(df.images_reclaimable || 0)} · 数据卷 ${df.volume_count || 0} 个</div>
      </div>
    </div>`;
}

function dkNoDocker(d) {
  const st = (d && (d.dk_state || (typeof d.state === 'string' ? d.state : ''))) || '';
  const msg = (d && d.error) || 'Docker 服务没有运行，或当前账号没有 docker.sock 权限。';
  const head = st === 'none' ? '这台机器上没有装 Docker'
    : st === 'deny' ? '当前账号读不到 Docker'
      : 'Docker 没有在运行';
  return `<div class="card"><div class="row">${ico('alert', 16)}<b>${head}</b></div>
    <div class="tiny muted" style="margin-top:8px">${esc(msg)}</div></div>`;
}

function dkPaintOverviewNums() {
  // 概览里的读数每 4 秒刷新：只改文字，不重绘整页
  const d = dkmState().data.overview;
  if (!d || !d.available) return;
  const sub = document.getElementById('dkmSub');
  if (sub) sub.textContent = dkSubText(dkmState().data.containers);
}

/* ---------------- 容器 ---------------- */

function dkAgoText(v) {
  if (!v) return '';
  const m = String(v).match(/^(\d+)\s+(second|minute|hour|day|week|month|year)s? ago$/);
  if (!m) return v;
  const unit = { second: '秒', minute: '分钟', hour: '小时', day: '天', week: '周', month: '个月', year: '年' }[m[2]];
  return m[1] + ' ' + unit + '前';
}

function dkCtrBadge(c) {
  const t = (c.repo || '?').replace(/^.*\//, '');
  const ch = t.slice(0, 2).toUpperCase();
  let hue = 210;
  for (let i = 0; i < t.length; i++) hue = (hue + t.charCodeAt(i) * 7) % 360;
  return `<span class="dkm-av" style="background:hsl(${hue} 72% 94%);color:hsl(${hue} 62% 38%)">${esc(ch)}</span>`;
}

function dkStatePill(c) {
  const map = {
    running: ['ok', '运行中'], exited: ['plain', '已停止'], paused: ['warn', '已暂停'],
    created: ['plain', '已创建'], restarting: ['warn', '重启中'], dead: ['bad', '异常'],
  };
  const [cls, txt] = map[c.state] || ['plain', c.state || '未知'];
  const extra = c.health === 'unhealthy' ? '<span class="dkm-dot bad"></span>' : '';
  return `<span class="dkm-state ${cls}"><i></i>${txt}</span>${extra}`;
}

function dkCpuHtml(c) {
  return `<b>${(c.cpu || 0).toFixed(1)}%</b>`;
}
function dkMemHtml(c) {
  if (!c.mem) return '<span class="dkm-muted">—</span>';
  return `<b>${fmtBytes(c.mem)}</b><em>${(c.mem_pct || 0).toFixed(0)}%</em>`;
}
function dkNetHtml(c) {
  const rx = c.rx_bps || 0;
  const tx = c.tx_bps || 0;
  if (!rx && !tx) return '<span class="dkm-muted">—</span>';
  return `<span class="dkm-up">↑ ${fmtRate(tx)}</span><span class="dkm-down">↓ ${fmtRate(rx)}</span>`;
}

function dkContainers(st) {
  const d = st.data.containers;
  if (!d) return '<div class="card"><div class="empty">正在读取容器…</div></div>';
  if (!d.available) return dkNoDocker(d);
  const list = (d.containers || []).filter((c) => {
    if (st.filter === 'running' && c.state !== 'running') return false;
    if (st.filter === 'stopped' && (c.state === 'running' || c.state === 'paused')) return false;
    if (st.filter === 'update' && !c.auto_update) return false;
    if (st.q) {
      const q = st.q.toLowerCase();
      if (!(c.name + ' ' + c.image).toLowerCase().includes(q)) return false;
    }
    return true;
  });

  const chips = [
    ['all', '全部'], ['running', '运行中'], ['stopped', '已停止'], ['update', '自动更新'],
  ].map(([k, n]) => `<span class="dkm-chip ${st.filter === k ? 'on' : ''}" data-act="dk-filter" data-f="${k}">${n}</span>`).join('');

  const rows = list.map((c) => {
    const open = !!st.open[c.id];
    return `
    <div class="dkm-ctr ${open ? 'open' : ''}" data-id="${esc(c.id)}">
      <div class="dkm-ctr-row">
        <span class="dkm-chev ${open ? 'open' : ''}" data-act="dk-open" data-id="${esc(c.id)}">${ico('right', 12)}</span>
        ${dkCtrBadge(c)}
        <div class="dkm-ctr-name">
          <div class="dkm-ctr-t">${esc(c.name)}${c.project ? `<span class="dkm-tag">${esc(c.project)}</span>` : ''}</div>
          <div class="dkm-ctr-s"><span class="dkm-mono">${esc(c.id)}</span> · ${esc(dkAgoText(c.created))}</div>
        </div>
        <div class="dkm-ctr-img">
          <div class="dkm-ctr-t">${esc(c.repo || '—')}</div>
          <div class="dkm-ctr-s"><span class="dkm-mono">${esc(c.tag || '')}</span></div>
        </div>
        <div data-ck="${esc(c.id)}" data-k="state">${dkStatePill(c)}</div>
        <div class="dkm-ctr-cpu">
          <div class="dkm-cpu-l"><span>CPU</span><b data-ck="${esc(c.id)}" data-k="cpu">${(c.cpu || 0).toFixed(1)}%</b></div>
          <div class="dkm-cpu-l"><span>内存</span><span data-ck="${esc(c.id)}" data-k="mem">${dkMemHtml(c)}</span></div>
        </div>
        <div class="dkm-ctr-port">${(c.ports || []).length ? c.ports.map((p) => `<span class="dkm-mono">${esc(p)}</span>`).join(' ') : '<span class="dkm-muted">—</span>'}</div>
        <div class="dkm-ctr-net" data-ck="${esc(c.id)}" data-k="net">${dkNetHtml(c)}</div>
        <div class="dkm-ctr-auto">
          <span class="dkm-switch ${c.auto_update ? 'on' : ''}" data-act="dk-auto" data-name="${esc(c.name)}" data-on="${c.auto_update ? 1 : 0}" title="每 8 小时检查一次新版本"></span>
        </div>
        <div class="dkm-ctr-acts">
          <button class="dkm-ibtn" data-act="dk-logs" data-id="${esc(c.id)}" data-name="${esc(c.name)}" title="日志">${ico('file', 13)}</button>
          <button class="dkm-ibtn" data-act="dk-more" data-id="${esc(c.id)}" title="更多">${ico('grid', 13)}</button>
        </div>
      </div>
      ${open ? dkCtrDetail(st, c) : ''}
    </div>`;
  }).join('');

  return `
    <div class="dkm-sec dkm-flush">
      <div class="dkm-tools">
        <div class="dkm-search">${ico('search', 14)}<input id="dkmQ" placeholder="搜容器名 / 镜像" value="${esc(st.q)}"></div>
        <div class="dkm-chips">${chips}</div>
        <div class="dkm-tools-r">
          <button class="btn btn-sm btn-primary" data-act="dk-check-update">${ico('refresh', 13)}检查镜像更新</button>
          <button class="btn btn-sm" data-act="dk-new-ctr">${ico('up', 13)}新增容器</button>
        </div>
      </div>
      <div class="dkm-tb dkm-tb-ctr">
        <div class="dkm-tr hd">
          <span></span><span></span><span>容器</span><span>镜像 / 版本</span><span>状态</span>
          <span>CPU / 内存</span><span>端口</span><span>流量</span><span>自动更新</span><span>操作</span>
        </div>
        ${rows || '<div class="dkm-empty-line">没有符合条件的容器</div>'}
      </div>
    </div>`;
}

function dkCtrDetail(st, c) {
  const d = st.detail[c.id];
  if (!d) return `<div class="dkm-det"><div class="dkm-empty-line">正在读取容器详情…</div></div>`;
  const kv = (k, v) => `<div class="dkm-kv"><span>${esc(k)}</span><b>${v}</b></div>`;
  const ports = (d.ports || []).length
    ? d.ports.map((p) => `<span class="dkm-tag">${esc(p.host || '')}${p.host ? ' → ' : ''}${esc(p.container)}/${esc(p.proto)}</span>`).join(' ')
    : '<span class="dkm-muted">没有映射端口</span>';
  const mounts = (d.mounts || []).length
    ? d.mounts.map((m) => `<div class="dkm-mnt"><span class="dkm-mono">${esc(m.src)}</span><span class="dkm-arrow">→</span><span class="dkm-mono">${esc(m.dst)}</span><span class="dkm-tag">${esc(m.mode)}</span></div>`).join('')
    : '<div class="dkm-muted">没有挂载</div>';
  const nets = (d.networks || []).map((n) => `<span class="dkm-tag">${esc(n.name)}${n.ip ? ' · ' + esc(n.ip) : ''}</span>`).join(' ') || '<span class="dkm-muted">—</span>';
  const envs = (d.env || []).map((e) => `<div class="dkm-env"><span class="dkm-mono">${esc(e.k)}</span><span class="dkm-env-v">${esc(e.v)}</span></div>`).join('');
  const health = (d.health || []).length
    ? d.health.map((h) => `<div class="dkm-hl"><span>${esc((h.at || '').replace('T', ' ').slice(0, 19))}</span><span class="dkm-tag ${h.exit === '0' ? 'ok' : 'bad'}">exit ${esc(h.exit)}</span><span class="dkm-hl-o">${esc(h.output || '')}</span></div>`).join('')
    : '';
  const running = d.running;
  return `<div class="dkm-det">
    <div class="dkm-det-grid">
      <div>
        <div class="dkm-det-t">基本信息</div>
        <div class="dkm-kvlist">
          ${kv('容器 ID', `<span class="dkm-mono">${esc(d.id)}</span>`)}
          ${kv('镜像', `<span class="dkm-mono">${esc(d.image)}</span>`)}
          ${kv('状态', `${esc({ running: '运行中', exited: '已停止', paused: '已暂停', created: '已创建', restarting: '重启中', dead: '异常' }[d.state] || d.state)}${d.health_status ? ' · 健康检查 ' + esc(d.health_status) : ''}${d.restart ? ' · 重启策略 ' + esc(d.restart) : ''}`)}
          ${kv('网络', nets + (d.pid ? ` · PID ${d.pid}` : ''))}
          ${kv('端口', ports)}
        </div>
        <div class="dkm-det-t" style="margin-top:12px">挂载</div>
        ${mounts}
      </div>
      <div>
        <div class="dkm-det-t">启动命令</div>
        <pre class="dkm-pre">${esc([d.path].concat(d.args || []).join(' ') || '—')}</pre>
        <div class="dkm-det-t" style="margin-top:12px">环境变量（${(d.env || []).length}）</div>
        <div class="dkm-envs">${envs || '<span class="dkm-muted">没有环境变量</span>'}</div>
        ${health ? `<div class="dkm-det-t" style="margin-top:12px">健康检查</div>${health}` : ''}
      </div>
    </div>
    <div class="dkm-det-acts">
      ${running
      ? `<button class="btn btn-sm" data-act="dk-ctr" data-id="${esc(c.id)}" data-name="${esc(c.name)}" data-op="restart">重启</button>
         <button class="btn btn-sm" data-act="dk-ctr" data-id="${esc(c.id)}" data-name="${esc(c.name)}" data-op="stop">停止</button>`
      : `<button class="btn btn-sm btn-primary" data-act="dk-ctr" data-id="${esc(c.id)}" data-name="${esc(c.name)}" data-op="start">启动</button>`}
      <button class="btn btn-sm" data-act="dk-logs" data-id="${esc(c.id)}" data-name="${esc(c.name)}">查看日志</button>
      <button class="btn btn-sm" data-act="dk-ctr" data-id="${esc(c.id)}" data-name="${esc(c.name)}" data-op="remove">删除容器</button>
      <span class="dkm-note" style="margin-left:auto">启动于 ${esc((d.started_at || '').replace('T', ' ').slice(0, 19) || '—')}</span>
    </div>
  </div>`;
}

/* ---------------- Compose ---------------- */

function dkCompose(st) {
  const d = st.data.projects;
  if (!d) return '<div class="card"><div class="empty">正在读取编排项目…</div></div>';
  const rows = (d.projects || []).map((p) => {
    const open = !!st.projOpen[p.name];
    const okp = p.running > 0;
    return `
    <div class="dkm-proj">
      <div class="dkm-proj-row">
        <span class="dkm-chev ${open ? 'open' : ''}" data-act="dk-proj-open" data-name="${esc(p.name)}">${ico('right', 12)}</span>
        <span class="dkm-av dkm-av-proj">${esc(p.name.slice(0, 2).toUpperCase())}</span>
        <div class="dkm-ctr-name">
          <div class="dkm-ctr-t">${esc(p.name)}<span class="dkm-tag">应用中心</span></div>
          <div class="dkm-ctr-s"><span class="dkm-mono">${esc((p.file || '').split('/').pop())}</span> · ${esc(p.dir)}</div>
        </div>
        <div class="dkm-proj-svc">${(p.services || []).map((s) => `<span class="dkm-tag">${esc(s)}</span>`).join(' ') || '<span class="dkm-muted">—</span>'}</div>
        <div class="dkm-state ${okp ? 'ok' : 'plain'}"><i></i>${p.running}/${p.total} 运行</div>
        <div class="dkm-ctr-acts">
          ${okp
      ? `<button class="dkm-ibtn" data-act="dk-proj" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-op="restart" title="重启">${ico('restart', 13)}</button>
               <button class="dkm-ibtn" data-act="dk-proj" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-op="stop" title="停止">${ico('stop', 13)}</button>`
      : `<button class="dkm-ibtn" data-act="dk-proj" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-op="up" title="启动">${ico('play', 13)}</button>`}
          <button class="dkm-ibtn" data-act="dk-proj-open" data-name="${esc(p.name)}" title="编排文件">${ico('file', 13)}</button>
        </div>
      </div>
      ${open ? dkProjEditor(st, p) : ''}
    </div>`;
  }).join('');

  return `
    <div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('terminal', 14)}编排项目</div>
        <div class="dkm-sec-sub">${d.count || 0} 个 · compose ${esc(d.compose || '未安装')} · 每 3 秒自动刷新</div>
        <button class="btn btn-sm btn-primary" data-act="dk-new-proj">${ico('up', 13)}新增项目</button>
      </div>
      <div class="dkm-tb dkm-tb-proj">
        <div class="dkm-tr hd"><span></span><span></span><span>项目</span><span>服务</span><span>状态</span><span>操作</span></div>
        ${rows || '<div class="dkm-empty-line">还没有 compose 项目</div>'}
      </div>
    </div>`;
}

function dkProjEditor(st, p) {
  const yaml = st.yaml[p.name];
  return `<div class="dkm-det">
    <div class="dkm-det-t">编排文件 <span class="dkm-mono">${esc(p.file)}</span></div>
    ${yaml == null
      ? '<div class="dkm-empty-line">正在读取…</div>'
      : `<textarea class="dkm-yaml" id="dkmYaml" data-name="${esc(p.name)}" spellcheck="false">${esc(yaml)}</textarea>
         <div class="dkm-det-acts">
           <button class="btn btn-sm" data-act="dk-yaml-save" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-rebuild="0">保存</button>
           <button class="btn btn-sm btn-primary" data-act="dk-yaml-save" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-rebuild="1">保存并重建</button>
           <button class="btn btn-sm" data-act="dk-proj" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-op="up">启动</button>
           <button class="btn btn-sm" data-act="dk-proj" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-op="stop">停止</button>
           <button class="btn btn-sm" data-act="dk-proj" data-name="${esc(p.name)}" data-file="${esc(p.file)}" data-op="down">移除项目</button>
         </div>`}
  </div>`;
}

/* ---------------- 镜像 ---------------- */

function dkImages(st) {
  const d = st.data.images;
  if (!d) return '<div class="card"><div class="empty">正在读取镜像…</div></div>';
  const subTabs = `
    <div class="dkm-subtabs">
      <span class="dkm-subtab ${st.sub === 'local' ? 'on' : ''}" data-act="dk-sub" data-sub="local">${ico('down', 13)}本地镜像<span class="dkm-n">${d.count || 0}</span></span>
      <span class="dkm-subtab ${st.sub === 'catalog' ? 'on' : ''}" data-act="dk-sub" data-sub="catalog">${ico('store', 13)}镜像仓库<span class="dkm-n">${DKM_CATALOG.length}</span></span>
    </div>`;

  if (st.sub === 'catalog') {
    const q = st.catQ.toLowerCase();
    const list = DKM_CATALOG.filter((x) => !q || (x.n + x.d + x.c).toLowerCase().includes(q));
    return `
      <div class="dkm-sec">
        <div class="dkm-tools">
          ${subTabs}
          <div class="dkm-search">${ico('search', 14)}<input id="dkmCatQ" placeholder="搜镜像仓库：名字 / 用途" value="${esc(st.catQ)}"></div>
          <div class="dkm-tools-r"><button class="btn btn-sm" data-act="dk-pull-open">${ico('down', 13)}按名字拉取</button></div>
        </div>
        <div class="dkm-cat">
          ${list.map((x) => `
            <div class="dkm-cat-card">
              <div class="dkm-cat-h"><b>${esc(x.n)}</b><span class="dkm-tag">${esc(x.c)}</span></div>
              <div class="dkm-cat-d">${esc(x.d)}</div>
              <div class="dkm-cat-refs">${x.refs.map((r) => `<span class="dkm-mono" title="${esc(r)}">${esc(r)}</span>`).join('')}</div>
              <button class="btn btn-sm" data-act="dk-pull" data-ref="${esc(x.refs[0])}">${ico('down', 12)}拉取</button>
            </div>`).join('') || '<div class="dkm-empty-line">没有匹配的仓库</div>'}
        </div>
      </div>`;
  }

  const q = (st.q || '').toLowerCase();
  const list = (d.images || []).filter((i) => {
    if (!q) return true;
    return (i.repo + ' ' + i.tag + ' ' + (i.used_by || []).join(' ')).toLowerCase().includes(q);
  });
  // 每行挂状态标签：先用上次更新检查的缓存，没有缓存就按本地信息给个诚实的说法
  const upd = d.updates || {};
  const updMap = {};
  (upd.detail || []).forEach((it) => { updMap[it.ref] = it; });
  const rows = list.map((i) => `
    <div class="dkm-tr">
      <span class="dkm-img-ic">${dkCtrBadge({ repo: i.repo })}</span>
      <div class="dkm-ctr-name">
        <div class="dkm-ctr-t">${esc(i.dangling ? '无标签镜像' : i.repo)}${i.dangling ? '<span class="dkm-tag bad">悬空</span>' : ''}${dkImgTag(i, updMap[i.ref])}</div>
        <div class="dkm-ctr-s dkm-mono">${esc(i.id)}</div>
      </div>
      <span class="dkm-mono dkm-img-tag">${esc(i.dangling ? '无标签' : i.tag)}</span>
      <span class="dkm-num">${fmtBytes(i.size)}</span>
      <span class="dkm-img-used">${(i.used_by || []).length ? (i.used_by || []).map((n) => `<span class="dkm-tag">${esc(n)}</span>`).join(' ') : '<span class="dkm-muted">没有容器使用</span>'}</span>
      <span class="dkm-muted">${esc(i.ago || '')}</span>
      <span class="dkm-ctr-acts">
        ${i.dangling ? '' : `<button class="dkm-ibtn" data-act="dk-pull" data-ref="${esc(i.ref)}" title="拉取最新">${ico('down', 13)}</button>`}
        <button class="dkm-ibtn" data-act="dk-img-del" data-id="${esc(i.id)}" data-ref="${esc(i.ref)}" title="删除">${ico('trash', 13)}</button>
      </span>
    </div>`).join('');

  const updSum = [
    upd.update ? `${upd.update} 个有更新` : '',
    upd.latest ? `${upd.latest} 个最新` : '',
    upd.local ? `${upd.local} 个本地` : '',
    upd.unreachable ? `${upd.unreachable} 个连不上` : '',
    upd.auth ? `${upd.auth} 个需登录` : '',
  ].filter(Boolean).join(' · ');
  const updLine = upd.busy
    ? `<div class="dkm-updline">${ico('refresh', 12)}正在向仓库核对版本…（加速源按延迟排序试，一般十几秒）</div>`
    : upd.checked_at
      ? `<div class="dkm-updline">上次检查 ${esc(upd.checked_at)} · ${esc(updSum || '没有可比对的镜像')}</div>`
      : '';

  return `
    <div class="dkm-sec">
      <div class="dkm-tools">
        ${subTabs}
        <div class="dkm-search">${ico('search', 14)}<input id="dkmQ" placeholder="筛选本地镜像：名字 / 标签 / 容器" value="${esc(st.q)}"></div>
        <div class="dkm-tools-r">
          <button class="btn btn-sm" data-act="dk-check-update">${ico('refresh', 13)}检查更新</button>
          <button class="btn btn-sm" data-act="dk-prune" data-kind="dangling">清理悬空</button>
          <button class="btn btn-sm" data-act="dk-prune" data-kind="build">清理构建缓存</button>
          <button class="btn btn-sm" data-act="dk-refresh">刷新</button>
        </div>
      </div>
      ${updLine}
      <div class="dkm-tb dkm-tb-img">
        <div class="dkm-tr hd"><span></span><span>镜像</span><span>标签</span><span>大小</span><span>使用的容器</span><span>创建时间</span><span>操作</span></div>
        ${rows || '<div class="dkm-empty-line">没有匹配的镜像</div>'}
      </div>
    </div>
    ${st.pull ? dkPullPanel(st.pull) : ''}`;
}

/* 镜像行的状态标签：有检查结果就用结果，没有就按本地信息给个诚实的说法 */
const DKM_UPD_TAG = {
  latest: ['ok', '最新'], update: ['warn', '有更新'],
  local: ['plain', '本地'], unreachable: ['bad', '连不上'], auth: ['blue', '需登录'],
};

function dkImgTag(i, it) {
  if (i.dangling) return '';
  if (it) {
    const [cls, txt] = DKM_UPD_TAG[it.status] || ['plain', it.status || '未知'];
    const tip = [it.note, it.source ? '源：' + it.source : '', it.ms ? it.ms + ' ms' : ''].filter(Boolean).join(' · ');
    return `<span class="dkm-tag ${cls}" title="${esc(tip)}">${txt}</span>`;
  }
  if (!i.digest) return `<span class="dkm-tag" title="本地构建的镜像，没有远端仓库可以比对">本地镜像</span>`;
  return `<span class="dkm-tag" title="还没有检查过更新">未检查</span>`;
}

/* 进镜像页自动核一次版本：10 分钟内查过就沿用缓存，检查中不重复触发 */
async function dkUpdAuto() {
  const st = dkmState();
  const u = (st.data.images && st.data.images.updates) || {};
  if (u.busy) { dkUpdWait(0); return; }
  const age = u.checked_ts ? Date.now() / 1000 - u.checked_ts : 1e9;
  if (age < 600) return;
  try {
    const r = await api('/api/docker/updates/check?async=1', { method: 'POST', body: '{}' });
    if (r.started || r.busy) dkUpdWait(0);
  } catch (e) { /* 自动检查失败就静默，用户点按钮时会看到原因 */ }
}

function dkUpdWait(n) {
  const st = dkmState();
  if (n > 60 || st.tab !== 'images' || !document.getElementById('dkmBody')) return;
  setTimeout(async () => {
    try {
      const s = await api('/api/docker/updates/state');
      if (s.busy) { dkUpdWait(n + 1); return; }
      dkLoad(false);
    } catch (e) { dkUpdWait(n + 1); }
  }, 1500);
}

function dkPullPanel(p) {
  const pct = Math.max(0, Math.min(100, p.pct || 0));
  return `<div class="dkm-sec">
    <div class="dkm-sec-h">
      <div class="dkm-sec-t">${ico('down', 14)}拉取 ${esc(p.ref)}</div>
      <div class="dkm-sec-sub">${esc(p.state === 'done' ? '已完成' : p.state === 'failed' ? '失败' : '正在拉取…')}</div>
      <button class="dkm-x" data-act="dk-pull-close">×</button>
    </div>
    <div class="dkm-prog"><i style="width:${pct}%"></i></div>
    <div class="dkm-pull-msg dkm-mono">${esc(p.msg || '准备中…')}</div>
  </div>`;
}

/* ---------------- 网络 ---------------- */

function dkNetworks(st) {
  const d = st.data.networks;
  if (!d) return '<div class="card"><div class="empty">正在读取网络…</div></div>';
  const rows = (d.networks || []).map((n) => `
    <div class="dkm-tr">
      <span class="dkm-mono dkm-net-name">${esc(n.name)}</span>
      <span>${esc(n.driver)}</span>
      <span class="dkm-mono">${esc(n.subnet || '—')}</span>
      <span class="dkm-mono">${esc(n.gateway || '—')}</span>
      <span class="dkm-img-used">${(n.containers || []).length ? (n.containers || []).map((c) => `<span class="dkm-tag">${esc(c)}</span>`).join(' ') : '<span class="dkm-muted">—</span>'}</span>
      <span><span class="dkm-tag ${n.kind === '自定义' ? 'blue' : ''}">${esc(n.kind)}</span></span>
    </div>`).join('');
  return `
    <div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('globe', 14)}Docker 网络<span class="dkm-muted">${d.count || 0} 个</span></div>
        <a class="dkm-link" data-act="dk-refresh">刷新</a>
      </div>
      <div class="dkm-tb dkm-tb-net">
        <div class="dkm-tr hd"><span>名称</span><span>驱动</span><span>网段</span><span>网关</span><span>容器</span><span>类型</span></div>
        ${rows}
      </div>
    </div>`;
}

/* ---------------- 操作记录 ---------------- */

function dkWhen(ts) {
  if (!ts) return '';
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, '0');
  const now = new Date();
  const sameDay = d.toDateString() === now.toDateString();
  return sameDay ? `${p(d.getHours())}:${p(d.getMinutes())}` : `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function dkOps(st) {
  const d = st.data.ops;
  if (!d) return '<div class="card"><div class="empty">正在读取操作记录…</div></div>';
  const rows = (d.ops || []).map((o) => `
    <div class="dkm-op-row">
      <span class="dkm-op-ic ${o.state === 'failed' ? 'bad' : ''}">${ico(o.kind === 'image' ? 'down' : o.kind === 'project' ? 'terminal' : o.kind === 'settings' ? 'settings' : 'layers', 13)}</span>
      <span class="dkm-op-tx">${esc(o.text)}</span>
      <span class="dkm-tag ${o.state === 'failed' ? 'bad' : o.state === 'running' ? 'blue' : 'ok'}">${o.state === 'failed' ? '失败' : o.state === 'running' ? '进行中' : '完成'}</span>
      <span class="dkm-op-at">${dkWhen(o.ts)}</span>
    </div>`).join('');
  return `
    <div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('file', 14)}操作记录<span class="dkm-muted">${d.count || 0} 条 · 进行中的会自己刷新</span></div>
        <div class="dkm-acts">
          <a class="dkm-link" data-act="dk-refresh">刷新</a>
          <a class="dkm-link" data-act="dk-ops-clear">清空记录</a>
        </div>
      </div>
      ${rows || '<div class="dkm-empty-line">' + ico('file', 14) + ' 还没有操作记录，启停容器、升级镜像之后会出现在这里。</div>'}
    </div>`;
}

/* ---------------- 设置 ---------------- */

function dkSettings(st) {
  const d = st.data.settings;
  if (!d) return '<div class="card"><div class="empty">正在读取设置…</div></div>';
  const set = d.settings || {};
  const tests = set.tests || {};
  const mirrors = set.mirrors || [];
  const rows = mirrors.map((m) => {
    const t = tests[m.id] || {};
    const dead = !!t.err;
    return `
    <div class="dkm-tr">
      <span><span class="dkm-switch ${m.on ? 'on' : ''}" data-act="dk-mirror-toggle" data-id="${esc(m.id)}"></span></span>
      <span class="dkm-mir-name">${esc(m.name)}</span>
      <span class="dkm-mono dkm-mir-url">${esc(m.url)}</span>
      <span><span class="dkm-tag ${m.on ? (dead ? 'bad' : 'ok') : ''}">${m.on ? (dead ? '失败' : '启用中') : '关闭'}</span></span>
      <span class="dkm-muted dkm-mono">${t.ms ? `实测 ${t.ms}ms · ${esc(t.at || '')}` : (t.err ? '连不上' : '还没测')}</span>
      <span class="dkm-ctr-acts">
        <button class="dkm-ibtn" data-act="dk-mirror-edit" data-id="${esc(m.id)}" title="编辑">${ico('settings', 13)}</button>
        <button class="dkm-ibtn" data-act="dk-mirror-del" data-id="${esc(m.id)}" title="删除">${ico('trash', 13)}</button>
      </span>
    </div>`;
  }).join('');

  const daemon = d.daemon || [];
  const hours = Array.from({ length: 24 }, (_, i) => `<option value="${i}" ${set.auto_hour === i ? 'selected' : ''}>${String(i).padStart(2, '0')}:00</option>`).join('');

  return `
    <div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('bolt', 14)}镜像加速源</div>
        <div class="dkm-sec-sub">这里是面板自己维护的加速源；要真正生效，需要点下面「同步到 daemon.json」</div>
        <div class="dkm-acts">
          <a class="dkm-link" data-act="dk-mirror-add">+ 新增加速源</a>
          <a class="dkm-link" data-act="dk-mirror-test">实测全部</a>
        </div>
      </div>
      <div class="dkm-tb dkm-tb-mir">
        <div class="dkm-tr hd"><span>启用</span><span>名称</span><span>地址</span><span>状态</span><span>实测</span><span>操作</span></div>
        ${rows || '<div class="dkm-empty-line">还没有加速源</div>'}
      </div>
      <div class="dkm-note">顺序就是优先级：实测会挑最快的那个用；全部失败时回落到官方源。每天会自动实测一次。</div>
    </div>

    <div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('docker', 14)}系统 Docker 的加速器（daemon.json）</div>
      </div>
      <div class="dkm-note">daemon.json 里的 registry-mirrors，面板拉镜像和命令行 docker pull 都走这里。</div>
      <pre class="dkm-pre">${esc(d.path || '/etc/docker/daemon.json')}
${esc(daemon.length ? daemon.join('\n') : '（没有配置加速源）')}</pre>
      <div class="dkm-det-acts">
        <button class="btn btn-sm" data-act="dk-mirror-sync">把启用的加速源同步过去</button>
        <span class="dkm-note">会先备份原文件；改完需要重启 Docker 服务才生效（重启会中断容器）。</span>
      </div>
    </div>

    <div class="dkm-sec">
      <div class="dkm-sec-h">
        <div class="dkm-sec-t">${ico('clock', 14)}自动更新</div>
        <div class="dkm-sec-sub">要自动更新的容器在「容器」列表里逐个开，这里只决定从几点开始查</div>
      </div>
      <div class="dkm-row-inline">
        <span class="dkm-label">从几点开始</span>
        <select id="dkmHour" class="dkm-sel">${hours}</select>
        <span class="dkm-note">每 8 小时检查一次：${esc(d.slots || '')}</span>
      </div>
      <div class="dkm-note">这三个时间点是「检查」频率，查到新镜像才会拉；实际更新哪些容器取决于你在容器列表里勾了谁。</div>
    </div>

    <div class="dkm-sec">
      <div class="dkm-sec-h"><div class="dkm-sec-t">${ico('shield', 14)}代理</div></div>
      <div class="dkm-note">拉镜像走代理的需求已移到「软件设置」页管理，这里不再单独配置。</div>
    </div>`;
}

/* ---------------- 弹层 ---------------- */

function dkPaintModal() {
  const st = dkmState();
  const box = document.getElementById('dkmModal');
  if (!box) return;
  let html = '';

  if (st.pull && st.pull.open) {
    html = dkModal('拉取镜像', `
      <div class="dkm-field">
        <label>镜像名（仓库:标签）</label>
        <input id="dkmPullRef" placeholder="例如 nginx:alpine" value="${esc(st.pull.ref || '')}">
      </div>
      <div class="dkm-note">拉取在后台跑，可以关掉这个窗口，进度会留在页面上。</div>`,
      `<button class="btn btn-sm" data-act="dk-pull-cancel">取消</button>
       <button class="btn btn-sm btn-primary" data-act="dk-pull-go">开始拉取</button>`);
  } else if (st.newCtr) {
    const f = st.newCtr;
    html = dkModal('新增容器', `
      <div class="dkm-field"><label>镜像</label><input id="dkmNcImage" placeholder="nginx:alpine" value="${esc(f.image)}"></div>
      <div class="dkm-field"><label>容器名（可留空）</label><input id="dkmNcName" placeholder="my-nginx" value="${esc(f.name)}"></div>
      <div class="dkm-field"><label>端口映射（每行一个，如 8080:80）</label><textarea id="dkmNcPorts" rows="2" placeholder="8080:80">${esc(f.ports)}</textarea></div>
      <div class="dkm-field"><label>目录挂载（每行一个，如 /vol1/data:/data）</label><textarea id="dkmNcVols" rows="2" placeholder="/vol1/docker/app:/data">${esc(f.vols)}</textarea></div>
      <div class="dkm-field"><label>环境变量（每行一个，如 TZ=Asia/Shanghai）</label><textarea id="dkmNcEnv" rows="2" placeholder="TZ=Asia/Shanghai">${esc(f.env)}</textarea></div>
      <div class="dkm-row-inline">
        <div class="dkm-field" style="flex:1"><label>网络</label><input id="dkmNcNet" placeholder="bridge（留空默认）" value="${esc(f.net)}"></div>
        <div class="dkm-field" style="flex:1"><label>重启策略</label>
          <select id="dkmNcRestart" class="dkm-sel">
            ${[['no', '不自动重启'], ['unless-stopped', 'unless-stopped'], ['always', 'always'], ['on-failure', 'on-failure']]
        .map(([v, n]) => `<option value="${v}" ${f.restart === v ? 'selected' : ''}>${n}</option>`).join('')}
          </select>
        </div>
      </div>`,
      `<button class="btn btn-sm" data-act="dk-modal-close">取消</button>
       <button class="btn btn-sm btn-primary" data-act="dk-new-ctr-go">创建并启动</button>`);
  } else if (st.logs) {
    html = dkModal(`日志 · ${st.logs.name}`, `
      <div class="dkm-logbar">
        <select id="dkmLogTail" class="dkm-sel">
          ${[100, 300, 500, 1000].map((n) => `<option value="${n}" ${st.logs.tail === n ? 'selected' : ''}>最近 ${n} 行</option>`).join('')}
        </select>
        <button class="btn btn-sm" data-act="dk-logs-reload" data-id="${esc(st.logs.id)}" data-name="${esc(st.logs.name)}">重新读取</button>
      </div>
      <pre class="dkm-logs">${esc(st.logs.text || '（没有日志）')}</pre>`,
      `<button class="btn btn-sm" data-act="dk-modal-close">关闭</button>`);
  } else if (st.mirrorEdit) {
    const m = st.mirrorEdit;
    html = dkModal(m.id ? '编辑加速源' : '新增加速源', `
      <div class="dkm-field"><label>名称</label><input id="dkmMirName" value="${esc(m.name || '')}" placeholder="例如 毫秒镜像"></div>
      <div class="dkm-field"><label>地址</label><input id="dkmMirUrl" value="${esc(m.url || '')}" placeholder="https://docker.1ms.run"></div>`,
      `<button class="btn btn-sm" data-act="dk-modal-close">取消</button>
       <button class="btn btn-sm btn-primary" data-act="dk-mirror-save">保存</button>`);
  } else if (st.confirm) {
    html = dkModal(st.confirm.title, `<div class="dkm-note">${esc(st.confirm.text)}</div>`,
      `<button class="btn btn-sm" data-act="dk-modal-close">取消</button>
       <button class="btn btn-sm btn-primary" data-act="dk-confirm-go">确定</button>`);
  } else if (st.newProj) {
    const f = st.newProj;
    html = dkModal('新增编排项目', `
      <div class="dkm-field"><label>项目名</label><input id="dkmPjName" value="${esc(f.name || '')}" placeholder="myapp"></div>
      <div class="dkm-field"><label>目录（/vol 下）</label>
        <div class="dkm-dirrow"><input id="dkmPjDir" value="${esc(f.dir || '/vol1/docker/')}"><button class="btn btn-sm" data-act="dk-pj-browse">浏览</button></div>
        <div id="dkmPjDirs" class="dkm-dirs">${(f.dirs || []).map((x) => `<span class="dkm-dir" data-act="dk-pj-dir" data-path="${esc(x.path)}">${esc(x.name)}/</span>`).join('')}</div>
      </div>
      <div class="dkm-field"><label>docker-compose.yml</label><textarea id="dkmPjYaml" class="dkm-yaml" rows="10" spellcheck="false">${esc(f.yaml || 'services:\n  app:\n    image: nginx:alpine\n    ports:\n      - "8080:80"')}</textarea></div>`,
      `<button class="btn btn-sm" data-act="dk-modal-close">取消</button>
       <button class="btn btn-sm btn-primary" data-act="dk-new-proj-go">创建并启动</button>`);
  }

  box.innerHTML = html;
}

function dkModal(title, body, foot) {
  return `<div class="dkm-mask" data-act="dk-modal-mask">
    <div class="dkm-modal">
      <div class="dkm-modal-h"><b>${esc(title)}</b><button class="dkm-x" data-act="dk-modal-close">×</button></div>
      <div class="dkm-modal-b">${body}</div>
      <div class="dkm-modal-f">${foot}</div>
    </div>
  </div>`;
}

/* ---------------- 拉取进度 ---------------- */

async function dkPollPull() {
  const st = dkmState();
  if (!st.pull || !st.pull.job) return;
  const d = await api('/api/docker/jobs');
  const j = (d.jobs || []).find((x) => x.id === st.pull.job);
  if (!j) return;
  st.pull.msg = j.msg;
  st.pull.pct = j.pct;
  st.pull.state = j.state;
  if (st.tab === 'images') {
    const box = document.querySelector('.dkm-prog');
    if (box) {
      box.querySelector('i').style.width = Math.round(j.pct) + '%';
      const m = document.querySelector('.dkm-pull-msg');
      if (m) m.textContent = j.msg || '';
    }
  }
  if (j.state !== 'running') {
    if (j.state === 'done') toast('镜像拉取完成');
    else toast('拉取失败：' + (j.msg || ''));
  }
}

/* ---------------- 交互 ---------------- */

document.addEventListener('click', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (!act.startsWith('dk-')) return;
  const st = dkmState();

  if (act === 'dk-tab') {
    st.tab = el.dataset.tab;
    history.replaceState(null, '', '#/docker?tab=' + st.tab);
    document.getElementById('dkmBody').innerHTML = '<div class="card"><div class="empty">正在读取…</div></div>';
    await dkLoad(true);
    return;
  }
  if (act === 'dk-sub') {
    st.sub = el.dataset.sub;
    dkPaint();
    return;
  }
  if (act === 'dk-refresh') {
    await dkLoad(true);
    toast('已刷新');
    return;
  }
  if (act === 'dk-filter') {
    st.filter = el.dataset.f;
    dkPaint();
    return;
  }
  if (act === 'dk-goto-ctr') {
    const id = el.dataset.id;
    st.tab = 'containers';
    st.open[id] = true;
    history.replaceState(null, '', '#/docker?tab=containers');
    await dkLoad(true);
    if (id && !st.detail[id]) await dkDetail(id);
    const row = document.querySelector(`.dkm-ctr[data-id="${id}"]`);
    if (row) row.scrollIntoView({ block: 'center', behavior: 'smooth' });
    return;
  }
  if (act === 'dk-open') {
    const id = el.dataset.id;
    st.open[id] = !st.open[id];
    dkPaint();
    if (st.open[id] && !st.detail[id]) await dkDetail(id);
    return;
  }
  if (act === 'dk-logs') {
    const id = el.dataset.id;
    st.logs = { id, name: el.dataset.name, text: '', tail: 300 };
    dkPaintModal();
    await dkLoadLogs();
    return;
  }
  if (act === 'dk-logs-reload') {
    st.logs.tail = Number((document.getElementById('dkmLogTail') || {}).value) || 300;
    await dkLoadLogs();
    return;
  }
  if (act === 'dk-modal-close') {
    st.pull = st.pull && st.pull.job ? st.pull : null;
    if (st.pull) st.pull.open = false;
    st.newCtr = null;
    st.logs = null;
    st.mirrorEdit = null;
    st.confirm = null;
    st.newProj = null;
    dkPaintModal();
    return;
  }
  if (act === 'dk-modal-mask') {
    if (e.target === el) {
      st.newCtr = null;
      st.logs = null;
      st.mirrorEdit = null;
      st.confirm = null;
      st.newProj = null;
      if (st.pull) st.pull.open = false;
      dkPaintModal();
    }
    return;
  }
  if (act === 'dk-ctr') {
    const op = el.dataset.op;
    const name = el.dataset.name;
    if (op === 'remove') {
      st.confirm = {
        title: '删除容器',
        text: `确定删除 ${name}？容器里的临时数据会一起删掉，挂载在宿主机的目录不受影响。`,
        run: async () => {
          el.disabled = true;
          try {
            await api('/api/docker/container/action', { method: 'POST', body: JSON.stringify({ id: el.dataset.id, name, action: 'remove' }) });
            toast('已删除');
          } catch (err) { toast('删除失败：' + err.message); }
          await dkLoad(false);
        },
      };
      dkPaintModal();
      return;
    }
    el.disabled = true;
    try {
      await api('/api/docker/container/action', { method: 'POST', body: JSON.stringify({ id: el.dataset.id, name, action: op }) });
      toast('已' + ({ start: '启动', stop: '停止', restart: '重启', pause: '暂停', unpause: '恢复' }[op] || op));
    } catch (err) {
      toast('操作失败：' + err.message);
    }
    delete st.detail[el.dataset.id];
    await dkLoad(false);
    return;
  }
  if (act === 'dk-auto') {
    const on = el.dataset.on === '1';
    try {
      await api('/api/docker/container/auto', { method: 'POST', body: JSON.stringify({ name: el.dataset.name, on: !on }) });
      el.dataset.on = on ? '0' : '1';
      el.classList.toggle('on', !on);
      toast(!on ? '已开启自动更新' : '已关闭自动更新');
    } catch (err) { toast('设置失败：' + err.message); }
    return;
  }
  if (act === 'dk-prune') {
    const kind = el.dataset.kind;
    st.confirm = {
      title: kind === 'build' ? '清理构建缓存' : '清理悬空镜像',
      text: kind === 'build' ? '会删掉 build 留下的中间层，不影响正在运行的容器。' : '会删掉没有标签、也没有容器引用的镜像层。',
      run: async () => {
        try {
          await api('/api/docker/images/action', { method: 'POST', body: JSON.stringify({ action: kind === 'build' ? 'prune_build' : 'prune_dangling' }) });
          toast('已清理');
        } catch (err) { toast('清理失败：' + err.message); }
        await dkLoad(false);
      },
    };
    dkPaintModal();
    return;
  }
  if (act === 'dk-confirm-go') {
    const fn = st.confirm && st.confirm.run;
    st.confirm = null;
    dkPaintModal();
    if (fn) await fn();
    return;
  }
  if (act === 'dk-img-del') {
    const ref = el.dataset.ref;
    st.confirm = {
      title: '删除镜像',
      text: `确定删除 ${ref || el.dataset.id}？如果有容器正在使用会删不掉。`,
      run: async () => {
        try {
          await api('/api/docker/images/action', { method: 'POST', body: JSON.stringify({ id: el.dataset.id, action: 'remove' }) });
          toast('已删除镜像');
        } catch (err) { toast('删除失败：' + err.message); }
        await dkLoad(false);
      },
    };
    dkPaintModal();
    return;
  }
  if (act === 'dk-pull-open') {
    st.pull = { open: true, ref: '', job: '', msg: '', pct: 0, state: '' };
    dkPaintModal();
    return;
  }
  if (act === 'dk-pull') {
    const ref = el.dataset.ref;
    st.pull = { open: false, ref, job: '', msg: '准备中…', pct: 0, state: 'running' };
    await dkStartPull(ref);
    return;
  }
  if (act === 'dk-pull-go') {
    const ref = (document.getElementById('dkmPullRef') || {}).value || '';
    if (!ref.trim()) { toast('请填镜像名'); return; }
    st.pull = { open: false, ref: ref.trim(), job: '', msg: '准备中…', pct: 0, state: 'running' };
    await dkStartPull(ref.trim());
    return;
  }
  if (act === 'dk-pull-cancel') {
    if (st.pull) st.pull.open = false;
    dkPaintModal();
    return;
  }
  if (act === 'dk-pull-close') {
    st.pull = null;
    dkPaint();
    return;
  }
  if (act === 'dk-check-update') {
    el.disabled = true;
    if (st.tab === 'images') {
      // 镜像页同步等会卡住界面：丢后台，标签会自己刷新出来
      try {
        const r = await api('/api/docker/updates/check?async=1', { method: 'POST', body: '{}' });
        toast(r.started ? '正在核对版本，结果出来标签会自动更新' : '已经有一轮在查了，稍等', 4200);
        dkLoad(false);
        dkUpdWait(0);
      } catch (err) { toast('检查失败：' + err.message); }
      el.disabled = false;
      return;
    }
    toast('正在检查镜像更新…');
    try {
      const d = await api('/api/docker/updates/check', { method: 'POST', body: '{}' });
      const parts = [
        d.update ? `${d.update} 个有更新` : '',
        d.latest ? `${d.latest} 个最新` : '',
        d.local ? `${d.local} 个本地` : '',
        d.unreachable ? `${d.unreachable} 个连不上` : '',
        d.auth ? `${d.auth} 个需登录` : '',
      ].filter(Boolean);
      toast(d.busy ? '已经有一轮在查了，稍等' : `检查完成：${parts.join('，') || '没有可比的镜像'}`, 5200);
      await dkLoad(false);
    } catch (err) { toast('检查失败：' + err.message); }
    el.disabled = false;
    return;
  }
  if (act === 'dk-new-ctr') {
    st.newCtr = { image: '', name: '', ports: '', vols: '', env: '', net: '', restart: 'no' };
    dkPaintModal();
    return;
  }
  if (act === 'dk-new-ctr-go') {
    const f = st.newCtr;
    f.image = (document.getElementById('dkmNcImage') || {}).value || '';
    f.name = (document.getElementById('dkmNcName') || {}).value || '';
    f.ports = (document.getElementById('dkmNcPorts') || {}).value || '';
    f.vols = (document.getElementById('dkmNcVols') || {}).value || '';
    f.env = (document.getElementById('dkmNcEnv') || {}).value || '';
    f.net = (document.getElementById('dkmNcNet') || {}).value || '';
    f.restart = (document.getElementById('dkmNcRestart') || {}).value || 'no';
    if (!f.image.trim()) { toast('请填镜像'); return; }
    const lines = (v) => v.split('\n').map((x) => x.trim()).filter(Boolean);
    try {
      await api('/api/docker/container/create', {
        method: 'POST',
        body: JSON.stringify({
          image: f.image.trim(), name: f.name.trim(), ports: lines(f.ports),
          volumes: lines(f.vols), env: lines(f.env), network: f.net.trim(), restart: f.restart,
        }),
      });
      st.newCtr = null;
      dkPaintModal();
      toast('容器已创建');
      await dkLoad(false);
    } catch (err) {
      toast('创建失败：' + err.message);
    }
    return;
  }
  if (act === 'dk-proj-open') {
    const n = el.dataset.name;
    st.projOpen[n] = !st.projOpen[n];
    dkPaint();
    if (st.projOpen[n] && st.yaml[n] == null) await dkLoadYaml(n);
    return;
  }
  if (act === 'dk-proj') {
    const op = el.dataset.op;
    const name = el.dataset.name;
    const file = el.dataset.file || '';
    el.disabled = true;
    toast(op === 'down' ? '正在移除项目…' : '正在' + ({ up: '启动', stop: '停止', restart: '重启', pull: '拉取' }[op] || op) + '…');
    try {
      await api('/api/docker/project/action', { method: 'POST', body: JSON.stringify({ name, file, action: op }) });
      toast('已完成');
    } catch (err) { toast('操作失败：' + err.message); }
    await dkLoad(false);
    return;
  }
  if (act === 'dk-yaml-save') {
    const name = el.dataset.name;
    const ta = document.getElementById('dkmYaml');
    if (!ta) return;
    try {
      const d = await api('/api/docker/project/file', {
        method: 'POST',
        body: JSON.stringify({ name, file: el.dataset.file, content: ta.value, rebuild: el.dataset.rebuild === '1' }),
      });
      st.yaml[name] = ta.value;
      toast(d.msg || '已保存');
    } catch (err) { toast('保存失败：' + err.message); }
    await dkLoad(false);
    return;
  }
  if (act === 'dk-new-proj') {
    st.newProj = { name: '', dir: '/vol1/docker/', yaml: 'services:\n  app:\n    image: nginx:alpine\n    ports:\n      - "8080:80"', dirs: [] };
    dkPaintModal();
    return;
  }
  if (act === 'dk-pj-browse') {
    const dir = (document.getElementById('dkmPjDir') || {}).value || '/vol1';
    try {
      const d = await api('/api/docker/dirlist?path=' + encodeURIComponent(dir));
      st.newProj.dirs = d.dirs || [];
      st.newProj.name = (document.getElementById('dkmPjName') || {}).value || st.newProj.name;
      st.newProj.yaml = (document.getElementById('dkmPjYaml') || {}).value || st.newProj.yaml;
      dkPaintModal();
      const list = document.getElementById('dkmPjDirs');
      if (list) list.dataset.path = d.path;
    } catch (err) { toast('读取目录失败：' + err.message); }
    return;
  }
  if (act === 'dk-pj-dir') {
    const p = el.dataset.path;
    document.getElementById('dkmPjDir').value = p;
    return;
  }
  if (act === 'dk-new-proj-go') {
    const f = st.newProj;
    f.name = (document.getElementById('dkmPjName') || {}).value || '';
    f.dir = (document.getElementById('dkmPjDir') || {}).value || '';
    const yaml = (document.getElementById('dkmPjYaml') || {}).value || '';
    if (!f.name.trim()) { toast('请填项目名'); return; }
    try {
      await api('/api/docker/project/create', { method: 'POST', body: JSON.stringify({ name: f.name.trim(), dir: f.dir.trim(), content: yaml, start: true }) });
      st.newProj = null;
      dkPaintModal();
      toast('项目已创建');
      await dkLoad(false);
    } catch (err) { toast('创建失败：' + err.message); }
    return;
  }
  if (act === 'dk-ops-clear') {
    st.confirm = {
      title: '清空操作记录',
      text: '只清空这份记录，不影响容器和镜像。',
      run: async () => {
        try {
          await api('/api/docker/ops/clear', { method: 'POST', body: '{}' });
          toast('已清空');
        } catch (err) { toast('清空失败：' + err.message); }
        await dkLoad(false);
      },
    };
    dkPaintModal();
    return;
  }
  if (act === 'dk-mirror-toggle') {
    const id = el.dataset.id;
    const s = st.data.settings;
    const list = (s.settings.mirrors || []).map((m) => (m.id === id ? Object.assign({}, m, { on: !m.on }) : m));
    try {
      const d = await api('/api/docker/mirrors/save', { method: 'POST', body: JSON.stringify({ mirrors: list }) });
      s.settings.mirrors = d.mirrors;
      dkPaint();
    } catch (err) { toast('保存失败：' + err.message); }
    return;
  }
  if (act === 'dk-mirror-test') {
    el.disabled = true;
    toast('正在实测加速源…');
    try {
      await api('/api/docker/mirrors/test', { method: 'POST', body: '{}' });
      await dkLoad(false);
      toast('实测完成');
    } catch (err) { toast('实测失败：' + err.message); }
    el.disabled = false;
    return;
  }
  if (act === 'dk-mirror-add') {
    st.mirrorEdit = { id: '', name: '', url: '' };
    dkPaintModal();
    return;
  }
  if (act === 'dk-mirror-edit') {
    const m = (st.data.settings.settings.mirrors || []).find((x) => x.id === el.dataset.id);
    if (m) st.mirrorEdit = { id: m.id, name: m.name, url: m.url };
    dkPaintModal();
    return;
  }
  if (act === 'dk-mirror-del') {
    const id = el.dataset.id;
    const s = st.data.settings;
    const list = (s.settings.mirrors || []).filter((m) => m.id !== id);
    try {
      const d = await api('/api/docker/mirrors/save', { method: 'POST', body: JSON.stringify({ mirrors: list }) });
      s.settings.mirrors = d.mirrors;
      dkPaint();
      toast('已删除');
    } catch (err) { toast('删除失败：' + err.message); }
    return;
  }
  if (act === 'dk-mirror-save') {
    const m = st.mirrorEdit;
    m.name = (document.getElementById('dkmMirName') || {}).value || '';
    m.url = (document.getElementById('dkmMirUrl') || {}).value || '';
    if (!m.url.trim()) { toast('请填地址'); return; }
    const s = st.data.settings;
    const list = (s.settings.mirrors || []).slice();
    if (m.id) {
      const i = list.findIndex((x) => x.id === m.id);
      if (i >= 0) list[i] = { id: m.id, name: m.name, url: m.url, on: list[i].on };
    } else {
      list.push({ id: '', name: m.name, url: m.url, on: true });
    }
    try {
      const d = await api('/api/docker/mirrors/save', { method: 'POST', body: JSON.stringify({ mirrors: list }) });
      s.settings.mirrors = d.mirrors;
      st.mirrorEdit = null;
      dkPaintModal();
      dkPaint();
      toast('已保存');
    } catch (err) { toast('保存失败：' + err.message); }
    return;
  }
  if (act === 'dk-mirror-sync') {
    st.confirm = {
      title: '同步到 daemon.json',
      text: '会把「启用中」的加速源写进 /etc/docker/daemon.json（原文件会备份）。改完要重启 Docker 服务才生效，重启会中断所有容器。',
      run: async () => {
        try {
          const d = await api('/api/docker/mirrors/sync', { method: 'POST', body: '{}' });
          toast(`已写入 ${d.count} 个加速源，重启 Docker 后生效`);
          await dkLoad(false);
        } catch (err) { toast('同步失败：' + err.message); }
      },
    };
    dkPaintModal();
    return;
  }
});

document.addEventListener('change', async (e) => {
  const el = e.target;
  const st = dkmState();
  if (el.id === 'dkmHour') {
    try {
      const d = await api('/api/docker/settings/save', { method: 'POST', body: JSON.stringify({ auto_hour: Number(el.value) }) });
      toast('已设为每天 ' + d.slots.split(' / ')[0] + ' 起检查');
      await dkLoad(false);
    } catch (err) { toast('保存失败：' + err.message); }
    return;
  }
  if (el.id === 'dkmLogTail' && st.logs) {
    st.logs.tail = Number(el.value);
    await dkLoadLogs();
  }
});

document.addEventListener('input', (e) => {
  const el = e.target;
  const st = dkmState();
  if (el.id === 'dkmQ') {
    st.q = el.value;
    const body = document.getElementById('dkmBody');
    if (!body) return;
    // 只重绘表格，输入框不重建，光标不跳
    const tb = body.querySelector('.dkm-tb');
    if (!tb) { dkPaint(); return; }
    const wrapper = document.createElement('div');
    wrapper.innerHTML = st.tab === 'images' ? dkImages(st) : dkContainers(st);
    const fresh = wrapper.querySelector('.dkm-tb');
    if (fresh) tb.replaceWith(fresh);
  }
  if (el.id === 'dkmCatQ') {
    st.catQ = el.value;
    const body = document.getElementById('dkmBody');
    const grid = body && body.querySelector('.dkm-cat');
    if (!grid) return;
    const wrapper = document.createElement('div');
    wrapper.innerHTML = dkImages(st);
    const fresh = wrapper.querySelector('.dkm-cat');
    if (fresh) grid.replaceWith(fresh);
  }
});

/* ---------------- 数据加载细节 ---------------- */

async function dkDetail(id) {
  const st = dkmState();
  try {
    st.detail[id] = await api('/api/docker/container?id=' + encodeURIComponent(id));
    dkPaint();
  } catch (e) {
    toast('读取详情失败：' + e.message);
    st.detail[id] = { id, error: e.message, ports: [], mounts: [], env: [], networks: [], health: [] };
    dkPaint();
  }
}

async function dkLoadLogs() {
  const st = dkmState();
  if (!st.logs) return;
  try {
    const d = await api('/api/docker/container/logs?id=' + encodeURIComponent(st.logs.id) + '&tail=' + (st.logs.tail || 300));
    st.logs.text = d.text;
  } catch (e) {
    st.logs.text = '读取失败：' + e.message;
  }
  dkPaintModal();
}

async function dkLoadYaml(name) {
  const st = dkmState();
  try {
    const d = await api('/api/docker/project/file?name=' + encodeURIComponent(name));
    st.yaml[name] = d.content;
    st.file[name] = d.file;
  } catch (e) {
    st.yaml[name] = '# 读取失败：' + e.message;
  }
  dkPaint();
}

async function dkStartPull(ref) {
  const st = dkmState();
  try {
    const d = await api('/api/docker/images/pull', { method: 'POST', body: JSON.stringify({ ref }) });
    st.pull.job = d.job;
    toast('已开始拉取 ' + ref);
  } catch (e) {
    st.pull.state = 'failed';
    st.pull.msg = e.message;
    toast('拉取失败：' + e.message);
  }
  if (st.tab !== 'images') {
    st.tab = 'images';
    st.sub = 'local';
    history.replaceState(null, '', '#/docker?tab=images');
  }
  dkPaint();
}

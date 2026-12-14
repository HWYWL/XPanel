/* XPanel · 前端（原生 JS，无构建） */
'use strict';

/* ---------------- 图标（Lucide 1.87，ISC 许可） ---------------- */
const ICO = {
  home: '<path d="M3 10.5 12 3l9 7.5"/><path d="M5 9.5V21h14V9.5"/>',
  checkup: '<rect x="8" y="2" width="8" height="4" rx="1"/><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/><path d="m9 14 2 2 4-4"/>',
  shield: '<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z"/><path d="m9 12 2 2 4-4"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a15 15 0 0 1 0 18 15 15 0 0 1 0-18Z"/>',
  activity: '<path d="M22 12h-4l-3 9L9 3l-3 9H2"/>',
  chart: '<path d="M3 3v18h18"/><rect x="7" y="12" width="3" height="6"/><rect x="12" y="8" width="3" height="10"/><rect x="17" y="5" width="3" height="13"/>',
  bell: '<path d="M6 8a6 6 0 0 1 12 0c0 7 3 8 3 8H3s3-1 3-8"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>',
  disk: '<rect x="2" y="4" width="20" height="7" rx="2"/><rect x="2" y="13" width="20" height="7" rx="2"/><path d="M6 7.5h.01M6 16.5h.01"/>',
  cpu: '<rect x="5" y="5" width="14" height="14" rx="2"/><rect x="9" y="9" width="6" height="6"/><path d="M9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3"/>',
  docker: '<path d="M2.25 12.75c0 4.5 3.75 8.25 8.25 8.25h3c4.5 0 8.25-3.75 8.25-8.25"/><rect x="3.75" y="8.25" width="4.5" height="4.5" rx=".25"/><rect x="9" y="8.25" width="4.5" height="4.5" rx=".25"/><rect x="5.25" y="3.75" width="4.5" height="4.5" rx=".25"/>',
  grid: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
  store: '<path d="M3 9 4.5 4h15L21 9"/><path d="M4 9v10a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1V9"/><path d="M3 9a3 3 0 0 0 6 0 3 3 0 0 0 6 0 3 3 0 0 0 6 0"/>',
  trash: '<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/><path d="M10 11v6M14 11v6"/>',
  scan: '<path d="M3 7V5a2 2 0 0 1 2-2h2M17 3h2a2 2 0 0 1 2 2v2M21 17v2a2 2 0 0 1-2 2h-2M7 21H5a2 2 0 0 1-2-2v-2"/><path d="M7 12h10"/>',
  gauge: '<path d="M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6Z"/><path d="M13.4 10.6 19 5"/><path d="M3.3 16A9 9 0 1 1 20.7 16"/>',
  link: '<path d="M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-1 1"/><path d="M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l1-1"/>',
  tunnel: '<path d="M2.25 20.25h19.5"/><path d="M3.75 20.25V12a8.25 8.25 0 0 1 16.5 0v8.25"/><path d="M8.25 20.25v-3a3.75 3.75 0 0 1 7.5 0v3"/>',
  settings: '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.9l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1A1.7 1.7 0 0 0 9 19.4a1.7 1.7 0 0 0-1.9.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.9 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1A1.7 1.7 0 0 0 4.6 9a1.7 1.7 0 0 0-.3-1.9l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.9.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.9-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.9V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1Z"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 16v-4M12 8h.01"/>',
  phone: '<rect x="6" y="2" width="12" height="20" rx="2.6"/><path d="M10.4 5.4h3.2"/><path d="M10 18.6h4"/>',
  wifi: '<path d="M5 12.5a10 10 0 0 1 14 0"/><path d="M8.5 16a5 5 0 0 1 7 0"/><path d="M12 20h.01"/><path d="M2 9a15 15 0 0 1 20 0"/>',
  ethernet: '<rect x="2" y="14" width="20" height="7" rx="2"/><path d="M6 17.5h.01M10 17.5h.01M14 17.5h.01M18 17.5h.01"/><path d="M12 14V8"/><path d="M8 8h8"/>',
  temp: '<path d="M14 14.76V4a2 2 0 0 0-4 0v10.76a4 4 0 1 0 4 0Z"/>',
  bolt: '<path d="M13 2 4.5 13.5H11l-1 8.5L19.5 10H13l1-8Z"/>',
  refresh: '<path d="M21 12a9 9 0 1 1-3-6.7"/><path d="M21 3v6h-6"/>',
  play: '<path d="m6 3 14 9-14 9V3Z"/>',
  stop: '<rect x="5" y="5" width="14" height="14" rx="2"/>',
  restart: '<path d="M3 12a9 9 0 1 0 3-6.7"/><path d="M3 3v6h6"/>',
  right: '<path d="m9 18 6-6-6-6"/>',
  left: '<path d="m15 18-6-6 6-6"/>',
  down: '<path d="m6 9 6 6 6-6"/>',
  up: '<path d="m18 15-6-6-6 6"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
  spark: '<path d="M12 3v4M12 17v4M3 12h4M17 12h4M6.3 6.3l2.8 2.8M14.9 14.9l2.8 2.8M17.7 6.3l-2.8 2.8M9.1 14.9 6.3 17.7"/>',
  alert: '<path d="M12 4 2.5 20h19L12 4Z"/><path d="M12 10v4M12 17h.01"/>',
  check: '<path d="m4 12 5 5L20 6"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  file: '<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8l-5-5Z"/><path d="M14 3v5h5"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7Z"/>',
  key: '<circle cx="7.5" cy="15.5" r="4.5"/><path d="m11 12 9-9 3 3-2 2-3-3"/>',
  shieldAlert: '<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z"/><path d="M12 8v4M12 16h.01"/>',
  upload: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 9 5-5 5 5"/><path d="M12 4v12"/>',
  download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>',
  external: '<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M21 14v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  monitor: '<rect x="2" y="4" width="20" height="12" rx="2"/><path d="M8 20h8"/><path d="M12 16v4"/>',
  copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1"/>',
  pencil: '<path d="M12 20h9"/><path d="M16.6 3.4a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/>',
  camera: '<path d="M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3l-2.5-3Z"/><circle cx="12" cy="13" r="3"/>',
  image: '<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m21 15-5-5L5 21"/>',
  x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
  dots: '<circle cx="5" cy="12" r="1.7" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.7" fill="currentColor" stroke="none"/><circle cx="19" cy="12" r="1.7" fill="currentColor" stroke="none"/>',
  layers: '<path d="m12 2 9 5-9 5-9-5 9-5Z"/><path d="m3 12 9 5 9-5"/><path d="m3 17 9 5 9-5"/>',
  server: '<rect x="2" y="3" width="20" height="7" rx="2"/><rect x="2" y="14" width="20" height="7" rx="2"/><path d="M6 6.5h.01M6 17.5h.01"/>',
  swap: '<path d="m16 3 4 4-4 4"/><path d="M20 7H4"/><path d="m8 21-4-4 4-4"/><path d="M4 17h16"/>',
  trend: '<path d="m3 17 6-6 4 4 8-8"/><path d="M15 7h6v6"/>',
  database: '<ellipse cx="12" cy="5.5" rx="8" ry="3"/><path d="M4 5.5v13c0 1.7 3.6 3 8 3s8-1.3 8-3v-13"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
  terminal: '<path d="m4 17 6-6-6-6"/><path d="M12 19h8"/>',
  memory: '<rect x="3" y="7" width="18" height="10" rx="2"/><path d="M7 7V4M12 7V4M17 7V4M7 20v-3M12 20v-3M17 20v-3"/>',
  list: '<path d="M8 6h13M8 12h13M8 18h13"/><path d="M3 6h.01M3 12h.01M3 18h.01"/>',
  power: '<path d="M12 3v9"/><path d="M6.3 6.3a8 8 0 1 0 11.4 0"/>',
  history: '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l4 2"/>',
  wrench: '<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/>',
};

function ico(name, size = 16, stroke = 1.5) {
  const p = ICO[name] || ICO.info;
  return `<svg viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="${stroke}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${p}</svg>`;
}

/* ---------------- 工具 ---------------- */
const $ = (sel) => document.querySelector(sel);
const esc = (s) => String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

function fmtBytes(v) {
  v = Number(v) || 0;
  if (v <= 0) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = Math.floor(Math.log(v) / Math.log(1024));
  i = Math.min(i, u.length - 1);
  const f = v / Math.pow(1024, i);
  const s = i === 0 ? String(Math.round(f)) : f >= 100 ? f.toFixed(0) : f >= 10 ? f.toFixed(1) : f.toFixed(2);
  return s + ' ' + u[i];
}
const fmtRate = (v) => fmtBytes(v) + '/s';
const pct = (v) => (Number(v) || 0).toFixed(1) + '%';
function timeAgo(ts) {
  if (!ts) return '—';
  const d = Date.now() / 1000 - ts;
  if (d < 60) return '刚刚';
  if (d < 3600) return Math.floor(d / 60) + ' 分钟前';
  if (d < 86400) return Math.floor(d / 3600) + ' 小时前';
  if (d < 86400 * 30) return Math.floor(d / 86400) + ' 天前';
  return new Date(ts * 1000).toLocaleDateString('zh-CN');
}
function fmtTime(ts) {
  if (!ts) return '—';
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}
const clamp = (v, a, b) => Math.max(a, Math.min(b, v));
function levelOf(p, warn = 70, danger = 88) {
  if (p >= danger) return 'danger';
  if (p >= warn) return 'warn';
  return 'ok';
}
function sparkPath(arr, key, w = 120, h = 26) {
  if (!arr || arr.length < 2) return '';
  const vals = arr.map((x) => Number(x[key]) || 0);
  let max = Math.max(...vals, 1);
  const min = Math.min(...vals, 0);
  const span = max - min || 1;
  const step = w / (vals.length - 1);
  return vals.map((v, i) => `${i === 0 ? 'M' : 'L'}${(i * step).toFixed(1)} ${(h - ((v - min) / span) * (h - 4) - 2).toFixed(1)}`).join(' ');
}

/* 存储没有时间序列，用一条按占用率定位的平线占位（与参考应用观感一致） */
function flatSpark(p, w = 120, h = 26) {
  const y = (h - 4 - (clamp(p, 0, 100) / 100) * (h - 8)).toFixed(1);
  return `M0 ${y} L${w} ${y}`;
}

/* ---------------- 导航 ---------------- */
let AUTH = { user: '', initialized: false, no_auth: false };  // 当前登录账号，侧栏与设置页要用
let authLeaving = false;
function authGuard() {
  if (authLeaving) return;
  authLeaving = true;
  try {
    sessionStorage.setItem('xpanel_last_route', location.hash || '');   // 登录页按这个补回当前这一屏
    sessionStorage.setItem('xpanel_expired', '1');                     // 让登录页能说「会话过期，请重新登录」
  } catch (e) { /* 隐私模式忽略 */ }
  location.replace('login.html');   // 相对路径：挂着反代前缀时也不会跳丢
}

const NAV = [
  // clientOnly：只有桌面客户端（Windows / macOS）才显示——服务器形态下「本机」就是面板自己，
  // 不需要主机列表；客户端形态下本机读不到数据，第一件事永远是选一台远端主机。
  { group: '', items: [
    { id: 'hosts', name: '我的主机', ico: 'grid', clientOnly: true },
    { id: 'home', name: '首页', ico: 'home' },
  ] },
  { group: '看护', items: [
    { id: 'checkup', name: '一键体检', ico: 'checkup' },
    { id: 'security', name: '威胁防护', ico: 'shield' },
    { id: 'network', name: '连接监控', ico: 'globe' },
    { id: 'netdiag', name: '网络工具', ico: 'activity' },
    { id: 'services', name: '服务进程', ico: 'chart' },
    { id: 'notify', name: '通知中心', ico: 'bell' },
  ] },
  { group: '本机', items: [
    { id: 'disk', name: '硬盘存储', ico: 'disk' },
    { id: 'hardware', name: '硬件信息', ico: 'cpu' },
    { id: 'docker', name: 'Docker', ico: 'docker' },
    { id: 'cleanup', name: '系统清理', ico: 'trash' },
    { id: 'space', name: '空间分析', ico: 'scan' },
  ] },
  { group: '远程', items: [
    { id: 'term', name: 'SSH 终端', ico: 'terminal' },
  ] },
  { group: '系统', items: [
    { id: 'settings', name: '软件设置', ico: 'settings' },
    { id: 'about', name: '关于产品', ico: 'info' },
  ] },
];
const NAV_FLAT = NAV.flatMap((g) => g.items);
// 这些页面的数据全部来自 Linux 的 /proc、/sys；在别的系统上当「本机」打开只会是一片 0。
const NEEDS_SYSTEM = new Set(['checkup', 'security', 'network', 'netdiag', 'services', 'disk', 'hardware', 'docker', 'cleanup', 'space']);

// 页面被嵌在 iframe（例如从别的面板 / 桌面门户里打开）：窗口标题栏已有名字，
// 页面内不再重复放一份品牌头。独立浏览器打开时仍然保留。
(function detectFrame() {
  let framed = false;
  try { framed = window.self !== window.top; } catch (e) { framed = true; }
  if (framed) document.documentElement.classList.add('in-frame');
})();

const S = {
  page: 'home',
  data: {},
  loading: {},
  timer: null,
  unread: 0,
  checkup: null,
  cleanSel: {},
  dockerTab: 'containers',
  diskTab: 'disks',
  securitySel: null,
  notifyFilter: 'all',
  svcQuery: '',
};

// 移动端底部「更多」抽屉是否开着：底部导航要据此决定高亮
let sheetOpen = false;

function renderNav() {
  const hidden = new Set((S.settings && S.settings.nav_hidden) || []);
  const client = SRC.local_ok === false;
  $('#nav').innerHTML = NAV.map((g) => {
    // 首页 / 软件设置 / 关于固定显示，其余可以在「软件设置 → 页面显示」里勾掉
    const items = g.items.filter((i) => {
      if (i.clientOnly && !client) return false;
      // 客户端还没选主机时没有「当前主机」可看，留个点了会弹回来的入口只会让人困惑
      if (i.id === 'home' && client && !SRC.remote) return false;
      return !hidden.has(i.id) || ['home', 'settings', 'about'].includes(i.id);
    });
    if (!items.length) return '';
    return (g.group ? `<div class="nav-group-title">${g.group}</div>` : '') + items.map((i) => `
      <div class="nav-item ${S.page === i.id ? 'active' : ''}" data-act="nav" data-page="${i.id}">
        <span class="nav-ico">${ico(i.ico)}</span>
        <span class="nav-name">${i.id === 'home' && client ? '当前主机' : i.name}</span>
        ${i.id === 'notify' && S.unread ? `<span class="nav-badge">${S.unread}</span>` : ''}
      </div>`).join('');
  }).join('');

  // 移动端底部：4 个常用页 + 「更多」抽屉。当前页不在这 4 个里时，高亮落在「更多」上，
  // 这样不管跳到哪个页面，底部都有一处能说明"你现在在哪"。
  // 手机上只放 4 个常用页，其余进「更多」。客户端形态把「我的主机」放第一位——
  // 那是它的入口页，没理由藏在抽屉里。
  const MAIN_TAB = (SRC.local_ok === false
    ? [['hosts', '主机', 'grid'], ['home', '当前', 'home'], ['checkup', '体检', 'checkup'], ['term', '终端', 'terminal']]
    : [['home', '首页', 'home'], ['checkup', '体检', 'checkup'], ['cleanup', '清理', 'trash'], ['docker', '容器', 'docker'], ['term', '终端', 'terminal']]
  ).slice(0, 4);
  const inMainTab = MAIN_TAB.some(([id]) => id === S.page);
  $('#mtab').innerHTML = MAIN_TAB
    .map(([id, name, ic]) => `<a class="${S.page === id ? 'active' : ''}" data-act="nav" data-page="${id}">${ico(ic, 18)}<span>${name}</span></a>`).join('') +
    `<a class="${inMainTab ? '' : 'active'}" data-act="more" role="button" aria-expanded="${sheetOpen}" aria-label="全部功能">${ico('grid', 18)}<span>更多</span></a>`;
}

/* ---------------- 全部功能（底部抽屉） ----------------
   手机上底部只放得下 4 个常用页，其余 14 个页面从这里进。
   抽屉自己成一套版式：顶部拖拽条 + 标题副标 + 关闭；正文按侧栏的分组走，
   组标题是「小字 + 渐隐细线」，条目是两列描边行（图标在左、名称在右），
   不再用灰底方块堆成宫格——那样和手机上的应用抽屉没有区别，也压不出层次。 */
function moreSheetHTML() {
  const hidden = new Set((S.settings && S.settings.nav_hidden) || []);
  const groups = NAV.map((g) => ({
    title: g.group,
    items: g.items.filter((i) => {
      if (i.clientOnly && SRC.local_ok !== false) return false;
      return !hidden.has(i.id) || ['home', 'settings', 'about'].includes(i.id);
    }),
  })).filter((g) => g.items.length);
  const total = groups.reduce((n, g) => n + g.items.length, 0);

  const body = groups.map((g) => {
    // 单数时最后一项横跨两列，免得右下角空洞洞地空一格
    const odd = g.items.length % 2 === 1;
    const cells = g.items.map((i, k) => `
      <div class="fs-item${S.page === i.id ? ' on' : ''}${odd && k === g.items.length - 1 ? ' wide' : ''}"
           data-act="nav" data-page="${i.id}" role="button">
        ${ico(i.ico, 17)}<span>${i.name}</span>
      </div>`).join('');
    return `<div class="fs-group">${g.title ? `<div class="fs-gt">${g.title}</div>` : ''}<div class="fs-grid">${cells}</div></div>`;
  }).join('');

  return `<div class="sheet-mask" id="moreMask">
    <div class="fn-sheet" id="fnSheet" role="dialog" aria-modal="true" aria-label="全部功能">
      <div class="fs-grab"></div>
      <div class="fs-head">
        <div class="fs-headtx">
          <div class="fs-title">全部功能</div>
          <div class="fs-sub">${total} 个页面 · 点按直达</div>
        </div>
        <button class="fs-x" data-act="more-close" aria-label="关闭">${ico('x', 16)}</button>
      </div>
      <div class="fs-body">${body}
        <button class="fs-src" type="button" data-act="src-pick">
          <span class="fs-src-k">数据源</span>
          <span class="fs-src-v" id="fsSrcName">${esc(srcLabel())}</span>
          <span class="fs-src-go">切换</span>
        </button>
        <div class="fs-acct"><span>${esc(AUTH.user || 'admin')}</span>
          ${AUTH.no_auth ? '' : '<button class="fs-out" type="button" data-act="logout">退出登录</button>'}</div>
      </div>
    </div>
  </div>`;
}

function openMore() {
  if (sheetOpen) return;
  const root = $('#sheetRoot');
  if (!root) return;
  sheetOpen = true;
  root.innerHTML = moreSheetHTML();
  renderNav(); // 「更多」翻成高亮态
  const mask = $('#moreMask');
  requestAnimationFrame(() => mask.classList.add('show'));
  document.body.classList.add('sheet-on');
  mask.addEventListener('click', (e) => { if (e.target === mask) closeMore(); });
  sheetDrag($('#fnSheet'), mask);
  // 正文滚起来以后，标题栏下压一道浅阴影，把"标题固定、内容在下面动"这层关系做出来
  const sheet = $('#fnSheet');
  const body = sheet.querySelector('.fs-body');
  if (body) {
    body.addEventListener('scroll', () => {
      sheet.classList.toggle('scrolled', body.scrollTop > 4);
    }, { passive: true });
  }
  onSheetKey(true);
}

function closeMore() {
  if (!sheetOpen) return;
  sheetOpen = false;
  const mask = $('#moreMask');
  if (!mask) { sheetOpen = false; return; }
  mask.classList.remove('show');
  mask.style.opacity = '';
  document.body.classList.remove('sheet-on');
  onSheetKey(false);
  renderNav();
  // 等退场动画走完再清空，否则 DOM 一撤就没有下滑的过程
  setTimeout(() => { if (!sheetOpen) $('#sheetRoot').innerHTML = ''; }, 280);
}

/* Esc 关闭；只在抽屉开着时挂键盘监听，避免和别的弹窗抢键 */
function onSheetKey(on) {
  if (on) document.addEventListener('keydown', sheetKey);
  else document.removeEventListener('keydown', sheetKey);
}
function sheetKey(e) {
  if (e.key === 'Escape') closeMore();
}

/* 手指下拉关闭：正文滚到顶以后继续往下拖，整块跟着走，松手过了 90px 就收 */
function sheetDrag(sheet, mask) {
  if (!sheet) return;
  let y0 = 0, dy = 0, dragging = false;
  const body = sheet.querySelector('.fs-body');
  sheet.addEventListener('touchstart', (e) => {
    if (e.touches.length !== 1) return;
    y0 = e.touches[0].clientY;
    dy = 0;
    dragging = true;
    sheet.style.transition = 'none';
  }, { passive: true });
  sheet.addEventListener('touchmove', (e) => {
    if (!dragging) return;
    const d = e.touches[0].clientY - y0;
    if (d <= 0 || (body && body.scrollTop > 0)) {
      dy = 0;
      sheet.style.transform = '';
      return;
    }
    dy = d;
    sheet.style.transform = `translateY(${d}px)`;
    mask.style.opacity = String(Math.max(0.25, 1 - d / 400));
  }, { passive: true });
  sheet.addEventListener('touchend', () => {
    if (!dragging) return;
    dragging = false;
    sheet.style.transition = '';
    if (dy > 90) { closeMore(); return; }
    sheet.style.transform = '';
    mask.style.opacity = '';
  });
}

/* ---------------- API ---------------- */
// 挂在反向代理的子路径下时（/panel/ 之类），接口要用相对前缀，不能用站点根路径
const API_BASE = location.pathname.replace(/\/index\.html$/, '').replace(/\/+$/, '');

async function api(path, opt) {
  const res = await fetch(API_BASE + path, Object.assign({ headers: { 'Content-Type': 'application/json' } }, opt));
  if (res.status === 401) {
    // 会话过期：整页跳登录，登录后回到当前这一屏。
    // 用 replace 而不是 href，否则按返回键会回到刚才那页、又被踢回来，形成死循环；
    // authGuard 保证并发请求只触发一次跳转。
    authGuard();
    throw new Error('未登录');
  }
  if (!res.ok) {
    // 后端出错时正文里带着人话（端口被占用、要密码…），别把它折成一句 HTTP 500
    let msg = 'HTTP ' + res.status;
    try {
      const j = await res.json();
      if (j && j.error) msg = j.error;
    } catch (e) { /* 不是 JSON 就用状态码 */ }
    throw new Error(msg);
  }
  const json = await res.json();
  if (json && json.ok === false) throw new Error(json.error || '请求失败');
  return json.data;
}

function toast(msg, ms = 2200) {
  const t = $('#toast');
  t.textContent = msg;
  t.classList.add('show');
  clearTimeout(t._t);
  t._t = setTimeout(() => t.classList.remove('show'), ms);
}

/* ---------------- 加载遮罩（屏幕中央转圈） ----------------
   一次加载常常叠着好几层（切页 → 取主机卡片 → 切数据源连 SSH），用计数管：
   谁 loadShow 谁 loadHide，最后一个走了才收起。
   - 遮罩在 index.html 里就是显示着的：整页重载后 JS 还在解析时先看到转圈，
     比先白屏一下再出内容好
   - 130ms 内就回来的请求干脆不出现，免得一闪而过比没有更烦
   - 已经出现的至少留 420ms，否则看起来像 "抖了一下"
   - 文案取最后一次调用的：最内层那步最具体（如「正在连接 家里的 NAS…」） */
const LOAD = { n: 0, at: Date.now(), showT: 0, hideT: 0 };

function loadShow(text) {
  LOAD.n++;
  const mask = $('#loadMask');
  if (!mask) return;
  const txt = $('#loadTxt');
  if (text && txt) txt.textContent = text;
  clearTimeout(LOAD.hideT);
  if (mask.classList.contains('on') || LOAD.showT) return;
  LOAD.showT = setTimeout(() => {
    LOAD.showT = 0;
    if (LOAD.n <= 0) return;
    mask.hidden = false;
    // 先摘掉 hidden 再等一帧加 .on：否则浏览器会把首帧和显示合成一步，淡入不生效
    requestAnimationFrame(() => {
      mask.classList.add('on');
      LOAD.at = Date.now();
    });
  }, 130);
}

function loadHide() {
  LOAD.n = Math.max(0, LOAD.n - 1);
  if (LOAD.n > 0) return;
  clearTimeout(LOAD.showT);
  LOAD.showT = 0;
  const mask = $('#loadMask');
  if (!mask) return;
  const wait = mask.classList.contains('on') ? Math.max(0, 420 - (Date.now() - LOAD.at)) : 0;
  clearTimeout(LOAD.hideT);
  LOAD.hideT = setTimeout(() => {
    if (LOAD.n > 0) return;
    mask.classList.remove('on');
    LOAD.hideT = setTimeout(() => {
      if (LOAD.n === 0) mask.hidden = true;
    }, 200);
  }, wait);
}

function fileHint(page) {
  return (LAZY[page] || '页面脚本') + ' 没加载出来';
}

/* ---------------- 按需加载 / 轮询 ---------------- */
// Docker / 空间分析 / 硬件这三个脚本只在各自页面用得到，不进首屏
const LAZY = { docker: 'docker.js', space: 'space2.js', hardware: 'hardware.js' };
const LAZY_STATE = {};

function lazyLoad(file) {
  if (LAZY_STATE[file]) return LAZY_STATE[file];
  LAZY_STATE[file] = new Promise((resolve, reject) => {
    const s = document.createElement('script');
    s.src = file;
    s.async = true;
    s.onload = () => resolve();
    s.onerror = () => { delete LAZY_STATE[file]; reject(new Error('脚本加载失败：' + file)); };
    document.head.appendChild(s);
  });
  return LAZY_STATE[file];
}

// 轮询统一入口：切页自动停，标签页切到后台自动跳过那一拍
const POLL = {};
function pollStart(name, ms, fn) {
  pollStop(name);
  const id = setInterval(() => {
    if (document.hidden || POLL[name] !== id) return;
    try { Promise.resolve(fn()).catch(() => {}); } catch (e) { /* 单次失败不影响下一拍 */ }
  }, ms);
  POLL[name] = id;
}
function pollStop(name) {
  if (POLL[name]) { clearInterval(POLL[name]); delete POLL[name]; }
}
function pollStopAll() { Object.keys(POLL).forEach(pollStop); }

/* ---------------- 路由 ---------------- */
function go(page, query) {
  S.page = page;
  /* query 用于带参数直达（如通知里的 security?tab=scan）：页面自己的 PAGES.xxx 会从 hash 里读 */
  const h = '#/' + page + (query ? '?' + query : '');
  if (location.hash !== h) location.hash = h;
  renderNav();
  render();
  const main = document.querySelector('.main');
  if (main) main.scrollTop = 0;
}

function pageFromHash() {
  const m = (location.hash || '').match(/^#\/([a-z]+)/);
  const id = m ? m[1] : 'home';
  if (id === 'screen' || NAV_FLAT.some((n) => n.id === id)) return id;
  return 'home';
}

async function render(forceAnim) {
  clearInterval(S.timer);
  S.timer = null;
  pollStopAll();
  // 客户端形态下「本机」没有可读数据，首页只能是「我的主机」：
  // 没有选主机时打开 #/home 直接落到主机列表，免得停在一屏无从下手的空页面。
  if (S.page === 'home' && SRC.local_ok === false && !SRC.remote) {
    S.page = 'hosts';
  }
  // 客户端的第一屏没有 hash 时补上 #/hosts，刷新 / 前进后退的行为才和地址栏一致
  if (S.page === 'hosts' && !location.hash) {
    try { history.replaceState(null, '', '#/hosts'); } catch (e) { /* 老 webview 忽略 */ }
  }
  const page = S.page;
  S.hash = location.hash;   // 记下这一趟画的是哪个 hash，hashchange 用它判断「只换了 tab」
  const view = $('#view');
  const fn = PAGES[page];
  const pageName = (NAV_FLAT.find((n) => n.id === page) || {}).name || '页面';
  // dataset.page 是"当前这一屏是谁"，页面里的异步回调靠它判断自己是否已被切走，
  // 否则慢请求回来时会把内容盖到别的页面上（看起来就像自动跳回首页）。
  // forceAnim：脚本按需加载完成后会再渲染一次，这一趟也要重播入场，否则内容像"凭空出现"
  const switched = forceAnim === true || view.dataset.page !== page;
  // 终端页离开时必须拆掉 xterm 与 WebSocket：否则人走了会话还在远端跑着，
  // 回来又是一个新的，旧的那个永远占着一条连接。
  if (view.dataset.page === 'term' && page !== 'term' && typeof tmTeardown === 'function') tmTeardown();
  view.dataset.page = page;
  if (!fn && LAZY[page]) {
    /* 只有这一页用得到的脚本：进页面再取，取回来重新渲染 */
    view.innerHTML = skeleton(page);
    loadShow('正在加载「' + pageName + '」…');
    lazyLoad(LAZY[page])
      .then(() => { if (S.page === page && PAGES[page]) render(true); })
      .catch(() => {
        if (S.page !== page) return;
        view.innerHTML = '<div class="card"><div class="card-head"><b>页面脚本没加载出来</b></div>' +
          '<div class="hint">' + fileHint(page) + '，检查网络后点侧边栏重试。</div></div>';
      })
      .finally(() => loadHide());
    return;
  }
  if (!fn) {
    /* 脚本还没加载完就渲染时会出现这个：等一拍重试，而不是直接甩「页面不存在」 */
    if (NAV_FLAT.some((n) => n.id === page) && !S.retried) {
      S.retried = page;
      setTimeout(() => { if (S.page === page) { S.retried = ''; render(true); } }, 120);
      return;
    }
    view.innerHTML = '<div class="card">页面不存在</div>';
    return;
  }
  if (switched) view.innerHTML = skeleton(page);
  // 非 Linux 平台选「本机」：这些页面全靠 /proc、/sys 取数，硬画就是一排 0。
  if (!SRC.remote && SRC.local_ok === false && NEEDS_SYSTEM.has(page)) {
    renderNeedHost(view, NAV_FLAT.find((n) => n.id === page)?.name || '');
    return;
  }
  // 只在真正换页时转圈：页内换 tab（?tab=）本来就没有中间的空白，转了反而像卡了
  const busyText = page === 'hosts' ? '正在读取主机状态…'
    : page === 'home' ? '正在读取主机数据…'
      : '正在加载「' + pageName + '」…';
  if (switched) loadShow(busyText);
  try {
    await fn(view);
    if (view.dataset.page === page) animateIn(view);
  } catch (e) {
    if (view.dataset.page !== page) return;
    view.innerHTML = `<div class="card"><div class="row">${ico('alert', 16)}<b>页面加载失败</b></div>
      <div class="tiny muted" style="margin-top:8px">${esc(e.message)}</div>
      <button class="btn btn-sm" style="margin-top:12px" data-act="reload">重试</button></div>`;
  } finally {
    if (switched) loadHide();
  }
}

/* ---------------- 动效 ---------------- */
/* 只在切页时播一次入场：给块编号，CSS 用 --i/--j/--k 做阶梯延迟；
   1.2 秒后撤掉类，这样轮询把 innerHTML 整个重画时不会又从头晃一遍。
   动效本身在 style.css 末尾的「动效」段，且尊重系统的"减少动态效果"。 */
let animTimer = 0;
const REDUCE_MOTION = window.matchMedia ? window.matchMedia('(prefers-reduced-motion: reduce)') : null;

function animateIn(view) {
  if (REDUCE_MOTION && REDUCE_MOTION.matches) return;
  view.classList.remove('page-enter');
  void view.offsetWidth; // 强制重排，连续切回同一页也能重播
  const tag = (list, prop, cap) => { for (let i = 0; i < list.length; i++) list[i].style.setProperty(prop, Math.min(i, cap)); };
  tag(view.children, '--i', 8);
  tag(view.querySelectorAll('.card, .stat, .hx-tile, .hx-mtr, .hw-sec, .dk-table, .nc-card, .sf-bar'), '--j', 10);
  tag(view.querySelectorAll('table.tb tbody tr, .dk-tr, .rc-row'), '--k', 14);
  view.classList.add('page-enter');
  clearTimeout(animTimer);
  animTimer = setTimeout(() => view.classList.remove('page-enter'), 1200);
}

// 切页瞬间先垫一层骨架，避免接口慢时白屏
function skeleton(page) {
  const title = (NAV_FLAT.find((n) => n.id === page) || {}).name || '';
  return `<div class="skel">
    <div class="skel-h">
      <div class="skel-bar" style="width:150px;height:16px"></div>
      <div class="skel-bar" style="width:80px;height:12px"></div>
    </div>
    <div class="skel-row">
      <div class="skel-card"></div><div class="skel-card"></div><div class="skel-card"></div>
    </div>
    <div class="skel-block"></div>
    <div class="skel-hint">正在加载${title ? '「' + esc(title) + '」' : ''}…</div>
  </div>`;
}

/* ---------------- 公共片段 ---------------- */
function barHeader(hostLine, acts) {
  return `<div class="sf-bar">
    <div class="sf-host"><span class="sf-dot" id="liveDot"></span>
      <span class="sf-name">${esc(hostLine.name)}</span>
      <span class="sf-11">${esc(hostLine.sub)}</span>
    </div>
    <div class="sf-acts">${acts || ''}</div>
  </div>`;
}

function pageHead(title, sub, acts) {
  return `<div class="sf-bar">
    <div class="sf-host"><span class="sf-name" style="font-size:15px">${esc(title)}</span>
      <span class="sf-11">${esc(sub || '')}</span></div>
    <div class="sf-acts">${acts || ''}</div>
  </div>`;
}

const statCard = (k, v, unit, f, ic) => `<div class="stat">
  <div class="stat-k">${ic ? ico(ic, 13) : ''}${esc(k)}</div>
  <div class="stat-v">${v}${unit ? `<small>${unit}</small>` : ''}</div>
  <div class="stat-f">${esc(f || '')}</div>
</div>`;

const kvRow = (k, v) => `<div class="kv"><span class="k">${esc(k)}</span><span class="v">${v}</span></div>`;

/* ---------------- 首页 ---------------- */
const PAGES = {};

PAGES.home = async (view) => {
  // 兜底：客户端形态还没选主机时不该走到这里（render() 已经改道），
  // 万一被直接调用，也别停在一屏读不到数据的页面上。
  if (SRC.local_ok === false && !SRC.remote) { go('hosts'); return; }
  let busy = false;
  const load = async () => {
    const d = await api('/api/overview');
    // 请求回来时用户可能已经切到别的页面，不要再画到当前屏上
    if (view.dataset.page !== 'home') return;
    S.data.home = d;
    S.unread = d.notify_unread || 0;
    renderHome(view, d);
    renderNav();
  };
  await load();
  // 5 秒一拍：服务端那里总览是几毫秒的缓存命中，轮询本身不会再压 CPU；
  // 标签页切到后台时这套会自己跳过（pollStart 里判断 document.hidden）
  pollStart('home', 5000, async () => {
    if (busy || view.dataset.page !== 'home') return;
    busy = true;
    try { await load(); } catch (e) { /* 轮询失败保持上一帧 */ }
    finally { busy = false; }
  });
};

// 非 Linux 平台选「本机」时的说明页：把定位说清楚，别让人对着满屏 0 猜是不是坏了。
// area 为空表示首页，非空表示某个具体页面（「硬盘存储 需要一台 Linux 主机」）。
function renderNeedHost(view, area) {
  const os = SRC.platform === 'windows' ? 'Windows' : SRC.platform === 'darwin' ? 'macOS' : (SRC.platform || '这个系统');
  const hosts = (SRC.hosts || []).filter((x) => x.kind !== 'local');
  const title = area ? `${area} 需要一台 Linux 主机` : `面板跑在 ${os} 上，本机没有可读的系统数据`;
  view.innerHTML = `<div class="card" style="max-width:760px">
    <div class="row">${ico('terminal', 16)}<b>${esc(title)}</b></div>
    <div class="tiny muted" style="margin:10px 0 16px;line-height:1.95">
      XPanel 的读数是从 Linux 的 <span class="mono">/proc</span>、<span class="mono">/sys</span> 里取的。
      ${area ? `这一页的数据只能从 Linux 主机上取 —— 用 SSH 连一台，立刻就有内容。` : `在 ${esc(os)} 上它只承担「控制台」的角色。`}
      用 SSH 连一台 Linux 主机，看到的就是那台机器的 CPU、内存、磁盘、进程、Docker 与网络。<br>
      目标机上不用安装任何东西，只要有 SSH 账号。
    </div>
    <button class="btn btn-primary" data-act="src-pick">${hosts.length ? '选择一台主机' : '添加一台 Linux 主机'}</button>
    <div class="tiny muted" style="margin-top:12px">本机能读到的只有主机名、磁盘容量这类零散信息，健康分、进程、网络都不可用。</div>
  </div>`;
}

function renderHome(view, d) {
  // Windows / macOS 上「本机」没有可读数据：这种情况应当由 render() 改道到「我的主机」，
  // 走到这里说明状态刚变过（比如刚把数据源切回本机），再改一次道即可。
  if (!SRC.remote && SRC.local_ok === false) { go('hosts'); return; }
  const h = d.host;
  const mem = d.mem;
  const cpu = d.cpu;
  const temp = d.temp || 0;
  const disks = (d.disks || []).filter((x) => x.mount !== '/boot' && x.mount !== '/boot/efi');
  const worst = disks.slice().sort((a, b) => b.percent - a.percent)[0] || { percent: 0, mount: '/', used: 0, total: 0, avail: 0 };
  const net = d.net || { rx: 0, tx: 0, ifaces: [] };
  const procs = d.procs || [];
  const hist = d.history || [];
  const ck = d.checkup || { score: -1 };
  const dk = d.docker || {};

  // 健康环
  const score = ck.score >= 0 ? ck.score : -1;
  const ringColor = score < 0 ? '#d2d7e1' : score >= 90 ? '#0f9d58' : score >= 75 ? '#2563eb' : score >= 60 ? '#d98324' : '#d94a4a';
  const C = 2 * Math.PI * 45;
  const dash = C.toFixed(1);
  const offset = score < 0 ? C : (C * (1 - score / 100)).toFixed(1);
  const verdict = score < 0 ? '还没有体检过，跑一次看看整体情况'
    : score >= 90 ? '整机状态很好，没有需要处理的问题'
      : score >= 75 ? '基本正常，有 ' + (ck.issues || 0) + ' 项建议看一眼'
        : '发现 ' + (ck.issues || 0) + ' 项需要处理的问题';

  const warnProcs = procs.filter((p) => p.cpu > 60).length;
  const ifaces = net.ifaces || [];
  const netState = ifaces.some((i) => i.has_v4) ? 'ok' : 'warn';
  const diskState = levelOf(worst.percent, 82, 92);

  const tiles = [
    { k: 'network', label: '网络', value: ifaces.filter((i) => i.has_v4).length + '/' + ifaces.length, unit: '在线', note: '下行 ' + fmtRate(net.rx) + ' · 上行 ' + fmtRate(net.tx), st: netState, stText: netState === 'ok' ? '正常' : '异常' },
    { k: 'docker', label: 'Docker', value: (dk.running || 0) + '/' + (dk.total || 0), unit: '运行', note: (dk.total || 0) ? (dk.projects || 0) + ' 个编排项目 · ' + (dk.images || 0) + ' 个镜像' : (dk.state === 'deny' ? '当前账号无 docker.sock 权限' : dk.state === 'down' ? '守护进程未运行' : '没有容器或未安装 Docker'), st: dk.total ? 'ok' : dk.state === 'deny' || dk.state === 'down' ? 'warn' : 'plain', stText: dk.total ? '正常' : dk.state === 'deny' ? '无权限' : dk.state === 'down' ? '未运行' : '—' },
    { k: 'disk', label: '存储', value: worst.percent.toFixed(0), unit: '% 已用', note: worst.mount + ' · ' + fmtBytes(worst.avail) + ' 可用', st: diskState, stText: diskState === 'ok' ? '正常' : diskState === 'warn' ? '留意' : '告急' },
    { k: 'power', label: '温度', value: temp ? temp.toFixed(1) : '—', unit: temp ? '℃' : '', note: '负载 ' + (d.load || [0])[0] + ' · ' + cpu.cores + ' 核', st: temp >= 78 ? 'danger' : temp >= 66 ? 'warn' : 'ok', stText: temp >= 78 ? '过热' : temp >= 66 ? '偏高' : '正常' },
  ];

  const meters = [
    { key: 'cpu', label: 'CPU', value: cpu.percent.toFixed(1), unit: '%', p: cpu.percent, sub: '负载 ' + (d.load || [0, 0, 0]).join(' / '), spark: sparkPath(hist, 'cpu') },
    { key: 'mem', label: '内存', value: mem.percent.toFixed(1), unit: '%', p: mem.percent, sub: fmtBytes(mem.used) + ' / ' + fmtBytes(mem.total) + '，可用 ' + fmtBytes(mem.available), spark: sparkPath(hist, 'mem') },
    { key: 'disk', label: '存储', value: worst.percent.toFixed(0), unit: '%', p: worst.percent, sub: fmtBytes(worst.used) + ' / ' + fmtBytes(worst.total) + ' · ' + disks.length + ' 盘区', spark: flatSpark(worst.percent) },
    { key: 'net', label: '网络', value: '↓' + fmtBytes(net.rx).split(' ')[0], unit: ' ' + fmtBytes(net.rx).split(' ')[1] + '/s', p: Math.min(100, (net.rx / (1024 * 1024)) * 20), sub: '上行 ' + fmtRate(net.tx) + '，累计 ↓' + fmtBytes(net.total ? net.total.rx : 0), spark: sparkPath(hist, 'rx') },
    { key: 'temp', label: '温度', value: temp ? temp.toFixed(1) : '—', unit: temp ? '℃' : '', p: temp ? clamp((temp / 90) * 100, 0, 100) : 0, sub: '主板 ' + (temp ? temp.toFixed(0) : '—') + '℃ · ' + cpu.cores + ' 核 ' + esc(cpu.model || ''), stroke: temp >= 78 ? '#d94a4a' : temp >= 66 ? '#d98324' : '#2563eb', spark: sparkPath(hist, 'temp') || flatSpark(temp ? clamp((temp / 90) * 100, 0, 100) : 0) },
  ];

  /* 首页三格「对外可见面」：公网 IP、对外端口、SSH 端口，全部来自 /api/overview */
  const allPorts = d.ports || [];
  const openPorts = allPorts.filter((p) => p.addr === '0.0.0.0' || p.addr === '::' || p.addr === '*');
  const ssh = allPorts.find((p) => /ssh/i.test(p.process || ''));
  const remoteTiles = [
    {
      k: 'ip', label: '公网 IP', mono: true, value: d.public_ip || '未获取',
      note: d.public_ip ? '本机出口地址' : '没有取到，可能不通外网',
      st: d.public_ip ? 'ok' : 'plain', stText: d.public_ip ? '已获取' : '未获取',
    },
    {
      k: 'ports', label: '对外端口', value: String(openPorts.length), unit: '个',
      note: '共 ' + allPorts.length + ' 个监听端口',
      st: openPorts.length ? 'warn' : 'ok', stText: openPorts.length ? '注意暴露' : '未暴露',
    },
    {
      k: 'ssh', label: 'SSH 端口', mono: !!ssh, value: ssh ? ssh.port : '未开放',
      note: ssh ? (ssh.addr === '0.0.0.0' || ssh.addr === '::' ? '对所有网卡开放' : '仅监听 ' + ssh.addr) : '没有 sshd 在监听',
      st: ssh ? 'ok' : 'plain', stText: ssh ? '已开启' : '未开启',
    },
  ];

  const dockerLines = [
    ['s-img', '镜像', fmtBytes(dk.img_bytes || 0)],
  ];

  // 顶栏按键跟着设置走：大屏可关、AI 没启用就不显示
  const stSet = S.settings || {};
  const scOn = stSet.screen_enabled !== false;
  const aiOn = !!(stSet.ai && stSet.ai.enabled);
  const scAttr = (stSet.screen_open === 'embed') ? '' : 'target="_blank" rel="noopener"';
  const topActs = [
    // 客户端里这一屏是「某台主机的面板」，得有一条路退回主机列表
    SRC.local_ok === false ? `<button class="sf-btn" data-act="nav" data-page="hosts">${ico('left', 14)}我的主机</button>` : '',
    scOn ? `<a class="sf-btn" href="#/screen" ${scAttr}>${ico('gauge', 14)}监控大屏</a>` : '',
    aiOn ? `<button class="sf-btn" data-act="askai">${ico('spark', 14)}问 AI</button>` : '',
  ].filter(Boolean).join(' ');

  view.innerHTML = `
  ${barHeader({ name: h.hostname, sub: `${h.os} · 内核 ${h.kernel} · 已运行 ${h.uptime}` }, topActs)}

  <div class="panel" style="border-radius:0 0 8px 8px;border-top:none">
    <div class="hx-hero">
      <div class="hx-hleft">
        <div class="hx-ring">
          <svg width="104" height="104" viewBox="0 0 104 104">
            <circle cx="52" cy="52" r="45" fill="none" stroke="#f4f6f9" stroke-width="9"></circle>
            <circle cx="52" cy="52" r="45" fill="none" stroke="${ringColor}" stroke-width="9" stroke-linecap="round"
              stroke-dasharray="${dash}" stroke-dashoffset="${offset}" transform="rotate(-90 52 52)" class="hx-ring-fg"></circle>
          </svg>
          <div class="hx-ring-in">
            <span class="hx-ring-n">${score >= 0 ? score : '—'}<small>${score >= 0 ? '分' : ''}</small></span>
            <span class="hx-ring-l">设备健康</span>
          </div>
        </div>
        <div class="hx-hstate">
          <p class="hx-verdict">${esc(verdict)}</p>
          <p class="hx-verdict-sub">点右上角「一键体检」开始，约&nbsp;20&nbsp;秒</p>
          <div class="hx-today">
            <div class="hx-td lv-${diskState}"><span class="hx-td-k">变了什么</span><span class="hx-td-t"><i></i><span>已开始记录今天的基线，明天这里告诉你变了什么</span></span></div>
            <div class="hx-td lv-${warnProcs ? 'warn' : 'ok'}"><span class="hx-td-k">有人敲门吗</span><span class="hx-td-t"><i></i><span>对外开着 ${(d.ports || []).filter((p) => p.addr === "0.0.0.0" || p.addr === "::" || p.addr === "*").length} 个端口，近 24 小时未被封禁</span></span></div>
            <div class="hx-td lv-${ck.issues ? 'warn' : 'ok'} hx-td-go" data-act="nav" data-page="checkup"><span class="hx-td-k">该做什么</span><span class="hx-td-t"><i></i><span>${ck.issues ? '体检发现 ' + ck.issues + ' 项待处理' : '暂时没有待处理事项'}</span></span></div>
          </div>
        </div>
      </div>
      <div class="hx-tiles">
        ${tiles.map((t) => `
          <div class="hx-tile" data-act="nav" data-page="${t.k === 'disk' ? 'disk' : t.k === 'docker' ? 'docker' : t.k === 'network' ? 'network' : 'hardware'}">
            <div class="hx-tile-h">${ico(t.k === 'network' ? 'globe' : t.k === 'docker' ? 'docker' : t.k === 'disk' ? 'disk' : 'temp', 13)}${t.label}
              <em class="chip ${t.st === 'ok' ? 'ok' : t.st === 'warn' ? 'warn' : t.st === 'danger' ? 'danger' : 'plain'}" style="margin-left:auto;height:18px;line-height:18px">${t.stText || (t.st === 'ok' ? '正常' : t.st === 'warn' ? '留意' : t.st === 'danger' ? '异常' : '未配置')}</em>
            </div>
            <div class="hx-tile-v">${esc(t.value)}<small>${esc(t.unit)}</small></div>
            <div class="hx-tile-f">${esc(t.note)}</div>
          </div>`).join('')}
      </div>
    </div>
  </div>

  <div class="sec hx-meters">
    ${meters.map((m) => {
      const lv = levelOf(m.p, 70, 88);
      const sc = m.stroke || (lv === 'ok' ? '#2563eb' : lv === 'warn' ? '#d98324' : '#d94a4a');
      return `
      <div class="hx-mtr">
        <div class="hx-mtr-k">${ico(m.key === 'cpu' ? 'cpu' : m.key === 'mem' ? 'memory' : m.key === 'disk' ? 'disk' : m.key === 'net' ? 'globe' : 'temp', 13)}${m.label}
          <em class="chip ${lv}" style="height:18px;line-height:18px">${lv === 'ok' ? '正常' : lv === 'warn' ? '偏高' : '告急'}</em>
        </div>
        <div class="hx-mtr-v">${m.value}<small>${m.unit}</small></div>
        <div class="bar ${lv}"><i style="width:${clamp(m.p, 0, 100)}%"></i></div>
        ${m.spark ? `<svg class="hx-spark" viewBox="0 0 120 26" preserveAspectRatio="none"><path d="${m.spark} L120,26 L0,26 Z" fill="${sc}" fill-opacity=".1" stroke="none"></path><path d="${m.spark}" fill="none" stroke="${sc}" stroke-width="1.4" stroke-linejoin="round" stroke-linecap="round"></path></svg>` : '<div style="height:26px"></div>'}
        <div class="hx-mtr-sub" title="${esc(m.sub)}">${esc(m.sub)}</div>
      </div>`;
    }).join('')}
  </div>

  <div class="sec hx-remote">
    ${remoteTiles.map((t) => `
      <div class="hx-tile">
        <div class="hx-tile-h">${ico(t.k === 'ip' ? 'globe' : t.k === 'ports' ? 'list' : 'terminal', 13)}${t.label}
          <em class="chip ${t.st === 'ok' ? 'ok' : t.st === 'warn' ? 'warn' : 'plain'}" style="margin-left:auto;height:18px;line-height:18px">${esc(t.stText)}</em></div>
        <div class="hx-tile-v ${t.mono ? 'mono' : ''} ${String(t.value).length > 15 ? 'sm' : ''}">${esc(t.value)}<small>${esc(t.unit || '')}</small></div>
        <div class="hx-tile-f">${esc(t.note)}</div>
      </div>`).join('')}
  </div>

  <div class="sec hx-cols3">
    <div class="hx-col">
      <div class="hx-ct">${ico('bolt', 14)}吃资源的程序
        <span class="hx-lg"><i class="cpu"></i>CPU<i class="mem"></i>内存</span>
        <span class="more" data-act="nav" data-page="services">全部进程 ›</span>
      </div>
      ${procs.length ? procs.map((p) => `
        <div class="hx-prow">
          <span class="hx-pico">${ico('terminal', 12)}</span>
          <span class="hx-pname" title="${esc(p.args || p.comm)}">${esc(p.comm)}</span>
          <span class="hx-pbars">
            <span class="hx-pbar cpu"><i style="width:${clamp(p.cpu, 0, 100)}%"></i></span>
            <span class="hx-pbar mem"><i style="width:${clamp(p.mem_pct * 3, 0, 100)}%"></i></span>
          </span>
          <span class="hx-pcpu">${p.cpu.toFixed(1)}%</span>
          <span class="hx-pmem">${p.mem_pct.toFixed(1)}%</span>
        </div>`).join('') : '<div class="empty">暂无数据</div>'}
    </div>

    <div class="hx-col">
      <div class="hx-ct">${ico('docker', 14)}Docker<span class="more" data-act="nav" data-page="docker">管理 ›</span></div>
      <div class="hx-dk-top">
        ${dk.state && dk.state !== 'ok'
      ? `<div class="hx-dk-note">${dk.state === 'deny' ? '当前账号没有 docker.sock 权限，看不到容器（把账号加进 docker 组后重连）' : dk.state === 'none' ? '这台机器上没有装 Docker' : 'Docker 守护进程没有运行'}</div>`
      : `<div class="hx-dk"><b>${dk.running || 0}<small>/${dk.total || 0}</small></b><span>容器运行中</span></div>
        <div class="hx-dk"><b>${dk.projects || 0}</b><span>编排项目</span></div>
        <div class="hx-dk"><b>${dk.images || 0}</b><span>本地镜像</span></div>
        <div class="hx-dk"><b class="hx-ok">${0}</b><span>可更新</span></div>`}
      </div>
      <div class="hx-dk-line"><i class="s-img"></i>镜像 ${esc(dk.img_text || '—')}<b>可回收 ${esc(dk.img_reclaim || '—')}</b></div>
      <div class="hx-dk-line"><i class="s-build"></i>构建缓存 ${esc(dk.build_text || '—')}<b>可清理 ${esc(dk.build_reclaim || '—')}</b></div>
      <div class="hx-dk-line"><i class="s-ctr"></i>容器占用 ${esc(dk.ctr_text || '—')}<b>数据卷 ${esc(dk.data_count || '—')}</b></div>
    </div>

    <div class="hx-col">
      <div class="hx-ct">${ico('wifi', 14)}网络连接 <span class="tiny muted" style="font-weight:400">${(d.conns || []).length ? (d.conns || []).length + ' 条活跃' : (net.ifaces || []).length + ' 个网卡'}</span>
        <span class="more" data-act="nav" data-page="network">全部连接 ›</span></div>
      ${(d.conns || []).length
      ? (d.conns || []).slice(0, 6).map((c) => `
        <div class="hx-conn"><span class="dot"></span>
          <span class="grow ellip mono" style="font-size:12px">${esc(c.remote)}</span>
          <span class="tiny muted">${esc((c.local || '').split(':').pop())}</span>
        </div>`).join('')
      : (net.ifaces || []).slice(0, 5).map((i) => `
        <div class="hx-conn"><span class="dot" style="background:${i.has_v4 ? '#0f9d58' : '#d2d7e1'}"></span>
          <span class="grow ellip">${esc(i.name)} <span class="tiny muted">${esc(i.ip || '无地址')}</span></span>
          <span class="tiny muted">↓${fmtBytes(i.rx_rate)}/s</span>
        </div>`).join('') || '<div class="empty">暂无数据</div>'}
    </div>
  </div>

  <div class="sec hx-cols2">
    <div class="hx-col">
      <div class="hx-ct">${ico('disk', 14)}存储空间 <span class="tiny muted" style="font-weight:400">已用 ${fmtBytes(disks.reduce((a, b) => a + b.used, 0))} / ${fmtBytes(disks.reduce((a, b) => a + b.total, 0))}</span>
        <span class="more" data-act="nav" data-page="disk">详情 ›</span></div>
      ${disks.length ? disks.slice(0, 4).map((x) => `
        <div class="fs-row">
          <div class="row between"><span class="fs-mount">${esc(x.mount)}</span><span class="tiny muted">${fmtBytes(x.used)} / ${fmtBytes(x.total)} · ${x.percent.toFixed(0)}%</span></div>
          <div class="bar ${levelOf(x.percent, 82, 92)}" style="margin-top:6px"><i style="width:${clamp(x.percent, 0, 100)}%"></i></div>
          <div class="fs-foot"><span>${esc(x.device)} · ${esc(x.fstype)}</span><span>可用 ${fmtBytes(x.avail)}</span></div>
        </div>`).join('') : '<div class="empty">暂无存储卷</div>'}
    </div>

    <div class="hx-col">
      <div class="hx-ct">${ico('bell', 14)}最近发生了什么<span class="more" data-act="nav" data-page="notify">全部记录 ›</span></div>
      <div id="homeEvents"><div class="empty">正在读取…</div></div>
    </div>
  </div>`;

  loadHomeEvents();
}

async function loadHomeEvents() {
  try {
    const d = await api('/api/notify');
    S.unread = d.unread;
    const box = $('#homeEvents');
    if (!box) return;
    const list = (d.events || []).slice(0, 5);
    box.innerHTML = list.length ? list.map((e) => `
      <div class="ev-row">
        <span class="ev-ico ${e.level}">${ico(e.level === 'danger' ? 'alert' : e.level === 'warn' ? 'alert' : 'check', 12)}</span>
        <div class="grow">
          <div class="ev-t">${esc(e.title)}</div>
          <div class="ev-b">${esc(e.body)} · ${timeAgo(e.time)}</div>
        </div>
      </div>`).join('') : '<div class="empty">还没有任何记录（运行监控、体检报告都会出现在这里）</div>';
  } catch (e) { /* ignore */ }
}

/* ---------------- 数据源（本机 / SSH 远端） ----------------
   默认看面板所在设备；选了远端主机后，后端所有采集都走 SSH，
   那台机器上什么都不用装。这里只负责状态显示与切换。 */
let SRC = { id: '', remote: false, ok: true, name: '', host: '', user: '', port: 0, err: '', hosts: [], platform: '', local_ok: true };

function srcLabel() {
  if (!SRC.remote) return '本机';
  return SRC.name || (SRC.user + '@' + SRC.host);
}

async function loadSrc() {
  try {
    const st = await api('/api/host');
    if (st) SRC = Object.assign(SRC, st);
  } catch (e) { /* 拿不到就当本机，不挡首屏 */ }
  paintSrc();
}

function paintSrc() {
  const chip = $('#srcChip');
  const nm = $('#srcName');
  const bn = $('#srcBanner');
  if (nm) nm.textContent = srcLabel();
  const fsnm = $('#fsSrcName');
  if (fsnm) fsnm.textContent = srcLabel();
  if (chip) {
    // 客户端还没选主机时，「本机」不是可用的数据源，别让角标假装它是
    chip.style.display = (SRC.local_ok === false && !SRC.remote) ? 'none' : '';
    chip.classList.toggle('remote', !!SRC.remote);
    chip.classList.toggle('bad', !SRC.ok);
    chip.title = SRC.remote
      ? '数据来自 ' + SRC.user + '@' + SRC.host + '（SSH 读取）'
      : '数据来自面板所在设备';
  }
  if (!bn) return;
  if (SRC.remote && !SRC.ok) {
    bn.hidden = false;
    bn.className = 'src-banner bad';
    bn.dataset.act = 'src-pick';
    bn.innerHTML = `<span class="src-b-ico">${ico('bell', 13)}</span>
      <span class="src-b-txt">连不上 <b>${esc(srcLabel())}</b>：${esc(SRC.err || '连接失败')}</span>
      <span class="sp"></span>
      <button class="btn btn-sm" data-act="src-retry">重试</button>
      <button class="btn btn-sm" data-act="src-pick">更换</button>`;
    return;
  }
  if (SRC.remote) {
    bn.hidden = false;
    bn.className = 'src-banner';
    // 整条横幅可点：手机上按钮太挤，直接点横幅就换
    bn.dataset.act = 'src-pick';
    srcWatch();
    bn.innerHTML = `<span class="src-b-ico">${ico('terminal', 13)}</span>
      <span class="src-b-txt">正在查看 <b>${esc(srcLabel())}</b> 的数据</span>
      <span class="src-b-meta mono">${esc(SRC.user + '@' + SRC.host)} · SSH 读取${SRC.ms ? ' · ' + SRC.ms + 'ms' : ''}</span>
      <span class="sp"></span>
      <button class="btn btn-sm" data-act="src-pick">切换数据源</button>`;
    return;
  }
  if (SRC.local_ok === false) {
    // 还没选远端主机时，首屏就是「我的主机」，横幅再喊一次只会显得重复。
    const hasHost = (SRC.hosts || []).some((x) => x.kind !== 'local');
    if (!hasHost || !SRC.remote) {
      bn.hidden = true;
      bn.innerHTML = '';
      delete bn.dataset.act;
      return;
    }
    // 非 Linux 上「本机」读不到东西，把话说明白，顺手给出唯一正确的下一步
    const os = SRC.platform === 'windows' ? 'Windows' : SRC.platform === 'darwin' ? 'macOS' : '这个系统';
    bn.hidden = false;
    bn.className = 'src-banner warn';
    bn.dataset.act = 'src-pick';
    bn.innerHTML = `<span class="src-b-ico">${ico('alert', 13)}</span>
      <span class="src-b-txt">面板跑在 <b>${esc(os)}</b> 上 · 本机数据读不全，点这里连一台 Linux 主机</span>
      <span class="sp"></span>
      <button class="btn btn-sm" data-act="src-pick">选择主机</button>`;
    return;
  }
  bn.hidden = true;
  bn.innerHTML = '';
  delete bn.dataset.act;
  return;
}

// 远端模式下每 30 秒复查一次连通性：机器重启 / 断网时横幅要自己变红，
// 而不是让人对着满屏「—」猜是不是数据源挂了。
function srcWatch() {
  if (srcWatch._t) return;
  srcWatch._t = setInterval(async () => {
    if (!SRC.remote) return;
    try {
      const st = await api('/api/host');
      if (st) SRC = Object.assign(SRC, st);
      paintSrc();
    } catch (e) { /* 面板自己不通时这里也会失败，忽略 */ }
  }, 30000);
}

function srcPickDialog() {
  const root = $('#modalRoot');
  const cur = SRC.remote ? SRC.id : 'local';
  const rows = (SRC.hosts || []).map((h) => {
    const isLocal = h.kind === 'local';
    const addr = isLocal ? '面板所在设备' : h.user + '@' + h.host + (h.port && h.port !== 22 ? ':' + h.port : '');
    return `<button class="src-row ${h.id === cur ? 'on' : ''}" data-act="src-go" data-id="${esc(h.id)}">
      <span class="src-row-ico">${ico(isLocal ? 'cpu' : 'terminal', 15)}</span>
      <span class="src-row-main"><b>${esc(h.name)}</b><em class="mono">${esc(addr)}</em></span>
      ${h.id === cur ? '<span class="chip ok">当前</span>' : ''}
    </button>`;
  }).join('');
  const empty = `<div class="empty" style="line-height:1.9">还没连过任何主机。<br>在「我的主机」里填地址、用户名、密码就能直接连上。</div>`;
  root.innerHTML = `<div class="mask"><div class="modal src-modal">
    <div class="modal-h">选择数据源</div>
    <div class="modal-b">
      <div class="src-tip">选一台机器，面板就通过 SSH 读它的数据——那台机器上不用装任何东西。
        主机来自「SSH 终端」的主机簿，凭据也存在那里。</div>
      <div class="src-list">${rows || empty}</div>
    </div>
    <div class="modal-f">
      ${rows ? '' : '<button class="btn btn-primary" data-act="src-connect">去连接</button>'}
      <button class="btn" data-close="1">取消</button>
    </div>
  </div></div>`;
  root.querySelector('.mask').addEventListener('click', (ev) => {
    if (ev.target.classList.contains('mask') || ev.target.dataset.close) root.innerHTML = '';
  });
}

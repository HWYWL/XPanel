/* XPanel · 空间分析
   四个页签：谁占地方 / 能删的 / 回收站 / 增长。
   数据来源：打开页面只读缓存（/api/space/overview + /api/space/summary），
   只有点「分析这个卷 / 重新分析」才会扫盘（/api/space/scan，后台跑 + 轮询进度）。 */

'use strict';

/* 类型 → 图标 / 文字 / 配色（配色写在 style.css 的 .sp-fi.<kind>） */
const SX_FKIND = {
  archive: { ico: 'archive', label: '压缩包', ext: 'zip rar 7z tar tgz gz bz2 xz zst lz lzh cab arj lz4' },
  image: { ico: 'image', label: '图片', ext: 'jpg jpeg png gif bmp webp svg heic heif avif raw cr2 cr3 nef arw dng tif tiff ico psd xcf jfif' },
  video: { ico: 'video', label: '视频', ext: 'mp4 mkv avi mov wmv flv webm m4v ts m2ts rmvb rm 3gp mpg mpeg vob mts f4v' },
  audio: { ico: 'audio', label: '音频', ext: 'mp3 flac wav aac ogg m4a wma ape cue opus mid midi amr' },
  doc: { ico: 'doc', label: '文档', ext: 'doc docx odt rtf wps pages txt md markdown rst' },
  sheet: { ico: 'sheet', label: '表格', ext: 'xls xlsx csv ods numbers' },
  slide: { ico: 'slide', label: '演示', ext: 'ppt pptx odp key' },
  pdf: { ico: 'pdf', label: 'PDF', ext: 'pdf' },
  code: { ico: 'code', label: '代码', ext: 'js mjs cjs ts jsx tsx go py rb php java c h cpp cc hpp cs rs lua pl sql html htm css scss less vue svelte xml json yaml yml toml' },
  script: { ico: 'script', label: '脚本', ext: 'sh bash zsh fish ps1 bat cmd psm1 vbs' },
  log: { ico: 'log', label: '日志', ext: 'log' },
  db: { ico: 'db', label: '数据库', ext: 'db sqlite sqlite3 db3 mdb accdb' },
  app: { ico: 'app', label: '安装包', ext: 'exe msi apk deb rpm appimage dmg pkg snap flatpak whl bin' },
  disk: { ico: 'disk', label: '镜像', ext: 'iso img vmdk vdi qcow2 vhd vhdx' },
  cad: { ico: 'cad', label: 'CAD', ext: 'dwg dxf dwf skp' },
  torrent: { ico: 'torrent', label: '种子', ext: 'torrent' },
  text: { ico: 'doc', label: '文本', ext: 'nfo' },
  other: { ico: 'file', label: '其他', ext: '' },
};
const SX_FEXT = {};
Object.keys(SX_FKIND).forEach((k) => {
  SX_FKIND[k].ext.split(/\s+/).forEach((e) => { if (e) SX_FEXT[e] = k; });
});

/* 按类型的配色 */
const SX_CAT_COLOR = {
  video: '#2563eb', photo: '#0f9d58', audio: '#6f5ce8', ebook: '#0fc6c2', doc: '#d98324',
  archive: '#d98324', program: '#c23c93', backup: '#14a9a2', cache: '#7c8798', other: '#d2d7e1',
  __snapshot: '#d2d7e1',
};

/* 能删的四类：低风险的默认勾上，要你判断的默认不勾 */
const SX_CMETA = {
  dup: { name: '重复文件', risk: 'ok', desc: '内容完全相同的文件（只看 1 MB 以上的）。每组默认保留路径最浅的一份、勾上其余；同一个目录里一堆相同文件的，多半是程序生成的，默认不勾。' },
  arch: { name: '已解压的压缩包', risk: 'ok', desc: '压缩包旁边有同名目录，说明多半已经解压过。确认目录里的东西能正常打开再删。' },
  empty: { name: '空文件与空目录', risk: 'ok', desc: '0 字节的文件和空目录，多半是下载中断或程序残留。' },
  big: { name: '大文件', risk: 'warn', desc: '大不等于能删。列出全卷最大的文件，看清楚路径再决定。' },
};
const SX_KIND_ORDER = ['dup', 'arch', 'empty', 'big'];
const SX_GB = 1024 * 1024 * 1024;

const SX = {
  ov: null,
  err: '',
  vol: '',
  tab: 'space',
  mode: 'dir',
  path: [],            // 下钻栈：[{ node, p }]
  sums: {},            // mount → summary
  loading: false,
  busy: '',
  sel: {},
  dupKeep: {},
  catOpen: {},
  candOpen: {},
  trash: { list: [], count: 0, bytes: 0, loading: false },
  maint: { trashDays: 30, growthGb: 50, growth: [], saving: false },
  autoScan: 'off',
  confirm: null,
  narrow: false,
  pollT: null,
  pollN: 0,
};

/* ---------------- 小工具 ---------------- */

const SX_EXTRA_ICO = {
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7Z"/>',
  archive: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M12 3v6"/><path d="M9 12h6M10 15h4M11 18h2"/>',
  video: '<rect x="2" y="5" width="14" height="14" rx="2"/><path d="m16 10 6-3v10l-6-3"/>',
  audio: '<path d="M9 18V5l10-2v11"/><circle cx="6" cy="18" r="3"/><circle cx="16" cy="14" r="3"/>',
  sheet: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M3 9h18M9 3v18"/>',
  slide: '<rect x="2" y="4" width="20" height="12" rx="2"/><path d="M12 16v4M8 20h8"/>',
  doc: '<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8l-5-5Z"/><path d="M14 3v5h5"/>',
  pdf: '<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8l-5-5Z"/><path d="M14 3v5h5"/><path d="M9 15h6"/>',
  code: '<path d="m8 8-4 4 4 4"/><path d="m16 8 4 4-4 4"/>',
  script: '<path d="m4 17 6-6-6-6"/><path d="M12 19h8"/>',
  log: '<rect x="4" y="3" width="16" height="18" rx="2"/><path d="M8 9h8M8 13h8M8 17h4"/>',
  db: '<ellipse cx="12" cy="5.5" rx="8" ry="3"/><path d="M4 5.5v13c0 1.7 3.6 3 8 3s8-1.3 8-3v-13"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
  app: '<path d="m12 2 9 5v10l-9 5-9-5V7l9-5Z"/><path d="m3 7 9 5 9-5"/><path d="M12 12v10"/>',
  disk: '<rect x="2" y="5" width="20" height="6" rx="2"/><rect x="2" y="13" width="20" height="6" rx="2"/><path d="M6 8h.01M6 16h.01"/>',
  cad: '<path d="M3 7l9-4 9 4v10l-9 4-9-4V7Z"/><path d="M3 7l9 4 9-4M12 11v10"/>',
  torrent: '<path d="M12 3v12"/><path d="m7 10 5 5 5-5"/><path d="M4 19h16"/>',
  image: '<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m21 15-5-5L5 21"/>',
};

function sxIco(name, size) {
  if (ICO[name]) return ico(name, size);
  const p = SX_EXTRA_ICO[name] || ICO.file;
  return `<svg viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${p}</svg>`;
}

const sxBytes = (n) => fmtBytes(Number(n) || 0);
function sxSigned(n) {
  n = Number(n) || 0;
  return n > 0 ? '+' + fmtBytes(n) : n < 0 ? '-' + fmtBytes(-n) : '—';
}
const sxBase = (p) => String(p || '').split('/').pop();
function sxDirOf(p) {
  const a = String(p || '').split('/');
  a.pop();
  return a.join('/') || '/';
}
function sxDirTail(d) {
  const a = String(d || '').split('/').filter(Boolean);
  return '…/' + (a.slice(-2).join('/') || '/');
}
function sxFkind(name, isDir) {
  if (isDir) return { ico: 'folder', label: '目录', kind: 'dir' };
  const n = String(name || '');
  const i = n.lastIndexOf('.');
  if (i <= 0 || i === n.length - 1) return { ico: 'file', label: '无扩展名', kind: 'noext' };
  const k = SX_FEXT[n.slice(i + 1).toLowerCase()];
  return k ? { ico: SX_FKIND[k].ico, label: SX_FKIND[k].label, kind: k } : { ico: 'file', label: '其他', kind: 'other' };
}
function sxFileIcon(name, isDir, px) {
  const k = sxFkind(name, isDir);
  return `<i class="ic sp-fi ${k.kind}">${sxIco(k.ico, px || 12)}</i>`;
}

function sxVol() {
  if (!SX.ov) return null;
  return (SX.ov.vols || []).find((v) => v.mount === SX.vol) || null;
}
function sxSum() { return SX.sums[SX.vol] || null; }
function sxTree() { const s = sxSum(); return (s && s.tree) || null; }
function sxNode() {
  return SX.path.length ? SX.path[SX.path.length - 1].node : sxTree();
}
function sxCurPath() {
  return SX.path.length ? SX.path[SX.path.length - 1].p : ((sxSum() && sxSum().path) || '');
}
function sxKids(nd) {
  return ((nd && nd.ch) || []).slice().sort((a, b) => b.s - a.s);
}
function sxCurKids() { return sxKids(sxNode()); }
function sxCurBase() {
  const v = sxVol();
  return SX.path.length ? (sxNode() || {}).s || 0 : (v ? v.used : 0);
}
function sxPct(part, total) { return total > 0 ? part / total * 100 : 0; }
function sxFmtPct(p) { return (p < 10 ? p.toFixed(1) : Math.round(p)) + '%'; }
function sxNodePath(c) { return sxCurPath() + '/' + c.n; }

/* 目录直属文件：从 cat_files（每类 1MB 以上前 200）里按前缀筛，不够再拿 top_files 补 */
function sxFilesIn(dir) {
  const s = sxSum();
  if (!s || !dir) return [];
  const pre = dir + '/';
  const seen = {};
  const out = [];
  Object.keys(s.cat_files || {}).forEach((k) => {
    (s.cat_files[k] || []).forEach((f) => {
      if (!seen[f.path] && f.path.indexOf(pre) === 0 && f.path.indexOf('/', pre.length) < 0) {
        seen[f.path] = true;
        out.push(f);
      }
    });
  });
  if (out.length < 3) {
    (s.top_files || []).forEach((f) => {
      if (!seen[f.path] && f.path.indexOf(pre) === 0) {
        seen[f.path] = true;
        out.push(f);
      }
    });
  }
  return out.sort((a, b) => b.size - a.size).slice(0, 20);
}

/* ---------------- 能删的：行与统计 ---------------- */

function sxDupRows(gi) {
  const s = sxSum();
  const g = ((s && s.dup_groups) || [])[gi];
  if (!g) return [];
  const keepPath = SX.dupKeep[gi] || ((g.files.find((f) => f.keep) || {}).path);
  return g.files.map((f) => ({
    p: f.path, n: f.name, s: g.size, d: sxDirOf(f.path),
    keep: f.path === keepPath, same: !!g.same_dir,
  }));
}

function sxCandRows(k) {
  const s = sxSum() || {};
  const rows = (list) => (list || []).map((f) => ({ p: f.path, n: f.name, s: f.size, d: sxDirOf(f.path) }));
  if (k === 'dup') {
    let out = [];
    ((s.dup_groups) || []).forEach((_, gi) => { out = out.concat(sxDupRows(gi)); });
    return out;
  }
  if (k === 'big') return rows(s.top_files);
  if (k === 'arch') return rows(s.extracted);
  if (k === 'empty') {
    return rows(s.empty_files).concat((s.empty_dirs || []).map((p) => ({
      p, n: sxBase(p) + '/', s: 0, d: sxDirOf(p), isDir: true,
    })));
  }
  return [];
}

function sxCandMeta() {
  const s = sxSum() || {};
  const top = s.top_files || [];
  const topB = top.reduce((a, f) => a + f.size, 0);
  return {
    dup: { text: sxBytes(s.dup_waste || 0), count: (s.dup_group_count || 0) + ' 组', n: s.dup_extra_count || 0, b: s.dup_waste || 0 },
    big: { text: sxBytes(topB), count: top.length + ' 个', n: top.length, b: topB },
    arch: { text: sxBytes(s.extracted_bytes || 0), count: (s.extracted_count || 0) + ' 个', n: s.extracted_count || 0, b: s.extracted_bytes || 0 },
    empty: {
      text: (s.empty_file_count || 0) + (s.empty_dir_count || 0) + ' 个',
      count: (s.empty_file_count || 0) + ' 个文件 · ' + (s.empty_dir_count || 0) + ' 个目录',
      n: (s.empty_file_count || 0) + (s.empty_dir_count || 0), b: 0,
    },
  };
}

function sxCandKeys() {
  const s = sxSum();
  if (!s) return [];
  return SX_KIND_ORDER.filter((k) => {
    if (k === 'big') return (s.top_files || []).length > 0;
    if (k === 'arch') return (s.extracted || []).length > 0;
    if (k === 'dup') return (s.dup_group_count || 0) > 0;
    return (s.empty_file_count || 0) + (s.empty_dir_count || 0) > 0;
  });
}

function sxSelStats(k) {
  const rows = sxCandRows(k);
  let n = 0;
  let b = 0;
  rows.forEach((r) => { if (SX.sel[r.p]) { n++; b += r.s || 0; } });
  return { n, b };
}

function sxTotals() {
  let n = 0;
  let b = 0;
  SX_KIND_ORDER.forEach((k) => {
    const st = sxSelStats(k);
    n += st.n;
    b += st.b;
  });
  return { n, b };
}

function sxApplyDefaults() {
  const m = {};
  sxCandRows('dup').forEach((r) => { if (!r.keep && !r.same) m[r.p] = true; });
  ['arch', 'empty'].forEach((k) => sxCandRows(k).forEach((r) => { m[r.p] = true; }));
  const keys = sxCandKeys();
  if (keys.length && !keys.some((k) => SX.candOpen[k])) SX.candOpen = { [keys[0]]: true };
  SX.sel = m;
}

/* ---------------- 绘制：页头 / 卷卡 / 四格 / 页签 ---------------- */

function sxWhenText() {
  const v = sxVol();
  if (!v) return '';
  if (v.state === 'never') return '还没分析过这个卷';
  const s = sxSum();
  const at = (s && s.scanned_at) || v.scanned_at || '';
  let html = '上次分析 ' + esc(String(at).slice(5, 16));
  if (v.state === 'stale') {
    html += '<span class="sp-chip warn" title="这份结果已超过 24 小时，要更新请点「重新分析」">已超过 24 小时</span>';
  } else if (v.state === 'scanning') {
    html += `<span class="sp-chip blue">分析中 ${v.progress || 0}%</span>`;
  }
  return html;
}

function sxHeadHtml() {
  const v = sxVol();
  const trashN = (SX.ov && SX.ov.trash) ? SX.ov.trash.count : 0;
  const scanning = v && v.state === 'scanning';
  // 扫盘是面板本机才能做的活（要遍历本机文件系统），远端数据源下按钮不装能点
  const scanOff = typeof SRC !== 'undefined' && SRC.remote;
  let btn = '分析这个卷';
  if (scanning) btn = '分析中…';
  else if (v && v.state !== 'never') btn = '重新分析';
  return `<div class="sp-head">
    <h2 class="sp-title"><span class="sp-tico">${sxIco('chart', 18)}</span>空间分析</h2>
    <span class="sp-sub">看谁占地方 · 哪些能删 · 删了能还原</span>
    <span class="sp"></span>
    <span class="sp-when">${v ? sxWhenText() : ''}</span>
    <span class="sp-acts">
      <button class="btn btn-sm" data-act="sx-scan" ${!v || scanning || scanOff ? 'disabled' : ''} title="${scanOff ? '扫盘要在面板本机运行；当前数据来自 SSH 远端' : ''}">${sxIco('refresh', 13)}${btn}</button>
      <button class="btn btn-sm" data-act="sx-tab" data-tab="trash">回收站${trashN ? `<span class="sp-bdg">${trashN}</span>` : ''}</button>
    </span>
  </div>`;
}

function sxTopHtml() {
  const ov = SX.ov;
  if (!ov) return '';
  const vols = ov.vols || [];
  const v = sxVol();
  const volCards = vols.map((x) => {
    const avail = x.avail != null ? x.avail : Math.max(0, x.total - x.used);
    let chip = '';
    if (x.state === 'stale') chip = '<span class="sp-chip warn" title="分析结果已超过 24 小时">旧</span>';
    else if (x.state === 'scanning') chip = `<span class="sp-chip blue">分析中 ${x.progress || 0}%</span>`;
    return `<button class="sp-vol ${x.mount === SX.vol ? 'on' : ''}" data-act="sx-vol" data-mount="${esc(x.mount)}">
      <div class="vn">${esc(x.name)}<small>${esc(x.mount)}</small>${chip}</div>
      <div class="vs">已用 ${sxBytes(x.used)} · 剩余 ${sxBytes(avail)}</div>
      <div class="sp-bar"><i class="${x.pct >= 95 ? 'bad' : x.pct >= 85 ? 'hot' : ''}" style="width:${Math.min(x.pct || 0, 100)}%"></i></div>
    </button>`;
  }).join('');

  let tiles = '';
  if (v) {
    const s = sxSum();
    const kids = s ? sxKids(s.tree) : [];
    const big = kids[0];
    const candBytes = s ? (s.extracted_bytes || 0) + (s.dup_waste || 0) : 0;
    const candCount = s ? (s.extracted_count || 0) + (s.empty_file_count || 0) + (s.empty_dir_count || 0) + (s.dup_extra_count || 0) : 0;
    const candNames = (() => {
      if (!s) return '';
      const n = [];
      if (s.dup_group_count) n.push('重复文件');
      if (s.extracted_count) n.push('已解压的压缩包');
      if (s.empty_file_count || s.empty_dir_count) n.push('空文件');
      if ((s.top_files || []).length) n.push('大文件');
      return n.join('、');
    })();
    const avail = v.avail != null ? v.avail : Math.max(0, v.total - v.used);
    const tr = SX.ov.trash || { count: 0, bytes: 0 };
    const keepDays = SX.ov.keep_days;
    const bigTxt = big
      ? `${sxBytes(big.s)}<small>${esc(big.n)}</small>`
      : `—<small>${s ? (s.tree ? '这个卷没有子目录' : '重新分析后就有') : '先分析'}</small>`;
    const bigFoot = big
      ? `占 ${Math.round(sxPct(big.s, v.used))}% · 比上次 <span class="${big.w_ok ? (big.w > 0 ? 'sp-up' : big.w < 0 ? 'sp-down' : 'sp-flat') : 'sp-flat'}">${big.w_ok ? (big.w > 0 ? '+' + sxBytes(big.w) : big.w < 0 ? '−' + sxBytes(-big.w) : '持平') : '—'}</span>`
      : '';
    tiles = `<div class="sp-tiles">
      <div class="sp-tile"><div class="tl">已用</div>
        <div class="tv">${sxBytes(v.used)}<small>${Math.round(v.pct || 0)}%</small></div>
        <div class="tf">剩余 ${sxBytes(avail)}，共 ${sxBytes(v.total)}</div></div>
      <div class="sp-tile"><div class="tl">最大目录</div>
        <div class="tv">${bigTxt}</div>
        <div class="tf">${bigFoot}</div></div>
      <div class="sp-tile"><div class="tl">能删的</div>
        <div class="tv">${candBytes ? sxBytes(candBytes) : '—'}<small>${candCount} 项</small></div>
        <div class="tf"><span class="sp-link" data-act="sx-tab" data-tab="cand">${esc(candNames || '看能删什么 →')}</span></div></div>
      <div class="sp-tile"><div class="tl">回收站</div>
        <div class="tv">${tr.count}<small>项</small></div>
        <div class="tf">${sxBytes(tr.bytes)} · ${keepDays > 0 ? keepDays + ' 天内可还原' : '长期保留'}</div></div>
    </div>`;
  }

  return `<div class="sp-top">
    <div class="sp-vols">${volCards || '<div class="empty" style="grid-column:1/-1">没有识别到存储卷</div>'}</div>
    ${tiles}
  </div>`;
}

function sxTabsHtml() {
  if (!sxVol()) return '';
  const s = sxSum();
  const candCount = s ? (s.extracted_count || 0) + (s.empty_file_count || 0) + (s.empty_dir_count || 0) + (s.dup_extra_count || 0) : 0;
  const tr = (SX.ov && SX.ov.trash) ? SX.ov.trash.count : 0;
  const tab = (k, name, ic, badge) => `<button class="${SX.tab === k ? 'on' : ''}" data-act="sx-tab" data-tab="${k}">
    <i class="sp-tico">${sxIco(ic, 15)}</i>${name}${badge ? `<span class="sp-cnt">${badge}</span>` : ''}</button>`;
  return `<div class="sp-tabs">
    ${tab('space', '谁占地方', 'folder')}
    ${tab('cand', '能删的', 'trash', candCount ? candCount + ' 项' : '')}
    ${tab('trash', '回收站', 'history', tr || '')}
    ${tab('grow', '增长', 'chart')}
  </div>`;
}

/* ---------------- 绘制：谁占地方 ---------------- */

function sxInsight() {
  const v = sxVol();
  const nd = sxNode();
  if (!v || !nd) return '';
  const hl = (x) => '<span class="hl">' + x + '</span>';
  const kids = sxKids(nd);
  const growers = kids.filter((c) => c.w > 0 && c.w_ok).sort((a, b) => b.w - a.w);
  const gSum = growers.reduce((a, c) => a + (c.w || 0), 0);
  const gTxt = growers.length ? '，主要是 ' + growers.slice(0, 2).map((c) => esc(c.n) + ' +' + sxBytes(c.w)).join('、') : '';
  const hasDelta = !!(sxTree() && (sxTree().w_ok || growers.length));
  if (!SX.path.length) {
    const big = kids[0];
    if (!big) return '';
    const sub = sxKids(big)[0];
    let t = esc(v.name) + ' 已用 ' + hl(sxBytes(v.used)) + '，最大的是 ' + hl(esc(big.n) + ' ' + sxBytes(big.s)) +
      '（' + Math.round(sxPct(big.s, v.used)) + '%）';
    if (sub) t += '，其中 ' + esc(sub.n) + ' 占 ' + sxBytes(sub.s);
    t += '。' + (hasDelta ? '比上次分析' + (gSum > 0 ? '涨了 ' + hl('+' + sxBytes(gSum)) : '没有明显增长') + gTxt + '。' : '再分析一次就能看到每个目录的变化。');
    return t;
  }
  const big = kids[0];
  let t = esc(nd.n) + ' 共 ' + hl(sxBytes(nd.s)) + '，占全卷 ' + Math.round(sxPct(nd.s, v.used)) + '%；';
  t += big ? '最大的是 ' + hl(esc(big.n) + ' ' + sxBytes(big.s)) + '（' + Math.round(sxPct(big.s, nd.s)) + '%）；' : '下面没有子目录；';
  t += nd.w_ok ? '比上次 ' + (nd.w > 0 ? '涨了 ' + hl('+' + sxBytes(nd.w)) : nd.w < 0 ? '少了 ' + hl('−' + sxBytes(-nd.w)) : '没变') : '比上次没有数据';
  return t + gTxt + '。';
}

function sxDeltaHtml(c) {
  const cls = c.w_ok ? (c.w > 0 ? 'sp-up' : c.w < 0 ? 'sp-down' : 'sp-flat') : 'sp-flat';
  const txt = !c.w_ok ? '—' : c.w > 0 ? '+' + sxBytes(c.w) : c.w < 0 ? '−' + sxBytes(-c.w) : '持平';
  return `<span class="${cls}">${txt}</span>`;
}

function sxDirMode() {
  const v = sxVol();
  const s = sxSum();
  const kids = sxCurKids();
  const base = sxCurBase();
  const crumbs = [`<button ${SX.path.length ? '' : 'disabled'} data-act="sx-crumb" data-i="-1">${esc(v.name)}</button>`]
    .concat(SX.path.map((p, i) => `<span>/</span><button ${i === SX.path.length - 1 ? 'disabled' : ''} data-act="sx-crumb" data-i="${i}">${esc(p.node.n)}</button>`))
    .join('');

  const rows = kids.map((c) => {
    const p = sxPct(c.s, base);
    return `<tr class="sp-row" data-act="sx-drill" data-name="${esc(c.n)}">
      <td><div class="sp-dname">${sxFileIcon(c.n, true, 12)}<div><span class="dn" title="${esc(sxNodePath(c))}">${esc(c.n)}</span></div></div></td>
      <td><div class="sp-pct"><div class="sp-bar"><i class="${p > 60 ? 'hot' : ''}" style="width:${Math.min(p, 100)}%"></i></div><em>${sxFmtPct(p)}</em></div></td>
      <td class="num"><b>${sxBytes(c.s)}</b></td>
      <td class="num hide-s">${(c.f || 0).toLocaleString()}</td>
      <td class="num hide-s">${sxDeltaHtml(c)}</td>
      <td style="width:18px;color:var(--text-3)">${(c.ch && c.ch.length) ? '›' : ''}</td>
    </tr>`;
  }).join('');

  let table;
  if (kids.length) {
    table = `<table class="sp-tbl"><thead><tr><th>目录</th><th>占${SX.path.length ? '上级' : '全卷'}</th>
      <th class="num">大小</th><th class="num hide-s">文件数</th><th class="num hide-s">比上次</th><th style="width:18px"></th></tr></thead>
      <tbody>${rows}</tbody></table>`;
  } else if (!s || !s.tree) {
    table = '<div class="empty" style="padding:18px">重新分析后，这里会按目录列出每个文件夹占了多少、比上次涨了多少。</div>';
  } else {
    table = '<div class="empty" style="padding:18px">这个目录下面没有更大的子目录了</div>';
  }

  const files = sxFilesIn(sxCurPath());
  const ftable = files.length ? `<div class="sp-files-h">这个目录里最大的文件（≥ 1 MB）</div>
    <table class="sp-tbl sp-ftbl sp-fix">
      <colgroup><col><col class="c-kind"${SX.narrow ? ' style="display:none"' : ''}><col class="c-path"${SX.narrow ? ' style="display:none"' : ''}><col class="c-size"><col class="c-time"${SX.narrow ? ' style="display:none"' : ''}></colgroup>
      <thead><tr><th>文件</th><th class="hide-s">类型</th><th class="hide-s">路径</th><th class="num">大小</th><th class="num hide-s">修改时间</th></tr></thead>
      <tbody>${files.map((f) => `<tr>
        <td><div class="sp-dname">${sxFileIcon(f.name, false, 12)}<div><span class="dn" title="${esc(f.path)}">${esc(f.name)}</span>
          ${SX.narrow ? `<span class="sp-orig" title="${esc(f.path)}">${esc(sxDirTail(sxDirOf(f.path)))}</span>` : ''}</div></div></td>
        <td class="hide-s sp-kind">${sxFkind(f.name).label}</td>
        <td class="hide-s sp-path"><span class="p" title="${esc(f.path)}">${esc(f.path)}</span></td>
        <td class="num">${sxBytes(f.size)}</td>
        <td class="num hide-s" style="color:var(--text-3)">${esc(f.mtime || '—')}</td></tr>`).join('')}</tbody>
    </table>` : '';

  return `<div class="sp-crumbs">${crumbs}</div>${table}${ftable}`;
}

function sxCatSegs() {
  const s = sxSum();
  if (!s) return [];
  const denom = Number(s.base_bytes || s.fs_used) || Number(s.total_bytes) || 0;
  const out = (s.categories || []).filter((c) => c.bytes > 0).map((c) => ({
    key: c.key, name: c.name, color: SX_CAT_COLOR[c.key] || '#7c8798',
    pct: denom ? c.bytes / denom * 100 : 0, text: sxBytes(c.bytes), files: c.files,
  }));
  const un = Number(s.unaccounted_bytes) || 0;
  if (un > 0 && denom > 0) {
    out.push({ key: '__snapshot', name: '快照与系统', color: SX_CAT_COLOR.__snapshot, pct: un / denom * 100, text: sxBytes(un), files: 0, unaccounted: true });
  }
  const total = out.reduce((a, x) => a + x.pct, 0);
  const k = total > 100 ? 100 / total : 1;
  return out.map((x) => Object.assign(x, { pct: Math.min(100, x.pct * k) }));
}

function sxCatMode() {
  const s = sxSum();
  const segs = sxCatSegs();
  const stack = segs.map((x) => `<i style="width:${x.pct}%;background:${x.color}" title="${esc(x.name)} ${x.text}"></i>`).join('');
  const rows = segs.map((x) => {
    const open = !!SX.catOpen[x.key];
    const files = (s.cat_files && s.cat_files[x.key]) || [];
    const sub = open ? `<tr class="sp-catfiles"><td colspan="${SX.narrow ? 4 : 5}">
      <div class="sp-cf-h">${esc(x.name)} · 最大的 ${files.length} 个${files.length && x.files > files.length ? `（共 ${x.files.toLocaleString()} 个，只列 1 MB 以上的前 ${files.length} 个）` : ''}</div>
      ${files.length ? `<table class="sp-tbl sp-ftbl sp-fix">
        <colgroup><col><col class="c-kind"${SX.narrow ? ' style="display:none"' : ''}><col class="c-dir"${SX.narrow ? ' style="display:none"' : ''}><col class="c-size"><col class="c-time"${SX.narrow ? ' style="display:none"' : ''}></colgroup>
        <thead><tr><th>文件</th><th class="hide-s">类型</th><th class="hide-s">所在目录</th><th class="num">大小</th><th class="num hide-s">修改时间</th></tr></thead>
        <tbody>${files.map((f) => `<tr>
          <td><div class="sp-dname">${sxFileIcon(f.name, false, 12)}<div><span class="dn" title="${esc(f.path)}">${esc(f.name)}</span></div></div></td>
          <td class="hide-s sp-kind">${sxFkind(f.name).label}</td>
          <td class="hide-s sp-dirtd"><span class="p" title="${esc(sxDirOf(f.path))}">${esc(sxDirOf(f.path))}</span></td>
          <td class="num">${sxBytes(f.size)}</td>
          <td class="num hide-s" style="color:var(--text-3)">${esc(f.mtime || '—')}</td></tr>`).join('')}</tbody>
      </table>` : '<div class="empty" style="padding:10px">这一类没有 1 MB 以上的文件</div>'}
    </td></tr>` : '';
    return `<tr class="${x.unaccounted ? '' : 'sp-row'}" ${x.unaccounted ? '' : `data-act="sx-cat-open" data-key="${esc(x.key)}"`}>
      <td><span class="sp-sw" style="background:${x.color}"></span>${esc(x.name)}${x.unaccounted ? '<span class="s" style="font-size:11.5px;margin-left:6px;color:var(--text-3)">不是普通文件</span>' : ''}</td>
      <td><div class="sp-pct"><div class="sp-bar"><i style="width:${Math.min(x.pct, 100)}%;background:${x.color}"></i></div><em>${x.pct.toFixed(1)}%</em></div></td>
      <td class="num"><b>${x.text}</b></td>
      <td class="num hide-s">${x.files ? x.files.toLocaleString() : '—'}</td>
      <td class="chev ${open ? 'open' : ''}">${x.unaccounted ? '' : '›'}</td>
    </tr>${sub}`;
  }).join('');

  const tops = ((s && s.top_files) || []).slice(0, 4);
  const topTable = tops.length ? `<div class="sp-files-h">全卷最大的几个文件（≥ 100 MB）</div>
    <table class="sp-tbl sp-ftbl sp-fix">
      <colgroup><col><col class="c-kind"${SX.narrow ? ' style="display:none"' : ''}><col class="c-path"${SX.narrow ? ' style="display:none"' : ''}><col class="c-size"><col class="c-time"${SX.narrow ? ' style="display:none"' : ''}></colgroup>
      <thead><tr><th>文件</th><th class="hide-s">类型</th><th class="hide-s">路径</th><th class="num">大小</th><th class="num hide-s">修改时间</th></tr></thead>
      <tbody>${tops.map((f) => `<tr>
        <td><div class="sp-dname">${sxFileIcon(f.name, false, 12)}<div><span class="dn" title="${esc(f.path)}">${esc(f.name)}</span>
          ${SX.narrow ? `<span class="sp-orig" title="${esc(f.path)}">${esc(sxDirTail(sxDirOf(f.path)))}</span>` : ''}</div></div></td>
        <td class="hide-s sp-kind">${sxFkind(f.name).label}</td>
        <td class="hide-s sp-path"><span class="p" title="${esc(f.path)}">${esc(f.path)}</span></td>
        <td class="num">${sxBytes(f.size)}</td>
        <td class="num hide-s" style="color:var(--text-3)">${esc(f.mtime || '—')}</td></tr>`).join('')}</tbody>
    </table>` : '<div class="empty" style="padding:14px">没有 100 MB 以上的文件</div>';

  return `<div class="sp-stack">${stack}</div>
    <div class="sp-files-h">点一行看这一类里都有哪些文件（≥ 1 MB）</div>
    <table class="sp-tbl"><thead><tr><th>类型</th><th>占全卷</th><th class="num">大小</th><th class="num hide-s">文件数</th><th style="width:18px"></th></tr></thead>
    <tbody>${rows}</tbody></table>
    ${topTable}
    <p class="s sp-catnote">这里只看。要删去「能删的」。</p>`;
}

function sxSpaceTab() {
  const s = sxSum();
  const mode = SX.mode;
  return `<div class="sp-sec-h">
    <div class="sp-seg"><button class="${mode === 'dir' ? 'on' : ''}" data-act="sx-mode" data-mode="dir">按目录</button>
      <button class="${mode === 'cat' ? 'on' : ''}" data-act="sx-mode" data-mode="cat">按类型</button></div>
    <span class="s">${mode === 'dir' ? '点目录行进入下一层' : '每种类型占多少'}</span>
    <span class="sp"></span>
    ${s && s.truncated ? '<span class="sp-chip warn" title="有目录读不了（权限不足），实际占用可能更多">只统计了一部分</span>' : ''}
  </div>
  ${sxInsight() ? `<div class="sp-insight"><span class="sp-iico">${sxIco('info', 14)}</span>
    <span class="sp-itxt">${sxInsight()}</span>
    <span class="sp-link sp-igo" data-act="sx-tab" data-tab="cand">这些能删吗？→</span></div>` : ''}
  ${mode === 'dir' ? sxDirMode() : sxCatMode()}`;
}

/* ---------------- 绘制：能删的 ---------------- */

function sxCandTable(k) {
  const rows = sxCandRows(k);
  const narrow = SX.narrow;
  if (k === 'dup') {
    const groups = (sxSum() && sxSum().dup_groups) || [];
    if (!groups.length) return '<div class="empty" style="padding:14px">没有 1 MB 以上的重复文件</div>';
    let html = `<table class="sp-tbl sp-fix">
      <colgroup><col class="c-cb"><col><col class="c-size"><col class="c-dir"${narrow ? ' style="display:none"' : ''}></colgroup>`;
    groups.forEach((g, gi) => {
      html += `<tr class="sp-dupg"><td colspan="${narrow ? 3 : 4}">每份 <b>${sxBytes(g.size)}</b> · ${g.count} 份 · 删掉多余的能腾出 <b>${sxBytes(g.waste)}</b>${g.count > g.files.length ? `<span class="s">（只列出 ${g.files.length} 份）</span>` : ''}${g.same_dir ? '<span class="sp-chip mute" title="同一个目录里一堆内容相同的文件，多半是程序自己生成的（语言包、数据库日志、模板），删了程序会坏。默认不勾，看清楚再选">同一个目录 · 多半是程序生成的</span>' : ''}</td></tr>`;
      sxDupRows(gi).forEach((r) => {
        html += `<tr class="${r.keep ? 'sp-dup-keep' : ''}">
          <td><input type="checkbox" data-act="sx-check" data-key="${esc(r.p)}" ${SX.sel[r.p] ? 'checked' : ''} ${r.keep ? 'disabled' : ''}></td>
          <td class="sp-fcell"><div class="sp-dname">${sxFileIcon(r.n, false, 12)}<div><span class="dn" title="${esc(r.p)}">${esc(r.n)}</span>
            ${narrow ? `<span class="sp-orig" title="${esc(r.d)}">${esc(sxDirTail(r.d))}</span>` : ''}</div></div></td>
          <td class="num">${sxBytes(r.s)}</td>
          <td class="hide-s sp-dirtd"><div class="sp-dup-d"><span class="p" title="${esc(r.d)}">${esc(r.d)}</span>
            ${r.keep ? '<span class="sp-kept">保留这份</span>' : `<span class="sp-link sp-keep" data-act="sx-keep" data-g="${gi}" data-p="${esc(r.p)}">保留这份</span>`}</div></td>
        </tr>`;
      });
    });
    return html + '</table>';
  }
  const head = k === 'empty' ? '文件 / 目录' : '文件';
  return `<table class="sp-tbl sp-fix">
    <colgroup><col class="c-cb"><col><col class="c-size"><col class="c-dir"${narrow ? ' style="display:none"' : ''}></colgroup>
    <thead><tr><th></th><th>${head}</th><th class="num">大小</th><th class="hide-s">所在目录</th></tr></thead>
    <tbody>${rows.length ? rows.map((r) => `<tr>
      <td><input type="checkbox" data-act="sx-check" data-key="${esc(r.p)}" ${SX.sel[r.p] ? 'checked' : ''}></td>
      <td class="sp-fcell"><div class="sp-dname">${sxFileIcon(r.n, r.isDir, 12)}<div><span class="dn" title="${esc(r.p)}">${esc(r.n)}</span>
        ${narrow ? `<span class="sp-orig" title="${esc(r.d)}">${esc(sxDirTail(r.d))}</span>` : ''}</div></div></td>
      <td class="num">${r.isDir ? '—' : sxBytes(r.s)}</td>
      <td class="hide-s"><span class="p" title="${esc(r.d)}">${esc(r.d)}</span></td></tr>`).join('')
    : `<tr><td colspan="${narrow ? 3 : 4}" class="note" style="text-align:center">没有找到这一类</td></tr>`}</tbody>
  </table>`;
}

function sxCandCard(k) {
  const meta = SX_CMETA[k];
  const st = sxCandMeta()[k];
  const open = !!SX.candOpen[k];
  const s = sxSum() || {};
  const sel = sxSelStats(k);
  const rows = sxCandRows(k);
  const tips = [];
  if (k === 'dup' && s.dup_truncated) tips.push('<span class="sp-chip warn" title="文件太多或超时，重复文件没比对完，实际可能比列出来的多">没比对完</span>');
  return `<div class="sp-cand ${open ? 'open' : ''}">
    <div class="sp-cand-h" data-act="sx-cand-open" data-key="${k}">
      <div><div class="cn">${esc(meta.name)}<span class="sp-chip ${meta.risk}">${meta.risk === 'ok' ? '低风险' : '要你判断'}</span>${tips.join('')}</div>
        <div class="cd">${esc(meta.desc)}</div></div>
      <div class="cs">${st.text}<small>${st.count}</small></div>
      <div class="chev">›</div>
    </div>
    <div class="sp-cand-b">
      <div class="note">勾选要删的；删除 = 移到XPanel回收站，${sxKeepText()}。${rows.length < st.n ? `只列出了前 ${rows.length} 条（共 ${st.n} 个），要看全部请重新分析后翻页。` : ''}</div>
      ${sxCandTable(k)}
      <div class="sp-selbar">
        <span>已选 <b>${sel.n}</b> 项 · <b>${sxBytes(sel.b)}</b></span>
        <span class="sp"></span>
        <button class="btn btn-sm" data-act="sx-none" data-key="${k}">取消</button>
        <button class="btn btn-sm" data-act="sx-all" data-key="${k}">${meta.risk === 'ok' ? (k === 'dup' ? '恢复默认' : '恢复默认') : '全选'}</button>
        <button class="btn btn-sm btn-danger" data-act="sx-trash" data-key="${k}" ${!sel.n || SX.busy ? 'disabled' : ''}>${SX.busy === k ? '移入中…' : '移到回收站'}</button>
      </div>
    </div>
  </div>`;
}

function sxKeepText() {
  const d = SX.ov && SX.ov.keep_days;
  return d > 0 ? d + ' 天内可还原' : '长期保留';
}

function sxCandTab() {
  const keys = sxCandKeys();
  const s = sxSum() || {};
  const tot = sxTotals();
  return `<div class="sp-notice info"><b>已勾选 ${tot.n} 项${tot.b > 0 ? ' · ' + sxBytes(tot.b) : ''}</b>
    <span class="n-t">低风险的默认勾上，要你判断的默认不勾。勾选后统一移到XPanel回收站，${sxKeepText()}。每个类别只列出一部分条目，总数是全量的。</span></div>
  <div class="sp-cands">${keys.map(sxCandCard).join('') || '<div class="empty">这个卷没有找到能删的东西</div>'}</div>
  <div class="sp-sec-h" style="margin-top:14px"><b>只报不删</b><span class="s">这些不在这里删，只给入口</span></div>
  <div class="sp-report">
    <div class="sp-rc"><b>快照</b><div class="rs">${s.unaccounted_bytes > 0 ? sxBytes(s.unaccounted_bytes) + ' 被快照与系统占用，删旧快照才腾得出' : '这个卷没有快照占用，或不是 btrfs / ZFS 卷'}</div>
      <span class="sp-link" data-act="sx-gosnap">去快照 →</span></div>
    <div class="sp-rc"><b>XPanel回收站 · ${sxBytes((SX.ov && SX.ov.trash) ? SX.ov.trash.bytes : 0)}</b><div class="rs">你在这里删过的东西，${sxKeepText()}</div>
      <span class="sp-link" data-act="sx-tab" data-tab="trash">去回收站 →</span></div>
    <div class="sp-rc"><b>系统回收站</b><div class="rs">文件管理器里删的东西归系统管，面板不碰</div></div>
  </div>`;
}

/* ---------------- 绘制：回收站 ---------------- */

function sxTrashTab() {
  const t = SX.trash;
  const list = t.list || [];
  let body;
  if (t.loading) body = '<div class="empty">读取中…</div>';
  else if (!list.length) body = `<div class="empty">${esc((sxVol() || {}).name || '')} 的回收站是空的。在「能删的」里移进来的东西会出现在这里。</div>`;
  else {
    body = `<div class="table-scroll"><table class="sp-tbl sp-fix">
      <colgroup><col><col class="c-size"><col class="c-time"${SX.narrow ? ' style="display:none"' : ''}><col class="c-act"></colgroup>
      <thead><tr><th>文件</th><th class="num">大小</th><th class="hide-s">删除时间</th><th></th></tr></thead>
      <tbody>${list.map((it) => `<tr>
        <td><div class="sp-dname">${sxFileIcon(it.name, it.is_dir, 12)}<div><span class="dn" title="${esc(it.name)}">${esc(it.name)}</span>
          <span class="s sp-orig" title="${esc(it.original)}">原位置 ${esc(it.original)}</span></div></div></td>
        <td class="num">${it.is_dir ? '目录' : sxBytes(it.size)}</td>
        <td class="hide-s" style="color:var(--text-2)">${esc(it.at)}</td>
        <td><button class="btn btn-sm" data-act="sx-restore" data-id="${esc(it.trash)}" ${SX.busy ? 'disabled' : ''}>还原</button></td>
      </tr>`).join('')}</tbody></table></div>`;
  }
  const m = SX.maint;
  const opt = (v, t2, cur) => `<option value="${v}" ${Number(cur) === v ? 'selected' : ''}>${t2}</option>`;
  return `<div class="sp-sec-h"><b>回收站</b><span class="s">${t.count} 项 · ${sxBytes(t.bytes)} · ${sxKeepText()}</span>
    <span class="sp"></span>
    <button class="btn btn-sm" data-act="sx-trash-refresh">刷新</button>
    <button class="btn btn-sm btn-danger" data-act="sx-purge" ${SX.busy || !t.count ? 'disabled' : ''}>清空回收站</button></div>
  ${body}
  <div class="sp-notice info" style="margin-top:12px"><b>这是XPanel自己的回收站</b>
    <span class="n-t">和系统文件管理器的回收站不是同一个。在这里删的东西，去文件管理器里找是找不到的；要找回来就在这里点「还原」。</span></div>

  <div class="sp-sec-h" style="margin-top:14px"><b>自动维护</b><span class="s">${m.saving ? '保存中…' : '改动即时生效'}</span></div>
  <div class="sp-maint">
    <div class="sp-mc"><div class="mk">回收站保留</div>
      <select data-act="sx-maint" data-key="trash">
        ${opt(0, '不自动清理', m.trashDays)}${opt(7, '7 天', m.trashDays)}${opt(15, '15 天', m.trashDays)}${opt(30, '30 天', m.trashDays)}${opt(60, '60 天', m.trashDays)}
      </select>
      <div class="md">超期先通知一次，12 小时后才删</div></div>
    <div class="sp-mc"><div class="mk">增长提醒</div>
      <select data-act="sx-maint" data-key="growth">
        ${opt(0, '不提醒', m.growthGb)}${opt(20, '20 GB / 周', m.growthGb)}${opt(50, '50 GB / 周', m.growthGb)}${opt(100, '100 GB / 周', m.growthGb)}${opt(200, '200 GB / 周', m.growthGb)}
      </select>
      <div class="md">单卷一周涨过阈值就写通知</div></div>
    <div class="sp-mc"><div class="mk">自动分析</div>
      <select data-act="sx-maint" data-key="auto">
        <option value="off" ${SX.autoScan === 'off' ? 'selected' : ''}>仅手动</option>
        <option value="weekly" ${SX.autoScan === 'weekly' ? 'selected' : ''}>每周一次</option>
      </select>
      <div class="md">每周一凌晨 3 点，后台低优先级跑</div></div>
  </div>`;
}

/* ---------------- 绘制：增长 ---------------- */

function sxGrowthCards() {
  const pts = SX.maint.growth || [];
  const vols = (SX.ov && SX.ov.vols) || [];
  return vols.map((v) => {
    const series = pts.map((p) => {
      const x = (p.vols || []).find((y) => y.mount === v.mount);
      return x ? (x.delta || 0) : 0;
    });
    const max = Math.max(...series, 0);
    const slots = series.slice();
    while (slots.length < 8) slots.unshift(null);
    const labels = pts.map((p) => String(p.week || '').slice(5));
    while (labels.length < 8) labels.unshift('');
    const week = series.length ? series[series.length - 1] : 0;
    const warn = SX.maint.growthGb > 0 && week >= SX.maint.growthGb * SX_GB;
    const bars = slots.map((x, i) => {
      const h = (() => {
        if (x === null) return '0%';
        const m2 = max || 1;
        const neg = x < 0;
        const hh = Math.max(Math.abs(x) / m2 * 100, Math.abs(x) > 0 ? 2 : 0);
        return (neg ? Math.min(hh, 40) : hh) + '%';
      })();
      const cls = x === null ? '' : (x >= warnBytes() ? 'over' : x < 0 ? 'down' : '');
      const tip = labels[i] ? labels[i] + '：' + (x ? sxSigned(x) : '没有数据') : '';
      return `<div class="w ${cls}" title="${esc(tip)}"><i style="height:${h}"></i></div>`;
    }).join('');
    const chipCls = warn ? 'warn' : (week > 0 ? 'blue' : (week < 0 ? 'ok' : ''));
    return `<div class="sp-gc">
      <div class="gh"><b>${esc(v.name)}</b><span class="s" style="color:var(--text-3)">${sxBytes(v.total)}</span><span class="sp"></span>
        <span class="sp-chip ${chipCls}">较上周 ${sxSigned(week)}</span></div>
      <div class="sp-weeks">${bars}</div>
      <div class="sp-wklabels">${labels.map((l) => `<span>${esc(l)}</span>`).join('')}</div>
      <div class="s" style="color:var(--text-3);font-size:11px;margin-top:6px">最高一周 ${max > 0 ? '+' + sxBytes(max) : '—'}</div>
    </div>`;
  }).join('');
}

function warnBytes() { return ((SX.maint.growthGb || 0) > 0 ? SX.maint.growthGb : 200) * SX_GB; }

function sxGrowTab() {
  const v = sxVol();
  const s = sxSum();
  const cards = sxGrowthCards();
  const growers = sxTree() ? sxKids(sxTree()).filter((c) => c.w > 0 && c.w_ok).sort((a, b) => b.w - a.w).slice(0, 8) : [];
  const hasDelta = !!(sxTree() && (sxTree().w_ok || (sxTree().ch || []).some((c) => c.w_ok)));
  const week = (() => {
    const g = cards && SX.maint.growth || [];
    const last = g.length ? g[g.length - 1] : null;
    if (!last) return 0;
    const x = (last.vols || []).find((y) => y.mount === SX.vol);
    return x ? x.delta || 0 : 0;
  })();
  const over = SX.maint.growthGb > 0 && week >= warnBytes();
  return `<div class="sp-sec-h"><b>每卷每周增长</b><span class="s">最近 8 周</span><span class="sp"></span>
    ${over ? `<span class="sp-chip warn">${esc(v.name)} 较上周 ${sxSigned(week)}，超过 ${SX.maint.growthGb} GB / 周</span>` : ''}</div>
  <div class="sp-grow">${cards}</div>
  ${cards ? '' : `<div class="empty" style="padding:20px">${(SX.maint.growth || []).length ? '没有卷的数据' : '数据从本周开始积累，下周就能看到每周增长'}</div>`}

  <div class="sp-sec-h" style="margin-top:14px"><b>比上次分析涨得最快的目录</b>
    <span class="s">${s && s.scanned_at ? '对比更早一次分析结果' : '要先分析两次才有'}</span></div>
  ${growers.length ? `<table class="sp-tbl"><thead><tr><th>目录</th><th class="num">涨了</th><th class="num">现在</th><th class="hide-s">路径</th></tr></thead>
    <tbody>${growers.map((c) => `<tr><td>${esc(c.n)}</td><td class="num sp-up">+${sxBytes(c.w)}</td>
      <td class="num">${sxBytes(c.s)}</td><td class="hide-s" style="color:var(--text-3)">${esc((s ? s.path : '') + '/' + c.n)}</td></tr>`).join('')}</tbody></table>`
    : `<div class="empty">${s ? (s.scanned_at && s.tree && !hasDelta ? '这是第一次分析，再分析一次就能看到每个目录的变化' : '没有目录在涨') : '还没分析过'}</div>`}`;
}

/* ---------------- 绘制：主体 ---------------- */

function sxBodyHtml() {
  const v = sxVol();
  if (!v) {
    if (!SX.ov) return '<div class="empty">正在读取存储卷…</div>';
    return '<div class="empty">没有识别到存储卷</div>';
  }
  if (v.state === 'scanning') {
    return `<div class="empty" style="padding:40px 20px">正在分析 ${esc(v.name)}：${esc(v.progress_text || '正在统计文件构成')}<br>
      <span style="font-size:12px">首次几十秒到几分钟，期间页面可以正常用</span>
      <div class="sp-bar" style="max-width:360px;margin:12px auto 0"><i style="width:${Math.min(v.progress || 5, 100)}%"></i></div></div>`;
  }
  if (v.state === 'never') {
    const off = typeof SRC !== 'undefined' && SRC.remote;
    if (off) {
      return `<div class="empty" style="padding:40px 20px">${esc(v.name)}还没有分析结果。<br>
        <span style="font-size:12px">扫盘只能由面板本机执行（要遍历文件系统），当前数据来自 SSH 远端，所以这里看不到目录占用。<br>
        需要的话，把面板装到这台机器上再分析；其余页面的数据照常常看。</span></div>`;
    }
    return `<div class="empty" style="padding:40px 20px">${esc(v.name)}还没分析过。<br>
      <span style="font-size:12px">分析会遍历这个卷的文件（几十秒到几分钟，会读取硬盘），打开页面不会自动开始。</span><br>
      <button class="btn btn-primary btn-sm" style="margin-top:12px" data-act="sx-scan">分析这个卷</button></div>`;
  }
  const s = sxSum();
  if (!s) return `<div class="empty">正在读取 ${esc(v.name)} 的分析结果…</div>`;
  if (SX.tab === 'trash') return sxTrashTab();
  if (SX.tab === 'grow') return sxGrowTab();
  if (SX.tab === 'cand') return sxCandTab();
  const stale = s.stale ? `<div class="sp-stale"><span class="sp-iico">${sxIco('history', 14)}</span>
    <b>${sxStaleText()}</b><button class="btn btn-sm btn-primary" data-act="sx-scan">重新分析</button></div>` : '';
  return stale + sxSpaceTab();
}

function sxStaleText() {
  const s = sxSum();
  const v = sxVol();
  let days = 0;
  const at = (s && s.scanned_at) || (v && v.scanned_at);
  if (at) {
    const t = new Date(String(at).replace(' ', 'T')).getTime();
    const d = (Date.now() - t) / 86400000;
    days = d > 0 ? Math.floor(d) : 0;
  }
  const when = days >= 1 ? days + ' 天前' : '今天早些时候';
  if (s && !s.tree) {
    return '这份结果是旧版本分析的（' + when + '），没有按目录统计，文件也可能已经变了。重新分析一次就能看到每个目录占了多少。';
  }
  return '这份结果是 ' + when + ' 的，文件可能已经变动。重新分析一次就是最新的。';
}

function sxConfirmHtml() {
  const c = SX.confirm;
  return `<div class="mask" data-act="sx-confirm-no"><div class="dialog" data-stop="1">
    <div class="dialog-title">${esc(c.title)}</div>
    <div class="dialog-body">${esc(c.text).replace(/\n/g, '<br>')}</div>
    <div class="dialog-btns">
      <button class="btn" data-act="sx-confirm-no">取消</button>
      <button class="btn ${c.danger ? 'btn-danger' : 'btn-primary'}" data-act="sx-confirm-yes">确定</button>
    </div>
  </div></div>`;
}

function sxPaint() {
  const host = document.getElementById('spRoot');
  if (!host) return;
  host.innerHTML = `<div class="panel sp-page">
      ${sxHeadHtml()}
      ${SX.err ? `<div class="hint hint-danger" style="margin:0 26px 8px">${esc(SX.err)}</div>` : ''}
      ${sxTopHtml()}
      ${sxTabsHtml()}
      <div class="sp-body">${sxBodyHtml()}</div>
    </div>
    ${SX.confirm ? sxConfirmHtml() : ''}`;
}

/* ---------------- 数据加载 ---------------- */

async function sxLoadOverview() {
  SX.err = '';
  try {
    const d = await api('/api/space/overview');
    SX.ov = d;
    const vols = d.vols || [];
    let pick = '';
    try { pick = localStorage.getItem('xfn_space_vol') || ''; } catch (e) { pick = ''; }
    if (!vols.some((v) => v.mount === pick)) pick = vols.length ? vols[0].mount : '';
    if (pick && pick !== SX.vol) {
      sxPickVol(pick);
    } else if (pick) {
      await sxLoadSummary(pick);
    }
  } catch (e) {
    SX.err = '读取存储卷失败：' + e.message;
    sxPaint();
  }
}

function sxPickVol(m) {
  if (!m) return;
  SX.vol = m;
  SX.path = [];
  SX.catOpen = {};
  SX.dupKeep = {};
  SX.sel = {};
  try { localStorage.setItem('xfn_space_vol', m); } catch (e) { /* 忽略 */ }
  sxPaint();
  sxLoadSummary(m);
  if (SX.tab === 'trash') sxLoadTrash();
}

async function sxLoadSummary(mount) {
  if (!mount) return;
  SX.loading = true;
  try {
    const d = await api('/api/space/summary?path=' + encodeURIComponent(mount));
    if (d && d.need_scan) {
      SX.sums[mount] = null;
      SX.sel = {};
      if (d.scanning) sxSchedulePoll(mount);
    } else {
      SX.sums[mount] = d;
      sxApplyDefaults();
    }
  } catch (e) {
    toast('读取分析结果失败：' + e.message);
  } finally {
    SX.loading = false;
    if (SX.vol === mount) sxPaint();
  }
}

function sxSchedulePoll(mount) {
  if (SX.pollT) return;
  const tick = async () => {
    SX.pollN += 1;
    if (SX.pollN > 200) { SX.pollT = null; return; }
    await sxLoadOverview();
    const v = SX.vol === mount ? sxVol() : null;
    if (v && v.state === 'scanning') {
      SX.pollT = setTimeout(tick, 3000);
    } else {
      SX.pollT = null;
      SX.pollN = 0;
      await sxLoadSummary(mount);
      toast(sxVolNameOf(mount) + ' 分析完成');
    }
  };
  SX.pollT = setTimeout(tick, 3000);
}

function sxVolNameOf(mount) {
  const v = (SX.ov && (SX.ov.vols || []).find((x) => x.mount === mount)) || null;
  return v ? v.name : mount;
}

async function sxLoadTrash() {
  if (!SX.vol) return;
  SX.trash.loading = true;
  sxPaint();
  try {
    const d = await api('/api/space/trash?mount=' + encodeURIComponent(SX.vol));
    SX.trash = { list: Array.isArray(d.list) ? d.list : [], count: d.count || 0, bytes: d.bytes || 0, loading: false };
  } catch (e) {
    SX.trash.loading = false;
  }
  sxPaint();
}

async function sxLoadMaint() {
  try {
    const d = await api('/api/space/maint');
    SX.maint.trashDays = d.trash_auto_days == null ? 30 : d.trash_auto_days;
    SX.maint.growthGb = d.dir_growth_warn_gb == null ? 50 : d.dir_growth_warn_gb;
    SX.maint.growth = Array.isArray(d.growth) ? d.growth : [];
    SX.autoScan = d.space_auto_scan ? 'weekly' : 'off';
  } catch (e) { /* 静默 */ }
}

/* ---------------- 动作 ---------------- */

function sxRescan() {
  const v = sxVol();
  if (!v) return;
  SX.confirm = {
    title: '分析 ' + v.name,
    text: '会遍历这个卷的文件（几十秒到几分钟，会读取硬盘），期间页面可以正常用。',
    run: async () => {
      try {
        await api('/api/space/scan', { method: 'POST', body: JSON.stringify({ path: v.mount }) });
        SX.ov.vols.forEach((x) => { if (x.mount === v.mount) x.state = 'scanning'; });
        SX.tab = SX.tab === 'trash' ? 'space' : SX.tab;
        sxPaint();
        sxSchedulePoll(v.mount);
        toast('已开始分析 ' + v.name);
      } catch (e) {
        toast('启动分析失败：' + e.message);
      }
    },
  };
  sxPaint();
}

async function sxMoveToTrash(k) {
  const rows = sxCandRows(k).filter((r) => SX.sel[r.p] && !r.keep);
  if (!rows.length) return;
  const paths = rows.map((r) => r.p);
  SX.confirm = {
    title: '移到回收站',
    text: `将把选中的 ${paths.length} 项移到回收站，${sxKeepText()}。`,
    danger: true,
    run: async () => {
      SX.busy = k;
      sxPaint();
      let moved = 0;
      let skipped = 0;
      const done = [];
      try {
        for (let i = 0; i < paths.length; i += 500) {
          const batch = paths.slice(i, i + 500);
          const d = await api('/api/space/trash', { method: 'POST', body: JSON.stringify({ paths: batch }) });
          moved += d.moved || 0;
          skipped += (d.skipped || []).length;
          done.push.apply(done, batch);
          if (!d.moved && (d.skipped || []).length) break;
        }
        toast(`已移入回收站 ${moved} 项${skipped ? '，跳过 ' + skipped + ' 项' : ''}；目录大小要重新分析才会更新`);
      } catch (e) {
        toast('删除失败：' + e.message + (moved ? `（前 ${moved} 项已移入）` : ''));
      } finally {
        if (done.length) sxForgetPaths(done);
        done.forEach((p) => { delete SX.sel[p]; });
        SX.dupKeep = {};
        SX.busy = '';
        sxPaint();
        sxLoadTrash();
        sxLoadOverview();
      }
    },
  };
  sxPaint();
}

/* 移走后先从前端列表里拿掉，页面立刻对得上；目录大小等下次分析再准 */
function sxForgetPaths(paths) {
  const s = SX.sums[SX.vol];
  if (!s) return;
  const set = {};
  paths.forEach((p) => { set[p] = true; });
  const keep = (f) => !set[f.path];
  s.top_files = (s.top_files || []).filter(keep);
  s.extracted = (s.extracted || []).filter(keep);
  s.empty_files = (s.empty_files || []).filter(keep);
  s.empty_dirs = (s.empty_dirs || []).filter((p) => !set[p]);
  Object.keys(s.cat_files || {}).forEach((c) => { s.cat_files[c] = (s.cat_files[c] || []).filter(keep); });
  if (s.dup_groups) {
    let extra = 0;
    s.dup_groups = s.dup_groups.map((g) => {
      const files = g.files.filter(keep);
      const gone = g.files.length - files.length;
      extra += gone;
      return Object.assign({}, g, { files, count: g.count - gone });
    }).filter((g) => g.count >= 2 && g.files.length >= 2);
    s.dup_extra_count = Math.max(0, (s.dup_extra_count || 0) - extra);
    s.dup_group_count = s.dup_groups.length;
    s.dup_waste = s.dup_groups.reduce((a, g) => a + g.size * (g.count - 1), 0);
  }
}

function sxPurge() {
  const t = SX.trash;
  SX.confirm = {
    title: '清空回收站',
    text: `回收站里的 ${t.count} 项（${sxBytes(t.bytes)}）会被永久删除，无法还原。`,
    danger: true,
    run: async () => {
      SX.busy = 'purge';
      sxPaint();
      try {
        const d = await api('/api/space/trash/purge', { method: 'POST', body: JSON.stringify({ mount: SX.vol }) });
        toast(d.message || '已清空');
        await sxLoadTrash();
        await sxLoadOverview();
      } catch (e) {
        toast('清空失败：' + e.message);
      } finally {
        SX.busy = '';
        sxPaint();
      }
    },
  };
  sxPaint();
}

function sxRestore(it) {
  SX.confirm = {
    title: '还原',
    text: `会把「${it.name}」放回原位置：${it.original}`,
    run: async () => {
      SX.busy = 'restore';
      sxPaint();
      try {
        const d = await api('/api/space/trash/restore', { method: 'POST', body: JSON.stringify({ trash: it.trash }) });
        toast(d.message || '已还原');
        await sxLoadTrash();
        await sxLoadOverview();
      } catch (e) {
        toast('还原失败：' + e.message);
      } finally {
        SX.busy = '';
        sxPaint();
      }
    },
  };
  sxPaint();
}

async function sxSaveMaint(patch) {
  if (SX.maint.saving) return;
  SX.maint.saving = true;
  try {
    const d = await api('/api/space/maint', { method: 'POST', body: JSON.stringify(patch) });
    SX.maint.trashDays = d.trash_auto_days;
    SX.maint.growthGb = d.dir_growth_warn_gb;
    SX.maint.growth = Array.isArray(d.growth) ? d.growth : [];
    SX.autoScan = d.space_auto_scan ? 'weekly' : 'off';
    if (patch.space_auto_scan !== undefined) {
      toast(patch.space_auto_scan ? '已设为每周一自动分析' : '已设为仅手动分析');
    } else {
      toast(SX.maint.trashDays > 0 ? `已设为回收站保留 ${SX.maint.trashDays} 天` : '已关闭回收站自动清理');
    }
    await sxLoadOverview();
  } catch (e) {
    toast('保存失败：' + e.message);
  } finally {
    SX.maint.saving = false;
    sxPaint();
  }
}

/* ---------------- 页面 ---------------- */

PAGES.space = async (view) => {
  SX.narrow = window.matchMedia('(max-width: 640px)').matches;
  const m = (location.hash || '').match(/[?&]tab=([a-z]+)/);
  if (m && ['space', 'cand', 'trash', 'grow'].indexOf(m[1]) >= 0) SX.tab = m[1];
  view.innerHTML = '<div id="spRoot"><div class="panel sp-page"><div class="sp-body"><div class="empty">正在读取存储卷…</div></div></div></div>';
  await sxLoadMaint();
  await sxLoadOverview();
  if (!SX.ov) return;
  sxPaint();
  if (SX.tab === 'trash') await sxLoadTrash();
};

/* ---------------- 事件 ---------------- */

document.addEventListener('click', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (!act.startsWith('sx-')) return;

  if (act === 'sx-tab') {
    const t = el.dataset.tab;
    if (!t) return;
    SX.tab = t;
    sxPaint();
    if (t === 'trash') await sxLoadTrash();
    return;
  }

  if (act === 'sx-vol') {
    if (el.dataset.mount === SX.vol) return;
    sxPickVol(el.dataset.mount);
    return;
  }

  if (act === 'sx-scan') { sxRescan(); return; }

  if (act === 'sx-mode') { SX.mode = el.dataset.mode; sxPaint(); return; }

  if (act === 'sx-drill') {
    const name = el.dataset.name;
    const nd = sxCurKids().find((c) => c.n === name);
    if (!nd) return;
    SX.path.push({ node: nd, p: sxCurPath() + '/' + name });
    sxPaint();
    return;
  }

  if (act === 'sx-crumb') {
    const i = Number(el.dataset.i);
    SX.path = i < 0 ? [] : SX.path.slice(0, i + 1);
    sxPaint();
    return;
  }

  if (act === 'sx-cat-open') {
    const k = el.dataset.key;
    SX.catOpen[k] = !SX.catOpen[k];
    sxPaint();
    return;
  }

  if (act === 'sx-cand-open') {
    const k = el.dataset.key;
    SX.candOpen[k] = !SX.candOpen[k];
    sxPaint();
    return;
  }

  if (act === 'sx-check') {
    const k = el.dataset.key;
    if (el.checked) SX.sel[k] = true; else delete SX.sel[k];
    sxPaint();
    return;
  }

  if (act === 'sx-all') {
    const k = el.dataset.key;
    sxCandRows(k).filter((r) => !(k === 'dup' && (r.keep || r.same))).forEach((r) => { SX.sel[r.p] = true; });
    sxPaint();
    return;
  }

  if (act === 'sx-none') {
    const k = el.dataset.key;
    sxCandRows(k).forEach((r) => { delete SX.sel[r.p]; });
    sxPaint();
    return;
  }

  if (act === 'sx-keep') {
    const gi = Number(el.dataset.g);
    const p = el.dataset.p;
    const rows = sxDupRows(gi);
    const old = rows.find((r) => r.keep);
    delete SX.sel[p];
    if (old) SX.sel[old.p] = true;
    SX.dupKeep[gi] = p;
    sxPaint();
    return;
  }

  if (act === 'sx-trash') { await sxMoveToTrash(el.dataset.key); return; }

  if (act === 'sx-trash-refresh') { await sxLoadTrash(); return; }

  if (act === 'sx-purge') { sxPurge(); return; }

  if (act === 'sx-restore') {
    const it = (SX.trash.list || []).find((x) => x.trash === el.dataset.id);
    if (it) sxRestore(it);
    return;
  }

  if (act === 'sx-gosnap') { go('disk', 'tab=snapshots'); return; }

  if (act === 'sx-confirm-yes') {
    const fn = SX.confirm && SX.confirm.run;
    SX.confirm = null;
    sxPaint();
    if (fn) await fn();
    return;
  }

  if (act === 'sx-confirm-no') {
    if (el.classList.contains('mask') && e.target !== el) return;
    SX.confirm = null;
    sxPaint();
  }
});

document.addEventListener('change', async (e) => {
  const el = e.target.closest('[data-act="sx-maint"]');
  if (!el) return;
  const k = el.dataset.key;
  const v = Number(el.value);
  if (k === 'trash') await sxSaveMaint({ trash_auto_days: v });
  else if (k === 'growth') await sxSaveMaint({ dir_growth_warn_gb: v });
  else await sxSaveMaint({ space_auto_scan: el.value === 'weekly' });
});

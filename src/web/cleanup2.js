/* XPanel · 系统清理
   照牛管家 CowButler 的清理页复刻：先只读扫描，扫完按类别摆出来，勾选后再清。
   三组 15 类：系统垃圾 / 容器与镜像 / 应用与文件。 */

'use strict';

const CL_GROUPS = [
  { key: 'sys', title: '系统垃圾', cats: ['aptcache', 'tmpfiles', 'varlogs', 'journal', 'coredump'] },
  { key: 'docker', title: '容器与镜像', cats: ['images', 'dangling', 'buildcache', 'dockerlogs', 'stopped', 'volumes'] },
  { key: 'appfiles', title: '应用与文件', cats: ['recycle', 'fpk', 'mediacache', 'residue'] },
];
const CL_KIND_ORDER = ['aptcache', 'tmpfiles', 'varlogs', 'journal', 'coredump',
  'dangling', 'buildcache', 'images', 'dockerlogs', 'stopped', 'volumes',
  'recycle', 'fpk', 'mediacache', 'residue'];
const CL_CAT_LABEL = {
  aptcache: 'APT 缓存', tmpfiles: '临时文件', varlogs: '旧日志', journal: '系统日志',
  coredump: '崩溃转储', dangling: '悬空镜像', buildcache: '构建缓存', images: '未使用镜像',
  dockerlogs: '容器日志', stopped: '停止的容器', volumes: '未使用卷', recycle: '回收站',
  fpk: '旧安装包', mediacache: '媒体缓存', residue: '卸载残留',
};
const CL_GROUP_COLORS = ['var(--brand)', '#6f5ce8', '#d98324'];

const CL = {
  state: 'idle',            // idle / scanning / done / error
  items: [], total: 0,
  checked: {}, checkedSize: 0, checkedCount: 0,
  progress: 0, scanningKind: '', scannedAt: '',
  running: false, result: '', err: '',
  expanded: {}, preview: '',
  hist: null,
  confirm: null,
  scope: { open: false, saving: false, auto: true, rootsText: '', excludesText: '', volumes: [], err: '' },
  timer: null,
};

/* ---------------- 工具 ---------------- */

function clItemKey(it) { return it.category + it.path; }

function clRecalc() {
  let cnt = 0;
  let size = 0;
  CL.items.forEach((it) => {
    if (CL.checked[clItemKey(it)]) {
      cnt += 1;
      size += Number(it.size) || 0;
    }
  });
  CL.checkedCount = cnt;
  CL.checkedSize = size;
}

function clCatStats() {
  const map = new Map();
  CL.items.forEach((it) => {
    const k = it.category;
    if (!map.has(k)) map.set(k, { cat: k, size: 0, count: 0, risk: 'safe', allOn: true });
    const g = map.get(k);
    g.size += Number(it.size) || 0;
    g.count += 1;
    if (it.risk !== 'safe') g.risk = 'caution';
    if (!CL.checked[clItemKey(it)]) g.allOn = false;
  });
  return Array.from(map.values()).sort((a, b) => b.size - a.size);
}

function clGroups() {
  return CL_GROUPS.map((d) => {
    const items = CL.items.filter((i) => d.cats.includes(i.category));
    const size = items.reduce((a, i) => a + (Number(i.size) || 0), 0);
    const allChecked = items.length > 0 && items.every((i) => CL.checked[clItemKey(i)]);
    return Object.assign({}, d, { items, size, allChecked });
  }).filter((g) => g.items.length > 0);
}

function clIco(cat) {
  const m = {
    aptcache: 'layers', tmpfiles: 'file', varlogs: 'file', journal: 'list',
    coredump: 'alert', dangling: 'layers', buildcache: 'layers', images: 'layers',
    dockerlogs: 'terminal', stopped: 'stop', volumes: 'database', recycle: 'trash',
    fpk: 'upload', mediacache: 'image', residue: 'trash',
  };
  return ico(m[cat] || 'trash', 15);
}

/* ---------------- 扫描 ---------------- */

async function clLoadHist() {
  try { CL.hist = await api('/api/cleanup/history'); } catch (e) { /* 没有记录不影响页面 */ }
}

async function clScan(only) {
  if (CL.state === 'scanning') return;
  const kinds = Array.isArray(only) && only.length
    ? CL_KIND_ORDER.filter((k) => only.includes(k))
    : CL_KIND_ORDER.slice();
  if (!kinds.length) return;
  CL.state = 'scanning';
  CL.items = [];
  CL.checked = {};
  CL.total = 0;
  CL.progress = 0;
  CL.result = '';
  CL.preview = '';
  CL.err = '';
  clRecalc();
  clPaint();
  let done = 0;
  for (const k of kinds) {
    CL.scanningKind = k;
    clPaintHead();
    try {
      const d = await api('/api/cleanup/scan?kind=' + encodeURIComponent(k));
      const items = d.items || [];
      if (items.length) {
        CL.items = CL.items.concat(items);
        items.forEach((it) => { if (it.default_checked) CL.checked[clItemKey(it)] = true; });
        CL.total += Number(d.size) || 0;
        clRecalc();
      }
    } catch (e) { /* 单类失败不阻塞 */ }
    done += 1;
    CL.progress = Math.round(done / kinds.length * 100);
    clPaint();
  }
  CL.state = 'done';
  CL.scanningKind = '';
  CL.scannedAt = new Date().toLocaleTimeString('zh-CN', { hour12: false });
  CL.progress = 100;
  clPaint();
}

/* ---------------- 绘制 ---------------- */

function clPaintHead() {
  const box = document.getElementById('clHead');
  if (!box) return;
  let st = '';
  if (CL.state === 'done') st = `已扫描出 ${CL.items.length} 项 · 可释放 ${fmtBytes(CL.total)}`;
  else if (CL.state === 'scanning') st = '正在扫描：' + (CL_CAT_LABEL[CL.scanningKind] || '');
  else st = '还没扫描过 —— 只读扫描，扫完再勾选，不会自动删任何东西';
  box.innerHTML = `<div class="sf-bar">
    <div class="sf-host">
      <span class="sf-ico">${ico('trash', 16)}</span>
      <span class="sf-name">系统清理</span>
      <span class="sf-11">${esc(st)}</span>
    </div>
    <div class="sf-acts">
      <button class="sf-act" data-act="cl-scope-open">${ico('settings', 14)}<span>扫描范围</span></button>
    </div>
  </div>`;
}

function clTileHtml(c, ph) {
  const on = !ph && c.allOn;
  if (ph) {
    return `<div class="cl-tile ph" data-act="cl-noop">
      <div class="cl-tile-h"><span>${esc(ph.label)}</span></div>
      <div class="cl-tile-v">—</div>
      <div class="cl-tile-f">待扫描</div></div>`;
  }
  return `<div class="cl-tile ${on ? 'on' : ''}" data-act="cl-cat" data-cat="${esc(c.cat)}">
    <div class="cl-tile-h"><span class="cl-tick">${on ? '✓' : ''}</span><span>${esc(CL_CAT_LABEL[c.cat] || c.cat)}</span>
      <em class="${c.risk === 'safe' ? 'ok' : 'caution'}">${c.risk === 'safe' ? '安全' : '需确认'}</em></div>
    <div class="cl-tile-v">${fmtBytes(c.size)}</div>
    <div class="cl-tile-f">${c.count} 项</div></div>`;
}

function clPaint() {
  const body = document.getElementById('clBody');
  if (!body) return;
  clPaintHead();
  const groups = clGroups();
  const cats = clCatStats();
  const placeholders = [{ label: '临时文件' }, { label: '旧日志' }, { label: '未使用镜像' }, { label: '构建缓存' }, { label: '回收站' }, { label: '卸载残留' }];

  const legend = groups.map((g, i) => {
    const pct = CL.total > 0 ? Math.round(g.size / CL.total * 100) : 0;
    return `<span><em style="background:${CL_GROUP_COLORS[i % 3]}"></em>${esc(g.title)} ${fmtBytes(g.size)}${pct ? ' · ' + pct + '%' : ''}</span>`;
  }).join('');

  const stack = groups.length
    ? groups.map((g, i) => {
      const pct = CL.total > 0 ? (g.size / CL.total * 100) : 0;
      return `<i style="width:${Math.max(pct, 1)}%;background:${CL_GROUP_COLORS[i % 3]}" title="${esc(g.title)} ${fmtBytes(g.size)}"></i>`;
    }).join('')
    : '<i></i><i></i><i></i>';

  body.innerHTML = `
    ${CL.state === 'scanning' ? `<div class="cl-sec">
      <div class="cl-prog"><i style="width:${CL.progress}%"></i></div>
      <p class="sf-11" style="margin-top:6px">正在扫描 · ${CL.progress}%${CL.scanningKind ? ' · ' + esc(CL_CAT_LABEL[CL.scanningKind] || '') : ''}</p>
    </div>` : ''}

    ${CL.state !== 'done' && CL.state !== 'scanning' ? `<div class="cl-sec cl-hint">
      <span class="cl-hint-ico">${ico('search', 16)}</span>
      <div class="cl-hint-main">
        <div class="cl-hint-t">先扫一遍看看有什么</div>
        <div class="cl-hint-d">${CL.hist && CL.hist.at
    ? `上次 ${esc(CL.hist.at)} 清理了 ${CL.hist.count} 项，释放 ${esc(CL.hist.total_text || '')}。这次扫完会重新算一遍。`
    : '扫描后这里会显示能腾出多少空间、大头在哪一类；扫完再逐项勾选，不会自动删任何东西。'}</div>
        <div class="cl-hint-tags">${groups.length ? '' : ['系统垃圾', '容器与镜像', '应用与文件'].map((t) => `<span>${t}</span>`).join('')}</div>
      </div>
      <button class="cl-scan" data-act="cl-scan">${ico('search', 15)}一键扫描</button>
    </div>` : ''}

    <div class="cl-sec cl-hero">
      <div class="cl-hero-l">
        <div class="cl-big ${CL.items.length || CL.state === 'done' ? '' : 'empty'}">
          ${CL.state === 'done' ? fmtBytes(CL.total) : (CL.items.length ? fmtBytes(CL.total) : '—')}
          <span>${CL.state === 'scanning'
    ? `扫描中 · 已发现 ${CL.items.length} 项`
    : CL.state === 'done' && CL.items.length
      ? `可清理 · 已勾选 ${fmtBytes(CL.checkedSize)}（${CL.checkedCount} 项）`
      : CL.state === 'done' ? '没有可清理的项目' : '扫描后可清理'}</span>
        </div>
        <div class="cl-stack ${groups.length ? '' : 'empty'}">${stack}</div>
        <div class="cl-legend ${groups.length ? '' : 'empty'}">${groups.length ? legend
    : '<span><em style="background:#e2e5ec"></em>系统垃圾 —</span><span><em style="background:#e2e5ec"></em>容器与镜像 —</span><span><em style="background:#e2e5ec"></em>应用与文件 —</span>'}</div>
      </div>
      <div class="cl-hero-r">
        <div class="sf-11" style="margin-bottom:8px">只删你勾选的项，每条都落到具体路径</div>
        ${CL.state === 'done' ? `<button class="btn btn-sm" data-act="cl-scan">${ico('refresh', 13)}重新扫描</button>
        ${CL.items.length ? `<button class="btn btn-sm btn-primary" data-act="cl-run" ${CL.running || !CL.checkedCount ? 'disabled' : ''}>
          ${CL.running ? '清理中…' : (CL.checkedCount ? `清理选中 ${CL.checkedCount} 项 · ${fmtBytes(CL.checkedSize)}` : '请先勾选要清理的项目')}</button>` : ''}
        ${CL.scannedAt ? `<div class="sf-11" style="margin-top:8px">扫描于 ${esc(CL.scannedAt)}</div>` : ''}` : ''}
      </div>
    </div>

    ${CL.state === 'done' && !CL.items.length ? `<div class="cl-sec cl-ok">
      <span class="cl-ok-ico">${ico('check', 20)}</span>
      <div class="cl-ok-main">
        <div class="cl-ok-t">很干净，没有发现可清理的东西</div>
        <div class="cl-ok-d">系统垃圾、容器残留、应用残留都看了，加起来没到可以清的量。
          ${CL.hist && CL.hist.at ? `上次 ${esc(CL.hist.at)} 清理了 ${CL.hist.count} 项，释放 ${esc(CL.hist.total_text || '')}。` : ''}
          过几天再来看看就行。</div>
      </div>
      <button class="btn btn-sm" data-act="cl-scan">重新扫描</button>
    </div>` : ''}

    ${CL.items.length || (CL.state !== 'done' && CL.state !== 'scanning') ? `<div class="cl-sec">
      <div class="cl-sech">
        <span class="cl-sect">${ico('layers', 14)}按类别勾选</span>
        <span class="cl-secs">点一格勾选一整类；标「需确认」的默认不勾</span>
        <span class="sp"></span>
        ${CL.items.length ? `<span class="cl-switch" data-act="cl-toggle-all"><i class="${CL.items.filter((i) => i.risk === 'safe').every((i) => CL.checked[clItemKey(i)]) ? 'on' : ''}"></i>全选安全项</span>` : ''}
      </div>
      <div class="cl-tiles">
        ${catPlaceholders(CL, placeholders)}
      </div>
    </div>` : ''}

    ${CL.result ? `<div class="cl-result">${ico('check', 14)}${esc(CL.result)}</div>` : ''}

    ${CL.state !== 'scanning' && CL.items.length ? `<div class="cl-sec">
      ${clGroups().map(clGroupHtml).join('')}
    </div>` : ''}

    ${CL.state !== 'scanning' && CL.state !== 'done' && !CL.items.length ? `<div class="cl-sec cl-empty">
      <div class="cl-empty-h">扫描后这里会按类别列出每一项</div>
      <div class="cl-empty-d">每一行都落到具体路径，可单独勾选；标「需确认」的默认不勾。什么都不勾选就不会删任何文件。</div>
      <div class="cl-empty-demo">${[1, 2, 3].map(() => '<div class="cl-empty-row"><i></i><span></span><em></em></div>').join('')}</div>
    </div>` : ''}

    ${CL.confirm ? clConfirmHtml() : ''}
    ${CL.scope.open ? clScopeHtml() : ''}
  `;
}

function catPlaceholders(state, ph) {
  const cats = clCatStats();
  if (!cats.length) return ph.map((p) => clTileHtml(null, p)).join('');
  const show = cats.slice(0, 6);
  return show.map((c) => clTileHtml(c, null)).join('');
}

function clGroupHtml(g) {
  const open = CL.expanded[g.key] !== false;
  const items = open ? g.items : g.items.slice(0, 4);
  return `<div class="cl-group">
    <div class="cl-group-h">
      <label class="cl-check"><input type="checkbox" data-act="cl-group" data-key="${esc(g.key)}" ${g.allChecked ? 'checked' : ''}><i></i></label>
      <span class="cl-group-t" data-act="cl-group-toggle" data-key="${esc(g.key)}">${esc(g.title)}
        <svg class="cl-arrow ${open ? 'open' : ''}" viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="m6 9 6 6 6-6"/></svg>
      </span>
      <span class="cl-group-n">${g.items.length} 项</span>
      <span class="cl-group-s">${g.size > 0 ? fmtBytes(g.size) : ''}</span>
    </div>
    ${open || g.items.length > 4 ? items.map((it) => clItemHtml(it)).join('') : ''}
    ${g.items.length > 4 ? `<div class="cl-more"><button class="sf-act" data-act="cl-group-toggle" data-key="${esc(g.key)}">${open ? '收起 ›' : `还有 ${g.items.length - 4} 项，展开 ›`}</button></div>` : ''}
  </div>`;
}

function clItemHtml(it) {
  const k = clItemKey(it);
  const on = !!CL.checked[k];
  const sample = CL.preview === k ? `<div class="cl-sample">
      <div class="cl-sample-t">将清理以下内容（前 ${(it.sample || []).length} 项）</div>
      ${(it.sample || []).length ? it.sample.map((s) => `<div class="cl-sample-r">${esc(s)}</div>`).join('')
      : '<div class="cl-sample-r none">该项按命令执行清理，无文件列表</div>'}
    </div>` : '';
  return `<div class="cl-row">
    <label class="cl-check"><input type="checkbox" data-act="cl-check" data-key="${esc(k)}" ${on ? 'checked' : ''}><i></i></label>
    <span class="cl-row-ico">${clIco(it.category)}</span>
    <div class="cl-row-main">
      <div class="cl-row-t" data-act="cl-preview" data-key="${esc(k)}">${esc(it.label)}
        <span class="cl-risk ${it.risk === 'safe' ? 'safe' : 'caution'}">${it.risk === 'safe' ? '安全' : '需确认'}</span>
      </div>
      <div class="cl-row-n">${esc(it.note || '')}</div>
      ${sample}
    </div>
    <span class="cl-row-s">${esc(it.size_text || '')}</span>
    <button class="cl-row-act" data-act="cl-one" data-key="${esc(k)}" title="只清理这一项" aria-label="只清理这一项">${ico('trash', 13)}</button>
  </div>`;
}

function clConfirmHtml() {
  const c = CL.confirm;
  return `<div class="mask" data-act="cl-confirm-no"><div class="dialog" data-stop="1">
    <div class="dialog-title">${esc(c.title)}</div>
    <div class="dialog-body">${esc(c.text).replace(/\n/g, '<br>')}</div>
    <div class="dialog-btns">
      <button class="btn" data-act="cl-confirm-no">取消</button>
      <button class="btn ${c.danger ? 'btn-danger' : 'btn-primary'}" data-act="cl-confirm-yes">确定</button>
    </div>
  </div></div>`;
}

function clScopeHtml() {
  const s = CL.scope;
  return `<div class="mask" data-act="cl-scope-close"><div class="dialog dialog-wide" data-stop="1">
    <div class="dialog-title">扫描范围</div>
    <div class="dialog-body">
      <div class="cl-scope-row"><label class="cl-check"><input type="checkbox" data-act="cl-scope-all" ${s.auto ? 'checked' : ''}><i></i></label>
        <span>扫描全部数据卷（自动识别 /vol*）</span></div>
      <div class="cl-scope-vols">
        ${(s.volumes || []).map((v) => `<label class="cl-scope-v"><input type="checkbox" data-act="cl-scope-vol" data-vol="${esc(v)}" ${!s.auto && s.rootsText.split('\n').map((x) => x.trim()).indexOf(v) >= 0 ? 'checked' : ''} ${s.auto ? 'disabled' : ''}><span>${esc(v)}</span></label>`).join('')}
      </div>
      <div class="cl-scope-label">排除目录（每行一个，命中前缀就跳过）</div>
      <textarea class="cl-scope-ta" id="clScopeEx" rows="3" placeholder="/vol1/@appdata/我的备份">${esc(s.excludesText)}</textarea>
      ${s.err ? `<div class="cl-scope-err">${esc(s.err)}</div>` : ''}
    </div>
    <div class="dialog-btns">
      <button class="btn" data-act="cl-scope-close">取消</button>
      <button class="btn btn-primary" data-act="cl-scope-save" ${s.saving ? 'disabled' : ''}>${s.saving ? '保存中…' : '保存'}</button>
    </div>
  </div></div>`;
}

/* ---------------- 操作 ---------------- */

async function clRunItems(list) {
  CL.running = true;
  CL.result = '';
  clPaint();
  let ok = 0;
  let freed = 0;
  let failed = 0;
  for (const it of list) {
    try {
      const d = await api('/api/cleanup/run', {
        method: 'POST',
        body: JSON.stringify({ kind: it.category, arg: it.arg || it.path }),
      });
      ok += 1;
      freed += Number(d.freed) || 0;
    } catch (e) {
      failed += 1;
    }
  }
  CL.running = false;
  await clScan();
  CL.result = `已清理 ${ok} 项${freed ? '，释放 ' + fmtBytes(freed) : ''}${failed ? '，' + failed + ' 项失败' : ''}`;
  await clLoadHist();
  clPaint();
  if (ok) toast(`清理完成：释放 ${fmtBytes(freed)}`);
}

async function clToggleAll() {
  const safe = CL.items.filter((i) => i.risk === 'safe');
  if (!safe.length) { toast('没有可全选的安全项'); return; }
  const allOn = safe.every((i) => CL.checked[clItemKey(i)]);
  const next = Object.assign({}, CL.checked);
  safe.forEach((i) => {
    const k = clItemKey(i);
    if (allOn) delete next[k]; else next[k] = true;
  });
  CL.checked = next;
  clRecalc();
  clPaint();
}

async function clOpenScope() {
  CL.scope.open = true;
  CL.scope.err = '';
  clPaint();
  try {
    const d = await api('/api/cleanup/scope');
    CL.scope.auto = !!d.auto;
    CL.scope.volumes = d.volumes || [];
    CL.scope.rootsText = (d.scan_roots || []).join('\n');
    CL.scope.excludesText = (d.exclude_paths || []).join('\n');
  } catch (e) {
    CL.scope.err = '读取扫描范围失败：' + e.message;
  }
  clPaint();
}

async function clSaveScope() {
  const s = CL.scope;
  if (s.saving) return;
  s.saving = true;
  clPaint();
  try {
    const ta = document.getElementById('clScopeEx');
    const roots = s.auto ? [] : s.rootsText.split('\n').map((x) => x.trim()).filter(Boolean);
    const excl = (ta ? ta.value : s.excludesText).split('\n').map((x) => x.trim()).filter(Boolean);
    const d = await api('/api/cleanup/scope', {
      method: 'POST',
      body: JSON.stringify({ auto: s.auto, scan_roots: roots, exclude_paths: excl }),
    });
    CL.scope.auto = !!d.auto;
    CL.scope.rootsText = (d.scan_roots || []).join('\n');
    CL.scope.excludesText = (d.exclude_paths || []).join('\n');
    CL.scope.open = false;
    toast(CL.scope.auto ? '已保存：扫描全部数据卷' : `扫描范围已保存（${(d.scan_roots || []).length} 个目录）`);
  } catch (e) {
    CL.scope.err = '保存失败：' + e.message;
  } finally {
    CL.scope.saving = false;
    clPaint();
  }
}

/* ---------------- 页面 ---------------- */

PAGES.cleanup = async (view) => {
  view.innerHTML = '<div id="clHead"></div><div id="clBody"></div>';
  clPaint();
  await clLoadHist();
  if (CL.state === 'idle' || CL.state === 'error' || !CL.state) {
    await clScan();
  } else {
    clPaint();
  }
};

/* ---------------- 事件 ---------------- */

document.addEventListener('click', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (!act.startsWith('cl-')) return;

  if (act === 'cl-noop') return;

  if (act === 'cl-scan') {
    if (CL.state === 'scanning') return;
    await clScan();
    return;
  }

  if (act === 'cl-cat') {
    const cat = el.dataset.cat;
    const items = CL.items.filter((i) => i.category === cat);
    if (!items.length) return;
    const allOn = items.every((i) => CL.checked[clItemKey(i)]);
    const next = Object.assign({}, CL.checked);
    items.forEach((i) => {
      const k = clItemKey(i);
      if (allOn) delete next[k]; else next[k] = true;
    });
    CL.checked = next;
    clRecalc();
    clPaint();
    return;
  }

  if (act === 'cl-check') {
    const k = el.dataset.key;
    CL.checked[k] = !CL.checked[k];
    if (!CL.checked[k]) delete CL.checked[k];
    clRecalc();
    clPaint();
    return;
  }

  if (act === 'cl-toggle-all') { await clToggleAll(); return; }

  if (act === 'cl-group') {
    const key = el.dataset.key;
    const g = clGroups().find((x) => x.key === key);
    if (!g) return;
    const target = !g.allChecked;
    g.items.forEach((i) => { if (target) CL.checked[clItemKey(i)] = true; else delete CL.checked[clItemKey(i)]; });
    clRecalc();
    clPaint();
    return;
  }

  if (act === 'cl-group-toggle') {
    const key = el.dataset.key;
    CL.expanded[key] = CL.expanded[key] === false ? true : false;
    clPaint();
    return;
  }

  if (act === 'cl-preview') {
    const k = el.dataset.key;
    CL.preview = CL.preview === k ? '' : k;
    clPaint();
    return;
  }

  if (act === 'cl-run') {
    const list = CL.items.filter((i) => CL.checked[clItemKey(i)]);
    if (!list.length || CL.running) return;
    const hasCaution = list.some((i) => i.risk !== 'safe');
    CL.confirm = {
      title: '清理选中项',
      text: `将清理 ${list.length} 项（${fmtBytes(CL.checkedSize)}）。${hasCaution ? '其中包含「需确认」项，删掉之后可能找不回来。' : '这些项目不影响系统运行。'}确认继续？`,
      danger: hasCaution,
      run: () => clRunItems(list),
    };
    clPaint();
    return;
  }

  if (act === 'cl-one') {
    const it = CL.items.find((i) => clItemKey(i) === el.dataset.key);
    if (!it) return;
    const tail = it.risk === 'safe' ? '' : '这项标了「需确认」，删掉之后找不回来。';
    CL.confirm = {
      title: '清理这一项',
      text: `将清理「${it.label}」（${it.size_text || ''}）。${tail}其他项不会动。确认继续？`,
      danger: it.risk !== 'safe',
      run: () => clRunItems([it]),
    };
    clPaint();
    return;
  }

  if (act === 'cl-confirm-yes') {
    const fn = CL.confirm && CL.confirm.run;
    CL.confirm = null;
    clPaint();
    if (fn) await fn();
    return;
  }

  if (act === 'cl-confirm-no') {
    if (el.classList.contains('mask') && e.target !== el) return;
    CL.confirm = null;
    clPaint();
    return;
  }

  if (act === 'cl-scope-open') { await clOpenScope(); return; }

  if (act === 'cl-scope-close') {
    if (el.classList.contains('mask') && e.target !== el) return;
    CL.scope.open = false;
    clPaint();
    return;
  }

  if (act === 'cl-scope-all') {
    CL.scope.auto = el.checked;
    clPaint();
    return;
  }

  if (act === 'cl-scope-vol') {
    const v = el.dataset.vol;
    let cur = CL.scope.rootsText.split('\n').map((x) => x.trim()).filter(Boolean);
    if (el.checked) { if (cur.indexOf(v) < 0) cur.push(v); } else cur = cur.filter((x) => x !== v);
    CL.scope.rootsText = cur.join('\n');
    if (!cur.length) CL.scope.auto = true;
    clPaint();
    return;
  }

  if (act === 'cl-scope-save') { await clSaveScope(); }
});

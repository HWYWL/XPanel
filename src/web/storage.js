/* 硬盘与存储：硬盘 / 存储空间 / 快照 / 磁盘工具 */
'use strict';

const ST_TABS = [
  ['disks', '硬盘', 'disk'],
  ['spaces', '存储空间', 'layers'],
  ['snapshots', '快照', 'history'],
  ['tools', '磁盘工具', 'wrench'],
];

function stTabFromHash() {
  const m = (location.hash || '').match(/[?&]tab=([a-z]+)/);
  const t = m ? m[1] : 'disks';
  return ['disks', 'spaces', 'snapshots', 'tools'].includes(t) ? t : 'disks';
}

function stState() {
  if (!S.st) {
    S.st = {
      tab: stTabFromHash(),
      open: {},          // 展开的硬盘
      smartOpen: {},     // 展开的 SMART 属性表
      tool: 'badscan',   // 磁盘工具当前段
      scanDev: '',
      scanMode: 'full',
      scanFrom: 0,
      scanTo: 0,
      scanBlock: 4194304,
      speedDev: '',
      speedKind: 'seq_read',
      speedSize: 1024,
      speedCount: 2000,
      scrubMount: '',
      snapOpen: {},
      confirm: null,     // 删除快照的确认
      data: null,
      scan: null,
      speed: null,
      scrub: null,
      busy: false,
    };
  }
  S.st.tab = stTabFromHash();
  return S.st;
}

function stHours(h) {
  h = Number(h) || 0;
  if (h <= 0) return '—';
  if (h < 24) return h + ' 小时';
  const d = Math.round(h / 24);
  if (d < 365) return d + ' 天';
  return (d / 365).toFixed(1) + ' 年';
}

function stDateLabel(ts) {
  if (!ts) return '';
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function stBytes(v) { return fmtBytes(Number(v) || 0); }

/* ---------------- 页面入口 ---------------- */

PAGES.disk = async (view) => {
  const st = stState();
  view.innerHTML = `<div class="sf-bar dk-head">
      <div class="sf-host">
        <span class="dk-hico">${ico('disk', 18)}</span>
        <span class="sf-name" style="font-size:15px">硬盘与存储</span>
        <span class="sf-11" id="stSub">正在读取硬盘信息…</span>
      </div>
      <div class="sf-acts"><button class="sf-btn" data-act="st-refresh">${ico('refresh', 14)}刷新</button></div>
    </div>
    <div id="stBody"><div class="card"><div class="empty">正在读取硬盘信息…</div></div></div>`;
  await stDiskLoad();
  // 工具页首屏就把上一次的检测/测速状态带上，避免先闪一下空表单
  if (st.tab === 'tools') await stTickTools();
  // 实时读写：只更新单元格，不整页重绘，避免打断展开与滚动
  pollStart('storage', 2000, () => {
    if (!document.getElementById('stBody')) { pollStop('storage'); return; }
    if (st.tab === 'disks') stTickRates();
    else if (st.tab === 'tools') stTickTools();
  });
};

async function stDiskLoad(fresh) {
  const st = stState();
  try {
    const d = await api('/api/st' + (fresh ? '?fresh=1' : ''));
    st.data = d;
    stRender();
  } catch (e) {
    const box = document.getElementById('stBody');
    if (box) box.innerHTML = `<div class="card"><div class="empty">读取失败：${esc(e.message)}</div></div>`;
  }
}

async function stTickRates() {
  const st = stState();
  if (st.busy) return;
  st.busy = true;
  try {
    // 只拿实时的读写速率，别让 2 秒一次的轮询触发整页重采集（smartctl 很慢）
    const d = await api('/api/st/live');
    st.data = d;
    const sub = document.getElementById('stSub');
    if (sub) sub.textContent = `${d.overview.vol_count} 个存储空间 · ${d.overview.disk_count} 块盘 · 读取于 ${d.at}`;
    // 只刷新读写/温度两列
    document.querySelectorAll('[data-rw]').forEach((el) => {
      const n = el.dataset.rw;
      const k = el.dataset.k;
      const row = (d.disks || []).find((x) => x.name === n);
      if (!row) return;
      if (k === 'r') el.textContent = row.asleep ? '0 B/s' : row.read_text;
      if (k === 'w') el.textContent = row.asleep ? '0 B/s' : row.write_text;
      if (k === 't') el.textContent = row.temp;
    });
    // 概览条跟着变
    const p = d.overview.used_pct || 0;
    const bar = document.querySelector('.dk-ov-bar > i');
    if (bar) bar.style.width = Math.min(p, 100) + '%';
  } catch (e) {
    /* 静默：下一轮再试 */
  } finally {
    st.busy = false;
  }
}

function stRender() {
  const st = stState();
  const d = st.data;
  if (!d) return;
  const body = document.getElementById('stBody');
  if (!body) return;
  const sub = document.getElementById('stSub');
  if (sub) sub.textContent = `${d.overview.vol_count} 个存储空间 · ${d.overview.disk_count} 块盘 · 读取于 ${d.at}`;

  body.innerHTML = `
    ${stVerdict(d)}
    ${stOverview(d)}
    <div class="tabs dk-tabs">
      ${ST_TABS.map(([k, n, ic]) => `<div class="tab ${st.tab === k ? 'active' : ''}" data-act="st-tab" data-tab="${k}">${ico(ic, 14)}${n}</div>`).join('')}
    </div>
    <div id="stTabBody">${stTabBody(d)}</div>
    ${stAdvice(d)}
    ${stConfrimModal()}`;
}

/* ---------------- 结论条 ---------------- */

function stVerdict(d) {
  const st = stState();
  if (st.tab !== 'disks') return '';
  const problems = (d.disks || []).filter((x) => x.status !== 'ok');
  if (problems.length) {
    const first = problems[0];
    const lv = problems.some((x) => x.status === 'danger') ? 'danger' : 'warn';
    return `<div class="dk-verdict is-${lv}">
      <div class="dk-vt">${lv === 'danger' ? '有硬盘报了硬伤' : '有硬盘需要留意'}
        <span class="dk-vgo" data-act="st-focus" data-name="${esc(first.name)}">查看是哪块盘 ›</span></div>
      <div class="dk-vi">${esc(problems.map((x) => x.name + '：' + x.status_text).join('；'))}。展开对应那一行能看到原因和处理办法。</div>
    </div>`;
  }
  return `<div class="dk-verdict is-ok">
    <div class="dk-vt">硬盘状态正常</div>
    <div class="dk-vi">${d.overview.disk_count} 块盘全部通过检查，SMART 没有报错，温度也在安全范围。</div>
  </div>`;
}

/* ---------------- 概览条 ---------------- */

function stOverview(d) {
  const o = d.overview;
  const p = Number(o.used_pct) || 0;
  const cls = p > 90 ? 'danger' : p > 80 ? 'warn' : '';
  return `<div class="dk-overview">
    <div class="dk-ov"><div class="dk-ov-k">总容量</div><div class="dk-ov-v">${o.total_text}</div><div class="dk-ov-sub">${o.vol_count} 个存储卷</div></div>
    <div class="dk-ov"><div class="dk-ov-k">已用</div><div class="dk-ov-v">${o.used_text}</div><div class="dk-ov-sub">已用占比 ${p.toFixed(1)}%</div></div>
    <div class="dk-ov"><div class="dk-ov-k">可用</div><div class="dk-ov-v">${o.avail_text}</div><div class="dk-ov-sub">剩余空间</div></div>
    <div class="dk-ov"><div class="dk-ov-k">硬盘</div><div class="dk-ov-v">${o.disk_text}</div>
      <div class="dk-ov-sub"><span class="tag tag-${o.health_level === 'ok' ? 'info' : o.health_level}">${esc(o.health_text)}</span></div></div>
    <div class="dk-ov"><div class="dk-ov-k">最高温度</div><div class="dk-ov-v">${o.max_temp ? o.max_temp + '℃' : '—'}</div>
      <div class="dk-ov-sub dk-ell" title="${esc(o.max_temp_name || '无温度数据')}">${esc(o.max_temp_name || '无温度数据')}</div></div>
    <div class="dk-ov"><div class="dk-ov-k">阵列</div><div class="dk-ov-v">${o.array_count}<small> 组</small></div>
      <div class="dk-ov-sub">${o.array_members > 1 ? '单组最多 ' + o.array_members + ' 盘' : '无多盘冗余'}</div></div>
    <div class="dk-ov-bar"><i class="${cls}" style="width:${Math.min(p, 100)}%"></i></div>
  </div>`;
}

/* ---------------- 页签内容 ---------------- */

function stTabBody(d) {
  const st = stState();
  if (st.tab === 'spaces') return stSpaces(d);
  if (st.tab === 'snapshots') return stSnapshots(d);
  if (st.tab === 'tools') return stTools(d);
  return stDisks(d) + stArrays(d);
}

/* ---------------- 硬盘 ---------------- */

function stDisks(d) {
  const st = stState();
  const rows = d.disks || [];
  if (!rows.length) return `<div class="card"><div class="empty">未识别到物理磁盘</div></div>`;
  return `<div class="dk-table">
    <div class="dk-thead">
      <span>盘位</span><span>类型</span><span>型号</span><span>接口</span><span>容量</span>
      <span>温度</span><span>读取</span><span>写入</span><span>通电</span><span>状态</span><span>承载</span>
    </div>
    ${rows.map((r) => {
      const open = !!st.open[r.name];
      return `<div class="dk-tr ${open ? 'is-open' : ''}" data-act="st-disk" data-name="${esc(r.name)}" role="button" tabindex="0">
        <span class="dk-td dk-idx"><b>${r.idx}</b></span>
        <span class="dk-td" title="${esc(r.type_title)}"><em>类型</em>${esc(r.type_short)}</span>
        <span class="dk-td" title="${esc(r.model_full)}"><em>型号</em>${esc(r.model_full)}</span>
        <span class="dk-td"><em>接口</em>${esc(r.interface)}</span>
        <span class="dk-td"><em>容量</em>${r.size_text}</span>
        <span class="dk-td" data-rw="${esc(r.name)}" data-k="t"><em>温度</em>${r.temp}</span>
        <span class="dk-td" data-rw="${esc(r.name)}" data-k="r"><em>读取</em>${r.asleep ? '0 B/s' : r.read_text}</span>
        <span class="dk-td" data-rw="${esc(r.name)}" data-k="w"><em>写入</em>${r.asleep ? '0 B/s' : r.write_text}</span>
        <span class="dk-td"><em>通电</em>${esc(r.hours)}</span>
        <span class="dk-td"><em>状态</em><span class="dk-st st-${r.status}"><i></i>${esc(r.status_text)}</span></span>
        <span class="dk-td" title="${esc(r.mount_title || '')}"><em>承载</em>${esc(r.mount_text)}</span>
      </div>
      ${open ? stDiskExpand(r) : ''}`;
    }).join('')}
  </div>
  <div class="dk-note">点一行展开明细：SMART 指标、磨损寿命、自检。读写在每次刷新时更新（约 2 秒一次采样）。</div>`;
}

function stDiskExpand(r) {
  const st = stState();
  const sm = r.smart || {};
  const kpis = stSmartKpis(sm);
  return `<div class="dk-expand">
    <div class="dk-diag is-${r.diag.level}">
      <div class="dk-diag-head">${r.diag.level === 'ok' ? ico('check', 15) : ico('alert', 15)}${esc(r.diag.title)}</div>
      <div class="dk-diag-body">${esc(r.diag.body || '')}</div>
      ${(r.diag.extra || []).length ? `<div class="dk-diag-extra">${r.diag.extra.map((x) => `<p>${esc(x)}</p>`).join('')}</div>` : ''}
    </div>

    ${r.wear > 0 ? `<div class="dk-ssd">
      <div class="dk-ssd-head">寿命<b class="${r.wear >= 80 ? 'warn' : ''}">已用 ${r.wear}%</b></div>
      <div class="dk-pool-bar"><i class="${r.wear >= 80 ? 'bad' : ''}" style="width:${Math.min(100, r.wear)}%"></i></div>
      <div class="dk-fine">剩余 ${Math.max(0, 100 - r.wear)}%${sm.written_gb ? ' · 累计写入 ' + (sm.written_gb / 1024).toFixed(2) + ' TB' : ''}</div>
      ${r.wear >= 80 ? `<div class="hint hint-warn">剩余寿命不多，建议准备更换。</div>` : ''}
    </div>` : ''}

    ${sm.available ? `<div class="dk-smart">
      <div class="dk-smart-hd">
        <b>SMART 健康</b>
        <em class="dk-smart-st ${sm.health === 'PASSED' ? 'ok' : sm.health === 'FAILED' ? 'bad' : 'warn'}">${sm.health === 'PASSED' ? '通过' : sm.health === 'FAILED' ? '失败' : '有异常'}</em>
        ${sm.protocol ? `<span class="dk-fine">${esc(sm.protocol)}</span>` : ''}
        <span class="sp"></span>
        ${(sm.attrs || []).length ? `<button class="sf-act" data-act="st-smart" data-name="${esc(r.name)}">${st.smartOpen[r.name] ? '收起属性表' : '全部属性（' + sm.attrs.length + ' 项）'}</button>` : ''}
      </div>
      ${kpis.length ? `<div class="dk-kpis">${kpis.map((k) => `<div class="dk-kpi lv-${k.lv || ''}" title="${esc(k.t || '')}"><em>${esc(k.k)}</em><b>${esc(k.v)}</b></div>`).join('')}</div>` : ''}
      ${st.smartOpen[r.name] && (sm.attrs || []).length ? `<div class="dk-attr">
        <div class="dk-ar dk-ah"><span>ID</span><span>属性</span><span class="r">当前</span><span class="r">最差</span><span class="r">阈值</span><span class="r">原始值</span></div>
        ${sm.attrs.map((a) => `<div class="dk-ar lv-${a.level || ''}">
          <span class="dk-aid">${a.id}</span>
          <span class="dk-anm" title="${esc(a.name)}">${esc(a.name)}${a.when_failed ? '（曾跌破阈值）' : ''}</span>
          <span class="r">${a.value || '—'}</span><span class="r">${a.worst || '—'}</span>
          <span class="r">${a.thresh || '—'}</span>
          <span class="r dk-araw" title="${esc(a.raw_str || a.raw)}">${esc(a.raw_str || a.raw)}</span>
        </div>`).join('')}
        <div class="dk-anote">当前值越大越好（100 = 全新），跌到阈值以下会标红；原始值是硬盘自己的计数，坏道 / 待映射 / CRC 这类看它。</div>
      </div>` : ''}
    </div>` : ''}

    <div class="dk-expand-acts">
      <button class="sf-btn" data-act="st-selftest" data-dev="${esc(r.name)}" data-mode="short">自检 · 短测（2 分钟）</button>
      <button class="sf-btn" data-act="st-selftest" data-dev="${esc(r.name)}" data-mode="long">自检 · 长测（数小时）</button>
      <span class="dk-fine">自检是硬盘自己跑的健康检查，不影响里面存的数据</span>
    </div>
  </div>`;
}

function stSmartKpis(sm) {
  if (!sm || !sm.available) return [];
  const k = [];
  const find = (...names) => (sm.attrs || []).find((a) => names.some((n) => (a.name || '').toLowerCase().includes(n.toLowerCase())));
  if (sm.temp > 0) k.push({ k: '温度', v: sm.temp + '℃' });
  if (sm.power_on > 0) k.push({ k: '通电', v: stHours(sm.power_on), t: '累计运行时间' });
  let a;
  if ((a = find('Power_Cycle_Count'))) k.push({ k: '通电次数', v: a.raw + ' 次' });
  if ((a = find('Reallocated_Sector'))) k.push({ k: '重映射扇区', v: String(a.raw), lv: a.raw > 0 ? 'danger' : '', t: '硬盘把坏扇区换成备用扇区的次数，不为 0 要留意' });
  if ((a = find('Current_Pending_Sector'))) k.push({ k: '待映射扇区', v: String(a.raw), lv: a.raw > 0 ? 'danger' : '', t: '读不出来的扇区，等硬盘决定是否替换' });
  if ((a = find('Offline_Uncorrectable'))) k.push({ k: '无法纠正', v: String(a.raw), lv: a.raw > 0 ? 'danger' : '' });
  if ((a = find('UDMA_CRC_Error'))) k.push({ k: '接口 CRC 错误', v: String(a.raw), lv: a.raw > 0 ? 'warn' : '', t: '数据线或接口接触不良时会涨' });
  if (sm.written_gb > 0) k.push({ k: '累计写入', v: (sm.written_gb / 1024).toFixed(2) + ' TB' });
  if (sm.wear > 0) k.push({ k: '寿命已用', v: sm.wear + '%', lv: sm.wear >= 80 ? 'warn' : '' });
  return k;
}

/* ---------------- 阵列 ---------------- */

function stArrays(d) {
  const a = d.arrays || { list: [], at: '' };
  const list = a.list || [];
  return `<div class="dk-sec">
    <div class="dk-sec-head">
      <div>
        <div class="dk-sec-title">${ico('layers', 15)}阵列状态</div>
        <div class="dk-sec-sub">${a.at ? '读取于 ' + a.at : '正在读取…'}</div>
      </div>
      <button class="sf-btn" data-act="st-refresh">${ico('refresh', 14)}重新检测</button>
    </div>
    ${list.length ? list.map((r) => {
      const bad = r.failed;
      const stateText = r.state === 'active' ? '在线' : r.state;
      return `<div class="dk-arr">
        <div class="dk-arr-head">
          <span class="dk-arr-name">${esc(r.name)}</span>
          <span class="tag tag-${bad ? 'danger' : r.action ? 'warn' : 'info'}">${esc(r.level || r.kind)} · ${esc(stateText)}</span>
          ${r.total ? `<span class="dk-fine">${r.active}/${r.total} 块在线</span>` : ''}
        </div>
        ${(r.members || []).length ? `<div class="dk-arr-mem">${r.members.map((m) => `<span class="dk-chip">${esc(m)}</span>`).join('')}</div>` : ''}
        ${r.action ? `<div class="dk-arr-bar"><i style="width:${Math.max(r.percent || 0, 1)}%"></i></div>
          <div class="dk-arr-note">${esc(r.action)} 进度 ${(r.percent || 0).toFixed(1)}%${r.finish_min ? ' · 预计还要 ' + Math.round(r.finish_min) + ' 分钟' : ''}${r.speed ? ' · 速度 ' + esc(r.speed) : ''}，期间请勿断电或拔盘</div>` : ''}
        ${bad ? `<div class="dk-arr-note bad">有成员盘缺失或被标记故障，冗余已失效，请立刻换盘并重建</div>`
          : r.action ? ''
          : /RAID0|LINEAR/i.test(r.level || '') ? `<div class="dk-arr-note warn">成员盘都在位；这种阵列没有冗余，任何一块盘坏都会丢整个阵列的数据</div>`
          : `<div class="dk-arr-note">阵列健康，成员盘都在位${r.total > 1 ? '，有冗余保护' : ''}</div>`}
      </div>`;
    }).join('') : `<div class="empty">没有软 RAID 或 ZFS 池 —— 这台机器的数据盘是单盘，或由 NAS 存储池接管</div>`}
  </div>`;
}

/* ---------------- 存储空间 ---------------- */

function stSpaces(d) {
  const list = d.spaces || [];
  if (!list.length) return `<div class="card"><div class="empty">没有识别到已挂载的数据卷（只装了系统盘时这里会是空的）</div></div>`;
  return `<div class="dk-spaces">
    ${list.map((sp) => `
    <div class="dk-space is-${sp.status}">
      <div class="dk-space-hd">
        <span class="dk-space-ico">${ico('layers', 16)}</span>
        <div class="dk-space-tt">
          <div class="dk-space-name">
            <b title="${esc(sp.name)}">${esc(sp.name)}</b>
            <em class="dk-space-mode">${esc(sp.mode)}</em>
            <span class="dk-space-mount" title="挂载点 ${esc(sp.mount)} · 设备 ${esc(sp.device)}">${esc(sp.mount_text)}</span>
          </div>
          ${sp.mode_note ? `<div class="dk-space-sub">${esc(sp.mode_note)}</div>` : ''}
        </div>
        <span class="dk-space-st is-${sp.status}">${esc(sp.status_text)}</span>
      </div>
      <div class="dk-space-cap">
        <span class="dk-space-k">已用</span>
        <b class="dk-space-used">${sp.used_text}</b>
        <span class="dk-space-of">/ ${sp.total_text}</span>
        <span class="dk-space-pct ${sp.pct >= 85 ? 'warn' : ''}">${sp.pct.toFixed(1)}%</span>
      </div>
      <div class="dk-pool-bar"><i class="${sp.status !== 'ok' ? 'bad' : sp.pct >= 85 ? 'warn' : ''}" style="width:${Math.max(1, Math.min(100, sp.pct))}%"></i></div>
      <div class="dk-space-meta">
        <span>剩余 <b>${sp.free_text}</b></span>
        <span title="硬盘类型 · 接口协议 · 文件系统">${esc(sp.disk_kind || '—')} · ${esc(sp.transport || '—')} · ${esc(sp.fstype)}</span>
      </div>
      <div class="dk-space-disks">
        <div class="dk-space-disks-t">硬盘 ${(sp.disks || []).length} 块</div>
        ${(sp.disks || []).length ? sp.disks.map((x) => `
          <div class="dk-disk-row" title="${esc([x.name, x.model, x.serial ? '序列号 ' + x.serial : '', x.size_text, x.rota ? '机械盘' : '固态盘'].filter(Boolean).join(' · '))}">
            <i class="dk-disk-dot"></i>
            <div class="dk-disk-main">
              <b class="dk-disk-name">${esc(x.model || x.name)}</b>
              <span class="dk-disk-sn">${esc(x.name)}${x.serial ? ' · SN ' + esc(x.serial) : ''}</span>
            </div>
            <span class="dk-disk-cap">${x.size_text}</span>
          </div>`).join('') : '<span class="dk-fine">没读到成员盘</span>'}
      </div>
    </div>`).join('')}
  </div>
  <div class="dk-foot">
    <span class="dk-fine">打开页面时读取，点右上角「刷新」重读</span>
    <span class="sp"></span>
    <span class="dk-fine">最近更新 ${d.at}</span>
  </div>`;
}

/* ---------------- 快照 ---------------- */

function stSnapshots(d) {
  const st = stState();
  const s = d.snapshots || { groups: [], total: 0 };
  const groups = s.groups || [];
  if (!groups.length) return `<div class="card"><div class="empty">没有读到存储卷</div></div>`;
  return `<div class="dk-sec">
    <div class="dk-sec-head">
      <div>
        <div class="dk-sec-title">${ico('history', 15)}快照管理</div>
        <div class="dk-sec-sub">各卷共 ${s.total || 0} 个快照 · 按时间对照，一行是一天的快照${s.at ? ' · 读取于 ' + s.at : ''}</div>
      </div>
      <button class="sf-btn" data-act="st-refresh">${ico('refresh', 14)}重新检测</button>
    </div>
    ${groups.map((g) => {
      const days = stSnapDays(g.items || []);
      const showAll = !!st.snapOpen[g.mount];
      const shown = showAll ? days : days.slice(0, 3);
      return `<div class="dk-snap">
        <div class="dk-snap-head">
          <div class="dk-snap-title">${esc(g.volume)}<span class="dk-snap-meta"> · ${esc(g.mount)} · ${esc(g.fs)}</span></div>
          ${(g.items || []).length ? `<span class="dk-snap-last">最近 ${esc((g.items[0] || {}).when || '')}</span>` : ''}
          <span class="tag tag-${g.count ? 'brand' : 'plain'}">${g.count || 0} 个快照</span>
        </div>
        ${g.note ? `<div class="hint">${esc(g.note)}</div>` : ''}
        ${!(g.items || []).length ? `<div class="empty" style="padding:14px 0">这个卷没有快照</div>` : `
          <div class="dk-snap-days">
            ${shown.map((day) => `<div class="dk-snap-day">
              <div class="dk-snap-when"><b>${esc(day.day)}</b><span>${esc(day.time || '—')}</span><em>${esc(day.rel || '')}</em></div>
              <div class="dk-snap-subs">
                ${day.items.map((it) => `<span class="dk-snap-sub" title="${esc((it.sub || '') + ' · ' + it.path)}">
                  <i></i>${esc(stSnapShort(it))}
                  <button class="dk-snap-x" title="删除这个快照" data-act="st-snap-del" data-mount="${esc(g.mount)}" data-path="${esc(it.path)}">×</button>
                </span>`).join('')}
              </div>
            </div>`).join('')}
          </div>
          ${!showAll && days.length > 3 ? `<button class="sf-act dk-snap-more" data-act="st-snap-more" data-mount="${esc(g.mount)}">展开全部 ${days.length} 天 ›</button>` : ''}
          ${days.length > 30 ? `<div class="dk-fine">只显示最近 30 天，共 ${days.length} 个时间点</div>` : ''}`}
      </div>`;
    }).join('')}
  </div>`;
}

function stSnapDays(items) {
  const map = new Map();
  for (const it of items) {
    const day = (it.when || '').slice(0, 10);
    if (!map.has(day)) {
      map.set(day, { day, time: (it.when || '').slice(11, 16), rel: stRel(it.at), items: [] });
    }
    map.get(day).items.push(it);
  }
  return [...map.values()];
}

function stRel(ts) {
  if (!ts) return '';
  const d = (Date.now() / 1000 - ts) / 86400;
  if (d < 1) return '今天';
  if (d < 2) return '昨天';
  if (d < 30) return Math.floor(d) + ' 天前';
  return Math.floor(d / 30) + ' 个月前';
}

function stSnapShort(it) {
  const p = (it.sub || it.path || '').replace(/^.*\//, '');
  return p || '快照';
}

/* ---------------- 磁盘工具 ---------------- */

function stTools(d) {
  const st = stState();
  return `<div class="dk-seg">
      ${[['badscan', '坏道扫描'], ['speedtest', '测速'], ['fscheck', '文件校验']].map(([k, n]) =>
        `<button class="${st.tool === k ? 'on' : ''}" data-act="st-tool" data-tool="${k}">${n}</button>`).join('')}
    </div>
    <div id="stToolPanel">${st.tool === 'badscan' ? stBadscan(d) : st.tool === 'speedtest' ? stSpeedtest(d) : stFscheck(d)}</div>`;
}

function stDiskOptions(d, sel) {
  const rows = d.disks || [];
  return rows.map((r) => `<option value="${esc(r.name)}" ${sel === r.name ? 'selected' : ''}>${r.idx} 号盘 · ${esc(r.model_full)} · ${r.size_text}</option>`).join('');
}

function stBadscan(d) {
  const st = stState();
  const rows = d.disks || [];
  const dev = st.scanDev || (rows[0] || {}).name || '';
  const sc = st.scan || {};
  const running = !!sc.running;
  const paused = !!sc.paused;
  const has = Number(sc.total) > 0;
  const devRow = rows.find((x) => x.name === dev) || {};
  return `<div class="dk-sec">
    <div class="dk-sec-head">
      <div>
        <div class="dk-sec-title">${ico('scan', 15)}坏道检测</div>
        <div class="dk-sec-sub">整盘顺序读一遍，按每一块的读取速度判断健康度。只读，不会改动任何数据</div>
      </div>
      ${running || has ? `<span class="tag tag-${running ? 'brand' : sc.err ? 'danger' : 'plain'}">${running ? (paused ? '已暂停' : '检测中') : sc.err ? '出错' : sc.done ? '已完成' : '已停止'}</span>` : ''}
    </div>

    <div class="dk-pick">
      <span class="dk-k">磁盘</span>
      <select class="dk-select" id="stScanDev" ${running ? 'disabled' : ''}>${stDiskOptions(d, dev)}</select>
      <span class="dk-fine">整块设备顺序读，约 ${devRow.size_text || '—'}；按当前速度估算需要几分钟到几十分钟</span>
    </div>

    ${!has ? `<div class="dk-range">
      <span class="dk-k">范围</span>
      <label class="dk-radio"><input type="radio" name="stScanMode" value="full" ${st.scanMode !== 'custom' ? 'checked' : ''} data-act="st-scan-mode"> 全盘</label>
      <label class="dk-radio"><input type="radio" name="stScanMode" value="custom" ${st.scanMode === 'custom' ? 'checked' : ''} data-act="st-scan-mode"> 指定范围</label>
      ${st.scanMode === 'custom' ? `<span class="dk-inline">起始 <input class="dk-num" type="number" min="0" id="stScanFrom" value="${st.scanFrom}"> GB 至
        <input class="dk-num" type="number" min="0" id="stScanTo" value="${st.scanTo}"> GB</span>` : ''}
    </div>
    <div class="dk-form-row">
      <span class="dk-k">块大小</span>
      <select class="dk-select" id="stScanBlock">
        ${[[1048576, '1 MB'], [4194304, '4 MB'], [16777216, '16 MB']].map(([v, n]) => `<option value="${v}" ${Number(st.scanBlock) === v ? 'selected' : ''}>${n}</option>`).join('')}
      </select>
      <span class="dk-fine">块越小越细，耗时也越长</span>
    </div>
    ${devRow.mount_text && devRow.mount_text !== '未挂载' ? `<div class="hint hint-warn">这块盘正在使用中（挂载在 ${esc(devRow.mount_text)}），检测期间访问会变慢</div>` : ''}
    <div class="dk-tip">检测会把这块盘从头到尾读一遍，期间读写会变慢，<b>但只读不改动任何数据</b>。</div>
    <button class="sf-btn primary dk-go" data-act="st-scan-start">${ico('scan', 14)}开始检测</button>` : `
    <div class="dk-scan-body">
      <div class="dk-scan-title ${sc.done ? (sc.levels && sc.levels[4] ? 'is-bad' : 'is-ok') : ''}">
        ${running ? (paused ? '已暂停' : '正在扫描…') : sc.err ? '检测中断' : sc.done ? '检测完成' : '已停止'}
        ${sc.done ? `<span class="dk-fine">· ${stBytes(sc.total)} · 用时 ${stDur(sc.elapsed)}</span>` : ''}
      </div>
      <div class="dk-bar"><i class="${sc.levels && sc.levels[4] ? 'bad' : ''}" style="width:${(sc.pct || 0).toFixed(1)}%"></i></div>
      <div class="dk-scan-meta">
        <b>${(sc.pct || 0).toFixed(1)}%</b>
        <span>${running ? `已扫 ${stBytes(sc.scanned)} / ${stBytes(sc.total)} · 已用 ${stDur(sc.elapsed)} · 预计还需 ${stDur(sc.eta)}`
          : paused ? `已完成 ${(sc.pct || 0).toFixed(1)}%`
          : sc.err ? esc(sc.err)
          : `已完成 ${(sc.pct || 0).toFixed(1)}%（${stBytes(sc.scanned)} / ${stBytes(sc.total)}）`}</span>
      </div>
      ${(sc.cells || []).length ? `<div class="dk-grid">${sc.cells.map((lv) => `<i class="lv-${lv}" title="${lv >= 0 ? ST_LEVELS[lv].name : '还没扫到'}"></i>`).join('')}</div>` : ''}
      <div class="dk-levels">
        ${(sc.pct || 0) < 99.9 ? '<span class="dk-lv-hint">已扫部分</span>' : ''}
        ${ST_LEVELS.map((l, i) => `<span class="dk-lv"><i style="background:${l.color}"></i>${l.name} <b>${(sc.levels && sc.levels[i]) || 0}</b></span>`).join('')}
      </div>
      <div class="dk-scan-meta dk-perf">最慢一块 ${(sc.worst_ms || 0).toFixed(0)} ms · 平均 ${(sc.avg_ms || 0).toFixed(1)} ms${sc.speed ? ' · 平均速度 ' + sc.speed.toFixed(1) + ' MB/s' : ''}</div>
      ${(sc.bad_list || []).length ? `<div class="dk-badlist"><div class="dk-badlist-title">读取异常的区块（前 ${sc.bad_list.length} 个）</div>
        ${sc.bad_list.map((b) => `<span class="dk-baditem">${esc(b)}</span>`).join('')}</div>` : ''}
      <div class="dk-scan-acts">
        ${running && !paused ? `<button class="sf-btn" data-act="st-scan-pause">暂停</button><button class="sf-btn" data-act="st-scan-stop">停止</button>` : ''}
        ${paused ? `<button class="sf-btn primary" data-act="st-scan-resume">继续</button><button class="sf-btn" data-act="st-scan-stop">停止</button>` : ''}
        ${!running && !paused ? `<button class="sf-btn primary" data-act="st-scan-start">${ico('refresh', 14)}重新检测</button>` : ''}
      </div>
      ${sc.done ? `<div class="dk-scan-note">检测只读不写。如果发现坏道，建议先备份这块盘的数据，再考虑更换——坏道不会自己变好，只会越来越多。</div>` : ''}
    </div>`}
  </div>`;
}

function stSpeedtest(d) {
  const st = stState();
  const rows = d.disks || [];
  const dev = st.speedDev || (rows[0] || {}).name || '';
  const sp = st.speed || {};
  const is4k = sp.kind === 'rand4k' || st.speedKind === 'rand4k';
  const running = !!sp.running;
  return `<div class="dk-sec">
    <div class="dk-sec-head">
      <div>
        <div class="dk-sec-title">${ico('gauge', 15)}读写测速</div>
        <div class="dk-sec-sub">只读测试，不改动数据 · 顺序读看连续速度，4K 随机读看小文件能力</div>
      </div>
      ${running || sp.done ? `<span class="tag tag-${running ? 'brand' : 'plain'}">${running ? '测速中' : '已完成'}</span>` : ''}
    </div>
    <div class="dk-sp-ctl">
      <label class="dk-sp-item"><span class="dk-sp-label">磁盘</span>
        <select class="dk-select" id="stSpeedDev" ${running ? 'disabled' : ''}>${stDiskOptions(d, dev)}</select></label>
      <div class="dk-sp-item"><span class="dk-sp-label">测试类型</span>
        <div class="dk-sp-seg">
          <span class="${st.speedKind !== 'rand4k' ? 'active' : ''}" data-act="st-speed-kind" data-kind="seq_read">顺序读</span>
          <span class="${st.speedKind === 'rand4k' ? 'active' : ''}" data-act="st-speed-kind" data-kind="rand4k">4K 随机读</span>
        </div>
      </div>
      ${st.speedKind !== 'rand4k'
        ? `<label class="dk-sp-item"><span class="dk-sp-label">测试量</span>
            <select class="dk-select" id="stSpeedSize">${[[256, '256 MB'], [512, '512 MB'], [1024, '1 GB'], [4096, '4 GB']].map(([v, n]) => `<option value="${v}" ${Number(st.speedSize) === v ? 'selected' : ''}>${n}</option>`).join('')}</select></label>`
        : `<label class="dk-sp-item"><span class="dk-sp-label">测试次数</span>
            <select class="dk-select" id="stSpeedCount">${[[1000, '1000 次'], [2000, '2000 次'], [5000, '5000 次'], [10000, '10000 次']].map(([v, n]) => `<option value="${v}" ${Number(st.speedCount) === v ? 'selected' : ''}>${n}</option>`).join('')}</select></label>`}
      <button class="sf-btn primary dk-sp-go" data-act="st-speed-start" ${running ? 'disabled' : ''}>${ico('gauge', 14)}${running ? '测速中…' : '开始测速'}</button>
    </div>
    <div class="dk-sp-note">${st.speedKind === 'rand4k' ? '看每秒能做多少次 4K 小块读取，SSD 与机械盘差距最大的地方；机械盘建议 2000 次起' : '测试量越大越能看出盘尾掉速'}</div>

    ${running || sp.done ? `<div class="dk-sp-result">
      <div class="dk-sp-hero">
        <div class="dk-sp-hero-main">
          <div class="dk-sp-hero-k">${is4k ? '4K 随机读' : '顺序读'}${running ? ' · 测试中' : ''}</div>
          ${is4k
            ? `<div class="dk-sp-hero-num"><b>${(sp.iops || 0).toFixed(0)}</b><em>IOPS</em></div>`
            : `<div class="dk-sp-hero-num"><b>${(sp.mbps || 0).toFixed(1)}</b><em>MB/s</em></div>`}
          <div class="dk-sp-hero-sub">${esc(dev)}${sp.direct ? ' · 直读（O_DIRECT）' : ' · 未启用直读'}</div>
        </div>
        <div class="dk-sp-tiles">
          ${is4k ? `
            <div class="dk-sp-tile"><span class="dk-sp-tile-k">延迟</span><b class="dk-sp-tile-v">${(sp.latency_ms || 0).toFixed(2)} ms</b></div>
            <div class="dk-sp-tile"><span class="dk-sp-tile-k">已完成</span><b class="dk-sp-tile-v">${sp.count || 0} / ${sp.target_count || 0}</b></div>
            <div class="dk-sp-tile"><span class="dk-sp-tile-k">用时</span><b class="dk-sp-tile-v">${stDur(sp.elapsed)}</b></div>` : `
            <div class="dk-sp-tile"><span class="dk-sp-tile-k">峰值</span><b class="dk-sp-tile-v">${(sp.peak || 0).toFixed(1)} MB/s</b></div>
            <div class="dk-sp-tile"><span class="dk-sp-tile-k">平均</span><b class="dk-sp-tile-v">${(sp.avg || 0).toFixed(1)} MB/s</b></div>
            <div class="dk-sp-tile"><span class="dk-sp-tile-k">读取</span><b class="dk-sp-tile-v">${stBytes(sp.read)} / ${stBytes(sp.target)}</b></div>
            <div class="dk-sp-tile"><span class="dk-sp-tile-k">用时</span><b class="dk-sp-tile-v">${stDur(sp.elapsed)}</b></div>`}
        </div>
      </div>
      ${running && !is4k ? `<div class="dk-bar dk-sp-bar"><i style="width:${clamp((sp.read / (sp.target || 1)) * 100, 0, 100).toFixed(1)}%"></i></div>` : ''}
      ${!is4k && (sp.curve || []).length > 1 ? stSpeedChart(sp.curve) : ''}
      ${sp.message ? `<div class="dk-sp-verdict">${esc(sp.message)}</div>` : ''}
      ${sp.err ? `<div class="hint hint-danger">${esc(sp.err)}</div>` : ''}
    </div>` : `<div class="dk-sp-empty">
      <span class="dk-sp-empty-ico">${ico('gauge', 22)}</span>
      <b>还没有测速结果</b>
      <span>选好磁盘和测试类型，点「开始测速」——只读测试，不会改动数据</span>
    </div>`}
  </div>`;
}

function stSpeedChart(curve) {
  const w = 600, h = 110;
  const max = Math.max(...curve, 1);
  const min = Math.min(...curve, 0);
  const span = max - min || 1;
  const pts = curve.map((v, i) => `${(i / (curve.length - 1) * w).toFixed(1)},${(h - 6 - ((v - min) / span) * (h - 16)).toFixed(1)}`);
  return `<div class="dk-sp-chart">
    <svg viewBox="0 0 ${w} ${h}" preserveAspectRatio="none">
      <polygon points="0,${h} ${pts.join(' ')} ${w},${h}" fill="rgba(22,93,255,.09)"></polygon>
      <polyline points="${pts.join(' ')}" fill="none" stroke="#2563eb" stroke-width="1.6" vector-effect="non-scaling-stroke"></polyline>
    </svg>
    <span class="dk-y dk-y-top">${max.toFixed(0)}</span>
    <span class="dk-y dk-y-bot">${min.toFixed(0)}</span>
    <span class="dk-cap">盘头 → 盘尾</span>
  </div>`;
}

function stFscheck(d) {
  const st = stState();
  const list = d.spaces || [];
  const mount = st.scrubMount || (list[0] || {}).mount || '';
  const sr = st.scrub || {};
  const running = (sr.state || '').indexOf('running') >= 0;
  return `<div class="dk-sec">
    <div class="dk-sec-head">
      <div>
        <div class="dk-sec-title">${ico('shield', 15)}文件校验</div>
        <div class="dk-sec-sub">看校验进度与数据错误，可发起一次校验。btrfs 用 scrub，ZFS 用 pool scrub</div>
      </div>
    </div>
    <div class="dk-pick">
      <span class="dk-k">存储卷</span>
      <select class="dk-select" id="stScrubMount" ${running ? 'disabled' : ''}>
        ${list.map((s) => `<option value="${esc(s.mount)}" ${mount === s.mount ? 'selected' : ''}>${esc(s.name)} · ${esc(s.mount)}（${esc(s.fstype)}）</option>`).join('')}
      </select>
      ${running ? `<button class="sf-btn" data-act="st-scrub-cancel">停止校验</button>`
        : `<button class="sf-btn primary" data-act="st-scrub-start">${ico('shield', 14)}开始校验</button>`}
    </div>
    ${sr.err ? `<div class="hint hint-warn">${esc(sr.err)}</div>` : ''}
    <div class="dk-kv">
      <div class="dk-kvr"><span>状态</span><b>${esc(sr.state || '—')}</b></div>
      <div class="dk-kvr"><span>校验量</span><b>${esc(sr.total || '—')}</b></div>
      <div class="dk-kvr"><span>速度</span><b>${esc(sr.rate || '—')}</b></div>
      <div class="dk-kvr"><span>耗时</span><b>${esc(sr.duration || '—')}</b></div>
    </div>
    ${sr.errors ? `<div class="hint ${/no errors/i.test(sr.errors) ? '' : 'hint-danger'}">${esc(sr.errors)}</div>` : ''}
    <div class="dk-fine" style="margin-top:10px">校验只读，发现的数据块错误会记在文件系统日志里；btrfs 的元数据自带校验，scrub 会把能修的用副本修好。</div>
  </div>`;
}

const ST_LEVELS = [
  { name: '优秀', color: '#0f9d58' },
  { name: '良好', color: '#0f9d58' },
  { name: '一般', color: '#d98324' },
  { name: '偏慢', color: '#d98324' },
  { name: '损坏', color: '#d94a4a' },
];

function stDur(sec) {
  sec = Number(sec) || 0;
  if (sec < 60) return Math.round(sec) + ' 秒';
  if (sec < 3600) return Math.floor(sec / 60) + ' 分 ' + Math.round(sec % 60) + ' 秒';
  return Math.floor(sec / 3600) + ' 小时 ' + Math.round((sec % 3600) / 60) + ' 分';
}

/* ---------------- 建议 ---------------- */

function stAdvice(d) {
  const list = [];
  for (const sp of d.spaces || []) {
    if (sp.pct >= 90) list.push({ lv: 'danger', t: sp.name + ' 快写满了', s: `已用 ${sp.pct.toFixed(1)}%，只剩 ${sp.free_text}。再写就可能失败，先清理或扩容。` });
    else if (sp.pct >= 85) list.push({ lv: 'warn', t: sp.name + ' 空间偏紧', s: `已用 ${sp.pct.toFixed(1)}%，建议清理回收站和大文件。` });
  }
  for (const r of d.disks || []) {
    if (r.status === 'danger') list.push({ lv: 'danger', t: r.name + ' ' + r.status_text, s: r.diag.title + '。' + r.diag.body });
    else if (r.status === 'warn') list.push({ lv: 'warn', t: r.name + ' ' + r.status_text, s: r.diag.body });
    if (!r.smart || !r.smart.available) list.push({ lv: 'info', t: '读不到 ' + r.name + ' 的 SMART', s: (r.smart && r.smart.message) || '只能靠系统层面的数据判断健康度。' });
  }
  if ((d.overview.disk_count || 0) === 1) list.push({ lv: 'info', t: '只有一块盘，没有冗余', s: '这块盘坏掉数据就没了；重要数据建议再挂一块盘做备份或 RAID1。' });
  if (!list.length) return '';
  return `<div class="dk-sec dk-advice">
    <div class="dk-sec-title">${ico('bolt', 15)}建议</div>
    ${list.slice(0, 6).map((a) => `<div class="dk-adv">
      <span class="tag tag-${a.lv === 'danger' ? 'danger' : a.lv === 'warn' ? 'warn' : 'brand'}">${a.lv === 'danger' ? '风险' : a.lv === 'warn' ? '注意' : '提示'}</span>
      <div class="dk-adv-main"><div class="dk-adv-title">${esc(a.t)}</div><div class="dk-adv-desc">${esc(a.s)}</div></div>
    </div>`).join('')}
  </div>`;
}

/* ---------------- 删除快照确认 ---------------- */

function stConfrimModal() {
  const st = stState();
  if (!st.confirm) return '';
  return `<div class="dk-mask">
    <div class="dk-modal">
      <div class="dk-modal-h">删除这个快照？</div>
      <div class="dk-modal-b">
        <div class="dk-modal-p">${esc(st.confirm.path)}</div>
        <div class="dk-fine">删除后这个时间点的数据就回不去了，正在使用它的子卷不受影响。</div>
      </div>
      <div class="dk-modal-f">
        <button class="sf-btn" data-act="st-confirm-no">取消</button>
        <button class="sf-btn danger" data-act="st-confirm-yes">删除</button>
      </div>
    </div>
  </div>`;
}

/* ---------------- 工具轮询 ---------------- */

async function stTickTools() {
  const st = stState();
  try {
    if (st.tool === 'badscan') {
      const r = await api('/api/st/scan');
      st.scan = r;
      if (r.running || r.paused || r.stopped || r.done || r.err) stPaintScanBody();
    } else if (st.tool === 'speedtest') {
      const r = await api('/api/st/speed');
      st.speed = r;
      if (r.running || r.done || r.err) stPaintSpeedBody();
    } else if (st.tool === 'fscheck') {
      const m = st.scrubMount || ((st.data.spaces || [])[0] || {}).mount;
      if (m) {
        const r = await api('/api/st/scrub?mount=' + encodeURIComponent(m));
        st.scrub = r;
        stPaintScrubBody();
      }
    }
  } catch (e) { /* 静默 */ }
}

function stPaintScanBody() {
  const st = stState();
  const panel = document.getElementById('stToolPanel');
  if (!panel || !st.data || stState().tool !== 'badscan') return;
  panel.innerHTML = stBadscan(st.data);
}

function stPaintSpeedBody() {
  const st = stState();
  const panel = document.getElementById('stToolPanel');
  if (!panel || !st.data || stState().tool !== 'speedtest') return;
  panel.innerHTML = stSpeedtest(st.data);
}

function stPaintScrubBody() {
  const st = stState();
  const panel = document.getElementById('stToolPanel');
  if (!panel || !st.data || stState().tool !== 'fscheck') return;
  panel.innerHTML = stFscheck(st.data);
}

/* ---------------- 交互 ---------------- */

document.addEventListener('click', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (!act.startsWith('st-')) return;
  const st = stState();

  if (act === 'st-tab') {
    st.tab = el.dataset.tab;
    history.replaceState(null, '', '#/disk?tab=' + st.tab);
    stRender();
    return;
  }
  if (act === 'st-refresh') {
    await stDiskLoad(true);
    toast('已刷新');
    return;
  }
  if (act === 'st-disk') {
    const n = el.dataset.name;
    st.open[n] = !st.open[n];
    stRender();
    return;
  }
  if (act === 'st-focus') {
    const n = el.dataset.name;
    st.open[n] = true;
    stRender();
    const row = document.querySelector(`.dk-tr[data-name="${n}"]`);
    if (row) row.scrollIntoView({ block: 'center', behavior: 'smooth' });
    return;
  }
  if (act === 'st-smart') {
    const n = el.dataset.name;
    st.smartOpen[n] = !st.smartOpen[n];
    stRender();
    return;
  }
  if (act === 'st-tool') {
    st.tool = el.dataset.tool;
    document.getElementById('stToolPanel').innerHTML = st.tool === 'badscan' ? stBadscan(st.data) : st.tool === 'speedtest' ? stSpeedtest(st.data) : stFscheck(st.data);
    document.querySelectorAll('.dk-seg button').forEach((b) => b.classList.toggle('on', b.dataset.tool === st.tool));
    if (st.tool === 'fscheck') stTickTools();
    return;
  }
  if (act === 'st-scan-start') {
    const dev = (document.getElementById('stScanDev') || {}).value || st.scanDev || (st.scan && st.scan.dev) || ((st.data.disks || [])[0] || {}).name;
    const block = Number((document.getElementById('stScanBlock') || {}).value || st.scanBlock);
    const from = Number((document.getElementById('stScanFrom') || {}).value || 0);
    const to = Number((document.getElementById('stScanTo') || {}).value || 0);
    if (st.scanMode === 'custom' && (to <= from)) { toast('结束位置要大于起始位置'); return; }
    try {
      await api('/api/st/scan', { method: 'POST', body: JSON.stringify({ action: 'start', dev, block, range_mode: st.scanMode, start_gb: from, end_gb: to }) });
      st.scanRunId = Date.now();
      await stTickTools();
      toast('已开始检测');
    } catch (err) { toast(err.message); }
    return;
  }
  if (act === 'st-scan-pause' || act === 'st-scan-resume' || act === 'st-scan-stop') {
    const a = act === 'st-scan-pause' ? 'pause' : act === 'st-scan-resume' ? 'resume' : 'stop';
    try {
      const r = await api('/api/st/scan', { method: 'POST', body: JSON.stringify({ action: a }) });
      st.scan = r;
      stPaintScanBody();
    } catch (err) { toast(err.message); }
    return;
  }
  if (act === 'st-speed-start') {
    const dev = (document.getElementById('stSpeedDev') || {}).value || st.speedDev || (st.speed && st.speed.dev) || ((st.data.disks || [])[0] || {}).name;
    const kind = st.speedKind;
    const sizeMb = Number((document.getElementById('stSpeedSize') || {}).value || st.speedSize);
    const count = Number((document.getElementById('stSpeedCount') || {}).value || st.speedCount);
    try {
      await api('/api/st/speed', { method: 'POST', body: JSON.stringify({ action: 'start', dev, kind, size_mb: sizeMb, count }) });
      await stTickTools();
    } catch (err) { toast(err.message); }
    return;
  }
  if (act === 'st-speed-kind') {
    st.speedKind = el.dataset.kind;
    document.getElementById('stToolPanel').innerHTML = stSpeedtest(st.data);
    return;
  }
  if (act === 'st-scrub-start' || act === 'st-scrub-cancel') {
    const mount = (document.getElementById('stScrubMount') || {}).value || st.scrubMount;
    try {
      const r = await api('/api/st/scrub', { method: 'POST', body: JSON.stringify({ mount, action: act === 'st-scrub-start' ? 'start' : 'cancel' }) });
      st.scrub = r;
      stPaintScrubBody();
      toast(act === 'st-scrub-start' ? '已发起校验' : '已停止校验');
    } catch (err) { toast(err.message); }
    return;
  }
  if (act === 'st-snap-more') {
    st.snapOpen[el.dataset.mount] = true;
    stRender();
    return;
  }
  if (act === 'st-snap-del') {
    st.confirm = { mount: el.dataset.mount, path: el.dataset.path };
    stRender();
    return;
  }
  if (act === 'st-confirm-no') {
    st.confirm = null;
    stRender();
    return;
  }
  if (act === 'st-confirm-yes') {
    const c = st.confirm;
    st.confirm = null;
    try {
      await api('/api/st/snap/delete', { method: 'POST', body: JSON.stringify({ mount: c.mount, path: c.path }) });
      toast('快照已删除');
      await stDiskLoad(true);
    } catch (err) { toast(err.message); stRender(); }
    return;
  }
  if (act === 'st-selftest') {
    try {
      const r = await api('/api/st/selftest', { method: 'POST', body: JSON.stringify({ dev: el.dataset.dev, mode: el.dataset.mode }) });
      toast((r.message || '自检已启动').split('\n')[0]);
    } catch (err) { toast(err.message); }
    return;
  }
});

document.addEventListener('change', async (e) => {
  const el = e.target;
  const st = stState();
  // 单选/勾选类先判断，它们没有 id
  if (el.dataset && el.dataset.act === 'st-scan-mode') {
    st.scanMode = el.value;
    stRender();
    return;
  }
  if (!el.id || !el.id.startsWith('st')) return;

  if (el.id === 'stScanDev') {
    st.scanDev = el.value;
    return;
  }
  if (el.id === 'stScanBlock') {
    st.scanBlock = Number(el.value);
    return;
  }
  if (el.id === 'stSpeedDev') {
    st.speedDev = el.value;
    return;
  }
  if (el.id === 'stSpeedSize') {
    st.speedSize = Number(el.value);
    return;
  }
  if (el.id === 'stSpeedCount') {
    st.speedCount = Number(el.value);
    return;
  }
  if (el.id === 'stScrubMount') {
    st.scrubMount = el.value;
    await stTickTools();
    return;
  }
});

/* 硬件信息：概览 / 系统功耗 / 压力测试 / USB 设备 / 系统日志
   概览看型号与传感器，功耗看电费，压测看散热，日志看内核告警 */
'use strict';

const HW_TABS = [
  ['overview', '概览', 'grid'],
  ['power', '系统功耗', 'power'],
  ['stress', '压力测试', 'bolt'],
  ['usb', 'USB 设备', 'plug'],
  ['kernel', '系统日志', 'file'],
];

const HW_ICO = {
  board: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M11 9h4a2 2 0 0 0 2-2V3"/><circle cx="9" cy="9" r="2"/><path d="M7 21v-4a2 2 0 0 1 2-2h4"/><circle cx="15" cy="15" r="2"/>',
  nic: '<rect x="16" y="16" width="6" height="6" rx="1"/><rect x="2" y="16" width="6" height="6" rx="1"/><rect x="9" y="2" width="6" height="6" rx="1"/><path d="M5 16v-3a1 1 0 0 1 1-1h12a1 1 0 0 1 1 1v3"/><path d="M12 12V8"/>',
  fan: '<path d="M10.8 16.4a6.1 6.1 0 0 1-8.6-7l5.4 1.4a6.1 6.1 0 0 1 7-8.6l-1.4 5.4a6.1 6.1 0 0 1 8.6 7l-5.4-1.4a6.1 6.1 0 0 1-7 8.6z"/><path d="M12 12v.01"/>',
  gpu: '<path d="M2 17h18a2 2 0 0 0 2-2V7a2 2 0 0 0-2-2H2"/><path d="M2 21V3"/><path d="M7 17v3a1 1 0 0 0 1 1h5a1 1 0 0 0 1-1v-3"/><circle cx="16" cy="11" r="2"/><circle cx="8" cy="11" r="2"/>',
  plug: '<path d="M12 22v-5"/><path d="M9 8V2"/><path d="M15 8V2"/><path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"/>',
  sensor: '<path d="M14 4v10.54a4 4 0 1 1-4 0V4a2 2 0 0 1 4 0"/>',
  coin: '<circle cx="12" cy="12" r="10"/><path d="M16 8h-6a2 2 0 1 0 0 4h4a2 2 0 1 1 0 4H8"/><path d="M12 18V6"/>',
  usb: '<circle cx="10" cy="7" r="1"/><circle cx="4" cy="20" r="1"/><path d="M4.7 19.3 19 5"/><path d="m21 3-3 1 2 2Z"/><path d="M9.3 7.7 5 12l2 5"/><path d="m10 14 5 2 3.5-3.5"/><path d="m18 12 1-1 1 1-1 1Z"/>',
};

function hwIcon(name, size) {
  if (HW_ICO[name]) {
    return `<svg viewBox="0 0 24 24" width="${size || 14}" height="${size || 14}" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">${HW_ICO[name]}</svg>`;
  }
  return ico(name, size);
}

function hwTabFromHash() {
  const m = (location.hash || '').match(/[?&]tab=([a-z]+)/);
  const t = m ? m[1] : 'overview';
  return HW_TABS.some((x) => x[0] === t) ? t : 'overview';
}

function hwState() {
  if (!S.hw) {
    S.hw = {
      tab: hwTabFromHash(),
      data: null,
      live: null,
      loading: false,
      err: '',
      trend: { range: '24h', points: [], loading: false },
      power: { data: null, range: 'today', priceOpen: false, draft: null, points: [] },
      stress: { data: null, history: [], threads: 4, minutes: 5, tempLimit: 90, busy: false },
      usb: { list: [], verify: null, loading: false, err: '' },
      klog: { entries: [], filter: '', open: {}, days: 7, loading: false },
      journal: { unit: '', level: 'err', since: '-24 hours', keyword: '', limit: 200, lines: [], busy: false, ran: false },
    };
  }
  S.hw.tab = hwTabFromHash();
  return S.hw;
}

function hwNum(v) {
  const n = Number(v);
  return Number.isFinite(n) ? n : 0;
}

function hwRound(v) {
  return Math.round(hwNum(v) * 10) / 10;
}

function hwGB(mb) {
  mb = hwNum(mb);
  return mb >= 1024 ? (mb / 1024).toFixed(mb % 1024 === 0 ? 0 : 1) + ' GB' : Math.round(mb) + ' MB';
}

function hwSpeed(v) {
  const n = hwNum(v);
  if (!n) return '';
  return n >= 1000 ? (n / 1000) + ' Gbps' : n + ' Mbps';
}

/* ---------------- 页面入口 ---------------- */

PAGES.hardware = async (view) => {
  const hw = hwState();
  view.innerHTML = `
    <div class="sf-bar">
      <div class="sf-host">
        <span class="hw-hico">${hwIcon('cpu', 17)}</span>
        <span class="sf-name">硬件信息</span>
        <span class="sf-11" id="hwSub">主板、内存插槽、风扇与传感器——看清这台机器还能扩什么</span>
      </div>
      <div class="sf-acts">
        <button class="sf-btn" data-act="hw-refresh" id="hwRefresh">${ico('refresh', 14)}刷新</button>
      </div>
    </div>
    <div class="tabs hw-tabs" id="hwTabs">
      ${HW_TABS.map(([k, n, ic]) => `<div class="tab ${hw.tab === k ? 'active' : ''}" data-act="hw-tab" data-tab="${k}">${hwIcon(ic === 'plug' ? 'usb' : ic, 14)}${n}</div>`).join('')}
    </div>
    <div id="hwBody"><div class="card"><div class="empty">正在读取硬件信息…</div></div></div>`;

  await hwLoad();
  if (hw.tab === 'power') await hwLoadPower();
  if (hw.tab === 'stress') await hwLoadStress();
  if (hw.tab === 'usb') await hwLoadUsb();
  if (hw.tab === 'kernel') await hwLoadKlog();

  // 温度 / 使用率是秒级数据，5 秒刷一次实时读数
  pollStart('hardware', 5000, async () => {
    if (S.page !== 'hardware') { pollStop('hardware'); return; }
    try {
      const d = await api('/api/hardware/live');
      hw.live = d;
      hwPaintLiveOnly();
      if (hw.tab === 'stress' && hw.stress.data && hw.stress.data.state === 'running') await hwLoadStress(true);
    } catch (e) { /* 忽略单次失败 */ }
  });
};

async function hwLoad(fresh) {
  const hw = hwState();
  hw.loading = true;
  const btn = document.getElementById('hwRefresh');
  if (btn) { btn.disabled = true; btn.textContent = '刷新中…'; }
  try {
    hw.data = await api('/api/hardware' + (fresh ? '?fresh=1' : ''));
    hw.err = '';
    try { hw.live = await api('/api/hardware/live'); } catch (e) { /* 老接口缺失也继续 */ }
    hw.trend.points = [];
    hwLoadTrend(hw.trend.range);
  } catch (e) {
    hw.err = '读取硬件信息失败：' + e.message;
  } finally {
    hw.loading = false;
    if (btn) { btn.disabled = false; btn.innerHTML = ico('refresh', 14) + '刷新'; }
  }
  hwRender();
}

async function hwLoadTrend(range) {
  const hw = hwState();
  hw.trend.range = range || hw.trend.range;
  hw.trend.loading = true;
  try {
    const d = await api('/api/hardware/trend?range=' + encodeURIComponent(hw.trend.range));
    hw.trend.points = (d && d.points) || [];
  } catch (e) {
    hw.trend.points = [];
  } finally {
    hw.trend.loading = false;
  }
  if (hw.tab === 'overview') hwRender();
}

/* ---------------- 渲染骨架 ---------------- */

function hwRender() {
  const hw = hwState();
  const body = document.getElementById('hwBody');
  if (!body) return;
  const sub = document.getElementById('hwSub');
  if (sub && hw.data) {
    const c = hw.data.cpu || {};
    sub.textContent = (c.model || '未知处理器') + ' · ' + (hw.data.system && hw.data.system.hostname ? hw.data.system.hostname : '') + ' · 读取于 ' + (hw.data.at || '');
  }
  if (hw.data) {
    document.querySelectorAll('#hwTabs .tab').forEach((t) => t.classList.toggle('active', t.dataset.tab === hw.tab));
  }
  if (hw.err) {
    body.innerHTML = `<div class="card"><div class="empty">${esc(hw.err)}</div></div>`;
    return;
  }
  if (!hw.data) {
    body.innerHTML = '<div class="card"><div class="empty">正在读取硬件信息…</div></div>';
    return;
  }
  if (hw.tab === 'overview') body.innerHTML = hwOverview(hw.data);
  else if (hw.tab === 'power') body.innerHTML = hwPowerBody();
  else if (hw.tab === 'stress') body.innerHTML = hwStressBody();
  else if (hw.tab === 'usb') body.innerHTML = hwUsbBody();
  else body.innerHTML = hwKlogBody();
}

/* ---------------- 概览 ---------------- */

function hwOverview(d) {
  return hwCpuCard(d) + hwMemCard(d) + hwBoardCard(d) + hwNicCard(d) + hwFanCard(d) + hwSensorCard(d) + hwGpuCard(d);
}

function hwRingSvg(pct, color, text, unit, title) {
  const C = 2 * Math.PI * 34;
  const p = Math.max(0, Math.min(100, pct || 0));
  return `<div class="hw-mr" title="${esc(title || '')}">
    <svg viewBox="0 0 80 80" width="66" height="66">
      <circle cx="40" cy="40" r="34" fill="none" stroke="#eef0f4" stroke-width="7"/>
      <circle cx="40" cy="40" r="34" fill="none" stroke="${color}" stroke-width="7" stroke-linecap="round"
        stroke-dasharray="${(C * p / 100).toFixed(1)} ${(C - C * p / 100).toFixed(1)}" transform="rotate(-90 40 40)"/>
      <text x="40" y="38.5" text-anchor="middle" dominant-baseline="middle" font-size="19" font-weight="600" fill="#14181f">${text}</text>
      <text x="40" y="54" text-anchor="middle" font-size="9.5" fill="#7c8798">${unit}</text>
    </svg>
  </div>`;
}

function hwRingsHtml(usage, temp) {
  const u = usage.toFixed(1).replace('.0', '');
  return `<div class="hw-mr-group">
      ${hwRingSvg(usage, '#2563eb', u, '%', 'CPU 使用率 ' + usage + '%')}
      <span class="hw-mr-l">使用率</span>
    </div>
    <div class="hw-mr-group">
      ${hwRingSvg(temp, temp >= 80 ? '#d94a4a' : '#d98324', temp ? Math.round(temp) : '—', '℃', 'CPU 温度 ' + temp + '℃')}
      <span class="hw-mr-l">温度</span>
    </div>`;
}

function hwCpuCard(d) {
  const c = d.cpu || {};
  const live = hwState().live || {};
  const usage = hwRound(live.cpu_usage != null ? live.cpu_usage : c.usage);
  let temp = hwNum(live.temp);
  if (!temp && d.temps && d.temps.length) {
    for (const t of d.temps) { if (hwNum(t.temp) > temp) temp = hwNum(t.temp); }
  }
  const mhz = hwNum(live.mhz) || hwNum(c.mhz);
  const ghz = mhz ? (mhz / 1000).toFixed(2) : '—';
  const cores = hwNum(c.cores) || hwNum(c.threads);
  const threads = hwNum(c.threads) || cores;
  return `<div class="hw-sec">
    <div class="hw-cpu-hd">
      <div class="hw-cpu-info">
        <div class="hw-sec-title">${hwIcon('cpu', 15)}CPU</div>
        <div class="hw-sec-sub"><span id="hwCpuModel">${esc(c.model || '未知型号')}</span> · ${cores} 核 ${threads} 线程 · <span id="hwCpuGhz">${ghz}</span> GHz</div>
        <div class="hw-kv">
          <span class="hw-kv-i">负载 <b>${(c.load || []).map((v) => hwRound(v).toFixed(2)).join(' / ') || '—'}</b></span>
          <span class="hw-kv-i">缓存 <b>${esc(c.cache || '—')}</b></span>
          <span class="hw-kv-i">上限频率 <b>${c.freq_max ? Math.round(c.freq_max) + ' MHz' : '—'}</b></span>
        </div>
      </div>
      <div class="hw-mrings" id="hwRings">${hwRingsHtml(usage, temp)}</div>
    </div>
  </div>`;
}

function hwMemCard(d) {
  const m = d.memory || {};
  const det = d.memory_detail || null;
  const totalMb = hwNum(det && det.total_mb ? det.total_mb : m.total_mb);
  const usedMb = hwNum(m.used_mb);
  const pct = hwNum(m.used_pct) || (totalMb ? Math.round(usedMb / totalMb * 100) : 0);
  const slots = ((det && det.modules) || []).filter((x) => hwNum(x.size_mb) > 0);
  const totalSlots = det ? hwNum(det.total_slots) || slots.length : 0;
  const ecc = det ? !!det.ecc : null;
  const eccTag = ecc === true ? '<span class="hw-ecc is-ok">ECC ✓</span>'
    : ecc === false ? '<span class="hw-ecc is-no">非 ECC</span>'
      : '<span class="hw-ecc is-unknown">ECC 未知</span>';
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${hwIcon('memory', 15)}内存</div>
        <div class="hw-sec-sub">${hwGB(totalMb)}${det && det.modules && det.modules[0] && det.modules[0].type ? ' · ' + esc(det.modules[0].type) : ''}${det && det.channels ? ' · ' + esc(det.channels) : ''}${eccTag}</div>
      </div>
      ${totalSlots ? `<span class="tag tag-plain">插槽 ${slots.length}/${totalSlots}</span>` : ''}
    </div>
    <div class="hw-bar"><i style="width:${Math.min(pct, 100)}%"></i></div>
    <div class="hw-sec-sub hw-mem-line">已用 ${hwGB(usedMb)} / ${hwGB(totalMb)}（${pct}%）${m.cache_mb ? ' · 缓存 ' + hwGB(m.cache_mb) : ''}${m.swap_mb ? ' · 交换 ' + hwGB(m.swap_mb) : ''}</div>
    ${slots.length ? `<div class="hw-slots">${slots.map((s, i) => `
      <div class="hw-slot">
        <div class="hw-slot-name">${esc((s.locator || '插槽 ' + (i + 1)).replace(/^DIMM[_-]?/i, ''))}</div>
        <div class="hw-slot-main">${s.manufacturer ? esc(s.manufacturer) + ' ' : ''}${hwGB(s.size_mb)}${s.speed_mhz ? ' · ' + s.speed_mhz + 'MHz' : ''}</div>
        ${s.rated_mhz && s.speed_mhz && s.rated_mhz > s.speed_mhz
    ? `<div class="hw-slot-sub">标称 ${s.rated_mhz}MHz（已降频运行）</div>`
    : (s.part_number || s.rank ? `<div class="hw-slot-sub">${esc(s.part_number || s.rank)}</div>` : '')}
      </div>`).join('')}</div>`
    : '<div class="hw-sec-sub hw-hint">这块主板没读到插槽信息（ARM 平台没有 SMBIOS），只能看到总量与占用。</div>'}
  </div>`;
}

function hwBoardCard(d) {
  const b = d.board || {};
  const bios = d.bios || {};
  const model = b.model || b.product || (d.system && d.system.hostname) || '未知主板';
  const vendor = b.vendor && b.vendor !== model ? b.vendor : '';
  const kv = [];
  if (bios.version) kv.push(`BIOS <b>${esc(bios.version)}</b>${bios.date ? '（' + esc(bios.date) + '）' : ''}`);
  if (bios.vendor) kv.push(esc(bios.vendor));
  if (d.system && d.system.uuid) kv.push('UUID <b class="mono">' + esc(d.system.uuid) + '</b>');
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${hwIcon('board', 15)}主板</div>
        <div class="hw-sec-sub">${esc(model)}${vendor ? ' · ' + esc(vendor) : ''}</div>
      </div>
      <span class="hw-sec-sub">${esc((d.system && d.system.arch) || '')}</span>
    </div>
    ${kv.length ? `<div class="hw-kv">${kv.map((x) => `<span class="hw-kv-i">${x}</span>`).join('')}</div>` : '<div class="hw-sec-sub hw-hint">这台机器没有 SMBIOS / DMI 信息（ARM 板卡常见），主板型号取自设备树。</div>'}
  </div>`;
}

function hwNicCard(d) {
  const list = (d.network || []).filter((n) => !n.virtual);
  const virt = (d.network || []).filter((n) => n.virtual && n.ip).length;
  if (!list.length) return '';
  const up = list.filter((n) => n.link_up).length;
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${hwIcon('nic', 15)}网卡</div>
        <div class="hw-sec-sub">${list.length} 块物理网卡 · ${up} 块已连接${virt ? `（另有 ${virt} 个网桥 / 虚拟接口，属于容器网络，不在这里显示）` : ''}</div>
      </div>
    </div>
    <div class="hw-nic hw-nic-hd"><span>网卡</span><span>品牌 / 型号</span><span>协商速率</span><span>状态</span><span>IPv4</span><span>IPv6</span></div>
    ${list.map((n) => {
    const brand = [n.vendor, n.model].filter(Boolean).join(' ');
    const model = brand || n.driver || '未知网卡';
    return `<div class="hw-nic">
        <span class="nm"><b>${esc(n.name)}</b>${n.driver ? `<em>${esc(n.driver)}</em>` : ''}</span>
        <span class="mdl" title="${esc(model)}">${esc(model)}</span>
        <span class="spd">${hwSpeed(n.speed) || '—'}</span>
        <span class="lnk ${n.link_up ? 'up' : 'down'}">${n.link_up ? '已连接' : '未连接'}</span>
        <span class="ip">${esc(n.ip || '—')}</span>
        <span class="ip">${esc(n.ipv6 || '—')}</span>
      </div>`;
  }).join('')}
  </div>`;
}

function hwFanCard(d) {
  const fans = (d.sensors && d.sensors.fans) || [];
  if (!fans.length) return '';
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${hwIcon('fan', 15)}风扇</div>
        <div class="hw-sec-sub">0 转不一定是故障：很多主板的空置针脚就是 0</div>
      </div>
    </div>
    <div class="hw-fans">${fans.map((f) => `
      <div class="hw-fan">
        <span class="hw-fan-name">${esc(f.name)}</span>
        <span class="hw-fan-rpm ${hwNum(f.rpm) === 0 ? 'stopped' : ''}">${f.rpm} RPM</span>
        <span class="hw-fan-note ${hwNum(f.rpm) === 0 ? 'stopped' : ''}">${hwNum(f.rpm) === 0 ? '停转' : (f.note || '正常')}</span>
      </div>`).join('')}</div>
  </div>`;
}

function hwTrendView() {
  const hw = hwState();
  const pts = hw.trend.points || [];
  if (pts.length < 2) return { available: false, points: pts.length };
  const W = 640, H = 130, PAD = 12;
  const temps = pts.map((p) => hwNum(p.cpu_temp));
  const valid = temps.filter((v) => v > 0);
  let dom = null;
  if (valid.length) {
    const mx = Math.max(...valid);
    const mn = Math.min(...valid);
    dom = [Math.max(0, Math.floor((mn - 1.5) / 5) * 5), Math.ceil((mx + 1.5) / 5) * 5];
  }
  const x = (i) => PAD + (i * (W - PAD * 2)) / (pts.length - 1);
  const lo = dom ? dom[0] : 0;
  const hi = dom ? dom[1] : 100;
  const span = Math.max(1, hi - lo);
  const y = (v) => H - PAD - ((v - lo) / span) * (H - PAD * 2);
  const path = temps.map((v, i) => (i ? 'L' : 'M') + x(i).toFixed(1) + ' ' + y(v).toFixed(1)).join(' ');
  const fans = pts.map((p) => hwNum(p.fan_rpm));
  const maxFan = Math.max(...fans);
  return {
    available: true,
    path,
    yTicks: dom ? [dom[1], Math.round((dom[1] + dom[0]) / 2), dom[0]] : [],
    last: Math.round(temps[temps.length - 1]),
    min: Math.round(Math.min(...valid)),
    max: Math.round(Math.max(...valid)),
    hasFan: maxFan > 0,
    lastFan: Math.round(fans[fans.length - 1]),
    maxFan: Math.round(maxFan),
    points: pts.length,
  };
}

function hwSensorCard(d) {
  const s = d.sensors || {};
  const hw = hwState();
  const tr = hwTrendView();
  const temps = (s.temps || []).slice(0, 8);
  const volts = (s.voltages || []).slice(0, 8);
  if (!tr.available && !temps.length && !volts.length) {
    return `<div class="hw-sec">
      <div class="hw-sec-head"><div><div class="hw-sec-title">${hwIcon('sensor', 15)}传感器</div>
      <div class="hw-sec-sub">这台机器没有暴露 hwmon 温度点</div></div></div>
      <div class="hw-sec-sub hw-hint">还没有采样数据，装好之后过几小时就能看到曲线。</div>
    </div>`;
  }
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${hwIcon('sensor', 15)}传感器</div>
        <div class="hw-sec-sub">${temps.length} 个温度点 · ${volts.length} 路电压</div>
      </div>
      <div class="hw-range">
        ${['1h', '24h', '7d'].map((r) => `<span class="sf-act ${hw.trend.range === r ? 'is-on' : ''}" data-act="hw-range" data-range="${r}">${r}</span>`).join('')}
      </div>
    </div>
    ${temps.length ? `<div class="hw-temps">${temps.map((t) => `<span class="hw-temp ${hwNum(t.critical) && hwNum(t.celsius) >= hwNum(t.critical) ? 'hot' : ''}">${esc(t.name)} <b>${hwRound(t.celsius)}℃</b></span>`).join('')}</div>` : ''}
    ${tr.available ? `
      <div class="hw-chart-wrap">
        <div class="hw-yaxis">${tr.yTicks.map((t) => `<span>${t}℃</span>`).join('')}</div>
        <div class="hw-chart">
          <svg viewBox="0 0 640 130" preserveAspectRatio="none">
            ${tr.yTicks.map((t, i) => `<line x1="0" y1="${12 + i * 53}" x2="640" y2="${12 + i * 53}" stroke="#eef0f4" stroke-width="1" vector-effect="non-scaling-stroke"/>`).join('')}
            <path d="${tr.path}" fill="none" stroke="#d94a4a" stroke-width="1.8" vector-effect="non-scaling-stroke"></path>
          </svg>
        </div>
      </div>
      <div class="hw-legend">
        <span class="hw-lg"><i class="dot red"></i>CPU 温度 ${tr.last}℃（${tr.min}℃ ~ ${tr.max}℃）</span>
        ${tr.hasFan ? `<span class="hw-lg"><i class="dot blue"></i>风扇 ${tr.lastFan} RPM（峰值 ${tr.maxFan} RPM）</span>` : ''}
        <span class="hw-sec-sub">${hw.trend.range} · ${tr.points} 个采样点</span>
      </div>` : (hw.trend.loading ? '<div class="hw-sec-sub hw-hint">正在读取曲线…</div>' : '<div class="hw-sec-sub hw-hint">还没有采样数据，装好之后过几小时就能看到曲线。</div>')}
    ${volts.length ? `<div class="hw-volts">${volts.map((v) => `<span class="hw-volt">${esc(v.name)} <b>${hwNum(v.volt).toFixed(2)} V</b></span>`).join('')}</div>` : ''}
  </div>`;
}

function hwGpuCard(d) {
  const model = (d.gpu && d.gpu.model) || '';
  const integrated = /uhd|hd graphics|iris|vega|apu|mali|adreno/i.test(model);
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${hwIcon('gpu', 15)}显卡</div>
        <div class="hw-sec-sub">${esc(model || '未识别')}${integrated ? '（核显）' : ''}</div>
      </div>
    </div>
  </div>`;
}

/* ---------------- 系统功耗 ---------------- */

async function hwLoadPower() {
  const hw = hwState();
  try {
    const d = await api('/api/hardware/power?range=' + hw.power.range);
    hw.power.data = d;
    hw.power.points = (d && d.points) || [];
  } catch (e) {
    hw.power.data = hw.power.data || null;
    hw.power.points = [];
  }
  if (hw.tab === 'power') hwRender();
}

function hwPowerBody() {
  const hw = hwState();
  const d = hw.power.data;
  if (!d) return '<div class="card"><div class="empty">正在读取功耗数据…</div></div>';
  return hwPowerLive(d) + hwPowerCost(d) + hwPowerChart(d) + hwPowerRef(d) + hwPriceModal(d);
}

function hwPowerLive(d) {
  const now = Math.round(hwNum(d.current_w) || hwNum(d.total_w));
  const cpu = hwNum(d.cpu_w);
  const disk = hwNum(d.disk_w);
  const base = hwNum(d.base_w);
  const sum = cpu + disk + base || 1;
  const model = d.model || 'x86';
  const floor = model === 'arm' ? 50 : model === 'lowpower-x86' ? 80 : 150;
  const maxRange = Math.max(floor, Math.ceil(now * 1.3 / 10) * 10);
  const pct = Math.min(now / maxRange * 100, 100);
  const C = 2 * Math.PI * 44;
  const spinning = hwNum(d.disk_spinning);
  const total = hwNum(d.disk_total);
  const cpuPct = Math.round(cpu / sum * 100);
  const diskPct = Math.round(disk / sum * 100);
  const basePct = 100 - cpuPct - diskPct;
  const diskHeavy = disk > cpu && disk > base;
  const verdict = diskHeavy
    ? `当前 ${now}W，本月预估 ¥${hwNum(d.est_month_cost).toFixed(2)}，硬盘占 ${Math.round(disk / sum * 100)}%${spinning || total ? `（${spinning} 块在转）` : ''}`
    : `当前 ${now}W，本月预估 ¥${hwNum(d.est_month_cost).toFixed(2)}，用电结构正常`;
  return `<div class="hw-sec hw-pw-live">
    <div class="hw-verdict ${diskHeavy ? 'is-warn' : 'is-ok'}">
      <div class="hw-vt">${diskHeavy ? '硬盘是主要电费来源' : '用电正常'}</div>
      <div class="hw-vi">${esc(verdict)}</div>
    </div>
    <div class="hw-pw-row">
      <div class="hw-pw-ring">
        <svg viewBox="0 0 100 100" width="104" height="104">
          <circle cx="50" cy="50" r="44" fill="none" stroke="#eef0f4" stroke-width="9"/>
          <circle cx="50" cy="50" r="44" fill="none" stroke="#2563eb" stroke-width="9" stroke-linecap="round"
            stroke-dasharray="${(C * pct / 100).toFixed(1)} ${(C - C * pct / 100).toFixed(1)}" transform="rotate(-90 50 50)"/>
        </svg>
        <div class="hw-pw-ring-ico">${ico('bolt', 24)}</div>
      </div>
      <div class="hw-pw-main">
        <div class="hw-pw-num">${now}<small> W</small></div>
        <div class="hw-pw-sub">
          <span>当前功耗</span>
          <span class="hw-pw-badge ${d.rapl_ok ? 'ok' : 'warn'}">${d.rapl_ok ? 'RAPL 实测' : '负载估算'}</span>
          <span class="hw-pw-range">量程 ${maxRange}W</span>
        </div>
        ${!d.rapl_ok && d.model_label ? `<div class="hw-pw-note">没读到 CPU 功耗计，按本机平台估算：${esc(d.model_label)}</div>` : ''}
        <div class="hw-pw-mix">
          <div class="hw-pw-bar">
            <i class="cpu" style="width:${cpuPct}%"></i><i class="disk" style="width:${diskPct}%"></i><i class="base" style="width:${basePct}%"></i>
          </div>
          <div class="hw-pw-legend">
            <span><i class="cpu"></i>CPU ${Math.round(cpu)}W</span>
            <span><i class="disk"></i>硬盘 ${Math.round(disk)}W</span>
            <span><i class="base"></i>基础 ${Math.round(base)}W</span>
          </div>
        </div>
      </div>
      <div class="hw-pw-side">
        <div class="hw-pw-side-i">
          <div class="hw-pw-side-k">硬盘运转</div>
          <div class="hw-pw-side-v">${total ? spinning + `<small> / ${total} 块</small>` : '—'}</div>
        </div>
        <div class="hw-pw-side-i">
          <div class="hw-pw-side-k">今日日均</div>
          <div class="hw-pw-side-v">${d.avg_w ? Math.round(d.avg_w) : '—'}<small> W</small></div>
        </div>
      </div>
    </div>
  </div>`;
}

function hwPowerCost(d) {
  const today = hwNum(d.today_kwh);
  const todayCost = hwNum(d.today_cost);
  const monthKWh = hwNum(d.month_kwh);
  const monthCost = hwNum(d.month_cost);
  const estKWh = hwNum(d.est_month_kwh);
  const estCost = hwNum(d.est_month_cost);
  const yearKWh = hwNum(d.year_kwh);
  const yearCost = hwNum(d.year_cost);
  const priceText = d.tou_on ? '按峰谷分时计价' : d.tier_on ? '按阶梯电价计算' : `按 ¥${hwNum(d.price_per_kwh).toFixed(1)} / 度计算`;
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${ico('activity', 15)}用电成本
          <button class="hw-price-btn" data-act="hw-price" title="电价设置">${ico('settings', 12)}</button>
        </div>
        <div class="hw-sec-sub">${esc(priceText)}${d.tou_on ? ` · 当前时段 ¥${hwNum(d.now_price).toFixed(2)}` : ''}</div>
      </div>
    </div>
    <div class="hw-pw-tiles">
      <div class="hw-pw-tile"><div class="k">今日</div><div class="v">¥${todayCost.toFixed(2)}</div><div class="s">${today.toFixed(2)} kWh</div></div>
      <div class="hw-pw-tile"><div class="k">本月</div><div class="v">¥${monthCost.toFixed(2)}</div><div class="s">${monthKWh.toFixed(1)} kWh</div></div>
      <div class="hw-pw-tile"><div class="k">本月预估</div><div class="v">${estKWh ? '¥' + estCost.toFixed(2) : '—'}</div><div class="s">${estKWh ? estKWh.toFixed(1) + ' kWh' : '采样不足'}</div></div>
      <div class="hw-pw-tile"><div class="k">全年预估</div><div class="v">${yearKWh ? '¥' + yearCost.toFixed(2) : '—'}</div><div class="s">${yearKWh ? yearKWh.toFixed(0) + ' kWh' : '暂无数据'}</div></div>
    </div>
  </div>`;
}

function hwPowerChart(d) {
  const hw = hwState();
  const pts = hw.power.points || [];
  const ranges = [['today', '今日'], ['yesterday', '昨日'], ['7d', '近 7 天'], ['30d', '近 30 天']];
  const hourly = hw.power.range === 'today' || hw.power.range === 'yesterday';
  const ws = pts.map((p) => (hourly ? hwNum(p.kwh) * 1000 : hwNum(p.kwh) / 24 * 1000));
  const peak = Math.max(0, ...ws);
  const maxW = Math.max(50, Math.ceil(peak * 1.25 / 10) * 10);
  const W = 640, H = 220, top = 10, bottom = H - 22;
  const xy = ws.map((v, i) => ({
    x: ws.length <= 1 ? (W - 10) / 2 : (i / (ws.length - 1)) * (W - 10),
    y: bottom - Math.min(v, maxW) / maxW * (bottom - top),
  }));
  const line = xy.map((p, i) => (i ? 'L' : 'M') + p.x.toFixed(1) + ' ' + p.y.toFixed(1)).join(' ');
  const area = line ? line + ` L${xy[xy.length - 1].x.toFixed(1)} ${bottom} L${xy[0].x.toFixed(1)} ${bottom} Z` : '';
  const avgY = bottom - Math.min(hwNum(d.avg_w), maxW) / maxW * (bottom - top);
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => ({ v: Math.round(maxW * f), y: bottom - f * (bottom - top) }));
  const step = pts.length <= 8 ? 1 : Math.ceil(pts.length / 7);
  const xLabels = [];
  for (let i = 0; i < pts.length; i += step) {
    xLabels.push({ text: pts[i].label, left: (xy[i] ? xy[i].x / W * 100 : 0) });
  }
  const withData = pts.filter((p) => hwNum(p.kwh) > 0).length;
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div>
        <div class="hw-sec-title">${ico('trend', 15)}功耗趋势</div>
        <div class="hw-sec-sub">每 5 分钟采一个点，按${hourly ? '小时' : '天'}聚合</div>
      </div>
      <div class="hw-pw-legend-r">
        <span class="hw-lg"><i class="dot blue"></i>功耗（W）</span>
        <span class="hw-lg"><i class="dash"></i>平均 ${d.avg_w ? Math.round(d.avg_w) : '—'}W</span>
      </div>
    </div>
    <div class="hw-pw-tabs">
      ${ranges.map(([k, n]) => `<button class="hw-pw-tab ${hw.power.range === k ? 'active' : ''}" data-act="hw-pw-range" data-range="${k}">${n}</button>`).join('')}
    </div>
    ${pts.length ? `<div class="hw-pw-chart-wrap">
      <div class="hw-pw-plot">
        <div class="hw-pw-yaxis">${ticks.map((t) => `<span style="top:${(t.y / H * 100).toFixed(1)}%">${t.v}</span>`).join('')}</div>
        <svg class="hw-pw-chart" viewBox="0 0 640 220" preserveAspectRatio="none">
          ${ticks.map((t) => `<line x1="0" y1="${t.y}" x2="630" y2="${t.y}" stroke="#eef0f4" stroke-width="1" vector-effect="non-scaling-stroke"/>`).join('')}
          ${area ? `<path d="${area}" fill="#eaf0fd" opacity=".7"></path>` : ''}
          ${line ? `<path d="${line}" fill="none" stroke="#2563eb" stroke-width="1.8" vector-effect="non-scaling-stroke"></path>` : ''}
          ${d.avg_w ? `<line x1="0" x2="630" y1="${avgY}" y2="${avgY}" stroke="#d2d7e1" stroke-width="1" stroke-dasharray="4 4" vector-effect="non-scaling-stroke"/>` : ''}
          ${xy.map((p) => `<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="2.5" fill="#2563eb"></circle>`).join('')}
        </svg>
        <div class="hw-pw-xaxis">${xLabels.map((l) => `<span style="left:${l.left.toFixed(1)}%">${esc(l.text)}</span>`).join('')}</div>
      </div>
    </div>` : '<div class="empty">暂无该周期数据（采样积累后自动出现）</div>'}
    ${pts.length && withData < pts.length ? `<div class="hw-pw-note-l">该区间仅 ${withData} / ${pts.length} ${hourly ? '个小时' : '天'}有用电记录，其余为 0 是采样尚未覆盖，不是数据异常。</div>` : ''}
  </div>`;
}

function hwPowerRef(d) {
  const now = Math.round(hwNum(d.current_w));
  const price = hwNum(d.avg_price) || hwNum(d.price_per_kwh);
  const perDay = now * 24 / 1000 * price;
  const diskW = hwNum(d.disk_w);
  return `<div class="hw-sec">
    <div class="hw-sec-head"><div><div class="hw-sec-title">${hwIcon('coin', 15)}电费参考</div>
      <div class="hw-sec-sub">${d.tou_on ? '按峰谷加权平均计价' : d.tier_on ? '按阶梯电价计算' : `按 ¥${hwNum(d.price_per_kwh).toFixed(1)} / 度计算`}</div></div></div>
    <div class="hw-pw-facts">
      <div class="hw-pw-fact"><span>按当前功率每天</span><b>¥${perDay.toFixed(2)}</b></div>
      <div class="hw-pw-fact-note">${now}W × 24h × ¥${price.toFixed(2)} / 度（若全天功耗都不变）</div>
      <div class="hw-pw-fact"><span>硬盘每小时</span><b>${diskW ? '¥' + (diskW / 1000 * price).toFixed(4) : '—'}</b></div>
      <div class="hw-pw-fact-note">${diskW ? `按硬盘功耗 ${Math.round(diskW)}W、${price.toFixed(2)} 元/度折算，硬盘每多 1W 一年约 ¥${(8.76 * price).toFixed(2)}` : '未取到磁盘信息，暂无法折算'}</div>
    </div>
  </div>`;
}

function hwPriceModal(d) {
  const hw = hwState();
  if (!hw.power.priceOpen) return '';
  const dr = hw.power.draft || (hw.power.draft = {
    price: hwNum(d.price_per_kwh) || 0.6,
    tier_on: !!d.tier_on,
    tou_on: !!d.tou_on,
    tiers: JSON.parse(JSON.stringify(d.tiers || [])),
    ranges: JSON.parse(JSON.stringify(d.ranges || [])),
  });
  const mode = dr.tou_on ? 'tou' : dr.tier_on ? 'tier' : 'flat';
  return `<div class="hw-mask" data-act="hw-price-mask">
    <div class="hw-modal" data-act="hw-modal-inner">
      <div class="hw-modal-head">
        <span class="hw-modal-title">${ico('settings', 15)}电价设置</span>
        <button class="hw-modal-x" data-act="hw-price-close">×</button>
      </div>
      <div class="hw-modal-body">
        <div class="hw-seg">
          <span class="${mode === 'flat' ? 'on' : ''}" data-act="hw-price-mode" data-mode="flat">统一单价</span>
          <span class="${mode === 'tier' ? 'on' : ''}" data-act="hw-price-mode" data-mode="tier">阶梯电价</span>
          <span class="${mode === 'tou' ? 'on' : ''}" data-act="hw-price-mode" data-mode="tou">峰谷电价</span>
        </div>
        ${mode !== 'tou' ? `<div class="hw-modal-sec">
          <label class="hw-modal-label">电价（元 / kWh）</label>
          <input class="hw-input" type="number" step="0.01" min="0.1" max="5" data-act="hw-price-price" value="${dr.price}">
          <p class="hw-modal-note">${mode === 'tier' ? '阶梯模式下这个值只作兜底，实际电费按下方档位分段累计。' : '居民第一档电价多在 0.5 元左右，商业用电更高。'}</p>
        </div>` : ''}
        ${mode === 'tier' ? `<div class="hw-modal-sec">
          <label class="hw-modal-label">分档（按每月用电量，超出档位部分进下一档）</label>
          ${dr.tiers.map((t, i) => `<div class="hw-tier">
            <span class="hw-tier-no">第 ${i + 1} 档</span>
            <span class="hw-tier-range">${i === 0 ? '0 –' : (hwNum(dr.tiers[i - 1].up_to) + 1) + ' –'}</span>
            <input class="hw-tier-up" type="number" step="10" min="0" data-act="hw-tier-up" data-i="${i}" value="${t.up_to}" placeholder="${i === dr.tiers.length - 1 ? '不限' : ''}">
            <span class="hw-tier-unit">kWh</span>
            <input class="hw-tier-price" type="number" step="0.01" min="0.01" data-act="hw-tier-price" data-i="${i}" value="${t.price}">
            <span class="hw-tier-unit">元/度</span>
          </div>`).join('')}
          <p class="hw-modal-note">最后一档填 0 表示不限量。默认值取自居民阶梯电价典型三档，按电费单改即可。</p>
        </div>` : ''}
        ${mode === 'tou' ? `<div class="hw-modal-sec">
          <label class="hw-modal-label">分时时段（结束早于开始表示跨午夜，如 23:00 – 07:00）</label>
          ${dr.ranges.map((r, i) => `<div class="hw-tou-row">
            <select data-act="hw-tou-kind" data-i="${i}">
              <option value="valley" ${r.kind === 'valley' ? 'selected' : ''}>谷</option>
              <option value="flat" ${r.kind === 'flat' ? 'selected' : ''}>平</option>
              <option value="peak" ${r.kind === 'peak' ? 'selected' : ''}>峰</option>
            </select>
            <input type="time" data-act="hw-tou-start" data-i="${i}" value="${r.start}">
            <span>–</span>
            <input type="time" data-act="hw-tou-end" data-i="${i}" value="${r.end}">
            <input class="hw-tou-price" type="number" step="0.01" min="0.01" data-act="hw-tou-price" data-i="${i}" value="${r.price}">
            <i class="hw-tou-unit">元/度</i>
            <button class="hw-tou-del" data-act="hw-tou-del" data-i="${i}" ${dr.ranges.length <= 1 ? 'disabled' : ''}>×</button>
          </div>`).join('')}
          <p class="hw-modal-note">按时段计费，适合有峰谷电价的地区；未覆盖的时段按统一单价算。</p>
        </div>` : ''}
      </div>
      <div class="hw-modal-foot">
        <button class="btn btn-sm" data-act="hw-price-reset">恢复默认</button>
        <span style="flex:1"></span>
        <button class="btn btn-sm" data-act="hw-price-close">取消</button>
        <button class="btn btn-sm btn-primary" data-act="hw-price-save">保存</button>
      </div>
    </div>
  </div>`;
}

/* ---------------- 压力测试 ---------------- */

async function hwLoadStress(quiet) {
  const hw = hwState();
  try {
    const d = await api('/api/hardware/stress/status');
    hw.stress.data = (d && d.test) || null;
  } catch (e) { /* 忽略 */ }
  if (!quiet) {
    try {
      const h = await api('/api/hardware/stress/history');
      hw.stress.history = (h && h.tests) || [];
    } catch (e) { hw.stress.history = []; }
  }
  if (hw.tab === 'stress') hwRender();
}

function hwStressBody() {
  const hw = hwState();
  const st = hw.stress;
  const d = st.data;
  const running = !!(d && d.state === 'running');
  const paused = !!(d && d.paused);
  const done = !!(d && (d.state === 'done' || d.state === 'stopped'));
  return `
    ${running ? '<div class="hint hint-warn">测试期间 CPU 满载，可能会影响正在运行的服务（相册转码、下载、容器都会变慢）。</div>' : ''}
    ${!running && !done ? hwStressForm() : hwStressRun(d, running, paused)}
    ${st.history.length ? hwStressHistory(st.history) : ''}`;
}

function hwStressForm() {
  const st = hwState().stress;
  return `<div class="hw-sec">
    <div class="hw-sec-head"><div>
      <div class="hw-sec-title">${ico('bolt', 15)}CPU 压力测试</div>
      <div class="hw-sec-sub">用多线程满载跑一段时间，看散热能力和会不会降频。新机组装完建议跑 5 分钟验收。</div>
    </div></div>
    <div class="hw-st-row"><span>线程数</span>
      <span class="hw-st-ctl">
        <select data-act="hw-st-threads">${[1, 2, 4, 6, 8].map((n) => `<option value="${n}" ${Number(st.threads) === n ? 'selected' : ''}>${n}</option>`).join('')}</select>
        <span class="hw-sec-sub">建议不超过 CPU 核心数</span>
      </span>
    </div>
    <div class="hw-st-row"><span>时长</span>
      <span class="hw-st-ctl">
        <select data-act="hw-st-minutes">${[[1, '1 分钟'], [3, '3 分钟'], [5, '5 分钟'], [10, '10 分钟'], [30, '30 分钟']].map(([v, n]) => `<option value="${v}" ${Number(st.minutes) === v ? 'selected' : ''}>${n}</option>`).join('')}</select>
      </span>
    </div>
    <div class="hw-st-row"><span>温度上限</span>
      <span class="hw-st-ctl">
        <select data-act="hw-st-temp">${[[80, '80℃'], [90, '90℃'], [100, '100℃']].map(([v, n]) => `<option value="${v}" ${Number(st.tempLimit) === v ? 'selected' : ''}>${n}</option>`).join('')}</select>
        <span class="hw-sec-sub">超过自动停止，防止过热</span>
      </span>
    </div>
    <div class="hw-st-row"><button class="btn btn-primary" data-act="hw-st-start" ${st.busy ? 'disabled' : ''}>开始测试</button></div>
  </div>`;
}

function hwStressRun(d, running, paused) {
  const curve = (d && d.curve) || [];
  const totalMs = hwNum(d && d.total_ms) || 300000;
  const elapsed = hwNum(d && d.elapsed_ms);
  const pct = totalMs ? Math.min(100, Math.round(elapsed / totalMs * 1000) / 10) : 0;
  const limit = hwNum(d && d.temp_limit) || 90;
  const curTemp = hwNum(d && d.cur_temp) || hwNum(d && d.max_temp);
  const peak = hwNum(d && d.max_temp);
  const mhz = hwNum(d && d.cur_freq);
  const curCPU = hwNum(d && d.cur_cpu);
  const W = 640, H = 150, PAD = 14;
  const seq = (key) => curve.map((p) => hwNum(p[key]));
  const pathOf = (vals) => {
    if (vals.length < 2) return '';
    const mx = Math.max(...vals), mn = Math.min(...vals);
    const flat = mx - mn < 1;
    const span = flat ? 1 : mx - mn;
    return vals.map((v, i) => {
      const x = PAD + i * (W - PAD * 2) / (vals.length - 1);
      const y = flat ? H / 2 - 6 : H - PAD - (v - mn) / span * (H - PAD * 2);
      return (i ? 'L' : 'M') + x.toFixed(1) + ' ' + y.toFixed(1);
    }).join(' ');
  };
  const tempPath = pathOf(seq('temp'));
  const mhzPath = pathOf(seq('freq'));
  const cpuPath = pathOf(seq('cpu'));
  const stateText = running && !paused ? `正在压 ${d.workers} 个线程 —— CPU 一直满载`
    : running && paused ? '已暂停，CPU 已经释放'
      : d.throttled ? '测试结束 · 检测到降频'
        : d.state === 'stopped' ? '已手动停止（这是上次的结果）'
          : d.state === 'error' ? '测试异常中止' : '测试完成';
  return `<div class="hw-sec">
    <div class="hw-str-bar ${running && !paused ? 'run' : paused ? 'paused' : 'fin'}">
      <span class="hw-str-dot"></span>
      <div class="hw-str-tx">
        <b>${stateText}</b>
        <span>已跑 ${hwDur(elapsed)} / ${hwDur(totalMs)}${running ? ` · 超过 ${limit}℃ 自动停` : ' · 点右边可以再跑一次'}</span>
      </div>
      <div class="hw-str-acts">
        ${running && !paused ? '<button class="btn btn-sm" data-act="hw-st-pause">暂停</button>' : ''}
        ${running && paused ? '<button class="btn btn-sm btn-primary" data-act="hw-st-resume">继续</button>' : ''}
        ${running ? '<button class="btn btn-sm" data-act="hw-st-stop">停止</button>' : ''}
        ${!running ? '<button class="btn btn-sm btn-primary" data-act="hw-st-reset">开始新测试</button>' : ''}
      </div>
    </div>
    <div class="hw-st-nums">
      <div class="hw-st-n"><span>CPU 使用率</span><b>${Math.round(curCPU)}<em>%</em></b><div class="hw-st-mini"><i style="width:${Math.min(curCPU, 100)}%"></i></div></div>
      <div class="hw-st-n"><span>当前温度</span><b class="${curTemp >= limit ? 'hot' : ''}">${Math.round(curTemp)}<em>℃</em></b><div class="hw-st-mini temp"><i style="width:${Math.min(curTemp / limit * 100, 100)}%"></i></div></div>
      <div class="hw-st-n"><span>当前频率</span><b>${Math.round(mhz)}<em>MHz</em></b><div class="hw-st-mini freq"><i style="width:${mhz ? Math.min(mhz / 4000 * 100, 100) : 0}%"></i></div></div>
      <div class="hw-st-n"><span>峰值温度</span><b>${Math.round(peak)}<em>℃</em></b><div class="hw-st-mini peak"><i style="width:${Math.min(peak / limit * 100, 100)}%"></i></div></div>
    </div>
    <div class="hw-bar" style="margin-top:14px"><i class="${curTemp >= limit ? 'bad' : ''}" style="width:${pct}%"></i></div>
    <div class="hw-sec-sub" style="margin-top:4px">进度 ${pct}%</div>
    ${curve.length >= 2 ? `<div class="hw-chart hw-st-chart">
      <svg viewBox="0 0 640 150" preserveAspectRatio="none">
        ${cpuPath ? `<path d="${cpuPath}" fill="none" stroke="#2563eb" stroke-width="1.6" vector-effect="non-scaling-stroke"></path>` : ''}
        ${tempPath ? `<path d="${tempPath}" fill="none" stroke="${curTemp >= limit ? '#a83030' : '#d94a4a'}" stroke-width="1.6" vector-effect="non-scaling-stroke"></path>` : ''}
        ${mhzPath ? `<path d="${mhzPath}" fill="none" stroke="#6f5ce8" stroke-width="1.4" stroke-dasharray="4 3" vector-effect="non-scaling-stroke"></path>` : ''}
      </svg>
    </div>
    <div class="hw-legend">
      ${cpuPath ? `<span class="hw-lg"><i class="dot blue"></i>CPU 满载</span>` : ''}
      ${tempPath ? `<span class="hw-lg"><i class="dot red"></i>温度 ${Math.round(curTemp)}℃（峰值 ${Math.round(peak)}℃）</span>` : ''}
      ${mhzPath ? `<span class="hw-lg"><i class="dot purple"></i>频率 ${Math.round(mhz)} MHz（最低 ${Math.round(hwNum(d.min_freq))}）</span>` : ''}
    </div>` : ''}
    ${!running ? `<div class="hw-st-result ${d.throttled ? 'bad' : ''}">
      <div class="hw-st-result-t">${d.throttled ? '⚠ 有降频' : '✓ 通过'} · 用时 ${hwDur(elapsed)} · 最高 ${Math.round(peak)}℃${d.min_freq ? ` · 最低频率 ${Math.round(d.min_freq)} MHz` : ''}</div>
      <div class="hw-sec-sub">${d.throttled ? `检测到降频：频率从 ${Math.round(hwNum(d.max_freq))} MHz 降到 ${Math.round(hwNum(d.min_freq))} MHz。说明散热压不住满载，建议检查风扇和风道。` : peak ? `满载情况下最高 ${Math.round(peak)}℃，没有明显降频，散热过关。` : '本次没有采到温度数据，测试环境可能没有温度传感器。'}</div>
    </div>` : ''}
  </div>`;
}

function hwStressHistory(list) {
  return `<div class="hw-sec">
    <div class="hw-sec-head"><div><div class="hw-sec-title">最近 ${list.length} 次</div></div></div>
    <div class="hw-runs">${list.map((r) => `
      <div class="hw-run">
        <span class="hw-run-at">${esc(String(r.started_at || '').slice(5, 16))}</span>
        <span>${Math.round(hwNum(r.total_ms) / 60000)} 分钟 · ${r.workers} 线程</span>
        <span>最高 ${Math.round(hwNum(r.max_temp))}℃</span>
        <span class="hw-run-flag ${r.throttled ? 'bad' : 'ok'}">${r.throttled ? '降频' : '通过'}</span>
      </div>`).join('')}</div>
  </div>`;
}

function hwDur(ms) {
  const s = Math.max(0, Math.round(hwNum(ms) / 1000));
  const m = Math.floor(s / 60);
  return m ? `${m} 分 ${s % 60} 秒` : `${s} 秒`;
}

/* ---------------- USB ---------------- */

async function hwLoadUsb() {
  const hw = hwState();
  hw.usb.loading = true;
  try {
    const d = await api('/api/hardware/usb');
    hw.usb.list = (d && d.devices) || [];
    hw.usb.err = '';
    try {
      hw.usb.verify = await api('/api/hardware/usb/verify/status');
    } catch (e) { hw.usb.verify = null; }
  } catch (e) {
    hw.usb.err = '读取 USB 设备失败：' + e.message;
  } finally {
    hw.usb.loading = false;
  }
  if (hw.tab === 'usb') hwRender();
}

function hwUsbBody() {
  const hw = hwState();
  const list = hw.usb.list || [];
  const v = hw.usb.verify;
  return `<div class="hw-sec">
    <div class="hw-sec-head">
      <div><div class="hw-sec-title">${hwIcon('usb', 15)}USB 设备</div>
      <div class="hw-sec-sub">插着的 U 盘、硬盘盒、键鼠都会列在这里</div></div>
      <span class="tag tag-plain">${list.length} 个</span>
    </div>
    ${hw.usb.err ? `<div class="empty">${esc(hw.usb.err)}</div>`
    : !list.length ? '<div class="empty">没有检测到 USB 设备</div>'
      : `<div class="hw-usb">${list.map((u) => `
        <div class="hw-usb-row">
          <span class="hw-usb-bus">Bus ${esc(u.bus || '—')} Device ${esc(u.device || '—')}</span>
          <span class="hw-usb-id">${esc(u.vid_pid || '')}</span>
          <span class="hw-usb-name">${esc(u.name || '未知设备')}</span>
          <span class="hw-usb-dev mono">${esc(u.block_dev || '—')}</span>
          <span class="hw-usb-size">${u.size_bytes ? fmtBytes(u.size_bytes) : '—'}</span>
          <span class="hw-usb-speed">${hwSpeed(u.speed_mbps)}</span>
          ${u.block_dev ? `<button class="sf-act" data-act="hw-usb-verify" data-dev="${esc(u.block_dev)}">检测容量</button>` : ''}
        </div>`).join('')}</div>`}
  </div>
  ${v && v.state && v.state !== 'idle' ? `<div class="hw-sec">
    <div class="hw-sec-head"><div><div class="hw-sec-title">检测容量（扩容盘验证）</div>
      <div class="hw-sec-sub">U 盘市场上有用扩容盘冒充大容量的（标称 64G 实际 8G）。这里会往盘里写一个临时文件（最大 512MB），完成后自动删除。</div></div>
      ${v.state === 'running' ? '<button class="sf-act" data-act="hw-usb-cancel">取消</button>' : ''}</div>
    ${v.state === 'running' ? `<div class="hw-bar"><i style="width:${v.total_mb ? Math.round(v.written_mb / v.total_mb * 100) : 0}%"></i></div>
      <div class="hw-sec-sub" style="margin-top:6px">已写 ${v.written_mb || 0} MB / ${v.total_mb || 512} MB</div>` : ''}
    ${v.state === 'done' || v.state === 'error' ? `<div class="hw-st-result ${v.ok ? '' : 'bad'}">
      <div class="hw-st-result-t">${v.ok ? '✓ ' + esc(v.message || '写入全部校验通过，容量正常') : '⚠ ' + esc(v.message || v.error || '检测失败')}</div>
    </div>` : ''}
  </div>` : ''}`;
}

/* ---------------- 系统日志 ---------------- */

async function hwLoadKlog() {
  const hw = hwState();
  hw.klog.loading = true;
  try {
    const d = await api('/api/hardware/klog?days=' + hw.klog.days + '&limit=200');
    hw.klog.entries = (d && d.entries) || [];
  } catch (e) {
    hw.klog.entries = [];
  } finally {
    hw.klog.loading = false;
  }
  if (hw.tab === 'kernel') hwRender();
}

const HW_CATS = [['disk', '硬盘'], ['memory', '内存'], ['network', '网络'], ['usb', 'USB'], ['fs', '文件系统'], ['other', '其它']];

function hwKlogBody() {
  const hw = hwState();
  const k = hw.klog;
  const entries = k.entries || [];
  const counts = HW_CATS.map(([key, name]) => ({ key, name, n: entries.filter((e) => (e.category || 'other') === key).length }));
  const shown = k.filter ? entries.filter((e) => (e.category || 'other') === k.filter) : entries;
  return `<div class="hw-sec hw-ksec">
    <div class="hw-kbar">
      <div class="hw-kcats">
        <span class="hw-kcat ${!k.filter ? 'on' : ''}" data-act="hw-kcat" data-cat="">全部 <b>${entries.length}</b></span>
        ${counts.map((c) => `<span class="hw-kcat ${k.filter === c.key ? 'on' : ''} ${c.n ? '' : 'zero'}" data-act="hw-kcat" data-cat="${c.key}">${c.name} <b>${c.n}</b></span>`).join('')}
      </div>
      <span class="hw-kmeta">最近 ${k.days} 天 · ${entries.length} 条</span>
    </div>
    <div class="hw-kintro">只列需要留意的消息，同类问题合并计数；每条下面那句人话就是它的意思，拿不准时点「原文」看内核原句。</div>
    ${shown.length ? `<div class="hw-log">${shown.map((e, i) => `
      <div class="hw-log-row is-${esc(e.level || 'warn')}">
        <span class="hw-log-bar"></span>
        <div class="hw-log-main">
          <div class="hw-log-top">
            <span class="hw-log-title">${esc(e.title || '内核消息')}</span>
            ${e.count > 1 ? `<span class="hw-log-n">同类 ${e.count} 次</span>` : ''}
            <span class="hw-log-sp"></span>
            ${e.raw ? `<button class="hw-log-more" data-act="hw-kraw" data-i="${i}">${k.open[i] ? '收起原文' : '原文'}</button>` : ''}
            <span class="hw-log-at">${esc(e.at || '')}</span>
          </div>
          <div class="hw-log-body">${esc(e.detail || '')}</div>
          ${k.open[i] && e.raw ? `<pre class="hw-log-raw">${esc(e.raw)}</pre>` : ''}
        </div>
      </div>`).join('')}</div>` : `<div class="empty">${entries.length ? '这个分类下没有记录' : '最近这些天内核没有报错'}</div>`}
  </div>
  <div class="hw-sec">
    <div class="hw-sec-head"><div><div class="hw-sec-title">${ico('search', 15)}按服务查日志</div>
      <div class="hw-sec-sub">内核日志只记驱动与硬件；要看某个服务的报错，用这里</div></div></div>
    <div class="hw-jform">
      <label><span>服务单元</span><input data-act="hw-jf" data-k="unit" placeholder="如 nginx、smbd，留空查全部" value="${esc(hw.journal.unit)}"></label>
      <label><span>级别</span><select data-act="hw-jf" data-k="level">
        ${[['err', '错误及以上'], ['warn', '警告及以上'], ['info', '全部级别']].map(([v, n]) => `<option value="${v}" ${hw.journal.level === v ? 'selected' : ''}>${n}</option>`).join('')}
      </select></label>
      <label><span>时间范围</span><select data-act="hw-jf" data-k="since">
        ${[['-1 hour', '最近 1 小时'], ['-24 hours', '最近 24 小时'], ['-7 days', '最近 7 天'], ['-30 days', '最近 30 天']].map(([v, n]) => `<option value="${v}" ${hw.journal.since === v ? 'selected' : ''}>${n}</option>`).join('')}
      </select></label>
      <label><span>关键字</span><input data-act="hw-jf" data-k="keyword" placeholder="可选，例如 timeout" value="${esc(hw.journal.keyword)}"></label>
      <label><span>最多行数</span><input type="number" min="10" max="500" data-act="hw-jf" data-k="limit" value="${hw.journal.limit}"></label>
      <button class="btn btn-primary" data-act="hw-jrun" ${hw.journal.busy ? 'disabled' : ''}>开始检查</button>
    </div>
    ${hw.journal.ran ? (hw.journal.lines.length
    ? `<pre class="hw-jout">${esc(hw.journal.lines.join('\n'))}</pre>`
    : '<div class="empty">这个条件下没有日志</div>') : '<div class="hw-sec-sub hw-hint">只读 journal 日志，不做任何修改。</div>'}
  </div>`;
}

/* ---------------- 交互 ---------------- */

async function hwSwitchTab(tab) {
  const hw = hwState();
  hw.tab = tab;
  history.replaceState(null, '', '#/hardware?tab=' + tab);
  hwRender();
  if (tab === 'power') await hwLoadPower();
  if (tab === 'stress') await hwLoadStress();
  if (tab === 'usb') await hwLoadUsb();
  if (tab === 'kernel') await hwLoadKlog();
}

document.addEventListener('click', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  if (!String(act).startsWith('hw-')) return;
  const hw = hwState();

  if (act === 'hw-tab') { await hwSwitchTab(el.dataset.tab); return; }
  if (act === 'hw-refresh') { await hwLoad(true); if (hw.tab === 'power') await hwLoadPower(); toast('已刷新'); return; }
  if (act === 'hw-range') { await hwLoadTrend(el.dataset.range); return; }

  if (act === 'hw-pw-range') {
    hw.power.range = el.dataset.range;
    await hwLoadPower();
    return;
  }
  if (act === 'hw-price') {
    hw.power.priceOpen = true;
    hw.power.draft = null;
    hwRender();
    return;
  }
  if (act === 'hw-price-close') { hw.power.priceOpen = false; hwRender(); return; }
  if (act === 'hw-price-mask') {
    if (e.target === el) { hw.power.priceOpen = false; hwRender(); }
    return;
  }
  if (act === 'hw-modal-inner') { e.stopPropagation(); return; }
  if (act === 'hw-price-mode') {
    const m = el.dataset.mode;
    hw.power.draft.tou_on = m === 'tou';
    hw.power.draft.tier_on = m === 'tier';
    hwRender();
    return;
  }
  if (act === 'hw-tou-del') {
    const i = Number(el.dataset.i);
    if (hw.power.draft.ranges.length > 1) hw.power.draft.ranges.splice(i, 1);
    hwRender();
    return;
  }
  if (act === 'hw-price-reset') {
    hw.power.draft = { price: 0.6, tier_on: false, tou_on: false, tiers: [{ up_to: 180, price: 0.5 }, { up_to: 400, price: 0.55 }, { up_to: 0, price: 0.8 }], ranges: [{ start: '08:00', end: '11:00', price: 1, kind: 'peak' }, { start: '11:00', end: '18:00', price: 0.55, kind: 'flat' }, { start: '18:00', end: '21:00', price: 1, kind: 'peak' }, { start: '23:00', end: '07:00', price: 0.3, kind: 'valley' }] };
    hwRender();
    return;
  }
  if (act === 'hw-price-save') {
    try {
      const d = await api('/api/hardware/power/price', { method: 'POST', body: JSON.stringify(hw.power.draft) });
      hw.power.data = d;
      hw.power.priceOpen = false;
      hw.power.draft = null;
      await hwLoadPower();
      toast('电价已保存');
    } catch (err) { toast('保存失败：' + err.message); }
    return;
  }

  if (act === 'hw-st-start') {
    hw.stress.busy = true;
    try {
      await api('/api/hardware/stress/start', { method: 'POST', body: JSON.stringify({ workers: Number(hw.stress.threads), duration: Number(hw.stress.minutes) * 60, temp_limit: Number(hw.stress.tempLimit) }) });
      await hwLoadStress();
      toast('开始压测：' + hw.stress.threads + ' 个线程满载，CPU 会一直忙');
    } catch (err) { toast('启动压测失败：' + err.message); }
    hw.stress.busy = false;
    return;
  }
  if (act === 'hw-st-stop') { await api('/api/hardware/stress/stop', { method: 'POST', body: '{}' }); await hwLoadStress(); return; }
  if (act === 'hw-st-pause') { await api('/api/hardware/stress/pause', { method: 'POST', body: JSON.stringify({ paused: true }) }); await hwLoadStress(true); return; }
  if (act === 'hw-st-resume') { await api('/api/hardware/stress/pause', { method: 'POST', body: JSON.stringify({ paused: false }) }); await hwLoadStress(true); return; }
  if (act === 'hw-st-reset') { hw.stress.data = null; hwRender(); return; }

  if (act === 'hw-usb-verify') {
    const dev = el.dataset.dev;
    if (!confirm('会往这个 U 盘写入一个临时文件（最大 512MB），完成后自动删除。检测期间请不要拔盘。继续？')) return;
    try {
      hw.usb.verify = await api('/api/hardware/usb/verify', { method: 'POST', body: JSON.stringify({ dev }) });
      hwRender();
      hwPollUsbVerify();
    } catch (err) { toast('启动检测失败：' + err.message); }
    return;
  }
  if (act === 'hw-usb-cancel') {
    try { await api('/api/hardware/usb/verify/stop', { method: 'POST', body: '{}' }); } catch (err) { /* 忽略 */ }
    return;
  }

  if (act === 'hw-kcat') { hw.klog.filter = el.dataset.cat; hw.klog.open = {}; hwRender(); return; }
  if (act === 'hw-kraw') {
    const i = el.dataset.i;
    hw.klog.open[i] = !hw.klog.open[i];
    hwRender();
    return;
  }
  if (act === 'hw-jrun') {
    hw.journal.busy = true;
    hwRender();
    try {
      const d = await api('/api/hardware/journal', {
        method: 'POST',
        body: JSON.stringify({ unit: hw.journal.unit, level: hw.journal.level, since: hw.journal.since, keyword: hw.journal.keyword, limit: Number(hw.journal.limit) || 200 }),
      });
      hw.journal.lines = (d && d.lines) || [];
    } catch (err) {
      hw.journal.lines = ['查询失败：' + err.message];
    }
    hw.journal.busy = false;
    hw.journal.ran = true;
    hwRender();
    return;
  }
});

document.addEventListener('change', async (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act;
  const hw = hwState();
  if (act === 'hw-st-threads') { hw.stress.threads = Number(el.value); return; }
  if (act === 'hw-st-minutes') { hw.stress.minutes = Number(el.value); return; }
  if (act === 'hw-st-temp') { hw.stress.tempLimit = Number(el.value); return; }
  if (act === 'hw-jf') {
    const k = el.dataset.k;
    hw.journal[k] = k === 'limit' ? Number(el.value) : el.value;
    return;
  }
  if (!hw.power.draft) return;
  if (act === 'hw-tou-kind' || act === 'hw-tou-start' || act === 'hw-tou-end' || act === 'hw-tou-price') {
    const i = Number(el.dataset.i);
    const key = act === 'hw-tou-kind' ? 'kind' : act === 'hw-tou-start' ? 'start' : act === 'hw-tou-end' ? 'end' : 'price';
    hw.power.draft.ranges[i][key] = key === 'price' ? Number(el.value) : el.value;
    return;
  }
  if (act === 'hw-tier-up' || act === 'hw-tier-price') {
    const i = Number(el.dataset.i);
    hw.power.draft.tiers[i][act === 'hw-tier-up' ? 'up_to' : 'price'] = Number(el.value);
  }
});

document.addEventListener('input', (e) => {
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const hw = hwState();
  if (el.dataset.act === 'hw-jf') {
    const k = el.dataset.k;
    hw.journal[k] = k === 'limit' ? Number(el.value) : el.value;
    return;
  }
  if (!hw.power.draft) return;
  if (el.dataset.act === 'hw-price-price') {
    hw.power.draft.price = Number(el.value) || 0.6;
  }
});

async function hwPollUsbVerify() {
  for (let i = 0; i < 600; i++) {
    await new Promise((r) => setTimeout(r, 1500));
    const hw = hwState();
    if (S.page !== 'hardware' || hw.tab !== 'usb') return;
    try {
      hw.usb.verify = await api('/api/hardware/usb/verify/status');
    } catch (e) { return; }
    hwRender();
    if (!hw.usb.verify || hw.usb.verify.state !== 'running') {
      try { hw.usb.list = (await api('/api/hardware/usb')).devices || []; } catch (e) { /* 忽略 */ }
      hwRender();
      return;
    }
  }
}

// 实时读数：只改 CPU 卡片上的使用率 / 温度 / 频率，避免整页重绘打断滚动
function hwPaintLiveOnly() {
  const hw = hwState();
  if (!hw.live || hw.tab !== 'overview' || S.page !== 'hardware') return;
  const d = hw.data;
  if (!d) return;
  const rings = document.getElementById('hwRings');
  if (rings) {
    const u = Math.round(hw.live.cpu_usage * 10) / 10;
    rings.innerHTML = hwRingsHtml(u, hwNum(hw.live.temp));
  }
  const ghz = document.getElementById('hwCpuGhz');
  if (ghz && hw.live.mhz) ghz.textContent = (hw.live.mhz / 1000).toFixed(2);
}

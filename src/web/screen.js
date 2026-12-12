/* 监控大盘（独立大屏）
   对齐牛管家同款信息密度：
     顶栏（品牌 + 内联指标 + 时钟 + 实时态）
     6 张带迷你曲线的指标卡
     第二排：连接来源 / 全球访问地图 / 动态流
     第三排：系统状态总览（双环）/ 排行 Top5 / 硬盘状态 / 存储空间 + 安全告警
   数据来自 /api/screen（本机 /proc、/sys、docker），5 秒一刷，1 秒走时钟，离开页面即停。 */

const BS_LAND_HEX = [
  "00000000000fe00ffc0000000000000000000000",
  "0000000002ffdfffffc000000000002000000000",
  "0000000063bc7ffffe0007800000003400000000",
  "0000003004f8ffffff0001000000000600000000",
  "0000000395f003fffe000000006001ffc0076000",
  "0000007896fc01fffc00000000800ffffd800000",
  "8020004fc6ff007ffc00000800837ffffffff401",
  "01fffff763b3c07ff00000ff001b7fffffffffef",
  "e1fffffffff0f0ff800003ffc7ff7fffffffffff",
  "23ffffffffa7c07c03c0079fbfffffffffffffff",
  "01ffffffff00e07800001f3fffffffffffffffff",
  "01fffffffc07803800003f3ffffffffffffff978",
  "00f03ffffc0790000000373ffffffffffffe1100",
  "005007ffff03f80000060e7ffffffffffffc0780",
  "010003ffffe7fc000002007ffffffffffff00700",
  "000001fffff7fe00000b3fffffffffffffff0600",
  "000001fffffffc0000037ffffffffffffffd0000",
  "000000ffffffe3000001fffffffffffffffd0000",
  "0000007fffff60000001fffffffffffffffd0000",
  "0000007fffffd0000001f9f9fffffffffff80000",
  "0000007fffff8000000f84f03ffffffffff30000",
  "0000007fffff0000000f0377ffffffffffc20000",
  "0000007ffffe0000000f014ffffffffff0820000",
  "0000003ffffc0000000e0a0ffffffffffcc60000",
  "0000003ffffc00000007f812fffffffff89c0000",
  "0000000ffff80000000ff800fffffffffc200000",
  "0000000bfff00000000fff7ffffffffffc000000",
  "00000007fc100000001ffffdf9fffffffc000000",
  "00000005f8100000003ffffefcfffffff8000000",
  "00000002f8000000007ffffe7e83fffff8000000",
  "0000000078100000007fffff7fc1fffff4000000",
  "000000007884000000ffffffffc1fe7f00000000",
  "0000000039808000007fffffbfc0fc3e80000000",
  "000000001f800000007fffff9f00783f04000000",
  "0000000001e0000000ffffffdc00701f04000000",
  "0000000000600000007ffffff000700780000000",
  "000000000021c000007fffffe600200303000000",
  "00000000000bf800003ffffffc00200000000000",
  "000000000007fc00001ffffffc00100801000000",
  "000000000003ff8000093ffff800002418000000",
  "000000000007ff8000000ffff800001430000000",
  "000000000007ffc000000ffff000000cf9000000",
  "00000000000fffc000000fffe000000476300000",
  "00000000000ffffc00000fffc0000006705e0000",
  "00000000000fffff000007ff8000000206079000",
  "00000000000fffff800003ffc0000001c0038000",
  "000000000007ffff000003ffc000000001014100",
  "000000000007ffff000003ffc000000000000000",
  "000000000003fffe000003ffc000000000390000",
  "000000000003fffe000007ffc400000000f18000",
  "000000000000fffe000007ff8c00000003fd8000",
  "0000000000007ffc000003ff0c00000003ff8000",
  "0000000000007ffc000003ff0c0000000fffc040",
  "0000000000007ff8000003ff180000001fffe000",
  "0000000000007fe0000001fe080000001ffff000",
  "0000000000007fc0000001fe000000001ffff000",
  "000000000000ffc0000001fc000000001ffff000",
  "000000000000ff80000000f8000000001ffff000",
  "000000000000ff80000000f0000000001e0fe000",
  "000000000000fc0000000000000000000003e000",
  "000000000000fe0000000000000000000003e000",
  "000000000001f000000000000000000000000006",
  "000000000001f00000000000000000000000c008",
  "000000000000e000000000000000000000004008",
  "000000000001e000000000000000000000000030",
  "000000000001c000000000000000000000000000",
  "000000000003c000000000000000000000000000",
  "0000000000018000000000000000000000000000",
  "000000000001c000000000000000000000000000",
  "000000000000e000000000000000000000000000",
  "0000000000000000000000000000000000000000",
  "0000000000000000000000000000000000000000"
];

// 画布 / SVG 属性里写不了 CSS 变量，这里取实色；
// 取值与 style.css 中 .bs 的 --bs-cyan / --bs-blue / --bs-green / --bs-amber /
// --bs-red / --bs-violet 一致，改主题时两处需同步。
const BS = {
  cyan: '#4fd3f2', blue: '#5b8def', green: '#35d99b',
  amber: '#ffb84d', red: '#ff6b6b', violet: '#a78bfa',
  dim: 'rgb(126 158 190 / .55)',
};

function bsPct(v) { return Math.max(0, Math.min(100, Number(v) || 0)); }
function bsLevel(p) { return p >= 85 ? 'danger' : p >= 65 ? 'warn' : 'ok'; }
function bsLevelText(p) { return p >= 85 ? '告急' : p >= 65 ? '偏高' : '正常'; }
function bsLevelColor(p) { return p >= 85 ? BS.red : p >= 65 ? BS.amber : BS.green; }
function bsHm(t) {
  const d = new Date((Number(t) || 0) * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${p(d.getHours())}:${p(d.getMinutes())}`;
}
function bsAgo(t) {
  const s = Math.max(0, Math.floor(Date.now() / 1000 - (Number(t) || 0)));
  if (s < 60) return '刚刚';
  if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
  if (s < 86400) return Math.floor(s / 3600) + ' 小时前';
  return Math.floor(s / 86400) + ' 天前';
}
function bsBytes(v) { return fmtBytes(Number(v) || 0); }
function bsRate(v) { return fmtRate(Number(v) || 0); }
function bsPort(a) {
  const s = String(a || '');
  const i = s.lastIndexOf(':');
  return i >= 0 ? s.slice(i + 1) : '';
}
function bsIP(a) {
  const s = String(a || '');
  const i = s.lastIndexOf(':');
  return i >= 0 ? s.slice(0, i) : s;
}
function bsIsLan(ip) {
  const s = String(ip || '');
  return /^10\./.test(s) || /^192\.168\./.test(s) || /^172\.(1[6-9]|2\d|3[01])\./.test(s) || s === '127.0.0.1' || s === '::1' || s === '';
}
function bsInboundExt(ov) {
  const listen = new Set(((ov || {}).ports || []).map((p) => String(p.port)));
  return ((ov || {}).conns || []).filter((c) => listen.has(bsPort(c.local)) && !bsIsLan(bsIP(c.remote)));
}
function bsTrim(arr) {
  let i = 0;
  while (i < arr.length - 2 && !arr[i] && !arr[i + 1]) i++;
  return arr.slice(i);
}

/* 迷你曲线：canvas 手绘，面积渐变 + 折线，不画坐标轴 */
function bsSpark(cv, pts, color) {
  if (!cv) return;
  const dpr = window.devicePixelRatio || 1;
  const w = cv.clientWidth || 150;
  const h = cv.clientHeight || 34;
  if (cv.width !== Math.round(w * dpr) || cv.height !== Math.round(h * dpr)) {
    cv.width = Math.round(w * dpr);
    cv.height = Math.round(h * dpr);
  }
  const g = cv.getContext('2d');
  g.setTransform(dpr, 0, 0, dpr, 0, 0);
  g.clearRect(0, 0, w, h);
  let arr = (pts || []).map((v) => Number(v) || 0);
  if (arr.length < 2) {
    g.strokeStyle = 'rgba(120,160,200,.22)';
    g.setLineDash([3, 4]);
    g.beginPath();
    g.moveTo(0, h - 5);
    g.lineTo(w, h - 5);
    g.stroke();
    g.setLineDash([]);
    return;
  }
  const lo = Math.min.apply(null, arr);
  const hi = Math.max.apply(null, arr);
  const flat = hi - lo < 1e-6;
  const max = (flat ? hi * 1.12 + 1 : hi) * 1.12;
  if (flat) { arr = arr.map((v) => v * 0.92); }
  const X = (i) => (i / (arr.length - 1)) * w;
  const Y = (v) => h - 3 - (Math.min(v, max) / max) * (h - 7);
  let d = '';
  arr.forEach((v, i) => { d += (i ? 'L' : 'M') + X(i).toFixed(1) + ' ' + Y(v).toFixed(1); });
  const grad = g.createLinearGradient(0, 0, 0, h);
  grad.addColorStop(0, color + '4d');
  grad.addColorStop(1, color + '00');
  g.beginPath();
  g.moveTo(0, h);
  arr.forEach((v, i) => g.lineTo(X(i), Y(v)));
  g.lineTo(w, h);
  g.closePath();
  g.fillStyle = grad;
  g.fill();
  g.beginPath();
  g.moveTo(X(0), Y(arr[0]));
  for (let i = 1; i < arr.length; i++) g.lineTo(X(i), Y(arr[i]));
  g.strokeStyle = color;
  g.lineWidth = 1.6;
  g.lineJoin = 'round';
  g.stroke();
}

/* 双环用的环形进度 */
function bsRing(pct, color, label) {
  const p = bsPct(pct);
  const r = 23;
  const c = 2 * Math.PI * r;
  return `<div class="bs-ringwrap">
    <svg class="bs-ring" viewBox="0 0 64 64" aria-hidden="true">
      <circle cx="32" cy="32" r="${r}" fill="none" stroke="rgba(255,255,255,.07)" stroke-width="5"/>
      <circle cx="32" cy="32" r="${r}" fill="none" stroke="${color}" stroke-width="5" stroke-linecap="round"
        stroke-dasharray="${(c * p / 100).toFixed(1)} ${c.toFixed(1)}" transform="rotate(-90 32 32)"/>
      <text x="32" y="36.5" text-anchor="middle" class="bs-ring-t">${Math.round(p)}</text>
    </svg>
    <span class="bs-ring-l">${label}</span>
  </div>`;
}

/* 十格分段条（磁盘/网络速率） */
function bsSegs(v, max) {
  const n = Math.max(0, Math.min(10, Math.round(Math.log10(1 + (Number(v) || 0)) / Math.log10(1 + max) * 10)));
  let out = '';
  for (let i = 1; i <= 10; i++) out += `<i class="${i <= n ? 'on' : ''}"></i>`;
  return `<span class="bs-seg">${out}</span>`;
}

let bsLast = null;

/* ---------- 六张指标卡 ---------- */
const BS_KPIS = [
  { k: 'conns', label: '采样连接', unit: '个', color: BS.cyan },
  { k: 'ext', label: '外部访问', unit: '个', color: BS.violet },
  { k: 'rx', label: '实时流量', unit: '', color: BS.green },
  { k: 'health', label: '体检健康', unit: '分', color: BS.amber },
  { k: 'cpu', label: 'CPU 使用率', unit: '%', color: BS.blue },
  { k: 'mem', label: '内存使用率', unit: '%', color: BS.cyan },
];

function bsKpiShell() {
  return BS_KPIS.map((c, i) => `<div class="bs-kpi${i === 0 ? ' is-first' : ''}" data-k="${c.k}">
      <div class="bs-kpi-h"><span>${c.label}</span><i class="bs-chip" data-chip>—</i></div>
      <div class="bs-kpi-v"><b data-v>—</b><small data-u>${c.unit}</small></div>
      <canvas class="bs-spark" data-spark></canvas>
    </div>`).join('');
}

function bsPaintKpis(d) {
  const ov = d.ov || {};
  const h = ov.history || [];
  const series = {
    conns: bsTrim(h.map((s) => Number(s.conns) || 0)),
    ext: bsTrim(h.map((s) => Number(s.ext) || 0)),
    rx: h.map((s) => Number(s.rx) || 0),
    health: bsTrim(h.map((s) => Number(s.health) || 0)),
    cpu: h.map((s) => Number(s.cpu) || 0),
    mem: h.map((s) => Number(s.mem) || 0),
  };
  let cpu = Number((ov.cpu || {}).percent) || 0;
  if (!cpu && (Number((ov.load || [])[0]) || 0) > 0.3) {
    // 刚启动时第一帧可能还没有 CPU 差值，用最近一次非零采样兜住，别让环里显示 0
    const nz = (ov.history || []).map((x) => Number(x.cpu) || 0).filter((v) => v > 0);
    if (nz.length) cpu = nz[nz.length - 1];
  }
  const mem = Number((ov.mem || {}).percent) || 0;
  const conns = (ov.conns || []).length || (h.length ? Number(h[h.length - 1].conns) || 0 : 0);
  const ext = series.ext.length ? series.ext[series.ext.length - 1] : 0;
  const extNow = bsInboundExt(ov).length;
  const rx = Number((ov.net || {}).rx) || 0;
  const ck = d.check || {};
  const score = Number(ck.score) || 0;
  const issues = Number(ck.warns) || 0;

  const rows = [
    { v: conns, chip: conns > 0 ? '正常' : '空闲', lv: conns > 0 ? 'ok' : 'idle' },
    { v: extNow, chip: extNow > 0 ? '告警' : '待开', lv: extNow > 0 ? 'danger' : 'idle' },
    { v: rx, chip: rx > 0 ? '正常' : '待开', lv: rx > 0 ? 'ok' : 'idle', rate: true },
    { v: score, chip: score ? (issues ? issues + ' 项待处理' : '全部正常') : '未体检', lv: !score ? 'idle' : (score >= 80 && !issues) ? 'ok' : score >= 60 ? 'warn' : 'danger' },
    { v: cpu, chip: bsLevelText(cpu), lv: bsLevel(cpu) },
    { v: mem, chip: bsLevelText(mem), lv: bsLevel(mem) },
  ];

  BS_KPIS.forEach((c, i) => {
    const card = document.querySelector(`.bs-kpi[data-k="${c.k}"]`);
    if (!card) return;
    const r = rows[i];
    const vb = card.querySelector('[data-v]');
    const ub = card.querySelector('[data-u]');
    const chip = card.querySelector('[data-chip]');
    let num = r.v;
    let unit = c.unit;
    if (r.rate) {
      const p = fmtBytes(r.v).split(' ');
      num = p[0];
      unit = (p[1] || 'B') + '/s';
    } else if (c.k === 'conns' || c.k === 'ext' || c.k === 'health') {
      num = String(Math.round(num));
    } else {
      num = Number(num).toFixed(1);
    }
    if (vb) {
      vb.textContent = num;
      vb.style.color = r.lv === 'danger' ? BS.red : r.lv === 'warn' ? BS.amber : r.lv === 'ok' ? BS.text : '#9fb0c6';
    }
    if (ub) ub.textContent = unit;
    if (chip) {
      chip.className = 'bs-chip is-' + r.lv;
      chip.textContent = r.chip;
    }
    bsSpark(card.querySelector('[data-spark]'), series[c.k], c.color);
  });
}

/* ---------- 连接来源 ---------- */
function bsPanelConns(d) {
  const ov = d.ov || {};
  const conns = ov.conns || [];
  const listen = new Set((ov.ports || []).map((p) => String(p.port)));
  const map = new Map();
  conns.forEach((c) => {
    const proc = (c.proc || '未知进程').split(',')[0].trim() || '未知进程';
    const lp = bsPort(c.local);
    const key = proc + '|' + lp;
    if (!map.has(key)) {
      map.set(key, { proc, port: lp, n: 0, ip: '', loc: '', way: '' });
    }
    const g = map.get(key);
    g.n++;
    if (!g.ip) g.ip = bsIP(c.remote);
    if (!g.loc) g.loc = bsIsLan(bsIP(c.remote)) ? '内网' : '公网';
    if (!g.way) g.way = listen.has(lp) ? '入向' : '出向';
  });
  const list = [...map.values()].sort((a, b) => b.n - a.n).slice(0, 6);
  const inbound = conns.filter((c) => listen.has(bsPort(c.local))).length;
  const outbound = conns.length - inbound;

  const body = list.length ? list.map((g) => `<div class="bs-tr">
      <span class="nm"><b>${esc(g.proc)}</b><i>${esc(g.port || '—')}</i></span>
      <span class="ip">${esc(g.ip || '—')}</span>
      <span>${esc(g.loc || '—')}</span>
      <span>${esc(g.way || '—')}</span>
      <span class="r n">${g.n}</span>
    </div>`).join('') : '<div class="bs-empty">当前没有已建立的连接</div>';

  return `<div class="bs-ph"><span class="bs-tt">连接来源</span><span class="bs-badge">共 ${conns.length} 条</span>
      <span class="bs-grow"></span><span class="bs-note">入向 ${inbound} · 出向 ${outbound}</span></div>
    <div class="bs-tbl">
      <div class="bs-tr bs-th"><span>来源</span><span>IP 地址</span><span>位置</span><span>方式</span><span class="r">连接数</span></div>
      ${body}
    </div>
    <div class="bs-pf">进程 ${map.size} 个 · 外部入向 ${bsInboundExt(ov).length} 条 · 监听端口 ${new Set((ov.ports || []).map((p) => p.port)).size} 个</div>`;
}

/* ---------- 全球访问地图 ---------- */
function bsDrawMap(d) {
  const cv = document.getElementById('bsMap');
  if (!cv) return;
  const wrap = cv.parentElement;
  const dpr = window.devicePixelRatio || 1;
  const w = wrap.clientWidth;
  const h = wrap.clientHeight;
  if (w < 10 || h < 10) return;
  if (cv.width === Math.round(w * dpr) && cv.height === Math.round(h * dpr) && cv.dataset.drawn === '1') return;
  cv.width = Math.round(w * dpr);
  cv.height = Math.round(h * dpr);
  cv.dataset.drawn = '1';
  const g = cv.getContext('2d');
  g.setTransform(dpr, 0, 0, dpr, 0, 0);
  g.clearRect(0, 0, w, h);

  const COLS = 160, ROWS = 72;
  const cw = w / COLS;
  const ch = h / ROWS;
  const r = Math.max(0.7, Math.min(cw, ch) * 0.30);

  // 经纬网
  g.strokeStyle = 'rgba(90,150,200,.10)';
  g.lineWidth = 1;
  for (let lon = -150; lon <= 150; lon += 30) {
    const x = (lon + 180) / 360 * w;
    g.beginPath(); g.moveTo(x, 0); g.lineTo(x, h); g.stroke();
  }
  for (let lat = -45; lat <= 75; lat += 30) {
    const y = (84 - lat) / 144 * h;
    g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke();
  }

  g.fillStyle = 'rgba(86,176,214,.62)';
  for (let j = 0; j < ROWS; j++) {
    const row = [...BS_LAND_HEX[j]].map((c) => parseInt(c, 16).toString(2).padStart(4, '0')).join('');
    for (let i = 0; i < COLS; i++) {
      if (row[i] !== '1') continue;
      g.beginPath();
      g.arc((i + 0.5) * cw, (j + 0.5) * ch, r, 0, Math.PI * 2);
      g.fill();
    }
  }
}

function bsMapFields(d) {
  const ext = bsInboundExt(d.ov).length;
  const geo = d.geo || {};
  return {
    ext,
    geo,
    badge: `入向 ${ext} · ${geo.ok ? '已定位' : '未定位'}`,
    note: geo.ok ? `${geo.country || ''} · ${geo.region || ''}` : '出口位置未知',
    cap: ext ? `今日有 ${ext} 条外部入向连接` : '今日暂无外部入向连接',
    pin: geo.ok ? {
      left: ((geo.lon + 180) / 360 * 100).toFixed(2),
      top: ((84 - geo.lat) / 144 * 100).toFixed(2),
      label: `本机 · ${geo.city || geo.region || ''}`,
    } : null,
  };
}

function bsPanelMap(d) {
  const f = bsMapFields(d);
  return `<div class="bs-ph"><span class="bs-tt">全球访问地图</span>
      <span class="bs-badge" id="bsMapBadge">${f.badge}</span><span class="bs-grow"></span>
      <span class="bs-note" id="bsMapNote">${esc(f.note)}</span></div>
    <div class="bs-map">
      <canvas id="bsMap"></canvas>
      ${f.pin ? `<div class="bs-pin" id="bsPin" style="left:${f.pin.left}%;top:${f.pin.top}%"><i></i><span>${esc(f.pin.label)}</span></div>` : ''}
      <div class="bs-map-cap" id="bsMapCap">${esc(f.cap)}</div>
      <div class="bs-map-lg"><span><i class="bs-dot"></i>本机</span><span><i class="bs-dot is-2"></i>外部来源${f.ext ? '' : '（无）'}</span></div>
    </div>`;
}

/* 地图面板只在首次画，之后只改徽标/标注，避免每 5 秒重建画布与脉冲动画 */
function bsSyncMap(d) {
  const card = document.getElementById('bsMapPanel');
  if (!card) return;
  if (!document.getElementById('bsMap')) card.innerHTML = bsPanelMap(d);
  const f = bsMapFields(d);
  const badge = document.getElementById('bsMapBadge');
  if (badge) badge.textContent = f.badge;
  const note = document.getElementById('bsMapNote');
  if (note) note.textContent = f.note;
  const cap = document.getElementById('bsMapCap');
  if (cap) cap.textContent = f.cap;
  let pin = document.getElementById('bsPin');
  const wrap = card.querySelector('.bs-map');
  if (f.pin && wrap) {
    if (!pin) {
      pin = document.createElement('div');
      pin.id = 'bsPin';
      pin.className = 'bs-pin';
      pin.innerHTML = '<i></i><span></span>';
      wrap.appendChild(pin);
    }
    pin.style.left = f.pin.left + '%';
    pin.style.top = f.pin.top + '%';
    const lb = pin.querySelector('span');
    if (lb) lb.textContent = f.pin.label;
  } else if (pin) {
    pin.remove();
  }
}

/* ---------- 动态流 ---------- */
function bsPanelFlow(d) {
  const ov = d.ov || {};
  const evs = (d.events || []).slice(0, 6);
  const body = evs.length ? evs.map((e) => `<div class="bs-ev">
      <span class="bs-ev-t">${bsHm(e.time)}</span>
      <i class="bs-dot is-${e.level === 'danger' ? 'red' : e.level === 'warn' ? 'amber' : 'blue'}"></i>
      <span class="bs-ev-x" title="${esc(e.title)}">${esc(e.title)}${e.count > 1 ? ` <em>×${e.count}</em>` : ''}</span>
    </div>`).join('') : '<div class="bs-empty">今天还没有事件</div>';
  const lane = ((ov.net && ov.net.ifaces) || []).filter((i) => i.has_v4 && i.kind !== 'lo')[0] || {};
  const active = (ov.conns || []).length;
  return `<div class="bs-ph"><span class="bs-tt">动态流 · 谁在干嘛</span><span class="bs-badge">活跃 ${active}</span></div>
    <div class="bs-chips">
      <span class="bs-chip2">xpanel</span>
      <span class="bs-chip2">${esc(lane.ip || '—')}</span>
    </div>
    <div class="bs-flow">${body}</div>
    <div class="bs-pf">未读 ${ov.notify_unread || 0} 条 · 事件 ${(d.events || []).length} 条 · 容器 ${(ov.docker || {}).running || 0} 个在跑</div>`;
}

/* ---------- 系统状态总览 ---------- */
function bsPanelSys(d) {
  const ov = d.ov || {};
  let cpu = Number((ov.cpu || {}).percent) || 0;
  if (!cpu && (Number((ov.load || [])[0]) || 0) > 0.3) {
    // 刚启动时第一帧可能还没有 CPU 差值，用最近一次非零采样兜住，别让环里显示 0
    const nz = (ov.history || []).map((x) => Number(x.cpu) || 0).filter((v) => v > 0);
    if (nz.length) cpu = nz[nz.length - 1];
  }
  const mem = Number((ov.mem || {}).percent) || 0;
  const m = ov.mem || {};
  const ck = d.check || {};
  const io = d.io || [];
  const rd = io.filter((x) => !/boot|loop/.test(x.name)).reduce((a, x) => a + (x.read || 0), 0);
  const wr = io.filter((x) => !/boot|loop/.test(x.name)).reduce((a, x) => a + (x.write || 0), 0);
  const rx = Number((ov.net || {}).rx) || 0;
  const tx = Number((ov.net || {}).tx) || 0;
  const worst = (ov.disks || []).filter((x) => x.total > 0 && x.mount !== '/boot')
    .sort((a, b) => b.percent - a.percent)[0] || {};
  const ifs = (ov.net || {}).ifaces || [];
  const up = ifs.filter((i) => String(i.state).toLowerCase() === 'up' && i.kind !== 'lo').length;
  const loads = (ov.load || []).slice(0, 3).map((x) => x.toFixed(2));
  const load = loads[0] || '—';
  const upShort = String(ov.uptime_text || (ov.host || {}).uptime || '—').replace(/\s*\d+\s*分$/, '');
  const swap = m.swap_total > 0 ? `${bsBytes(m.swap_used)} / ${bsBytes(m.swap_total)}` : '未启用';

  const kv = [
    ['负载', load, '', loads.join(' / ')],
    ['运行', upShort, '', ov.uptime_text || ''],
    ['磁盘', (Number(worst.percent) || 0).toFixed(0) + '%', bsLevelColor(Number(worst.percent) || 0)],
    ['温度', (Number(ov.temp) || 0) > 0 ? (Number(ov.temp)).toFixed(0) + ' °C' : '—', ''],
    ['网卡', up + ' / ' + ifs.length, ''],
    ['交换', swap, ''],
  ].map((r) => `<div class="bs-kvr" title="${esc(r[3] || '')}"><span>${r[0]}</span><b style="${r[2] ? 'color:' + r[2] : ''}">${esc(String(r[1]))}</b></div>`).join('');

  const segs = [
    ['磁盘读', rd, bsRate(rd), 200 * 1024 * 1024],
    ['磁盘写', wr, bsRate(wr), 200 * 1024 * 1024],
    ['网络下行', rx, bsRate(rx), 100 * 1024 * 1024],
    ['网络上行', tx, bsRate(tx), 100 * 1024 * 1024],
  ].map((s) => `<div class="bs-sr"><span>${s[0]}</span>${bsSegs(s[1], s[3])}<b>${s[2]}</b></div>`).join('');

  return `<div class="bs-ph"><span class="bs-tt">系统状态总览</span><span class="bs-badge">评分 ${ck.score || 0}</span>
      <span class="bs-grow"></span><span class="bs-note">${esc((ov.host || {}).os || '')}</span></div>
    <div class="bs-sys">
      <div class="bs-rings">${bsRing(cpu, BS.cyan, 'CPU')}${bsRing(mem, BS.amber, '内存')}</div>
      <div class="bs-kvs">${kv}</div>
    </div>
    <div class="bs-segs">${segs}</div>`;
}

/* ---------- 排行 Top5 ---------- */
let bsRankMode = 'conn';

function bsPanelRank(d) {
  const ov = d.ov || {};
  const conns = ov.conns || [];
  const byConn = new Map();
  conns.forEach((c) => {
    const k = (c.proc || '未知进程').split(',')[0].trim() || '未知进程';
    byConn.set(k, (byConn.get(k) || 0) + 1);
  });
  let rows;
  let max;
  let unit;
  let footer;
  if (bsRankMode === 'cpu') {
    rows = (ov.procs || []).slice().sort((a, b) => b.cpu - a.cpu).slice(0, 5);
    max = Math.max(1, ...rows.map((p) => Number(p.cpu) || 0));
    unit = '%';
    footer = `共 ${(ov.procs || []).length} 个进程被采样`;
  } else {
    rows = [...byConn.entries()].sort((a, b) => b[1] - a[1]).slice(0, 5)
      .map(([name, n]) => ({ name, n }));
    max = Math.max(1, ...rows.map((p) => p.n));
    unit = '条';
    footer = `共 ${byConn.size} 个进程持有连接`;
  }
  const body = rows.length ? rows.map((p, i) => {
    const name = bsRankMode === 'cpu' ? p.comm : p.name;
    const v = bsRankMode === 'cpu' ? Number(p.cpu) || 0 : p.n;
    return `<div class="bs-rk">
      <span class="i">${i + 1}</span>
      <span class="nm" title="${esc(p.args || name)}">${esc(name || '—')}</span>
      <span class="bar"><i style="width:${Math.max(3, v / max * 100).toFixed(0)}%"></i></span>
      <span class="v">${bsRankMode === 'cpu' ? v.toFixed(1) + '%' : v + ' 条'}</span>
    </div>`;
  }).join('') : '<div class="bs-empty">暂无数据</div>';

  return `<div class="bs-ph"><span class="bs-tt">排行 Top5</span>
      <span class="bs-tabs">
        <button type="button" data-bsrank="conn" class="${bsRankMode === 'conn' ? 'on' : ''}">按连接</button>
        <button type="button" data-bsrank="cpu" class="${bsRankMode === 'cpu' ? 'on' : ''}">按 CPU</button>
      </span></div>
    <div class="bs-rks">${body}</div>
    <div class="bs-pf">${footer}</div>`;
}

/* ---------- 硬盘状态 ---------- */
function bsPanelDisks(d) {
  const io = new Map((d.io || []).map((x) => [x.name, x]));
  const devs = (d.devices || []).slice(0, 6);
  const tmax = Math.max(0, ...devs.map((x) => Number(x.temp) || 0));
  const body = devs.length ? devs.map((x) => {
    const r = io.get(x.name) || {};
    const rw = io.has(x.name) ? fmtRate((r.read || 0) + (r.write || 0)) : '—';
    const cap = [x.size ? fmtBytes(x.size) : '', x.kind || ''].filter(Boolean).join(' · ');
    return `<div class="bs-tr">
      <span class="nm"><b>${esc(x.name)}</b><i>${esc(cap || '—')}</i></span>
      <span class="ip">${esc(x.model || '—')}</span>
      <span class="r" title="读 ${bsRate(r.read || 0)} · 写 ${bsRate(r.write || 0)}">${rw}</span>
      <span class="r">${Number(x.temp) > 0 ? Math.round(x.temp) + '°' : '—'}</span>
    </div>`;
  }).join('') : '<div class="bs-empty">没有识别到硬盘</div>';
  return `<div class="bs-ph"><span class="bs-tt">硬盘状态</span><span class="bs-badge">${devs.length} 块${tmax ? ' · 最高 ' + tmax + '°' : ''}</span>
      </div>
    <div class="bs-tbl bs-dtbl">
      <div class="bs-tr bs-th"><span>盘位</span><span>型号</span><span class="r">读 · 写</span><span class="r">温度</span></div>
      ${body}
    </div>`;
}

/* ---------- 存储空间 ---------- */
function bsPanelVols(d) {
  const list = ((d.ov || {}).disks || []).filter((x) => x.mount !== '/boot' && x.total > 0)
    .sort((a, b) => b.percent - a.percent).slice(0, 2);
  const body = list.length ? list.map((x) => {
    const name = x.mount === '/' ? '系统分区' : String(x.mount).replace(/^\/vol/, '存储空间 ');
    const p = bsPct(x.percent);
    return `<div class="bs-vol">
      <div class="bs-vol-h"><span>${esc(name)}</span><b>${Math.round(p)}%</b></div>
      <div class="bs-vol-b"><i style="width:${p}%;background:${p >= 85 ? BS.red : p >= 65 ? BS.amber : BS.cyan}"></i></div>
      <div class="bs-vol-f">${bsBytes(x.used)} / ${bsBytes(x.total)} · 可用 ${bsBytes(x.avail)}</div>
    </div>`;
  }).join('') : '<div class="bs-empty">没有可统计的存储空间</div>';
  const all = ((d.ov || {}).disks || []).filter((x) => x.mount !== '/boot' && x.total > 0);
  const used = all.reduce((a, x) => a + (x.used || 0), 0);
  const total = all.reduce((a, x) => a + (x.total || 0), 0);
  const pct = total ? Math.round(used / total * 100) : 0;
  return `<div class="bs-ph"><span class="bs-tt">存储空间状态</span>
      <span class="bs-badge">已用 ${bsBytes(used)} / ${bsBytes(total)} · ${pct}%</span></div>
    <div class="bs-vols">${body}</div>`;
}

/* ---------- 安全监控与告警 ---------- */
function bsPanelSec(d) {
  const ck = d.check || {};
  const issues = (ck.focus || []).slice(0, 3);
  const total = (Number(ck.warns) || 0) + (Number(ck.infos) || 0);
  const body = issues.length ? issues.map((x) => `<div class="bs-al">
      <i class="bs-tag ${x.level === 'danger' ? 'is-danger' : x.level === 'warn' ? 'is-warn' : 'is-info'}">${x.level === 'danger' ? '告警' : x.level === 'warn' ? '关注' : '提示'}</i>
      <span class="t" title="${esc(x.desc || x.name)}">${esc(x.name)}</span>
      <span class="h">${bsAgo(ck.time)}</span>
    </div>`).join('') : `<div class="bs-al is-ok"><i class="bs-tag is-ok">通过</i><span class="t">没有发现需要处理的问题</span><span class="h">${ck.time ? bsAgo(ck.time) : '—'}</span></div>`;
  return `<div class="bs-ph"><span class="bs-tt">安全监控与告警</span>
      <span class="bs-badge ${total ? 'is-warn' : ''}">评分 ${ck.score || 0} · 共 ${total} 条</span></div>
    <div class="bs-als">${body}</div>`;
}

/* ---------- 汇总 ---------- */
function bsPaint(d) {
  const ov = d.ov || {};
  const meta = document.getElementById('bsMeta');
  if (meta) {
    const bits = ['本地直连', '本机 ' + ((ov.host || {}).hostname || '—'), 'v' + (d.version || '—'), 'HTTP/1.1'];
    meta.textContent = bits.join(' · ');
  }
  const inl = document.getElementById('bsInline');
  if (inl) {
    const conns = (ov.conns || []).length;
    let cpu = Number((ov.cpu || {}).percent) || 0;
  if (!cpu && (Number((ov.load || [])[0]) || 0) > 0.3) {
    // 刚启动时第一帧可能还没有 CPU 差值，用最近一次非零采样兜住，别让环里显示 0
    const nz = (ov.history || []).map((x) => Number(x.cpu) || 0).filter((v) => v > 0);
    if (nz.length) cpu = nz[nz.length - 1];
  }
    const mem = Number((ov.mem || {}).percent) || 0;
    inl.innerHTML = [
      `<span><i class="bs-dot is-green"></i>已运行 <b>${esc((ov.host || {}).uptime || ov.uptime_text || '—')}</b></span>`,
      `<span>CPU <b style="color:${bsLevelColor(cpu)}">${cpu.toFixed(0)}%</b></span>`,
      `<span>内存 <b style="color:${bsLevelColor(mem)}">${mem.toFixed(0)}%</b></span>`,
      `<span>连接 <b>${conns}</b></span>`,
    ].join('');
  }
  bsPaintKpis(d);
  const set = (id, html) => { const el = document.getElementById(id); if (el) el.innerHTML = html; };
  set('bsConns', bsPanelConns(d));
  bsSyncMap(d);
  set('bsFlow', bsPanelFlow(d));
  set('bsSys', bsPanelSys(d));
  set('bsRank', bsPanelRank(d));
  set('bsDisks', bsPanelDisks(d));
  set('bsVol', bsPanelVols(d));
  set('bsSec', bsPanelSec(d));
  bsDrawMap(d);
  const up = document.getElementById('bsUpd');
  if (up) up.textContent = '更新于 ' + new Date().toLocaleTimeString('zh-CN');
}

function bsClockTick() {
  const now = new Date();
  const p = (n) => String(n).padStart(2, '0');
  const c = document.getElementById('bsClock');
  if (c) c.textContent = `${p(now.getHours())}:${p(now.getMinutes())}:${p(now.getSeconds())}`;
  const dt = document.getElementById('bsDate');
  if (dt) dt.textContent = `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())} 周${'日一二三四五六'[now.getDay()]}`;
}

PAGES.screen = async (view) => {
  // 大屏密码：设置页里填了密码就先验一次（通过后 30 天免输，服务端 cookie）
  const st = await api('/api/screen/state').catch(() => ({ need_pass: false }));
  if (st.need_pass) {
    document.body.classList.remove('on-screen');
    view.innerHTML = `<div class="screen-lock">
      <div class="screen-lock-box">
        <div class="screen-lock-t">${ico('monitor', 22)}监控大屏</div>
        <div class="screen-lock-s">这个页面设了访问密码</div>
        <input class="inp" id="scrPass" type="password" placeholder="输入访问密码" autocomplete="current-password">
        <button class="btn btn-primary" id="scrGo" style="width:100%;margin-top:10px">进入</button>
        <div class="screen-lock-e" id="scrErr"></div>
      </div></div>`;
    const go = async () => {
      const pass = ($('#scrPass') || {}).value || '';
      try {
        await api('/api/screen/auth', { method: 'POST', body: JSON.stringify({ pass }) });
        render();
      } catch (e) {
        const el = $('#scrErr');
        if (el) el.textContent = e.message;
      }
    };
    $('#scrGo').onclick = go;
    $('#scrPass').addEventListener('keydown', (e) => { if (e.key === 'Enter') go(); });
    return;
  }

  document.body.classList.add('on-screen');
  view.innerHTML = `<div class="bs" id="bsRoot">
    <header class="bs-head">
      <div class="bs-brand">
        <div class="bs-logo">牛</div>
        <div class="bs-name"><b>XPanel · 服务器运行监控大屏</b><span id="bsMeta">读取主机信息…</span></div>
      </div>
      <div class="bs-inline" id="bsInline"></div>
      <div class="bs-clock"><b id="bsClock">--:--:--</b><span id="bsDate"></span></div>
      <div class="bs-acts">
        <span class="bs-live"><i></i>实时 · 5s</span>
        <a class="bs-btn" href="#/home">返回面板</a>
        <button class="bs-btn" id="bsFull">全屏</button>
      </div>
    </header>
    <section class="bs-kpis" id="bsKpis">${bsKpiShell()}</section>
    <section class="bs-row bs-r2">
      <div class="bs-panel" id="bsConns"></div>
      <div class="bs-panel bs-panel-map" id="bsMapPanel"></div>
      <div class="bs-panel" id="bsFlow"></div>
    </section>
    <section class="bs-row bs-r3">
      <div class="bs-panel" id="bsSys"></div>
      <div class="bs-panel" id="bsRank"></div>
      <div class="bs-panel" id="bsDisks"></div>
      <div class="bs-col">
        <div class="bs-panel" id="bsVol"></div>
        <div class="bs-panel" id="bsSec"></div>
      </div>
    </section>
    <footer class="bs-foot">
      <span>数据取自本机 /proc、/sys、docker，每 5 秒刷新一次，不出本机</span>
      <span id="bsUpd">—</span>
    </footer>
  </div>`;

  const full = document.getElementById('bsFull');
  if (full) {
    full.onclick = () => {
      const el = document.documentElement;
      if (document.fullscreenElement) document.exitFullscreen();
      else if (el.requestFullscreen) el.requestFullscreen().catch(() => toast('浏览器不允许全屏'));
      else toast('这个浏览器不支持全屏');
    };
  }

  const root = document.getElementById('bsRoot');
  if (root) {
    root.addEventListener('click', (e) => {
      const b = e.target.closest('[data-bsrank]');
      if (!b) return;
      bsRankMode = b.dataset.bsrank;
      const card = document.getElementById('bsRank');
      if (card) card.innerHTML = bsPanelRank(bsLast || {});
    });
    const wrap = root.querySelector('.bs-map');
    if (wrap && window.ResizeObserver) {
      new ResizeObserver(() => { const cv = document.getElementById('bsMap'); if (cv) cv.dataset.drawn = '0'; }).observe(wrap);
    }
  }

  const load = () => api('/api/screen').catch(() => api('/api/overview').then((ov) => ({ ov })).catch(() => null));
  bsClockTick();
  bsLast = await load();
  if (bsLast) bsPaint(bsLast);

  pollStart('bs-clock', 1000, () => {
    if (!document.getElementById('bsRoot')) { pollStop('bs-clock'); return; }
    bsClockTick();
  });
  pollStart('screen', 5000, async () => {
    if (view.dataset.page !== 'screen' || !document.getElementById('bsRoot')) return;
    const d = await load();
    if (d && view.dataset.page === 'screen') { bsLast = d; bsPaint(d); }
  });
};


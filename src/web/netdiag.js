/* 网络工具：连通性 / 带宽测速 / 流量统计 / 路由追踪 / 局域网设备 / 抓包 / 其他工具
   版式对齐参考应用（牛管家）的七个页签，数据全部来自本机。 */

const ND_TABS = [
  ['reach', '连通性', '<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>'],
  ['speed', '带宽测速', '<path d="m12 14 4-4"/><path d="M3.34 19a10 10 0 1 1 17.32 0"/>'],
  ['traffic', '流量统计', '<path d="M3 3v16a2 2 0 0 1 2 2h16"/><path d="m19 9-5 5-4-4-3 3"/>'],
  ['trace', '路由追踪', '<path d="M9 5h8.5a1 1 0 0 1 0 7h-11a1 1 0 0 0 0 7H15"/><circle cx="18" cy="19" r="3"/><circle cx="6" cy="5" r="3"/>'],
  ['lan', '局域网设备', '<rect width="20" height="14" x="2" y="3" rx="2"/><line x1="8" x2="16" y1="21" y2="21"/><line x1="12" x2="12" y1="17" y2="21"/>'],
  ['capture', '抓包', '<path d="M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2"/>'],
  ['more', '其他工具', '<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.1-3.1a6 6 0 0 1-8.2 8.2l-6.9 6.9a2.1 2.1 0 0 1-3-3l6.9-6.9a6 6 0 0 1 8.2-8.2z"/>'],
];

function ndSvg(inner, size = 14, stroke = 1.7) {
  return `<svg viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="${stroke}" stroke-linecap="round" stroke-linejoin="round">${inner}</svg>`;
}

function ndState() {
  if (!S.nd) S.nd = {};
  const n = S.nd;
  if (!n.tab) n.tab = 'reach';
  if (!n.speed) n.speed = { mode: 'both', unit: 'Mbps' };
  if (!n.trace) n.trace = { host: 'www.baidu.com', max: 15 };
  if (!n.cap) n.cap = { iface: '', filter: '', secs: 10, pkts: 2000 };
  if (!n.tools) n.tools = {};
  return n;
}

function ndTabFromHash() {
  const q = location.hash.split('?')[1] || '';
  return new URLSearchParams(q).get('tab') || '';
}

function ndSec(title, note, right) {
  return `<div class="ckx-sech">
    <span class="ckx-sect"><i class="ui-ico">${title.ico || ''}</i>${esc(title.text)}</span>
    ${note ? `<span class="ckx-secs">${esc(note)}</span>` : ''}
    <span class="sp"></span>${right || ''}
  </div>`;
}

/* ================= 连通性 ================= */

function ndReach(view) {
  const d = S.ndReach;
  if (!d) return `<div class="rc"><div class="rc-empty">正在读取上次检测结果…</div></div>`;
  const tone = d.down > 0 ? 'warn' : 'ok';
  const todo = (d.reasons || []).map((t) => `<span class="rc-todo-i lv-${d.affected ? 'danger' : 'warn'}"><i></i>${esc(t)}</span>`).join('');
  const okNames = (d.sites || []).filter((s) => s.ok).map((s) => s.name).join('、');
  const badHint = d.down ? `${d.affected} 个会影响日常使用` : '全部可达';
  const rows = (d.sites || []).map((s) => {
    const cells = (s.bars || []).map((b) => {
      if (b === 1) return '<i class="ok"></i>';
      if (b === -1) return '<i class="bad"></i>';
      return '<i class="none"></i>';
    }).join('');
    const ms = s.ok ? `<span class="rc-ms ${s.lat_ms > 500 ? 'rc-bad' : s.lat_ms > 200 ? 'rc-warn' : ''}">${s.lat_ms}<small>ms</small></span>`
      : '<span class="rc-ms rc-bad">不通</span>';
    return `<div class="rc-row">
      <span class="rc-logo">${ndSvg('<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/>', 20, 1.6)}</span>
      <span class="rc-name">${esc(s.name)}<em>${esc(s.host)}</em></span>
      <span class="rc-ip" title="${esc(s.ip)}">${esc(s.ip || '—')}${s.why ? `<em>${esc(s.why)}</em>` : ''}</span>
      ${ms}
      <span class="rc-bars">${cells}</span>
      <span class="rc-online">${s.online_pct}% 在线</span>
    </div>`;
  }).join('');

  const labels = d.labels || [];
  const trend = d.trend || [];
  const has = trend.some((v) => v > 0);
  const peak = Math.max.apply(null, trend.concat([0]));
  const chart = has ? ndReachChart(trend, labels, peak) : `<div class="rc-empty">还没有采样：每小时探测一次，攒够几个小时这里就有曲线了。</div>`;
  const strip = trend.map((v) => {
    if (!v) return '<i class="none"></i>';
    return `<i class="${v > 500 ? 'bad' : v > 200 ? 'slow' : 'ok'}"></i>`;
  }).join('');

  const props = (d.proposals || []);
  const opt = d.hosts_on
    ? `<div class="rc-orow"><span class="rc-od">/etc/hosts 已写入<em>标记块，可随时还原</em></span><span class="rc-or"></span><span><em class="nd-tag ok">已启用</em></span></div>
       <div class="rc-ofoot"><span class="rc-ofoot-n">${esc(d.fix_note || '')}</span><span class="sp"></span>
       <button class="nd-btn sm" data-act="nd-fix" data-mode="revert">恢复系统默认</button></div>`
    : (() => {
      const miss = (d.sites || []).filter((x) => !x.ok && x.why === '域名解析失败').map((x) => x.host);
      const rows = props.length
        ? props.map((p) => `<div class="rc-oteaser-r"><span class="rc-dot ${p.live ? 'ok' : 'bad'}"></span>
            <b>${esc(p.host)}</b><span class="rc-oteaser-h">${esc(p.ip || '')}</span>
            <span class="rc-oteaser-s">${p.live ? '有可用候选 IP' : '现在不通 · 没有候选'}</span></div>`).join('')
        : miss.map((h) => `<div class="rc-oteaser-r"><span class="rc-dot bad"></span><b>${esc(h)}</b>
            <span class="rc-oteaser-h"></span>
            <span class="rc-oteaser-s">现在不通 · 公共 DNS 也解析不出来</span></div>`).join('');
      return `<div class="rc-oteaser">${rows || '<div class="rc-oteaser-r"><span class="rc-dot ok"></span><b>当前没有需要优化的站点</b></div>'}</div>
        <div class="rc-onote">只改 /etc/hosts 里属于本面板的标记块，不碰系统原有条目；写完立刻重新探测，不通可一键还原。</div>
        <div class="rc-ofoot"><span class="rc-ofoot-n">${esc(d.fix_note || '')}</span><span class="sp"></span>
        <button class="nd-btn primary sm" data-act="nd-fix" data-mode="apply">启用解析优化</button></div>`;
    })();

  return `<div class="rc">
    <div class="rc-head">
      <span class="rc-hico ${tone}">${tone === 'ok' ? ndSvg('<path d="m4 12 5 5L20 6"/>', 18) : ndSvg('<path d="M12 4 2.5 20h19L12 4Z"/><path d="M12 10v4M12 17h.01"/>', 18)}</span>
      <div class="rc-hmain">
        <div class="rc-ht">${esc(d.verdict)}</div>
        <div class="rc-hs">${esc(d.sub)}</div>
        ${todo ? `<div class="rc-todo">${todo}</div>` : ''}
      </div>
      <div class="rc-hacts">
        <span class="rc-ts">${d.last_at ? '上次检测 ' + esc(d.last_at) + ' · 每小时自动测一次' : '还没检测过'}</span>
        <button class="nd-btn primary" data-act="nd-reach-run">${d.running ? '检测中…' : '重新检测'}</button>
      </div>
    </div>
    <div class="rc-kpi">
      <div class="rc-kpi-i"><div class="rc-kpi-k">可达</div>
        <div class="rc-kpi-v ${d.ok ? 'rc-ok' : ''}">${d.ok}<small>/ ${d.total}</small></div>
        <div class="rc-kpi-f">${esc(okNames || '—')}</div></div>
      <div class="rc-kpi-i"><div class="rc-kpi-k">不通</div>
        <div class="rc-kpi-v ${d.down ? 'rc-bad' : 'rc-ok'}">${d.down}</div>
        <div class="rc-kpi-f">${esc(badHint)}</div></div>
      <div class="rc-kpi-i"><div class="rc-kpi-k">平均延迟</div>
        <div class="rc-kpi-v">${d.avg_lat || '—'}<small>ms</small></div>
        <div class="rc-kpi-f">只统计可达站点</div></div>
      <div class="rc-kpi-i"><div class="rc-kpi-k">24 小时最高</div>
        <div class="rc-kpi-v">${d.max_lat ? d.max_lat + '<small>ms</small>' : '—'}</div>
        <div class="rc-kpi-f">${d.checked ? '取自最近 24 次采样' : '还没有采样'}</div></div>
    </div>
    <div class="rc-blk">
      ${ndSec({ text: '站点明细', ico: ndSvg('<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/>', 13) }, '右侧一格一小时，过去 24 小时')}
      <div class="rc-list">${rows}</div>
    </div>
    <div class="rc-two">
      <div class="rc-blk rc-blk-tight">
        ${ndSec({ text: '延迟趋势', ico: ndSvg('<path d="m3 17 6-6 4 4 8-8"/><path d="M15 7h6v6"/>', 13) }, '每小时探测一次，断线就是那一刻不通')}
        <div class="rc-picks"><button class="rc-pick on">国内线路</button></div>
        ${chart}
        <div class="rc-strip">${strip}</div>
        <div class="rc-strip-l"><span>${esc((labels[0] || '').replace(/^\d\d-/, ''))}</span><span>${esc((labels[11] || '').replace(/^\d\d-/, ''))}</span><span>现在</span></div>
        <div class="rc-legend">
          <span><i class="lg-line"></i>每小时平均延迟</span>
          <span><i class="lg-ok"></i>&lt;200 ms 顺畅</span>
          <span><i class="lg-slow"></i>200–500 ms 偏慢</span>
          <span><i class="lg-bad"></i>&gt;500 ms 很慢</span>
        </div>
      </div>
      <div class="rc-blk rc-blk-tight">
        ${ndSec({ text: '解析优化', ico: ndSvg('<path d="M13 2 4.5 13.5H11l-1 8.5L19.5 10H13l1-8Z"/>', 13) }, 'hosts 改写 · 每 15 分钟自检，失效自动回滚',
    `<span class="rc-badge ${d.hosts_on ? 'on' : 'off'}"><i></i>${d.hosts_on ? '已启用' : '未启用'}</span>`)}
        ${opt}
      </div>
    </div>
  </div>`;
}

function ndReachChart(trend, labels, peak) {
  const W = 1000, H = 150;
  const max = Math.max(peak * 1.2, 50);
  const n = 24;
  const pts = trend.map((v, i) => {
    const x = (i / (n - 1)) * W;
    const y = H - (Math.max(v, 0) / max) * (H - 10);
    return [x, v > 0 ? y : null];
  });
  let d = '', area = '';
  pts.forEach(([x, y], i) => {
    if (y == null) return;
    d += (d ? 'L' : 'M') + x.toFixed(1) + ' ' + y.toFixed(1) + ' ';
  });
  if (d) {
    const first = pts.find((p) => p[1] != null);
    const last = pts.slice().reverse().find((p) => p[1] != null);
    area = `${d} L${last[0].toFixed(1)} ${H} L${first[0].toFixed(1)} ${H} Z`;
  }
  return `<div class="rc-chart">
    <div class="rc-plot">
      <div class="rc-grid"><i></i><i></i><i></i></div>
      <div class="rc-ylab"><span>${Math.round(max)}</span><span>${Math.round(max / 2)}</span><span>0</span></div>
      <svg viewBox="0 0 1000 150" preserveAspectRatio="none">
        <defs><linearGradient id="ndrcg" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="#2563eb" stop-opacity=".16"/>
          <stop offset="100%" stop-color="#2563eb" stop-opacity="0"/>
        </linearGradient></defs>
        ${area ? `<path d="${area}" fill="url(#ndrcg)"/>` : ''}
        ${d ? `<path d="${d}" fill="none" stroke="#2563eb" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linejoin="round" stroke-linecap="round"/>` : ''}
      </svg>
    </div>
    <div class="rc-xlab"><span>${esc((labels[0] || '').replace(/^\d\d-/, ''))}</span><span>${esc((labels[11] || '').replace(/^\d\d-/, ''))}</span><span>现在</span></div>
  </div>`;
}

/* ================= 带宽测速 ================= */

function ndSpeedView() {
  const d = S.ndSpeed || {};
  const st = d.state || {};
  const unit = d.unit || 'Mbps';
  const conv = (v) => (unit === 'MB/s' ? v / 8 : v);
  const fmt = (v) => (conv(v || 0)).toFixed(1);
  const run = !!st.running;
  const pts = st.points || [];
  const peak = Math.max.apply(null, pts.map((p) => p[0] || 0).concat([10]));
  const modeText = { both: '双向', down: '仅下行', up: '仅上行' }[st.mode || 'both'] || '双向';
  const chart = pts.length
    ? ndSpeedChart(pts, peak)
    : `<div class="nd-empty" style="padding:52px 0 44px">
        <div style="margin-bottom:8px;color:#d2d7e1">${ndSvg('<path d="M3 3v16a2 2 0 0 0 2 2h16"/><path d="m19 9-5 5-4-4-3 3"/>', 24, 1.5)}</div>
        开始测速后，这里逐点画出速率</div>`;
  const seat = (d.hist || []).length
    ? (d.hist || []).map((h) => `<div class="tf-kv"><span>${esc(h.day)}</span><b>${(h.dl || 0).toFixed(1)}</b><span class="mute">/ ${(h.ul || 0).toFixed(1)} Mbps</span></div>`).join('')
    : '<div class="nd-empty" style="padding:24px 0 18px">还没有历史记录</div>';
  const link = d.link || {};
  return `<div class="spd3">
    <div class="spd3-top">
      <section class="spd3-card spd3-hero">
        <div class="spd3-hd"><span class="t">实时速率</span><span class="s">${run ? '测速中' : esc(st.last_at || '还没测过')}</span></div>
        <div class="spd3-node">节点 <b>${esc(st.server || d.server || '自动选择（国内最优）')}</b></div>
        ${ndGauge(st, unit)}
        <div class="spd3-ctl">
          <button class="spd3-go ${run ? 'run' : ''}" data-act="nd-speed-toggle">
            ${run ? ndSvg('<rect x="6" y="6" width="12" height="12" rx="2"/>', 15) : ndSvg('<path d="m7 4 12 8-12 8V4Z"/>', 15)}
            <span class="spd3-go-t">${run ? '停止测速' : '开始测速'}</span>
          </button>
          <div class="spd3-seg">
            ${[['both', '双向'], ['down', '仅下行'], ['up', '仅上行']].map(([k, t]) =>
    `<button data-act="nd-speed-mode" data-mode="${k}" class="${(st.mode || 'both') === k ? 'on' : ''}" ${run ? 'disabled' : ''}>${t}</button>`).join('')}
          </div>
        </div>
      </section>
      <div class="spd3-col">
        <section class="spd3-card">
          <div class="spd3-hd"><span class="t">实时指标</span><span class="s">${modeText}</span></div>
          <div class="spd3-kpis">
            <div class="spd3-kpi dl"><div class="k"><i></i>下行峰值</div><div class="v"><b>${fmt(st.peak_dl)}</b><small>${unit}</small></div></div>
            <div class="spd3-kpi ul"><div class="k"><i></i>上行峰值</div><div class="v"><b>${fmt(st.peak_ul)}</b><small>${unit}</small></div></div>
            <div class="spd3-kpi"><div class="k"><i></i>平均吞吐</div><div class="v"><b>${fmt(st.avg)}</b><small>${unit}</small></div></div>
            <div class="spd3-kpi"><div class="k"><i></i>本次已传</div><div class="v"><b>${(st.bytes || 0) > 0 ? fmtBytes(st.bytes) : '0'}</b><small>${(st.bytes || 0) > 0 ? '' : 'KB'}</small></div></div>
          </div>
          <div class="spd3-kfoot">
            <span>延迟 <b>${st.ping ? st.ping.toFixed(1) : '--'}</b> ms</span>
            <span>抖动 <b>${st.jitter ? st.jitter.toFixed(1) : '--'}</b> ms</span>
            <span>丢包 <b>0</b> %</span>
          </div>
        </section>
        <section class="spd3-card spd3-chartcard">
          <div class="spd3-hd"><span class="t">实时曲线</span>
            <span class="lg"><span><i class="dl"></i>下行</span><span><i class="ul"></i>上行</span></span></div>
          <div class="spd3-chart">${chart}</div>
        </section>
      </div>
    </div>
    ${st.err ? `<div class="nd-err">${esc(st.err)}</div>` : ''}
    <div class="spd3-grid2">
      <section class="spd3-card">
        <div class="spd3-hd"><span class="t">测速设置</span><span class="s">节点 / 单位 / 自动测速</span></div>
        <div class="spd3-lines">
          <div class="spd2-setrow"><span class="spd2-setk">测速节点</span>
            <select class="spd2-sel wide" disabled><option>自动选择（国内最优）</option></select></div>
          <div class="spd2-setrow"><span class="spd2-setk">出口网卡</span>
            <select class="spd2-sel" data-act="nd-speed-dev">
              <option value="">系统默认路由</option>
              ${(d.nics || []).map((n) => `<option value="${esc(n.name)}" ${d.dev === n.name ? 'selected' : ''}>${esc(n.name)} · ${esc(n.role)}</option>`).join('')}
            </select>
            <span class="spd2-note">指定后测速只走这块网卡</span></div>
          <div class="spd2-setrow"><span class="spd2-setk">IP 协议</span>
            <div class="spd2-seg"><button class="on">自动</button><button disabled>IPv4</button><button disabled>IPv6</button></div></div>
          <div class="spd2-setrow"><span class="spd2-setk">显示单位</span>
            <div class="spd2-seg">
              <button data-act="nd-speed-unit" data-unit="Mbps" class="${unit === 'Mbps' ? 'on' : ''}">Mbps</button>
              <button data-act="nd-speed-unit" data-unit="MB/s" class="${unit === 'MB/s' ? 'on' : ''}">MB/s</button>
            </div></div>
          <div class="spd2-setrow"><span class="spd2-setk">每日自动测速</span>
            <button class="rc-sw ${d.daily ? 'on' : ''}" data-act="nd-speed-daily" role="switch"><i></i></button>
            <span class="spd2-note">开启后每天固定测一次，用来画曲线</span></div>
        </div>
      </section>
      <section class="spd3-card">
        <div class="spd3-hd"><span class="t">线路信息</span><span class="s">${link.speed_mbps ? link.speed_mbps + ' Mbps' : ''}</span></div>
        <div class="spd3-lines">
          <div class="spd2-setrow"><span class="spd2-setk">网口协商</span><b class="spd2-val">${link.speed_mbps ? link.speed_mbps + ' Mbps' : '未知'}</b></div>
          <div class="spd2-setrow"><span class="spd2-setk">签约带宽</span><span class="spd2-val mute">未填</span></div>
          <div class="spd2-setrow"><span class="spd2-setk">公网出口</span><b class="spd2-val">${esc(link.public_ip || '—')}</b></div>
          <div class="spd2-setrow"><span class="spd2-setk">运营商 / 本机</span><b class="spd2-val">— <span class="mute">${esc(link.local_ip || '')}</span></b></div>
        </div>
      </section>
    </div>
    <div class="spd3-grid2">
      <section class="spd3-card">
        <div class="spd3-hd"><span class="t">累计流量</span><span class="s">网卡统计 · ${new Date().toLocaleString('zh-CN', { hour12: false }).slice(5, 16)}</span></div>
        <div class="spd3-lines">
          <div class="spd2-setrow"><span class="spd2-setk">本次已传</span><b class="spd2-val">${(st.bytes || 0) > 0 ? fmtBytes(st.bytes) : '0 KB'}</b></div>
          <div class="spd2-setrow"><span class="spd2-setk">今日下行</span><b class="spd2-val">${fmtBytes(d.today_dl || 0)}</b></div>
          <div class="spd2-setrow"><span class="spd2-setk">今日上行</span><b class="spd2-val">${fmtBytes(d.today_ul || 0)}</b></div>
          <div class="spd2-setrow"><span class="spd2-setk">累计下行</span><b class="spd2-val">${fmtBytes((d.link || {}).rx_bytes || d.all_dl || 0)}</b></div>
          <div class="spd2-setrow"><span class="spd2-setk">累计上行</span><b class="spd2-val">${fmtBytes((d.link || {}).tx_bytes || d.all_ul || 0)}</b></div>
        </div>
        <div class="nd-note" style="margin-top:8px">「本次已传」是这一次测速跑出来的量；累计上下行是网卡开机以来的字节数。</div>
      </section>
      <section class="spd3-card">
        <div class="spd3-hd"><span class="t">近 14 天</span><span class="s">每天取最好的一次</span></div>
        ${seat}
        <div class="nd-blk"></div>
        <div class="spd3-hd"><span class="t">内网测速</span><span class="s">判断是宽带慢，还是网线 / 硬盘慢</span></div>
        <div class="nd-note">让手机或电脑连 NAS 测一次局域网速度。千兆内网应该跑到 110 MB/s 左右；只有 11 MB/s，问题在网线、交换机或客户端网卡。</div>
        <div class="spd2-setrow" style="margin-top:8px"><span class="spd2-setk">${esc(link.local_ip || '')}:5201</span>
          <button class="nd-btn" data-act="nd-lan-speed">启动服务</button></div>
      </section>
    </div>
  </div>`;
}

function ndGauge(st, unit) {
  const conv = (v) => (unit === 'MB/s' ? (v || 0) / 8 : (v || 0));
  const dl = conv(st.dl), ul = conv(st.ul);
  const maxScale = Math.max(100, Math.ceil(Math.max(conv(st.peak_dl), 1) / 50) * 50);
  const pctDl = Math.min(dl / maxScale, 1);
  const pctUl = Math.min(ul / maxScale, 1);
  const arc = (p) => `${(p * 75).toFixed(2)} 100`;
  let ticks = '';
  for (let i = 0; i <= 40; i++) {
    const a = (i / 40) * 270 * Math.PI / 180;
    const maj = i % 5 === 0;
    const r1 = maj ? 92 : 95, r2 = 100;
    const x1 = 120 + r1 * Math.cos(a), y1 = 120 + r1 * Math.sin(a);
    const x2 = 120 + r2 * Math.cos(a), y2 = 120 + r2 * Math.sin(a);
    ticks += `<line class="gtk${maj ? ' maj' : ''}" x1="${x1.toFixed(1)}" y1="${y1.toFixed(1)}" x2="${x2.toFixed(1)}" y2="${y2.toFixed(1)}"/>`;
  }
  return `<div class="spd3-gauge">
    <svg viewBox="0 0 240 240" class="spd3-gsvg">
      <defs>
        <linearGradient id="spd3Gdl" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#2563eb"/><stop offset="1" stop-color="#2563eb"/></linearGradient>
        <linearGradient id="spd3Gul" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#0f9d58"/><stop offset="1" stop-color="#0f9d58"/></linearGradient>
      </defs>
      <g>${ticks}</g>
      <circle class="spd3-track" cx="120" cy="120" r="100" stroke-width="12" pathLength="100" stroke-dasharray="75 100"></circle>
      <circle class="spd3-track inner" cx="120" cy="120" r="82" stroke-width="6" pathLength="100" stroke-dasharray="75 100"></circle>
      <circle class="spd3-arc ul" cx="120" cy="120" r="82" stroke-width="6" pathLength="100" stroke-dasharray="${arc(pctUl)}"></circle>
      <circle class="spd3-arc dl" cx="120" cy="120" r="100" stroke-width="12" pathLength="100" stroke-dasharray="${arc(pctDl)}"></circle>
    </svg>
    <div class="spd3-gtxt">
      <div class="glbl">${st.running ? (st.phase === 'upload' ? '上传中' : '下载中') : '就绪'}</div>
      <div class="grow dl"><i>↓</i><b>${dl.toFixed(1)}</b><span>${unit}</span></div>
      <div class="grow ul"><i>↑</i><b>${ul.toFixed(1)}</b><span>${unit}</span></div>
    </div>
  </div>`;
}

function ndSpeedChart(pts, peak) {
  const W = 600, H = 150;
  const max = Math.max(peak || 10, 10);
  const d = pts.map((p, i) => {
    const x = (i / Math.max(pts.length - 1, 1)) * W;
    const y = H - ((p[0] || 0) / max) * (H - 12);
    return `${i ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`;
  }).join(' ');
  return `<svg class="spd-chart-svg" viewBox="0 0 600 150" preserveAspectRatio="none" style="width:100%;height:150px">
    <path d="${d}" fill="none" stroke="#2563eb" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linejoin="round"/>
  </svg>`;
}

/* ================= 流量统计 ================= */

function ndTrafficView() {
  const d = S.ndTraffic || {};
  if (!d.running && !(d.total_dn || d.total_up)) {
    return `<div>
      <div class="nd-h" style="padding:2px 0 10px"><span class="nd-tag">已暂停</span>
        <span class="sp"></span><button class="nd-btn" data-act="nd-tf-toggle" data-on="1">开始统计</button></div>
      <div style="border:1px solid #f4f6f9;border-radius:12px;padding:14px 16px;background:#ffffff">
        <div style="font-size:13px;font-weight:600">流量统计还没有开启</div>
        <div class="nd-note" style="margin-top:6px">开启后从此刻开始累计上传 / 下载，并按网卡、进程分开记。<br>历史数据无法回溯 —— 之前跑过的流量不会凭空出现。</div>
        <button class="nd-btn primary" style="margin-top:10px" data-act="nd-tf-toggle" data-on="1">开始统计</button>
      </div>
    </div>`;
  }
  const rows = (d.procs || []).map((p) => `<div class="ndtf-row">
      <span class="ndtf-name">${esc(p.name)}</span>
      <span class="ndtf-num">↑ ${fmtBytes(p.up)}</span>
      <span class="ndtf-num">↓ ${fmtBytes(p.down)}</span>
    </div>`).join('') || '<div class="nd-empty">还没有进程级数据</div>';
  const hours = d.hourly || [];
  const map = {};
  hours.forEach((h) => { map[h.name] = (h.up || 0) + (h.down || 0); });
  const maxH = Math.max.apply(null, Object.values(map).concat([1]));
  const bars = Array.from({ length: 24 }, (_, i) => {
    const key = String(i).padStart(2, '0') + ':00';
    const t = map[key] || 0;
    const hh = Math.max((t / maxH) * 100, t > 0 ? 3 : 2);
    return `<div class="ndtf-bar" title="${key} ${fmtBytes(t)}"><i style="height:${hh}%;${t ? '' : 'background:#f4f6f9'}"></i><em>${i % 3 === 0 ? i : ''}</em></div>`;
  }).join('');
  return `<div>
    <div class="nd-h" style="padding:2px 0 10px">
      <span class="nd-tag ${d.running ? 'ok' : ''}">${d.running ? '正在统计' : '已暂停'}</span>
      <span class="nd-note">开始于 ${esc(d.since || '—')}</span>
      <span class="sp"></span>
      <button class="nd-btn" data-act="nd-tf-toggle" data-on="${d.running ? '0' : '1'}">${d.running ? '停止统计' : '继续统计'}</button>
    </div>
    <div class="ndtf-kpis">
      <div class="ndtf-kpi"><div class="k">今日上行</div><div class="v">${fmtBytes(d.today_up)}</div></div>
      <div class="ndtf-kpi"><div class="k">今日下行</div><div class="v">${fmtBytes(d.today_dn)}</div></div>
      <div class="ndtf-kpi"><div class="k">累计上行</div><div class="v">${fmtBytes(d.total_up)}</div></div>
      <div class="ndtf-kpi"><div class="k">累计下行</div><div class="v">${fmtBytes(d.total_dn)}</div></div>
    </div>
    <div class="nd-blk">
      ${ndSec({ text: '每小时流量', ico: ndSvg('<path d="M3 3v16a2 2 0 0 1 2 2h16"/>', 13) }, '上下行合计，按小时累计')}
      <div class="ndtf-bars">${bars}</div>
    </div>
    <div class="nd-blk">
      ${ndSec({ text: '谁在用流量', ico: ndSvg('<path d="M3 3v18h18"/><rect x="7" y="12" width="3" height="6"/>', 13) }, '按进程累计，从统计开始算')}
      <div class="ndtf-head"><span>进程</span><span>上行</span><span>下行</span></div>
      <div class="ndtf-rows">${rows}</div>
    </div>
  </div>`;
}

/* ================= 路由追踪 ================= */

function ndTraceView() {
  const n = ndState();
  const d = S.ndTrace;
  const hops = (d && d.hops) || [];
  const body = hops.length ? `<div class="ndtr-wrap">
    ${hops.map((h) => {
    const rtt = (h.rtt || []).length ? h.rtt[0] + ' ms' : '';
    const slow = parseFloat(rtt) > 200;
    return `<div class="ndtr-row">
        <span class="ndtr-n">${h.n}</span>
        <span class="ndtr-dot ${h.ip ? '' : 'off'}"></span>
        <span class="ndtr-ip mono ${h.ip ? '' : 'mute'}">${esc(h.ip || '* 无响应')}</span>
        <span class="ndtr-rtt ${slow ? 'slow' : ''}">${esc(rtt)}</span>
      </div>`;
  }).join('')}
  </div>` : `<div class="nd-empty">${d ? (d.error || '没有拿到任何一跳') : '填好目标地址，点「开始追踪」'}</div>`;
  return `<div>
    <div class="nd-h" style="padding-bottom:4px"><b>路由追踪</b><span>逐跳看路由，定位卡在哪一跳</span></div>
    <div class="itool-presets" style="display:flex;gap:6px;align-items:center;margin:8px 0 10px">
      <span class="nd-note">常用</span>
      ${[['192.168.1.1', '本机网关'], ['www.baidu.com', '百度'], ['223.5.5.5', '阿里 DNS']].map(([h, t]) =>
    `<button class="nd-btn sm" data-act="nd-trace-fill" data-host="${h}">${t}</button>`).join('')}
    </div>
    <div style="display:flex;gap:12px;flex-wrap:wrap;align-items:flex-end">
      <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">目标地址</span>
        <input class="nd-input" id="ndTraceHost" style="width:260px" value="${esc(n.trace.host)}"></label>
      <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">最大跳数</span>
        <input class="nd-input" id="ndTraceMax" type="number" min="1" max="30" style="width:150px" value="${n.trace.max}"></label>
    </div>
    <div class="nd-note" style="margin:10px 0 4px;background:#f4f6f9;padding:8px 10px;border-radius:6px">
      优先用 traceroute，没有再试 tracepath；最长 30 秒。中间几跳超时通常是运营商限制，不代表故障。</div>
    <button class="nd-btn primary" data-act="nd-trace-run">${d && d.running ? '追踪中…' : '开始追踪'}</button>
    ${body}
  </div>`;
}

/* ================= 局域网设备 ================= */

function ndLanView() {
  const d = S.ndLan || { devices: [] };
  const list = d.devices || [];
  const rows = list.map((x) => `<div class="ndlan-row">
      <span class="ndlan-ic">${ndSvg('<rect x="2" y="14" width="20" height="7" rx="2"/><path d="M12 14V8"/><path d="M8 8h8"/>', 15)}</span>
      <span class="ndlan-main"><b>${esc(x.name)}</b>${x.self ? '<em class="nd-tag">本机</em>' : ''}</span>
      <span class="ndlan-ip mono">${esc(x.ip)}</span>
      <span class="ndlan-mac mono">${esc(x.mac)}</span>
      <span class="ndlan-vendor">${esc(x.vendor)}</span>
      <span class="ndlan-chip ${x.online ? 'on' : ''}">${x.online ? '在线' : '离线'}</span>
    </div>`).join('');
  return `<div>
    <div class="nd-h" style="padding-bottom:8px">
      <b style="font-size:15px">${list.length}</b><span>台设备在线</span>
      <span class="sp"></span>
      ${d.scanning ? `<span class="nd-note">${ndSvg('<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>', 13)} 扫描中…</span>` : ''}
      <button class="nd-btn sm" data-act="nd-lan-scan" ${d.scanning ? 'disabled' : ''}>重新扫描</button>
    </div>
    <div class="itool-note" style="display:flex;gap:8px;align-items:center;background:#f4f6f9;border-radius:6px;padding:8px 10px;font-size:11.5px;color:var(--text-2)">
      <b style="font-size:12px">自动发现</b>
      <span>不用配；本面板靠 ARP 邻居表和反向解析去认设备，能认出多少算多少。</span>
    </div>
    <div class="nd-note" style="margin:8px 0 6px">名字优先用反向解析，其次标「未知设备」—— 那不是出错，是这台设备没自报名字。</div>
    ${rows ? `<div class="ndlan-head"><span></span><span>设备</span><span>IP</span><span>MAC</span><span>厂商</span><span>状态</span></div>${rows}`
      : `<div class="nd-empty">${d.scanning ? '正在扫描局域网，约 5 秒…' : '还没有扫描到设备'}</div>`}
  </div>`;
}

/* ================= 抓包 ================= */

function ndCapView() {
  const d = S.ndCap || { list: [], nics: [] };
  const n = ndState();
  const st = d.state || {};
  const nics = d.nics || [];
  const iface = nics.indexOf(n.cap.iface) >= 0 ? n.cap.iface : (nics[0] || '');
  const list = (d.list || []).map((c) => `<div class="ndcap-row">
      <span class="ndcap-name mono">${esc(c.name)}</span>
      <span class="ndcap-meta">${fmtBytes(c.size)} · ${c.pkts || 0} 个包 · ${c.secs || 0} 秒</span>
      <span class="ndcap-meta">${esc(c.at)}</span>
      <a class="nd-btn sm" href="${API_BASE}/api/nd/capture/dl?name=${encodeURIComponent(c.name)}" download>下载</a>
      <button class="nd-btn sm" data-act="nd-cap-del" data-name="${esc(c.name)}">删除</button>
    </div>`).join('') || `<div class="nd-empty">${d.list ? '还没抓过包。上面选好网卡点「开始抓包」，最多 30 秒。' : '正在读取…'}</div>`;
  return `<div>
    <div class="nd-h" style="padding-bottom:4px"><b>抓包</b><span>抓取网卡流量并保存为 pcap</span>
      <span class="sp"></span>${d.root ? '' : '<span class="nd-tag bad">需要 root</span>'}</div>
    <div style="margin-top:10px;display:flex;flex-direction:column;gap:10px;max-width:640px">
      <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">网卡</span>
        <select class="nd-input" id="ndCapIface">${nics.map((i) => `<option ${i === iface ? 'selected' : ''}>${esc(i)}</option>`).join('') || '<option>未找到网卡</option>'}</select></label>
      <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">过滤条件</span>
        <input class="nd-input" id="ndCapFilter" placeholder="留空抓全部，例如 tcp port 443" value="${esc(n.cap.filter)}"></label>
      <div style="display:flex;gap:12px;flex-wrap:wrap">
        <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">抓多久（秒）</span>
          <input class="nd-input" id="ndCapSecs" type="number" min="1" max="30" style="width:160px" value="${n.cap.secs}"></label>
        <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">最多多少个包</span>
          <input class="nd-input" id="ndCapPkts" type="number" min="1" max="20000" style="width:170px" value="${n.cap.pkts}"></label>
      </div>
      <div class="nd-note" style="background:#f4f6f9;border-radius:6px;padding:8px 10px">最长 30 秒。文件保存在数据目录 capture/ 下，可能比较大，用完记得清理。</div>
      <div style="display:flex;gap:10px;align-items:center">
        <button class="nd-btn primary" data-act="nd-cap-start" ${st.running ? 'disabled' : ''}>${st.running ? '正在抓包…' : '开始抓包'}</button>
        ${st.running ? `<button class="nd-btn" data-act="nd-cap-stop">停止</button>
          <span class="nd-note">已抓 ${st.pkts || 0} 个包 · 剩 ${st.left || 0} 秒</span>` : ''}
      </div>
      ${st.err ? `<div class="nd-err">${esc(st.err)}</div>` : ''}
    </div>
    <div class="nd-blk">
      ${ndSec({ text: '已抓的包', ico: ndSvg('<path d="M2 12h20"/><path d="m5 8 3 4-3 4"/><path d="m19 8-3 4 3 4"/>', 13) }, '抓过的包会列在这里，可以直接下载用 Wireshark 打开',
    `<button class="nd-btn sm" data-act="nd-cap-refresh">刷新</button>`)}
      <div class="cap-list">${list}</div>
    </div>
  </div>`;
}

/* ================= 其他工具 ================= */

function ndMoreView() {
  const n = ndState();
  const t = n.tools;
  const card = (id, title, desc, presets, fields, note, btn, res) => `<div class="nd-tool-blk">
    <div class="nd-h" style="padding-bottom:6px"><b>${title}</b></div>
    <div class="nd-note" style="min-height:16px">${desc}</div>
    <div style="display:flex;gap:6px;align-items:center;margin:8px 0 10px;flex-wrap:wrap">
      <span class="nd-note">常用</span>
      ${presets.map(([h, p, label]) => `<button class="nd-btn sm" data-act="nd-tool-fill" data-tool="${id}" data-host="${h}" data-port="${p || ''}">${label}</button>`).join('')}
    </div>
    <div style="display:flex;gap:10px;flex-wrap:wrap">${fields}</div>
    <div class="nd-note" style="margin-top:8px">${note}</div>
    <button class="nd-btn primary" style="margin-top:10px" data-act="nd-tool-run" data-tool="${id}">${btn}</button>
    ${res || ''}
  </div>`;
  const v = (k, dflt) => esc(t[k] == null ? dflt : t[k]);
  const res = (id) => {
    const r = t['res_' + id];
    if (!r) return '';
    const lines = r.lines ? `<div class="ndtool-lines">${r.lines.map((l) => `<div>${esc(l)}</div>`).join('')}</div>` : '';
    const rows = r.rows ? `<div class="ndtool-lines">${r.rows.map((x) => `<div><b>${esc(x.server)}</b> · ${x.err ? esc(x.err) : esc((x.ips || []).join(', '))} <span class="mute">${x.ms} ms</span></div>`).join('')}</div>` : '';
    return `<div class="ndtool-res">${lines}${rows}</div>`;
  };
  return `<div>
    <div class="nd-tools-hd" style="display:flex;align-items:baseline;gap:10px;flex-wrap:wrap;margin-bottom:12px">
      <b style="font-size:13px;font-weight:600">三个常用网络排查工具</b>
      <span class="nd-note">不知道填什么就点卡片上的「常用」按钮；跑完的结果会留在卡片里，下次进来还在。</span>
    </div>
    <div class="nd-tools-grid">
      ${card('port', '端口连通', '测端口通不通，本机查监听进程',
    [['127.0.0.1', '445', '本机 SMB 445'], ['127.0.0.1', '38090', '本面板 38090'], ['', '80', '网关 80']],
    `<label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">目标地址</span>
       <input class="nd-input" id="ndPortHost" style="width:170px" value="${v('port_host', '127.0.0.1')}"></label>
     <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">端口</span>
       <input class="nd-input" id="ndPortPort" style="width:100px" value="${v('port_port', '445')}"></label>
     <label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">协议</span>
       <select class="nd-input" id="ndPortProto"><option>TCP</option><option>UDP</option></select></label>`,
    '基本地地址时会顺带读 ss 判断有没有进程在监听；境外地址只测连通性，不会发送业务数据。', '开始检测', res('port'))}
      ${card('dns', 'DNS 解析', '查解析结果与 DNS 响应速度',
    [['www.baidu.com', '', '百度'], ['github.com', '', 'GitHub'], ['registry-1.docker.io', '', 'Docker Hub']],
    `<label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">域名</span>
       <input class="nd-input" id="ndDnsHost" style="width:100%" value="${v('dns_host', 'www.baidu.com')}"></label>`,
    '会同时问系统默认 DNS 和 阿里 / 腾讯 / 谷歌 三个公共 DNS，对比结果和耗时。', '开始检测', res('dns'))}
      ${card('v6', 'IPv6', '查 IPv6 连通与网卡 MTU',
    [['www.baidu.com', '', '百度']],
    `<label style="display:flex;flex-direction:column;gap:5px"><span class="nd-note">探测目标</span>
       <input class="nd-input" id="ndV6Host" style="width:100%" value="${v('v6_host', 'www.baidu.com')}"></label>`,
    '先看本机有没有 IPv6 地址并试连阿里公共 DNS，再读网卡 MTU。', '开始检测', res('v6'))}
    </div>
  </div>`;
}

/* ================= 页面 ================= */

PAGES.netdiag = async (view) => {
  const n = ndState();
  const want = ndTabFromHash();
  if (want && ND_TABS.some((t) => t[0] === want)) n.tab = want;
  clearInterval(S.ndTimer); S.ndTimer = null;
  view.innerHTML = `<div class="card nd-page nd-shell">
    <div class="nd-tabs" id="ndTabs"></div>
    <div class="nd-pane" id="ndPane"><div class="nd-empty">正在读取…</div></div>
  </div>`;

  const drawTabs = () => {
    const box = document.getElementById('ndTabs');
    if (!box) return;
    box.innerHTML = ND_TABS.map(([k, name, ic]) =>
      `<div class="tab ${n.tab === k ? 'active' : ''}" data-act="nd-tab" data-tab="${k}">${ndSvg(ic, 14)}${name}</div>`).join('');
  };
  const drawPane = () => {
    const box = document.getElementById('ndPane');
    if (!box) return;
    const map = { reach: ndReach, speed: ndSpeedView, traffic: ndTrafficView, trace: ndTraceView, lan: ndLanView, capture: ndCapView, more: ndMoreView };
    box.innerHTML = map[n.tab]();
  };
  const draw = () => { drawTabs(); drawPane(); };
  S.ndDraw = draw;
  drawTabs();

  const load = async () => {
    try {
      if (n.tab === 'reach') S.ndReach = await api('/api/nd/reach');
      else if (n.tab === 'speed') S.ndSpeed = await api('/api/nd/speed');
      else if (n.tab === 'traffic') S.ndTraffic = await api('/api/nd/traffic');
      else if (n.tab === 'lan') S.ndLan = await api('/api/nd/lan');
      else if (n.tab === 'capture') S.ndCap = await api('/api/nd/capture');
      else if (n.tab === 'more') { /* 结果留在 S.nd.tools */ }
      if (view.dataset.page !== 'netdiag' || !document.getElementById('ndPane')) return;
      drawPane();
    } catch (e) {
      const box = document.getElementById('ndPane');
      if (box) box.innerHTML = `<div class="nd-err">读取失败：${esc(e.message)}</div>`;
    }
  };

  await load();
  if (view.dataset.page !== 'netdiag') return;

  S.ndTimer = setInterval(() => {
    if (view.dataset.page !== 'netdiag' || document.hidden) return;
    if (n.tab === 'speed' || n.tab === 'lan' || n.tab === 'capture' || n.tab === 'traffic') load();
  }, 2000);
};

/* ================= 交互 ================= */

document.addEventListener('click', async (e) => {
  if (S.page !== 'netdiag') return;
  const el = e.target.closest('[data-act]');
  if (!el) return;
  const act = el.dataset.act || '';
  if (act.indexOf('nd-') !== 0) return;
  const n = ndState();

  if (act === 'nd-tab') {
    n.tab = el.dataset.tab;
    const h = '#/netdiag?tab=' + n.tab;
    if (location.hash !== h) history.replaceState(null, '', h);
    S.ndDraw && S.ndDraw();
    const v = document.getElementById('ndPane');
    if (v) v.innerHTML = '<div class="nd-empty">正在读取…</div>';
    // 切页签后立刻取一次数据
    e.preventDefault();
    const view = document.getElementById('view');
    if (view) {
      try {
        if (n.tab === 'reach') S.ndReach = await api('/api/nd/reach');
        if (n.tab === 'speed') S.ndSpeed = await api('/api/nd/speed');
        if (n.tab === 'traffic') S.ndTraffic = await api('/api/nd/traffic');
        if (n.tab === 'lan') S.ndLan = await api('/api/nd/lan?scan=1');
        if (n.tab === 'capture') S.ndCap = await api('/api/nd/capture');
        if (n.tab === 'trace') S.ndTrace = S.ndTrace || null;
      } catch (err) { toast(err.message); }
      S.ndDraw && S.ndDraw();
    }
    return;
  }

  if (act === 'nd-reach-run') {
    el.disabled = true;
    el.textContent = '检测中…';
    try {
      S.ndReach = await api('/api/nd/reach?run=1');
      S.ndDraw && S.ndDraw();
      toast('检测完成');
    } catch (err) { toast(err.message); }
    return;
  }

  if (act === 'nd-fix') {
    const mode = el.dataset.mode;
    if (mode === 'apply' && !confirm('把候选 IP 写进 /etc/hosts？写完会自动重新探测，不通可以还原。')) return;
    try {
      await api('/api/nd/reach/fix', { method: 'POST', body: JSON.stringify({ action: mode }) });
      S.ndReach = await api('/api/nd/reach');
      S.ndDraw && S.ndDraw();
      toast(mode === 'apply' ? '已写入并重新探测' : '已恢复系统默认解析');
    } catch (err) { toast(err.message); }
    return;
  }

  if (act === 'nd-speed-toggle') {
    const st = (S.ndSpeed || {}).state || {};
    el.disabled = true;
    try {
      if (st.running) await api('/api/nd/speed/stop', { method: 'POST' });
      else await api('/api/nd/speed/start?mode=' + ((st.mode || 'both')), { method: 'POST' });
      S.ndSpeed = await api('/api/nd/speed');
      S.ndDraw && S.ndDraw();
    } catch (err) { toast(err.message); el.disabled = false; }
    return;
  }
  if (act === 'nd-speed-mode') {
    S.ndSpeed.state.mode = el.dataset.mode;
    S.ndDraw && S.ndDraw();
    return;
  }
  if (act === 'nd-speed-unit') {
    S.ndSpeed.unit = el.dataset.unit;
    await api('/api/nd/speed/set', { method: 'POST', body: JSON.stringify({ unit: el.dataset.unit }) });
    S.ndDraw && S.ndDraw();
    return;
  }
  if (act === 'nd-speed-daily') {
    const on = !(S.ndSpeed || {}).daily;
    await api('/api/nd/speed/set', { method: 'POST', body: JSON.stringify({ daily: on }) });
    S.ndSpeed.daily = on;
    S.ndDraw && S.ndDraw();
    return;
  }
  if (act === 'nd-lan-speed') { toast('内网 iperf3 服务还没接，先用「带宽测速」看外网'); return; }

  if (act === 'nd-tf-toggle') {
    const on = el.dataset.on === '1';
    await api('/api/nd/traffic/ctl?on=' + (on ? '1' : '0'), { method: 'POST' });
    S.ndTraffic = await api('/api/nd/traffic');
    S.ndDraw && S.ndDraw();
    return;
  }

  if (act === 'nd-trace-fill') {
    n.trace.host = el.dataset.host;
    const i = document.getElementById('ndTraceHost');
    if (i) i.value = n.trace.host;
    return;
  }
  if (act === 'nd-trace-run') {
    const host = (document.getElementById('ndTraceHost') || {}).value || '';
    const max = (document.getElementById('ndTraceMax') || {}).value || 15;
    n.trace.host = host.trim();
    n.trace.max = Number(max) || 15;
    el.disabled = true;
    el.textContent = '追踪中…';
    try {
      S.ndTrace = await api('/api/nd/trace?host=' + encodeURIComponent(n.trace.host) + '&max=' + n.trace.max);
      S.ndDraw && S.ndDraw();
    } catch (err) { toast(err.message); S.ndDraw && S.ndDraw(); }
    return;
  }

  if (act === 'nd-lan-scan') {
    el.disabled = true;
    S.ndLan = await api('/api/nd/lan?scan=1');
    S.ndDraw && S.ndDraw();
    return;
  }

  if (act === 'nd-cap-start') {
    n.cap.iface = (document.getElementById('ndCapIface') || {}).value || '';
    n.cap.filter = (document.getElementById('ndCapFilter') || {}).value || '';
    n.cap.secs = Number((document.getElementById('ndCapSecs') || {}).value) || 10;
    n.cap.pkts = Number((document.getElementById('ndCapPkts') || {}).value) || 2000;
    try {
      await api('/api/nd/capture/start', {
        method: 'POST',
        body: JSON.stringify({ iface: n.cap.iface, filter: n.cap.filter, secs: n.cap.secs, pkts: n.cap.pkts }),
      });
      S.ndCap = await api('/api/nd/capture');
      S.ndDraw && S.ndDraw();
    } catch (err) { toast(err.message); }
    return;
  }
  if (act === 'nd-cap-stop') { await api('/api/nd/capture/stop', { method: 'POST' }); return; }
  if (act === 'nd-cap-refresh') { S.ndCap = await api('/api/nd/capture'); S.ndDraw && S.ndDraw(); return; }
  if (act === 'nd-cap-del') {
    if (!confirm('删除 ' + el.dataset.name + '？')) return;
    await api('/api/nd/capture/del?name=' + encodeURIComponent(el.dataset.name), { method: 'POST' });
    S.ndCap = await api('/api/nd/capture');
    S.ndDraw && S.ndDraw();
    return;
  }

  if (act === 'nd-tool-fill') {
    const id = el.dataset.tool;
    const h = el.dataset.host, p = el.dataset.port;
    if (id === 'port') {
      n.tools.port_host = h || '127.0.0.1';
      if (p) n.tools.port_port = p;
      const a = document.getElementById('ndPortHost'), b = document.getElementById('ndPortPort');
      if (a) a.value = n.tools.port_host;
      if (b && p) b.value = p;
    } else if (id === 'dns') {
      n.tools.dns_host = h;
      const a = document.getElementById('ndDnsHost');
      if (a) a.value = h;
    } else {
      n.tools.v6_host = h;
      const a = document.getElementById('ndV6Host');
      if (a) a.value = h;
    }
    return;
  }
  if (act === 'nd-tool-run') {
    const id = el.dataset.tool;
    el.disabled = true;
    const old = el.textContent;
    el.textContent = '检测中…';
    try {
      let r;
      if (id === 'port') {
        n.tools.port_host = (document.getElementById('ndPortHost') || {}).value || '127.0.0.1';
        n.tools.port_port = (document.getElementById('ndPortPort') || {}).value || '445';
        const proto = ((document.getElementById('ndPortProto') || {}).value || 'TCP').toLowerCase();
        r = await api('/api/nd/tool?tool=port_check&host=' + encodeURIComponent(n.tools.port_host) +
          '&port=' + encodeURIComponent(n.tools.port_port) + '&proto=' + proto);
      } else if (id === 'dns') {
        n.tools.dns_host = (document.getElementById('ndDnsHost') || {}).value || 'www.baidu.com';
        r = await api('/api/nd/tool?tool=dns_lookup&host=' + encodeURIComponent(n.tools.dns_host));
      } else {
        n.tools.v6_host = (document.getElementById('ndV6Host') || {}).value || 'www.baidu.com';
        r = await api('/api/nd/tool?tool=ipv6_mtu&host=' + encodeURIComponent(n.tools.v6_host));
      }
      n.tools['res_' + id] = r;
    } catch (err) { toast(err.message); }
    el.disabled = false;
    el.textContent = old;
    S.ndDraw && S.ndDraw();
    return;
  }
});

document.addEventListener('change', async (e) => {
  if (S.page !== 'netdiag') return;
  const t = e.target;
  if (t && t.dataset && t.dataset.act === 'nd-speed-dev') {
    await api('/api/nd/speed/set', { method: 'POST', body: JSON.stringify({ dev: t.value }) });
    toast('已切换出口网卡：' + (t.value || '系统默认路由'));
  }
});

/* XPanel · 各功能页面 */
'use strict';

/* ---------------- 一键体检 ---------------- */
const CK_ACTS = () =>
  '<button class="btn btn-sm" data-act="ck-ai">' + ico('spark', 13) + '让 AI 解读</button>' +
  '<button class="btn btn-sm" data-act="ck-report">' + ico('file', 13) + '生成验收报告</button>' +
  '<button class="btn btn-primary" data-act="checkup-run" id="ckRun">' + ico('play', 13) + '开始体检</button>';

PAGES.checkup = async (view) => {
  view.innerHTML = pageHead('一键体检', '正在读取上次体检结果…', CK_ACTS()) +
    '<div id="ckBody"><div class="card"><div class="empty">正在读取上次体检结果…</div></div></div>';
  const d = await api('/api/checkup');
  if (view.dataset.page !== 'checkup') return;
  S.checkup = d.report;
  S.ckHistory = d.history || [];
  if (S.ckOnly == null) S.ckOnly = true;
  drawCheckup(d.report, d.history || []);
};

function ckStatColor(status) {
  return status === 'pass' ? 'var(--success)' : status === 'warn' ? 'var(--warn)' : 'var(--brand)';
}

function ckStatText(g) {
  if (g.status === 'pass') return '全部通过';
  const warn = g.issues.filter((i) => i.level !== 'info').length;
  if (warn) return '需关注';
  return g.issues.length + ' 项提示';
}

function ckRing(score, color) {
  const C = 2 * Math.PI * 34;
  const len = (C * clamp(score, 0, 100)) / 100;
  return `<div class="ck-ring">
    <svg viewBox="0 0 80 80" width="94" height="94" aria-hidden="true">
      <circle cx="40" cy="40" r="34" fill="none" stroke="#eef0f4" stroke-width="6"/>
      <circle cx="40" cy="40" r="34" fill="none" stroke="${color}" stroke-width="6" stroke-linecap="round"
        stroke-dasharray="${len.toFixed(1)} ${(C - len).toFixed(1)}" transform="rotate(-90 40 40)"/>
    </svg>
    <div class="ck-ring-in"><div class="ck-ring-num"><span>${score}</span><small>分</small></div></div>
  </div>`;
}

function drawCheckup(rep, history) {
  const box = $('#ckBody');
  if (!box) return;
  const sub = document.querySelector('.sf-bar .sf-11');
  if (!rep) {
    if (sub) sub.textContent = '还没有体检记录';
    box.innerHTML = '<div class="card"><div class="empty" style="padding:64px 0;line-height:2">还没有体检过' +
      '<br><span class="tiny muted">点右上角「开始体检」，会检查硬盘、系统、安全、数据与应用五个方面</span></div></div>';
    return;
  }
  if (sub) sub.textContent = '上次检查 ' + fmtTime(rep.time) + ' · ' + rep.checks + ' 项检查';

  const color = rep.level === 'pass' ? 'var(--success)' : rep.level === 'warn' ? 'var(--warn)' : 'var(--danger)';
  const focus = rep.focus || [];
  const groups = rep.groups || [];

  box.innerHTML = `
    <div class="ck-summary">
      <div class="ck-summary-l">${ckRing(rep.score, color)}<div class="ck-ring-lv" style="color:${color}">${esc(rep.level_text)}</div></div>
      <div class="ck-summary-r">
        <div class="ck-sum-title">${rep.warns ? '需要关注 ' + rep.warns + ' 项' : '没有需要关注的问题'}</div>
        <div class="ck-sum-sub">共 ${rep.checks} 项检查 · ${rep.warns} 项关注 · ${rep.infos} 项提示</div>
        <div class="ck-chips">${focus.map((i) =>
          `<span class="ck-chip ${i.level}"><i></i>${esc(i.name)}</span>`).join('')}</div>
      </div>
    </div>

    <div class="ck-grid">
      ${groups.map((g) => `
        <div class="ck-card">
          <div class="ck-card-h">
            <span class="ck-card-ic" style="color:${ckStatColor(g.status)}">${ico(g.icon === 'grid' ? 'grid' : g.icon, 14)}</span>
            <span class="ck-card-name">${esc(g.name)}</span>
            <span class="ck-card-st" style="color:${ckStatColor(g.status)}">${ckStatText(g)}</span>
          </div>
          <div class="ck-card-score" style="color:${g.status === 'pass' ? 'var(--text)' : ckStatColor(g.status)}">${g.score}</div>
          <div class="ck-bar"><i style="width:${g.score}%;background:${ckStatColor(g.status)}"></i></div>
          <div class="ck-card-note">${esc(g.status === 'pass' ? '全部通过' : (g.note || ''))}</div>
        </div>`).join('')}
    </div>

    <div class="ck-sheet">
    <div class="ck-panel">
      <div class="ck-panel-h">
        <div class="ck-panel-ht">${ico('checkup', 14)}<b>检查明细</b><span class="ck-panel-sub">按项目分组，只展示要点</span></div>
        <label class="ck-switch"><input type="checkbox" id="ckOnly" data-act="ck-only"${S.ckOnly ? ' checked' : ''}><span>只看有问题的</span></label>
      </div>
      <div class="ck-groups">${drawCkGroups(groups)}</div>
    </div>

    ${(rep.fixes || 0) > 0 ? `<div class="ck-panel">
      <div class="ck-panel-h">
        <div class="ck-panel-ht">${ico('bolt', 14)}<b>可以顺手处理的 ${rep.fixes} 项</b><span class="ck-panel-sub">都不会自动执行，点一下才动，每项只要顺手的一条</span></div>
        <button class="btn btn-primary btn-sm" data-act="ck-plan">查看处理方式</button>
      </div>
      <div class="ck-groups">${drawCkTodo(groups)}</div>
    </div>` : ''}

    <div class="ck-panel">
      <div class="ck-panel-h">
        <div class="ck-panel-ht">${ico('chart', 14)}<b>体检分数趋势</b><span class="ck-panel-sub">两次体检就能看到变化，每天跑一次最直观</span></div>
      </div>
      <div class="ck-trend">${ckTrend(history)}</div>
    </div>

    <div class="ck-panel">
      <div class="ck-panel-h">
        <div class="ck-panel-ht">${ico('info', 14)}<b>环境体检</b><span class="ck-panel-sub">体检结果对不对，用这条数据做校验</span></div>
        <button class="btn btn-sm" data-act="ck-env" id="ckEnvBtn">展开</button>
      </div>
      <div id="ckEnv" hidden class="ck-env"></div>
    </div>
    </div>`;
}

function drawCkGroups(groups) {
  // 只列有可展示项的组；开关打开时连提示项一起过滤掉，全通过的组不再占位
  const rows = [];
  for (const g of groups) {
    const list = (g.issues || []).filter((i) => !S.ckOnly || i.level !== 'info');
    if (list.length) rows.push({ g, list });
    else if (!S.ckOnly) rows.push({ g, list: [] });
  }
  if (!rows.length) return '<div class="ck-row ck-row-empty">当前没有需要关注的项</div>';

  return rows.map(({ g, list }) => {
    const folded = (S.ckFold || {})[g.key];
    const nWarn = list.filter((i) => i.level !== 'info').length;
    const nInfo = list.length - nWarn;
    const tags = (nWarn ? `<span class="ck-tag warn">${nWarn} 项关注</span>` : '') +
      (nInfo ? `<span class="ck-tag info">${nInfo} 项提示</span>` : '');
    return `<div class="ck-group">
      <div class="ck-group-h" data-act="ck-toggle" data-key="${g.key}">
        <span class="ck-g-ic" style="color:${ckStatColor(g.status)}">${ico(g.icon, 14)}</span>
        <b>${esc(g.name)}</b>${tags}
        <span class="grow"></span>
        <span class="ck-fold">${folded ? '展开' : '收起'} ${folded ? ico('down', 12) : ico('up', 12)}</span>
      </div>
      ${folded ? '' : `<div class="ck-group-body">${list.length ? list.map((i) => `
        <div class="ck-row">
          <span class="ck-dot ${i.level}"></span>
          <div class="grow"><div class="ck-row-t">${esc(i.name)}</div>
          <div class="ck-row-d">${esc(i.desc)}</div></div>
          ${i.page ? `<span class="ck-go" data-act="nav" data-page="${i.page}">前往：</span>` : ''}
        </div>`).join('') : '<div class="ck-row ck-row-empty">这一组全部通过</div>'}</div>`}
    </div>`;
  }).join('');
}

function drawCkTodo(groups) {
  const rows = [];
  for (const g of groups) for (const i of (g.issues || [])) if (i.level !== 'info' && i.page) rows.push({ g, i });
  return rows.slice(0, 4).map(({ g, i }) => `
    <div class="ck-row">
      <span class="ck-dot ${i.level}"></span>
      <div class="grow"><div class="ck-row-t">${esc(i.name)}</div>
      <div class="ck-row-d">${esc(g.name)} · ${esc(i.desc)}</div></div>
      <span class="ck-go" data-act="nav" data-page="${i.page}">前往处理：</span>
    </div>`).join('') || '<div class="ck-row ck-row-empty">没有可以顺手处理的项</div>';
}

function ckTrend(history) {
  const list = (history || []).slice(0, 14).reverse();
  if (list.length < 2) {
    return '<div class="ck-trend-empty">再体检一次就能连成线<br><span class="tiny muted">每天只跑一次，明天再来就能看到走向</span></div>';
  }
  const w = 860, h = 120, pad = 10;
  const scores = list.map((x) => x.score);
  const lo = Math.max(0, Math.min.apply(null, scores) - 3);
  const hi = Math.min(100, Math.max.apply(null, scores) + 3);
  const span = Math.max(1, hi - lo);
  const pt = list.map((x, i) => [
    pad + (i * (w - pad * 2)) / (list.length - 1),
    h - pad - ((x.score - lo) / span) * (h - pad * 2),
  ]);
  const line = pt.map((p, i) => (i ? 'L' : 'M') + p[0].toFixed(1) + ' ' + p[1].toFixed(1)).join(' ');
  const area = line + ' L' + pt[pt.length - 1][0].toFixed(1) + ' ' + (h - pad) + ' L' + pt[0][0].toFixed(1) + ' ' + (h - pad) + ' Z';
  return `<svg viewBox="0 0 ${w} ${h}" preserveAspectRatio="none" class="ck-trend-svg">
    <path d="${area}" fill="var(--brand)" opacity="0.07"/>
    <path d="${line}" fill="none" stroke="var(--brand)" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/>
    ${pt.map((p, i) => `<circle cx="${p[0].toFixed(1)}" cy="${p[1].toFixed(1)}" r="3" fill="#fff" stroke="var(--brand)" stroke-width="2"><title>${fmtTime(list[i].time)} · ${list[i].score} 分</title></circle>`).join('')}
  </svg>
  <div class="ck-trend-foot"><span>${fmtTime(list[0].time)}</span><span>最近 ${list.length} 次 · 最新 ${list[list.length - 1].score} 分</span><span>${fmtTime(list[list.length - 1].time)}</span></div>`;
}

function ckReportText(rep) {
  const L = [];
  L.push('# XPanel · 一键体检验收报告');
  L.push('');
  L.push('- 检查时间：' + fmtTime(rep.time));
  L.push('- 总分：' + rep.score + ' 分（' + rep.level_text + '）');
  L.push('- 检查项：' + rep.checks + ' 项，关注 ' + rep.warns + ' 项，提示 ' + rep.infos + ' 项');
  L.push('- 耗时：' + rep.duration);
  L.push('');
  L.push('## 五维评分');
  L.push('');
  L.push('| 维度 | 得分 | 状态 | 检查项 |');
  L.push('| --- | --- | --- | --- |');
  for (const g of rep.groups || []) {
    L.push('| ' + g.name + ' | ' + g.score + ' | ' + ckStatText(g) + ' | ' + g.passed + '/' + g.total + ' |');
  }
  L.push('');
  L.push('## 检查明细');
  for (const g of rep.groups || []) {
    L.push('');
    L.push('### ' + g.name + '（' + g.score + ' 分）');
    if (!(g.issues || []).length) { L.push('- 全部通过'); continue; }
    for (const i of g.issues) {
      L.push('- [' + (i.level === 'info' ? '提示' : '关注') + '] **' + i.name + '** — ' + i.desc);
    }
  }
  L.push('');
  L.push('> 由XPanel自动生成，数据全部取自本机。');
  return L.join('\n');
}

function downloadText(name, text) {
  const blob = new Blob([text], { type: 'text/markdown;charset=utf-8' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = name;
  document.body.appendChild(a);
  a.click();
  setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 1000);
}


/* ---------------- 网络连接 ---------------- */
PAGES.network = async (view) => {
  const load = async () => {
    const d = await api('/api/network');
    if (view.dataset.page !== 'network') return;
    S.data.network = d;
    drawNetwork(d);
  };
  view.innerHTML = pageHead('网络连接', '网卡状态、速率、监听端口与活跃连接') + '<div id="netBody"><div class="card"><div class="empty">正在读取…</div></div></div>';
  await load();
  S.timer = setInterval(() => {
    if (view.dataset.page !== 'network') return;
    load().catch(() => {});
  }, 4000);
};

function drawNetwork(d) {
  const box = $('#netBody');
  if (!box) return;
  box.innerHTML = `
    <div class="stat-grid sec">
      ${statCard('下行速率', fmtBytes(d.rx).split(' ')[0], ' ' + fmtBytes(d.rx).split(' ')[1] + '/s', '累计接收 ' + fmtBytes(d.total_rx), 'down')}
      ${statCard('上行速率', fmtBytes(d.tx).split(' ')[0], ' ' + fmtBytes(d.tx).split(' ')[1] + '/s', '累计发送 ' + fmtBytes(d.total_tx), 'upload')}
      ${statCard('网卡', String((d.ifaces || []).length), '个', '默认网关 ' + d.gateway, 'ethernet')}
      ${statCard('活跃连接', String(d.conn_cnt || 0), '条', '监听端口 ' + d.listen_cnt + ' 个', 'activity')}
    </div>
    <div class="grid sec" style="grid-template-columns:repeat(auto-fill,minmax(320px,1fr))">
      ${(d.ifaces || []).map((i) => `
        <div class="card">
          <div class="row between"><div class="row">${ico(i.kind === 'wifi' ? 'wifi' : i.kind === 'bridge' || i.kind === 'veth' ? 'layers' : 'ethernet', 15)}
            <b style="font-size:14px">${esc(i.name)}</b>
            <span class="chip ${i.state === 'up' ? 'ok' : 'plain'}">${i.state === 'up' ? '已连接' : esc(i.state)}</span></div>
            <span class="tiny muted">${esc(i.kind)}</span></div>
          <div style="margin-top:10px">
            ${kvRow('IPv4', i.ip ? `<span class="mono">${esc(i.ip)}</span>` : '未分配')}
            ${kvRow('MAC', `<span class="mono tiny">${esc(i.mac || '—')}</span>`)}
            ${kvRow('速率', (i.speed || '未知') + ' · ↓' + fmtRate(i.rx_rate) + ' ↑' + fmtRate(i.tx_rate))}
            ${kvRow('累计', '↓' + fmtBytes(i.rx_bytes) + ' · ↑' + fmtBytes(i.tx_bytes))}
          </div>
          <div class="bar" style="margin-top:10px"><i style="width:${clamp((i.rx_rate / (1024 * 1024)) * 30, 0, 100)}%"></i></div>
        </div>`).join('')}
    </div>
    <div class="card sec">
      <div class="row between" style="margin-bottom:10px"><b style="font-size:14px">监听端口</b>
        <span class="tiny muted">网关 ${esc(d.gateway)} · DNS ${esc((d.dns || []).join(', ') || '—')}</span></div>
      <table class="tb"><thead><tr><th>端口</th><th>协议</th><th>监听地址</th><th>进程</th></tr></thead><tbody>
        ${(d.ports || []).slice(0, 40).map((p) => `<tr><td class="mono">${esc(p.port)}</td><td>${esc(p.proto)}</td>
          <td class="mono">${esc(p.addr)}</td><td>${esc(p.process || '—')}</td></tr>`).join('') || '<tr><td colspan="4" class="empty">没有监听端口</td></tr>'}
      </tbody></table>
    </div>
    <div class="card sec">
      <div class="row between" style="margin-bottom:10px"><b style="font-size:14px">已建立的连接</b><span class="tiny muted">${(d.conns || []).length} 条</span></div>
      <table class="tb"><thead><tr><th>本地地址</th><th>对端地址</th><th>状态</th></tr></thead><tbody>
        ${(d.conns || []).slice(0, 20).map((c) => `<tr><td class="mono">${esc(c.local)}</td><td class="mono">${esc(c.remote)}</td>
          <td><span class="chip ok">${esc(c.state)}</span></td></tr>`).join('') || '<tr><td colspan="3" class="empty">暂无活跃连接</td></tr>'}
      </tbody></table>
    </div>`;
}

/* ---------------- 网络工具 ---------------- */
PAGES.netdiag = async (view) => {
  S.diagTab = S.diagTab || 'ping';
  const d = await api('/api/netdiag');
  const tabs = [['ping', '连通测试'], ['port', '端口探测'], ['dns', 'DNS 解析'], ['trace', '路由追踪']];
  view.innerHTML = pageHead('网络工具', '不装任何东西，直接用系统自带的命令测', '') + `
    <div class="panel" style="border-radius:0 0 8px 8px;border-top:none"><div class="panel-body">
      <div class="tabs">${tabs.map(([k, n]) => `<div class="tab ${S.diagTab === k ? 'active' : ''}" data-act="diag-tab" data-tab="${k}">${n}</div>`).join('')}</div>
      <div class="row wrap" style="gap:10px">
        <input class="inp grow" id="diagTarget" placeholder="${S.diagTab === 'port' ? '地址:端口，例如 172.16.10.127:5666' : S.diagTab === 'dns' ? '域名，例如 fnos.com' : '主机或 IP，例如 223.5.5.5'}" value="${esc(S.diagTarget || '')}">
        <button class="btn btn-primary" data-act="diag-run">${ico('play', 14)}开始</button>
      </div>
      <div class="row wrap tiny muted" style="margin-top:10px;gap:6px">
        <span>常用：</span>
        ${[['223.5.5.5', '阿里 DNS'], ['1.1.1.1', 'Cloudflare'], [d.gateway || '192.168.1.1', '网关'], ['www.baidu.com', '百度']]
      .map(([t, n]) => `<span class="chip plain" style="cursor:pointer" data-act="diag-fill" data-v="${esc(t)}">${esc(n)}</span>`).join('')}
      </div>
      <div id="diagOut" style="margin-top:14px"></div>
    </div></div>`;
  if (S.diagResult) drawDiag(S.diagResult);
};

function drawDiag(r) {
  const box = $('#diagOut');
  if (!box) return;
  if (!r) { box.innerHTML = '<div class="empty">选择上面的工具，填好目标后点「开始」</div>'; return; }
  box.innerHTML = `
    <div class="row between" style="margin-bottom:8px">
      <b style="font-size:13px">${esc(r.title || '结果')}</b>
      <span class="tiny muted">${r.ok ? '<span class="chip ok">成功</span>' : '<span class="chip danger">失败</span>'} ${esc(r.elapsed || '')}</span>
    </div>
    <div class="pre">${esc((r.lines || []).join('\n') || r.error || '无输出')}</div>`;
}

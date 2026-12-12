/* 威胁防护：安全总览 / 扫描与隔离 / 实时防护 / 变化时间线
   结构对齐参考应用（牛管家），数据全部来自本机。 */

const SEC_TABS = [
  ['overview', '安全总览', 'shield'],
  ['scan', '扫描与隔离', 'scan'],
  ['realtime', '实时防护', 'activity'],
  ['timeline', '变化时间线', 'clock'],
];

function secTabFromHash() {
  const q = (location.hash.split('?')[1] || '');
  return new URLSearchParams(q).get('tab') || '';
}

PAGES.security = async (view) => {
  const cur = secTabFromHash() || S.secTab || 'overview';
  S.secTab = cur;
  view.innerHTML = `<div class="ts-tabs">${SEC_TABS.map(([k, n, ic]) => `
    <div class="ts-tab ${k === cur ? 'on' : ''}" data-act="sec-tab" data-tab="${k}">${ico(ic, 13)}${n}</div>`).join('')}
  </div><div id="secBody" class="ts-body"><div class="empty">正在检查…</div></div>`;
  if (cur === 'overview') return drawSecOverview();
  if (cur === 'scan') return drawSecScan();
  if (cur === 'realtime') return drawSecRealtime();
  return drawSecTimeline();
};

function secGuard() { return S.page === 'security' && !!$('#secBody'); }

/* ---------------- 安全总览 ---------------- */

function secRing(score, color) {
  const C = 2 * Math.PI * 36;
  const len = (C * Math.max(0, Math.min(100, score))) / 100;
  return `<div class="ts-ring">
    <svg viewBox="0 0 88 88" width="104" height="104" aria-hidden="true">
      <circle cx="44" cy="44" r="36" fill="none" stroke="#f4f6f9" stroke-width="9"/>
      <circle cx="44" cy="44" r="36" fill="none" stroke="${color}" stroke-width="9" stroke-linecap="round"
        stroke-dasharray="${len.toFixed(1)} ${(C - len).toFixed(1)}" transform="rotate(-90 44 44)"/>
    </svg>
    <div class="ts-ring-in"><div class="ts-ring-num"><span>${score}</span></div><div class="ts-ring-lb">安全分</div></div>
  </div>`;
}

function secDoor(d) {
  const st = d.status === 'bad' ? 'bad' : d.status === 'warn' ? 'warn' : 'ok';
  return `<div class="ts-door ${st}">
    <div class="ts-door-h">
      <div class="grow"><b>${esc(d.name)}</b><div class="ts-door-s">${esc(d.sub)}</div></div>
      <span class="ts-badge ${st}">${esc(d.badge)}</span>
    </div>
    <div class="ts-door-body">
      ${(d.items || []).map((i) => `<div class="ts-drow">
        <span class="ts-dot ${i.level}"></span><span class="grow ts-dt">${esc(i.text)}</span>
        <span class="ts-dr">${esc(i.right)}</span></div>`).join('') ||
      '<div class="ts-drow"><span class="ts-dot ok"></span><span class="grow ts-dt">没有需要看的项</span></div>'}
    </div>
  </div>`;
}

function secIssueRow(it, ignored) {
  const ic = it.level === 'danger' ? 'alert' : it.level === 'warn' ? 'alert' : 'info';
  return `<div class="ts-issue">
    <span class="ts-ico ${it.level}">${ico(ic, 13)}</span>
    <div class="grow">
      <div class="ts-issue-t">${esc(it.title)}</div>
      <div class="ts-issue-d">${esc(it.desc)}</div>
    </div>
    <div class="ts-issue-a">
      <button class="ts-link" data-act="sec-cmd" data-id="${esc(it.id)}">看命令</button>
      ${it.auto && !ignored ? `<button class="btn btn-primary btn-sm" data-act="sec-fix" data-id="${esc(it.id)}">帮我改</button>` : ''}
      ${ignored
        ? `<button class="ts-link" data-act="sec-unignore" data-id="${esc(it.id)}">恢复</button>`
        : `<button class="ts-link" data-act="sec-ignore" data-id="${esc(it.id)}">忽略</button>`}
    </div>
  </div>`;
}

async function drawSecOverview() {
  const d = await api('/api/sec/overview');
  if (!secGuard()) return;
  S.sec = d;
  const color = d.score >= 90 ? 'var(--success)' : d.score >= 70 ? '#d98324' : 'var(--danger)';
  const list = S.secIgnored ? d.ignored : d.issues;
  const box = $('#secBody');
  box.innerHTML = `
    <div class="ts-hero">
      ${secRing(d.score, color)}
      <div class="ts-hero-r">
        <div class="ts-hero-t"><b>${esc(d.title)}</b>
          <button class="btn btn-sm" data-act="sec-recheck">重新体检</button></div>
        <div class="ts-hero-sub">对外监听 ${d.ports} 个端口。</div>
        <div class="ts-nums">
          <div><b>${d.ports}</b><span>对外监听端口</span></div>
          <div><b class="${d.failed ? 'warn' : 'ok'}">${d.failed}</b><span>近 24h 失败登录</span></div>
          <div><b>${d.quarantine}</b><span>隔离区文件</span></div>
          <div><b>${d.banned}</b><span>封禁中的 IP</span></div>
        </div>
      </div>
      <div class="ts-hero-tr">趋势：${(d.trend || []).length ? '最近 ' + d.trend.length + ' 次' : '今天是第一天，明天开始画曲线'}</div>
    </div>
    <div class="ts-doors">${(d.doors || []).map(secDoor).join('')}</div>
    <div class="ts-sheet">
      <div class="ts-list-h">
        <span class="ts-pill ${S.secIgnored ? '' : 'on'}" data-act="sec-list" data-mode="pending">待处理 ${d.issues.length}</span>
        <span class="ts-pill ${S.secIgnored ? 'on' : ''}" data-act="sec-list" data-mode="ignored">已忽略 ${d.ignored.length}</span>
        <span class="grow"></span>
        <span class="ts-formula">100 − 建议 ${d.issues.length}×5 = ${d.score}</span>
      </div>
      <div class="ts-issues">${list.length ? list.map((it) => secIssueRow(it, S.secIgnored)).join('')
        : `<div class="ts-empty-sm">${S.secIgnored ? '还没有忽略任何项' : '没有待处理的问题'}</div>`}</div>
    </div>
    <div class="ts-fold">
      <div class="ts-fold-h">
        <span class="ts-ico ${d.realtime.enabled ? 'ok' : 'warn'}">${ico('shield', 13)}</span>
        <b>实时防护${d.realtime.enabled ? '已开启' : '未开启'}</b>
        <span class="ts-fold-s">${d.realtime.enabled ? '正在盯 ' + d.watching + ' 个存储空间，命中特征立刻隔离' : '计划扫描是一天一次，实时防护补的是“刚下载就发现”'}</span>
        <span class="grow"></span>
        <button class="btn btn-sm" data-act="sec-tab" data-tab="realtime">展开</button>
      </div>
    </div>
    <div class="ts-sheet">
      <div class="ts-sec-h">最近发生了什么</div>
      ${(d.events || []).length ? (d.events || []).map((e) => `
        <div class="ts-ev"><span class="ts-dot danger"></span>
          <div class="grow"><div class="ts-dt">${esc(e.rule)} · ${esc(e.path)}</div>
          <div class="tiny muted">${fmtTime(e.time)}</div></div>
        </div>`).join('')
        : `<div class="ts-empty"><span class="ts-empty-ic">${ico('check', 18)}</span>
            <b>还没有安全事件</b><div class="tiny muted">拦下威胁、封禁 IP、完成扫描后都会出现在这里。</div></div>`}
    </div>`;
}

/* ---------------- 扫描与隔离 ---------------- */

function ruleGroups(rules) {
  const m = new Map();
  for (const r of rules) {
    if (!m.has(r.group)) m.set(r.group, []);
    m.get(r.group).push(r);
  }
  return m;
}

async function drawSecScan() {
  const d = await api('/api/sec/scan');
  if (!secGuard()) return;
  S.secScan = d;
  if (S.secRulesOpen === undefined) S.secRulesOpen = true;
  const groups = ruleGroups(d.rules || []);
  const st = d.stats || {};
  const sel = S.secSpaces || (d.spaces || []).map((s) => s.path);
  const total = (d.spaces || []).reduce((a, s) => a + (sel.includes(s.path) ? s.total : 0), 0);
  const used = (d.spaces || []).reduce((a, s) => a + (sel.includes(s.path) ? s.total - s.free : 0), 0);

  const ruleRows = Array.from(groups.entries()).map(([g, list]) => `
    <div class="ts-rule-g">${esc(g)}（${list.length}）</div>
    ${list.map((r) => `<div class="ts-rule"><span class="ts-rule-n">${esc(r.name)}</span>
      <code>${esc(r.expr)}</code></div>`).join('')}`).join('');

  $('#secBody').innerHTML = `
    <div class="ts-panel">
      <div class="ts-panel-h">
        <div class="grow">
          <div class="ts-h1">病毒与威胁扫描</div>
          <div class="tiny muted">本机内置特征库 v1.0 · ${st.webshell || 0} 条 webshell 特征 ·
            ${(st.suffix || 0) + (st.note || 0)} 条可疑后缀与勒索名 · ${st.disguise || 0} 条伪装扩展名
            <a class="ts-link" data-act="sec-rules">${S.secRulesOpen ? '收起规则' : '展开规则'}</a></div>
        </div>
        <div class="ts-acts">
          <button class="btn btn-sm" data-act="sec-plan">扫描计划</button>
          <button class="btn btn-primary btn-sm" data-act="sec-scan">${d.last_scan ? '立即扫描' : '立即扫描'}</button>
        </div>
      </div>
      <div class="ts-note">扫描是对 NAS 场景的定向检测（webshell / 勒索 / 伪装文件），不是通用病毒库。ClamAV 的百万级库主要针对传统 Windows 病毒，NAS 上能碰到的很少，所以只作为可选的补充检测（当前版本使用内置引擎）。</div>
      ${S.secRulesOpen ? `<div class="ts-code">${ruleRows}</div>` : ''}
      ${(d.findings || []).length ? `
        <div class="ts-find-h"><b>扫描发现 ${d.findings.length} 个可疑文件</b>
          <span class="tiny muted">${d.last_scan ? fmtTime(d.last_scan) + ' 扫描' : ''}</span></div>
        <div class="ts-finds">${d.findings.map((f) => `
          <div class="ts-find">
            <span class="ts-ico ${f.level === 'danger' ? 'danger' : 'warn'}">${ico('file', 13)}</span>
            <div class="grow"><div class="ts-issue-t">${esc(f.name)}</div>
              <div class="ts-issue-d">${esc(f.path)} · ${fmtBytes(f.size)} · ${esc(f.rule)}</div></div>
            <div class="ts-issue-a">
              <button class="btn btn-sm btn-danger" data-act="sec-take" data-id="${f.id}">隔离</button>
              <button class="ts-link" data-act="sec-drop" data-id="${f.id}">放过</button>
            </div>
          </div>`).join('')}</div>` : ''}
      <div class="ts-row">
        <span class="ts-row-k">扫描范围</span>
        <div class="ts-row-v">${(d.spaces || []).map((s) => `
          <label class="ts-check"><input type="checkbox" data-act="sec-space" data-path="${esc(s.path)}" ${sel.includes(s.path) ? 'checked' : ''}>
          ${esc(s.label)} <span class="tiny muted">${fmtBytes(s.total)} · 剩 ${fmtBytes(s.free)}</span></label>`).join('')
      || '<span class="tiny muted">没有可扫描的存储空间</span>'}</div>
      </div>
      <div class="ts-kv-list">
        <div class="ts-kv"><span>扫描计划</span><b class="warn">未开启 · 只能手动点「立即扫描」</b></div>
        <div class="ts-kv"><span>敏感特征</span><b>${d.last_scan ? '已扫描 ' + (d.scan_files || 0) + ' 个文件' : '尚未扫描'}</b></div>
        <div class="ts-kv"><span>文件指纹</span><b>${d.last_scan ? fmtTime(d.last_scan) : '尚未扫描'}</b></div>
        <div class="ts-kv"><span>上次结果</span><b class="${!d.last_scan || (d.findings || []).length ? 'warn' : ''}">${!d.last_scan ? '还没扫过'
      : ((d.findings || []).length ? '发现 ' + d.findings.length + ' 个可疑文件，见上方列表'
        : (d.scan_hits ? '命中 ' + d.scan_hits + ' 个，已全部处理' : '未发现可疑文件'))}</b></div>
      </div>
      <div class="tiny muted" style="margin-top:10px">扫描只读不删，发现问题会列在上面，由你决定隔离还是放过。</div>
    </div>
    <div class="ts-panel">
      <div class="ts-sec-h">隔离区（${(d.quarantine || []).length}）</div>
      <div class="tiny muted">移过来的文件是独立目录并去掉执行权限，随时可以恢复。</div>
      ${(d.quarantine || []).length ? `<div class="ts-finds" style="margin-top:12px">${d.quarantine.map((q) => `
        <div class="ts-find">
          <span class="ts-ico ok">${ico('shield', 13)}</span>
          <div class="grow"><div class="ts-issue-t">${esc(q.name)}</div>
            <div class="ts-issue-d">${esc(q.path)} · ${fmtBytes(q.size)} · ${fmtTime(q.time)}</div></div>
          <div class="ts-issue-a">
            <button class="btn btn-sm" data-act="sec-restore" data-id="${q.id}">恢复</button>
            <button class="ts-link" data-act="sec-del" data-id="${q.id}">删除</button>
          </div>
        </div>`).join('')}</div>`
      : `        <div class="ts-empty"><span class="ts-empty-ic">${ico('check', 18)}</span>
          <b>隔离区是空的</b><div class="tiny muted">${d.last_scan
        ? '上次扫描（' + fmtTime(d.last_scan) + '）没有留下待隔离的文件；被删除或恢复的文件也会从这里消失。'
        : '实时防护或扫描拦下的文件会出现在这里。'}</div></div>`}
    </div>`;
}

/* ---------------- 实时防护 ---------------- */

async function drawSecRealtime() {
  const d = await api('/api/sec/realtime');
  if (!secGuard()) return;
  S.secRt = d;
  const c = d.conf || {};
  const spaces = d.spaces || [];
  const sel = S.secSpaces || (c.spaces && c.spaces.length ? c.spaces : spaces.map((s) => s.path));
  const excl = S.secExcl !== undefined ? S.secExcl : (c.excludes || []).join('\n');
  const watching = c.enabled ? (c.spaces || []).length : 0;
  const blocked = d.blocked || [];

  $('#secBody').innerHTML = `
    <div class="ts-banner ${c.enabled ? 'ok' : 'warn'}">
      <span class="ts-bico">${ico('shield', 15)}</span>
      <div class="grow"><b>实时防护${c.enabled ? '已开启' : '未开启'}</b>
        <div class="tiny">开启后，共享目录里的可疑文件会被立刻检查</div></div>
      <span class="switch ${c.enabled ? 'on' : ''}" data-act="sec-rt-toggle"></span>
    </div>
    <div class="ts-two">
      <div class="ts-box"><b>它做什么</b>
        <p>一件一件盯着监控范围，命中就立刻拦一次（名字 + 内容特征），自动隔离并推通知。计划扫描是一天一次，这个补的是“刚下载就发现”。</p></div>
      <div class="ts-box"><b>它不做什么</b>
        <p>不做全盘 inotify（内核 watch 有上限，全盘会把系统拖垮），也不替代杀毒软件 —— 它盯的是 webshell、勒索后缀、伪装的启动项。</p></div>
    </div>
    <div class="ts-panel">
      <div class="ts-panel-h">
        <div class="grow"><div class="ts-h1">监控哪些盘</div>
          <div class="tiny muted">整个存储空间会包含它下面所有共享目录（子目录最多 4 层，watch 上限 4096）</div></div>
        <div class="ts-acts">
          <button class="ts-link" data-act="sec-rt-all" data-on="1">全选</button>
          <button class="ts-link" data-act="sec-rt-all" data-on="0">全不选</button>
          <button class="btn btn-primary btn-sm" data-act="sec-rt-save">保存选择</button>
        </div>
      </div>
      <div class="ts-spaces">${spaces.map((s) => `
        <label class="ts-check"><input type="checkbox" data-act="sec-rt-space" data-path="${esc(s.path)}" ${sel.includes(s.path) ? 'checked' : ''}>
          ${esc(s.label)} <span class="mono tiny muted">${esc(s.path)}</span>
          <span class="tiny muted">${fmtBytes(s.total - s.free)} / ${fmtBytes(s.total)}</span></label>`).join('')
      || '<div class="tiny muted">没有存储空间</div>'}</div>
      <div class="ts-kv"><span>当前监视</span><b>${watching} 个目录${c.enabled ? '' : ' · 开关打开后才生效'}</b></div>
      <div class="ts-line">
        <span class="ts-row-k">频率设置</span>
        <div class="ts-freq">${[100, 200, 500].map((f) => `
          <span class="ts-fchip ${Number(c.freq) === f ? 'on' : ''}" data-act="sec-rt-freq" data-f="${f}">${f} / 分钟</span>`).join('')}</div>
        <span class="grow"></span>
        <span class="tiny muted">1 分钟内超过这个数量的文件会当成批量加密，立刻隔离</span>
      </div>
      <div class="ts-panel-h" style="margin-top:16px">
        <div class="grow"><div class="ts-h1">不监的目录</div>
          <div class="tiny muted">监控范围里“同时会大量写文件”的目录填这里：不加 watch、不计数、不扫描。监控录像、下载缓存、回收站这些会被当成勒索。</div></div>
        <button class="btn btn-sm" data-act="sec-rt-excl">保存</button>
      </div>
      <textarea class="ts-ta" id="secExcl" rows="3" placeholder="/vol1/下载">${esc(excl)}</textarea>
      <div class="tiny muted" style="margin-top:8px">一行一个，填监控范围里的子目录（它会连同下面所有层级一起放过）；想不盯整个存储空间，直接在上面取消勾选。当前不盯 ${(excl.split('\n').filter((x) => x.trim())).length} 个目录。</div>
    </div>
    <div class="ts-sheet">
      <div class="ts-sec-h">今天拦下的（${blocked.length}）</div>
      <div class="tiny muted">实时防护出现的东西，已经去隔离区。</div>
      ${blocked.length ? `<div class="ts-finds" style="margin-top:12px">${blocked.map((b) => `
        <div class="ts-find"><span class="ts-ico danger">${ico('alert', 13)}</span>
          <div class="grow"><div class="ts-issue-t">${esc(b.rule)}</div>
            <div class="ts-issue-d">${esc(b.path)} · ${fmtTime(b.time)}</div></div></div>`).join('')}</div>`
      : `<div class="ts-empty"><span class="ts-empty-ic">${ico('check', 18)}</span>
          <b>还没拦到东西</b><div class="tiny muted">拦下可疑文件会立刻出现在这里，并推一条通知。</div></div>`}
    </div>`;
}

/* ---------------- 变化时间线 ---------------- */

async function drawSecTimeline() {
  const d = await api('/api/sec/timeline');
  if (!secGuard()) return;
  S.secTl = d;
  const filter = S.secFilter || 'all';
  const days = (d.timeline || []).map((day) => ({
    ...day,
    entries: (day.entries || []).filter((e) => filter === 'all' || e.kind === filter),
  }));
  const chips = [['all', '全部'], ['door', '门与转发'], ['account', '账号与钥匙'], ['software', '软件与容器']];
  $('#secBody').innerHTML = `
    <div class="ts-panel">
      <div class="ts-panel-h">
        <div class="grow"><div class="ts-h1">变了什么，一眼看到</div>
          <div class="tiny muted">每天 04:10 自动核对（关机错过的，开机后补一次）。多开了一扇门、新建账号、多了一把登录钥匙这类会进通知中心；提示级的变化只记在这里。</div></div>
        <button class="btn btn-sm" data-act="sec-tl-check">现在核对一次</button>
      </div>
      <div class="ts-chips">${chips.map(([k, n]) => `
        <span class="ts-chip ${filter === k ? 'on' : ''}" data-act="sec-filter" data-k="${k}">${n}</span>`).join('')}</div>
      ${days.length ? days.map((day) => `
        <div class="ts-tl-day">
          <div class="ts-tl-h"><b>${esc(day.label || day.day)}</b><span class="tiny muted">${new Date(day.time * 1000).toTimeString().slice(0, 5)} 核对</span></div>
          ${day.entries.length ? day.entries.map((e) => `
            <div class="ts-tl-row"><span class="ts-dot ${e.level === 'warn' ? 'warn' : 'ok'}"></span>
              <span class="grow">${esc(e.text)}</span></div>`).join('')
            : `<div class="ts-tl-none">这一天没有变化</div>`}
        </div>`).join('')
      : `<div class="ts-empty" style="padding:40px 0"><b>还没有核对记录</b>
          <div class="tiny muted">点右上角「现在核对一次」，会记录端口、账号、钥匙、计划任务和容器的变化。</div></div>`}
    </div>`;
}

/* ---------------- 交互 ---------------- */

function secIssueById(id) {
  const s = S.sec || { issues: [], ignored: [] };
  return (s.issues || []).concat(s.ignored || []).find((x) => x.id === id);
}

function secCmdText(it) {
  return (it.fix || []).join('\n');
}

document.addEventListener('click', async (e) => {
  const t = e.target.closest('[data-act]');
  if (!t) return;
  const act = t.dataset.act;
  if (!act.startsWith('sec-')) return;

  if (act === 'sec-tab') {
    S.secTab = t.dataset.tab;
    S.secRulesOpen = S.secRulesOpen || false;
    if (S.secTab !== 'scan') S.secSpaces = null;
    history.replaceState(null, '', '#/security?tab=' + S.secTab);
    render();
    return;
  }

  if (act === 'sec-recheck') {
    t.disabled = true;
    toast('正在重新检查…');
    try { await api('/api/checkup/run', { method: 'POST' }); } catch (err) { /* 体检失败不影响本页 */ }
    render();
    return;
  }

  if (act === 'sec-list') {
    S.secIgnored = t.dataset.mode === 'ignored';
    drawSecOverview();
    return;
  }

  if (act === 'sec-cmd' || act === 'sec-fix') {
    const it = secIssueById(t.dataset.id);
    if (!it) return;
    const auto = act === 'sec-fix';
    modal((auto ? '帮我改：' : '命令：') + it.title,
      `<div class="tiny muted" style="margin-bottom:8px">${esc(it.desc)}</div>
       <div class="pre" id="secCmdBox">${esc(secCmdText(it))}</div>
       <div class="tiny muted" style="margin-top:10px">${auto
        ? '为避免改坏正在运行的系统，这里只给出改法，复制到终端执行即可；改前建议先备份原文件。'
        : '在终端里执行，或在飞牛的文件管理里改对应配置。'}</div>
       <div style="margin-top:10px"><button class="btn btn-sm" data-copy="1">复制命令</button></div>`);
    const btn = $('#modalRoot').querySelector('[data-copy]');
    if (btn) btn.onclick = () => {
      navigator.clipboard.writeText(secCmdText(it)).then(() => toast('已复制')).catch(() => toast('复制失败，请手动选中'));
    };
    return;
  }

  if (act === 'sec-ignore' || act === 'sec-unignore') {
    const on = act === 'sec-ignore';
    try {
      await api('/api/sec/ignore?id=' + encodeURIComponent(t.dataset.id) + '&on=' + (on ? 1 : 0), { method: 'POST' });
      toast(on ? '已忽略，可在「已忽略」里恢复' : '已恢复');
      drawSecOverview();
    } catch (err) { toast('操作失败：' + err.message); }
    return;
  }

  if (act === 'sec-rules') { S.secRulesOpen = !S.secRulesOpen; drawSecScan(); return; }

  if (act === 'sec-plan') {
    modal('扫描计划', `<div class="tiny muted" style="line-height:1.9">
      参考应用支持「每天固定时间自动扫一遍」。这一版先做手动扫描：
      点「立即扫描」会按当前选中的存储空间跑一遍内置特征库，只读不删，发现的文件列在扫描范围下面，由你决定隔离还是放过。<br><br>
      自动计划会在后续版本补上（需要写系统定时任务，改之前会先跟你确认）。</div>`);
    return;
  }

  if (act === 'sec-scan') {
    const spaces = S.secSpaces || (S.secScan && S.secScan.spaces || []).map((s) => s.path);
    t.disabled = true;
    t.textContent = '扫描中…';
    toast('正在扫描，文件多的时候要几十秒');
    try {
      const r = await api('/api/sec/scan', { method: 'POST', body: JSON.stringify({ spaces }) });
      toast(`扫描完成：${r.files} 个文件，命中 ${r.findings.length} 个 · ${r.duration}`);
      drawSecScan();
    } catch (err) { toast('扫描失败：' + err.message); t.disabled = false; t.textContent = '立即扫描'; }
    return;
  }

  if (act === 'sec-take' || act === 'sec-drop') {
    const take = act === 'sec-take';
    if (take && !confirm('把文件移进隔离区？原路径的文件会被移走，随时可以恢复。')) return;
    try {
      await api('/api/sec/quarantine?action=' + (take ? 'take' : 'drop') + '&id=' + encodeURIComponent(t.dataset.id), { method: 'POST' });
      toast(take ? '已移入隔离区' : '已放过');
      drawSecScan();
    } catch (err) { toast('操作失败：' + err.message); }
    return;
  }

  if (act === 'sec-restore' || act === 'sec-del') {
    const del = act === 'sec-del';
    if (del && !confirm('永久删除这个文件？删掉就找不回来了。')) return;
    try {
      await api('/api/sec/quarantine?action=' + (del ? 'delete' : 'restore') + '&id=' + encodeURIComponent(t.dataset.id), { method: 'POST' });
      toast(del ? '已删除' : '已恢复到原路径');
      drawSecScan();
    } catch (err) { toast('操作失败：' + err.message); }
    return;
  }

  if (act === 'sec-rt-toggle') {
    const c = Object.assign({}, S.secRt.conf);
    c.enabled = !c.enabled;
    c.spaces = S.secSpaces || c.spaces || [];
    await secSaveRealtime(c, c.enabled ? '实时防护已开启' : '实时防护已关闭');
    return;
  }

  if (act === 'sec-rt-all') {
    const on = t.dataset.on === '1';
    const all = (S.secRt.spaces || []).map((s) => s.path);
    S.secSpaces = on ? all : [];
    drawSecRealtime();
    return;
  }

  if (act === 'sec-rt-save') {
    const c = Object.assign({}, S.secRt.conf);
    c.spaces = S.secSpaces || c.spaces || [];
    await secSaveRealtime(c, '监控范围已保存');
    return;
  }

  if (act === 'sec-rt-freq') {
    const c = Object.assign({}, S.secRt.conf);
    c.freq = Number(t.dataset.f);
    await secSaveRealtime(c, '频率已设为 ' + c.freq + ' / 分钟');
    return;
  }

  if (act === 'sec-rt-excl') {
    const c = Object.assign({}, S.secRt.conf);
    c.excludes = ($('#secExcl') || {}).value ? $('#secExcl').value.split('\n').map((x) => x.trim()).filter(Boolean) : [];
    S.secExcl = undefined;
    await secSaveRealtime(c, '不监的目录已保存');
    return;
  }

  if (act === 'sec-tl-check') {
    t.disabled = true;
    t.textContent = '核对中…';
    try {
      const r = await api('/api/sec/timeline', { method: 'POST' });
      toast(r.entries.length ? '发现 ' + r.entries.length + ' 处变化' : '核对完成，没有变化');
      drawSecTimeline();
    } catch (err) { toast('核对失败：' + err.message); t.disabled = false; t.textContent = '现在核对一次'; }
    return;
  }

  if (act === 'sec-filter') { S.secFilter = t.dataset.k; drawSecTimeline(); return; }
});

document.addEventListener('change', (e) => {
  const t = e.target.closest('[data-act]');
  if (!t) return;
  if (t.dataset.act === 'sec-space' || t.dataset.act === 'sec-rt-space') {
    const all = ((t.dataset.act === 'sec-space' ? S.secScan.spaces : S.secRt.spaces) || []).map((s) => s.path);
    let sel = S.secSpaces || all;
    if (t.checked) sel = Array.from(new Set(sel.concat([t.dataset.path])));
    else sel = sel.filter((p) => p !== t.dataset.path);
    S.secSpaces = sel;
  }
  if (t.dataset.act === 'sec-rt-excl') S.secExcl = t.value;
});

async function secSaveRealtime(c, msg) {
  try {
    await api('/api/sec/realtime', { method: 'POST', body: JSON.stringify(c) });
    S.secExcl = undefined;
    toast(msg);
    drawSecRealtime();
  } catch (err) { toast('保存失败：' + err.message); }
}

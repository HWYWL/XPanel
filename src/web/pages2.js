/* XPanel · 页面（续）：清理 / 空间 / 设置 */
'use strict';

/* 系统清理：见 cleanup2.js */

/* 空间分析：见 space2.js（谁占地方 / 能删的 / 回收站 / 增长） */

/* 软件设置：见 settings2.js（通用 / 通知 / AI 助手 / 网络 四页签） */

/* ---------------- 关于 ---------------- */
/* 更新记录：新版本往数组头部加，页面只展示前 6 条，其余折叠 */
const AB_LOG = [
  ['1.2.5', '2026-12-15', '修 Windows / macOS / Linux 发行版里「SSH 终端一直显示连接中」：终端组件 xterm.js 所在目录被 .gitignore 的 vendor/ 规则误忽略，没进仓库，CI 编出的安装包缺这几个文件（本地开发机与鸿蒙包不受影响）；现已把 src/web/vendor 纳入版本管理，各平台安装包与本地开发保持一致'],
  ['1.2.4', '2026-12-15', '几处「打开慢 / 刷新卡」的页面一起修掉：连接监控每 2 秒的刷新从 12 秒降到 0.05 秒（不再对每条连接重枚举一遍本机网卡、单次 ss 采集），服务进程页首屏 2.4 秒→0.4 秒（OpenWrt 开机自启判定不再逐个 fork 脚本，进程/端口/内存并发取），安全与安全总览把串行采集改成并发、端口与连接列表 3 秒内多处共用，硬件清单整页缓存 30 秒（刷新按钮强制重取），网络页固定文件合并成一次远端读取，检查更新的 API 与 Atom 两条通道改为并发；Windows / macOS / Linux / 鸿蒙同一份代码，各版本一起生效'],
  ['1.2.3', '2026-12-14', '鸿蒙应用图标换成 XPanel 的 X 标志（之前一直是 DevEco 模板那张蓝色显示器）；桌面图标按鸿蒙的裁切比例铺满画布，不再比同屏其他应用小一圈'],
  ['1.2.2', '2026-12-14', '鸿蒙应用包名改成 com.yi.panel（安装后是独立应用，旧的 com.xpanel.app 需要手动卸载），并把调试/发布证书的签名配置与打包流程写进 harmony/release/README.md'],
  ['1.2.1', '2026-12-14', '「检查更新」默认对着官方 Releases 比对（不再要求先设环境变量，fork 可用 XPANEL_UPDATE_REPO 覆盖、off 关掉），API 限流时自动退到 Atom 通道；SSH 终端页不再把「本机」画成一张主机卡片，Linux 服务器/桌面改在页头给「本机终端」按钮；桌面窗口默认最大化；修关于页「数据与隐私」与上方卡片贴在一起的间距'],
  ['1.2.0', '2026-12-14', '鸿蒙不再是壳：面板本体（同一份 Go 代码）编成 libxpanel.so 随 HAP 装进应用进程，打开就是面板——不用填地址、也不用另一台机器上跑着 XPanel；为跨过 musl 对 initial-exec TLS 的限制改用 android runtime 编译，顺带修正 NAPI 模块名与类型声明'],
  ['1.1.1', '2026-12-14', '桌面客户端可开放局域网访问：手机/平板直接打开面板（可选访问密码，虚拟网卡地址不列出）；鸿蒙端打开直接进面板，不再要求填地址'],
  ['1.1.0', '2026-12-14', '首屏改成「我的主机」多主机总览，卡片用发行版图标、行尾换编辑/删除；首页总览 32.8s → 2.4s；Docker 镜像更新检查走 registry v2 + 加速源；数据源提示条改通栏白条加分割线、重画 logo；标题栏跟面板同色、exe 自带图标；卡片 CPU 采样窗改为整秒，与 htop 对齐'],
  ['1.0.2', '2026-12-13', 'Windows 出 NSIS 安装包（装到当前用户，不需要管理员，带开始菜单/桌面快捷方式与卸载器，CI 里走「装 → 检查 → 卸」自检）；Linux 桌面补 arm64；修 Windows 数据目录落在系统盘的问题'],
  ['1.0.1', '2026-12-13', '桌面版改成开箱即用的客户端：Wails v3 统一三端窗口（Windows 用进程内 WebView2），macOS 出 .app/.dmg，Linux 桌面单独出包；Linux 服务器形态补 deb / rpm'],
  ['1.0.0', '2026-12-11', 'XPanel 第一版：单二进制 Linux 服务器面板。系统总览、一键体检、硬件、硬盘、Docker、网络连接与工具、服务进程、威胁防护、清理、空间分析、SSH 终端全部内置；自带管理员登录与首次设置（bcrypt 存密码、会话 12 小时、失败 5 次锁 15 分钟），数据默认放 /var/lib/xpanel'],
];
const AB = { d: null, all: false, checking: false };

/* 系统名去掉括号里的版本代号，卡片里放得下；要全名看下面的运行环境表 */
const abOs = (s) => String(s || '').replace(/\s*\([^)]*\)\s*$/, '');

function abVerCmp(a, b) {
  const pa = String(a || '').split(/[.\-+]/).map((n) => parseInt(n, 10) || 0);
  const pb = String(b || '').split(/[.\-+]/).map((n) => parseInt(n, 10) || 0);
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    const x = pa[i] || 0, y = pb[i] || 0;
    if (x !== y) return x > y ? 1 : -1;
  }
  return 0;
}

async function abCopy(text) {
  try { await navigator.clipboard.writeText(text); return true; } catch (e) { /* 内嵌窗口可能拒绝剪贴板权限 */ }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none';
  document.body.appendChild(ta);
  ta.select();
  let ok2 = false;
  try { ok2 = document.execCommand('copy'); } catch (e) { ok2 = false; }
  ta.remove();
  return ok2;
}

function abNote(cls, html) {
  const n = $('#abNote');
  if (!n) return;
  n.className = 'ab-note show ' + cls;
  n.innerHTML = html;
}

PAGES.about = async (view) => {
  const d = await api('/api/about');
  AB.d = d;
  AB.all = false;
  const fact = (k, ic, v, s, title) => `<div class="ab-fact">
      <div class="k">${ico(ic, 13)}${esc(k)}</div>
      <div class="v" title="${esc(title || v)}">${esc(v)}</div>
      <div class="s" title="${esc(s)}">${esc(s)}</div>
    </div>`;

  view.innerHTML = pageHead('关于产品', 'XPanel · Linux 服务器面板 · v' + d.version, '') + `
    <div class="panel ab-top">
      <div class="ab-hero">
        <img class="ab-logo" src="assets/logo.svg" alt="XPanel">
        <div class="ab-main">
          <div class="ab-name">XPanel<span class="ab-ver">v${esc(d.version)}</span></div>
          <div class="ab-tag">任意 Linux 服务器的一站式运维面板</div>
          <div class="ab-desc">
            把这台机器的温度、内存、存储、进程、Docker、端口收在一屏里，体检、清理、空间分析这些「平时想不起来做」的事也能一键完成。
            数据只存在本机（账号、设置、SSH 主机簿都在数据目录里），不上传云端、不做埋点。
          </div>
          <div class="ab-meta">
            <span>${ico('terminal', 12)}${esc(d.go || 'Go')}</span>
            <span>${ico('server', 12)}${esc(d.arch)}</span>
            <span>${ico('layers', 12)}构建 ${esc(d.build)}</span>
            <a class="ab-meta-link" href="https://github.com/HWYWL/XPanel" target="_blank" rel="noopener" title="打开开源项目地址">${ico('link', 12)}github.com/HWYWL/XPanel${ico('external', 11)}</a>
            <span>${ico('shield', 12)}MIT 许可</span>
          </div>
        </div>
        <div class="ab-acts">
          <button class="btn btn-primary btn-sm" data-act="ab-check" id="abCheck">${ico('refresh', 13)}检查更新</button>
          <button class="btn btn-sm" data-act="ab-copy" id="abCopy">${ico('copy', 13)}复制信息</button>
          <button class="btn btn-sm" data-act="ab-diag" id="abDiag">${ico('download', 13)}诊断包</button>
        </div>
      </div>
      <div class="ab-note" id="abNote"></div>
    </div>

    <div class="ab-facts">
      ${fact('版本', 'info', 'v' + d.version, '构建 ' + d.build)}
      ${fact('运行时长', 'clock', d.uptime || '—', '编译于 ' + (d.compiled || '—'))}
      ${fact('硬件', 'cpu', d.cores + ' 核 · ' + d.mem, d.arch)}
      ${fact('系统', 'server', abOs(d.os) || '—', '内核 ' + (d.kernel || '—'), d.os + ' · 内核 ' + d.kernel)}
    </div>

    <div class="ab-cols">
      <div class="card">
        <div class="card-head"><b>运行环境</b><span class="card-sub">${esc(d.host)}</span></div>
        ${kvRow('版本', 'v' + esc(d.version))}
        ${kvRow('构建', '<span class="mono">' + esc(d.build) + '</span>')}
        ${kvRow('编译时间', esc(d.compiled || '—'))}
        ${kvRow('主机名', esc(d.host))}
        ${kvRow('系统', esc(d.os))}
        ${kvRow('内核', '<span class="mono">' + esc(d.kernel) + '</span>')}
        ${kvRow('架构', esc(d.arch))}
        ${kvRow('运行时', esc(d.go || '—'))}
        ${kvRow('登录会话', '仅内存，面板重启后失效')}
        ${kvRow('数据目录', '<span class="mono tiny">' + esc(d.data_dir) + '</span>')}
      </div>

      <div class="card">
        <div class="card-head"><b>更新记录</b><span class="card-sub">共 ${AB_LOG.length} 个版本</span></div>
        <div class="ab-log${AB.all ? ' all' : ''}" id="abLog"><div class="ab-log-in">
          ${AB_LOG.map((x, i) => `<div class="ab-item${i === 0 ? ' cur' : ''}${i > 5 ? ' ab-old' : ''}">
              <div class="ab-v">v${esc(x[0])}<span class="d">${esc(x[1])}</span>${i === 0 ? '<span class="chip brand">当前</span>' : ''}</div>
              <div class="ab-t">${esc(x[2])}</div>
            </div>`).join('')}
        </div></div>
        <button class="ab-more" data-act="ab-more" id="abMore">
          <span id="abMoreTxt">展开全部 ${AB_LOG.length} 个版本</span>${ico('down', 12)}
        </button>
      </div>
    </div>

    <div class="card">
      <div class="card-head"><b>数据与隐私</b><span class="card-sub">面板本身不产生任何对外请求</span></div>
      <div class="ab-priv">
        <div class="ab-priv-i"><div class="ab-priv-ico">${ico('database', 15)}</div><div>
          <div class="ab-priv-t">读自本机</div>
          <div class="ab-priv-d">指标来自 /proc、/sys、docker、systemctl、ss 等本机接口，不依赖任何云端账号。</div>
        </div></div>
        <div class="ab-priv-i"><div class="ab-priv-ico">${ico('shield', 15)}</div><div>
          <div class="ab-priv-t">零上报零埋点</div>
          <div class="ab-priv-d">没有统计、没有用量回传；只有你自己配置的通知渠道会收到消息。</div>
        </div></div>
        <div class="ab-priv-i"><div class="ab-priv-ico">${ico('key', 15)}</div><div>
          <div class="ab-priv-t">密钥只存本机</div>
          <div class="ab-priv-d">Webhook、邮箱密码、AI Key 存在本机 0600 文件里，界面只回显尾号。</div>
        </div></div>
      </div>
    </div>

    <div class="ab-foot">
      <div class="ab-links">
        <a href="https://github.com/HWYWL/XPanel" target="_blank" rel="noopener">${ico('external', 13)}项目主页</a>
        <a href="https://github.com/HWYWL/XPanel/issues" target="_blank" rel="noopener">${ico('info', 13)}问题反馈</a>
        <span>MIT License</span>
      </div>
      <div>XPanel · 一叶秋枫 · 2026</div>
    </div>`;
};

/* ---------------- 事件 ---------------- */
document.addEventListener('click', async (e) => {
  const t = e.target.closest('[data-act]');
  if (!t) return;
  const act = t.dataset.act;

  if (act === 'logout') {
    // 先撤销服务端会话再跳；顺序反了会话还活着。不做二次确认：误退出的代价只是重输一次密码
    if (t.disabled) return;
    t.disabled = true;
    try { await api('/api/auth/logout', { method: 'POST', body: '{}' }); } catch (err) { /* 会话本来就没了也照走 */ }
    try { sessionStorage.setItem('xpanel_notice', 'logout'); } catch (err) { /* 隐私模式忽略 */ }
    location.replace('login.html');
    return;
  }

  if (act === 'src-pick') {
    // 主机列表随 /api/host 一起回来；第一次没拿到就现取一次
    if (!SRC.hosts || !SRC.hosts.length) await loadSrc();
    srcPickDialog();
    return;
  }
  if (act === 'src-connect') {
    // 主机簿是空的：去「我的主机」，那里的表单会自动展开
    $('#modalRoot').innerHTML = '';
    location.hash = '#/hosts';
    location.reload();
    return;
  }
  if (act === 'src-go') {
    const id = t.dataset.id;
    if (!id || id === (SRC.remote ? SRC.id : 'local')) { $('#modalRoot').innerHTML = ''; return; }
    const nm = (t.querySelector('.src-row-main b') || {}).textContent || '主机';
    loadShow('正在连接「' + nm + '」…');
    t.disabled = true;
    try {
      await api('/api/host/select', { method: 'POST', body: JSON.stringify({ id }) });
    } catch (err) {
      loadHide();
      t.disabled = false;
      toast('切不过去：' + err.message, 4200);
      return;
    }
    // 整页重载：各页缓存、采样基线都是上一台机器的，重载最干净；遮罩留着盖到新页面出来
    location.reload();
    return;
  }
  if (act === 'src-retry') {
    loadShow('正在重新连接…');
    t.disabled = true;
    try {
      await api('/api/host/reconnect', { method: 'POST', body: '{}' });
    } catch (err) {
      loadHide();
      t.disabled = false;
      toast('还是连不上：' + err.message, 4200);
      await loadSrc();
      return;
    }
    location.reload();
    return;
  }

  if (act === 'ab-copy') {
    const d = AB.d;
    if (!d) return;
    const txt = [
      'XPanel v' + d.version + '（构建 ' + d.build + '）',
      '主机：' + d.host + ' · ' + d.arch,
      '系统：' + d.os + ' · 内核 ' + d.kernel,
      '硬件：' + d.cores + ' 核 · ' + d.mem + ' 内存',
      '运行时长：' + d.uptime,
      '数据目录：' + d.data_dir,
    ].join('\n');
    const okCopy = await abCopy(txt);
    if (okCopy) {
      abNote('ok', '版本与主机信息已复制到剪贴板');
    } else {
      // 内网 http 页面拿不到剪贴板权限时，至少让信息能手动选中
      abNote('warn', '浏览器没给剪贴板权限，下面是全部信息，可手动选中复制：' +
        '<textarea class="ab-copybox" readonly onclick="this.select()">' + esc(txt) + '</textarea>');
    }
    toast(okCopy ? '已复制' : '已展开信息，可手动复制');
    return;
  }
  if (act === 'ab-diag') {
    const btn = $('#abDiag');
    if (btn) btn.disabled = true;
    const a = document.createElement('a');
    a.href = API_BASE + '/api/diag/export';
    a.download = '';
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => { if (btn) btn.disabled = false; }, 1500);
    toast('诊断包已开始下载');
    return;
  }
  if (act === 'ab-more') {
    AB.all = !AB.all;
    const log = $('#abLog');
    const txt = $('#abMoreTxt');
    const more = $('#abMore');
    if (log) log.classList.toggle('all', AB.all);
    if (txt) txt.textContent = AB.all ? '收起' : '展开全部 ' + AB_LOG.length + ' 个版本';
    if (more) {
      const svg = more.querySelector('svg');
      if (svg) svg.style.transform = AB.all ? 'rotate(180deg)' : '';
    }
    return;
  }
  if (act === 'ab-check') {
    if (AB.checking || !AB.d) return;
    AB.checking = true;
    const btn = $('#abCheck');
    const old = btn ? btn.innerHTML : '';
    if (btn) { btn.disabled = true; btn.innerHTML = ico('refresh', 13) + '检查中…'; }
    abNote('warn', '正在向 GitHub Releases 确认最新版本…');
    const cur = AB.d.version;
    // 链接跟着后端返回的仓库走：fork 或自建部署设了 XPANEL_UPDATE_REPO 时，
    // 不该把人引到官方仓库去下载一个跟自己不是一套的包
    let relPage = 'https://github.com/HWYWL/XPanel/releases';
    try {
      // 首选 GitHub Releases：软件源收录不了第三方包，只有 Releases 才知道真实最新版
      const up = await api('/api/update/check').catch(() => null);
      if (up && up.repo) relPage = 'https://github.com/' + up.repo + '/releases';
      if (up && up.ok) {
        const rel = esc(up.url || relPage);
        if (up.newer) {
          abNote('warn', '发现新版本 v' + esc(up.latest) + '（当前 v' + esc(cur) + '，' +
            esc(up.published || '') + ' 发布）' +
            `<a class="btn btn-sm" style="margin-left:8px" href="${rel}" target="_blank" rel="noopener">去下载</a>`);
        } else {
          abNote('ok', '已是最新版本 v' + esc(cur) + '（GitHub 最新 v' + esc(up.latest) + '）');
        }
      } else {
        // 两条通道都没通（断网 / 被墙 / 代理不可用），或者用户主动关了在线检查
        const why = (up && up.error) ? up.error : 'GitHub 不可达';
        abNote('info', esc(why) + '。不影响本地使用，新版本都在 ' +
          `<a href="${esc(relPage)}" target="_blank" rel="noopener">Releases</a>。`);
      }
    } catch (err) {
      abNote('err', '检查更新失败：' + esc(err.message) + '。不影响本地使用，也可以直接看' +
        `<a href="${esc(relPage)}" target="_blank" rel="noopener">Releases</a>`);
    } finally {
      AB.checking = false;
      if (btn) { btn.disabled = false; btn.innerHTML = old; }
    }
    return;
  }

  if (act === 'nav') {
    /* data-page 允许带 query（"security?tab=scan"）：通知中心的「去查看」要落到具体页签 */
    const raw = t.dataset.page || '';
    const qi = raw.indexOf('?');
    if (sheetOpen) closeMore(); // 从「更多」抽屉里选页：先收抽屉再跳，跳完落在干净的页面上
    if (qi > 0) go(raw.slice(0, qi), raw.slice(qi + 1));
    else go(raw);
    return;
  }
  if (act === 'more') { openMore(); return; }
  if (act === 'more-close') { closeMore(); return; }
  if (act === 'reload') { render(); return; }
  if (act === 'askai') {
    const ai = (S.settings && S.settings.ai) || {};
    if (!ai.enabled) { toast('AI 助手没启用，去「软件设置 → AI 助手」打开'); return; }
    let d = null;
    try { d = await api('/api/overview'); } catch (err) { /* 拿不到就用空上下文 */ }
    const L = [];
    if (d) {
      if (d.host) L.push('主机：' + d.host.hostname + ' · ' + d.host.os + ' · 已运行 ' + d.host.uptime);
      if (d.cpu) L.push('CPU 占用 ' + Number(d.cpu.percent || 0).toFixed(1) + '%，' + d.cpu.cores + ' 核，负载 ' + ((d.load || [])[0] || '—'));
      if (d.mem) L.push('内存占用 ' + Number(d.mem.percent || 0).toFixed(1) + '%，' + fmtBytes(d.mem.used) + ' / ' + fmtBytes(d.mem.total));
      (d.disks || []).filter((x) => x.mount !== '/boot').slice(0, 4).forEach((x) => {
        L.push('存储 ' + x.mount + ' 已用 ' + Number(x.percent || 0).toFixed(0) + '%（' + fmtBytes(x.used) + ' / ' + fmtBytes(x.total) + '）');
      });
      if (d.temp) L.push('CPU 温度 ' + Number(d.temp).toFixed(1) + '℃');
      if (d.docker) L.push('Docker 容器 ' + ((d.docker || {}).running || 0) + ' / ' + ((d.docker || {}).total || 0) + ' 运行中');
    }
    aiAskDialog('chat', '这台 NAS 的实时状态：\n' + (L.length ? L.join('\n') : '（暂时读不到实时数据）'), '问 AI');
    return;
  }

  if (act === 'checkup-run') {
    const btn = $('#ckRun');
    if (btn) { btn.disabled = true; btn.textContent = '正在体检…'; }
    try {
      const d = await api('/api/checkup/run', { method: 'POST' });
      drawCheckup(d.report, d.history || []);
      toast('体检完成，得分 ' + d.report.score);
    } catch (err) { toast('体检失败：' + err.message); if (btn) { btn.disabled = false; btn.textContent = '重新体检'; } }
    return;
  }

  if (act === 'ck-only') { return; } // 由 change 事件处理，避免重复渲染
  if (act === 'ck-toggle') {
    const k = t.dataset.key;
    S.ckFold = S.ckFold || {};
    S.ckFold[k] = !S.ckFold[k];
    drawCheckup(S.checkup, S.ckHistory || []);
    return;
  }
  if (act === 'ck-report') {
    if (!S.checkup) { toast('先体检一次再生成报告'); return; }
    const day = new Date().toISOString().slice(0, 10);
    downloadText('XPanel-体检验收报告-' + day + '.md', ckReportText(S.checkup));
    toast('报告已生成，检查下载目录');
    return;
  }
  if (act === 'ck-ai') {
    if (!S.checkup) { toast('先体检一次'); return; }
    if (S.settings && S.settings.ai && S.settings.ai.enabled) {
      aiAskDialog('checkup', ckPlainText(S.checkup), 'AI 解读体检报告');
      return;
    }
    modal('体检结论解读', ckAiText(S.checkup));
    return;
  }
  if (act === 'ck-plan') {
    if (!S.checkup) { toast('先体检一次'); return; }
    const rows = [];
    for (const g of S.checkup.groups || []) for (const i of g.issues || []) if (i.level !== 'info') rows.push({ g, i });
    modal('可以顺手处理的 ' + rows.length + ' 项',
      rows.length ? rows.map(({ g, i }) => `<div style="padding:10px 0;border-bottom:1px dashed #eef0f4">
        <div style="font-weight:500">${esc(i.name)}</div>
        <div class="tiny muted" style="margin-top:4px;line-height:1.7">${esc(i.desc)}</div>
        <div class="tiny" style="margin-top:6px;color:var(--brand);cursor:pointer" data-act="nav" data-page="${i.page}">前往「${esc(g.name)}」处理 ›</div>
      </div>`).join('') : '<div class="empty">没有需要处理的项</div>');
    return;
  }
  if (act === 'ck-env') {
    const box = $('#ckEnv');
    if (!box) return;
    if (!box.hidden) { box.hidden = true; t.textContent = '展开'; return; }
    box.hidden = false;
    t.textContent = '收起';
    if (box.dataset.loaded) return;
    box.innerHTML = '<div class="empty">正在读取…</div>';
    try {
      const a = await api('/api/about');
      box.innerHTML =
        kvRow('主机名', esc(a.host)) +
        kvRow('系统', esc(a.os) + ' · 内核 ' + esc(a.kernel)) +
        kvRow('架构', esc(a.arch)) +
        kvRow('处理器', a.cores + ' 核') +
        kvRow('内存', esc(a.mem)) +
        kvRow('本次检查耗时', esc((S.checkup || {}).duration || '—'));
      box.dataset.loaded = '1';
    } catch (err) {
      box.innerHTML = '<div class="chip danger">读取失败：' + esc(err.message) + '</div>';
    }
    return;
  }

  if (act === 'disk-tab') { S.diskTab = t.dataset.tab; render(); return; }
  if (act === 'docker-tab') { S.dockerTab = t.dataset.tab; render(); return; }

  if (act === 'dk') {
    const op = t.dataset.op, name = t.dataset.name;
    if (op === 'stop' && !confirm('确定停止容器 ' + name + ' 吗？')) return;
    t.disabled = true;
    try {
      await api('/api/docker/action?action=' + op + '&name=' + encodeURIComponent(name), { method: 'POST' });
      toast(name + ' ' + ({ start: '已启动', stop: '已停止', restart: '已重启' }[op] || '操作完成'));
      setTimeout(() => render(), 400);
    } catch (err) { toast('操作失败：' + err.message); t.disabled = false; }
    return;
  }

});

document.addEventListener('change', async (e) => {
  const only = e.target.closest('[data-act="ck-only"]');
  if (only) { S.ckOnly = only.checked; drawCheckup(S.checkup, S.ckHistory || []); return; }
});

/* 体检结果转纯文本：给 AI 看的版本，只保留评分与问题项 */
function ckPlainText(rep) {
  const out = ['体检评分：' + rep.score + ' 分（' + rep.level_text + '），共检查 ' + rep.checks + ' 项。'];
  (rep.groups || []).forEach((g) => {
    out.push('【' + g.name + '】' + g.score + ' 分');
    (g.issues || []).forEach((i) => out.push('- [' + (i.level || 'info') + '] ' + i.name + '：' + i.desc));
  });
  return out.join('\n');
}

// 体检结论的本地解读：不联网、不外传，按评分和问题项拼一段人话
function ckAiText(rep) {  const out = [];
  out.push('本次体检 ' + rep.score + ' 分，结论是「' + rep.level_text + '」。共检查 ' + rep.checks +
    ' 项，其中 ' + rep.warns + ' 项需要关注、' + rep.infos + ' 项提示。');
  const weak = (rep.groups || []).filter((g) => g.status !== 'pass').sort((a, b) => a.score - b.score);
  if (weak.length) {
    const top = weak[0];
    const first = (top.issues || [])[0];
    out.push('最该先动的是「' + top.name + '」，只有 ' + top.score + ' 分。' +
      (first ? first.name + '——' + first.desc : ''));
    if (weak.length > 1) {
      out.push('其次是 ' + weak.slice(1).map((g) => g.name + '（' + g.score + ' 分）').join('、') + '。');
    }
  } else {
    out.push('五个维度全部通过，保持现状即可，建议把体检养成每周一次的习惯。');
  }
  const todos = [];
  for (const g of rep.groups || []) for (const i of g.issues || []) if (i.level !== 'info') todos.push(i.name);
  if (todos.length) out.push('如果只做一件事，先做这条：' + todos[0] + '。');
  out.push('以上结论由本机规则生成，没有把任何数据发到外部。');
  return out.map((x) => '<p style="margin:0 0 10px;line-height:1.85">' + esc(x) + '</p>').join('');
}

window.addEventListener('hashchange', () => {
  const p = pageFromHash();
  if (p !== S.page) { S.page = p; renderNav(); render(); return; }
  /* 同一个页面、只是 ?tab= 变了（通知直达、复制出去的链接）：也要重画，
     否则 hash 变了画面还停在旧页签。render() 里会把 S.hash 同步成当前 hash。 */
  if (location.hash !== S.hash) render();
});

function modal(title, body) {
  const root = $('#modalRoot');
  root.innerHTML = `<div class="mask"><div class="modal">
    <div class="modal-h">${esc(title)}</div>
    <div class="modal-b">${body}</div>
    <div class="modal-f"><button class="btn btn-primary" data-close="1">知道了</button></div>
  </div></div>`;
  root.querySelector('.mask').addEventListener('click', (ev) => {
    if (ev.target.classList.contains('mask') || ev.target.dataset.close) root.innerHTML = '';
  });
}

/* ---------------- 启动 ---------------- */
async function boot() {
  // 启动那几步（读登录态、数据源、设置）也在等接口，先把转圈垫上，
  // 免得点完主机重载后先看到一屏空白再出内容。render() 自己会再叠一层。
  loadShow('正在启动…');
  try {
    try { AUTH = await api('/api/auth/status'); } catch (e) { /* 未登录时上面已跳走 */ }
    await loadSrc();
    try {
      const s = await api('/api/settings');
      S.settings = s.settings;
      $('#ver').textContent = 'v' + s.version;
    } catch (e) { /* 首次启动可能还没有设置 */ }
    S.page = (!location.hash && SRC.local_ok === false) ? 'hosts' : pageFromHash();
    const au = $('#acctUser');
    if (au && AUTH && AUTH.user) au.textContent = AUTH.user;
    // 客户端模式没有账号体系（只监听本机、不需要登录），退出按钮留着只会让人困惑。
    // 用 style 而不是 hidden：.sidebar-acct 自己带了 display:flex，会盖掉 [hidden] 的 UA 样式。
    if (AUTH && AUTH.no_auth) {
      const acct = $('#sidebarAcct');
      if (acct) acct.style.display = 'none';
    }
    renderNav();
    render();
    pollStart('home-events', 30000, () => {
      if (S.page === 'home') loadHomeEvents().catch(() => {});
    });
  } finally {
    loadHide();
  }
}

/* 必须等所有 <script> 都执行完再首屏渲染：boot 里有 await，
   早一步跑就会拿不到后面文件（sec.js 等）注册的 PAGES，
   表现为「页面不存在」——而且是随机出现。 */
if (document.readyState === 'complete') boot();
else window.addEventListener('load', boot);

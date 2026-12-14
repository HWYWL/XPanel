/* XPanel · SSH 终端（远程访问 · 第二项）
   主机簿在后端 data/ssh_hosts.json，密码/私钥不进浏览器；
   终端走 /api/term/ws 的 WebSocket，二进制帧就是终端数据，文本帧是 resize/exit 控制消息。 */

let TM = { hosts: [], max: 8, editing: null, sess: null };

/* ---------------- 主机簿 ---------------- */
function tmAgo(ts) {
  if (!ts) return '还没连过';
  const s = Math.floor(Date.now() / 1000 - ts);
  if (s < 60) return '刚刚';
  if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
  if (s < 86400) return Math.floor(s / 3600) + ' 小时前';
  if (s < 86400 * 30) return Math.floor(s / 86400) + ' 天前';
  return new Date(ts * 1000).toLocaleDateString();
}

function tmCard(h) {
  const own = h.kind === 'local';
  const auth = own ? '内置' : (h.auth === 'key' ? '私钥' : '密码') + (h.has_secret ? '' : ' · 缺凭据');
  const addr = own ? `面板所在设备 · 直接以 ${h.user} 执行`
    : `${h.user}@${h.host}:${h.port}`;
  const foot = own ? '无需账号密码，断开只关这条终端'
    : tmAgo(h.last_used) + (h.group ? ' · ' + h.group : '');
  const acts = own
    ? `<button class="btn btn-sm btn-primary" data-act="tm-conn" data-id="${esc(h.id)}">连接</button>`
    : `<button class="btn btn-sm btn-primary" data-act="tm-conn" data-id="${esc(h.id)}">连接</button>
        <button class="btn btn-sm" data-act="tm-test" data-id="${esc(h.id)}" title="试连一次">试连</button>
        <button class="btn btn-sm" data-act="tm-edit" data-id="${esc(h.id)}" title="编辑">${ico('settings', 12)}</button>
        <button class="btn btn-sm" data-act="tm-del" data-id="${esc(h.id)}" title="删除">${ico('trash', 12)}</button>`;
  // 当前数据源那台机器标出来：从「数据源」跳过来找机器时不用再猜是哪一台
  const isSrc = SRC && SRC.remote && SRC.id === h.id;
  return `<div class="tm-host${own ? ' own' : ''}">
    <div class="tm-h-name">${ico('terminal', 14)}${esc(h.name)}
      <span class="tm-badge${own ? ' own' : ''}">${auth}</span>
      ${isSrc ? '<span class="tm-badge src">当前数据源</span>' : ''}</div>
    <div class="tm-h-addr">${esc(addr)}</div>
    <div class="tm-h-foot">
      <span class="tiny muted">${esc(foot)}</span>
      <span class="tm-h-acts">${acts}</span>
    </div>
  </div>`;
}

async function tmLoad() {
  const d = await api('/api/ssh/hosts');
  TM.hosts = d.hosts || [];
  TM.max = d.max_sessions || 8;
  return d;
}

async function tmRenderList() {
  const body = document.querySelector('#tmBody');
  if (!body || document.querySelector('#view').dataset.page !== 'term') return;
  await tmLoad();

  // 内置的「本机」不进主机列表：这一页是「连别的机器」的地方，本机那张卡片占一格
  // 还容易让人以为是在选数据源。真有本地 shell 可用的（Linux 服务器 / 桌面）改成
  // 页头一个文字按钮，Windows / macOS 客户端上 local_ok 是 false，就完全不出现。
  const local = TM.hosts.find((h) => h.kind === 'local');
  const wrap = document.querySelector('#tmLocalWrap');
  if (wrap) {
    wrap.innerHTML = (local && SRC && SRC.local_ok)
      ? `<button class="btn btn-sm" data-act="tm-conn" data-id="${esc(local.id)}" title="在面板所在机器上开一个本地 shell">本机终端</button>`
      : '';
  }

  const hosts = TM.hosts.filter((h) => h.kind !== 'local');
  if (!hosts.length) {
    body.innerHTML = `<div class="card"><div class="card-head"><b>还没有主机</b></div>
      <div class="hint">点右上角「新增主机」填地址、账号和密码（或私钥路径）就能连。
      密码与私钥只存在本机的 root 权限文件里，不会回传到浏览器。</div></div>`;
    return;
  }
  body.innerHTML = `<div class="tm-list">${hosts.map(tmCard).join('')}</div>`;
}

/* ---------------- 表单弹窗 ---------------- */
function tmForm(h) {
  h = h || { auth: 'password', port: 22 };
  const isKey = h.auth === 'key';
  return `<div class="mask"><div class="modal tm-modal">
    <div class="modal-h">${h.id ? '编辑主机' : '新增主机'}</div>
    <div class="modal-b">
      <div class="tm-f"><label>名称</label><input class="inp" id="tmf-name" value="${esc(h.name || '')}" placeholder="不填就用 用户@地址"></div>
      <div class="tm-f2">
        <div class="tm-f"><label>地址</label><input class="inp" id="tmf-host" value="${esc(h.host || '')}" placeholder="192.168.1.10 或 域名"></div>
        <div class="tm-f tm-f-port"><label>端口</label><input class="inp" id="tmf-port" value="${h.port || 22}" inputmode="numeric"></div>
      </div>
      <div class="tm-f"><label>用户名</label><input class="inp" id="tmf-user" value="${esc(h.user || 'root')}" placeholder="root" autocomplete="off"></div>
      <div class="tm-f"><label>认证方式</label>
        <div class="tm-seg">
          <button class="tm-seg-b ${isKey ? '' : 'on'}" data-act="tm-auth" data-v="password">密码</button>
          <button class="tm-seg-b ${isKey ? 'on' : ''}" data-act="tm-auth" data-v="key">私钥</button>
        </div>
      </div>
      <div class="tm-f tm-pw" ${isKey ? 'style="display:none"' : ''}>
        <label>密码</label>
        <input class="inp" id="tmf-pw" type="password" value="" autocomplete="new-password"
          placeholder="${h.id ? '留空表示不修改' : '登录密码'}">
      </div>
      <div class="tm-key" ${isKey ? '' : 'style="display:none"'}>
        <div class="tm-f"><label>私钥路径</label>
          <input class="inp" id="tmf-key" value="${esc(h.key_path || '')}" placeholder="/root/.ssh/id_ed25519"></div>
        <div class="tm-f"><label>私钥口令</label>
          <input class="inp" id="tmf-pass" type="password" value=""
            placeholder="${h.id ? '留空表示不修改（没有口令就不填）' : '没有口令就不填'}"></div>
      </div>
      <div class="tm-f"><label>分组</label><input class="inp" id="tmf-group" value="${esc(h.group || '')}" placeholder="可选，比如 内网 / 云主机"></div>
      <div class="tm-note">凭据保存在面板数据目录下的 ssh_hosts.json（权限 0600，仅 root 可读）。
        输错一次就往「试连」看一眼错误原因，比反复猜密码快。</div>
    </div>
    <div class="modal-f">
      <button class="btn" data-act="tm-cancel">取消</button>
      <button class="btn btn-primary" data-act="tm-save" data-id="${esc(h.id || '')}">保存</button>
    </div>
  </div></div>`;
}

function tmOpenForm(h) {
  const root = document.querySelector('#modalRoot');
  root.innerHTML = tmForm(h);
  const mask = root.querySelector('.mask');
  mask.addEventListener('click', (e) => {
    if (e.target.classList.contains('mask')) root.innerHTML = '';
  });
  setTimeout(() => { const f = root.querySelector('#tmf-host'); if (f) f.focus(); }, 30);
}

function tmCloseForm() {
  document.querySelector('#modalRoot').innerHTML = '';
}

async function tmSave(id) {
  const g = (k) => { const el = document.querySelector('#tmf-' + k); return el ? el.value.trim() : ''; };
  const authEl = document.querySelector('.tm-seg-b.on');
  const body = {
    id: id || '',
    name: g('name'), host: g('host'), port: parseInt(g('port') || '22', 10),
    user: g('user'), auth: authEl ? authEl.dataset.v : 'password',
    password: g('pw'), key_path: g('key'), passphrase: g('pass'), group: g('group'),
  };
  try {
    await api('/api/ssh/host/save', { method: 'POST', body: JSON.stringify(body) });
    tmCloseForm();
    toast(id ? '已保存' : '主机已添加');
    tmRenderList();
    // 「我的主机」也用这套表单改配置，存完得让那一页重画（它不在终端页，tmRenderList 会直接返回）
    if (typeof hcHostSaved === 'function') hcHostSaved(id);
  } catch (e) {
    toast('保存失败：' + e.message, 3200);
  }
}

/* ---------------- 终端 ---------------- */
function tmShellHTML(h) {
  const own = h.kind === 'local';
  const addr = own ? `本机 · ${h.user}@${h.host}` : `${h.user}@${h.host}:${h.port}`;
  return `<div class="tm-shell">
    <div class="tm-bar">
      <span class="tm-dot" id="tmDot"></span>
      <span class="tm-st" id="tmState">连接中…</span>
      <span class="tm-t">${esc(h.name)}</span>
      <span class="tm-a">${esc(addr)}</span>
      <span class="tm-bar-acts">
        <button class="btn btn-sm" data-act="tm-copy">复制选中</button>
        <button class="btn btn-sm" data-act="tm-fit" title="重新贴合窗口">重排</button>
        <button class="btn btn-sm" data-act="tm-close">断开</button>
      </span>
    </div>
    <div class="tm-x" id="tmX"></div>
  </div>`;
}

const TM_THEME = {
  background: '#ffffff', foreground: '#14181f', cursor: '#2563eb', cursorAccent: '#ffffff',
  selectionBackground: '#d7e3fb',
  black: '#1f2430', red: '#d14343', green: '#0f9d58', yellow: '#b07d1a', blue: '#2563eb',
  magenta: '#6f5ce8', cyan: '#0f8b9d', white: '#c7ccd6',
  brightBlack: '#7c8798', brightRed: '#e05a5a', brightGreen: '#18b06a', brightYellow: '#d39a2c',
  brightBlue: '#4b81f0', brightMagenta: '#8b7bf0', brightCyan: '#22a3b6', brightWhite: '#14181f',
};

async function tmLoadVendor() {
  if (!document.querySelector('link[data-xterm]')) {
    const l = document.createElement('link');
    l.rel = 'stylesheet'; l.href = 'vendor/xterm.css'; l.dataset.xterm = '1';
    document.head.appendChild(l);
  }
  if (!window.Terminal) await lazyLoad('vendor/xterm.js');
  if (!window.FitAddon) await lazyLoad('vendor/xterm-addon-fit.js');
}

async function tmConnect(id) {
  const h = TM.hosts.find((x) => x.id === id);
  if (!h || TM.sess) return;
  const body = document.querySelector('#tmBody');
  if (!body) return;
  body.innerHTML = tmShellHTML(h);
  const dot = document.querySelector('#tmDot');
  const state = document.querySelector('#tmState');
  const setState = (cls, txt) => {
    if (dot) dot.className = 'tm-dot ' + cls;
    if (state) state.textContent = txt;
  };
  setState('wait', '连接中…');

  try {
    await tmLoadVendor();
  } catch (e) {
    setState('bad', '终端组件加载失败');
    body.insertAdjacentHTML('beforeend', '<div class="hint" style="padding:12px 16px">xterm.js 没加载出来，检查 vendor 目录是否打进包里。</div>');
    return;
  }

  const term = new window.Terminal({
    fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
    fontSize: window.innerWidth <= 820 ? 12 : 13,
    lineHeight: 1.25,
    cursorBlink: true,
    scrollback: 5000,
    allowProposedApi: true,
    theme: TM_THEME,
  });
  const fit = new window.FitAddon.FitAddon();
  term.loadAddon(fit);
  const host = document.querySelector('#tmX');
  term.open(host);

  // 高度按「容器顶到视口底」算，用 CSS 的 100vh 猜不准：页头高度会随副标题换行变化
  const shell = host.parentElement;
  const fitShell = () => {
    const top = shell.getBoundingClientRect().top;
    // 移动端底部还有一条悬浮导航（86px），终端不能钻到它下面去
    const bottom = window.innerWidth <= 820 ? 96 : 16;
    shell.style.height = Math.max(240, window.innerHeight - top - bottom) + 'px';
  };
  fitShell();
  try { fit.fit(); } catch (e) { /* 容器还没尺寸时忽略 */ }

  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const url = proto + '//' + location.host + API_BASE + '/api/term/ws?host=' + encodeURIComponent(id) +
    '&cols=' + term.cols + '&rows=' + term.rows;
  const ws = new WebSocket(url);
  ws.binaryType = 'arraybuffer';

  const sess = { term, fit, ws, h, dead: false };
  TM.sess = sess;

  let gotAny = false;
  ws.onopen = () => { gotAny = true; setState('ok', '已连接'); setTimeout(() => fit.fit(), 60); };
  ws.onmessage = (ev) => {
    if (typeof ev.data === 'string') {
      let m = null;
      try { m = JSON.parse(ev.data); } catch (e) { return; }
      if (m.type === 'exit') {
        setState('bad', '会话已结束' + (m.code ? '（退出码 ' + m.code + '）' : ''));
      } else if (m.type === 'error') {
        setState('bad', m.msg || '出错');
        term.write('\r\n\x1b[31m' + (m.msg || '出错') + '\x1b[0m\r\n');
      }
      return;
    }
    const buf = new Uint8Array(ev.data);
    term.write(buf);
  };
  ws.onclose = async () => {
    if (sess.dead) return;
    sess.dead = true;
    if (TM.sess === sess) TM.sess = null;
    if (!gotAny) {
      // 握手前失败：服务端是用普通 HTTP 状态码回的原因，抓一次试连把话说清楚
      setState('bad', '连不上');
      term.write('\r\n\x1b[31m连不上这台主机。\x1b[0m\r\n');
      try {
        await api('/api/ssh/test', { method: 'POST', body: JSON.stringify({ id }) });
      } catch (e) {
        term.write('\x1b[31m' + (e.message || '原因未知') + '\x1b[0m\r\n');
        setState('bad', e.message || '连不上');
      }
    } else if (!sess.exitShown) {
      setState('bad', '连接已断开');
    }  };

  term.onData((d) => { if (ws.readyState === 1) ws.send(new TextEncoder().encode(d)); });
  term.onResize(({ cols, rows }) => {
    if (ws.readyState === 1) ws.send(JSON.stringify({ type: 'resize', cols, rows }));
  });

  // 窗口尺寸变了要重算行列，否则远端还按旧宽度换行
  let raf = 0;
  const onWin = () => {
    cancelAnimationFrame(raf);
    raf = requestAnimationFrame(() => { fitShell(); try { fit.fit(); } catch (e) { /* ignore */ } });
  };
  window.addEventListener('resize', onWin);
  const ro = new ResizeObserver(onWin);
  ro.observe(host.parentElement);
  sess.cleanup = () => {
    sess.dead = true;
    window.removeEventListener('resize', onWin);
    ro.disconnect();
    try { ws.close(); } catch (e) { /* ignore */ }
    try { term.dispose(); } catch (e) { /* ignore */ }
  };
  term.focus();
}

function tmTeardown() {
  if (TM.sess && TM.sess.cleanup) TM.sess.cleanup();
  TM.sess = null;
}

/* ---------------- 页面 ---------------- */
PAGES.term = async (view) => {
  tmTeardown();
  // 页头单独包一层：下面的主机卡片要有间距，不能和标题栏贴在一起
  view.innerHTML = `<div class="tm-head">${pageHead('SSH 终端', '从面板直连远端 shell，凭据只留在本机',
    `<span id="tmLocalWrap"></span><button class="btn btn-primary" data-act="tm-new">${ico('plus', 13)}新增主机</button>`)}</div>` +
    '<div id="tmBody"></div>';
  await tmRenderList();
};

/* ---------------- 事件 ---------------- */
document.addEventListener('click', async (e) => {
  const t = e.target.closest('[data-act]');
  if (!t) return;
  const act = t.dataset.act;
  if (act.indexOf('tm-') !== 0) return;

  if (act === 'tm-new') { tmOpenForm(null); return; }
  if (act === 'tm-cancel') { tmCloseForm(); return; }
  if (act === 'tm-auth') {
    document.querySelectorAll('.tm-seg-b').forEach((b) => b.classList.toggle('on', b === t));
    const isKey = t.dataset.v === 'key';
    const pw = document.querySelector('.tm-pw');
    const key = document.querySelector('.tm-key');
    if (pw) pw.style.display = isKey ? 'none' : '';
    if (key) key.style.display = isKey ? '' : 'none';
    return;
  }
  if (act === 'tm-save') { tmSave(t.dataset.id || ''); return; }
  if (act === 'tm-edit') {
    const h = TM.hosts.find((x) => x.id === t.dataset.id);
    if (h) tmOpenForm(h);
    return;
  }
  if (act === 'tm-del') {
    const h = TM.hosts.find((x) => x.id === t.dataset.id);
    if (!h) return;
    const root = document.querySelector('#modalRoot');
    root.innerHTML = `<div class="mask"><div class="modal"><div class="modal-h">删除主机</div>
      <div class="modal-b">确定删除「${esc(h.name)}」（${esc(h.user)}@${esc(h.host)}）？只删这条配置，不影响远端机器。</div>
      <div class="modal-f"><button class="btn" data-act="tm-cancel">取消</button>
      <button class="btn btn-primary" data-act="tm-del-ok" data-id="${esc(h.id)}">删除</button></div></div></div>`;
    root.querySelector('.mask').addEventListener('click', (ev) => {
      if (ev.target.classList.contains('mask')) root.innerHTML = '';
    });
    return;
  }
  if (act === 'tm-del-ok') {
    try {
      await api('/api/ssh/host/delete', { method: 'POST', body: JSON.stringify({ id: t.dataset.id }) });
      tmCloseForm();
      toast('已删除');
      tmRenderList();
    } catch (err) { toast('删除失败：' + err.message, 3000); }
    return;
  }
  if (act === 'tm-test') {
    const h = TM.hosts.find((x) => x.id === t.dataset.id);
    t.disabled = true;
    const old = t.textContent;
    t.textContent = '连接中…';
    try {
      const r = await api('/api/ssh/test', { method: 'POST', body: JSON.stringify({ id: t.dataset.id }) });
      toast(`通了：${r.ms} ms · ${r.banner || '无系统信息'}`, 4000);
      if (r.fp && h && !h.host_key_fp) h.host_key_fp = r.fp;
    } catch (err) {
      toast('连不上：' + err.message, 6000);
    } finally {
      t.disabled = false;
      t.textContent = old;
    }
    return;
  }
  if (act === 'tm-conn') { tmConnect(t.dataset.id); return; }
  if (act === 'tm-close') {
    tmTeardown();
    tmRenderList();
    return;
  }
  if (act === 'tm-fit') {
    if (TM.sess) { try { TM.sess.fit.fit(); } catch (err) { /* ignore */ } }
    return;
  }
  if (act === 'tm-copy') {
    const sel = TM.sess && TM.sess.term.getSelection();
    if (!sel) { toast('先在终端里选中一段'); return; }
    try {
      await navigator.clipboard.writeText(sel);
      toast('已复制 ' + sel.length + ' 个字符');
    } catch (err) { toast('浏览器不让复制，手动选中吧'); }
    return;
  }
});

/* ============================================================
   XPanel · 认证页（登录 / 首启设置）
   一个页面四种视图，由 GET /api/auth/status 决定：
     no_auth:true      → 说明一句后跳走（必须先判：此时 /login.html 仍可访问）
     authed:true       → 直接跳走，不渲染表单
     initialized:false → 首启 2 步：创建账号 → 完成页 → 进入面板
     initialized:true  → 登录
   另有拒态视图：未初始化且 setup_allowed=false（公网来源）时，渲染前就整屏说明、
   不渲染任何输入框 —— 不必等用户填完两个密码才告诉他不行。

   后端契约：响应 HTTP 200 + ok 字段（401 除外），错误只在 error 里。
   /api/auth/status 带 pass_min 与 setup_allowed；/api/auth/login 失败可能带
   left / locked / locked_sec / retry_after。
   ============================================================ */
(function () {
  'use strict';

  /* 给 login.html 里的兜底脚本一个"我起来了"的信号 */
  window.__xpAuthBooted = true;

  var PASS_MIN_FALLBACK = 8;                 // 只在 status 没带 pass_min（老后端）时兜底
  var minPass = PASS_MIN_FALLBACK;           // status 回来后被 pass_min 覆盖
  var USER_MAX = 32;                         // 后端只 TrimSpace + 判非空，长度上限在前端拦

  var el = {};
  var busy = false;
  var target = '/';                          // 成功后去向（已做过站内校验）

  function $(id) { return document.getElementById(id); }

  /* 只改文本、不重建节点：读屏不会因为重绘把同一条错误播报两遍 */
  function setText(node, s) {
    if (node && node.textContent !== s) node.textContent = s;
  }

  function chars(s) { return Array.from(String(s == null ? '' : s)).length; }

  /* 脚本半路炸掉时别停在"正在检查登录状态…"上让人干等：把原因说出来 */
  window.addEventListener('error', function (e) {
    var f = document.getElementById('bootFail');
    if (!f) return;
    var where = (e.filename || '').split('/').pop();
    f.hidden = false;
    f.textContent = '页面脚本出错：' + (e.message || '未知错误') +
      '（' + where + ':' + (e.lineno || 0) + '）。刷新试试；还在就说明面板版本不匹配。';
  });

  /* ---------------- 网络 ---------------- */

  function ApiError(status, message, extra) {
    this.status = status;
    this.message = message;
    this.left = extra && typeof extra.left === 'number' ? extra.left : undefined;
    this.lockedSec = extra && typeof extra.locked_sec === 'number' ? extra.locked_sec : undefined;
    this.locked = !!(extra && extra.locked === true);
  }

  function api(path, body) {
    var opt = { credentials: 'same-origin', headers: { Accept: 'application/json' } };
    if (body !== undefined) {
      opt.method = 'POST';
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    return fetch(path, opt).then(function (res) {
      return res.text().then(function (raw) {
        var json = null;
        try { json = JSON.parse(raw); } catch (e) { json = null; }
        if (!json || typeof json !== 'object') {
          // 静态服务器 / 旧版本面板 / 白名单漏了接口，都会走到这里
          throw new ApiError(res.status,
            '后端没有返回 JSON（' + path + ' HTTP ' + res.status + '）。面板可能还没启动，或页面与后端版本不匹配。');
        }
        if (res.status === 401) {
          throw new ApiError(401, json.error || '登录状态已失效，请重新登录。');
        }
        if (!json.ok) {
          throw new ApiError(res.status, json.error || ('请求失败（HTTP ' + res.status + '）'), json);
        }
        return json.data === undefined ? json : json.data;
      });
    }, function () {
      throw new ApiError(0, '连不上面板后端，检查网络或面板是否在运行。');
    });
  }

  /* ---------------- 回跳地址 ---------------- */

  /* 只接受「#/ 开头的 hash 视图」或「单个 / 开头的站内路径」，其它一律作废。
     挡掉 //evil.com、/\evil.com、http(s):、javascript: 这类开放重定向。 */
  function safeNext(raw) {
    var s = String(raw == null ? '' : raw).trim();
    if (!s) return '';
    if (s.indexOf('#/') === 0) return '/' + s;                   // app.js 的 authGuard 存的是 location.hash
    if (s.charAt(0) !== '/') return '';
    if (s.charAt(1) === '/' || s.charAt(1) === '\\') return '';
    if (/^\/login(\.html)?([?#]|$)/i.test(s)) return '';         // 不回登录页自己
    return s;
  }

  function takeKey(key) {
    var v = '';
    try {
      v = sessionStorage.getItem(key) || '';
      if (v) sessionStorage.removeItem(key);                      // 读完就删：只生效一次
    } catch (e) { v = ''; }
    return v;
  }

  /* 优先级：app.js 401 拦截写的键 → 直接打开带的 ?next= → 首页 */
  function resolveTarget() {
    var hit = safeNext(takeKey('xpanel_last_route'));
    if (hit) return hit;
    var q = '';
    try { q = new URLSearchParams(location.search).get('next') || ''; } catch (e) { q = ''; }
    return safeNext(q) || '/';
  }

  function go() {
    location.replace(target);   // replace：避免回退键又回到登录页
  }

  /* ---------------- 错误展示 ---------------- */

  /* 表单级错误：位置固定（字段下方 16 / 主按钮上方 16），只用一条。
     整段拼成一个字符串再写节点：role=alert 只播报一次。 */
  function setBar(bar, msg, kind) {
    if (!bar) return;
    if (msg) {
      if (kind === 'warn') bar.classList.add('is-warn');
      else bar.classList.remove('is-warn');
      setText(bar, msg);
      bar.classList.add('on');
    } else {
      bar.classList.remove('on');
      bar.classList.remove('is-warn');
      setText(bar, '');
    }
  }

  /* 字段级错误：aria-invalid + 字段下方 12px 说明，不再叠加 live 区域 */
  function setFieldError(input, errEl, msg) {
    if (!input) return;
    if (msg) {
      input.setAttribute('aria-invalid', 'true');
      setText(errEl, msg);
      errEl.classList.add('on');
    } else {
      input.removeAttribute('aria-invalid');
      setText(errEl, '');
      errEl.classList.remove('on');
    }
  }

  function setBusy(ctx, on, label) {
    busy = on;
    ctx.btn.disabled = on;
    ctx.btn.setAttribute('aria-busy', on ? 'true' : 'false');
    ctx.form.setAttribute('aria-busy', on ? 'true' : 'false');
    ctx.spin.hidden = !on;
    setText(ctx.label, label);
    ctx.inputs.forEach(function (i) { i.disabled = on; });
  }

  /* ---------------- 校验 ---------------- */

  function checkSetupUser(showEmpty) {
    var v = el.suUser.value.trim();
    var msg = '';
    if (!v) msg = showEmpty ? '账号不能是空的。' : '';
    else if (chars(v) > USER_MAX) msg = '账号最多 ' + USER_MAX + ' 个字符。';
    setFieldError(el.suUser, el.suUserErr, msg);
    return msg;
  }

  function passHintText() {
    return '至少 ' + minPass + ' 位，建议 12 位以上，混合字母、数字与符号。';
  }

  /* status 带回 pass_min 后刷新静态提示（门槛以后端为准，前端不留第二份真相） */
  function applyMinPass() {
    setText(el.suPassHint, passHintText());
  }

  function checkSetupPass() {
    var v = el.suPass.value;
    var n = chars(v);
    var msg = '';
    if (!v) msg = '密码不能是空的。';
    else if (n < minPass) msg = '密码至少 ' + minPass + ' 位，还差 ' + (minPass - n) + ' 位。';
    setFieldError(el.suPass, el.suPassErr, msg);

    // 弱口令只提示、不阻断（后端也只强制 8 位）；走 hint 通道，不新增样式
    var tip = (!msg && /^\d+$/.test(v)) ? ' 这个密码只用了数字，建议再加字母。' : '';
    setText(el.suPassHint, passHintText() + tip);
    return msg;
  }

  function checkSetupPass2(showEmpty) {
    var v = el.suPass2.value;
    var msg = '';
    if (!v) msg = showEmpty ? '再输入一次同样的密码。' : '';
    else if (v !== el.suPass.value) msg = '两次输入的密码不一致。';
    setFieldError(el.suPass2, el.suPass2Err, msg);
    return msg;
  }

  function checkLoginUser(showEmpty) {
    var msg = (!el.liUser.value.trim() && showEmpty) ? '账号不能是空的。' : '';
    setFieldError(el.liUser, el.liUserErr, msg);
    return msg;
  }

  function checkLoginPass(showEmpty) {
    var msg = (!el.liPass.value && showEmpty) ? '密码不能是空的。' : '';
    setFieldError(el.liPass, el.liPassErr, msg);
    return msg;
  }

  /* ---------------- 视图切换 ---------------- */

  var VIEWS = ['setup', 'blocked', 'login', 'noauth'];

  function showView(name) {
    VIEWS.forEach(function (v) { if (el[v]) el[v].hidden = (v !== name); });
    // 首启与拒态用 480 卡（完成页的地址块 + 复制要一行放得下），登录用 400
    el.card.classList.toggle('wide', name === 'setup' || name === 'blocked');
  }

  function setStep(n) {
    [el.step1, el.step2].forEach(function (node, i) {
      if (!node) return;
      var on = (i + 1) === n;
      node.classList.toggle('is-on', on);
      if (on) node.setAttribute('aria-current', 'step');
      else node.removeAttribute('aria-current');
    });
  }

  function showSetupForm() {
    document.title = '设置管理员 · XPanel';
    showView('setup');
    el.suFormView.hidden = false;
    el.suDoneView.hidden = true;
    setStep(1);
    el.suUser.focus();
    el.suUser.select();          // 默认 admin 全选，想改直接打字覆盖
  }

  function baseUrl() {
    // 用用户此刻能打开的 origin（反代带子路径时也带上子路径），不用服务端探测的监听地址
    return location.origin + location.pathname.replace(/[^/]*$/, '');
  }

  function showDone(user) {
    document.title = '设置管理员 · XPanel';
    showView('setup');
    el.suFormView.hidden = true;
    el.suDoneView.hidden = false;
    setStep(2);
    setText(el.addrText, baseUrl());
    setText(el.doneLede, '下次打开这个地址，用账号 ' + user + ' 登录。');
    el.suEnter.focus();
  }

  /* 拒态：不渲染任何输入框，只解释原因与两条可用路径。焦点落到 h1（tabindex="-1"） */
  function showBlocked() {
    document.title = '设置管理员 · XPanel';
    showView('blocked');
    el.bkTitle.focus();
  }

  /* 提交被拒后按后端的权威状态校正一次：只有明确 setup_allowed===false 才切拒态屏。
     字段缺失或读不到状态 → 保持表单 + 错误条，不让用户被锁在说明页里。 */
  function maybeBlocked() {
    api('/api/auth/status').then(function (st) {
      if (st && st.initialized === false && st.setup_allowed === false) showBlocked();
    }).catch(function () { /* 读不到就维持现状 */ });
  }

  function showLogin(name) {
    document.title = '登录 · XPanel';
    showView('login');

    var pre = String(name || '').trim();
    if (!pre) {
      try { pre = localStorage.getItem('xpanel_user') || ''; } catch (e) { pre = ''; }
    }
    if (pre) el.liUser.value = pre;

    sessionNotice();

    // 账号已预填 → 焦点直接到密码框，少一次 Tab
    (el.liUser.value ? el.liPass : el.liUser).focus();
  }

  function showNoAuth() {
    document.title = '已关闭登录 · XPanel';
    showView('noauth');
    // 让这句话有机会被看见（role=status 也会播报），随后再跳
    setTimeout(go, 800);
  }

  /* 状态条（不是错误条）：过期 / 已退出 / 密码已更新，三选一 */
  function sessionNotice() {
    var msg = '';
    var generic = takeKey('xpanel_notice');      // app.js / 设置页可选写的短标志
    var expired = takeKey('xpanel_expired');     // 现有 401 拦截写的键
    if (generic === 'logout' || generic === 'bye') msg = '已退出登录。';
    else if (generic === 'passwd' || generic === 'password') msg = '密码已更新，请用新密码重新登录。';
    else if (expired === '1' || generic === 'expired') msg = '登录已过期，请重新登录。';
    if (!msg) return;
    setText(el.notice, msg);
    el.notice.hidden = false;
  }

  /* ---------------- 提交：首启 ---------------- */

  function submitSetup(ev) {
    if (ev) ev.preventDefault();
    if (busy) return;
    setBar(el.suBar, '');

    var firstBad = null;
    if (checkSetupUser(true)) firstBad = el.suUser;
    if (checkSetupPass() && !firstBad) firstBad = el.suPass;
    if (checkSetupPass2(true) && !firstBad) firstBad = el.suPass2;

    if (firstBad) {
      firstBad.focus();
      if (firstBad.select) firstBad.select();
      return;
    }

    var user = el.suUser.value.trim();
    setBusy(el.su, true, '正在创建…');
    api('/api/auth/setup', { user: user, password: el.suPass.value }).then(function (data) {
      setBusy(el.su, false, '创建账号');
      // 首启不拼 next：成功后只到完成页，由用户点「进入面板」回首页
      try {
        sessionStorage.removeItem('xpanel_last_route');
      } catch (e) { /* 隐私模式 */ }
      showDone((data && data.user) || user);
    }).catch(function (err) {
      setBusy(el.su, false, '创建账号');
      // 被拒绝时不去猜文案：重新问一次 status，由 setup_allowed 说话
      maybeBlocked();
      setBar(el.suBar, err.message);
      el.suPass.value = '';
      el.suPass2.value = '';
      checkSetupPass();
      checkSetupPass2(false);
      var back = /密码|位/.test(err.message) ? el.suPass : el.suUser;
      back.focus();
      if (back.select) back.select();
    });
  }

  /* ---------------- 提交：登录 ---------------- */

  function submitLogin(ev) {
    if (ev) ev.preventDefault();
    if (busy) return;
    setBar(el.liBar, '');

    var firstBad = null;
    if (checkLoginUser(true)) firstBad = el.liUser;
    if (checkLoginPass(true) && !firstBad) firstBad = el.liPass;
    if (firstBad) {
      firstBad.focus();
      if (firstBad.select) firstBad.select();
      return;
    }

    var user = el.liUser.value.trim();
    setBusy(el.li, true, '正在验证…');
    api('/api/auth/login', {
      user: user,
      password: el.liPass.value,
      remember: el.liRemember.checked
    }).then(function () {
      try {
        localStorage.setItem('xpanel_user', user);            // 只存账号，不存密码
        sessionStorage.removeItem('xpanel_last_route');
        sessionStorage.removeItem('xpanel_expired');
        sessionStorage.removeItem('xpanel_notice');
      } catch (e) { /* 隐私模式：存不了就算了 */ }
      go();
    }).catch(function (err) {
      setBusy(el.li, false, '登录');
      // 只认 typeof number：通用 fail() 只有 error，别把 undefined 当 0
      var msg = err.message;                                  // 后端原话，不改写、不自己算分钟
      var kind = '';
      if (typeof err.left === 'number') {
        if (err.left > 0) {
          msg += ' · 还可尝试 ' + err.left + ' 次';
        } else {
          // left===0：刚触发锁定（error 里已带时长）或锁定期内（另带 locked_sec），
          // 两种都只换样式。锁定期内**不禁用**按钮：禁用满期后没人帮它解锁，
          // 用户会停在一张点不动的页面上；点一下直接看到后端那句锁定文案更好。
          kind = 'warn';
        }
      }
      setBar(el.liBar, msg, kind);
      // 密码不清空，只全选：既保留已输入的内容，也让改动一次按键就覆盖
      el.liPass.focus();
      el.liPass.select();
    });
  }

  /* ---------------- 密码可见 ---------------- */

  function wireEye(btn) {
    var input = $(btn.getAttribute('data-eye'));
    if (!input) return;
    btn.addEventListener('click', function () {
      var next = input.type === 'password';
      input.type = next ? 'text' : 'password';
      btn.setAttribute('aria-pressed', next ? 'true' : 'false');
      btn.setAttribute('aria-label', next ? '隐藏密码' : '显示密码');
      input.focus();
      var n = input.value.length;
      try { input.setSelectionRange(n, n); } catch (e) { /* 某些浏览器不支持就算了 */ }
    });
  }

  /* ---------------- 复制地址（完成页） ---------------- */

  function flashBtn(btn, txt) {
    if (!btn) return;
    var old = btn.getAttribute('data-label') || btn.textContent;
    btn.setAttribute('data-label', old);
    setText(btn, txt);
    setTimeout(function () { setText(btn, old); }, 1600);
  }

  function legacyCopy(s) {
    var ta = document.createElement('textarea');
    ta.value = s;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-1000px';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
    document.body.removeChild(ta);
    return ok;
  }

  function copyText(s, btn) {
    var done = function () { flashBtn(btn, '已复制'); };
    var fail = function () { flashBtn(btn, '复制失败'); };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(s).then(done, function () {
        if (legacyCopy(s)) done(); else fail();
      });
    } else if (legacyCopy(s)) {
      done();
    } else {
      fail();
    }
  }

  /* ---------------- 启动 ---------------- */

  function boot() {
    el = {
      card: $('card'),
      boot: $('boot'),
      bootFail: $('bootFail'),

      setup: $('setup'),
      step1: $('step-1'),
      step2: $('step-2'),
      suFormView: $('su-form-view'),
      suDoneView: $('su-done-view'),
      doneLede: document.querySelector('#su-done-view .lede'),
      addrText: $('addr-text'),
      addrCopy: $('addr-copy'),
      suEnter: $('su-enter'),

      suUser: $('su-user'),
      suUserErr: $('su-user-err'),
      suPass: $('su-pass'),
      suPassErr: $('su-pass-err'),
      suPassHint: $('su-pass-hint'),
      suPass2: $('su-pass2'),
      suPass2Err: $('su-pass2-err'),
      suBar: $('su-bar'),
      su: {
        btn: $('su-submit'),
        label: $('su-label'),
        spin: $('su-spin'),
        form: $('setup-form'),
        inputs: [$('su-user'), $('su-pass'), $('su-pass2')]
      },

      blocked: $('blocked'),
      bkTitle: $('bk-h'),
      bkRetry: $('bk-retry'),

      login: $('login'),
      notice: $('notice'),
      liUser: $('li-user'),
      liUserErr: $('li-user-err'),
      liPass: $('li-pass'),
      liPassErr: $('li-pass-err'),
      liRemember: $('li-remember'),
      liBar: $('li-bar'),
      li: {
        btn: $('li-submit'),
        label: $('li-label'),
        spin: $('li-spin'),
        form: $('login-form'),
        inputs: [$('li-user'), $('li-pass'), $('li-remember')]
      },

      noauth: $('noauth'),
      foot: $('foot')
    };

    if (!el.setup || !el.login) return;   // 页面被改坏时安静退出，不抛一堆错

    target = resolveTarget();
    if (el.bootFail) el.bootFail.hidden = true;

    el.su.form.addEventListener('submit', submitSetup);
    el.li.form.addEventListener('submit', submitLogin);
    // Enter 天然提交：这里不接管 keydown

    Array.prototype.forEach.call(document.querySelectorAll('.eye'), wireEye);

    // 实时校验：不满足才说话，不打扰正在输入的人
    el.suUser.addEventListener('input', function () { checkSetupUser(false); });
    el.suPass.addEventListener('input', checkSetupPass);
    el.suPass2.addEventListener('input', function () { checkSetupPass2(false); });
    el.suUser.addEventListener('blur', function () { checkSetupUser(true); });
    el.suPass.addEventListener('blur', checkSetupPass);
    el.suPass2.addEventListener('blur', function () { checkSetupPass2(true); });

    el.liUser.addEventListener('input', function () { checkLoginUser(false); });
    el.liPass.addEventListener('input', function () { checkLoginPass(false); });
    el.liUser.addEventListener('blur', function () { checkLoginUser(true); });

    // 完成页：进入面板 / 复制地址（都不发请求）
    el.suEnter.addEventListener('click', function () { location.replace('/'); });
    el.addrCopy.addEventListener('click', function () {
      copyText(el.addrText.textContent, el.addrCopy);
    });

    // 拒态：重新检测 = 重新问一次 status（用户可能已经换到内网地址），
    // 只重跑状态判定，不重新绑定事件（否则监听器会叠一层）
    el.bkRetry.addEventListener('click', function () {
      checkStatus();          // 重发 GET /api/auth/status，判权限；不重发 POST setup
    });

    // 版本号：拿不到就不显示版本，页脚只留「数据只存本机」
    api('/api/ping').then(function (p) {
      if (p && p.version) {
        setText(el.foot, 'XPanel v' + String(p.version).replace(/^v/i, '') + ' · 数据只存本机');
      }
    }).catch(function () { /* 静默：页脚已有兜底文案 */ });

    checkStatus();
  }

  /* 状态判定：顺序不能换 —— no_auth 时后端把 authed 也报成 true */
  function checkStatus() {
    api('/api/auth/status').then(function (st) {
      if (el.boot) el.boot.hidden = true;
      if (!st || typeof st !== 'object') throw new ApiError(0, '登录状态读不出来。');
      if (st.no_auth) { showNoAuth(); return; }
      if (st.authed) { go(); return; }                        // 已登录：别让表单闪一下
      // 密码门槛以后端为准；status 没带（老后端）就沿用 8
      minPass = (typeof st.pass_min === 'number' && st.pass_min > 0) ? st.pass_min : PASS_MIN_FALLBACK;
      applyMinPass();
      if (st.initialized === false) {
        // setup_allowed 缺失（老后端 / 接口 404 的静态预览）一律按 true：
        // 绝不能因为"没有这个字段"把用户锁死在拒态屏
        if (st.setup_allowed === false) showBlocked();
        else showSetupForm();
      } else {
        showLogin(st.user);
      }
    }).catch(function (err) {
      if (el.boot) el.boot.hidden = true;
      // 接口不可用（静态服务器预览 / 后端没起 / 旧版本）也要看得见版式和原因，不能白屏
      showLogin('');
      setBar(el.liBar, '读不到登录状态：' + err.message + ' 面板可能还没启动，或页面与后端版本不匹配。');
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot, { once: true });
  } else {
    boot();
  }
})();

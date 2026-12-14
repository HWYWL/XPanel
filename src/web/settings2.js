/* 软件设置：通用 / 通知 / AI 助手 / 网络 四页签 */

const ST2 = {
  root: null,
  tab: 'general',
  cfg: null,
  chans: [],
  types: [],
  cats: [],
  ai: { presets: [], models: [], key: null, today: 0, testing: false, modelsLoading: false, msg: '', ok: true, keyInput: '' },
  proxy: { res: null, testing: false, msg: '' },
  lan: null,
  saveState: 'saved',
  saveErr: '',
  saveTimer: null,
  editing: null,
  pickerOpen: false,
  testRes: {},
  testing: '',
  migOpen: false,
  diagBusy: false,
  briefMsg: '',
};

const ST2_LOCKED = ['home', 'settings', 'about'];
const ST2_CH_ICO = { mail: 'bell', webhook: 'link', serverchan: 'bolt', pushplus: 'spark' };

/* ---------------- 状态读写 ---------------- */

function st2Get(path) {
  const ps = path.split('.');
  let o = ST2.cfg;
  for (let i = 0; i < ps.length; i++) {
    if (o == null) return undefined;
    o = o[ps[i]];
  }
  return o;
}

function st2Set(path, v, touch) {
  const ps = path.split('.');
  let o = ST2.cfg;
  for (let i = 0; i < ps.length - 1; i++) {
    if (o[ps[i]] == null) o[ps[i]] = {};
    o = o[ps[i]];
  }
  o[ps[ps.length - 1]] = v;
  if (touch !== false) st2Touch();
}

function st2Touch() {
  ST2.saveState = 'saving';
  st2PaintSave();
  clearTimeout(ST2.saveTimer);
  ST2.saveTimer = setTimeout(st2Save, 500);
}

async function st2Save() {
  try {
    const d = await api('/api/settings/save', { method: 'POST', body: JSON.stringify(ST2.cfg) });
    ST2.cfg = d;
    S.settings = d;
    ST2.saveState = 'saved';
    ST2.saveErr = '';
    renderNav();
  } catch (e) {
    ST2.saveState = 'error';
    ST2.saveErr = e.message;
  }
  st2PaintSave();
}

function st2PaintSave() {
  const el = $('#st2Save');
  if (!el) return;
  if (ST2.saveState === 'saving') el.innerHTML = '<i class="st2-dot"></i>保存中…';
  else if (ST2.saveState === 'error') el.innerHTML = `<span class="st2-err">保存失败：${esc(ST2.saveErr)}</span><button class="st2-act" data-act="st2-retry">重试</button>`;
  else el.innerHTML = '<i class="st2-dot ok"></i>所有改动已自动保存';
  el.className = 'st2-save is-' + ST2.saveState;
}

/* ---------------- 载入与绘制 ---------------- */

async function st2Load() {
  const d = await api('/api/settings2');
  ST2.cfg = d.settings;
  ST2.chans = d.channels || [];
  ST2.types = d.channel_types || [];
  ST2.cats = d.cats || [];
  ST2.ai.presets = d.ai_presets || [];
  ST2.ai.key = d.ai_key || { has_key: false };
  ST2.ai.today = d.ai_today || 0;
  ST2.ai.models = [];
  ST2.ai.keyInput = '';
  ST2.lan = d.lan || null;
  S.settings = d.settings;
}

PAGES.settings = async (view) => {
  ST2.root = view;
  ST2.saveState = 'saved';
  view.innerHTML = pageHead('软件设置', '配置保存在本机，不采集、不上传任何数据', '') +
    '<div class="panel" style="border-radius:0 0 8px 8px;border-top:none"><div class="panel-body"><div class="empty" style="padding:32px">正在读取设置…</div></div></div>';
  try {
    await st2Load();
  } catch (e) {
    view.innerHTML = pageHead('软件设置', '配置保存在本机，不采集、不上传任何数据', '') +
      `<div class="panel" style="border-radius:0 0 8px 8px;border-top:none"><div class="panel-body"><div class="empty" style="padding:32px">读取设置失败：${esc(e.message)}</div></div></div>`;
    return;
  }
  st2Paint();
};

function st2Paint() {
  const v = ST2.root;
  if (!v) return;
  // 窄屏：页头右上的保存状态和「恢复默认」会把标题挤成竖排，挪到页签下面一行
  const narrow = window.innerWidth < 760;
  const saveBox = `<div class="st2-save is-saved" id="st2Save"></div>`;
  const resetBtn = '<button class="btn btn-sm" data-act="st2-reset" title="把界面显示、大屏、通知策略恢复成出厂值；Key / 渠道密钥 / 代理地址保持不动">恢复默认</button>';
  v.innerHTML = pageHead('软件设置', '配置保存在本机，不采集、不上传任何数据', narrow ? '' : saveBox + resetBtn) +
    `<div class="panel" style="border-radius:0 0 8px 8px;border-top:none"><div class="panel-body">
      ${narrow ? `<div class="st2-toolbar">${saveBox}${resetBtn}</div>` : ''}
      <div class="tabs st2-tabs">
        ${[['general', '通用', 'settings'], ['notify', '通知', 'bell'], ['ai', 'AI 助手', 'spark'], ['net', '网络', 'globe']]
          .map(([k, n, ic]) => `<div class="tab ${ST2.tab === k ? 'active' : ''}" data-act="st2-tab" data-tab="${k}">${ico(ic, 14)}<span>${n}</span></div>`).join('')}
      </div>
      <div id="st2Body">${st2TabHtml()}</div>
    </div></div>`;
  st2PaintSave();
}

function st2PaintBody() {
  const el = $('#st2Body');
  if (el) el.innerHTML = st2TabHtml();
}

function st2TabHtml() {
  if (ST2.tab === 'notify') return st2NotifyTab();
  if (ST2.tab === 'ai') return st2AiTab();
  if (ST2.tab === 'net') return st2NetTab();
  return st2GeneralTab();
}

/* ---------------- 通用 ---------------- */

function st2GeneralTab() {
  return st2NavCard() + st2AccountCard() + st2ScreenCard() + st2MaintCard();
}

// 账号：XPanel 自带登录，所以改密码和退出要有个正经入口
function st2AccountCard() {
  const a = (typeof AUTH !== 'undefined' && AUTH) || {};
  // 关掉登录的部署（XPANEL_NO_AUTH=1）不该出现改密码/退出这些点不动的按钮。
  // 桌面客户端是例外：本机确实不用登录，但手机从局域网进来要用密码，得给个设置入口。
  if (a.no_auth && !a.client_mode) return '';
  const u = a.user || 'admin';
  if (a.client_mode && !a.initialized) {
    return `<div class="card st2-card">
      <div class="st2-card-h">
        <div><div class="st2-card-t">${ico('shield', 14)}访问密码</div>
          <div class="st2-card-s">这台电脑上用不着登录；手机从局域网打开面板时要用它，所以先设一个</div></div>
        <div class="st2-card-a"><b class="st2-state">未设置</b></div>
      </div>
      <div class="st2-row">
        <span class="st2-l">设置密码</span>
        <span class="st2-c st2-pwrow">
          <input class="inp st2-w-sm" type="password" id="st2PwSet" placeholder="至少 8 位" autocomplete="new-password">
          <input class="inp st2-w-sm" type="password" id="st2PwSet2" placeholder="再输一次" autocomplete="new-password">
          <button class="btn btn-sm btn-primary" data-act="st2-pw-setup">保存密码</button>
        </span>
      </div>
      <div class="st2-row"><span class="st2-l"></span><span class="st2-c"><span class="st2-hint">账号名固定 admin。忘了密码：停掉面板，删掉数据目录里的 auth.json 再启动。</span></span></div>
    </div>`;
  }
  const sub = a.no_auth
    ? '本机免登录；这个密码用于手机等局域网设备访问面板'
    : `当前账号 <b>${esc(u)}</b>；会话存在内存里，面板重启后需要重新登录`;
  return `<div class="card st2-card">
    <div class="st2-card-h">
      <div><div class="st2-card-t">${ico('shield', 14)}登录账号</div>
        <div class="st2-card-s">${sub}</div></div>
      ${a.no_auth ? '' : '<div class="st2-card-a"><button class="st2-act danger" data-act="st2-logout">退出登录</button></div>'}
    </div>
    <div class="st2-row">
      <span class="st2-l">修改密码</span>
      <span class="st2-c st2-pwrow">
        <input class="inp st2-w-sm" type="password" id="st2PwOld" placeholder="原密码" autocomplete="current-password">
        <input class="inp st2-w-sm" type="password" id="st2PwNew" placeholder="新密码（至少 8 位）" autocomplete="new-password">
        <input class="inp st2-w-sm" type="password" id="st2PwNew2" placeholder="再输一次" autocomplete="new-password">
        <button class="btn btn-sm btn-primary" data-act="st2-pw-save">改密码</button>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l"></span>
      <span class="st2-c"><span class="st2-hint">改完会退出所有已登录的会话（包括当前这个），需要用新密码重新登录。忘了密码：停掉面板，删掉数据目录里的 auth.json 再启动。</span></span>
    </div>
  </div>`;
}

function st2NavCard() {
  const hidden = ST2.cfg.nav_hidden || [];
  const groups = NAV.map((g) => {
    const items = g.items.map((n) => {
      const lock = ST2_LOCKED.includes(n.id);
      const on = lock || !hidden.includes(n.id);
      return `<label class="st2-nvi ${on ? 'on' : ''} ${lock ? 'lock' : ''}" title="${lock ? '固定显示，不能隐藏' : (on ? '点一下隐藏' : '已隐藏，点一下显示回来')}">
        <input type="checkbox" ${on ? 'checked' : ''} ${lock ? 'disabled' : ''} data-act="st2-nav" data-id="${n.id}">
        <span class="st2-nvi-ic">${ico(n.ico, 14)}</span><span class="st2-nvi-n">${esc(n.name)}</span>
        ${lock ? '<span class="st2-nvi-lock">固定</span>' : ''}
      </label>`;
    }).join('');
    return `<div class="st2-nvg">${g.group ? `<div class="st2-nvgt">${esc(g.group)}</div>` : ''}<div class="st2-nvgi">${items}</div></div>`;
  }).join('');
  return `<div class="card st2-card">
    <div class="st2-card-h">
      <div><div class="st2-card-t">${ico('settings', 14)}左侧菜单显示哪些</div>
        <div class="st2-card-s">用不到的页面点一下就隐藏，再点显示回来；首页 / 软件设置 / 关于固定显示</div></div>
      <div class="st2-card-a">${hidden.length ? `<span class="st2-cnt">已隐藏 ${hidden.length} 项</span><button class="st2-act" data-act="st2-nav-all">全部显示</button>` : ''}</div>
    </div>
    <div class="st2-nvgroups">${groups}</div>
  </div>`;
}

function st2ScreenCard() {
  const c = ST2.cfg;
  return `<div class="card st2-card">
    <div class="st2-card-h"><div>
      <div class="st2-card-t">${ico('monitor', 14)}监控大屏</div>
      <div class="st2-card-s">NAS 运行状态一屏看完（CPU / 内存 / 硬盘 / 网络），1920×1080 等比缩放；不占左侧菜单</div>
    </div></div>
    <div class="st2-row">
      <span class="st2-l">启用</span>
      <span class="st2-c">
        <span class="switch ${c.screen_enabled ? 'on' : ''}" data-act="st2-bool" data-path="screen_enabled"></span>
        首页右上角显示「监控大屏」按钮
        <span class="st2-hint">关掉只是隐藏入口，直接访问 #/screen 仍然可用</span>
      </span>
    </div>
    ${c.screen_enabled !== false ? `<div class="st2-row">
      <span class="st2-l">打开方式</span>
      <span class="st2-c">
        <label class="st2-radio"><input type="radio" name="st2ScreenOpen" value="embed" data-set="screen_open" ${c.screen_open === 'embed' ? 'checked' : ''}>内置打开</label>
        <label class="st2-radio"><input type="radio" name="st2ScreenOpen" value="window" data-set="screen_open" ${c.screen_open !== 'embed' ? 'checked' : ''}>外置打开</label>
        <span class="st2-hint">${c.screen_open === 'embed' ? '在面板内嵌窗口打开（当前版本与「外置」一致）' : '浏览器新标签打开'}</span>
      </span>
    </div>` : ''}
    <div class="st2-row">
      <span class="st2-l">访问密码</span>
      <span class="st2-c">
        <input class="inp st2-w" type="password" data-set="screen_pass" value="${esc(c.screen_pass || '')}" placeholder="留空 = 不设密码" autocomplete="new-password">
        <span class="st2-hint">设置后打开大屏需要输入密码（通过后 30 天内免输）；不影响后台与接口</span>
      </span>
    </div>
  </div>`;
}

function st2MaintCard() {
  const c = ST2.cfg;
  return `<div class="card st2-card">
    <div class="st2-card-h"><div>
      <div class="st2-card-t">${ico('database', 14)}数据与维护</div>
      <div class="st2-card-s">通知记录在本地越攒越多；诊断包和配置迁移是随时能导的</div>
    </div></div>
    <div class="st2-row">
      <span class="st2-l">事件保留</span>
      <span class="st2-c">
        <input class="inp st2-w-sm" type="number" min="50" max="5000" step="50" data-set="event_keep_count" data-num="1" value="${c.event_keep_count || 200}"> 条
        <span class="st2-hint">超出后丢掉最老的记录</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">病毒扫描</span>
      <span class="st2-c">
        <span class="switch ${c.auto_quarantine ? 'on' : ''}" data-act="st2-bool" data-path="auto_quarantine"></span>
        命中后自动隔离 <span class="st2-hint">默认只报告，由你决定</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">诊断包</span>
      <span class="st2-c">
        打包系统信息、配置（密钥已抹掉）与日志，遇到问题时便于排查
        <button class="st2-act brand" data-act="st2-diag" ${ST2.diagBusy ? 'disabled' : ''}>${ST2.diagBusy ? '打包中…' : '导出'}</button>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">配置迁移</span>
      <span class="st2-c">
        把通知渠道、阈值、菜单、AI 与代理设置打包带走，换机器不用重配
        <button class="st2-act brand" data-act="st2-mig">${ST2.migOpen ? '收起' : '导出'}</button>
        <button class="st2-act" data-act="st2-mig-import">导入…</button>
        <input type="file" id="st2MigFile" accept="application/json,.json" style="display:none">
      </span>
    </div>
    ${ST2.migOpen ? `<div class="st2-migbox">
      <div class="st2-hint">导出的 JSON 里有通知渠道的密钥（SMTP 授权码、机器人 token），别随手发群里。</div>
      <div class="row" style="gap:8px;margin-top:8px">
        <button class="btn btn-sm btn-primary" data-act="st2-mig-download">下载配置文件</button>
        <button class="btn btn-sm" data-act="st2-mig-import">从文件导入</button>
      </div>
    </div>` : ''}
  </div>`;
}

/* ---------------- 通知 ---------------- */

function st2NotifyTab() {
  return st2ChannelCard() + st2MatrixCard() + st2WhenCard() + st2BriefCard();
}

function st2ChTypeName(t) {
  const x = ST2.types.find((y) => y.id === t);
  return x ? x.name : t;
}

function st2ChannelCard() {
  const list = ST2.chans;
  const cards = list.map((c) => {
    const res = ST2.testRes[c.id];
    const mutedN = (c.muted || []).length;
    const catTxt = mutedN === 0 ? '收全部类别' : `收 ${ST2.cats.length - mutedN} 类 · 不收 ${mutedN} 类`;
    let testTxt = '还没测试过';
    let testCls = 'dim';
    if (c.last_test_at) {
      testTxt = c.last_test_ok ? '上次测试成功' : '上次测试失败';
      testCls = c.last_test_ok ? 'ok' : 'bad';
    }
    return `<div class="st2-nch ${c.enabled ? '' : 'off'}">
      <div class="st2-nch-h">
        <span class="st2-nch-ic">${ico(ST2_CH_ICO[c.type] || 'bell', 14)}</span>
        <div class="st2-nch-main">
          <div class="st2-nch-n" title="${esc(c.name)}">${esc(c.name)}</div>
          <div class="st2-nch-sub">${esc(st2ChTypeName(c.type))}${c.daily ? ' · 收每日简报' : ''}</div>
          <div class="st2-nch-cats">${catTxt}</div>
        </div>
        <span class="switch ${c.enabled ? 'on' : ''}" data-act="st2-ch-toggle" data-id="${c.id}" title="${c.enabled ? '已启用，点击停用' : '已停用，点击启用'}"></span>
      </div>
      <div class="st2-nch-meta">
        <span class="st2-nch-test ${testCls}"><i class="st2-dot ${testCls}"></i>${testTxt}${c.fail_count ? ` · 连续失败 ${c.fail_count} 次` : ''}</span>
      </div>
      ${res ? `<div class="st2-nch-res ${res.ok ? 'ok' : 'bad'}">${res.ok ? `测试成功 · ${res.latency}ms` : `测试失败 · ${esc(res.error || '未知原因')}`}</div>` : ''}
      <div class="st2-nch-btns">
        <button class="st2-act" data-act="st2-ch-test" data-id="${c.id}" ${ST2.testing ? 'disabled' : ''}>${ST2.testing === c.id ? '测试中…' : '测试'}</button>
        <button class="st2-act" data-act="st2-ch-edit" data-id="${c.id}">编辑</button>
        <button class="st2-act danger" data-act="st2-ch-del" data-id="${c.id}">删除</button>
      </div>
    </div>`;
  }).join('');

  return `<div class="card st2-card">
    <div class="st2-card-h"><div>
      <div class="st2-card-t">${ico('bell', 14)}通知渠道</div>
      <div class="st2-card-s">任务出问题时推到手机上；先在这里加渠道，再在「通知什么」里勾每一类发给谁</div>
    </div><div class="st2-card-a">
      <button class="st2-act brand" data-act="st2-ch-add">${ico('plus', 12)}添加渠道</button>
    </div></div>
    ${list.length ? `<div class="st2-nchgrid">${cards}</div>` : `<div class="st2-empty">
      <span>还没有通知渠道，现在只记在应用内通知中心</span>
      <button class="st2-act" data-act="st2-ch-add">添加渠道</button></div>`}
  </div>`;
}

function st2MatrixCard() {
  if (!ST2.chans.length) {
    return `<div class="card st2-card">
      <div class="st2-card-h"><div><div class="st2-card-t">${ico('list', 14)}通知什么</div>
        <div class="st2-card-s">每一类事件发给哪个渠道，在格子里勾；应用内的铃铛永远全收，不受这里影响</div></div></div>
      <div class="st2-empty">还没有渠道。先在上面加一个，再回来勾这里。</div>
    </div>`;
  }
  const head = ST2.chans.map((c) => `<th class="${c.enabled ? '' : 'off'}" title="${esc(c.name)}${c.enabled ? '' : '（已停用）'}">
      <span class="st2-mx-ico">${ico(ST2_CH_ICO[c.type] || 'bell', 12)}</span><span class="st2-mx-ch">${esc(c.name)}</span></th>`).join('');
  const rows = ST2.cats.map((cat) => {
    const cells = ST2.chans.map((c) => {
      const on = !(c.muted || []).includes(cat.key);
      return `<td class="${c.enabled ? '' : 'off'}"><span class="switch sm ${on ? 'on' : ''}" data-act="st2-mx" data-id="${c.id}" data-cat="${cat.key}" title="${on ? '发给' : '不发给'} ${esc(c.name)} · 点击切换"></span></td>`;
    }).join('');
    return `<tr><td class="st2-mx-cat"><b>${esc(cat.name)}</b><em>${esc(cat.desc || '')}</em></td>
      <td class="st2-mx-bell">✓</td>${cells}</tr>`;
  }).join('');
  return `<div class="card st2-card">
    <div class="st2-card-h"><div><div class="st2-card-t">${ico('list', 14)}通知什么</div>
      <div class="st2-card-s">每一类事件发给哪个渠道，在格子里勾；应用内的铃铛永远全收，不受这里影响</div></div></div>
    <div class="st2-mxwrap"><table class="st2-mx">
      <thead><tr><th class="st2-mx-cath">事件类型</th><th class="st2-mx-bellh" title="应用内通知中心：所有事件都记录，不能关">铃铛</th>${head}</tr></thead>
      <tbody>${rows}</tbody></table></div>
  </div>`;
}

function st2WhenCard() {
  const p = ST2.cfg.notify_policy || {};
  const rates = [5, 10, 20, 30, 50, 100];
  const rateOpts = rates.map((r) => `<option value="${r}" ${Number(p.rate_per_hour || 20) === r ? 'selected' : ''}>${r} 条</option>`).join('');
  const levels = [['info', '提示'], ['warn', '警告'], ['danger', '严重']];
  const lvOpts = levels.map(([k, n]) => `<option value="${k}" ${(p.min_level_realtime || 'warn') === k ? 'selected' : ''}>${n}</option>`).join('');
  const off = p.realtime_on === false;
  return `<div class="card st2-card">
    <div class="st2-card-h"><div><div class="st2-card-t">${ico('clock', 14)}何时推送</div>
      <div class="st2-card-s">避免刷屏，也别在该睡的时候响</div></div></div>
    <div class="st2-row">
      <span class="st2-l">静默时段</span>
      <span class="st2-c">
        <span class="switch ${p.quiet_on ? 'on' : ''}" data-act="st2-bool" data-path="notify_policy.quiet_on"></span>
        <input class="inp st2-time" type="text" data-set="notify_policy.quiet_start" value="${esc(p.quiet_start || '23:00')}" placeholder="23:00" ${p.quiet_on ? '' : 'disabled'}>
        至
        <input class="inp st2-time" type="text" data-set="notify_policy.quiet_end" value="${esc(p.quiet_end || '07:00')}" placeholder="07:00" ${p.quiet_on ? '' : 'disabled'}>
        <span class="st2-hint">这段时间不推送（每日简报不受影响）</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">每小时最多推送</span>
      <span class="st2-c">
        <select class="inp st2-w-sm" data-set="notify_policy.rate_per_hour" data-num="1">${rateOpts}</select>
        <span class="st2-hint">内容频繁变动时避免刷屏，超出的会被丢弃</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">实时推送</span>
      <span class="st2-c">
        <span class="switch ${off ? '' : 'on'}" data-act="st2-bool" data-path="notify_policy.realtime_on"></span>
        <span class="st2-hint">事件发生时立即发送</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">只推送</span>
      <span class="st2-c">
        <select class="inp st2-w-sm" data-set="notify_policy.min_level_realtime" ${off ? 'disabled' : ''}>${lvOpts}</select>
        <span class="st2-hint">及以上；低于这个级别的事件只留在应用内</span>
      </span>
    </div>
    ${off ? '<div class="st2-row"><span class="st2-l"></span><span class="st2-c"><span class="st2-hint">实时推送已关闭：事件仍会记录，可以在每日简报里看到。</span></span></div>' : ''}
  </div>`;
}

function st2BriefCard() {
  const p = ST2.cfg.notify_policy || {};
  const hours = Array.from({ length: 24 }, (_, h) => `<option value="${h}" ${Number(p.daily_hour == null ? 9 : p.daily_hour) === h ? 'selected' : ''}>${String(h).padStart(2, '0')}:00</option>`).join('');
  const dailyN = ST2.chans.filter((c) => c.daily).length;
  return `<div class="card st2-card">
    <div class="st2-card-h"><div><div class="st2-card-t">${ico('file', 14)}每日简报</div>
      <div class="st2-card-s">把一天发生的事汇总成一条，不重要的就别打扰了</div></div>
      <div class="st2-card-a"><button class="st2-act" data-act="st2-brief-now">现在发一次</button></div></div>
    <div class="st2-row">
      <span class="st2-l">每天汇总一次</span>
      <span class="st2-c">
        <select class="inp st2-w-sm" data-set="notify_policy.daily_hour" data-num="1">${hours}</select>
        <span class="st2-hint">收日报的渠道在渠道卡里勾「收每日简报」（当前 ${dailyN} 个）</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">没有异常的日子</span>
      <span class="st2-c">
        <span class="switch ${p.daily_skip_empty !== false ? 'on' : ''}" data-act="st2-bool" data-path="notify_policy.daily_skip_empty"></span>
        <span class="st2-hint">不发简报</span>
      </span>
    </div>
    ${ST2.briefMsg ? `<div class="st2-row"><span class="st2-l"></span><span class="st2-c"><span class="st2-hint">${esc(ST2.briefMsg)}</span></span></div>` : ''}
  </div>`;
}

/* ---------------- AI 助手 ---------------- */

function st2AiCurPreset() {
  const id = (ST2.cfg.ai || {}).preset || 'deepseek';
  return ST2.ai.presets.find((p) => p.id === id) || ST2.ai.presets[0] || { id: 'custom', name: '自定义', models: [] };
}

function st2AiTab() {
  const ai = ST2.cfg.ai || {};
  const now = st2AiCurPreset();
  const presets = ST2.ai.presets.map((p) => `<option value="${p.id}" ${ai.preset === p.id ? 'selected' : ''}>${esc(p.name)}</option>`).join('');
  const chips = ST2.ai.models.length
    ? `<div class="st2-aichips"><span class="st2-hint">服务商给的 ${ST2.ai.models.length} 个模型，点一下选用：</span>
        <div class="st2-chips">${ST2.ai.models.map((m) => `<button class="st2-chip ${ai.model === m ? 'on' : ''}" data-act="st2-ai-model" data-m="${esc(m)}" title="${esc(m)}">${esc(m)}</button>`).join('')}</div></div>`
    : '';
  const keyHint = ST2.ai.key && ST2.ai.key.has_key
    ? `已保存（尾号 ${esc(ST2.ai.key.tail)}），留空不改`
    : '填服务商给的 Key';
  return `<div class="card st2-card">
    <div class="st2-card-h"><div>
      <div class="st2-card-t">${ico('spark', 14)}AI 助手</div>
      <div class="st2-card-s">解读体检报告、分析告警原因、告诉你先处理哪一项；服务商和 Key 由你自己选，只存在这台 NAS 上</div>
    </div><div class="st2-card-a">
      <button class="st2-act" data-act="st2-ai-test" ${ST2.ai.testing ? 'disabled' : ''}>${ST2.ai.testing ? '连接中…' : '测试连通'}</button>
    </div></div>

    <div class="st2-row">
      <span class="st2-l">启用</span>
      <span class="st2-c">
        <span class="switch ${ai.enabled ? 'on' : ''}" data-act="st2-bool" data-path="ai.enabled"></span>
        开启后首页右上角和体检页出现「问 AI / 让 AI 解读」
        <span class="st2-hint">今日已用 ${ST2.ai.today} / ${ai.daily_limit || 50} 次；关掉就什么都不发</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">服务商</span>
      <span class="st2-c">
        <select class="inp st2-w-sm" data-act="st2-ai-preset">${presets}</select>
        ${now.key_url ? `<a class="st2-link" href="${esc(now.key_url)}" target="_blank" rel="noopener">去申请 Key ›</a>` : ''}
        <span class="st2-hint">${esc(now.note || '')}</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">接口地址</span>
      <span class="st2-c">
        <input class="inp st2-w" type="text" data-ai="base_url" value="${esc(ai.base_url || '')}" placeholder="https://api.deepseek.com/v1" ${ai.preset === 'custom' ? '' : 'disabled'} spellcheck="false">
        <span class="st2-hint">OpenAI 兼容地址，一般以 /v1 结尾；选「自定义」可改</span>
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">API Key</span>
      <span class="st2-c">
        <input class="inp st2-w" type="password" id="st2AiKey" value="" placeholder="${keyHint}" autocomplete="new-password" spellcheck="false">
        ${ST2.ai.key && ST2.ai.key.has_key ? '<button class="st2-act" data-act="st2-ai-clear">清除已保存的 Key</button>' : ''}
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">模型</span>
      <span class="st2-c">
        <input class="inp st2-w-sm" type="text" data-ai="model" value="${esc(ai.model || '')}" placeholder="deepseek-chat" spellcheck="false">
        <button class="st2-act" data-act="st2-ai-models" ${ST2.ai.modelsLoading ? 'disabled' : ''}>${ST2.ai.modelsLoading ? '获取中…' : '获取模型'}</button>
        <span class="st2-hint">填好地址和 Key 后点「获取模型」；也可以直接手敲模型名</span>
        ${chips}
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">走自建代理</span>
      <span class="st2-c">
        <span class="switch ${ai.use_proxy ? 'on' : ''} ${ST2.cfg.proxy && ST2.cfg.proxy.enabled ? '' : 'locked'}" data-act="st2-bool" data-path="ai.use_proxy"></span>
        <span class="st2-hint">${ST2.cfg.proxy && ST2.cfg.proxy.enabled ? '通过「网络」页签里配的代理出网；服务商直连不通时才打开' : '还没有可用的自建代理'}</span>
        ${ST2.cfg.proxy && ST2.cfg.proxy.enabled ? '' : '<a class="st2-link" data-act="st2-tab" data-tab="net">去「网络」里配 ›</a>'}
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">打码</span>
      <span class="st2-c">
        <span class="switch ${ai.mask ? 'on' : ''}" data-act="st2-bool" data-path="ai.mask"></span>
        发出去前把公网 IP / 域名换成占位符，文件路径只留顶层卷名，密码 / 令牌一律抹掉
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">每日限额</span>
      <span class="st2-c">
        <input class="inp st2-w-sm" type="number" min="1" max="1000" data-ai="daily_limit" value="${ai.daily_limit || 50}"> 次 / 天
        <span class="st2-hint">每次提问算一次；失败的不计</span>
      </span>
    </div>
    ${ST2.ai.msg ? `<div class="st2-aitest ${ST2.ai.ok ? 'ok' : 'bad'}"><i class="st2-dot ${ST2.ai.ok ? 'ok' : 'bad'}"></i>${esc(ST2.ai.msg)}</div>` : ''}
  </div>`;
}

/* ---------------- 网络 ---------------- */

/* 手机 / 平板访问：桌面版默认只监听回环，手机连不上。
   这个开关把监听到局域网，同时要求局域网设备用登录密码进来。 */
function st2LanCard() {
  const l = ST2.lan;
  if (!l || !l.supported) return '';
  const on = !!l.enabled;
  const urls = l.urls || [];
  const url = urls[0] || '';
  const alt = urls.slice(1);
  return `<div class="card st2-card">
    <div class="st2-card-h">
      <div><div class="st2-card-t">${ico('phone', 14)}手机 / 平板访问</div>
        <div class="st2-card-s">桌面版默认只服务这台电脑。打开开关后，同一个网络里的手机就能打开这块面板，看到的数据和电脑上一模一样。</div></div>
      <div class="st2-card-a"><b class="st2-state ${on ? 'on' : ''}">${on ? '已开放' : '仅本机'}</b></div>
    </div>
    <div class="st2-row">
      <span class="st2-l">允许局域网访问</span>
      <span class="st2-c">
        <span class="switch ${on ? 'on' : ''}" data-act="st2-lan-toggle"></span>
        ${on ? '局域网内设备需要登录密码才能进' : '关着的时候端口不对外，扫描器也看不到'}
      </span>
    </div>
    ${on ? `<div class="st2-row">
      <span class="st2-l">手机打开这个地址</span>
      <span class="st2-c">
        ${url ? `<code class="st2-lan-url">${esc(url)}</code><button class="st2-act" data-act="st2-lan-copy">复制</button>`
      : '<span class="st2-bad">没找到内网地址：这台电脑可能没接网线 / Wi-Fi</span>'}
        ${alt.length ? `<span class="st2-hint st2-lan-alt">其它网卡：${alt.map((u) => esc(u)).join('、')}</span>` : ''}
      </span>
    </div>` : ''}
    ${l.has_pass ? '' : `<div class="st2-row"><span class="st2-l"></span><span class="st2-c st2-lan-need">
      <span class="st2-bad">还没有登录密码</span>
      <span class="st2-hint">开放给局域网之前先设一个，否则同一个 Wi-Fi 里谁都能打开这块面板</span>
      <button class="st2-act" data-act="st2-lan-gopass">去设置密码</button></span></div>`}
  </div>`;
}

function st2NetTab() {
  const p = ST2.cfg.proxy || {};
  const r = ST2.proxy.res;
  const okTxt = p.enabled ? '已保存（面板联网走代理）' : (p.url ? '已保存（已停用，面板联网直连）' : '尚未保存记录');
  const line = (label, key) => {
    const x = r && r[key];
    return `<div class="st2-row">
      <span class="st2-l">${label}</span>
      <span class="st2-c">
        <button class="st2-act" data-act="st2-proxy-test" ${ST2.proxy.testing ? 'disabled' : ''}>${ST2.proxy.testing ? '测试中…' : '测试'}</button>
        ${x ? (x.ok ? `<span class="st2-ok">${x.ms} ms</span>` : `<span class="st2-bad">失败：${esc(x.err || '未知原因')}</span>`) : '<span class="st2-hint">只连一次，不保存</span>'}
      </span>
    </div>`;
  };
  return st2LanCard() + `<div class="card st2-card">
    <div class="st2-card-h"><div>
      <div class="st2-card-t">${ico('globe', 14)}联网代理</div>
      <div class="st2-card-s">用于面板自身联网（AI 助手、检查更新、拉取镜像时的代理优先通道）；不改系统设置、不改 Docker 配置。</div>
    </div></div>
    <div class="st2-row">
      <span class="st2-l">当前状态</span>
      <span class="st2-c"><b class="st2-state ${p.enabled ? 'on' : ''}">${okTxt}</b></span>
    </div>
    <div class="st2-row">
      <span class="st2-l">启用代理</span>
      <span class="st2-c">
        <span class="switch ${p.enabled ? 'on' : ''}" data-act="st2-bool" data-path="proxy.enabled"></span>
        ${p.enabled ? '面板联网（AI / 检查更新）走这个代理' : '已停用：面板联网直连。先打开开关再填地址'}
      </span>
    </div>
    <div class="st2-row">
      <span class="st2-l">代理地址</span>
      <span class="st2-c">
        <input class="inp st2-w" type="text" data-set="proxy.url" value="${esc(p.url || '')}" placeholder="http://192.168.1.2:7890 或 socks5://..." spellcheck="false">
        <span class="st2-hint">支持 http:// 和 socks5://</span>
      </span>
    </div>
    ${line('HTTP 代理', 'http')}
    ${line('HTTPS 代理', 'https')}
    <div class="st2-row"><span class="st2-l"></span><span class="st2-c"><span class="st2-hint">「测试」只连一次 example.com / Docker Hub，不保存、不重启。</span></span></div>
  </div>`;
}

/* ---------------- 弹窗：选类型 / 编辑渠道 ---------------- */

function st2Dialog(html, wide) {
  const root = $('#modalRoot');
  root.innerHTML = `<div class="mask"><div class="modal ${wide ? 'modal-wide' : ''}">${html}</div></div>`;
  root.querySelector('.mask').addEventListener('click', (e) => {
    if (e.target.classList.contains('mask')) st2CloseDialog();
  });
  return root;
}

function st2CloseDialog() {
  ST2.editing = null;
  ST2.pickerOpen = false;
  const root = $('#modalRoot');
  if (root) root.innerHTML = '';
}

function st2OpenPicker() {
  ST2.pickerOpen = true;
  st2Dialog(`<div class="modal-h">添加通知渠道</div>
    <div class="modal-b">
      <div class="st2-picks">${ST2.types.map((t) => `
        <button class="st2-pick" data-act="st2-ch-pick" data-type="${t.id}">
          <span class="st2-nch-ic">${ico(ST2_CH_ICO[t.id] || 'bell', 15)}</span>
          <span><b>${esc(t.name)}</b><span class="st2-hint">${esc(t.desc || '')}</span></span>
        </button>`).join('')}</div>
    </div>
    <div class="modal-f"><button class="btn" data-act="st2-dlg-close">取消</button></div>`);
}

function st2OpenEditor(c) {
  ST2.editing = c ? JSON.parse(JSON.stringify(c)) : { name: '', type: '', enabled: true, muted: [], daily: false, config: {} };
  const ch = ST2.editing;
  const t = ST2.types.find((x) => x.id === ch.type);
  const fields = ((t && t.fields) || []).map((f) => {
    const v = (ch.config || {})[f.key] || '';
    if (f.type === 'select') {
      const opts = (f.options || []).map((o) => `<option value="${o.v}" ${v === o.v ? 'selected' : ''}>${esc(o.t)}</option>`).join('');
      return `<div class="st2-frow"><label>${esc(f.label)}</label><select class="inp" data-f="${f.key}">${opts}</select></div>`;
    }
    return `<div class="st2-frow"><label>${esc(f.label)}</label>
      <input class="inp" type="${f.type === 'password' ? 'password' : 'text'}" data-f="${f.key}" value="${esc(v)}" placeholder="${esc(f.ph || '')}" ${f.type === 'password' ? 'autocomplete="new-password"' : ''} spellcheck="false"></div>`;
  }).join('');
  const cats = ST2.cats.map((cat) => {
    const on = !(ch.muted || []).includes(cat.key);
    return `<label class="st2-cat"><input type="checkbox" data-cat="${cat.key}" ${on ? 'checked' : ''}><span>${esc(cat.name)}</span></label>`;
  }).join('');
  st2Dialog(`<div class="modal-h">${ch.id ? '编辑渠道' : '添加渠道'}</div>
    <div class="modal-b">
      <div class="st2-frow"><label>名称</label><input class="inp" id="st2ChName" value="${esc(ch.name || (t ? t.name : ''))}" placeholder="比如「我的手机」"></div>
      ${fields}
      <div class="st2-frow"><label>收每日简报</label><label class="st2-cat"><input type="checkbox" id="st2ChDaily" ${ch.daily ? 'checked' : ''}><span>每天汇总发到这个渠道</span></label></div>
      <div class="st2-frow"><label>通知类别</label><div class="st2-cats">${cats}</div></div>
    </div>
    <div class="modal-f">
      <button class="btn" data-act="st2-ch-testedit">测试一下</button>
      <span style="flex:1"></span>
      <button class="btn" data-act="st2-dlg-close">取消</button>
      <button class="btn btn-primary" data-act="st2-ch-save">保存</button>
    </div>`, true);
}

function st2CollectChannel() {
  const ch = ST2.editing || { config: {}, muted: [] };
  ch.name = ($('#st2ChName') || {}).value || '';
  ch.daily = !!($('#st2ChDaily') || {}).checked;
  const cfg = {};
  document.querySelectorAll('#modalRoot [data-f]').forEach((el) => { cfg[el.dataset.f] = el.value.trim(); });
  ch.config = cfg;
  const muted = [];
  document.querySelectorAll('#modalRoot [data-cat]').forEach((el) => { if (!el.checked) muted.push(el.dataset.cat); });
  ch.muted = muted;
  return ch;
}

async function st2SaveChannel() {
  const ch = st2CollectChannel();
  try {
    const saved = await api('/api/notify/channels/save', { method: 'POST', body: JSON.stringify(ch) });
    st2CloseDialog();
    await st2ReloadChannels();
    toast(ch.id ? '渠道已保存' : '渠道已添加');
    return saved;
  } catch (e) {
    toast('保存失败：' + e.message);
  }
}

async function st2ReloadChannels() {
  const d = await api('/api/notify/channels');
  ST2.chans = d.channels || [];
  ST2.types = d.types || ST2.types;
  ST2.cats = d.cats || ST2.cats;
  st2PaintBody();
}

/* ---------------- AI 保存 ---------------- */

async function st2AiSave(extra) {
  const ai = ST2.cfg.ai || {};
  const body = Object.assign({
    preset: ai.preset,
    base_url: ai.base_url,
    model: ai.model,
    enabled: !!ai.enabled,
    use_proxy: !!ai.use_proxy,
    mask: !!ai.mask,
    daily_limit: Number(ai.daily_limit) || 50,
    key: (($('#st2AiKey') || {}).value || '').trim(),
  }, extra || {});
  try {
    const d = await api('/api/ai/save', { method: 'POST', body: JSON.stringify(body) });
    ST2.cfg.ai = d.cfg;
    ST2.ai.key = d.key;
    ST2.ai.today = d.today;
    const k = $('#st2AiKey');
    if (k) k.value = '';
    st2PaintBody();
  } catch (e) {
    toast('AI 设置保存失败：' + e.message);
  }
}

/* ---------------- 事件 ---------------- */

document.addEventListener('click', async (e) => {
  const t = e.target.closest('[data-act]');
  if (!t) return;
  const act = t.dataset.act;
  if (!act || act.indexOf('st2-') !== 0) return;

  if (act === 'st2-tab') {
    ST2.tab = t.dataset.tab;
    document.querySelectorAll('.st2-tabs .tab').forEach((x) => x.classList.toggle('active', x.dataset.tab === ST2.tab));
    st2PaintBody();
    return;
  }
  if (act === 'st2-pw-setup') {
    const p1 = (document.querySelector('#st2PwSet') || {}).value || '';
    const p2 = (document.querySelector('#st2PwSet2') || {}).value || '';
    const min = (typeof AUTH !== 'undefined' && AUTH.pass_min) || 8;
    if (p1 !== p2) { toast('两次输入的密码不一样', 3000); return; }
    if (p1.length < min) { toast('密码至少 ' + min + ' 位', 3000); return; }
    try {
      await api('/api/auth/setup', { method: 'POST', body: JSON.stringify({ user: 'admin', password: p1 }) });
      AUTH.initialized = true;
      AUTH.user = 'admin';
      if (ST2.lan) ST2.lan.has_pass = true;
      toast('密码已设置，现在可以开放局域网访问了');
      st2PaintBody();
    } catch (e) { toast('设置失败：' + e.message, 4200); }
    return;
  }
  if (act === 'st2-lan-toggle') {
    const want = !(ST2.lan && ST2.lan.enabled);
    t.style.pointerEvents = 'none';
    try {
      ST2.lan = await api('/api/lan', { method: 'POST', body: JSON.stringify({ enabled: want }) });
      ST2.cfg.lan_access = want;
      toast(want ? '已开放局域网访问，用上面的地址在手机上打开' : '已关闭，手机不能再访问');
    } catch (e) {
      toast(e.message || '切换失败', 4200);
    }
    st2PaintBody();
    return;
  }
  if (act === 'st2-lan-copy') {
    const u = ((ST2.lan && ST2.lan.urls) || [])[0] || '';
    if (u) toast((await abCopy(u)) ? '地址已复制' : '复制失败，请手动记下');
    return;
  }
  if (act === 'st2-lan-gopass') {
    ST2.tab = 'general';
    document.querySelectorAll('.st2-tabs .tab').forEach((x) => x.classList.toggle('active', x.dataset.tab === 'general'));
    st2PaintBody();
    return;
  }
  if (act === 'st2-bool') {
    const path = t.dataset.path;
    const cur = !!st2Get(path);
    if (path === 'ai.use_proxy' && !(ST2.cfg.proxy && ST2.cfg.proxy.enabled)) return;
    st2Set(path, !cur);
    t.classList.toggle('on', !cur);
    if (path.indexOf('ai.') === 0) { st2AiSave(); return; }
    // 开关会影响其它行的可用状态（静默时段、打开方式、代理说明），重画当前页签
    if (path === 'notify_policy.quiet_on' || path === 'screen_enabled' || path === 'proxy.enabled') st2PaintBody();
    return;
  }
  if (act === 'st2-nav') {
    const id = t.dataset.id;
    if (ST2_LOCKED.includes(id)) return;
    const hidden = (ST2.cfg.nav_hidden || []).slice();
    const i = hidden.indexOf(id);
    if (i >= 0) hidden.splice(i, 1); else hidden.push(id);
    ST2.cfg.nav_hidden = hidden;
    st2Touch();
    st2PaintBody();
    return;
  }
  if (act === 'st2-nav-all') {
    ST2.cfg.nav_hidden = [];
    st2Touch();
    st2PaintBody();
    return;
  }
  if (act === 'st2-logout') {
    try {
      await api('/api/auth/logout', { method: 'POST', body: '{}' });
      // 登录页按这个键显示「已退出登录。」（不是错误，是状态变化）
      try { sessionStorage.setItem('xpanel_notice', 'logout'); } catch (e) { /* 隐私模式忽略 */ }
      location.replace('/login.html');
    } catch (e) { toast('退出失败：' + e.message, 3000); }
    return;
  }
  if (act === 'st2-pw-save') {
    const oldV = (document.querySelector('#st2PwOld') || {}).value || '';
    const nv = (document.querySelector('#st2PwNew') || {}).value || '';
    const nv2 = (document.querySelector('#st2PwNew2') || {}).value || '';
    if (nv !== nv2) { toast('两次输入的新密码不一样', 3000); return; }
    try {
      await api('/api/auth/password', { method: 'POST', body: JSON.stringify({ old: oldV, new: nv }) });
      toast('密码已改，请用新密码重新登录', 3200);
      try { sessionStorage.setItem('xpanel_notice', 'passwd'); } catch (e) { /* 隐私模式忽略 */ }
      setTimeout(() => location.replace('/login.html'), 900);
    } catch (e) { toast('改密码失败：' + e.message, 4000); }
    return;
  }
  if (act === 'st2-retry') { st2Save(); return; }
  if (act === 'st2-reset') {
    st2Confirm('恢复默认设置？', '界面显示、监控大屏、通知策略、事件保留会恢复出厂值；API Key、通知渠道、代理地址保持不动。', async () => {
      const d = await api('/api/settings/save', {
        method: 'POST',
        body: JSON.stringify({
          nav_hidden: [], screen_enabled: true, screen_open: 'window', screen_pass: '',
          event_keep_count: 200, auto_quarantine: false,
          notify_policy: { realtime_on: true, min_level_realtime: 'warn', quiet_on: false, quiet_start: '23:00', quiet_end: '07:00', rate_per_hour: 20, daily_on: true, daily_hour: 9, daily_skip_empty: true },
        }),
      });
      ST2.cfg = d;
      S.settings = d;
      renderNav();
      st2Paint();
      toast('已恢复默认');
    });
    return;
  }
  if (act === 'st2-diag') {
    ST2.diagBusy = true;
    st2PaintBody();
    const a = document.createElement('a');
    a.href = API_BASE + '/api/diag/export';
    a.download = '';
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => { ST2.diagBusy = false; st2PaintBody(); toast('诊断包已开始下载'); }, 1500);
    return;
  }
  if (act === 'st2-mig') {
    ST2.migOpen = !ST2.migOpen;
    st2PaintBody();
    return;
  }
  if (act === 'st2-mig-download') {
    const a = document.createElement('a');
    a.href = API_BASE + '/api/migrate/export';
    a.download = '';
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast('配置文件已开始下载');
    return;
  }
  if (act === 'st2-mig-import') {
    const f = $('#st2MigFile');
    if (f) f.click();
    return;
  }

  /* ---- 渠道 ---- */
  if (act === 'st2-ch-add') { st2OpenPicker(); return; }
  if (act === 'st2-dlg-close') { st2CloseDialog(); return; }
  if (act === 'st2-ch-pick') {
    const type = t.dataset.type;
    const meta = ST2.types.find((x) => x.id === type) || {};
    const cfg = {};
    (meta.fields || []).forEach((f) => {
      if (f.type === 'select' && f.options && f.options.length) cfg[f.key] = f.options[0].v;
    });
    ST2.pickerOpen = false;
    st2OpenEditor({ name: meta.name || '', type, enabled: true, muted: [], daily: false, config: cfg });
    return;
  }
  if (act === 'st2-ch-edit') {
    const c = ST2.chans.find((x) => x.id === t.dataset.id);
    if (c) st2OpenEditor(c);
    return;
  }
  if (act === 'st2-ch-del') {
    const c = ST2.chans.find((x) => x.id === t.dataset.id);
    if (!c) return;
    st2Confirm('删除渠道「' + c.name + '」？', '删掉后不再往这里推送；通知记录与其它渠道不受影响。', async () => {
      await api('/api/notify/channels/delete', { method: 'POST', body: JSON.stringify({ id: c.id }) });
      await st2ReloadChannels();
      toast('已删除');
    });
    return;
  }
  if (act === 'st2-ch-toggle') {
    const id = t.dataset.id;
    const on = !t.classList.contains('on');
    t.classList.toggle('on', on);
    await api('/api/notify/channels/toggle', { method: 'POST', body: JSON.stringify({ id, enabled: on }) });
    await st2ReloadChannels();
    return;
  }
  if (act === 'st2-ch-test') {
    const c = ST2.chans.find((x) => x.id === t.dataset.id);
    if (!c) return;
    ST2.testing = c.id;
    st2PaintBody();
    try {
      const r = await api('/api/notify/channels/test', { method: 'POST', body: JSON.stringify(c) });
      ST2.testRes[c.id] = r;
    } catch (err) {
      ST2.testRes[c.id] = { ok: false, error: err.message };
    }
    ST2.testing = '';
    await st2ReloadChannels();
    return;
  }
  if (act === 'st2-ch-testedit') {
    const ch = st2CollectChannel();
    t.disabled = true;
    const old = t.textContent;
    t.textContent = '测试中…';
    try {
      const r = await api('/api/notify/channels/test', { method: 'POST', body: JSON.stringify(ch) });
      toast(r.ok ? '测试成功 · ' + r.latency + 'ms' : '测试失败：' + (r.error || '未知原因'));
    } catch (err) {
      toast('测试失败：' + err.message);
    }
    t.disabled = false;
    t.textContent = old;
    return;
  }
  if (act === 'st2-ch-save') { await st2SaveChannel(); return; }
  if (act === 'st2-mx') {
    const c = ST2.chans.find((x) => x.id === t.dataset.id);
    if (!c) return;
    const cat = t.dataset.cat;
    const muted = (c.muted || []).slice();
    const i = muted.indexOf(cat);
    if (i >= 0) muted.splice(i, 1); else muted.push(cat);
    c.muted = muted;
    t.classList.toggle('on', i >= 0);
    await api('/api/notify/channels/save', { method: 'POST', body: JSON.stringify(c) });
    return;
  }
  if (act === 'st2-brief-now') {
    try {
      const r = await api('/api/notify/brief', { method: 'POST', body: '{}' });
      ST2.briefMsg = r.skipped ? r.reason : `已发送到 ${r.sent} 个渠道${r.failed ? '，失败 ' + r.failed + ' 个' : ''}（过去 24 小时 ${r.events} 条事件）`;
    } catch (err) {
      ST2.briefMsg = '发送失败：' + err.message;
    }
    st2PaintBody();
    return;
  }

  /* ---- AI ---- */
  if (act === 'st2-ai-model') {
    ST2.cfg.ai.model = t.dataset.m;
    st2AiSave();
    return;
  }
  if (act === 'st2-ai-clear') {
    st2Confirm('清除已保存的 Key？', '清除后 AI 助手会停止工作，直到重新填入。', async () => {
      const d = await api('/api/ai/save', { method: 'POST', body: JSON.stringify(Object.assign({}, ST2.cfg.ai, { clear_key: true, key: '' })) });
      ST2.cfg.ai = d.cfg;
      ST2.ai.key = d.key;
      st2PaintBody();
      toast('已清除');
    });
    return;
  }
  if (act === 'st2-ai-test') {
    ST2.ai.testing = true;
    ST2.ai.msg = '';
    st2PaintBody();
    try {
      const r = await api('/api/ai/test', { method: 'POST', body: '{}' });
      ST2.ai.ok = !!r.ok;
      ST2.ai.msg = r.ok ? `连接成功 · ${r.latency}ms，读到 ${r.models} 个模型` : `连接失败 · ${r.error || '未知原因'}`;
    } catch (err) {
      ST2.ai.ok = false;
      ST2.ai.msg = '连接失败 · ' + err.message;
    }
    ST2.ai.testing = false;
    st2PaintBody();
    return;
  }
  if (act === 'st2-ai-models') {
    ST2.ai.modelsLoading = true;
    st2PaintBody();
    try {
      const r = await api('/api/ai/models');
      ST2.ai.models = r.models || [];
      toast('读到 ' + ST2.ai.models.length + ' 个模型');
    } catch (err) {
      toast('获取失败：' + err.message);
    }
    ST2.ai.modelsLoading = false;
    st2PaintBody();
    return;
  }

  /* ---- 代理 ---- */
  if (act === 'st2-proxy-test') {
    const u = (ST2.cfg.proxy || {}).url || '';
    if (!u) { toast('先填代理地址'); return; }
    ST2.proxy.testing = true;
    ST2.proxy.res = null;
    st2PaintBody();
    try {
      ST2.proxy.res = await api('/api/proxy/test', { method: 'POST', body: JSON.stringify({ url: u }) });
    } catch (err) {
      ST2.proxy.res = { http: { ok: false, err: err.message }, https: { ok: false, err: err.message } };
    }
    ST2.proxy.testing = false;
    st2PaintBody();
    return;
  }
});

/* 表单字段：change 时写回状态并自动保存 */
document.addEventListener('change', async (e) => {
  const el = e.target;

  if (el.id === 'st2MigFile' && el.files && el.files[0]) {
    const txt = await el.files[0].text();
    try {
      const doc = JSON.parse(txt);
      st2Confirm('导入配置？', '会用文件里的设置和通知渠道覆盖当前配置，导入后请刷新页面确认。', async () => {
        await api('/api/migrate/import', { method: 'POST', body: JSON.stringify(doc) });
        await st2Load();
        st2Paint();
        toast('已导入');
      });
    } catch (err) {
      toast('文件不是有效的 JSON');
    }
    el.value = '';
    return;
  }

  if (el.dataset && el.dataset.act === 'st2-ai-preset') {
    const p = ST2.ai.presets.find((x) => x.id === el.value);
    ST2.cfg.ai.preset = el.value;
    if (p && el.value !== 'custom') {
      ST2.cfg.ai.base_url = p.base_url;
      ST2.cfg.ai.model = p.model;
    }
    await st2AiSave({ preset: ST2.cfg.ai.preset, base_url: ST2.cfg.ai.base_url, model: ST2.cfg.ai.model });
    return;
  }
  if (el.dataset && el.dataset.ai) {
    const k = el.dataset.ai;
    ST2.cfg.ai[k] = el.type === 'number' ? Number(el.value) || 0 : el.value;
    await st2AiSave({ [k]: ST2.cfg.ai[k] });
    return;
  }
  if (el.id === 'st2AiKey') {
    if (el.value.trim()) await st2AiSave();
    return;
  }
  if (!el.dataset || !el.dataset.set) return;
  let v = el.type === 'checkbox' ? el.checked : el.value;
  if (el.dataset.num) v = Number(v) || 0;
  st2Set(el.dataset.set, v);
});

/* 简易确认弹窗 */
function st2Confirm(title, body, onYes) {
  const root = $('#modalRoot');
  root.innerHTML = `<div class="mask"><div class="modal">
    <div class="modal-h">${esc(title)}</div>
    <div class="modal-b" style="font-size:13px;color:var(--text-2);line-height:1.75;margin-top:10px">${esc(body)}</div>
    <div class="modal-f"><button class="btn" data-x="no">取消</button><button class="btn btn-primary" data-x="yes">确定</button></div>
  </div></div>`;
  const mask = root.querySelector('.mask');
  mask.addEventListener('click', (ev) => {
    const x = ev.target.dataset && ev.target.dataset.x;
    if (ev.target === mask || x === 'no') root.innerHTML = '';
    if (x === 'yes') { root.innerHTML = ''; onYes(); }
  });
}

/* ---------------- 问 AI（首页 / 体检共用） ---------------- */

function aiAskHtml(text) {
  return String(text || '').split(/\n+/).map((p) => `<p style="margin:0 0 10px;line-height:1.8">${esc(p)}</p>`).join('');
}

async function aiAskRun(context, question) {
  const body = document.getElementById('aiAskBody');
  const foot = document.getElementById('aiAskFoot');
  if (body) body.innerHTML = '<div class="st2-hint">AI 正在看，通常几秒…</div>';
  if (foot) foot.querySelectorAll('button').forEach((b) => { b.disabled = true; });
  const prompt = question ? context + '\n\n我的问题：' + question : context;
  try {
    const r = await api('/api/ai/ask', { method: 'POST', body: JSON.stringify({ kind: question ? '' : 'checkup', prompt }) });
    if (body) body.innerHTML = `<div class="st2-aians">${aiAskHtml(r.answer)}</div><div class="st2-hint">用时 ${r.latency}ms · 今日已用 ${r.today} 次</div>`;
  } catch (e) {
    const help = /没启用|Key/.test(e.message) ? '<div style="margin-top:8px"><a class="st2-link" data-ai-goset="1">去「软件设置 → AI 助手」配置 ›</a></div>' : '';
    if (body) body.innerHTML = `<div class="st2-bad" style="font-size:13px">${esc(e.message)}</div>${help}`;
  }
  if (foot) {
    foot.innerHTML = '<button class="btn" data-ai-close="1">关闭</button>';
    foot.querySelector('[data-ai-close]').onclick = () => { $('#modalRoot').innerHTML = ''; };
  }
  const go = document.querySelector('[data-ai-goset]');
  if (go) go.onclick = () => { $('#modalRoot').innerHTML = ''; go('settings'); };
}

function aiAskDialog(kind, context, title) {
  const root = $('#modalRoot');
  const chat = kind === 'chat';
  root.innerHTML = `<div class="mask"><div class="modal">
    <div class="modal-h">${esc(title || 'AI 助手')}</div>
    <div class="modal-b" id="aiAskBody">
      ${chat ? '<textarea class="inp st2-askbox" id="aiAskQ" rows="3" placeholder="想问什么？比如：内存一直涨怎么办 / 体检结果先处理哪个"></textarea>' : '<div class="st2-hint">AI 正在看，通常几秒…</div>'}
    </div>
    <div class="modal-f" id="aiAskFoot">
      <button class="btn" data-ai-close="1">关闭</button>
      ${chat ? '<button class="btn btn-primary" data-ai-send="1">发送</button>' : ''}
    </div>
  </div></div>`;
  const close = () => { root.innerHTML = ''; };
  root.querySelector('[data-ai-close]').onclick = close;
  root.querySelector('.mask').addEventListener('click', (e) => { if (e.target.classList.contains('mask')) close(); });
  if (chat) {
    const send = () => {
      const q = (document.getElementById('aiAskQ') || {}).value || '';
      if (!q.trim()) { toast('先写一句想问的'); return; }
      aiAskRun(context, q.trim());
    };
    root.querySelector('[data-ai-send]').onclick = send;
    const ta = document.getElementById('aiAskQ');
    if (ta) ta.addEventListener('keydown', (e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) send(); });
  } else {
    aiAskRun(context, '');
  }
}

/* 面板前端核心：DI7D 命名空间、请求层、页面路由、表单脏值、全局轮询。
   页面模块只依赖这里暴露的接口；壳层 DOM 由这里统一生成，index.html 保持空壳，
   这样新增页面不必再回到 HTML 里补一段 section。
   界面上没有常驻的调试入口：诊断信息只在 ?debug=1 的调试页与 window.__DI7D 上。 */
'use strict';

(function () {
  // 全局命名空间必须同时挂到 window：页面模块是普通 script，靠全局标识符解析 DI7D。
  // 局部 const 只是让本文件后续引用不必写 window 前缀。
  const DI7D = window.DI7D = {};

  /* 导航按「你在操什么」分三个平级大类，顺序固定为 系统 → 配置表 → 玩家存档
     （见 控制台修改方案.md 的排版：先看运行状况，再改规则，最后改这一局的存档）：
       系统     —— 网页与游戏是否正常运行、刚才发生了什么
       配置表   —— 写 server/*.json，进程内有缓存，改完必须重启（对所有人一样的规则）
       玩家存档 —— 写 server/saves/，改完立即生效（这一局的状态）
     每个大类内部再按对象域分组；同名分组在两侧含义一致（存档侧是「这一局的对象」，
     配置表侧是「同一对象的参数」）。没有某个概念域时整组不渲染，不留空标题。
     声明顺序即侧栏自上而下的顺序。
     只有三个大类，没有「工具」「其他」这类兜底区：页面漏配 type/group 会在注册时直接报错。 */
  const NAV_TYPES = [
    {
      key: 'system', title: '系统', hint: '运行状况与日志',
      groups: ['运行'],
    },
    {
      key: 'config', title: '配置表', hint: '改完需重启服务端',
      groups: ['岛屿', '物品', '经济'],
    },
    {
      key: 'saves', title: '玩家存档', hint: '改完立即生效',
      groups: ['岛屿', '物品'],
    },
  ];

  function navType(key) {
    for (const type of NAV_TYPES) if (type.key === key) return type;
    return null;
  }

  // 这两页要占满可视高度（内部各自滚动），其余页跟随文档流滚动。
  const FULL_HEIGHT_PAGES = new Set(['logs', 'saves']);  // 轮询接口不进调试请求列表，否则 2 秒一条会把真正的操作挤出环形缓冲。
  const QUIET_PATHS = new Set(['/api/status', '/api/values']);

  function $(id) { return document.getElementById(id); }

  function esc(value) {
    return String(value == null ? '' : value).replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));
  }

  function h(html) {
    const tpl = document.createElement('template');
    tpl.innerHTML = String(html).trim();
    return tpl.content;
  }

  function el(tag, props, children) {
    const node = document.createElement(tag);
    if (props) {
      for (const key of Object.keys(props)) {
        const value = props[key];
        if (value === undefined || value === null || value === false) continue;
        if (key === 'class') node.className = value;
        else if (key === 'text') node.textContent = value;
        else if (key === 'html') node.innerHTML = value;
        else if (key === 'dataset') Object.assign(node.dataset, value);
        else if (key.startsWith('on') && typeof value === 'function') {
          node.addEventListener(key.slice(2).toLowerCase(), value);
        } else if (value === true) node.setAttribute(key, '');
        else node.setAttribute(key, value);
      }
    }
    if (children !== undefined && children !== null) {
      const list = Array.isArray(children) ? children : [children];
      for (const child of list) {
        if (child == null || child === false) continue;
        node.append(child instanceof Node ? child : document.createTextNode(String(child)));
      }
    }
    return node;
  }

  /* ---------- 调试记录 ----------
     请求与错误在内存里留一份环形记录，供调试页（?debug=1）与 window.__DI7D 读取。
     界面上不再有抽屉入口：这些数据只在排查时用，不该占常驻界面。 */

  const debug = {
    requests: [],
    errors: [],
    max: 200,
    maxErrors: 50,
  };

  function recordRequest(entry) {
    if (QUIET_PATHS.has(entry.path)) return;
    debug.requests.unshift(entry);
    if (debug.requests.length > debug.max) debug.requests.length = debug.max;
  }

  function recordError(err) {
    const item = {
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      message: (err && err.message) || String(err),
      stack: (err && err.stack) || '',
    };
    debug.errors.unshift(item);
    if (debug.errors.length > debug.maxErrors) debug.errors.length = debug.maxErrors;
  }

  /* ---------- 请求层 ----------
     后端统一返回 {ok, data} / {ok:false, error:{code, message}}。
     api() 把 data 直接摊平给页面——页面拿到的仍是业务数据本身，
     只是失败时多了一条 code 可分支，不必再去匹配中文文案。 */

  async function api(method, path, body) {
    const init = { method, headers: {} };
    if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    const started = performance.now();
    const entry = {
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      method, path, status: 0, ms: 0, error: '', code: '',
    };
    try {
      const res = await fetch(path, init);
      entry.status = res.status;
      const text = await res.text();
      let payload = null;
      try { payload = text ? JSON.parse(text) : null; } catch { payload = null; }
      if (!res.ok) {
        // 错误对象在 payload.error 里；旧格式的 {error:"str"} 也兼容一下，
        // 免得某个接口漏改时前端直接崩在 undefined 上。
        const errObj = payload && payload.error;
        const message = (errObj && errObj.message) || (typeof errObj === 'string' ? errObj : '')
          || ('HTTP ' + res.status);
        const code = (errObj && errObj.code) || 'HTTP_' + res.status;
        const err = new Error(message);
        err.code = code;
        err.status = res.status;
        entry.code = code;
        throw err;
      }
      // 成功：摊平 data。data 缺失说明这个接口本身没有返回内容。
      return payload && payload.ok !== undefined ? payload.data : payload;
    } catch (err) {
      entry.error = err.message;
      if (err.code) entry.code = err.code;
      recordError(err);
      throw err;
    } finally {
      entry.ms = Math.round(performance.now() - started);
      recordRequest(entry);
    }
  }

  /* ---------- 提示与确认 ---------- */

  let toastTimer = 0;
  function toast(msg, kind) {
    const node = $('toast');
    node.textContent = msg;
    node.className = 'toast show ' + (kind || '');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { node.className = 'toast ' + (kind || ''); }, 3200);
  }

  function confirmDialog(opts) {
    opts = opts || {};
    return new Promise((resolve) => {
      const wrap = document.createElement('div');
      wrap.className = 'modal';
      wrap.innerHTML = '<div class="modal-scrim"></div>'
        + '<div class="modal-panel" role="dialog" aria-modal="true">'
        + '  <div class="modal-head"><div><h2></h2><p></p></div></div>'
        + '  <div class="modal-body"></div>'
        + '  <div class="modal-foot">'
        + '    <button class="btn" type="button" data-act="cancel">取消</button>'
        + '    <button class="btn primary" type="button" data-act="ok"></button>'
        + '  </div>'
        + '</div>';
      wrap.querySelector('h2').textContent = opts.title || '确认';
      const sub = wrap.querySelector('.modal-head p');
      if (opts.sub) sub.textContent = opts.sub; else sub.remove();
      wrap.querySelector('.modal-body').textContent = opts.body || '';
      const okBtn = wrap.querySelector('[data-act="ok"]');
      okBtn.textContent = opts.confirmText || '确定';
      if (opts.danger) okBtn.classList.add('warn');

      const done = (value) => {
        document.removeEventListener('keydown', onKey);
        wrap.remove();
        resolve(value);
      };
      const onKey = (ev) => { if (ev.key === 'Escape') done(false); };
      wrap.querySelector('.modal-scrim').addEventListener('click', () => done(false));
      wrap.querySelector('[data-act="cancel"]').addEventListener('click', () => done(false));
      okBtn.addEventListener('click', () => done(true));
      document.addEventListener('keydown', onKey);
      $('overlay-root').append(wrap);
      okBtn.focus();
    });
  }

  /* ---------- 格式化 ---------- */

  const fmt = {
    uptime(sec) {
      if (!sec && sec !== 0) return '-';
      const hh = Math.floor(sec / 3600);
      const mm = Math.floor((sec % 3600) / 60);
      const ss = Math.floor(sec % 60);
      return (hh ? hh + ' 小时 ' : '') + (mm ? mm + ' 分 ' : '') + ss + ' 秒';
    },
    size(n) {
      if (n < 1024) return n + ' B';
      if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
      return (n / 1024 / 1024).toFixed(1) + ' MB';
    },
    clock(ms) {
      if (!ms) return '-';
      return new Date(ms).toLocaleTimeString('zh-CN', { hour12: false });
    },
    left(ms) {
      if (!ms || ms <= 0) return '已到';
      const sec = Math.ceil(ms / 1000);
      const dd = Math.floor(sec / 86400);
      const hh = Math.floor((sec % 86400) / 3600);
      const mm = Math.floor((sec % 3600) / 60);
      const ss = sec % 60;
      if (dd) return dd + ' 天 ' + hh + ' 小时';
      if (hh) return hh + ' 小时 ' + mm + ' 分';
      if (mm) return mm + ' 分 ' + ss + ' 秒';
      return ss + ' 秒';
    },
    num(n) {
      if (n === null || n === undefined || n === '') return '-';
      return Number(n).toLocaleString('zh-CN');
    },
  };

  /* ---------- 表单脏值 ---------- */

  const formsByPage = new Map();

  function registerForm(form) {
    if (!formsByPage.has(form.pageId)) formsByPage.set(form.pageId, []);
    formsByPage.get(form.pageId).push(form);
  }

  function dirtyCount(pageId) {
    const list = formsByPage.get(pageId);
    if (!list) return 0;
    return list.reduce((n, form) => n + form.count(), 0);
  }

  function currentDirtyCount() { return dirtyCount(router.current); }

  function updateDirtyBadge() {
    const badge = $('dirty-badge');
    if (!badge) return;
    const n = currentDirtyCount();
    badge.textContent = n + ' 项未保存';
    badge.classList.toggle('hide', n === 0);
  }

  function createForm(pageId) {
    const values = new Map();
    const listeners = new Set();
    let loading = false;
    let buttonEl = null;

    function syncButton() {
      if (!buttonEl) return;
      buttonEl.disabled = loading || values.size === 0;
      buttonEl.textContent = loading ? '保存中…' : buttonEl.dataset.label;
    }

    function emit() {
      syncButton();
      updateDirtyBadge();
      for (const fn of listeners) {
        try { fn(values.size); } catch (err) { recordError(err); }
      }
    }

    const form = {
      pageId,
      set(key, value) { values.set(key, value); emit(); },
      // 改回原值时用 delete 撤销脏标记：旧实现靠「值与原值相等就撤销」避免误弹
      // 未保存确认，统一成显式删除后页面不必自己维护原值表。
      delete(key) { values.delete(key); emit(); },
      get(key) { return values.get(key); },
      has(key) { return values.has(key); },
      count() { return values.size; },
      each(fn) { values.forEach((value, key) => fn(key, value)); },
      clear() { values.clear(); emit(); },
      loading(on) { loading = !!on; syncButton(); },
      button(label, onSave) {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'btn primary';
        btn.dataset.label = label;
        btn.textContent = label;
        btn.addEventListener('click', async () => {
          if (loading) return;
          loading = true;
          syncButton();
          try {
            await onSave();
          } catch (err) {
            toast(err.message, 'err');
          } finally {
            loading = false;
            syncButton();
          }
        });
        buttonEl = btn;
        syncButton();
        return btn;
      },
      onChange(fn) {
        listeners.add(fn);
        return () => listeners.delete(fn);
      },
    };
    registerForm(form);
    return form;
  }

  /* ---------- 全局状态与轮询 ---------- */

  const state = { status: null, values: null, statusErr: '' };
  const statusSubs = new Set();
  const valueSubs = new Set();
  let valuesAt = 0;

  function subscribe(kind, fn) {
    const subs = kind === 'values' ? valueSubs : statusSubs;
    subs.add(fn);
    const cached = kind === 'values' ? state.values : state.status;
    if (cached) {
      try { fn(cached); } catch (err) { recordError(err); }
    }
    return () => subs.delete(fn);
  }

  function renderEngine(st) {
    const running = !!st.running;
    $('dot').className = 'dot ' + (running ? 'on' : 'off');
    $('state-text').textContent = running ? '服务端运行中' : '服务端已停止';
    $('state-addr').textContent = st.addr || ':8080';
    $('state-pid').textContent = st.pid ? 'PID ' + st.pid : 'PID -';
    $('state-uptime').textContent = running ? (st.owned ? fmt.uptime(st.uptime) : '外部启动') : '-';
    $('state-account').textContent = st.account ? '账号 ' + st.account : '';

    const banner = $('banner');
    if (!running) {
      banner.className = 'banner warn';
      banner.innerHTML = '';
      banner.append(
        el('span', { text: '服务端未运行：页面数据来自磁盘，改动保存后需启动服务端才生效。' }),
        el('span', { class: 'spacer' }),
        el('button', { class: 'btn mini', type: 'button', text: '启动服务端', onclick: () => engineAction('start') }),
      );
    } else {
      banner.className = 'banner hide';
      banner.innerHTML = '';
    }
  }

  function renderEngineError(message) {
    const banner = $('banner');
    banner.className = 'banner err';
    banner.innerHTML = '';
    banner.append(
      el('span', { text: '面板接口无响应：' + message + '（面板进程可能已退出，刷新页面重试）' }),
      el('span', { class: 'spacer' }),
      el('button', {
        class: 'btn mini', type: 'button', text: '重试',
        onclick: () => { $('banner').className = 'banner hide'; pollStatus(); },
      }),
    );
  }

  async function pollStatus() {
    try {
      const st = await api('GET', '/api/status');
      state.status = st;
      state.statusErr = '';
      renderEngine(st);
      for (const fn of statusSubs) {
        try { fn(st); } catch (err) { recordError(err); }
      }
    } catch (err) {
      state.statusErr = err.message;
      renderEngineError(err.message);
    }
  }

  async function pollValues() {
    try {
      const values = await api('GET', '/api/values');
      state.values = values;
      valuesAt = Date.now();
      for (const fn of valueSubs) {
        try { fn(values); } catch (err) { recordError(err); }
      }
    } catch (err) {
      // 概览页不强依赖这一步：存档暂时读不到时由顶栏状态条报错。
    }
  }

  async function engineAction(action) {
    const buttons = [$('btn-start'), $('btn-stop'), $('btn-restart')];
    buttons.forEach((btn) => { btn.disabled = true; });
    const labels = { start: '服务端已启动', stop: '服务端已停止', restart: '服务端已重启' };
    try {
      await api('POST', '/api/engine/' + action);
      toast(labels[action] || '完成', 'ok');
    } catch (err) {
      toast(err.message, 'err');
    } finally {
      buttons.forEach((btn) => { btn.disabled = false; });
      await pollStatus();
    }
  }

  /* ---------- 路由 ---------- */

  const router = { current: '', mounting: false, built: false, params: {}, pendingGo: null };

  DI7D.pages = new Map();
  // debugMode 只决定「调试页要不要出现在导航里」，由 ?debug=1 打开。
  // 它不是常驻界面的一部分：正常使用时导航里只有业务页面。
  DI7D.debugMode = false;

  function specsForNav() {
    const list = [...DI7D.pages.values()].filter((spec) => !spec.hidden || DI7D.debugMode);
    list.sort((a, b) => (a.order || 0) - (b.order || 0));
    return list;
  }

  function pageEntry(id) { return router.pageEls.get(id); }
  router.pageEls = new Map();

  function createPageEl(spec) {
    const sec = document.createElement('section');
    sec.className = 'page';
    sec.id = 'page-' + spec.id;
    sec.dataset.page = spec.id;
    if (FULL_HEIGHT_PAGES.has(spec.id)) sec.classList.add('page-fill');

    const head = document.createElement('div');
    head.className = 'page-head';
    head.innerHTML = '<div class="page-heading"><h1></h1><p></p></div><div class="page-actions"></div>';
    head.querySelector('h1').textContent = spec.title;
    const desc = head.querySelector('p');
    if (spec.desc) desc.textContent = spec.desc; else desc.remove();

    const body = document.createElement('div');
    body.className = 'page-body';
    sec.append(head, body);
    $('pages').append(sec);
    router.pageEls.set(spec.id, {
      sec,
      head,
      body,
      actions: head.querySelector('.page-actions'),
      mounted: false,
    });
    return sec;
  }

  function buildShell() {
    const nav = $('nav');
    const pagesRoot = $('pages');
    nav.innerHTML = '';
    pagesRoot.innerHTML = '';
    router.pageEls.clear();

    const specs = specsForNav();
    // 页面容器全部创建：hidden 页（调试）不进导航，但 #debug 与 __DI7D.go 仍可直接进入，
    // 否则「预留调试入口」就只剩一个看不见的注册项。
    const allSpecs = [...DI7D.pages.values()].sort((a, b) => (a.order || 0) - (b.order || 0));
    // 大类 → 分组 → 页面 三段结构。分组容器用 DOM 嵌套表达层级，不靠缩进猜：
    // .nav-group 只出现在大类这一层，分组是它内部的 .nav-subgroup。
    for (const type of NAV_TYPES) {
      const list = specs.filter((spec) => spec.type === type.key);
      if (!list.length) continue;

      const block = document.createElement('div');
      block.className = 'nav-group';
      block.dataset.navType = type.key;
      const title = document.createElement('div');
      title.className = 'nav-group-title';
      title.textContent = type.title;
      const hint = document.createElement('span');
      hint.className = 'nav-group-hint';
      hint.textContent = type.hint;
      title.append(hint);
      block.append(title);

      for (const group of type.groups) {
        const items = list.filter((spec) => spec.group === group);
        if (!items.length) continue;
        const sub = document.createElement('div');
        sub.className = 'nav-subgroup';
        sub.dataset.navGroup = group;
        const subTitle = document.createElement('div');
        subTitle.className = 'nav-subgroup-title';
        subTitle.textContent = group;
        sub.append(subTitle);
        for (const spec of items) {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = 'nav-item';
          btn.dataset.tab = spec.id;
          btn.innerHTML = '<span class="nav-ico"></span><span class="nav-label"></span>';
          btn.querySelector('.nav-ico').textContent = spec.icon || '·';
          btn.querySelector('.nav-label').textContent = spec.title;
          btn.addEventListener('click', () => { go(spec.id); });
          sub.append(btn);
        }
        block.append(sub);
      }
      nav.append(block);
    }

    for (const spec of allSpecs) createPageEl(spec);
    router.built = true;
  }

  function firstPageId() {
    // 首屏固定落在概览：它汇总服务端状态与玩家资源，是最合理的落地页。
    // 侧栏顺序会随导航重排变化，不该顺带把首屏也搬走（order 只决定侧栏次序）。
    const list = specsForNav();
    if (list.some((spec) => spec.id === 'overview')) return 'overview';
    return list.length ? list[0].id : 'overview';
  }

  async function go(id, opts) {
    opts = opts || {};
    // hidden 只影响导航展示，不拦路由：调试页允许从 #debug 或控制台直接进入。
    if (!DI7D.pages.has(id)) {
      id = firstPageId();
    }
    // 上一页还在 mount 时不能静默丢弃这次跳转：旧实现直接 return，用户点了没反应，
    // 而且地址栏停在半路（点「宝箱档位」后页面过去了、hash 还留在上一页）。
    // 这里把最后一次请求记下来，等当前 mount 结束再重放；只留最后一个，
    // 连点三次不会排三次队，最终落在用户最后点的那页。
    if (router.mounting) {
      router.pendingGo = { id, opts };
      return;
    }
    // 路由参数（目前只有 Islands 深链的 configId）。同页重入且带参数时不能早退：
    // 从「岛屿任务」的 A 岛切到 B 岛就是同一个页面 id 换参数，早退会让它停在 A。
    const params = opts.params || null;
    const paramsChanged = params && JSON.stringify(params) !== JSON.stringify(router.params);
    if (router.current === id && !opts.force && !paramsChanged) {
      if (!opts.keepHash) history.replaceState(null, '', '#' + id);
      return;
    }

    const oldSpec = DI7D.pages.get(router.current);
    if (oldSpec && !opts.skipGuard) {
      const dirty = currentDirtyCount();
      if (dirty > 0) {
        const ok = await confirmDialog({
          title: '有未保存改动',
          body: '当前页有 ' + dirty + ' 项改动还没保存，切换页面后会丢失。',
          confirmText: '继续切换',
        });
        if (!ok) return;
      }
      if (oldSpec.leave) {
        try {
          const allowed = await oldSpec.leave();
          if (allowed === false) return;
        } catch (err) { recordError(err); }
      }
    }

    const spec = DI7D.pages.get(id);
    const entry = pageEntry(id);
    if (!entry) return;

    router.mounting = true;
    try {
      // 参数必须在 mount 之前定稿：mount 只跑一次，页面在首次挂载时就要按参数选岛。
      router.params = params || {};
      if (!entry.mounted) {
        try {
          await spec.mount({ body: entry.body, actions: entry.actions, head: entry.head });
        } catch (err) {
          entry.body.innerHTML = '';
          entry.body.append(el('div', { class: 'card' }, [
            el('h2', { text: '页面加载失败' }),
            el('p', { class: 'hint', text: err.message }),
            el('button', {
              class: 'btn', type: 'button', text: '重试',
              onclick: () => { entry.mounted = false; go(id, { force: true, skipGuard: true }); },
            }),
          ]));
          recordError(err);
        }
        entry.mounted = true;
      }
      document.querySelectorAll('.page').forEach((node) => {
        node.classList.toggle('active', node.id === 'page-' + id);
      });
      document.querySelectorAll('.nav-item').forEach((node) => {
        node.classList.toggle('active', node.dataset.tab === id);
      });
      router.current = id;
      // 面包屑三级：大类 / 分组 / 页面。只给组名的话，重排后「系统」在两侧都有，
      // 用户看不出当前页改的是存档还是要重启的配置表。
      const type = navType(spec.type);
      $('crumb-group').textContent = type ? type.title : '';
      $('crumb-sub').textContent = spec.group || '';
      $('crumb-page').textContent = spec.title || '';
      document.title = 'DI7D · ' + (spec.title || '控制台');
      if (spec.enter) {
        try { await spec.enter(); } catch (err) { recordError(err); toast(err.message, 'err'); }
      }
      $('pages').scrollTop = 0;
      updateDirtyBadge();
      if (!opts.keepHash) history.replaceState(null, '', '#' + id);
    } finally {
      router.mounting = false;
      // 挂载期间被挡下的最后一次跳转，在这里补发：用户点过的页面一定要到，
      // 否则「点了没反应」的观感比跳页失败更糟。
      const pending = router.pendingGo;
      router.pendingGo = null;
      if (pending && pending.id !== router.current) {
        go(pending.id, pending.opts);
      }
    }
  }

  /* 旧书签兼容表：分组重排不产生新路由，但历史上被合并/改名的页签要留住入口。
     新增映射只加在这里，不要在别处散落 if。
     按 控制台修改方案.md 重排后，旧的「参数/数值」类页面全部退出导航但仍可深链直达；
     这里把最常用的旧 hash 接到新页或原页，避免落到首屏兜底：
        #items       → bank              （早期「物品」页并进了银行）
        #values      → resource-overview （早期资源页叫 values）
        #resources   → resource-overview
        #balance     → island-config     （无参数时落到配置表·岛屿的第一座岛）
        #island-config → island-config
        #islands     → island-progress   （岛屿进度页改名「岛屿」，id 未变）
        #collectibles → collectibles-saves（方案里的「玩家存档·收集品」是默认落点）
        #boxes       → boxes
     每一条的目标都必须是 DI7D.pages 里真实存在的 id，写错就是死链。 */
  const HASH_ALIASES = {
    items: 'bank',
    values: 'resource-overview',
    resources: 'resource-overview',
    balance: 'island-config',
    islands: 'island-progress',
    // 配置表·岛屿的旧 id：它曾是「起始钢材」单页，现在是一岛一页的完整配置页。
    'island-config': 'island-config-detail',
    // 「岛与资源」页曾短暂实施后撤销：字段已归「岛屿」，旧书签接住即可。
    'island-resources': 'island-progress',
    collectibles: 'collectibles-saves',
    // 「宝箱档位」页已删除：它的「箱子 × 岛矩阵」按岛切开就是
    // 「配置表 · 岛屿」的 ④宝箱参数。旧书签接到那里，不要落到首屏——
    // 用户点的是「看箱子产出」，首屏给的是概览，等于丢了他要的东西。
    'box-tiers': 'island-config-detail',
    // 「尸群奖励」页已删除：它成了「配置表 · 岛屿」的第⑤栏位。
    // 旧书签接到岛屿配置页，别落到首屏。
    rewards: 'island-config-detail',
  };

  // 深链前缀：#quest/<configId> → island-quests 并选中该岛。
  // 解析放在路由层（而不是页面里各读一次 location.hash）：页面只管拿 router.params.quest，
  // 两条路径同时生效会互相打架——页面自己解析一次、路由再传一次，谁后到谁覆盖。
  const QUEST_PREFIX = 'quest/';

  function applyHash() {
    const raw = decodeURIComponent((location.hash || '').replace(/^#/, ''));
    // go() 自己 replaceState 出来的 hash 也会以 hashchange 的形式回流到这里
    // （浏览器实现细节各异）：目标页已经是当前页时直接跳过，否则会重建壳层，
    // 把正在编辑的页面 DOM 和未保存状态一起清掉。
    if (raw && router.current && raw === router.current) return;
    if (!raw) { go(firstPageId(), { replace: true, keepHash: true }); return; }
    if (HASH_ALIASES[raw]) {
      // 别名可能多级（旧 id → 中间 id → 现 id），必须一路解析到底：
      // 只查一层时，指向「已改名的中间页」的那条映射会落到不存在的 id 上，
      // go() 只好退回首屏——用户看到的是「点了书签回到首页」，比死链更难查。
      let target = raw;
      const seen = new Set();
      while (HASH_ALIASES[target] && !seen.has(target)) {
        seen.add(target);
        target = HASH_ALIASES[target];
      }
      // 别名重定向要把地址栏也换成新 id：只切页面不改 hash 的话，用户看到的是
      // 已不存在的旧 id，刷新后又会重走一次重定向，且复制链接给别人的还是旧 id。
      // 这里先改写（replaceState 不触发 hashchange，不会与下面的 go 打架），
      // 再交给 go 切页面；go 若因 mounting 互斥提前返回，地址栏也已经是新 id 了。
      history.replaceState(null, '', '#' + target);
      go(target, { replace: true, keepHash: true });
      return;
    }
    // 岛屿任务深链：落到 island-quests 并把 configId 交给页面。
    // keepHash 保留 #quest/<configId>：刷新后还能回到同一座岛的任务面板。
    if (raw.indexOf(QUEST_PREFIX) === 0) {
      const questId = raw.slice(QUEST_PREFIX.length);
      go('island-quests', { replace: true, keepHash: true, params: { quest: questId } });
      return;
    }
    if (raw === 'debug') { DI7D.debugMode = true; buildShell(); go('debug', { replace: true }); return; }
    go(raw, { replace: true, keepHash: true });
  }

  /* ---------- 接口自检 ---------- */

  async function selftest() {
    const probes = [
      ['状态', 'GET', '/api/status'],
      ['构建信息', 'GET', '/api/debug/build'],
      ['路由清单', 'GET', '/api/debug/routes'],
      ['资源', 'GET', '/api/values'],
      ['岛屿', 'GET', '/api/islands'],
      ['物品', 'GET', '/api/items'],
      ['商店', 'GET', '/api/shop'],
      ['存档', 'GET', '/api/saves'],
      ['玩法参数', 'GET', '/api/config'],
      ['平衡', 'GET', '/api/balance'],
    ];
    const out = [];
    for (const [name, method, path] of probes) {
      const started = performance.now();
      try {
        await api(method, path);
        out.push({ name, path, ok: true, ms: Math.round(performance.now() - started) });
      } catch (err) {
        out.push({ name, path, ok: false, ms: Math.round(performance.now() - started), error: err.message });
      }
    }
    return out;
  }

  /* ---------- 启动 ---------- */

  function bindGlobal() {
    $('btn-start').addEventListener('click', () => engineAction('start'));
    $('btn-stop').addEventListener('click', () => engineAction('stop'));
    $('btn-restart').addEventListener('click', () => engineAction('restart'));
    window.addEventListener('hashchange', applyHash);
    // 未捕获的错误记进内存环形缓冲，调试页与 __DI7D.errors() 能读到。
    window.addEventListener('error', (ev) => recordError(ev.error || new Error(ev.message)));
    window.addEventListener('unhandledrejection', (ev) => recordError(ev.reason || new Error('未处理的 Promise 拒绝')));
  }

  function startPolling() {
    pollStatus();
    setInterval(pollStatus, 2000);
    // values 只在有页面订阅时轮询，避免每 2 秒白读一次存档。
    setInterval(() => { if (valueSubs.size) pollValues(); }, 2000);
  }

  DI7D.version = '2.0.0';
  DI7D.esc = esc;
  DI7D.h = h;
  DI7D.el = el;
  DI7D.api = api;
  DI7D.toast = toast;
  DI7D.confirm = confirmDialog;
  DI7D.fmt = fmt;
  DI7D.form = { create: createForm };
  DI7D.on = subscribe;
  DI7D.state = { cached: (key) => state[key] };
  DI7D.engine = { action: engineAction, refresh: pollStatus };

  DI7D.page = function (spec) {
    if (!spec || !spec.id || !spec.title) {
      throw new Error('DI7D.page 需要 id 与 title');
    }
    // 归属在注册时就校验完：漏配 type/group 或写错组名的页面会当场抛错，
    // 而不是静默掉进一个「工具」兜底组，让导航重新变得不可解释。
    const type = navType(spec.type);
    if (!type) {
      throw new Error('DI7D.page(' + spec.id + ') 的 type 必须是 ' + NAV_TYPES.map((t) => t.key).join(' / '));
    }
    // hidden 页面不进导航（见 specsForNav），分组名因此不会被渲染：
    // 方案外的旧页面被隐藏后仍靠深链直达，硬套新分组只会让代码说谎，故放行。
    // 非 hidden 页面一律严格校验——那才是用户真正在侧栏里看到的东西。
    if (!spec.hidden && type.groups.indexOf(spec.group) < 0) {
      throw new Error('DI7D.page(' + spec.id + ') 的 group「' + spec.group + '」不在「' + type.title
        + '」的分组表里（可用：' + type.groups.join(' / ') + '）');
    }
    DI7D.pages.set(spec.id, spec);
  };

  DI7D.go = function (id, opts) { return go(id, opts); };

  // 页面读路由参数的唯一入口：#quest/<configId> 的 configId 由路由层解析后放这里，
  // 页面不再自己去 location.hash 里找（两处同时解析会互相覆盖）。
  DI7D.params = function () { return router.params || {}; };

  DI7D.boot = function () {
    DI7D.debugMode = new URLSearchParams(location.search).has('debug');
    buildShell();
    bindGlobal();
    startPolling();
    applyHash();
  };

  // 浏览器控制台/自动化脚本用的稳定入口：不必再翻全局变量猜内部状态。
  window.__DI7D = {
    version: DI7D.version,
    get page() { return router.current; },
    get state() {
      return {
        page: router.current,
        hash: location.hash,
        engine: state.status,
        values: state.values,
        dirty: currentDirtyCount(),
        statusError: state.statusErr,
      };
    },
    pages: () => [...DI7D.pages.keys()],
    go: (id, opts) => go(id, opts),
    requests: (n) => debug.requests.slice(0, n || 50),
    errors: (n) => debug.errors.slice(0, n || 20),
    selftest,
    reload: () => location.reload(),
  };
})();

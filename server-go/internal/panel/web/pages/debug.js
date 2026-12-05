/* 调试页：面板自己的诊断面，默认隐藏在导航外，?debug=1 或 #debug 打开。
   排查顺序：构建信息确认代码版本 -> 前端哈希确认浏览器拿到的是同一份 -> 请求记录看失败调用。 */
'use strict';

DI7D.page({
  id: 'debug',
  title: '调试',
  type: 'config',
  group: '系统',
  icon: '⌘',
  order: 60,
  hidden: true,
  desc: '构建信息、前端资源哈希、路由清单与最近 API 调用，只读诊断用',
  mount({ body, actions }) {
    actions.append(
      DI7D.el('button', {
        class: 'btn', type: 'button', text: '接口自检',
        onclick: async (ev) => {
          const btn = ev.currentTarget;
          btn.disabled = true;
          btn.textContent = '自检中…';
          try {
            const result = await window.__DI7D.selftest();
            renderProbes(result);
            const failed = result.filter((item) => !item.ok).length;
            DI7D.toast(failed ? '自检失败 ' + failed + ' 项' : '全部接口正常', failed ? 'err' : 'ok');
          } finally {
            btn.disabled = false;
            btn.textContent = '接口自检';
          }
        },
      }),
      DI7D.el('button', {
        class: 'btn', type: 'button', text: '复制诊断快照',
        onclick: () => copySnapshot(),
      }),
      DI7D.el('button', {
        class: 'btn primary', type: 'button', text: '重新读取',
        onclick: () => loadAll(),
      }),
    );

    body.innerHTML = ''
      + '<div class="toolbar"><span class="status-line" id="dbg-state">加载中…</span></div>'
      + '<div class="debug-grid">'
      + '  <div class="card"><div class="card-head"><h2>面板构建</h2><span class="card-sub">/api/debug/build</span></div>'
      + '    <div class="build-list" id="dbg-build"></div></div>'
      + '  <div class="card"><div class="card-head"><h2>前端资源</h2><span class="card-sub">编译进 exe 的哈希</span></div>'
      + '    <div id="dbg-assets"></div></div>'
      + '  <div class="card debug-wide"><div class="card-head"><h2>接口自检</h2><span class="card-sub">从当前浏览器逐个请求并计时</span></div>'
      + '    <div class="probe-list" id="dbg-probes"><div class="empty compact">点上方「接口自检」开始</div></div></div>'      + '  <div class="card debug-wide"><div class="card-head"><h2>最近 API 调用</h2><span class="card-sub">最新在前；不含轮询与调试接口本身</span></div>'
      + '    <div class="table-wrap sticky-head"><table class="tbl">'
      + '      <thead><tr><th>时间</th><th>方法</th><th>路径</th><th class="num">状态</th><th class="num">耗时</th></tr></thead>'
      + '      <tbody id="dbg-requests"><tr><td colspan="5"></td></tr></tbody>'
      + '    </table></div></div>'
      + '  <div class="card debug-wide"><div class="card-head"><h2>数据文件时间戳</h2><span class="card-sub">/api/debug/snapshot</span></div>'
      + '    <div class="table-wrap sticky-head"><table class="tbl">'
      + '      <thead><tr><th>文件</th><th class="num">大小</th><th class="num">修改时间</th></tr></thead>'
      + '      <tbody id="dbg-files"><tr><td colspan="3"></td></tr></tbody>'
      + '    </table></div></div>'
      + '  <div class="card"><div class="card-head"><h2>路由清单</h2><span class="card-sub" id="dbg-route-count"></span></div>'
      + '    <div id="dbg-routes"></div></div>'
      + '  <div class="card"><div class="card-head"><h2>前端状态</h2><span class="card-sub">window.__DI7D.state</span></div>'
      + '    <pre class="code-pre" id="dbg-front"></pre></div>'
      + '</div>';

    loadAll();
  },

  enter() {
    loadAll();
  },
});

function $(id) { return document.getElementById(id); }

async function loadAll() {
  const stateLine = $('dbg-state');
  stateLine.textContent = '读取中…';
  try {
    const [build, routes, requests, snapshot] = await Promise.all([
      DI7D.api('GET', '/api/debug/build'),
      DI7D.api('GET', '/api/debug/routes'),
      DI7D.api('GET', '/api/debug/requests'),
      DI7D.api('GET', '/api/debug/snapshot'),
    ]);
    renderBuild(build);
    renderAssets(build.web || []);
    renderRoutes(routes.routes || []);
    renderRequests(requests);
    renderFiles(snapshot.files || []);
    $('dbg-front').textContent = JSON.stringify(window.__DI7D.state, null, 2);
    stateLine.textContent = '已读取 ' + new Date().toLocaleTimeString('zh-CN', { hour12: false });
  } catch (err) {
    stateLine.textContent = '读取失败：' + err.message;
  }
}

function renderBuild(build) {
  const panel = build.panel || {};
  const items = [
    ['面板版本', panel.version || 'dev'],
    ['Go', panel.go || '-'],
    ['平台', (panel.os || '-') + ' / ' + (panel.arch || '-')],
    ['启动时间', panel.startedAt || '-'],
    ['已运行', DI7D.fmt.uptime(panel.uptime || 0)],
    ['Goroutine', String(panel.goroutines == null ? '-' : panel.goroutines)],
    ['堆内存', (panel.heapMB == null ? '-' : panel.heapMB.toFixed(2)) + ' MB'],
    ['项目根', panel.root || '-'],
    ['日志目录', panel.logDir || '-'],
    ['当前账号', panel.account || '旧单账号布局'],
  ];
  const box = $('dbg-build');
  box.innerHTML = '';
  for (const [label, value] of items) {
    box.append(DI7D.el('div', { class: 'build-item' }, [
      DI7D.el('span', { text: label }),
      DI7D.el('strong', { text: value, title: value }),
    ]));
  }
}

function renderAssets(assets) {
  const box = $('dbg-assets');
  box.innerHTML = '';
  if (!assets.length) {
    DI7D.components.showState(box, 'empty', '没有内嵌前端资源', { compact: true });
    return;
  }
  for (const asset of assets) {
    box.append(DI7D.el('div', { class: 'asset-row' }, [
      DI7D.el('span', { class: 'file mono', text: asset.file }),
      DI7D.el('span', { class: 'size mono', text: DI7D.fmt.size(asset.size) }),
      DI7D.el('span', { class: 'sha mono', text: asset.sha, title: 'sha256 前 12 位' }),
    ]));
  }
}

function renderRoutes(routes) {
  const box = $('dbg-routes');
  $('dbg-route-count').textContent = routes.length + ' 条';
  box.innerHTML = '';
  const wrap = DI7D.el('div', { class: 'probe-list' });
  for (const route of routes) {
    wrap.append(DI7D.el('div', { class: 'probe-row' }, [
      DI7D.el('span', { class: 'ok', text: route.method }),
      DI7D.el('span', { class: 'path mono', text: route.path }),
    ]));
  }
  box.append(wrap);
}

function renderRequests(data) {
  const tbody = $('dbg-requests');
  const all = data.entries || [];
  // 面板每 2 秒轮询 status/values，后端记录会被它们淹掉；调试页默认只看写操作与
  // 页面真实发出的请求，轮询条数在切页说明里单独体现。
  const pollPaths = new Set(['/api/status', '/api/values']);
  const entries = all.filter((entry) => !pollPaths.has(entry.path));
  const hiddenPoll = all.length - entries.length;
  if (!entries.length) {
    tbody.innerHTML = rowState('empty', '暂无请求'
      + (hiddenPoll ? '（已隐藏 ' + hiddenPoll + ' 条状态轮询）' : ''), 5);
    return;
  }
  tbody.innerHTML = entries.slice(0, 80).map((entry) => {
    const bad = entry.status === 0 || entry.status >= 400;
    return '<tr' + (bad ? ' class="bad"' : '') + '>'
      + '<td class="mono">' + DI7D.esc(entry.time) + '</td>'
      + '<td class="mono">' + DI7D.esc(entry.method) + '</td>'
      + '<td class="mono ellipsis" title="' + DI7D.esc(entry.path) + '">' + DI7D.esc(entry.path) + '</td>'
      + '<td class="num">' + entry.status + '</td>'
      + '<td class="num">' + entry.ms + ' ms</td>'
      + '</tr>';
  }).join('');
}

function renderFiles(files) {
  const tbody = $('dbg-files');
  const exist = files.filter((file) => file.exists);
  exist.sort((a, b) => String(b.mtime).localeCompare(String(a.mtime)));
  if (!exist.length) {
    tbody.innerHTML = rowState('empty', '没有可读的数据文件', 3);
    return;
  }
  tbody.innerHTML = exist.map((file) => '<tr>'
    + '<td class="mono ellipsis" title="' + DI7D.esc(file.path) + '">' + DI7D.esc(file.path) + '</td>'
    + '<td class="num">' + DI7D.fmt.size(file.size) + '</td>'
    + '<td class="num mono">' + DI7D.esc(file.mtime) + '</td>'
    + '</tr>').join('');
}

/* 表格内三态：<tbody> 只能放 <tr>，直接把三态节点塞进去会被浏览器挪出表格。
   表格里的占位统一走这里，省得每处再拼一遍 colspan 与 class。 */
function rowState(kind, text, cols) {
  const cell = document.createElement('div');
  DI7D.components.showState(cell, kind, text, { compact: true });
  return '<tr><td colspan="' + cols + '">' + cell.innerHTML + '</td></tr>';
}

function renderProbes(result) {
  const box = $('dbg-probes');
  box.innerHTML = '';
  for (const item of result) {
    const row = DI7D.el('div', { class: 'probe-row' }, [
      DI7D.el('span', { class: 'ok ' + (item.ok ? '' : 'bad'), text: item.ok ? '正常' : '失败' }),
      DI7D.el('span', { class: 'name', text: item.name }),
      DI7D.el('span', { class: 'path mono ellipsis', text: item.path, title: item.error || '' }),
      DI7D.el('span', { class: 'ms mono', text: item.ms + ' ms' }),
    ]);
    if (item.error) row.title = item.error;
    box.append(row);
  }
}

async function copySnapshot() {
  try {
    const payload = {
      front: window.__DI7D.state,
      requests: window.__DI7D.requests(100),
      errors: window.__DI7D.errors(50),
      exportedAt: new Date().toISOString(),
    };
    await navigator.clipboard.writeText(JSON.stringify(payload, null, 2));
    DI7D.toast('诊断快照已复制到剪贴板', 'ok');
  } catch (err) {
    DI7D.toast('复制失败：' + err.message, 'err');
  }
}

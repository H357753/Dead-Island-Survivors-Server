/* 概览页：服务端状态、资源总览、接口自检与最近改动的数据文件。
   这页是排查入口：先看服务端在不在跑，再看接口通不通，最后看数据文件是哪一版。 */
'use strict';

DI7D.page({
  id: 'overview',
  title: '概览',
  type: 'system',
  group: '运行',
  icon: '◎',
  order: 10,
  desc: '服务端状态、当前账号和资源总览，有问题先看这里',
  mount({ body, actions }) {
    actions.append(DI7D.el('button', {
      class: 'btn', type: 'button', text: '刷新',
      onclick: () => { DI7D.engine.refresh(); loadEnvironment(); },
    }));

    body.innerHTML = ''
      + '<div class="kpis">'
      + '  <div class="kpi"><span class="kpi-label">钻石</span><span class="kpi-value" id="ov-gems">-</span><span class="kpi-foot">商店购买与加速用</span></div>'
      + '  <div class="kpi"><span class="kpi-label">金币</span><span class="kpi-value" id="ov-coins">-</span><span class="kpi-foot">升级装备与设施用</span></div>'
      + '  <div class="kpi"><span class="kpi-label">钢铁</span><span class="kpi-value" id="ov-metal">-</span><span class="kpi-foot">当前岛的防御材料</span></div>'
      + '  <div class="kpi"><span class="kpi-label">幸存者</span><span class="kpi-value" id="ov-survivors">-</span><span class="kpi-foot">当前岛的救援进度</span></div>'
      + '</div>'
      + '<p class="hint">当前岛 <b id="ov-island">-</b> · 数值每 2 秒自动刷新。</p>'

      + '<div class="overview-grid">'
      + '  <div class="card">'
      + '    <div class="card-head"><h2>运行状态</h2><span class="card-sub" id="ov-engine-sub"></span>'
      + '      <span class="spacer"></span><span class="status-line"><span class="dot" id="ov-dot"></span><span id="ov-state">检测中</span></span></div>'
      + '    <dl class="kv">'
      + '      <dt>已运行</dt><dd id="ov-uptime">-</dd>'
      + '      <dt>启动时间</dt><dd class="mono" id="ov-start">-</dd>'
      + '      <dt>启动方式</dt><dd id="ov-owned">-</dd>'
      + '      <dt>上次退出</dt><dd id="ov-err">-</dd>'
      + '    </dl>'
      + '  </div>'
      + '  <div class="card">'
      + '    <div class="card-head"><h2>当前账号</h2><span class="card-sub" id="ov-account"></span></div>'
      + '    <dl class="kv">'
      + '      <dt>存档账号</dt><dd id="ov-account-name">-</dd>'
      + '      <dt>面板版本</dt><dd class="mono" id="ov-version">-</dd>'
      + '    </dl>'
      + '    <div class="section-title">快捷入口</div>'
      + '    <div class="quick-list" id="ov-quick"></div>'
      + '  </div>'
      + '</div>'

      + '<div class="card stack-card">'
      + '  <div class="card-head"><h2>连接检查</h2><span class="card-sub" id="ov-health-sub"></span></div>'
      + '  <div class="table-wrap sticky-head"><table class="tbl">'
      + '    <thead><tr><th>检查项</th><th>目标</th><th>状态</th><th class="num">耗时</th><th class="num">返回</th></tr></thead>'
      + '    <tbody id="ov-health"><tr><td colspan="5" class="muted">服务端未运行</td></tr></tbody>'
      + '  </table></div>'
      + '</div>'

      + '<!-- 诊断卡片默认收起：普通玩家不需要看，排查问题的人展开就行。 -->'
      + '<details class="card stack-card diag-card">'
      + '  <summary><span class="section-title">诊断信息</span><span class="card-sub">查问题时才需要看</span></summary>'
      + '  <dl class="kv">'
      + '    <dt>程序位置</dt><dd class="mono ellipsis" id="ov-exe">-</dd>'
      + '    <dt>端口</dt><dd class="mono" id="ov-addr">-</dd>'
      + '    <dt>进程号</dt><dd class="mono" id="ov-pid">-</dd>'
      + '    <dt>数据目录</dt><dd class="mono ellipsis" id="ov-root">-</dd>'
      + '    <dt>面板启动</dt><dd class="mono" id="ov-panel-start">-</dd>'
      + '  </dl>'
      + '  <div class="section-title">最近改动的数据</div>'
      + '  <div class="table-wrap sticky-head"><table class="tbl">'
      + '    <thead><tr><th>数据</th><th>大小</th><th class="num">修改时间</th></tr></thead>'
      + '    <tbody id="ov-files"><tr><td colspan="3" class="muted">读取中…</td></tr></tbody>'
      + '  </table></div>'
      + '</details>';

    const quick = body.querySelector('#ov-quick');
    // 入口只指向侧栏里真实存在的页面：指向一个退出了导航的旧 id（如 bank / resources）
    // 会让用户点进去后找不到回程路径。资源与银行现在分别在「资源总览」与「收集品」里。
    const links = [
      ['岛屿', '看进度、实时任务与阶段', 'island-progress'],
      ['收集品', '改等级、剩余卡牌与数量', 'collectibles-saves'],
      ['箱子', '开箱、加箱子、改档位', 'boxes'],
      ['商店', '改商品价格与上架', 'shop'],
      ['配置表·岛屿', '起始钢材、最大人数、阶段奖励', 'island-config-detail'],
      ['日志', '看服务端正在做什么', 'logs'],
    ];
    for (const [title, sub, tab] of links) {
      quick.append(DI7D.el('button', {
        class: 'quick-item', type: 'button',
        onclick: () => DI7D.go(tab),
      }, [DI7D.el('b', { text: title }), DI7D.el('span', { text: sub })]));
    }
  },

  enter() {
    if (!this._bound) {
      // 只在本页可见时订阅，离开就退订：values 的轮询因此只在需要时发生。
      this._unsubs = [
        DI7D.on('status', renderStatus),
        DI7D.on('values', renderValues),
      ];
      this._bound = true;
    }
    loadEnvironment();
  },

  leave() {
    (this._unsubs || []).forEach((off) => off());
    this._unsubs = [];
    this._bound = false;
  },
});

function $(id) { return document.getElementById(id); }

function setText(id, text) {
  const node = $(id);
  if (node) node.textContent = text;
}

function renderValues(values) {
  if (!values) return;
  setText('ov-gems', DI7D.fmt.num(values.gems));
  setText('ov-coins', DI7D.fmt.num(values.coins));
  setText('ov-metal', values.tutorial ? '-' : DI7D.fmt.num(values.metal));
  setText('ov-survivors', DI7D.fmt.num(values.survivors));
  setText('ov-island', values.tutorial ? '教程岛' : (values.islandName || '-'));
}

function renderStatus(status) {
  if (!status) return;
  const running = !!status.running;
  const dot = $('ov-dot');
  if (dot) dot.className = 'dot ' + (running ? 'on' : 'off');
  setText('ov-state', running ? '运行中' : '已停止');
  setText('ov-engine-sub', running ? '一切正常' : '点右上角「启动」即可开始玩');
  // 诊断区里才出现路径与进程号；上半区只讲玩家看得懂的状态。
  setText('ov-exe', status.exePath ? status.exePath + (status.exeOk ? '' : '（文件不存在）') : '-');
  setText('ov-addr', status.addr || '-');
  setText('ov-pid', status.pid || '-');
  setText('ov-uptime', running ? (status.owned ? DI7D.fmt.uptime(status.uptime) : '由其他程序启动') : '-');
  setText('ov-owned', status.owned ? '由本面板启动' : (running ? '由其他程序启动' : '-'));
  setText('ov-start', status.startedAt || '-');
  setText('ov-err', status.lastErr || '无');
  setText('ov-account', status.account ? '账号 ' + status.account : '');
  setText('ov-account-name', status.account || '默认账号');
  renderHealth(status);
}

function renderHealth(status) {
  const tbody = $('ov-health');
  if (!tbody) return;
  if (!status.running) {
    tbody.innerHTML = '<tr><td colspan="5" class="muted">服务端没有运行，启动后这里会自动检查</td></tr>';
    setText('ov-health-sub', '启动服务端后自动检测');
    return;
  }
  const health = status.health || [];
  if (!health.length) {
    tbody.innerHTML = '<tr><td colspan="5" class="muted">没有自检结果</td></tr>';
    return;
  }
  const okCount = health.filter((item) => item.ok).length;
  setText('ov-health-sub', okCount === health.length
    ? '全部 ' + health.length + ' 项正常'
    : (health.length - okCount) + ' 项异常，共 ' + health.length + ' 项');
  // 目标路径收进悬停提示：玩家只需要看「哪一项通不通」，排查的人才需要网址。
  tbody.innerHTML = health.map((item) => '<tr title="' + DI7D.esc(item.path + (item.err ? '\n' + item.err : '')) + '">'
    + '<td>' + DI7D.esc(item.name) + '</td>'
    + '<td class="mono muted ellipsis">' + DI7D.esc(shortPath(item.path)) + '</td>'
    + '<td><span class="tag ' + (item.ok ? 'ok' : 'bad') + '">' + (item.ok ? '正常' : DI7D.esc(item.status || '失败')) + '</span></td>'
    + '<td class="num">' + item.ms + ' ms</td>'
    + '<td class="num">' + DI7D.fmt.size(item.bytes) + '</td>'
    + '</tr>').join('');
}

/* 接口路径截成最后两段，表格里不至于被长前缀挤满；完整路径在 title 里。 */
function shortPath(path) {
  const parts = String(path || '').split('/').filter(Boolean);
  return parts.length > 2 ? '…/' + parts.slice(-2).join('/') : (path || '-');
}

async function loadEnvironment() {
  try {
    const snap = await DI7D.api('GET', '/api/debug/snapshot');
    const panel = snap.panel || {};
    setText('ov-version', panel.version || 'dev');
    setText('ov-panel-start', panel.startedAt || '-');
    setText('ov-root', panel.root || '-');
    const files = (snap.files || []).filter((file) => file.exists);
    files.sort((a, b) => String(b.mtime).localeCompare(String(a.mtime)));
    const tbody = $('ov-files');
    if (!tbody) return;
    if (!files.length) {
      tbody.innerHTML = '<tr><td colspan="3" class="muted">没有可读的数据文件</td></tr>';
      return;
    }
    tbody.innerHTML = files.slice(0, 8).map((file) => '<tr>'
      + '<td class="ellipsis" title="' + DI7D.esc(file.path) + '">' + DI7D.esc(dataLabel(file.path)) + '</td>'
      + '<td class="mono">' + DI7D.fmt.size(file.size) + '</td>'
      + '<td class="num mono">' + DI7D.esc(file.mtime) + '</td>'
      + '</tr>').join('');
  } catch (err) {
    // 诊断接口不可用不该影响概览页主体，静默降级。
    const tbody = $('ov-files');
    if (tbody) tbody.innerHTML = '<tr><td colspan="3" class="muted">诊断接口不可用：' + DI7D.esc(err.message) + '</td></tr>';
  }
}

/* 数据文件的中文名。诊断区里全是路径会劝退非开发者，
   但完全不给路径又没法排查，所以表格显示中文名、悬停给完整路径。 */
const DATA_LABELS = {
  'islands.json': '岛屿配置',
  'islands_config.json': '玩法参数',
  'islands_progress.json': '岛屿进度',
  'shop_bank.json': '银行与货币',
  'shop_data.json': '商店商品',
  'box_data.json': '箱子档位',
  'boxes.json': '玩家手提箱',
  'current_island.json': '当前所在岛',
  'achievements_state.json': '成就进度',
  'upgrades.json': '升级账本',
  'workers.json': '工人数',
  'bonus_box.json': '击杀奖励箱',
  'shop_daily.json': '每日商店',
  'hero_setup.json': '出战配置',
  'card_unlocks.json': '卡牌解锁',
  'item_catalog.json': '物品目录',
  'localization.json': '文案本地化',
};

function dataLabel(path) {
  const base = String(path || '').split(/[\\/]/).pop();
  if (DATA_LABELS[base]) return DATA_LABELS[base];
  // 客户端自带的存档按账号命名（savegame_1001.json），单独给个说法，
  // 别让诊断表里冒出裸文件名。
  if (/^savegame_\d+\.json$/i.test(base)) return '客户端存档';
  return base;
}

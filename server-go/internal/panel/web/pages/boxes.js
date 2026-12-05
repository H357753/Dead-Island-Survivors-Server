// 箱子页：按游戏里的手提箱栏位（固定 4 格）展示箱子，提供「跳过等待」与「选箱加入栏位」。
//
// 两套口径都由服务端给，前端不自己数：
//   - 栏位 = 4 格存储位（BoxSlotCapacity），放的是「还没领走的箱子」，
//     不管它有没有开始计时；
//   - 工人 = 同时开箱上限（BoxWorkerCount），只有「已开始且未开完」的箱子占一个。
// 混成一个数会出现「明明有空格却不让放」或「放了却挂不上工人」。
// 槽位顺序也取服务端给的实例顺序，客户端就是按它把箱子排进 4 个格子的。

'use strict';

const BOX_MAX_LEVEL = 12;

const BOX_HTML = `
  <div class="toolbar">
    <span class="status-line" data-role="status">加载中…</span>
    <span class="spacer"></span>
    <span class="card-sub">改动直接落盘，本页没有保存按钮</span>
  </div>

  <div class="card">
    <div class="card-head">
      <h2>手提箱栏位</h2>
      <span class="spacer"></span>
      <span class="card-sub" data-role="slot-meta"></span>
    </div>
    <div class="card-body">
      <div class="slot-grid" data-role="slots"></div>
      <p class="hint">栏位只有 4 格，格子里的箱子要回游戏开掉并领走才会空出来；
      「跳过等待」只把开始时间往前拨到耗时已过，奖励仍由客户端结算。
      点空槽位可以在那一格放入箱子，箱子上的「删除」只删没开始计时的。</p>
      <p class="hint">槽位位置按这里显示的来（删掉中间的箱子不会让后面的前移）。
      <b>但游戏客户端不读这个字段</b>：进游戏后它会按自己的顺序紧排，看不到空位——
      留空与位置对应只在面板里生效。</p>
    </div>
  </div>

  <div class="card hide" data-role="pick-card">
    <div class="card-head">
      <h2>往槽位 <span data-role="pick-slot-no">1</span> 放箱子</h2>
      <span class="spacer"></span>
      <button class="btn mini" type="button" data-role="pick-cancel">取消</button>
    </div>
    <div class="card-body">
      <div class="vform">
        <label>箱子种类<select class="styled" data-role="pick-kind"></select></label>
        <label>档位<input class="input" type="number" min="0" max="${BOX_MAX_LEVEL}" step="1" data-role="pick-level"></label>
        <div class="form-actions">
          <button class="chip" type="button" data-role="pick-show-hidden">显示隐藏分类（<span data-role="pick-hidden-count">0</span>）</button>
          <button class="btn primary" type="button" data-role="pick-add">放入这一格</button>
        </div>
      </div>
      <p class="hint" data-role="pick-hint"></p>
    </div>
  </div>

  <div class="card hide" data-role="overflow-card">
    <div class="card-body">
      <p class="hint" data-role="overflow-hint"></p>
      <div class="queue" data-role="overflow"></div>
    </div>
  </div>

  <div class="card">
    <div class="card-body">
      <details class="qsec">
        <summary>已开箱历史 <span class="count" data-role="history-count"></span></summary>
        <div class="table-wrap sticky-head">
          <table class="tbl">
            <thead><tr><th>箱子</th><th>所在岛</th><th class="num">档位</th><th class="num">耗时</th><th>完成时间</th></tr></thead>
            <tbody data-role="history-rows"></tbody>
          </table>
        </div>
      </details>
    </div>
  </div>
`;

const boxState = {
  items: [],
  // slots 恒为 capacity 个元素，空字符串表示这一格空着（见服务端 boxSnapshot.Slots）。
  slots: [],
  capacity: 4,
  workers: 1,
  opening: 0,
  // slotUsed 是已占用格数：slots 恒为 4 格，不能拿它的长度判断「栏位是否已满」。
  slotUsed: 0,
  catalog: [],
  // 来源分类（内置 + 自定义）；只影响选择栏下拉的分组展示。
  // 归类看板与写侧已移到 box-sources 页，这里只保留只读快照用于分组。
  sourceCategories: [],
  sourceItems: [],
  // 是否展开打了「默认隐藏」标签的分类（只作用于选择栏，存本地）。
  showHidden: false,
  writing: false,
  ticker: 0,
  // 添加区选中的箱子配置；重渲染后要保住，否则选到一半被刷新弹回第一项。
  pickedConfig: '',
  // 当前正在往第几格放箱子（0 起）；-1 表示选择栏没打开。
  pickSlot: -1,
};

const boxUi = {
  status: null,
  slotMeta: null,
  slots: null,
  pickCard: null,
  pickSlotNo: null,
  pickCancel: null,
  pickKind: null,
  pickLevel: null,
  pickAdd: null,
  pickShowHidden: null,
  pickHiddenCount: null,
  pickHint: null,
  overflowCard: null,
  overflowHint: null,
  overflow: null,
  historyRows: null,
  historyCount: null,
  reload: null,
};

const boxSetStatus = (text) => {
  if (boxUi.status) boxUi.status.textContent = text;
};

/* 箱子页的视图偏好只剩「是否显示隐藏分类」。
   原来这里还存归类操作的撤销/重做栈，拆页后那两个栈归 box-sources 页
   （它有自己的 `di7d.boxsources.view` 键）——共用同一个键会互相整体覆写，
   boxes 页保存 showHidden 时会把那边的历史清空。 */
const BOX_VIEW_KEY = 'di7d.boxes.view';
const boxLoadView = () => {
  try {
    const v = JSON.parse(window.localStorage.getItem(BOX_VIEW_KEY) || 'null');
    if (!v) return;
    boxState.showHidden = !!v.showHidden;
  } catch (e) {
    // 无存储权限时用默认值。
  }
};
const boxSaveView = () => {
  try {
    window.localStorage.setItem(BOX_VIEW_KEY, JSON.stringify({
      showHidden: boxState.showHidden,
    }));
  } catch (e) {
    // 忽略：记忆只是便利功能。
  }
};

const boxItemById = (itemId) => boxState.items.find((it) => it.itemId === itemId);

// hoursToOpen 有 0.0014 这种“几秒”档（QuickSilver），按分钟/秒显示，
// 否则「耗时 0 小时」会让人以为箱子不用等。
const boxHours = (hours) => {
  const h = Number(hours) || 0;
  if (h <= 0) return '不限时';
  if (h >= 1) return (Number.isInteger(h) ? h : h.toFixed(1)) + ' 小时';
  const minutes = h * 60;
  if (minutes >= 1) return Math.round(minutes) + ' 分';
  return Math.max(1, Math.round(h * 3600)) + ' 秒';
};

const boxStamp = (ms) => {
  if (!ms) return '-';
  const d = new Date(ms);
  const pad = (n) => String(n).padStart(2, '0');
  return pad(d.getMonth() + 1) + '-' + pad(d.getDate()) + ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes());
};

const boxStarted = (item) => (item.startedAt > 0);
const boxReady = (item) => boxStarted(item) && item.readyAt > 0 && item.readyAt - Date.now() <= 0;

const boxSlotCard = (index, rawId) => {
  const no = index + 1;
  if (!rawId) {
    // 空槽位就是「添加入口」：点它直接在那一格放箱子，不再需要下方的选择栏。
    return `<div class="slot-card empty slot-addable" data-slot="${index}" data-role="empty-slot"
        role="button" tabindex="0" title="点击在第 ${no} 格放入一个箱子">
      <div class="slot-head"><span class="slot-no">槽位 ${no}</span><span class="muted">空闲槽位</span></div>
      <div class="slot-name muted">还没放箱子</div>
      <div class="slot-meta">点击这里放一个进来</div>
      <div class="slot-actions"></div>
    </div>`;
  }
  const item = boxItemById(rawId);
  // 槽位占着但实例读不到（存档被手改、配置被删）：不能当成空闲，
  // 否则用户以为能放箱子，而服务端按 items 找不到会直接拒绝。
  if (!item) {
    return `<div class="slot-card" data-slot="${index}">
      <div class="slot-head"><span class="slot-no">槽位 ${no}</span><span class="tag bad">实例缺失</span></div>
      <div class="slot-name">${DI7D.esc(rawId)}</div>
      <div class="slot-meta">这个箱子的记录对不上，可到「存档」页核对</div>
      <div class="slot-actions"></div>
    </div>`;
  }
  const started = boxStarted(item);
  const ready = boxReady(item);
  const workerFull = boxState.opening >= boxState.workers;

  let tag = '<span class="tag idle" data-role="slot-tag">待开箱</span>';
  let leftText = `未开始 · 耗时 ${boxHours(item.hoursToOpen)}`;
  let actions = `<button class="btn mini" type="button" data-role="start" data-item="${DI7D.esc(item.itemId)}"
      ${workerFull ? 'disabled' : ''} title="${workerFull ? `没有空闲工人：${boxState.workers} 个工人都在开箱` : '占一个工人开始计时'}">开始开箱</button>`;
  if (started) {
    tag = ready ? '<span class="tag ok" data-role="slot-tag">可开箱</span>'
      : '<span class="tag warn" data-role="slot-tag">开箱中</span>';
    leftText = ready ? '可开箱' : '剩余 ' + DI7D.fmt.left(item.readyAt - Date.now());
    actions = `<button class="btn mini" type="button" data-role="skip" data-item="${DI7D.esc(item.itemId)}"
        ${ready ? 'disabled' : ''} title="把开始时间拨到耗时已过；客户端下次刷新即可开箱">跳过等待</button>
      <span class="slot-claim${ready ? '' : ' hide'}" data-role="claim">回游戏领取</span>`;
  }
  // 删除只在「还没开始计时」时给：开箱中的箱子占着工人，直接删会让工人数对不上，
  // 服务端也会拒绝（409）。先让用户决定是等它开完还是跳过等待。
  if (!started) {
    actions += `<button class="btn mini danger" type="button" data-role="remove" data-item="${DI7D.esc(item.itemId)}"
        title="从这一格删掉这个箱子（不会删除已开箱的历史记录）">删除</button>`;
  }
  return `<div class="slot-card${started ? (ready ? ' ready' : ' opening') : ''}" data-slot="${index}">
    <div class="slot-head"><span class="slot-no">槽位 ${no}</span>${tag}
      <span class="spacer"></span><span class="slot-id" title="${DI7D.esc(item.itemId)}">${DI7D.esc(item.itemId)}</span></div>
    <div class="slot-name">${DI7D.esc(item.name)}${DI7D.components.boxSources.badge(item.configId)}</div>
    <div class="slot-meta">档位
      <input class="cell-input" type="number" min="0" max="${BOX_MAX_LEVEL}" step="1"
        value="${item.level}" data-role="level" data-item="${DI7D.esc(item.itemId)}">
      <span>· ${DI7D.esc(item.islandName || '-')}</span><span>· 耗时 ${boxHours(item.hoursToOpen)}</span></div>
    <div class="slot-left${ready ? ' ready' : ''}" data-role="left" data-ready="${item.readyAt || 0}">${leftText}</div>
    <div class="slot-actions">${actions}</div>
  </div>`;
};

const boxHistoryRow = (item) => `<tr>
  <td>${DI7D.esc(item.name)}${DI7D.components.boxSources.badge(item.configId)}</td>
  <td>${DI7D.esc(item.islandName || '-')}</td>
  <td class="num">${item.level}</td>
  <td class="num">${boxHours(item.hoursToOpen)}</td>
  <td>${boxStamp(item.readyAt)}</td>
</tr>`;

// boxFillCatalog 只在可见目录变化时重建选项，并保住当前选择：
// 每次渲染都重填会让下拉回滚到第一项，选好的箱子种类会在点按钮前丢。
//
// 分组与隐藏都走 DI7D.components.boxSources（与看板、银行、平衡页同源）：
// 打了「默认隐藏」标签的分类默认不列，点「显示隐藏分类」才展开；
// 「其他」兜底收留分类被删后残留的箱子，避免它们静默消失。
const boxFillCatalog = () => {
  const allCats = DI7D.components.boxSources.categories.length
    ? DI7D.components.boxSources.categories
    : (boxState.sourceCategories.length ? boxState.sourceCategories : [{ key: 'unreachable', label: '箱子' }]);
  const cats = allCats.filter((c) => boxState.showHidden || !c.hidden);
  const byKey = new Map(allCats.map((c) => [c.key, c]));
  const groups = new Map();
  const unknown = [];
  for (const it of boxState.catalog) {
    const key = it.sourceKey || 'unreachable';
    const cat = byKey.get(key);
    // 分类被删后残留的箱子归到「其他」，不能让它在下拉里静默消失。
    if (!cat) {
      unknown.push(it);
      continue;
    }
    if (cat.hidden && !boxState.showHidden) continue;
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(it);
  }
  if (unknown.length) {
    cats.push({ key: '__other__', label: '其他' });
    groups.set('__other__', unknown);
  }
  const visible = [];
  for (const cat of cats) {
    const list = groups.get(cat.key);
    if (list) visible.push(...list);
  }
  if (boxState.pickedConfig && !visible.some((it) => it.configId === boxState.pickedConfig)) {
    boxState.pickedConfig = visible.length > 0 ? visible[0].configId : '';
  }
  if (!boxState.pickedConfig && visible.length > 0) {
    boxState.pickedConfig = visible[0].configId;
  }

  const options = boxUi.pickKind.options;
  const sameCatalog = options.length === visible.length
    && visible.every((it, i) => options[i].value === it.configId);
  if (!sameCatalog) {
    // 分组已经表明分类，选项只显示箱子名，不再重复「· 分类名」后缀；
    // 也不挂配置名做悬停提示——下拉里看到一串英文只会让人困惑。
    const option = (it) => `<option value="${DI7D.esc(it.configId)}">`
      + `${DI7D.esc(it.zh || it.name)}</option>`;
    let html = '';
    for (const cat of cats) {
      const list = groups.get(cat.key);
      if (!list || !list.length) continue;
      html += `<optgroup label="${DI7D.esc(cat.label)}（${list.length}）">`
        + list.map(option).join('') + '</optgroup>';
    }
    boxUi.pickKind.innerHTML = html || '<option value="">没有可用箱子</option>';
  }
  if (boxState.pickedConfig) boxUi.pickKind.value = boxState.pickedConfig;
  const picked = boxState.catalog.find((it) => it.configId === boxState.pickedConfig);
  // 档位默认跟随数据表给当前岛定的档，用户仍可改；空目录时不写 0 误导。
  boxUi.pickLevel.value = picked ? String(picked.level) : '0';
  // 栏位是否已满要看「已占用格数」，不能数 slots 的长度：slots 恒为 4 格。
  // 目标格已经有箱子时也不允许（用户可能点了空位之后另一处把它占掉了）。
  const slotFull = boxState.slotUsed >= boxState.capacity;
  const targetTaken = boxState.pickSlot >= 0
    && boxState.pickSlot < boxState.slots.length
    && !!boxState.slots[boxState.pickSlot];
  boxUi.pickAdd.disabled = slotFull || targetTaken || !picked;
  const slotNo = boxState.pickSlot + 1;
  boxUi.pickHint.textContent = slotFull
    ? `栏位已满：${boxState.capacity} 个格子都有箱子，删掉或用掉其中一个才能再放`
    : (targetTaken
      ? `第 ${slotNo} 格已经有箱子了，换一个空槽位或先删除它`
      : (picked
        ? (picked.slot
          ? `放入第 ${slotNo} 格后停在栏位里，要点槽位上的「开始开箱」才计时。耗时 ${boxHours(picked.hoursToOpen)}，档位默认 ${picked.level}（当前岛）。`
          : '这是不进手提箱栏位的箱子（Instant 型）：发放后客户端会在进游戏时自动打开并结算，不占用那 4 个格子。')
        : '还没有读到箱子数据，请先重新生成箱子配置。'));

  // 隐藏分类计数与开关按钮：标签打在想隐藏的分类上，这里只负责展开/收起。
  const hiddenCount = allCats.filter((c) => c.hidden).length;
  if (boxUi.pickShowHidden) {
    boxUi.pickShowHidden.classList.toggle('active', boxState.showHidden);
    boxUi.pickShowHidden.innerHTML = (boxState.showHidden ? '已显示隐藏分类（' : '显示隐藏分类（')
      + `<span data-role="pick-hidden-count">${hiddenCount}</span>）`;
    boxUi.pickHiddenCount = boxUi.pickShowHidden.querySelector('[data-role="pick-hidden-count"]');
  }
};

const boxRender = () => {
  const items = boxState.items;
  const open = items.filter((it) => !it.done).length;
  const done = items.filter((it) => it.done);

  // slots 是固定 4 格（空位是空字符串），按格号逐个画，空位画成「可点击添加」。
  let slotsHtml = '';
  for (let i = 0; i < boxState.capacity; i += 1) {
    slotsHtml += boxSlotCard(i, boxState.slots[i] || '');
  }
  boxUi.slots.innerHTML = slotsHtml;
  // 已用格数取服务端给的 slotUsed：slots 恒为 4 格，数长度永远是 4。
  boxUi.slotMeta.textContent = `栏位 ${boxState.slotUsed}/${boxState.capacity} 已用 · `
    + `同时开箱 ${boxState.opening}/${boxState.workers}（工人）`;

  // 超出 4 格的箱子客户端看不见，也不会推进倒计时：单独列出来，别让它静默消失。
  // 固定 4 格之后，超出部分来自「未完成但没能占到格子」的实例。
  const slotted = new Set(boxState.slots.filter(Boolean));
  const overflowIds = boxState.items
    .filter((it) => !it.done && !slotted.has(it.itemId) && it.slot !== false)
    .map((it) => it.itemId);
  boxUi.overflowCard.classList.toggle('hide', overflowIds.length === 0);
  if (overflowIds.length > 0) {
    boxUi.overflowHint.textContent = `有 ${overflowIds.length} 个箱子没能占到位：客户端只显示 ${boxState.capacity} 格，`
      + '它们不会被开箱，建议先删掉栏位里的箱子腾出位置，或到「存档」页清理。';
    boxUi.overflow.innerHTML = overflowIds.map((id) => {
      const item = boxItemById(id);
      return `<div class="queue-row">
        <span class="q-name">${DI7D.esc(item ? item.name : id)}</span>
        <span class="q-meta">${DI7D.esc(item ? `档位 ${item.level} · ${item.islandName || '-'}` : '实例缺失')}</span>
      </div>`;
    }).join('');
  }

  boxUi.historyRows.innerHTML = done.map(boxHistoryRow).join('');
  boxUi.historyCount.textContent = `${done.length} 个`;

  boxFillCatalog();
  boxSetStatus(`${items.length} 个箱子 · ${open} 个未完成 · ${boxState.opening} 个在开`);
};

// boxTick 只改倒计时相关的文本与按钮状态，不重绘整页：
// 重绘会打断正在输入的档位框，也会让「跳过等待」刚点下去的按钮闪一下。
const boxTick = () => {
  const now = Date.now();
  boxUi.slots.querySelectorAll('[data-role="left"]').forEach((node) => {
    const card = node.closest('[data-slot]');
    if (!card) return;
    const skip = card.querySelector('button[data-role="skip"]');
    if (!skip) return; // 待开箱：没有倒计时可跑
    const readyAt = Number(node.dataset.ready) || 0;
    const ready = readyAt > 0 && readyAt - now <= 0;
    node.textContent = ready ? '可开箱' : (readyAt ? '剩余 ' + DI7D.fmt.left(readyAt - now) : '未开始');
    node.classList.toggle('ready', ready);
    card.classList.toggle('ready', ready);
    card.classList.toggle('opening', !ready);
    const tag = card.querySelector('[data-role="slot-tag"]');
    if (tag) {
      tag.textContent = ready ? '可开箱' : '开箱中';
      tag.className = ready ? 'tag ok' : 'tag warn';
    }
    skip.disabled = ready;
    const claim = card.querySelector('[data-role="claim"]');
    if (claim) claim.classList.toggle('hide', !ready);
  });
};

const boxStartTicker = () => {
  boxStopTicker();
  boxState.ticker = window.setInterval(boxTick, 1000);
};

const boxStopTicker = () => {
  if (boxState.ticker) {
    window.clearInterval(boxState.ticker);
    boxState.ticker = 0;
  }
};

const boxApply = (snap) => {
  boxState.items = snap.items || [];
  boxState.slots = snap.slots || [];
  boxState.capacity = snap.capacity || 4;
  boxState.workers = snap.workers || 1;
  boxState.opening = snap.opening || 0;
  boxState.slotUsed = snap.slotUsed || 0;
  boxState.catalog = snap.catalog || [];
  if (snap.categories) boxState.sourceCategories = snap.categories;
  boxRender();
};

const boxLoad = async () => {
  if (boxUi.reload) boxUi.reload.disabled = true;
  boxSetStatus('加载中…');
  try {
    // 来源分类只读加载：槽位/历史里的箱子要带分类标签，「加入手提箱」下拉也按它分组。
    // 归类的**写侧**已搬到 box-sources 页，本页不再有看板与撤销栈。
    await boxLoadSourcesLite();
    boxApply(await DI7D.api('GET', '/api/boxes'));
  } catch (e) {
    boxSetStatus('读取失败：' + e.message);
    DI7D.toast(e.message, 'err');
  } finally {
    if (boxUi.reload) boxUi.reload.disabled = false;
  }
};

// 只读地取一份来源分类快照，供「加入手提箱」下拉分组与箱子卡片上的分类标签使用。
// 不创建看板、不维护撤销栈——那些都在 box-sources 页。
const boxLoadSourcesLite = async () => {
  try {
    await DI7D.components.boxSources.load(true);
    boxState.sourceCategories = DI7D.components.boxSources.categories;
    boxState.sourceItems = DI7D.components.boxSources.list;
  } catch (e) {
    // 分类读不到不该挡住整页：箱子的打开/加入/领取与分类无关。
  }
};

// boxWrite 统一处理四类写入（改档位、开始开箱、跳过等待、加入新箱）：
// 服务端每次都回整份快照，前端直接重绘，避免自己拼出与服务端不一致的状态。
const boxWrite = async (method, path, body, okText) => {
  if (boxState.writing) return false;
  boxState.writing = true;
  boxUi.slots.querySelectorAll('button, input').forEach((node) => { node.disabled = true; });
  try {
    boxApply(await DI7D.api(method, path, body));
    if (okText) DI7D.toast(okText, 'ok');
    return true;
  } catch (e) {
    DI7D.toast(e.message, 'err');
    // 失败后回读一次：界面上可能是个没落盘的档位或没进栏位的箱子。
    await boxLoad();
    return false;
  } finally {
    boxState.writing = false;
  }
};

const boxOnSlotClick = (e) => {
  if (boxState.writing) return;
  // 点空槽位 = 往那一格放箱子：弹出选择栏并记住格号。
  const empty = e.target.closest('[data-role="empty-slot"]');
  if (empty) {
    boxOpenPicker(Number(empty.dataset.slot));
    return;
  }
  const startBtn = e.target.closest('button[data-role="start"]');
  if (startBtn) {
    const item = boxItemById(startBtn.dataset.item);
    boxWrite('PUT', '/api/boxes', { itemId: startBtn.dataset.item, start: true },
      item ? `「${item.name}」已开始计时` : '已开始计时');
    return;
  }
  const skipBtn = e.target.closest('button[data-role="skip"]');
  if (skipBtn) {
    const item = boxItemById(skipBtn.dataset.item);
    boxWrite('PUT', '/api/boxes', { itemId: skipBtn.dataset.item, finishNow: true },
      item ? `已把「${item.name}」拨到可开` : '已拨到可开');
    return;
  }
  const removeBtn = e.target.closest('button[data-role="remove"]');
  if (!removeBtn) return;
  const item = boxItemById(removeBtn.dataset.item);
  const label = item ? `「${item.name}」` : '这个箱子';
  // 删除不可撤销，且删掉就等于放弃这个箱子（客户端不会补偿），必须问一句。
  if (!window.confirm(`确定删掉槽位里的${label}吗？\n这个箱子还没开始开，删掉等于放弃它，游戏里也不会再出现。`)) {
    return;
  }
  boxWrite('POST', '/api/boxes/delete', { itemId: removeBtn.dataset.item }, `已删除${label}`);
};

// boxOpenPicker 打开「往第 N 格放箱子」的选择栏。
//
// 格号要记住并随发放请求一起提交：只靠服务端"放进第一个空位"的话，
// 点空槽位 4 与点空槽位 1 的效果会一样，用户点的位置就白点了。
const boxOpenPicker = (slot) => {
  boxState.pickSlot = slot;
  if (boxUi.pickCard) boxUi.pickCard.classList.remove('hide');
  if (boxUi.pickSlotNo) boxUi.pickSlotNo.textContent = String(slot + 1);
  boxFillCatalog();
  if (boxUi.pickKind) boxUi.pickKind.focus();
};

const boxClosePicker = () => {
  boxState.pickSlot = -1;
  if (boxUi.pickCard) boxUi.pickCard.classList.add('hide');
};

const boxOnSlotLevel = (e) => {
  const inp = e.target.closest('input[data-role="level"]');
  if (!inp || boxState.writing) return;
  const item = boxItemById(inp.dataset.item);
  if (!item) return;
  const level = inp.value === '' ? 0 : Number(inp.value);
  if (!Number.isInteger(level) || level < 0 || level > BOX_MAX_LEVEL) {
    inp.value = String(item.level);
    DI7D.toast(`档位需要在 0~${BOX_MAX_LEVEL} 之间`, 'err');
    return;
  }
  if (level === item.level) return;
  boxWrite('PUT', '/api/boxes', { itemId: item.itemId, level }, `已把「${item.name}」改为档位 ${level}`);
};

const boxOnPickKind = () => {
  boxState.pickedConfig = boxUi.pickKind.value;
  boxFillCatalog();
};

// 勾选状态、分类删除等都不再需要额外的“显示隐藏分类”开关：看板里有哪些分类，
// 下拉就按哪些分类分组显示。
const boxOnShowHidden = () => {
  boxState.showHidden = !boxState.showHidden;
  boxSaveView();
  boxFillCatalog();
};

const boxOnAdd = async () => {
  if (boxState.writing) return;
  const configId = boxUi.pickKind.value;
  if (!configId) return;
  const level = boxUi.pickLevel.value === '' ? 0 : Number(boxUi.pickLevel.value);
  if (!Number.isInteger(level) || level < 0 || level > BOX_MAX_LEVEL) {
    DI7D.toast(`档位需要在 0~${BOX_MAX_LEVEL} 之间`, 'err');
    return;
  }
  const picked = boxState.catalog.find((it) => it.configId === configId);
  // 带上用户点的那一格：不带的话服务端会放进第一个空位，点第 4 格也会落到第 1 格。
  const body = { configId, level };
  if (boxState.pickSlot >= 0) body.slot = boxState.pickSlot;
  boxUi.pickAdd.disabled = true;
  // 成功与失败都由 boxWrite 重绘整页（失败会回读），这里不必恢复按钮。
  const ok = await boxWrite('POST', '/api/boxes/grant', body,
    picked && picked.slot === false
      ? `已发放「${picked.zh || picked.name}」，客户端进游戏时自动打开`
      : `已放入槽位 ${boxState.pickSlot + 1}：${picked ? picked.zh : configId}`);
  if (ok) boxClosePicker();
};

DI7D.page({
  id: 'boxes',
  title: '箱子',
  type: 'saves',
  group: '物品',
  icon: '▣',
  desc: '手提箱 4 格栏位里的箱子，开始或跳过开箱计时，也可选箱子加入栏位',
  order: 30,
  async mount({ body, actions }) {
    const reload = DI7D.el('button', {
      class: 'btn',
      type: 'button',
      text: '重新读取',
      onclick: () => { boxLoad(); },
    });
    boxUi.reload = reload;
    actions.append(reload);

    body.append(DI7D.h(BOX_HTML));
    boxUi.status = body.querySelector('[data-role="status"]');
    boxUi.slotMeta = body.querySelector('[data-role="slot-meta"]');
    boxUi.slots = body.querySelector('[data-role="slots"]');
    boxUi.pickCard = body.querySelector('[data-role="pick-card"]');
    boxUi.pickSlotNo = body.querySelector('[data-role="pick-slot-no"]');
    boxUi.pickCancel = body.querySelector('[data-role="pick-cancel"]');
    boxUi.pickKind = body.querySelector('[data-role="pick-kind"]');
    boxUi.pickLevel = body.querySelector('[data-role="pick-level"]');
    boxUi.pickAdd = body.querySelector('[data-role="pick-add"]');
    boxUi.pickShowHidden = body.querySelector('[data-role="pick-show-hidden"]');
    boxUi.pickHiddenCount = body.querySelector('[data-role="pick-hidden-count"]');
    boxUi.pickHint = body.querySelector('[data-role="pick-hint"]');
    boxUi.overflowCard = body.querySelector('[data-role="overflow-card"]');
    boxUi.overflowHint = body.querySelector('[data-role="overflow-hint"]');
    boxUi.overflow = body.querySelector('[data-role="overflow"]');
    boxUi.historyRows = body.querySelector('[data-role="history-rows"]');
    boxUi.historyCount = body.querySelector('[data-role="history-count"]');

    boxUi.slots.addEventListener('click', boxOnSlotClick);
    boxUi.slots.addEventListener('change', boxOnSlotLevel);
    // 空槽位是 role=button 的 div：键盘回车/空格也要能打开选择栏。
    boxUi.slots.addEventListener('keydown', (e) => {
      if (e.key !== 'Enter' && e.key !== ' ') return;
      const empty = e.target.closest('[data-role="empty-slot"]');
      if (!empty) return;
      e.preventDefault();
      boxOpenPicker(Number(empty.dataset.slot));
    });
    boxUi.pickKind.addEventListener('change', boxOnPickKind);
    boxUi.pickAdd.addEventListener('click', boxOnAdd);
    if (boxUi.pickCancel) boxUi.pickCancel.addEventListener('click', boxClosePicker);
    if (boxUi.pickShowHidden) boxUi.pickShowHidden.addEventListener('click', boxOnShowHidden);
  },
  async enter() {
    boxLoadView();
    // 选择栏默认收起：它现在由「点空槽位」打开，不再是常驻区域。
    boxClosePicker();
    await boxLoad();
    boxStartTicker();
  },
  // 离开页面就停掉秒表：页面切走后 DOM 还在，定时器会一直空转。
  leave() {
    boxStopTicker();
    return true;
  },
});

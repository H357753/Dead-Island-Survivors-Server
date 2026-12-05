// 配置表 · 收集品页：按自定义分类筛选收集品，再调它们的升级消耗。
//
// 「收集品」在项目里没有独立字段，它就是 upgrade_costs.json 里可抽卡升级的
// 全部物品（武器 / 陷阱与设施 / 英雄 / 消耗品 / 船部件，71 件）。这一页因此
// 直接复用 /api/balance 的 upgrades 数据与 upgradeBulk 写入，只额外挂了一层
// 自定义分类（/api/collectibles/sources），让 71 件能按任意维度分组后批量改。
//
// 与「升级花费」页的分工：
//   升级花费 —— 按稀有度/类型筛选，改的是金币；
//   收集品   —— 按**自定义分类**筛选，金币与卡数都能改，分类可自行增删改名。
// 两页写的是同一份数据，所以都挂「同步到游戏」状态条，口径不会分叉。
'use strict';

(() => {
  const API_BALANCE = '/api/balance';
  const API_SOURCES = '/api/collectibles/sources';
  const VIEW_KEY = 'di7d.collectibles.view';

  const BAL_TYPE = { 2: '武器', 3: '陷阱/设施', 4: '船部件', 6: '消耗品', 7: '英雄' };
  // 用词跟游戏本地化表 RarityType_*（通用/稀有/史诗/传说）。
  const BAL_RARITY = ['通用', '稀有', '史诗', '传说'];

  let form = null;
  let state = null;
  let refs = null;
  let syncBar = null;

  // 两个数字都要能改，脏值键必须带字段名，否则卡数与金币会互相覆盖。
  const cellKey = (guid, level, field) => `cell|${guid}|${level}|${field}`;

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text != null) node.textContent = text;
    return node;
  }

  function setStatus(text, tone) {
    refs.statusText.textContent = text;
    refs.statusDot.className = tone ? `dot ${tone}` : 'dot';
  }

  function applyInteger(raw) {
    if (raw === '') return null;
    const n = Number(raw);
    if (!Number.isInteger(n) || n < 0) return null;
    return n;
  }

  function loadView() {
    try {
      return JSON.parse(window.localStorage.getItem(VIEW_KEY) || '{}') || {};
    } catch (e) {
      return {};
    }
  }

  function saveView() {
    try {
      window.localStorage.setItem(VIEW_KEY, JSON.stringify({
        active: state.activeCategory,
        query: state.query,
        collapsed: state.collapsed,
        // 稀有度是 Set，存成数组；读回时再过滤成合法值，坏数据不至于让页面崩。
        rarities: Array.from(state.rarities),
      }));
    } catch (e) {
      // 记忆只是便利功能，无存储权限时忽略。
    }
  }

  /* ---------- 分类 ---------- */

  function categories() { return state.categories || []; }

  function autoNameOf(item) { return item.autoName || item.autoKey || ''; }

  // 稀有度四档：index 就是升级表里的 rarity 值（0 通用 … 3 传说），点选时直接传数字。
  // 名字复用文件顶部的 BAL_RARITY，不在这里再写一份字面量——同一个枚举存两份，
  // 改一次命名就会漏掉另一处。
  const RARITY_NAMES = BAL_RARITY;
  function rarityName(v) {
    return RARITY_NAMES[v] || ('稀有度 ' + v);
  }

  /* 筛选是「分类 × 稀有度 × 搜索」三维叠加，与升级花费页的「筛选即所见即所改」同口径。
     稀有度用多选：改「通用+稀有」两档的金币是常见操作，单选做不到；
     空集合表示不限，与分类的「全部」同义。 */
  function filtered() {
    const q = state.query.trim().toLowerCase();
    return state.upgrades.filter((it) => {
      if (state.activeCategory && it.group !== state.activeCategory) return false;
      if (state.rarities.size > 0 && !state.rarities.has(it.rarity)) return false;
      if (!q) return true;
      const name = (it.zh || it.name || '').toLowerCase();
      return name.includes(q) || String(it.name || '').toLowerCase().includes(q);
    });
  }

  function categoryCounts() {
    const map = new Map();
    for (const cat of categories()) map.set(cat.key, 0);
    for (const it of state.upgrades) {
      map.set(it.group, (map.get(it.group) || 0) + 1);
    }
    return map;
  }

  async function writeSources(body, okText) {
    if (state.writing) return false;
    state.writing = true;
    try {
      await DI7D.api('PUT', API_SOURCES, body);
      if (okText) DI7D.toast(okText, 'ok');
      await loadSources();
      return true;
    } catch (e) {
      DI7D.toast(e.message, 'err');
      await loadSources();
      return false;
    } finally {
      state.writing = false;
    }
  }

  async function loadSources() {
    const data = (await DI7D.api('GET', API_SOURCES)) || {};
    state.categories = data.categories || [];
    // 分类可能把物品划到别的列，用服务端返回的分类标注刷新本地列表。
    const byId = new Map();
    for (const it of data.items || []) byId.set(it.guid, it);
    for (const it of state.upgrades) {
      const src = byId.get(it.guid);
      if (src) {
        it.group = src.group;
        it.autoKey = src.autoKey;
        it.autoName = src.autoName;
      }
    }
    if (state.activeCategory && !state.categories.some((c) => c.key === state.activeCategory)) {
      state.activeCategory = '';
    }
    renderCategories();
    renderTable();
  }

  function renderCategories() {
    refs.cats.textContent = '';
    const counts = categoryCounts();
    const all = el('button', 'chip' + (state.activeCategory ? '' : ' active'));
    all.type = 'button';
    all.textContent = `全部 ${state.upgrades.length}`;
    all.addEventListener('click', () => {
      state.activeCategory = '';
      saveView();
      renderCategories();
      renderTable();
    });
    refs.cats.append(all);
    for (const cat of categories()) {
      const chip = el('button', 'chip' + (state.activeCategory === cat.key ? ' active' : ''));
      chip.type = 'button';
      const dot = el('span', 'cat-dot');
      dot.style.setProperty('--dot-color', cat.color || '#9e9e9e');
      chip.append(dot, document.createTextNode(`${cat.label} ${counts.get(cat.key) || 0}`));
      if (cat.hidden) chip.append(el('span', 'cls-hidden', '隐藏'));
      chip.title = `自动归类：${cat.label}；点选后只显示这一类`;
      chip.addEventListener('click', () => {
        state.activeCategory = state.activeCategory === cat.key ? '' : cat.key;
        saveView();
        renderCategories();
        renderTable();
      });
      refs.cats.append(chip);
    }
    renderRarityChips();
    // 分类维护入口与「箱子分类」页同一套操作语义（增/改/色/删/恢复默认），
    // 但用内联按钮而不是看板：这一页的主任务是改数，不是整理分类。
    refs.catTools.textContent = '';
    const addBtn = el('button', 'btn mini', '+ 新分类');
    addBtn.type = 'button';
    addBtn.addEventListener('click', async () => {
      const label = await DI7D.components.askText({
        title: '新增收集品分类',
        hint: '分类只影响面板筛选，不影响游戏里的数值',
        okText: '创建',
      });
      if (!label) return;
      writeSources({ addCategory: label }, `已新增分类「${label}」`);
    });
    refs.catTools.append(addBtn);

    const active = categories().find((c) => c.key === state.activeCategory);
    if (active) {
      const rename = el('button', 'btn mini', '改名');
      rename.type = 'button';
      rename.addEventListener('click', async () => {
        const label = await DI7D.components.askText({
          title: '重命名分类', hint: active.label, def: active.label, okText: '保存',
        });
        if (!label || label === active.label) return;
        writeSources({ renameCategory: { key: active.key, label } }, `已重命名为「${label}」`);
      });
      const color = el('button', 'btn mini', '改色');
      color.type = 'button';
      color.addEventListener('click', async () => {
        const c = await DI7D.components.askColor({
          title: '分类颜色', hint: active.label, def: active.color,
        });
        if (!c || c === active.color) return;
        writeSources({ setColor: { key: active.key, color: c } }, '已更新分类颜色');
      });
      const remove = el('button', 'btn mini', '删除');
      remove.type = 'button';
      remove.addEventListener('click', async () => {
        const ok = await DI7D.confirm({
          title: '删除分类',
          body: `删除分类「${active.label}」？分类里还有收集品时不能删；删掉后里面的收集品会回到自动分类。`,
          confirmText: '删除',
        });
        if (!ok) return;
        writeSources({ removeCategory: active.key }, '已删除分类');
      });
      refs.catTools.append(rename, color, remove);
    }

    const reset = el('button', 'btn mini', '恢复默认');
    reset.type = 'button';
    reset.addEventListener('click', async () => {
      const ok = await DI7D.confirm({
        title: '恢复默认分类',
        body: '清空所有自定义归类，回到出厂的五个分类？这只影响本页怎么分组，不影响升级数值。',
        confirmText: '恢复默认',
      });
      if (!ok) return;
      writeSources({ resetAll: true }, '已恢复默认分类');
    });
    refs.catTools.append(reset);
  }

  /* ---------- 稀有度筛选 ---------- */

  // 稀有度筛选与类型筛选并排：两个维度是「与」关系（选了武器 + 史诗就只剩那 2 件），
  // 但稀有度本身可多选（通用+稀有一起改价是常见需求）。
  // 每档带一个 --r0~--r3 的色点，与表格行首色条同源，扫一眼就知道在筛哪档。
  function renderRarityChips() {
    if (!refs.rarityChips) return;
    refs.rarityChips.textContent = '';
    const counts = new Map();
    for (const it of state.upgrades) counts.set(it.rarity, (counts.get(it.rarity) || 0) + 1);
    for (const v of [0, 1, 2, 3]) {
      const on = state.rarities.has(v);
      const chip = el('button', 'chip rarity-chip' + (on ? ' active' : ''));
      chip.type = 'button';
      chip.dataset.rarity = String(v);
      const dot = el('span', 'rarity-dot');
      dot.style.setProperty('--rarity-color', `var(--r${v})`);
      chip.append(dot, document.createTextNode(`${rarityName(v)} ${counts.get(v) || 0}`));
      chip.title = `稀有度：${rarityName(v)}（可与类型筛选叠加）`;
      chip.addEventListener('click', () => {
        if (state.rarities.has(v)) state.rarities.delete(v);
        else state.rarities.add(v);
        saveView();
        renderRarityChips();
        renderTable();
      });
      refs.rarityChips.append(chip);
    }
    if (state.rarities.size > 0) {
      const clear = el('button', 'btn mini', '清除稀有度');
      clear.type = 'button';
      clear.addEventListener('click', () => {
        state.rarities.clear();
        saveView();
        renderRarityChips();
        renderTable();
      });
      refs.rarityChips.append(clear);
    }
  }

  /* ---------- 表格 ---------- */

  function renderTable() {
    const list = filtered();
    refs.count.textContent = `共 ${state.upgrades.length} 件，显示 ${list.length} 件`;
    refs.rows.textContent = '';
    if (!list.length) {
      const tr = document.createElement('tr');
      const td = document.createElement('td');
      td.colSpan = 5;
      td.append(DI7D.components.state('empty', '没有匹配的收集品', { compact: true }));
      tr.append(td);
      refs.rows.append(tr);
      updateBulkHint();
      return;
    }
    for (const item of list) refs.rows.append(itemRow(item));
    updateBulkHint();
  }

  function itemRow(item) {
    const tr = document.createElement('tr');
    tr.className = 'bal-row';
    tr.dataset.guid = item.guid;

    const checkTd = el('td', 'bal-check-cell');
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.className = 'bal-check';
    box.checked = state.selected.has(item.guid);
    tr.classList.toggle('selected', box.checked);
    box.addEventListener('change', () => {
      if (box.checked) state.selected.add(item.guid);
      else state.selected.delete(item.guid);
      tr.classList.toggle('selected', box.checked);
      updateBulkHint();
    });
    checkTd.append(box);
    tr.append(checkTd);

    const nameTd = el('td', 'coll-name');
    nameTd.append(el('b', 'coll-name-title', item.zh || item.name));
    const cat = categories().find((c) => c.key === item.group);
    const sub = el('span', 'card-sub coll-name-sub');
    // 稀有度不再写成文字挤在副标题里，改成带色小胶囊：
    // 「通用」与「传说」在扫表时是两种完全不同的东西，靠颜色比靠两个字更快认出。
    const rarityTag = el('span', 'rarity-tag');
    rarityTag.style.setProperty('--rarity-color', `var(--r${item.rarity})`);
    rarityTag.textContent = item.rarityName || rarityName(item.rarity);
    sub.append(rarityTag);
    // 类型（分类名）仍然用文字：它没有稳定的颜色维度，涂色反而会与稀有度抢注意力。
    sub.append(document.createTextNode(cat ? cat.label : item.group));
    nameTd.append(sub);
    // 只用胶囊表达稀有度，不加行首色条：同一种颜色出现两次反而抢注意力。
    tr.append(nameTd);

    // 1→2 级是常态要改的那一格；更高等级点行展开。
    const first = item.levels[1];
    tr.append(cellTd(item, 1, 'coins', first ? first.coins : null));
    tr.append(cellTd(item, 1, 'cards', first ? first.cards : null));

    const levels = Array.isArray(item.levels) ? item.levels.length : 0;
    const levelsTd = el('td', 'num');
    levelsTd.textContent = levels ? `共 ${levels} 级` : '—';
    tr.append(levelsTd);

    tr.addEventListener('click', (ev) => {
      if (ev.target.tagName === 'INPUT') return;
      toggleDetail(tr, item);
    });
    return tr;
  }

  // cellTd 统一处理「没有该维度」的情况：显示占位而不是禁用置灰的输入框。
  function cellTd(item, level, field, value) {
    const td = el('td', 'num');
    const input = cellInput(item, level, field, value);
    if (input) td.append(input);
    else td.textContent = '—';
    return td;
  }

  // cellInput 是「一格数字」的唯一实现：主表与展开行共用，脏值键完全一致。
  // 返回 null 表示这一级没有该维度（前端显示占位，不摆一个禁用输入框）。
  function cellInput(item, level, field, value) {
    if (value === null || value === undefined) return null;
    const key = cellKey(item.guid, level, field);
    const pending = form.get(key);
    const input = document.createElement('input');
    input.type = 'number';
    input.min = '0';
    input.step = '1';
    input.className = 'cell-input';
    input.value = String(pending ? pending.value : value);
    input.dataset.dirtyKey = key;
    if (pending) input.classList.add('dirty');
    input.addEventListener('input', () => {
      const n = applyInteger(input.value);
      if (n === null) return;
      if (n === value) {
        form.delete(key);
        input.classList.remove('dirty');
      } else {
        form.set(key, { guid: item.guid, level, field, value: n });
        input.classList.add('dirty');
      }
    });
    return input;
  }

  function toggleDetail(tr, item) {
    const next = tr.nextElementSibling;
    if (next && next.classList.contains('bal-detail')) {
      next.remove();
      return;
    }
    const detail = document.createElement('tr');
    detail.className = 'bal-detail';
    const td = document.createElement('td');
    td.colSpan = 5;
    const wrap = el('div', 'bal-levels');
    item.levels.forEach((level, index) => {
      // 0 级是初始状态（1 张卡、0 金币），没有可编辑意义。
      if (index === 0) return;
      const label = el('label');
      label.append(el('span', null, `${index} 级`));
      const cards = cellInput(item, index, 'cards', level.cards);
      const coins = cellInput(item, index, 'coins', level.coins);
      if (cards) label.append(cards);
      label.append(el('span', 'muted', '卡'));
      if (coins) label.append(coins);
      label.append(el('span', 'muted', '币'));
      wrap.append(label);
    });
    td.append(wrap);
    detail.append(td);
    tr.after(detail);
  }

  /* ---------- 批量 ---------- */

  function bulkTargets() {
    const visible = new Set(filtered().map((it) => it.guid));
    return state.upgrades.filter((it) => visible.has(it.guid) && state.selected.has(it.guid));
  }

  function bulkInt(input) {
    const raw = input.value.trim();
    if (raw === '') return null;
    const n = Number(raw);
    if (!Number.isInteger(n) || n < 0) return null;
    return n;
  }

  function bulkCells(items, level, field, value) {
    const cells = [];
    for (const it of items) {
      const levels = Array.isArray(it.levels) ? it.levels : [];
      if (level >= levels.length) continue;
      const pending = form.get(cellKey(it.guid, level, field));
      const now = pending ? pending.value : levels[level][field];
      if (value === now) continue;
      cells.push({ guid: it.guid, level, field, value });
    }
    return cells;
  }

  function updateBulkHint() {
    const items = bulkTargets();
    const level = bulkInt(refs.bulkLevel);
    const coins = bulkInt(refs.bulkCoins);
    const cards = bulkInt(refs.bulkCards);
    const parts = [`显示 ${filtered().length} 件`, `已勾选 ${state.selected.size} 件`];
    let n = 0;
    if (level !== null) {
      if (coins !== null) n += bulkCells(items, level, 'coins', coins).length;
      if (cards !== null) n += bulkCells(items, level, 'cards', cards).length;
    }
    if (n) parts.push(`${n} 格待改`);
    refs.bulkHint.textContent = parts.join(' · ');
    refs.bulkApply.disabled = n === 0;
  }

  async function applyBulk() {
    const level = bulkInt(refs.bulkLevel);
    const coins = bulkInt(refs.bulkCoins);
    const cards = bulkInt(refs.bulkCards);
    if (level === null || level < 1) {
      DI7D.toast('等级要从 1 起', 'err');
      return;
    }
    if (coins === null && cards === null) {
      DI7D.toast('金币与卡数至少填一个', 'err');
      return;
    }
    const items = bulkTargets();
    if (!items.length) {
      DI7D.toast('先勾选要改的收集品', 'err');
      return;
    }
    const coinsCells = coins === null ? [] : bulkCells(items, level, 'coins', coins);
    const cardsCells = cards === null ? [] : bulkCells(items, level, 'cards', cards);
    const total = coinsCells.length + cardsCells.length;
    if (!total) {
      DI7D.toast('没有可改的格子', 'err');
      return;
    }
    const ok = await DI7D.confirm({
      title: '批量调整升级消耗',
      body: `将把已勾选的 ${items.length} 件收集品的「${level} 级」设为`
        + `${coins === null ? '' : ` 金币 ${coins}`}${cards === null ? '' : ` 卡数 ${cards}`}，共 ${total} 格。`
        + '没有该等级的会跳过；保存时自动备份旧数据。',
      confirmText: '应用',
    });
    if (!ok) return;
    for (const cell of coinsCells.concat(cardsCells)) {
      form.set(cellKey(cell.guid, cell.level, cell.field), cell);
    }
    renderTable();
    DI7D.toast(`已标记 ${total} 处改动，点「保存改动」写入`, 'ok');
  }

  /* ---------- 保存 ---------- */

  // 一次 upgradeBulk 写完：逐格 PUT 会有几百次往返，中途失败还会留下半截改动。
  // coins 与 cards 是两个独立维度，只传改过的那一个——多传一个 0 会把另一维度写成 0。
  async function flushDirty() {
    const byCell = new Map();
    const keys = [];
    form.each((key, patch) => {
      const cellKeyStr = `${patch.guid}|${patch.level}`;
      if (!byCell.has(cellKeyStr)) byCell.set(cellKeyStr, { guid: patch.guid, level: patch.level });
      byCell.get(cellKeyStr)[patch.field] = patch.value;
      keys.push(key);
    });
    const cells = Array.from(byCell.values());
    let failure = null;
    if (cells.length) {
      try {
        await DI7D.api('PUT', API_BALANCE, { kind: 'upgradeBulk', cells });
        for (const key of keys) form.delete(key);
      } catch (e) {
        failure = e;
      }
    }
    refs.rows.querySelectorAll('[data-dirty-key]').forEach((node) => {
      node.classList.toggle('dirty', form.has(node.dataset.dirtyKey));
    });
    if (failure) throw failure;
  }

  async function load() {
    if (state.loading) return;
    state.loading = true;
    setStatus('加载中…', 'off');
    try {
      const data = (await DI7D.api('GET', API_BALANCE)) || {};
      state.upgrades = (data.upgrades || []).map((it) => ({
        guid: it.guid, name: it.name, zh: it.zh, rarity: it.rarity, type: it.type,
        levels: it.levels || [], group: '', autoKey: '', autoName: '',
      }));
      form.clear();
      state.selected.clear();
      await loadSources();
      setStatus(`${state.upgrades.length} 件收集品 · ${categories().length} 个分类`, 'on');
    } catch (e) {
      setStatus(`读取失败：${e.message}`, 'bad');
      DI7D.toast(e.message, 'err');
    } finally {
      state.loading = false;
    }
  }

  async function save() {
    const count = form.count();
    if (!count || state.loading) return;
    const ok = await DI7D.confirm({
      title: '保存升级消耗',
      body: `将保存 ${count} 处数值。保存前会自动留一份旧数据，改完需重启服务端才生效。`,
      confirmText: '写入',
    });
    if (!ok) return;
    try {
      await flushDirty();
      DI7D.toast('已写入，重启服务端后生效', 'ok');
    } catch (e) {
      DI7D.toast(`写入失败：${e.message}`, 'err');
      return;
    }
    await load();
  }

  DI7D.page({
    id: 'collectibles-config',
    title: '收集品',
    type: 'config',
    group: '物品',
    icon: '◈',
    desc: '按自定义分类筛选收集品，批量调整它们的升级金币与卡数，改完需重启服务端',
    order: 10,

    async mount({ body, actions }) {
      form = DI7D.form.create('collectibles-config');
      const view = loadView();
      state = {
        upgrades: [],
        categories: [],
        activeCategory: view.active || '',
        query: view.query || '',
        // 稀有度多选：只收 0~3 的整数，坏数据（旧版本存的字符串、越界值）直接丢弃。
        rarities: new Set((Array.isArray(view.rarities) ? view.rarities : [])
          .map((v) => Number(v))
          .filter((v) => Number.isInteger(v) && v >= 0 && v <= 3)),
        selected: new Set(),
        loading: false,
        writing: false,
      };
      refs = { body };

      const toolbar = el('div', 'toolbar');
      const statusLine = el('span', 'status-line');
      refs.statusDot = el('span', 'dot off');
      refs.statusText = el('span', null, '加载中…');
      statusLine.append(refs.statusDot, refs.statusText);
      toolbar.append(statusLine, el('span', 'spacer'));
      body.append(toolbar);

      syncBar = DI7D.components.gamedataSync.mount(body, {
        onStatus: (text, tone) => setStatus(text, tone),
        saveDirty: flushDirty,
        dirtyHint: () => (form.count() ? `${form.count()} 处升级消耗` : ''),
        onDone: load,
      });

      const card = el('div', 'card');
      const head = el('div', 'card-head');
      head.append(el('h2', null, '收集品分类与升级消耗'));
      refs.count = el('span', 'card-sub');
      head.append(refs.count, el('span', 'spacer'));
      card.append(head);

      const searchRow = el('div', 'toolbar');
      refs.search = document.createElement('input');
      refs.search.className = 'input';
      refs.search.type = 'search';
      refs.search.placeholder = '搜索收集品名';
      refs.search.value = state.query;
      refs.search.addEventListener('input', () => {
        state.query = refs.search.value;
        saveView();
        renderTable();
      });
      searchRow.append(refs.search, el('span', 'spacer'));
      card.append(searchRow);

      // 两行筛选：第一行是类型（自定义分类 + 维护入口），第二行是稀有度。
      // 分两行而不是挤一行，是因为两个维度都要带计数，一行放不下会折行成随机换行。
      const catRow = el('div', 'classify-tools');
      refs.cats = el('div', 'chips');
      refs.catTools = el('div', 'chips');
      catRow.append(refs.cats, el('span', 'spacer'), refs.catTools);
      card.append(catRow);

      const rarityRow = el('div', 'classify-tools rarity-row');
      rarityRow.append(el('span', 'bulk-title', '稀有度'));
      refs.rarityChips = el('div', 'chips');
      rarityRow.append(refs.rarityChips, el('span', 'spacer'));
      card.append(rarityRow);

      const bulk = el('div', 'bulk-bar');
      bulk.append(el('span', 'bulk-title', '批量'));
      bulk.append(el('span', 'card-sub', '只作用于「当前分类 + 当前搜索」里被勾选的收集品'));
      refs.bulkLevel = document.createElement('input');
      refs.bulkLevel.className = 'cell-input bulk-num';
      refs.bulkLevel.type = 'number';
      refs.bulkLevel.min = '1';
      refs.bulkLevel.step = '1';
      refs.bulkLevel.value = '1';
      refs.bulkCoins = document.createElement('input');
      refs.bulkCoins.className = 'cell-input bulk-num';
      refs.bulkCoins.type = 'number';
      refs.bulkCoins.min = '0';
      refs.bulkCards = document.createElement('input');
      refs.bulkCards.className = 'cell-input bulk-num';
      refs.bulkCards.type = 'number';
      refs.bulkCards.min = '0';
      const lvField = el('label', 'bulk-field');
      lvField.append(el('span', null, '等级'), refs.bulkLevel);
      const coinField = el('label', 'bulk-field');
      coinField.append(el('span', null, '金币'), refs.bulkCoins);
      const cardField = el('label', 'bulk-field');
      cardField.append(el('span', null, '卡数'), refs.bulkCards);
      refs.bulkApply = el('button', 'btn', '应用到已勾选');
      refs.bulkApply.type = 'button';
      refs.bulkApply.disabled = true;
      refs.bulkApply.addEventListener('click', applyBulk);
      refs.bulkHint = el('span', 'card-sub');
      bulk.append(lvField, coinField, cardField, refs.bulkApply, refs.bulkHint);
      card.append(bulk);

      const tableWrap = el('div', 'table-wrap sticky-head');
      const tbl = el('table', 'tbl edit-tbl');
      tbl.innerHTML = '<thead><tr>'
        + '<th class="bal-check-cell"><input class="bal-check" type="checkbox" data-ref="checkAll" title="全选当前筛选结果"></th>'
        + '<th>收集品</th><th class="num">1→2 级金币</th><th class="num">1→2 级卡数</th><th class="num">等级数</th>'
        + '</tr></thead>';
      refs.rows = document.createElement('tbody');
      tbl.append(refs.rows);
      tableWrap.append(tbl);
      card.append(tableWrap);
      card.append(el('p', 'hint',
        '点一行展开编辑各级的卡数与金币。分类可以自行新增、改名、改色、删除，'
        + '只影响本页筛选；收集品本身与游戏里发什么卡无关。'
        + '升级消耗会随「同步到游戏」打包进客户端资产。'));
      body.append(card);

      refs.checkAll = tbl.querySelector('[data-ref="checkAll"]');
      refs.checkAll.addEventListener('change', () => {
        const on = refs.checkAll.checked;
        for (const it of filtered()) {
          if (on) state.selected.add(it.guid);
          else state.selected.delete(it.guid);
        }
        renderTable();
      });
      refs.bulkLevel.addEventListener('input', updateBulkHint);
      refs.bulkCoins.addEventListener('input', updateBulkHint);
      refs.bulkCards.addEventListener('input', updateBulkHint);

      const reloadBtn = el('button', 'btn', '重新读取');
      reloadBtn.type = 'button';
      reloadBtn.addEventListener('click', () => load());
      actions.append(reloadBtn, form.button('保存改动', save));
    },

    async enter() {
      await load();
      await syncBar.load();
      syncBar.startPoll();
    },

    async leave() {
      syncBar.stop();
    },
  });
})();

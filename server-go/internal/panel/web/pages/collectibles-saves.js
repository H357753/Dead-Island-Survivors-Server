// 玩家存档 · 收集品页：列出玩家已解锁的收集品，可改等级、剩余卡牌与数量。
//
// 「已解锁」的判定与银行页同口径：银行里有条目、或有升级账本记录、或卡数/等级/数量非零。
// 不在卡池里的物品（箱子按实例发、次级货币不参与抽卡）不属于收集品，这里不列。
//
// 与「配置表 · 收集品」的分工：
//   配置表侧改的是 upgrade_costs.json（规则：升到第 N 级要多少卡/币）
//   存档侧改的是这一局的实际等级与剩余卡牌（结果）
// 两页共用同一套自定义分类（/api/collectibles/sources），筛选维度一致。
//
// 写入走 PUT /api/bank：服务端会做「游戏口径 → 存储口径」的换算
// （等级取账本较大值、卡数扣掉已花的 spentCards），本地直接改数字会和存档不一致。
'use strict';

(() => {
  const API_ITEMS = '/api/items?include=noise';
  const API_SOURCES = '/api/collectibles/sources';
  const API_BANK = '/api/bank';
  const VIEW_KEY = 'di7d.collectibles-saves.view';

  // ITEM_CAPS 与银行页同源：哪一类有「数量」、哪一类有「等级/卡数」。
  // 写在这里是因为这一页只列可升级物品，四类全部是 {stack:见下, upgrade:true}。
  const CAPS = {
    武器: { stack: false },
    陷阱与设施: { stack: false },
    英雄: { stack: false },
    消耗品: { stack: true },
    船部件: { stack: false },
  };

  // 稀有度四档，下标即升级表的 rarity（0 通用 … 3 传说）。
  // 用词跟游戏本地化表 RarityType_*（通用/稀有/史诗/传说），不写「普通/传奇」：
  // 名字只在这里写一份，胶囊、筛选项、图例都用它。
  const RARITY_NAMES = ['通用', '稀有', '史诗', '传说'];
  let state = null;
  let refs = null;

  // 单元格 key 是 `c|<guid>|<field>`。生成与解析必须成对使用，
  // 否则会再次出现「首段标记被当成 guid」的错位（见 flushPending 的注释）。
  const cellKey = (guid, field) => `c|${guid}|${field}`;
  const parseCellKey = (key) => {
    const parts = String(key).split('|');
    if (parts.length < 3) return null;
    return { guid: parts[1], field: parts[2] };
  };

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

  // 只读判定：有数量维度才给数量输入框；武器这类唯一实例没有数量概念（存档里恒为 0）。
  function capsOf(it) { return CAPS[it.kind] || { stack: true }; }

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
        ownedOnly: state.ownedOnly,
        // Set 存成数组；读取时再过滤成合法值，坏数据不至于让页面崩。
        rarities: Array.from(state.rarities),
      }));
    } catch (e) { /* 无存储权限时只是不记忆 */ }
  }

  // 稀有度名表定义在文件顶部（RARITY_NAMES），这里只取一个安全访问器：
  // 越界值返回「稀有度 N」，不编造一个看起来像真名的译名。
  const rarityName = (v) => RARITY_NAMES[v] || `稀有度 ${v}`;

  function isUnlocked(it) {
    return it.cards > 0 || it.level > 0 || it.amount > 0 || it.ledgerLevel > 0;
  }

  // 筛选是「分类 × 稀有度 × 搜索 × 只看已解锁」四维叠加，
  // 与配置表页的收集品筛选同口径：维度之间是「与」，稀有度自身可多选。
  function filtered() {
    const q = state.query.trim().toLowerCase();
    return state.items.filter((it) => {
      if (state.ownedOnly && !isUnlocked(it)) return false;
      if (state.activeCategory && it.group !== state.activeCategory) return false;
      if (state.rarities.size > 0 && !state.rarities.has(it.rarity)) return false;
      if (!q) return true;
      const name = (it.zh || it.name || '').toLowerCase();
      return name.includes(q) || String(it.name || '').toLowerCase().includes(q);
    });
  }

  /* ---------- 渲染 ---------- */

  function renderCategories() {
    refs.cats.textContent = '';
    const counts = new Map();
    for (const it of state.items) {
      if (state.ownedOnly && !isUnlocked(it)) continue;
      counts.set(it.group, (counts.get(it.group) || 0) + 1);
    }
    const all = el('button', 'chip' + (state.activeCategory ? '' : ' active'));
    all.type = 'button';
    all.textContent = `全部 ${Array.from(counts.values()).reduce((a, b) => a + b, 0)}`;
    all.addEventListener('click', () => {
      state.activeCategory = '';
      saveView();
      renderCategories();
      renderTable();
    });
    refs.cats.append(all);
    for (const cat of state.categories) {
      const n = counts.get(cat.key) || 0;
      // 没有已解锁收集品的分类不铺出来：这一页只关心「我现在有什么」。
      if (state.ownedOnly && n === 0) continue;
      const chip = el('button', 'chip' + (state.activeCategory === cat.key ? ' active' : ''));
      chip.type = 'button';
      const dot = el('span', 'cat-dot');
      dot.style.setProperty('--dot-color', cat.color || '#9e9e9e');
      chip.append(dot, document.createTextNode(`${cat.label} ${n}`));
      chip.addEventListener('click', () => {
        state.activeCategory = state.activeCategory === cat.key ? '' : cat.key;
        saveView();
        renderCategories();
        renderTable();
      });
      refs.cats.append(chip);
    }
  }

  // 稀有度筛选与分类筛选并排：两个维度是「与」关系，稀有度自身可多选
  // （「把通用和稀有一起看」是常见需求，单选做不到）。
  // 每档带 --r0~--r3 色点，与配置表页的收集品筛选同源，扫一眼就知道在筛哪档。
  // 计数跟随「只看已解锁」口径，与上方分类 chip 保持一致——否则同一个页面里
  // 分类写已解锁数、稀有度写全集数，两个数字对不上会让人以为筛错了。
  function renderRarities() {
    if (!refs.rarities) return;
    refs.rarities.textContent = '';
    const counts = new Map();
    for (const it of state.items) {
      if (state.ownedOnly && !isUnlocked(it)) continue;
      counts.set(it.rarity, (counts.get(it.rarity) || 0) + 1);
    }
    for (const v of [0, 1, 2, 3]) {
      const on = state.rarities.has(v);
      const n = counts.get(v) || 0;
      // 没有该档的收集品时不铺：与分类 chip 的「0 件不显示」同一原则。
      if (state.ownedOnly && n === 0) continue;
      const chip = el('button', 'chip rarity-chip' + (on ? ' active' : ''));
      chip.type = 'button';
      chip.dataset.rarity = String(v);
      const dot = el('span', 'rarity-dot');
      dot.style.setProperty('--rarity-color', `var(--r${v})`);
      chip.append(dot, document.createTextNode(`${rarityName(v)} ${n}`));
      chip.title = `稀有度：${rarityName(v)}（可与分类筛选叠加）`;
      chip.addEventListener('click', () => {
        if (state.rarities.has(v)) state.rarities.delete(v);
        else state.rarities.add(v);
        saveView();
        renderRarities();
        renderTable();
      });
      refs.rarities.append(chip);
    }
    if (state.rarities.size > 0) {
      const clear = el('button', 'btn mini', '清除稀有度');
      clear.type = 'button';
      clear.addEventListener('click', () => {
        state.rarities.clear();
        saveView();
        renderRarities();
        renderTable();
      });
      refs.rarities.append(clear);
    }
  }

  function renderTable() {
    const list = filtered();
    refs.count.textContent = `已解锁 ${state.items.filter(isUnlocked).length} 件 / 共 ${state.items.length} 件，显示 ${list.length} 件`;
    refs.rows.textContent = '';
    if (!list.length) {
      const tr = document.createElement('tr');
      const td = document.createElement('td');
      td.colSpan = 5;
      td.append(DI7D.components.state('empty',
        state.ownedOnly ? '还没有解锁收集品，勾掉「只看已解锁」可以看到全集。' : '没有匹配的收集品',
        { compact: true }));
      tr.append(td);
      refs.rows.append(tr);
      return;
    }
    for (const it of list) refs.rows.append(itemRow(it));
  }

  function itemRow(it) {
    const tr = document.createElement('tr');
    tr.dataset.guid = it.guid;

    const nameTd = el('td', 'coll-name');
    nameTd.append(el('b', 'coll-name-title', it.zh || it.name));
    const cat = state.categories.find((c) => c.key === it.group);
    const sub = el('span', 'card-sub coll-name-sub');
    // 副标题的构成与顺序跟配置表页保持一致：稀有度胶囊在前、分类名在后。
    // 两页是同一份数据的两个视角，副标题长得不一样会让人以为是两种字段。
    if (RARITY_NAMES[it.rarity]) {
      const rarityTag = el('span', 'rarity-tag');
      rarityTag.style.setProperty('--rarity-color', `var(--r${it.rarity})`);
      rarityTag.textContent = RARITY_NAMES[it.rarity];
      sub.append(rarityTag);
    }
    // 分类名用文字：它没有稳定的颜色维度，涂色反而会与稀有度抢注意力。
    sub.append(document.createTextNode(cat ? cat.label : it.group || ''));
    nameTd.append(sub);
    // 只用胶囊表达稀有度，不加行首色条：一行里同时有胶囊与色条时，
    // 同一种颜色出现两次反而抢注意力，胶囊上的字还更直接。
    tr.append(nameTd);

    tr.append(numTd(it, 'level', it.level, { min: 0 }));
    tr.append(numTd(it, 'cards', it.cards, { min: 0 }));

    // 武器/英雄/陷阱/船部件是唯一实例，没有数量维度：显示占位而不是禁用输入框。
    // 占位符带 dash 类补齐右内边距，才能与上下行的输入框数字对齐在同一条右缘上。
    const caps = capsOf(it);
    if (caps.stack) tr.append(numTd(it, 'amount', it.amount, { min: 0 }));
    else tr.append(el('td', 'num dash', '—'));

    const ledgerTd = el('td', 'num');
    // 升级账本解释收进悬停提示：正脸只需要「还剩几张」，花掉多少是排查时才看的。
    ledgerTd.textContent = it.spentCards ? `已花 ${it.spentCards} 张` : '—';
    // 这一列没有输入框，整列都是纯文本，"—" 与文字右对齐即可，不需要 dash 补偿。
    if (it.spentCards || it.spentCoins) {
      ledgerTd.title = `账本：等级 ${it.ledgerLevel} · 已花卡 ${it.spentCards} · 已花金币 ${it.spentCoins}`;
    }
    tr.append(ledgerTd);
    return tr;
  }

  function numTd(it, field, value, opts) {
    const o = opts || {};
    const td = el('td', 'num');
    const key = cellKey(it.guid, field);
    const pending = state.pending.get(key);
    const input = document.createElement('input');
    input.type = 'number';
    input.min = String(o.min != null ? o.min : 0);
    input.step = '1';
    input.className = 'cell-input';
    input.value = String(pending != null ? pending : value);
    input.dataset.dirtyKey = key;
    if (pending != null) input.classList.add('dirty');
    input.addEventListener('change', () => {
      const n = Number(input.value);
      if (!Number.isInteger(n) || n < 0) {
        input.value = String(value);
        return;
      }
      if (n === value) {
        state.pending.delete(key);
        input.classList.remove('dirty');
        syncDirty();
        return;
      }
      // 只标脏、不写盘：本页的保存入口是右上角「写入改动」。
      // 曾经在这里直接调 writeField 做「失焦即写」，与按钮并存后产生冲突——
      // 改一个格子就已经落盘，再点「写入改动」又把别的残留项重写一遍，
      // 用户既分不清哪次生效了，也没法在提交前撤销。
      state.pending.set(key, n);
      input.classList.add('dirty');
      syncDirty();
    });
    td.append(input);
    return td;
  }

  function syncDirty() {
    // 文案要如实说明「还没保存」：本页不会自己写盘，必须点「写入改动」。
    refs.dirty.textContent = state.pending.size
      ? `${state.pending.size} 项待写入 · 点「写入改动」保存`
      : '没有待写入的改动';
  }

  /* ---------- 写入 ---------- */

  // 本页只有一条写盘路径：右上角「写入改动」→ flushPending。
  // 不再提供「改一格就写一次」的旁路：两套保存机制并存时，
  // 用户无法判断某次修改到底生效了没有，也没法在提交前反悔。

  // 提交按钮把所有脏格子一次写完。
  async function flushPending() {
    if (!state.pending.size) return true;
    const entries = Array.from(state.pending.entries());
    let failed = null;
    let written = 0;
    for (const [key, value] of entries) {
      // key 形如 `c|<guid>|<field>`：首段是 cellKey 的类型标记，不能当 guid。
      // 以前这里写成 `[guid, field] = key.split('|')`，只取前两段，
      // 于是 guid 变成字面量 "c"、field 变成真正的 guid，下面的 find 永远落空，
      // 所有改动被静默丢弃且函数仍返回 true——表现就是「改了没反应、还不报错」。
      const cell = parseCellKey(key);
      if (!cell) {
        state.pending.delete(key);
        continue;
      }
      const it = state.items.find((x) => x.guid === cell.guid);
      if (!it) { state.pending.delete(key); continue; }
      try {
        await DI7D.api('PUT', API_BANK, { guid: cell.guid, [cell.field]: value });
        state.pending.delete(key);
        written += 1;
      } catch (e) {
        // 先把已经写成功的状态刷回来，再报错：中途失败时界面若停在本地脏值上，
        // 会比「一部分没写进去」更误导人。
        failed = e;
        break;
      }
    }
    if (failed) {
      DI7D.toast(`写入失败：${failed.message}`, 'err');
      await load();
      return false;
    }
    DI7D.toast(`已写入 ${written} 项`, 'ok');
    await load();
    return true;
  }

  /* ---------- 取数 ---------- */

  async function loadSources() {
    const data = (await DI7D.api('GET', API_SOURCES)) || {};
    state.categories = data.categories || [];
    const byId = new Map();
    for (const it of data.items || []) byId.set(it.guid, it);
    for (const it of state.items) {
      const src = byId.get(it.guid);
      if (src) it.group = src.group;
      else it.group = '';
    }
    // 收集品之外的物品（货币、箱子、已废弃条目）不属于这一页。
    state.items = state.items.filter((it) => byId.has(it.guid));
  }

  async function load() {
    if (state.loading) return;
    state.loading = true;
    setStatus('加载中…', 'off');
    try {
      const data = (await DI7D.api('GET', API_ITEMS)) || {};
      state.items = (data.items || [])
        .filter((it) => !it.deprecated)
        .map((it) => ({
          guid: it.guid, name: it.name, zh: it.zh, kind: it.kind, rarity: it.rarity,
          amount: it.amount, cards: it.cards, level: it.level,
          ledgerLevel: it.ledgerLevel || 0, spentCards: it.spentCards || 0, spentCoins: it.spentCoins || 0,
          group: '物品',
        }));
      state.pending.clear();
      await loadSources();
      renderCategories();
      renderRarities();
      renderTable();
      syncDirty();
      setStatus(`${state.items.length} 件收集品 · ${state.categories.length} 个分类`, 'on');
    } catch (e) {
      setStatus(`读取失败：${e.message}`, 'bad');
      DI7D.toast(e.message, 'err');
    } finally {
      state.loading = false;
    }
  }

  DI7D.page({
    id: 'collectibles-saves',
    title: '收集品',
    type: 'saves',
    group: '物品',
    icon: '◈',
    desc: '玩家已解锁的收集品：等级、剩余卡牌与数量，改完点「写入改动」保存',
    order: 10,

    async mount({ body, actions }) {
      const view = loadView();
      // 稀有度存成数组，读回时只收 0~3 的整数：旧版本存过字符串或越界值时不至于把页面筛成空。
      const savedRarities = Array.isArray(view.rarities) ? view.rarities : [];
      state = {
        items: [],
        categories: [],
        pending: new Map(),
        activeCategory: view.active || '',
        query: view.query || '',
        rarities: new Set(savedRarities.map(Number).filter((v) => Number.isInteger(v) && v >= 0 && v <= 3)),
        // 默认只看已解锁：全集 71 件里常态只有十几件持有，先铺满未解锁的是噪音。
        ownedOnly: view.ownedOnly !== false,
        loading: false,
      };
      refs = { body };

      const toolbar = el('div', 'toolbar');
      const statusLine = el('span', 'status-line');
      refs.statusDot = el('span', 'dot off');
      refs.statusText = el('span', null, '加载中…');
      statusLine.append(refs.statusDot, refs.statusText);
      toolbar.append(statusLine, el('span', 'spacer'));
      refs.dirty = el('span', 'card-sub', '');
      toolbar.append(refs.dirty);
      body.append(toolbar);

      const card = el('div', 'card');
      const head = el('div', 'card-head');
      head.append(el('h2', null, '收集品'));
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
      refs.ownedOnly = document.createElement('label');
      refs.ownedOnly.className = 'bulk-field';
      const ownedBox = document.createElement('input');
      ownedBox.type = 'checkbox';
      ownedBox.checked = state.ownedOnly;
      ownedBox.addEventListener('change', () => {
        state.ownedOnly = ownedBox.checked;
        saveView();
        renderCategories();
        // 稀有度 chip 的计数也跟着「只看已解锁」变化，否则两行 chip 的数会打架。
        renderRarities();
        renderTable();
      });
      refs.ownedOnly.append(ownedBox, document.createTextNode('只看已解锁'));
      searchRow.append(refs.search, refs.ownedOnly, el('span', 'spacer'));
      card.append(searchRow);

      const catRow = el('div', 'classify-tools');
      refs.cats = el('div', 'chips');
      catRow.append(refs.cats);
      card.append(catRow);

      // 第二行筛选是稀有度：与分类是「与」关系，可多选，与配置表页的收集品筛选同口径。
      const rarityRow = el('div', 'classify-tools rarity-row');
      rarityRow.append(el('span', 'bulk-title', '稀有度'));
      refs.rarities = el('div', 'chips');
      rarityRow.append(refs.rarities, el('span', 'spacer'));
      card.append(rarityRow);

      const tableWrap = el('div', 'table-wrap sticky-head');
      const tbl = el('table', 'tbl edit-tbl');
      tbl.innerHTML = '<thead><tr>'
        + '<th>收集品</th><th class="num">等级</th><th class="num">剩余卡牌</th>'
        + '<th class="num">数量</th><th class="num">升级账本</th>'
        + '</tr></thead>';
      refs.rows = document.createElement('tbody');
      tbl.append(refs.rows);
      tableWrap.append(tbl);
      card.append(tableWrap);
      card.append(el('p', 'hint',
        '等级与卡数是游戏里的实际值：改等级会按升级花费表重算已经用掉的卡，改卡数只改剩余量。'
        + '武器、英雄、陷阱与船部件是唯一实例，没有数量；消耗品才有。改完点「写入改动」保存，客户端下次轮询就能看到。'));
      body.append(card);

      const reloadBtn = el('button', 'btn', '重新读取');
      reloadBtn.type = 'button';
      reloadBtn.addEventListener('click', () => {
        // 有未写入的改动时必须问一句：重读会用服务端值覆盖表格，
        // 那些改了没提交的数字会直接消失，而用户看不出是"被刷掉了"还是"没改上"。
        if (state.pending.size > 0
          && !window.confirm(`还有 ${state.pending.size} 项改动没有写入，重新读取会丢弃它们。要继续吗？`)) {
          return;
        }
        state.pending.clear();
        syncDirty();
        load();
      });
      actions.append(reloadBtn);
      const saveBtn = el('button', 'btn primary', '写入改动');
      saveBtn.type = 'button';
      saveBtn.addEventListener('click', async () => {
        if (!state.pending.size) {
          DI7D.toast('没有待写入的改动', 'ok');
          return;
        }
        await flushPending();
      });
      actions.append(saveBtn);
    },

    async enter() {
      await load();
    },

    // 切走页面时如果还有没写入的改动，问一句再走：
    // 这些格子只活在内存里，离开就没了，而用户以为「改了就记下了」。
    leave() {
      if (!state || !state.pending.size) return true;
      return window.confirm(
        `还有 ${state.pending.size} 项改动没有写入，离开后会丢失。要继续吗？`);
    },
  });
})();

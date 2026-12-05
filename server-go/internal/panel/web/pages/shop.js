// 商店页：商品表、卡牌单张价、分类筛选与上架三态，改动写回 server/shop_data.json。

'use strict';

// 筛选键同时是过滤条件与展示名：offers 按 pack 判定，其余按 catName 精确匹配。
// 默认「全部」：活动礼包（offers）的 enabled 字段原版全为 false，用「已启用」
// 当默认会把整个活动礼包分组隐藏，用户会以为商店没有活动礼包。
const SHOP_FILTERS = [
  { key: 'all', label: '全部' },
  { key: 'enabled', label: '已启用' },
  { key: 'offers', label: '活动礼包' },
  { key: '卡牌', label: '卡牌' },
  { key: '手提箱', label: '手提箱' },
  { key: '货币', label: '货币' },
];

// 特价包走 pack 维度、其余走 catName，两个维度混排时用固定顺序避免分组位置跳。
// 活动礼包排最前：它是运营重点，不能藏在滚动列表底部。
const SHOP_CAT_ORDER = ['活动礼包', '货币', '手提箱', '卡牌'];

// 视图偏好（筛选、隐藏开关、分组折叠）存本地，刷新页面不重置。
const SHOP_VIEW_KEY = 'di7d.shop.view';

const SHOP_HTML = `
  <div class="toolbar">
    <div class="chips" data-role="filters"></div>
    <div class="chips" data-role="views">
      <button class="chip" type="button" data-view="hideCards" title="隐藏卡牌类商品：卡牌价格由上方「卡牌单价」统一控制，上架列对它们不适用">隐藏卡牌商品</button>
      <button class="chip" type="button" data-view="hideNA" title="隐藏上架列显示「不适用」的非定向礼包">隐藏不适用商品</button>
    </div>
    <span class="spacer"></span>
    <span class="status-line" data-role="status">加载中…</span>
  </div>
  <div class="card">
    <div class="card-head">
      <h2>卡牌单价</h2>
      <span class="spacer"></span>
      <span class="card-sub">按稀有度单张计价，购买时再乘发放张数</span>
    </div>
    <div class="card-body">
      <div class="table-wrap sticky-head">
        <table class="tbl edit-tbl card-price-tbl">
          <thead><tr><th class="col-w-46">稀有度</th><th class="num col-w-24">单张价</th><th class="col-w-30">货币</th></tr></thead>
          <tbody data-role="card-rows"></tbody>
        </table>
      </div>
    </div>
  </div>
  <div class="card">
    <div class="card-head">
      <h2>商品</h2>
      <span class="card-sub">按分类分组、可折叠；只有读 priceGems 的商品能在这里改价</span>
      <span class="spacer"></span>
      <span class="card-sub" data-role="count"></span>
    </div>
    <div class="card-body">
      <div class="empty compact hide" data-role="empty">没有匹配的商品</div>
      <div data-role="groups"></div>
      <p class="hint">扣费口径：卡牌＝单张价×张数，单箱＝当前岛箱子档位价（到箱子页改），其余按 <span class="mono">priceGems</span> 计算，只有这一类能在这里改价。定向礼包的上架状态由「启用 / 活动 / 可见」三个开关共同决定，三者同时开启服务端才会下发。</p>
      <p class="hint risk-text">改动保存前会自动留一份旧数据。商店数据在服务端启动时载入，改完需要重启服务端才生效。</p>
    </div>
  </div>
`;

const shopState = {
  data: null,
  filter: 'all',
  // 视图开关：卡牌商品（上架不适用）与所有「不适用」商品可按需隐藏。
  hideCards: false,
  hideNA: false,
  // 折叠状态跨筛选与重建保留，否则每次改价都会把用户收起的组重新展开。
  collapsed: new Set(),
};

// 读取本地视图偏好；存储不可用或数据损坏时保持默认视图。
const shopLoadView = () => {
  try {
    const raw = window.localStorage.getItem(SHOP_VIEW_KEY);
    if (!raw) return;
    const v = JSON.parse(raw);
    if (v && SHOP_FILTERS.some((f) => f.key === v.filter)) shopState.filter = v.filter;
    shopState.hideCards = !!v.hideCards;
    shopState.hideNA = !!v.hideNA;
    if (Array.isArray(v.collapsed)) shopState.collapsed = new Set(v.collapsed.map(String));
  } catch (e) {
    // 视图偏好只是便利功能，读不到就用默认视图。
  }
};

const shopSaveView = () => {
  try {
    window.localStorage.setItem(SHOP_VIEW_KEY, JSON.stringify({
      filter: shopState.filter,
      hideCards: shopState.hideCards,
      hideNA: shopState.hideNA,
      collapsed: [...shopState.collapsed],
    }));
  } catch (e) {
    // 留空：无存储权限时不影响页面功能。
  }
};

const shopUi = {
  status: null,
  filters: null,
  views: null,
  count: null,
  empty: null,
  groups: null,
  cardRows: null,
  reload: null,
};

let shopForm = null;

let shopBusy = false;

const shopSetStatus = (text) => {
  if (shopUi.status) shopUi.status.textContent = text;
};

// 保存与加载期间只锁页内入口，页头保存按钮由框架的 form 维护，不在这里改。
const shopSetBusy = (busy) => {
  shopBusy = busy;
  if (shopUi.reload) shopUi.reload.disabled = busy;
};

const shopCardKey = (rarity) => `card|${rarity}`;

const shopRowKey = (guid, field) => `${guid}|${field}`;

// 脏值只存在 form 里：改回原值时用 delete 撤销，切页确认与顶栏计数都跟着框架走。
const shopMarkDirty = (key, patch, node) => {
  if (!shopForm) return;
  if (patch) {
    shopForm.set(key, patch);
    if (node) node.classList.add('dirty');
  } else {
    shopForm.delete(key);
    if (node) node.classList.remove('dirty');
  }
};

// 卡牌可能扣金币，其余商品恒扣宝石，单位得跟着价格来源走。
const shopCurrency = (row) => {
  if (row.priceSource !== 'cards') return '宝石';
  const prices = (shopState.data && shopState.data.cardPrices) || [];
  const hit = prices.find((x) => x.rarity === row.cardRarity);
  return hit ? hit.currencyName : '宝石';
};

// 箱子与卡牌只报类型：名称列已经写明是哪一档、哪一张，重复罗列会把这一列撑爆。
const shopGrantsText = (grants) => {
  if (!grants || !grants.length) return '-';
  return grants.map((g) => {
    if (g.kind === 'box') return `箱子 ×${g.amount}`;
    if (g.kind === 'card') return '卡牌 ×1';
    return g.amount > 1 ? `${g.label} ×${g.amount}` : g.label;
  }).join('、');
};

// 卡牌商品的 title 为空、配置名只有英文，退到发货清单里的中文名才有可读性。
const shopName = (row) => {
  if (row.title) return row.title;
  const g = (row.grants || [])[0];
  if (g && g.label && g.label !== g.guid) return g.label;
  return row.name;
};

const shopFilterRows = (rows) => rows.filter((row) => {
  if (shopState.hideCards && row.catName === '卡牌') return false;
  if (shopState.hideNA && !row.targetOffer) return false;
  if (shopState.filter === 'all') return true;
  if (shopState.filter === 'enabled') return !!row.enabled;
  if (shopState.filter === 'offers') return row.pack === 'offers';
  return row.catName === shopState.filter;
});

const shopGroupRows = (rows) => {
  const groups = new Map();
  for (const row of rows) {
    const cat = row.pack === 'offers' ? '活动礼包' : (row.catName || '其他');
    if (!groups.has(cat)) groups.set(cat, []);
    groups.get(cat).push(row);
  }
  const cats = [...groups.keys()].sort((a, b) => {
    const ia = SHOP_CAT_ORDER.indexOf(a);
    const ib = SHOP_CAT_ORDER.indexOf(b);
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib);
  });
  return cats.map((cat) => ({ cat, rows: groups.get(cat) }));
};

const shopRenderCardPrices = () => {
  const prices = (shopState.data && shopState.data.cardPrices) || [];
  shopUi.cardRows.innerHTML = prices.map((p) => {
    const pending = shopForm ? shopForm.get(shopCardKey(p.rarity)) : undefined;
    const value = pending !== undefined ? pending.value : p.price;
    const cls = pending !== undefined ? 'cell-input dirty' : 'cell-input';
    return `<tr>
      <td>${DI7D.esc(p.label)}</td>
      <td class="num"><input class="${cls}" type="number" min="0" step="1" value="${value}" data-role="card-price" data-rarity="${p.rarity}"></td>
      <td>${DI7D.esc(p.currencyName)}</td>
    </tr>`;
  }).join('');
};

const shopFlagHtml = (row, field, label, checked, enabled, hint) => {
  const pending = shopForm ? shopForm.get(shopRowKey(row.guid, field)) : undefined;
  const on = pending !== undefined ? (field === 'enabled' ? pending.value === true : pending.value !== 0) : checked;
  const dirty = pending !== undefined ? ' dirty' : '';
  const disabled = enabled ? '' : ' disabled';
  const tip = hint ? ` title="${DI7D.esc(hint)}"` : '';
  return `<label class="shop-flag${dirty}"${tip}><input type="checkbox"${on ? ' checked' : ''}${disabled} data-role="flag" data-guid="${DI7D.esc(row.guid)}" data-pack="${DI7D.esc(row.pack)}" data-field="${field}" data-base="${checked ? 1 : 0}"><span>${label}</span></label>`;
};

const shopFlagsHtml = (row) => {
  if (!row.targetOffer) {
    // 非定向礼包的三个字段服务端都不读：只留一个禁用态标签，不再铺三个勾选框。
    return '<div class="shop-flags"><span class="shop-flag off" title="不是定向礼包，服务端不读 enabled / isActive / isVisible">不适用</span></div>';
  }
  return `<div class="shop-flags">
    ${shopFlagHtml(row, 'enabled', '启用', row.enabled, row.canEnable || row.enabled, row.enableHint)}
    ${shopFlagHtml(row, 'isActive', '活动', row.isActive !== 0, true, 'isActive：礼包是否处于活动期')}
    ${shopFlagHtml(row, 'isVisible', '可见', row.isVisible !== 0, true, 'isVisible：礼包是否对客户端可见')}
  </div>`;
};

const shopPriceHtml = (row) => {
  if (!row.priceEditable) {
    // 只读价下方写服务端给的来源说明，用户才知道该去哪里改；箱子价与商品价用颜色区分。
    const shown = row.effectivePrice > 0 ? `${row.effectivePrice} ${shopCurrency(row)}` : '免费';
    const cls = row.priceSource === 'box' ? 'shop-price muted' : 'shop-price';
    return `<div class="${cls}">${DI7D.esc(shown)}</div>
      <div class="shop-sub ellipsis" title="${DI7D.esc(row.priceDetail || '')}">${DI7D.esc(row.priceDetail || '只读')}</div>`;
  }
  const pending = shopForm ? shopForm.get(shopRowKey(row.guid, 'priceGems')) : undefined;
  const value = pending !== undefined ? pending.value : row.priceGems;
  const cls = pending !== undefined ? 'cell-input dirty' : 'cell-input';
  const tip = row.priceSource === 'free' ? ' title="当前免费，填大于 0 就开始收费"' : '';
  return `<span class="price-edit"><input class="${cls}" type="number" min="0" step="1" value="${value}" data-role="price" data-guid="${DI7D.esc(row.guid)}" data-pack="${DI7D.esc(row.pack)}" data-base="${row.priceGems}"${tip}><span class="unit">宝石</span></span>`;
};

// 「已购 / 上限」合成一列：没有购买记录和限购时留空，避免满屏「—」。
const shopLimitHtml = (row) => {
  const today = row.todayUsed || 0;
  if (row.purchaseLimit > 0) {
    const extra = today > 0 ? `；今日 ${today}` : '';
    return `<span class="mono" title="累计已购 / 总限购${extra}">${row.purchased} / ${row.purchaseLimit}</span>`;
  }
  if (row.dailyPurchaseLimit > 0) {
    return `<span class="mono" title="今日已领 / 每日上限">${today} / ${row.dailyPurchaseLimit}</span>`;
  }
  if (row.purchased > 0) {
    return `<span class="mono" title="不限购，数字是累计已购">${row.purchased}</span>`;
  }
  return '';
};

const shopRowHtml = (row, nameCount) => {
  const title = shopName(row);
  const dup = nameCount[title] > 1
    ? ` <span class="muted mono">#${DI7D.esc(row.guid.slice(0, 6))}</span>`
    : '';
  const noteTitle = row.note ? ` title="${DI7D.esc(row.note)}"` : '';
  // 悬停提示只给玩家看得懂的：商品名 + 发放内容。
  // 配置名、产品 ID、GUID 是排查用的，面板不往界面上放。
  return `<tr class="shop-row">
    <td title="${DI7D.esc(`${title}\n${shopGrantsText(row.grants)}`)}">
      <div class="shop-name ellipsis">${DI7D.esc(title)}${dup}</div>
      <div class="shop-sub ellipsis"${noteTitle}>${DI7D.esc(shopGrantsText(row.grants))}</div>
    </td>
    <td class="num">${shopPriceHtml(row)}</td>
    <td class="num">${shopLimitHtml(row)}</td>
    <td>${shopFlagsHtml(row)}</td>
  </tr>`;
};

const shopGroupHtml = (group, nameCount) => {
  const collapsed = shopState.collapsed.has(group.cat);
  const cat = DI7D.esc(group.cat);
  const enabled = group.rows.filter((row) => row.enabled).length;
  const rows = group.rows.map((row) => shopRowHtml(row, nameCount)).join('');
  return `<div class="section-title">
      <span>${cat}</span>
      <span class="count">${group.rows.length} 个 · ${enabled} 启用</span>
      <span class="spacer"></span>
      <button class="btn mini" type="button" data-role="group-toggle" data-cat="${cat}">${collapsed ? '展开' : '收起'}</button>
    </div>
    <div class="table-wrap sticky-head${collapsed ? ' hide' : ''}" data-role="group-wrap">
      <table class="tbl edit-tbl shop-tbl">
        <thead><tr><th class="col-w-48">商品 / 发放内容</th><th class="num col-w-18">扣费</th><th class="num col-w-12">已购/上限</th><th class="col-w-22">上架</th></tr></thead>
        <tbody>${rows}</tbody>
      </table>
    </div>`;
};

const shopRenderRows = () => {
  const all = (shopState.data && shopState.data.rows) || [];
  const rows = shopFilterRows(all);
  // 重名后缀按完整目录算，不然筛选一变后缀就忽隐忽现，同一商品看起来像换了一条。
  const nameCount = {};
  for (const row of all) {
    const key = shopName(row);
    nameCount[key] = (nameCount[key] || 0) + 1;
  }
  const groups = shopGroupRows(rows);
  shopUi.count.textContent = `显示 ${rows.length} / ${all.length} 个`;
  shopUi.groups.innerHTML = groups.map((group) => shopGroupHtml(group, nameCount)).join('');
  shopUi.empty.classList.toggle('hide', rows.length > 0);
  shopUi.groups.classList.toggle('hide', rows.length === 0);
};

const shopRender = () => {
  if (!shopState.data) return;
  shopRenderCardPrices();
  shopRenderRows();
};

const shopOnFilterClick = (e) => {
  const btn = e.target.closest('[data-filter]');
  if (!btn) return;
  shopState.filter = btn.dataset.filter;
  for (const b of shopUi.filters.querySelectorAll('[data-filter]')) b.classList.toggle('active', b === btn);
  shopSaveView();
  shopRenderRows();
};

const shopOnViewClick = (e) => {
  const btn = e.target.closest('[data-view]');
  if (!btn) return;
  const key = btn.dataset.view;
  if (key !== 'hideCards' && key !== 'hideNA') return;
  shopState[key] = !shopState[key];
  btn.classList.toggle('active', shopState[key]);
  shopSaveView();
  shopRenderRows();
};

const shopOnGroupToggle = (e) => {
  const btn = e.target.closest('[data-role="group-toggle"]');
  if (!btn) return;
  const cat = btn.dataset.cat;
  if (shopState.collapsed.has(cat)) shopState.collapsed.delete(cat);
  else shopState.collapsed.add(cat);
  shopSaveView();
  shopRenderRows();
};

const shopOnCardInput = (e) => {
  const inp = e.target.closest('input[data-role="card-price"]');
  if (!inp) return;
  const prices = (shopState.data && shopState.data.cardPrices) || [];
  const row = prices.find((x) => x.rarity === Number(inp.dataset.rarity));
  if (!row) return;
  const n = inp.value === '' ? 0 : Number(inp.value);
  if (!Number.isInteger(n) || n < 0) return;
  const key = shopCardKey(row.rarity);
  if (n === row.price) shopMarkDirty(key, null, inp);
  else shopMarkDirty(key, { field: 'boosterCardPrice', rarity: row.rarity, value: n }, inp);
};

const shopOnPriceInput = (e) => {
  const inp = e.target.closest('input[data-role="price"]');
  if (!inp) return;
  const base = Number(inp.dataset.base);
  const n = inp.value === '' ? 0 : Number(inp.value);
  if (!Number.isInteger(n) || n < 0) return;
  const key = shopRowKey(inp.dataset.guid, 'priceGems');
  if (n === base) shopMarkDirty(key, null, inp);
  else shopMarkDirty(key, { pack: inp.dataset.pack, guid: inp.dataset.guid, field: 'priceGems', value: n }, inp);
};

const shopOnFlagChange = (e) => {
  const cb = e.target.closest('input[data-role="flag"]');
  if (!cb || cb.disabled) return;
  const field = cb.dataset.field;
  const baseline = cb.dataset.base === '1';
  // enabled 写布尔值，isActive / isVisible 在源文件里是 0/1，写成布尔会让服务端反序列化失败。
  const value = field === 'enabled' ? cb.checked : (cb.checked ? 1 : 0);
  const base = field === 'enabled' ? baseline : (baseline ? 1 : 0);
  const key = shopRowKey(cb.dataset.guid, field);
  if (value === base) shopMarkDirty(key, null, cb);
  else shopMarkDirty(key, { pack: cb.dataset.pack, guid: cb.dataset.guid, field, value }, cb);
};

const shopLoad = async () => {
  if (shopBusy) return;
  shopSetBusy(true);
  shopSetStatus('加载中…');
  try {
    const d = await DI7D.api('GET', '/api/shop');
    shopState.data = d;
    if (shopForm) shopForm.clear();
    shopRender();
    const s = d.stats || {};
    shopSetStatus(`${s.total} 个商品 · ${s.enabled} 个启用 · 按岛序 ${d.islandIndex} 计价`);
  } catch (e) {
    shopSetStatus('读取失败：' + e.message);
    DI7D.toast(e.message, 'err');
  } finally {
    shopSetBusy(false);
  }
};

const shopSave = async () => {
  if (!shopForm || shopForm.count() === 0) return;
  const patches = [];
  shopForm.each((key, patch) => {
    patches.push(patch);
  });
  const yes = await DI7D.confirm({
    title: '保存商店改动',
    body: `将保存 ${patches.length} 项商品设置。保存前会自动留一份旧数据；保存后需要重启服务端才生效。继续？`,
    confirmText: '保存',
  });
  if (!yes) return;
  if (shopBusy) return;

  shopSetBusy(true);
  let done = 0;
  try {
    // 一次只提交一个字段，与旧实现一致：中途失败时还没写的仍留在脏值里，修正后可重试。
    for (const patch of patches) {
      await DI7D.api('PUT', '/api/shop', patch);
      done += 1;
    }
  } catch (e) {
    DI7D.toast(e.message, 'err');
    return;
  } finally {
    shopSetBusy(false);
  }

  await shopLoad();
  DI7D.toast(`已写入 ${done} 项，重启服务端后生效`, 'ok');
  // 配置表是服务端进程内缓存，不重启等于没改，所以保存成功后就地给一次重启确认。
  const restart = await DI7D.confirm({
    title: '重启服务端',
    body: '商店数据是服务端进程内缓存，改完必须重启服务端才生效。现在重启？',
    confirmText: '立即重启',
  });
  if (restart) await DI7D.engine.action('restart');
};

DI7D.page({
  id: 'shop',
  title: '商店',
  type: 'config',
  group: '经济',
  icon: '⌗',
  desc: '改商品价格与上架三态，卡牌单价按稀有度统一设置，改后需重启服务端',
  order: 10,
  async mount({ body, actions }) {
    shopForm = DI7D.form.create('shop');
    // 先恢复本地视图偏好，再渲染筛选 chip 与分组。
    shopLoadView();

    const reload = DI7D.el('button', {
      class: 'btn',
      type: 'button',
      text: '重新读取',
      onclick: () => { shopLoad(); },
    });
    shopUi.reload = reload;
    actions.append(reload, shopForm.button('保存改动', shopSave));

    body.append(DI7D.h(SHOP_HTML));

    shopUi.status = body.querySelector('[data-role="status"]');
    shopUi.filters = body.querySelector('[data-role="filters"]');
    shopUi.views = body.querySelector('[data-role="views"]');
    shopUi.count = body.querySelector('[data-role="count"]');
    shopUi.empty = body.querySelector('[data-role="empty"]');
    shopUi.groups = body.querySelector('[data-role="groups"]');
    shopUi.cardRows = body.querySelector('[data-role="card-rows"]');

    shopUi.filters.innerHTML = SHOP_FILTERS.map((f) => (
      `<button class="chip${f.key === shopState.filter ? ' active' : ''}" type="button" data-filter="${DI7D.esc(f.key)}">${DI7D.esc(f.label)}</button>`
    )).join('');
    for (const btn of shopUi.views.querySelectorAll('[data-view]')) {
      btn.classList.toggle('active', !!shopState[btn.dataset.view]);
    }

    shopUi.filters.addEventListener('click', shopOnFilterClick);
    shopUi.views.addEventListener('click', shopOnViewClick);
    shopUi.cardRows.addEventListener('input', shopOnCardInput);
    shopUi.groups.addEventListener('input', shopOnPriceInput);
    shopUi.groups.addEventListener('change', shopOnFlagChange);
    shopUi.groups.addEventListener('click', shopOnGroupToggle);
  },
  async enter() {
    await shopLoad();
  },
});

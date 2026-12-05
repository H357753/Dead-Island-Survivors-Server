// 银行页：物品目录渲染、搜索与筛选、物品/箱子卡片弹窗与发放。
(() => {
  'use strict';

  // 默认停在「按岛屿解锁 + 只看已持有」：进银行多半是看手上有什么、下一个岛能开出什么，
  // 全集上百件里常态只有十几件持有，先铺满未拥有的反而是噪音。
  const state = {
    all: [],
    hidden: 0,
    kind: 'ALL',
    q: '',
    ownedOnly: true,
    order: 'island',
    showHidden: false,
  };

  // ITEM_CAPS 是物品展示口径的唯一出处：行内三个数字列都读它，避免按类别各写一套 if。
  //   stack   有「库存数量」概念
  //   upgrade 有「等级 / 卡数」概念
  // 武器、陷阱、英雄、船部件、箱子的 amount 在存档里恒为 0——它们是唯一实例，
  // 强度靠卡数与等级表达；货币没有卡数与等级。写成能力表而不是按类别判空，
  // 是为了让新类别只要声明一次，卡片与弹窗都不会漏。
  const ITEM_CAPS = {
    武器: { stack: false, upgrade: true },
    陷阱与设施: { stack: false, upgrade: true },
    英雄: { stack: false, upgrade: true },
    消耗品: { stack: true, upgrade: true },
    货币: { stack: true, upgrade: false },
    特殊: { stack: true, upgrade: false },
    箱子: { stack: false, upgrade: false },
    船部件: { stack: false, upgrade: false },
  };

  // DOM 引用在 mount 时一次取齐；其余函数只读写这个闭包，不再按 id 反查。
  let refs = null;
  let searchTimer = 0;

  // 统一用 createElement + textContent 建节点：名称来自游戏目录，拼 HTML 有注入风险。
  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text != null) node.textContent = text;
    return node;
  }

  function capsOf(it) {
    return ITEM_CAPS[it.kind] || { stack: true, upgrade: false };
  }

  // 持有判定要覆盖三种来源：消耗品只有数量，武器/英雄可能只有卡数或等级。
  function isHeld(it) {
    return it.amount > 0 || it.cards > 0 || it.level > 0;
  }

  // byPower 是组内顺序：等级高的在前，同等级看卡数，最后按中文名兜底保证稳定。
  // 默认只看已持有时，这条顺序决定「练得最狠的那几件」先出现。
  function byPower(a, b) {
    return (b.level - a.level)
      || (b.cards - a.cards)
      || String(a.zh || a.name).localeCompare(String(b.zh || b.name), 'zh');
  }

  // groupByIsland 按首次解锁岛序分组，岛序升序；unlock < 0 固定排最后。
  // 箱子按实例发放、次级货币不入卡池，它们在原版里就没有「解锁岛」，
  // 归到「未登记」而不是猜一个岛，避免把展示维度变成假数据。
  function groupByIsland(list) {
    const groups = new Map();
    for (const it of list) {
      const key = it.unlock >= 0 ? it.unlock : -1;
      if (!groups.has(key)) groups.set(key, { index: key, name: it.unlockName || '', items: [] });
      groups.get(key).items.push(it);
    }
    for (const g of groups.values()) g.items.sort(byPower);
    return Array.from(groups.values()).sort((a, b) => {
      if (a.index < 0) return 1;
      if (b.index < 0) return -1;
      return a.index - b.index;
    });
  }

  function setStatus(text) {
    refs.status.textContent = text;
  }

  async function reloadItems() {
    setStatus('加载中…');
    try {
      const d = await DI7D.api('GET', '/api/items' + (state.showHidden ? '?include=noise' : ''));
      state.all = d.items || [];
      // hidden 是「被过滤掉的无用/测试条目」guid 列表，计数要取长度。
      state.hidden = (d.hidden || []).length;
      renderKindChips();
      renderCards();
    } catch (e) {
      setStatus('读取失败：' + e.message);
      refs.grid.innerHTML = '';
    }
  }

  function renderKindChips() {
    const box = refs.kinds;
    box.innerHTML = '';
    const add = (label, value) => {
      const b = el('button', 'chip' + (state.kind === value ? ' active' : ''), label);
      b.type = 'button';
      b.addEventListener('click', () => {
        state.kind = value;
        renderKindChips();
        renderCards();
      });
      box.append(b);
    };
    add('全部', 'ALL');
    for (const k of Array.from(new Set(state.all.map((x) => x.kind))).sort()) add(k, k);
  }

  function visibleItems() {
    const q = state.q.toLowerCase();
    return state.all.filter((it) => {
      if (state.kind !== 'ALL' && it.kind !== state.kind) return false;
      if (state.ownedOnly && !isHeld(it)) return false;
      if (!q) return true;
      return [it.zh, it.en, it.name].some((v) => (v || '').toLowerCase().includes(q));
    });
  }

  function renderCards() {
    const grid = refs.grid;
    const list = visibleItems();
    grid.innerHTML = '';
    if (!list.length) {
      grid.append(el('div', 'empty', state.ownedOnly
        ? '这个账号还没有持有任何物品。取消「只看已持有」可以看全集。'
        : '没有匹配的物品'));
    } else if (state.order === 'island') {
      // 每组各带一份表头：分组之间夹着标题行，只在最顶部放一份的话
      // 往下滚就不知道右边三个数字是哪一列了。
      for (const g of groupByIsland(list)) {
        grid.append(buildUnlockGroup(g));
        grid.append(buildHead());
        for (const it of g.items) grid.append(buildRow(it));
      }
    } else {
      // 按类别：先让同类别连续，再在类别内按等级排，否则上百件会散成一片。
      const sorted = [...list].sort((a, b) => (
        a.kind === b.kind
          ? byPower(a, b)
          : String(a.kind).localeCompare(String(b.kind), 'zh')
      ));
      grid.append(buildHead());
      for (const it of sorted) grid.append(buildRow(it));
    }
    // 隐藏数单独报：不然「118 件」突然变「96 件」会像丢数据。
    const hiddenText = state.hidden
      ? (state.showHidden
        ? `（含 ${state.hidden} 件无用/测试）`
        : `（已隐藏 ${state.hidden} 件无用/测试）`)
      : '';
    setStatus(`${list.length} / ${state.all.length} 件${hiddenText}`);
  }

  function buildUnlockGroup(g) {
    const head = el('div', 'item-group');
    // 0 号岛是教程岛（Island_00），其余与「岛屿」页的序号一致：岛 1 = Island_1。
    const label = g.index < 0
      ? ['未登记解锁岛']
      : (g.index === 0 ? ['教程岛', g.name] : ['岛 ' + g.index, g.name]);
    head.append(el('h3', '', label.filter(Boolean).join(' · ')));
    head.append(el('span', 'count', g.index < 0
      ? '箱子按实例发放、次级货币不入卡池，没有解锁岛序'
      : `${g.items.length} 件`));
    return head;
  }

  /* 表头：列宽与 .item-row 的 grid 模板一一对应。
     有表头才知道右边三个数字分别是等级、卡数、数量。 */
  /* buildHead 生成列头。列宽在 CSS 里定义，与 .item-row 的 grid 模板一一对应。
     名词解释挂在这三个列头上，而不是每件物品各说一遍——
     「卡数扣掉升级消耗」对整页所有武器都成立，重复 30 行是噪音。
     名称、类别、稀有度、解锁岛序来自配置表（item_catalog.json / card_unlocks.json），
     本页只改持有量；这句话放在表头，因为它是整张表的读法而不是某一行的说明。 */
  function buildHead() {
    const head = el('div', 'item-head');
    const name = el('span', '', '物品');
    name.title = '名称、类别、稀有度与解锁岛来自配置表，本页只改持有量';
    const lv = el('span', '', '等级');
    lv.title = '等级越高，强度和升级花费都越高';
    const cd = el('span', '', '卡数');
    cd.title = '还剩多少张卡可以升下一级（已经扣掉历史升级消耗）';
    const am = el('span', '', '数量');
    am.title = '库存里有几个；武器、英雄这类唯一物品没有数量';
    head.append(name, lv, cd, am, el('span', '', ''));
    return head;
  }

  /* buildRow 渲染一行物品。所有编辑与操作都在行内完成：
     等级/卡数/数量是输入框，改完回车即保存；箱子在行尾给「发放 / 开箱」两个按钮。
     这一页不再有弹窗——点开一层看同样的数字再关掉，只是多两次点击。 */
  function buildRow(it) {
    const caps = capsOf(it);
    const row = el('div', 'item-row r' + Math.min(it.rarity || 0, 3)
      + (it.deprecated ? ' deprecated' : ''));

    // 名称列：中文名 + 「类别 · 来源/解锁岛」小字。
    const main = el('div', 'item-main');
    const nameLine = el('div', 'item-name-line');
    nameLine.append(el('span', 'item-name', it.zh || it.name));
    if (it.localized === false) {
      const tag = el('span', 'item-tag', '译名补全');
      tag.title = '游戏里没有这条中文文案，名字是面板按规则补的';
      nameLine.append(tag);
    }
    if (it.deprecated) {
      const tag = el('span', 'item-tag warn', '已废弃');
      tag.title = '这条配置游戏里已不再使用，改它不影响任何东西';
      nameLine.append(tag);
    }
    main.append(nameLine);

    const subParts = [it.kind];
    if (it.box) {
      const src = DI7D.components.boxSources.label(it.guid);
      if (src) subParts.push(src);
    }
    if (it.unlock >= 0) {
      subParts.push(it.unlock === 0 ? '教程岛' : `岛 ${it.unlock}${it.unlockName ? ' ' + it.unlockName : ''}`);
    }
    main.append(el('div', 'item-sub', subParts.filter(Boolean).join(' · ')));
    row.append(main);

    // 三个数字列：该类没有的维度显示「—」占位，保持列对齐。
    row.append(numCell(it, caps.upgrade ? 'level' : ''));
    row.append(numCell(it, caps.upgrade ? 'cards' : ''));
    row.append(amountCell(it, caps.stack));
    row.append(actionCell(it));
    return row;
  }

  /* numCell 生成一个可编辑的数字格（等级 / 卡数）。
     field 为空表示这一类没有这个维度，返回占位保持列对齐。 */
  function numCell(it, field) {
    const cell = el('div', 'item-cell');
    if (!field) {
      cell.append(el('span', 'item-num off', '—'));
      return cell;
    }
    cell.append(numberInput(it, field));
    return cell;
  }

  /* amountCell 是数量列：输入框 + 一个「快捷值」小按钮。
     快捷值原本在弹窗里，弹窗去掉后挪到这里——它服务的是「一次改成整数」，
     不必为了点 99 而手动敲两下退格。 */
  function amountCell(it, hasStack) {
    const cell = el('div', 'item-cell amount-cell');
    if (!hasStack) {
      cell.append(el('span', 'item-num off', '—'));
      return cell;
    }
    cell.append(numberInput(it, 'amount'));
    const quick = el('button', 'quick-btn', '⋯');
    quick.type = 'button';
    quick.title = '常用数量';
    quick.addEventListener('click', (ev) => {
      ev.stopPropagation();
      openQuickMenu(it, quick);
    });
    cell.append(quick);
    return cell;
  }

  /* numberInput 是行内数字输入框，三个数字列共用。
     回车提交、Esc 撤销、失焦提交且同值不发请求。 */
  function numberInput(it, field) {
    const input = el('input', 'item-num');
    input.type = 'number';
    input.min = '0';
    input.step = '1';
    input.value = String(it[field] ?? 0);
    input.dataset.field = field;
    input.dataset.guid = it.guid;
    // 卡数这一格把升级账本写进悬停：原本在弹窗里的一句话，
    // 现在跟着数据走，鼠标放到数字上就能看到这件东西花了多少。
    if (field === 'cards' && it.ledgerLevel > 0) {
      input.title = `已升到等级 ${it.ledgerLevel}，累计花掉 ${it.spentCards} 张卡和 ${it.spentCoins} 金币\n`
        + '上面的卡数是还剩多少，已经扣掉这部分消耗';
    }
    input.addEventListener('click', (ev) => ev.stopPropagation());
    input.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); input.blur(); }
      if (ev.key === 'Escape') {
        input.value = String(it[field] ?? 0);
        input.blur();
      }
    });
    input.addEventListener('change', () => commitCell(it, field, input));
    return input;
  }

  /* actionCell 是行尾动作。箱子给「发放 / 开箱」，其它物品给一个「补满」入口——
     把等级或卡数一键抬到常见档位，比逐个敲数字快。 */
  function actionCell(it) {
    const cell = el('div', 'item-actions');
    if (it.box) {
      const grant = el('button', 'btn mini', '发放');
      grant.type = 'button';
      grant.title = '发一个这箱到你的手提箱栏位，回游戏里开';
      grant.addEventListener('click', (ev) => {
        ev.stopPropagation();
        grantBox(it, grant, false);
      });
      const openNow = el('button', 'btn mini', '开箱');
      openNow.type = 'button';
      openNow.title = '当场开掉并结算奖励，奖励按本岛卡池发';
      openNow.addEventListener('click', (ev) => {
        ev.stopPropagation();
        grantBox(it, openNow, true);
      });
      cell.append(grant, openNow);
    }
    return cell;
  }

  /* openQuickMenu 在按钮下方弹一个小面板，点一个数即写入。
     用 fixed 定位挂在 body 上：行容器有 overflow 裁切，内联绝对定位会被切掉。 */
  function openQuickMenu(it, anchor) {
    closeQuickMenu();
    const menu = el('div', 'quick-menu');
    for (const n of [0, 1, 5, 10, 99, 999]) {
      const b = el('button', 'chip', String(n));
      b.type = 'button';
      b.addEventListener('click', async () => {
        closeQuickMenu();
        const row = anchor.closest('.item-row');
        const input = row && row.querySelector('[data-field="amount"]');
        if (!input) return;
        input.value = String(n);
        await commitCell(it, 'amount', input);
      });
      menu.append(b);
    }
    const box = anchor.getBoundingClientRect();
    menu.style.top = (box.bottom + 4) + 'px';
    menu.style.left = Math.max(8, box.right - 180) + 'px';
    document.body.append(menu);
    // 点别处或按 Esc 关闭；只注册一次，关闭时移除。
    setTimeout(() => {
      document.addEventListener('click', closeQuickMenu, { once: true });
      document.addEventListener('keydown', quickMenuEsc, { once: true });
    }, 0);
  }

  function quickMenuEsc(ev) {
    if (ev.key === 'Escape') closeQuickMenu();
  }

  function closeQuickMenu() {
    for (const m of document.querySelectorAll('.quick-menu')) m.remove();
    document.removeEventListener('keydown', quickMenuEsc);
  }

  /* commitCell 把单个数字写回。只提交这一个字段——
     后端用指针区分「没传」与「传 0」，多传一个 0 会把别的维度清零。 */
  async function commitCell(it, field, input) {
    const next = Number(input.value);
    const prev = Number(it[field] ?? 0);
    if (!Number.isFinite(next) || next < 0) {
      input.value = String(prev);
      DI7D.toast('要填 0 或正整数', 'err');
      return;
    }
    if (next === prev) return;
    input.disabled = true;
    try {
      const res = await DI7D.api('POST', '/api/items/grant', { guid: it.guid, [field]: next });
      // 写响应的形状是 {changed, data:{items,hidden}}：外层是写结果，内层才是新快照。
      // 写回后服务端会重算合并口径（等级取较大值、卡数扣升级消耗），
      // 直接采用返回值而不是本地改数字，否则界面上显示的和存档里会不一致。
      const snap = res && res.data ? res.data : res;
      state.all = (snap && snap.items) || state.all;
      renderCards();
      DI7D.toast(`已更新 ${it.zh || it.name}`, 'ok');
    } catch (e) {
      input.value = String(prev);
      DI7D.toast(e.message, 'err');
    } finally {
      input.disabled = false;
    }
  }

  /* grantBox 发放箱子实例；open=true 时当场结算。
     与客户端开箱同一条 addBox 路径（服务端 POST /api/boxes/grant），
     直接写 shop_bank.items 会被 buildInventory 跳过。 */
  async function grantBox(it, btn, open) {
    btn.disabled = true;
    try {
      const res = await DI7D.api('POST', '/api/boxes/grant', { configId: it.guid, open });
      if (open) {
        const n = ((res && res.reward && res.reward.rewardItems) || []).length;
        DI7D.toast(`已打开 ${it.zh || it.name}，${n} 项奖励已入账`, 'ok');
        await reloadItems();
      } else {
        DI7D.toast(`已加入手提箱：${it.zh || it.name}`, 'ok');
      }
    } catch (e) {
      DI7D.toast(e.message, 'err');
    } finally {
      btn.disabled = false;
    }
  }


  /* buildLayout 搭页面骨架：搜索、排列、两个开关、状态与刷新，加分类 chips 与列表容器。 */
  function buildLayout(body) {
    const bar = el('div', 'toolbar');

    const search = el('input', 'input');
    search.type = 'search';
    search.placeholder = '搜索物品名';

    const orderSeg = el('div', 'seg');
    orderSeg.title = '排列方式';
    const orderKind = el('button', 'seg-btn', '按类别');
    orderKind.type = 'button';
    orderKind.dataset.order = 'kind';
    const orderIsland = el('button', 'seg-btn active', '按岛屿解锁');
    orderIsland.type = 'button';
    orderIsland.dataset.order = 'island';
    orderSeg.append(orderKind, orderIsland);

    const kinds = el('div', 'chips');

    const ownedLabel = el('label', 'check');
    const owned = el('input');
    owned.type = 'checkbox';
    owned.checked = true;
    ownedLabel.append(owned, document.createTextNode('只看已持有'));

    const hiddenLabel = el('label', 'check');
    const showHidden = el('input');
    showHidden.type = 'checkbox';
    hiddenLabel.append(showHidden, document.createTextNode('显示无用/测试'));

    const status = el('span', 'status-line muted', '加载中…');

    const reload = el('button', 'btn', '刷新');
    reload.type = 'button';

    bar.append(search, orderSeg, ownedLabel, hiddenLabel,
      el('span', 'spacer'), status, reload);

    // 分类 chips 单独一行：7 个类别和搜索、排序、开关挤一起会把搜索框压扁。
    const filterBar = el('div', 'toolbar chips-bar');
    filterBar.append(kinds);

    const grid = el('div', 'item-grid');

    const hint = el('p', 'hint');
    hint.append(
      document.createTextNode('等级、卡数、数量直接在行里改，回车即保存；按 Esc 撤销本次输入。'),
    );

    body.append(bar, filterBar, grid, hint);

    search.addEventListener('input', (ev) => {
      clearTimeout(searchTimer);
      const v = ev.target.value.trim();
      searchTimer = setTimeout(() => {
        state.q = v;
        renderCards();
      }, 150);
    });
    for (const btn of [orderKind, orderIsland]) {
      btn.addEventListener('click', () => {
        state.order = btn.dataset.order;
        orderKind.classList.toggle('active', btn === orderKind);
        orderIsland.classList.toggle('active', btn === orderIsland);
        renderCards();
      });
    }
    owned.addEventListener('change', (ev) => {
      state.ownedOnly = ev.target.checked;
      renderCards();
    });
    showHidden.addEventListener('change', (ev) => {
      state.showHidden = ev.target.checked;
      reloadItems();
    });
    reload.addEventListener('click', reloadItems);

    return { search, kinds, status, grid };
  }

  DI7D.page({
    id: 'bank',
    title: '银行',
    type: 'saves',
    group: '物品',
  icon: '▤',
  desc: '全部物品目录，等级、卡数、数量直接在行里改，箱子可以发放或当场开',
    // 银行排在物品组首位：它就是物品清单本身，箱子和成就是同一批物品的另两个入口。
    order: 20,
    hidden: true,
    async mount({ body }) {
      // 只搭骨架：所有编辑都在行内完成，这一页没有弹窗。
      refs = buildLayout(body);
    },
    async enter() {
      // 每次切回都重读：存档可能已被游戏或其他页改过，旧面板也是切页签即刷新。
      // 箱子分类与宝箱页/看板同源，先加载再渲染；分类接口失败不应挡住物品列表。
      // force 刷新：分类的改名/改色/覆盖可能刚在「宝箱分类」页改过，旧缓存会让徽标滞后。
      try { await DI7D.components.boxSources.load(true); } catch (e) { /* 无分类标签也能用 */ }
      await reloadItems();
    },
  });
})();

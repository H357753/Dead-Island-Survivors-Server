// 面板通用交互组件（挂在 DI7D.components 下）：
//   - askNumber：数量输入弹窗（回车/确定返回数量，取消返回 null）
//   - askText / askColor：单行文本与预设色板弹窗
//   - itemPicker：物品池选择器（类别分组 + 搜索 + 选中 + 拖拽源 + 单件物品开关）
//   - rewardBoard：分组 × 档位奖励看板（条目行、数量、删除、折叠）
//   - classifyBoard：分类看板（分类列 + 卡片 + 拖拽移动）
//   - boxSources：箱子来源分类的全局缓存
//   - state / showState：加载 / 空 / 错误三态占位
//
// 组件只做渲染与交互，不请求接口；数据获取与保存由调用页面负责。
// 同一个看板因此可以接在「尸群奖励」「任务奖励」「活动奖励」等任意页面上，
// 页面只需提供 groups/tiers 和四个语义回调。
'use strict';

(() => {
  const D = window.DI7D;
  if (!D) throw new Error('components.js 必须在 core.js 之后加载');
  const comp = (D.components = D.components || {});

  /* ---------- 数量输入弹窗 ---------- */

  // askNumber({ title, hint, def, okText, min, max }) -> Promise<number|null>
  // 与 DI7D.confirm 共用 .modal 结构，键盘 Enter 确认、Esc/遮罩取消。
  comp.askNumber = (opts) => {
    const o = opts || {};
    const def = Number.isInteger(o.def) ? o.def : 1;
    const min = Number.isInteger(o.min) ? o.min : 1;
    const max = Number.isInteger(o.max) ? o.max : 1000000;
    return new Promise((resolve) => {
      const wrap = document.createElement('div');
      wrap.className = 'modal reward-amount-modal';
      wrap.innerHTML = '<div class="modal-scrim"></div>'
        + '<div class="modal-panel" role="dialog" aria-modal="true">'
        + '  <div class="modal-head"><div><h2></h2><p></p></div></div>'
        + '  <div class="modal-body"><input class="input" type="number" step="1"></div>'
        + '  <div class="modal-foot"><button class="btn" type="button" data-act="cancel">取消</button>'
        + '  <button class="btn primary" type="button" data-act="ok"></button></div>'
        + '</div>';
      wrap.querySelector('.modal-head h2').textContent = o.title || '输入数量';
      wrap.querySelector('.modal-head p').textContent = o.hint || '';
      wrap.querySelector('[data-act="ok"]').textContent = o.okText || '确定';
      const input = wrap.querySelector('.modal-body input');
      input.min = String(min);
      input.max = String(max);
      input.value = String(def);
      const close = (value) => {
        wrap.remove();
        document.removeEventListener('keydown', onKey);
        resolve(value);
      };
      const pick = () => {
        const n = Number(input.value);
        return Number.isInteger(n) && n >= min && n <= max ? n : null;
      };
      const onKey = (ev) => {
        if (ev.key === 'Escape') close(null);
        else if (ev.key === 'Enter') close(pick());
      };
      wrap.querySelector('[data-act="cancel"]').addEventListener('click', () => close(null));
      wrap.querySelector('[data-act="ok"]').addEventListener('click', () => close(pick()));
      wrap.querySelector('.modal-scrim').addEventListener('click', () => close(null));
      document.addEventListener('keydown', onKey);
      document.getElementById('overlay-root').append(wrap);
      input.focus();
      input.select();
    });
  };

  /* ---------- 物品池选择器 ---------- */

  // create({ items, selected, readonly, limit, showSingle, showSingleLabel, onChange, onShowSingleChange }) -> {
  //   el, setItems(items, opts), setSelected(guid), selected(), setReadonly(v), destroy()
  // }
  // items: [{ guid, name, category, config?, box?, primary? }]
  //   primary=true 的物品默认可见（货币/正式箱子）；其余单件物品默认隐藏，
  //   用「显示单件物品」开关展开。
  // onChange(guid|null)：点击物品选中/取消；组件自身不关心选中后做什么。
  // 物品卡片可拖拽，dragstart 时把 guid 写进 dataTransfer，供任意放置区读取。
  comp.itemPicker = {
    create(opts) {
      const o = opts || {};
      let items = o.items || [];
      let category = '全部';
      let query = '';
      let selected = o.selected || '';
      let readonly = !!o.readonly;
      let showSingle = !!o.showSingle;
      const limit = o.limit || 600;
      const singleLabel = o.showSingleLabel || '显示单件物品';
      const onChange = typeof o.onChange === 'function' ? o.onChange : () => {};
      const onShowSingleChange = typeof o.onShowSingleChange === 'function'
        ? o.onShowSingleChange
        : () => {};

      const el = document.createElement('div');
      el.className = 'reward-pool';
      el.innerHTML = '<div class="pool-head">'
        + '  <h3>奖励池</h3>'
        + '  <div class="chips" data-pick="cats"></div>'
        + `  <button class="chip" type="button" data-pick-show-single>${D.esc(singleLabel)}</button>`
        + '  <input class="input pool-search" type="search" placeholder="搜索物品…" data-pick="search">'
        + '</div>'
        + '<div class="pool-items" data-pick="items"></div>';

      const catsEl = el.querySelector('[data-pick="cats"]');
      const itemsEl = el.querySelector('[data-pick="items"]');
      const searchEl = el.querySelector('[data-pick="search"]');
      const showSingleBtn = el.querySelector('[data-pick-show-single]');

      // 开关过滤：默认只看 primary（货币/箱子）；打开后显示单件物品。
      const allowed = () => items.filter((it) => showSingle || it.primary);

      /* 分组键就是物品目录类别（货币 / 箱子 / 武器 …）。
         曾经试过让箱子改按「宝箱分类」页的分组，那是错的：宝箱分类是跨岛的全局
         展示维度，而这一页的奖励是按岛的，两者的轴不同，混在一起反而让人以为
         同一个箱子在各界的分组不一致。本岛相关的箱子由后端置顶（inThisIsland）。 */
      const groupKeyOf = (it) => it.category || '其他';

      const uniqueCats = () => {
        const seen = new Set();
        const out = ['全部'];
        for (const it of allowed()) {
          const c = groupKeyOf(it);
          if (!seen.has(c)) { seen.add(c); out.push(c); }
        }
        return out;
      };

      const visibleItems = () => {
        const q = query.trim().toLowerCase();
        return allowed().filter((it) => {
          if (category !== '全部' && groupKeyOf(it) !== category) return false;
          if (!q) return true;
          return String(it.name || '').toLowerCase().includes(q)
            || String(it.config || '').toLowerCase().includes(q);
        });
      };

      const itemCard = (it) => {
        const sel = it.guid === selected ? ' selected' : '';
        // 悬停提示只写玩家看得懂的东西：名称 + 类别。
        // 配置名（Weapon_Blade_09…）对改数的人没有意义，真要查走「存档」页。
        const title = `${it.name}${it.category ? '\n' + it.category : ''}${it.box ? ' · 箱子' : ''}`;
        return `<div class="pool-item${sel}" draggable="${readonly ? 'false' : 'true'}"
          data-pick-guid="${D.esc(it.guid)}" title="${D.esc(title)}">
          <span class="pi-name">${D.esc(it.name)}</span>
          <span class="pi-cat">${D.esc(it.category || '')}</span>
        </div>`;
      };

      const renderCats = () => {
        const cats = uniqueCats();
        if (!cats.includes(category)) category = '全部';
        catsEl.innerHTML = cats.map((c) => (
          `<button class="chip${c === category ? ' active' : ''}" type="button" data-pick-cat="${D.esc(c)}">${D.esc(c)}</button>`
        )).join('');
      };

      // 类别分块渲染：每类一个框（标题 + 物品），避免所有物品混在一行里。
      const groupColorOf = (list) => {
        const first = list.find((it) => it.boxGroupColor);
        return first ? first.boxGroupColor : '';
      };

      const renderItems = () => {
        const rows = visibleItems();
        const shown = rows.slice(0, limit);
        const groups = new Map();
        for (const it of shown) {
          const c = groupKeyOf(it);
          if (!groups.has(c)) groups.set(c, []);
          groups.get(c).push(it);
        }
        itemsEl.innerHTML = [...groups.entries()].map(([cat, list]) => (
          `<div class="pool-group">
            <div class="pool-group-title">${D.esc(cat)} <span class="count">${list.length}</span></div>
            <div class="pool-group-items">${list.map(itemCard).join('')}</div>
          </div>`
        )).join('') + (rows.length > limit
          ? `<span class="tier-empty">还有 ${rows.length - limit} 个，输入关键字缩小范围</span>`
          : '');
        if (!rows.length) itemsEl.innerHTML = '<div class="tier-empty">没有匹配的物品</div>';
      };

      const paintShowSingle = () => {
        showSingleBtn.classList.toggle('active', showSingle);
      };

      el.addEventListener('click', (ev) => {
        const showBtn = ev.target.closest('[data-pick-show-single]');
        if (showBtn) {
          showSingle = !showSingle;
          paintShowSingle();
          onShowSingleChange(showSingle);
          renderCats();
          renderItems();
          return;
        }
        const cat = ev.target.closest('[data-pick-cat]');
        if (cat) {
          category = cat.dataset.pickCat;
          renderCats();
          renderItems();
          return;
        }
        const item = ev.target.closest('[data-pick-guid]');
        if (!item || readonly) return;
        selected = selected === item.dataset.pickGuid ? '' : item.dataset.pickGuid;
        renderItems();
        onChange(selected || null);
      });

      searchEl.addEventListener('input', () => {
        query = searchEl.value;
        renderItems();
      });

      el.addEventListener('dragstart', (ev) => {
        const item = ev.target.closest('[data-pick-guid]');
        if (!item || readonly) return;
        const guid = item.dataset.pickGuid;
        selected = guid;
        renderItems();
        onChange(guid);
        if (ev.dataTransfer) {
          ev.dataTransfer.setData('text/plain', guid);
          ev.dataTransfer.setData('application/x-di7d-item', guid);
          ev.dataTransfer.effectAllowed = 'copy';
        }
      });

      paintShowSingle();
      renderCats();
      renderItems();

      return {
        el,
        setItems(next, nextOpts) {
          items = next || [];
          const opts2 = nextOpts || {};
          if ('readonly' in opts2) readonly = !!opts2.readonly;
          if ('selected' in opts2) selected = opts2.selected || '';
          if ('showSingle' in opts2) {
            showSingle = !!opts2.showSingle;
            paintShowSingle();
          }
          renderCats();
          renderItems();
        },
        setSelected(guid) {
          selected = guid || '';
          renderItems();
        },
        selected() { return selected; },
        setReadonly(v) {
          readonly = !!v;
          renderItems();
        },
        setShowSingle(v) {
          showSingle = !!v;
          paintShowSingle();
          renderCats();
          renderItems();
        },
        destroy() { el.remove(); },
      };
    },
  };

  /* ---------- 分组 × 档位奖励看板 ---------- */

  // create({
  //   tiers: [{ key, name, meta }],
  //   groups: [{ kind, label, items: [{ guid, name, config?, level?, [tierKey]: n }] }],
  //   groupMeta: { [kind]: { usage } },
  //   collapsed: [kind],
  //   readonly: bool,
  //   onAdd(kind, tierKey, guid?),   // 放置：点击时 guid 为空（页面用选中的物品），拖拽时带 guid
  //   onSet(kind, guid, tierKey, value),
  //   onRemove(kind, guid),
  //   onToggle(kind, collapsed),
  // }) -> { el, setGroups(groups, opts), setReadonly(v), destroy() }
  // 看板不关心数据从哪来、也不负责保存：只把语义操作抛给页面。
  comp.rewardBoard = {
    create(opts) {
      const o = opts || {};
      let tiers = o.tiers || [];
      let groups = o.groups || [];
      let groupMeta = o.groupMeta || {};
      let collapsed = new Set(o.collapsed || []);
      let readonly = !!o.readonly;
      const cb = {
        onAdd: typeof o.onAdd === 'function' ? o.onAdd : () => {},
        onSet: typeof o.onSet === 'function' ? o.onSet : () => {},
        onRemove: typeof o.onRemove === 'function' ? o.onRemove : () => {},
        onToggle: typeof o.onToggle === 'function' ? o.onToggle : () => {},
      };

      const el = document.createElement('div');
      el.className = 'reward-targets';

      const renderTierCard = (group, tier) => {
        const rows = (group.items || []).filter((row) => Number(row[tier.key] || 0) > 0);
        const body = rows.map((row) => {
          const level = row.level ? ` <span class="badge level" title="物品等级">Lv${row.level}</span>` : '';
          // 悬停提示只写玩家关心的等级；配置名（Weapon_Blade_09…）不在这里露脸。
          const tip = row.level ? `等级 ${row.level}` : '';
          return `<div class="tier-item">
            <span class="ti-name"${tip ? ` title="${D.esc(tip)}"` : ''}>${D.esc(row.name)}${level}</span>
            <input class="input qty" type="number" min="0" max="1000000" step="1" value="${row[tier.key]}"
              data-bd-qty data-kind="${D.esc(group.kind)}" data-guid="${D.esc(row.guid)}" data-tier="${D.esc(tier.key)}"
              ${readonly ? 'disabled' : ''}>
            <button class="btn mini del" type="button" data-bd-del data-kind="${D.esc(group.kind)}"
              data-guid="${D.esc(row.guid)}" title="从这类任务里删除该物品（四个档位一起删）"
              ${readonly ? 'disabled' : ''}>×</button>
          </div>`;
        }).join('');
        return `<div class="tier-card" data-bd-drop data-kind="${D.esc(group.kind)}" data-tier="${D.esc(tier.key)}">
          <div class="tier-card-head">${D.esc(tier.name)}<small>${D.esc(tier.meta || '')}</small></div>
          ${body || '<div class="tier-empty">拖拽物品到这里</div>'}
        </div>`;
      };

      const render = () => {
        el.innerHTML = groups.map((group) => {
          const isCollapsed = collapsed.has(group.kind);
          const meta = groupMeta[group.kind] || {};
          return `<div class="target-group">
            <div class="target-group-head" data-bd-toggle data-kind="${D.esc(group.kind)}">
              <span class="chev">${isCollapsed ? '▸' : '▾'}</span>
              <b>${D.esc(group.label)}</b>
              <span class="count">${(group.items || []).length} 项</span>
              <span class="usage">${D.esc(meta.usage || '')}</span>
            </div>
            <div class="target-tiers${isCollapsed ? ' hide' : ''}">${tiers.map((t) => renderTierCard(group, t)).join('')}</div>
          </div>`;
        }).join('');
      };

      el.addEventListener('click', (ev) => {
        const toggle = ev.target.closest('[data-bd-toggle]');
        if (toggle) {
          const kind = toggle.dataset.kind;
          const next = !collapsed.has(kind);
          if (next) collapsed.add(kind); else collapsed.delete(kind);
          cb.onToggle(kind, next);
          render();
          return;
        }
        const del = ev.target.closest('[data-bd-del]');
        if (del) {
          if (!readonly) cb.onRemove(del.dataset.kind, del.dataset.guid);
          return;
        }
        // 卡片里的输入与删除按钮有自己的处理；点它们不触发「点击卡片添加」。
        if (ev.target.closest('input, button, .tier-item')) return;
        const drop = ev.target.closest('[data-bd-drop]');
        if (drop && !readonly) cb.onAdd(drop.dataset.kind, drop.dataset.tier, undefined);
      });

      el.addEventListener('change', (ev) => {
        const qty = ev.target.closest('[data-bd-qty]');
        if (!qty || readonly) return;
        cb.onSet(qty.dataset.kind, qty.dataset.guid, qty.dataset.tier, Number(qty.value || 0));
      });

      el.addEventListener('dragover', (ev) => {
        const drop = ev.target.closest('[data-bd-drop]');
        if (!drop || readonly) return;
        ev.preventDefault();
        if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'copy';
        drop.classList.add('dragover');
      });

      el.addEventListener('dragleave', (ev) => {
        const drop = ev.target.closest('[data-bd-drop]');
        if (drop) drop.classList.remove('dragover');
      });

      el.addEventListener('drop', (ev) => {
        const drop = ev.target.closest('[data-bd-drop]');
        if (!drop || readonly) return;
        ev.preventDefault();
        drop.classList.remove('dragover');
        let guid = '';
        if (ev.dataTransfer) {
          guid = ev.dataTransfer.getData('application/x-di7d-item') || ev.dataTransfer.getData('text/plain') || '';
        }
        if (guid) cb.onAdd(drop.dataset.kind, drop.dataset.tier, guid);
      });

      render();

      return {
        el,
        setGroups(next, nextOpts) {
          groups = next || [];
          const opts2 = nextOpts || {};
          if ('collapsed' in opts2) collapsed = new Set(opts2.collapsed || []);
          if ('readonly' in opts2) readonly = !!opts2.readonly;
          if (opts2.groupMeta) groupMeta = opts2.groupMeta;
          if (opts2.tiers) tiers = opts2.tiers;
          render();
        },
        setReadonly(v) {
          readonly = !!v;
          render();
        },
        destroy() { el.remove(); },
      };
    },
  };

  /* ---------- 文本输入弹窗 ---------- */

  // askText({ title, hint, def, okText, placeholder }) -> Promise<string|null>
  // 与 askNumber 同结构，用于「新增分类」这类单行文本输入。
  comp.askText = (opts) => {
    const o = opts || {};
    return new Promise((resolve) => {
      const wrap = document.createElement('div');
      wrap.className = 'modal reward-text-modal';
      wrap.innerHTML = '<div class="modal-scrim"></div>'
        + '<div class="modal-panel" role="dialog" aria-modal="true">'
        + '  <div class="modal-head"><div><h2></h2><p></p></div></div>'
        + '  <div class="modal-body"><input class="input" type="text"></div>'
        + '  <div class="modal-foot"><button class="btn" type="button" data-act="cancel">取消</button>'
        + '  <button class="btn primary" type="button" data-act="ok"></button></div>'
        + '</div>';
      wrap.querySelector('.modal-head h2').textContent = o.title || '输入名称';
      wrap.querySelector('.modal-head p').textContent = o.hint || '';
      wrap.querySelector('[data-act="ok"]').textContent = o.okText || '确定';
      const input = wrap.querySelector('.modal-body input');
      input.value = o.def || '';
      input.placeholder = o.placeholder || '';
      const close = (value) => {
        wrap.remove();
        document.removeEventListener('keydown', onKey);
        resolve(value);
      };
      const pick = () => {
        const v = String(input.value || '').trim();
        return v || null;
      };
      const onKey = (ev) => {
        if (ev.key === 'Escape') close(null);
        else if (ev.key === 'Enter') close(pick());
      };
      wrap.querySelector('[data-act="cancel"]').addEventListener('click', () => close(null));
      wrap.querySelector('[data-act="ok"]').addEventListener('click', () => close(pick()));
      wrap.querySelector('.modal-scrim').addEventListener('click', () => close(null));
      document.addEventListener('keydown', onKey);
      document.getElementById('overlay-root').append(wrap);
      input.focus();
      input.select();
    });
  };

  /* ---------- 颜色选择弹窗 ---------- */

  // askColor({ title, hint, def, colors }) -> Promise<string|null>
  // 预设色板，点色块即返回颜色值，取消返回 null。
  comp.askColor = (opts) => {
    const o = opts || {};
    const palette = (Array.isArray(o.colors) && o.colors.length)
      ? o.colors
      : ['#4a86e8', '#6aa84f', '#e6b800', '#c0392b', '#8e7cc3',
        '#e67c73', '#46bdc6', '#9e9e9e', '#795548', '#607d8b', '#ff9800', '#009688'];
    return new Promise((resolve) => {
      const wrap = document.createElement('div');
      wrap.className = 'modal reward-color-modal';
      wrap.innerHTML = '<div class="modal-scrim"></div>'
        + '<div class="modal-panel" role="dialog" aria-modal="true">'
        + '  <div class="modal-head"><div><h2></h2><p></p></div></div>'
        + '  <div class="modal-body"><div class="color-palette"></div></div>'
        + '  <div class="modal-foot"><button class="btn" type="button" data-act="cancel">取消</button></div>'
        + '</div>';
      wrap.querySelector('.modal-head h2').textContent = o.title || '选择颜色';
      wrap.querySelector('.modal-head p').textContent = o.hint || '';
      const paletteEl = wrap.querySelector('.color-palette');
      // 色值由用户自选，只能运行时注入：写成 --dot-color 让形状尺寸仍归样式表，
      // 避免这里再出现一份 background 的内联定义。
      paletteEl.innerHTML = palette.map((c) => (
        `<button class="color-swatch${c === o.def ? ' active' : ''}" type="button"
          style="--dot-color:${D.esc(c)}" data-color="${D.esc(c)}" title="${D.esc(c)}"></button>`
      )).join('');
      const close = (value) => {
        wrap.remove();
        document.removeEventListener('keydown', onKey);
        resolve(value);
      };
      const onKey = (ev) => { if (ev.key === 'Escape') close(null); };
      wrap.querySelector('[data-act="cancel"]').addEventListener('click', () => close(null));
      wrap.querySelector('.modal-scrim').addEventListener('click', () => close(null));
      paletteEl.addEventListener('click', (ev) => {
        const btn = ev.target.closest('[data-color]');
        if (btn) close(btn.dataset.color);
      });
      document.addEventListener('keydown', onKey);
      document.getElementById('overlay-root').append(wrap);
    });
  };

  /* ---------- 分类看板 ---------- */

  // create({
  //   categories: [{ key, label, builtin, hidden }],
  //   items: [{ id, title, subtitle, group, autoGroup }],
  //   readonly,
  //   onMove(id, groupKey),     // 拖拽/点击移动
  //   onReset(id),              // 恢复自动分类
  //   onAddCategory(),          // 页面自己弹输入框并调接口
  //   onRemoveCategory(key),
  // }) -> { el, setData({categories, items}), setReadonly(v), destroy() }
  //
  // 只做「分类列 + 卡片 + 移动」的通用交互；分类与覆盖怎么存由页面决定。
  comp.classifyBoard = {
    create(opts) {
      const o = opts || {};
      let categories = o.categories || [];
      let items = o.items || [];
      let readonly = !!o.readonly;
      let selected = '';
      let query = '';
      let onlyChanged = false;
      let editingKey = '';
      const cb = {
        onMove: typeof o.onMove === 'function' ? o.onMove : () => {},
        onReset: typeof o.onReset === 'function' ? o.onReset : () => {},
        onAddCategory: typeof o.onAddCategory === 'function' ? o.onAddCategory : () => {},
        onRemoveCategory: typeof o.onRemoveCategory === 'function' ? o.onRemoveCategory : () => {},
        onReorder: typeof o.onReorder === 'function' ? o.onReorder : () => {},
        onRenameCategory: typeof o.onRenameCategory === 'function' ? o.onRenameCategory : () => {},
        onPickColor: typeof o.onPickColor === 'function' ? o.onPickColor : () => {},
        onToggleHidden: typeof o.onToggleHidden === 'function' ? o.onToggleHidden : () => {},
        onResetAll: typeof o.onResetAll === 'function' ? o.onResetAll : () => {},
        // onSortItems(categoryKey, orderedIds)：同列内重排箱子。
        // 与 onMove（改分类）分开：两者写的数据完全不同（一个写归属、一个写顺序）。
        onSortItems: typeof o.onSortItems === 'function' ? o.onSortItems : () => {},
      };

      const el = document.createElement('div');
      el.className = 'classify-board';

      const catLabel = (key) => {
        const c = categories.find((x) => x.key === key);
        return c ? c.label : key;
      };

      const card = (it) => {
        const changed = it.autoGroup && it.autoGroup !== it.group;
        const autoName = it.autoLabel || catLabel(it.autoGroup);
        const sub = (it.subtitle ? `${it.subtitle}` : '')
          + (changed ? ` · 自动：${autoName}` : '');
        return `<div class="classify-card${selected === it.id ? ' selected' : ''}"
          draggable="${readonly ? 'false' : 'true'}" data-cls-card="${D.esc(it.id)}">
          <div class="cc-title" title="${D.esc(it.title)}">${D.esc(it.title)}</div>
          <div class="cc-sub">${D.esc(sub)}</div>
          ${changed && !readonly
            ? `<button class="btn mini" type="button" data-cls-reset="${D.esc(it.id)}" title="恢复自动分类">↺</button>`
            : ''}
        </div>`;
      };

      const passes = (it) => {
        if (onlyChanged && !(it.autoGroup && it.autoGroup !== it.group)) return false;
        const q = query.trim().toLowerCase();
        if (!q) return true;
        return String(it.title || '').toLowerCase().includes(q)
          || String(it.subtitle || '').toLowerCase().includes(q);
      };

      const renderCols = () => '<div class="classify-cols">' + categories.map((cat, idx) => {
        const list = items.filter((it) => it.group === cat.key && passes(it));
        const moveBtns = !readonly && categories.length > 1
          ? `<button class="btn mini" type="button" data-cls-up="${D.esc(cat.key)}" title="左移分类"${idx === 0 ? ' disabled' : ''}>‹</button>`
            + `<button class="btn mini" type="button" data-cls-down="${D.esc(cat.key)}" title="右移分类"${idx === categories.length - 1 ? ' disabled' : ''}>›</button>`
          : '';
        const dot = !readonly
          ? `<button class="cat-dot cat-dot-btn" type="button" style="--dot-color:${D.esc(cat.color || '#9e9e9e')}" data-cls-color="${D.esc(cat.key)}" title="选择分类颜色"></button>`
          : `<span class="cat-dot" style="--dot-color:${D.esc(cat.color || '#9e9e9e')}"></span>`;
        // 分类不区分内置/自定义：只有「默认隐藏」标签会在列头露出徽标。
        const badges = cat.hidden ? '<span class="cls-hidden">隐藏</span>' : '';
        const actions = `${moveBtns}`
          + `${!readonly ? `<button class="btn mini${cat.hidden ? ' active' : ''}" type="button" data-cls-hidden="${D.esc(cat.key)}" title="${cat.hidden ? '取消默认隐藏标签' : '打上默认隐藏标签（选择栏默认不列）'}">${cat.hidden ? '显示' : '隐藏'}</button>` : ''}`
          + `${!readonly ? `<button class="btn mini" type="button" data-cls-rename="${D.esc(cat.key)}" title="重命名分类">✎</button>` : ''}`
          + `${!readonly ? `<button class="btn mini" type="button" data-cls-remove="${D.esc(cat.key)}" title="删除该分类">×</button>` : ''}`;
        // 列拖拽把手：只有按住它才能拖动整列。
        // 不用「拖列头任意处」是因为列头里有改名输入框、色点按钮、隐藏/删除按钮，
        // 再叠加拖拽会让「想点按钮」变成「拖动了一列」。
        const grip = !readonly && categories.length > 1
          ? `<span class="cls-grip" draggable="true" data-cls-grip="${D.esc(cat.key)}" title="拖动调整分类顺序">⋮⋮</span>`
          : '';
        return `<div class="classify-col" data-cls-col="${D.esc(cat.key)}">
          <div class="classify-col-head">
            <div class="cls-head-main">${grip}${dot}${editingKey === cat.key
              ? `<input class="input cls-name-input" type="text" value="${D.esc(cat.label)}" data-cls-name="${D.esc(cat.key)}">`
              : `<b class="cls-label" data-cls-label="${D.esc(cat.key)}" title="双击改名">${D.esc(cat.label)}</b>`}
              <span class="count">${list.length}</span>${badges}</div>
            <div class="cls-actions">${actions}</div>
          </div>
          <div class="classify-items">${list.map(card).join('') || '<div class="tier-empty">空</div>'}</div>
        </div>`;
      }).join('') + '<div class="classify-add"><button class="btn" type="button" data-cls-add>'
        + '+ 新分类</button></div></div>';

      const render = () => {
        const hasResetAll = typeof o.onResetAll === 'function';
        el.innerHTML = '<div class="classify-tools">'
          + `<input class="input" type="search" placeholder="搜索箱子…" value="${D.esc(query)}" data-cls-search>`
          + `<button class="chip${onlyChanged ? ' active' : ''}" type="button" data-cls-changed>只看已改动</button>`
          + '<span class="spacer"></span>'
          + `${hasResetAll && !readonly ? '<button class="btn mini" type="button" data-cls-reset-all>恢复默认</button>' : ''}`
          + '</div>'
          + renderCols();
      };

      // 分类顺序变化：先本地重排并回调页面保存，页面刷新后以服务端顺序为准。
      const reorder = (key, dir) => {
        const idx = categories.findIndex((c) => c.key === key);
        const to = idx + dir;
        if (idx < 0 || to < 0 || to >= categories.length) return;
        const next = categories.slice();
        const cur = next.splice(idx, 1)[0];
        next.splice(to, 0, cur);
        categories = next;
        cb.onReorder(categories.map((c) => c.key));
        render();
      };

      // 双击分类名或点 ✎ 直接内联改名；Enter/失焦提交，Esc 取消，不再弹二级窗口。
      const startEdit = (key) => {
        editingKey = key;
        render();
        const input = el.querySelector('[data-cls-name]');
        if (input) {
          input.focus();
          input.select();
        }
      };

      const commitName = (input) => {
        const key = input.dataset.clsName;
        const label = String(input.value || '').trim();
        editingKey = '';
        const cat = categories.find((c) => c.key === key);
        if (!label || !cat || cat.label === label) {
          render();
          return;
        }
        cat.label = label;
        cb.onRenameCategory(key, label);
        render();
      };

      el.addEventListener('dblclick', (ev) => {
        const label = ev.target.closest('[data-cls-label]');
        if (label && !readonly) startEdit(label.dataset.clsLabel);
      });

      el.addEventListener('keydown', (ev) => {
        const input = ev.target.closest('[data-cls-name]');
        if (!input) return;
        if (ev.key === 'Enter') {
          ev.preventDefault();
          commitName(input);
        } else if (ev.key === 'Escape') {
          editingKey = '';
          render();
        }
      });

      el.addEventListener('focusout', (ev) => {
        const input = ev.target.closest('[data-cls-name]');
        if (input && editingKey) commitName(input);
      });

      el.addEventListener('click', (ev) => {
        const changed = ev.target.closest('[data-cls-changed]');
        if (changed) {
          onlyChanged = !onlyChanged;
          render();
          return;
        }
        const resetAllBtn = ev.target.closest('[data-cls-reset-all]');
        if (resetAllBtn) {
          if (!readonly) cb.onResetAll();
          return;
        }
        const up = ev.target.closest('[data-cls-up]');
        if (up) {
          reorder(up.dataset.clsUp, -1);
          return;
        }
        const down = ev.target.closest('[data-cls-down]');
        if (down) {
          reorder(down.dataset.clsDown, 1);
          return;
        }
        const hiddenToggle = ev.target.closest('[data-cls-hidden]');
        if (hiddenToggle) {
          if (!readonly) cb.onToggleHidden(hiddenToggle.dataset.clsHidden);
          return;
        }
        const rename = ev.target.closest('[data-cls-rename]');
        if (rename) {
          if (readonly) return;
          startEdit(rename.dataset.clsRename);
          return;
        }
        const colorBtn = ev.target.closest('[data-cls-color]');
        if (colorBtn) {
          if (!readonly) cb.onPickColor(colorBtn.dataset.clsColor);
          return;
        }
        const add = ev.target.closest('[data-cls-add]');
        if (add) {
          if (!readonly) cb.onAddCategory();
          return;
        }
        const remove = ev.target.closest('[data-cls-remove]');
        if (remove) {
          if (!readonly) cb.onRemoveCategory(remove.dataset.clsRemove);
          return;
        }
        const reset = ev.target.closest('[data-cls-reset]');
        if (reset) {
          if (!readonly) cb.onReset(reset.dataset.clsReset);
          return;
        }
        const cardEl = ev.target.closest('[data-cls-card]');
        if (cardEl) {
          if (readonly) return;
          selected = selected === cardEl.dataset.clsCard ? '' : cardEl.dataset.clsCard;
          render();
          return;
        }
        const col = ev.target.closest('[data-cls-col]');
        if (col && selected && !readonly) {
          cb.onMove(selected, col.dataset.clsCol);
          selected = '';
        }
      });

      // 搜索只重绘列容器，工具行保持不动，输入焦点不丢。
      el.addEventListener('input', (ev) => {
        const search = ev.target.closest('[data-cls-search]');
        if (!search) return;
        query = search.value;
        const cols = el.querySelector('.classify-cols');
        if (cols) {
          const wrap = document.createElement('div');
          wrap.innerHTML = renderCols();
          cols.replaceWith(wrap.firstElementChild);
        }
      });

      /* 拖拽有三个来源，用 dataTransfer 里的自定义 MIME 区分：
           application/x-di7d-card  —— 一张卡片（可能是跨列移动，也可能是同列排序）
           application/x-di7d-col   —— 一整列（调整分类顺序）
         两者分开是因为同一个「拖」动作在落点要做完全不同的事：
         卡片落到列上 = 改分类；卡片落到卡片之间 = 同列内排序；列落到列上 = 换列序。 */
      let draggingCard = '';
      let draggingCol = '';

      el.addEventListener('dragstart', (ev) => {
        const grip = ev.target.closest('[data-cls-grip]');
        if (grip && !readonly) {
          draggingCol = grip.dataset.clsGrip;
          draggingCard = '';
          if (ev.dataTransfer) {
            ev.dataTransfer.setData('application/x-di7d-col', draggingCol);
            ev.dataTransfer.effectAllowed = 'move';
          }
          grip.closest('.classify-col').classList.add('col-dragging');
          return;
        }
        const cardEl = ev.target.closest('[data-cls-card]');
        if (!cardEl || readonly) return;
        const id = cardEl.dataset.clsCard;
        selected = id;
        draggingCard = id;
        draggingCol = '';
        if (ev.dataTransfer) {
          ev.dataTransfer.setData('text/plain', id);
          ev.dataTransfer.setData('application/x-di7d-card', id);
          ev.dataTransfer.effectAllowed = 'move';
        }
      });

      el.addEventListener('dragend', () => {
        draggingCard = '';
        draggingCol = '';
        el.querySelectorAll('.col-dragging').forEach((n) => n.classList.remove('col-dragging'));
        el.querySelectorAll('.cls-drop-before, .cls-drop-after').forEach((n) => {
          n.classList.remove('cls-drop-before', 'cls-drop-after');
        });
      });

      /* moveKey 把 from 从 keys 里取出，插到 to 之前（after=false）或之后。
         keys 是完整顺序数组，回调 onReorder 要求提交全部分类 key。 */
      const moveKey = (keys, from, to, after) => {
        const rest = keys.filter((k) => k !== from);
        const at = rest.indexOf(to);
        if (at < 0) return keys;
        rest.splice(after ? at + 1 : at, 0, from);
        return rest;
      };

      /* clearDropMarks 清掉上一次落点提示。
         每个 dragover 都要先清再标：事件按块触发，不清理会留下一串残影。 */
      const clearDropMarks = () => {
        el.querySelectorAll('.dragover, .cls-drop-before, .cls-drop-after').forEach((n) => {
          n.classList.remove('dragover', 'cls-drop-before', 'cls-drop-after');
        });
      };

      /* dropTargetOf 判断当前落点想做哪件事。
         返回 {kind:'col'} 换分类 / {kind:'sort', before:卡片id|null} 同列内排序 /
         {kind:'reorder', col} 换列序。 */
      const dropTargetOf = (ev) => {
        const col = ev.target.closest('[data-cls-col]');
        if (!col) return null;
        if (draggingCol) return { kind: 'reorder', col };
        const cardEl = ev.target.closest('[data-cls-card]');
        if (draggingCard && cardEl && cardEl.dataset.clsCard !== draggingCard) {
          // 落在某张卡片的上下半区：上半 → 插到它前面，下半 → 插到它后面。
          // 用 getBoundingClientRect 的中点判断，比判断「最近的一个缝隙」简单可靠。
          const r = cardEl.getBoundingClientRect();
          const after = ev.clientY > r.top + r.height / 2;
          return { kind: 'sort', col, cardEl, after };
        }
        return { kind: 'col', col };
      };

      el.addEventListener('dragover', (ev) => {
        if (readonly) return;
        const t = dropTargetOf(ev);
        if (!t) return;
        ev.preventDefault();
        if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'move';
        clearDropMarks();
        if (t.kind === 'reorder' || t.kind === 'col') {
          t.col.classList.add('dragover');
        } else {
          t.cardEl.classList.add(t.after ? 'cls-drop-after' : 'cls-drop-before');
        }
      });

      el.addEventListener('dragleave', (ev) => {
        const col = ev.target.closest('[data-cls-col]');
        if (col && !col.contains(ev.relatedTarget)) col.classList.remove('dragover');
      });

      el.addEventListener('drop', (ev) => {
        if (readonly) return;
        const t = dropTargetOf(ev);
        if (!t) return;
        ev.preventDefault();
        const colKey = t.col.dataset.clsCol;
        clearDropMarks();

        if (t.kind === 'reorder') {
          // 换列序：把被拖的列插到目标列之前/之后（按落点在目标列左半还是右半）。
          const r = t.col.getBoundingClientRect();
          const after = ev.clientX > r.left + r.width / 2;
          const from = draggingCol;
          draggingCol = '';
          if (from && from !== colKey) cb.onReorder(moveKey(categories.map((c) => c.key), from, colKey, after));
          return;
        }

        let id = '';
        if (ev.dataTransfer) {
          id = ev.dataTransfer.getData('application/x-di7d-card')
            || ev.dataTransfer.getData('text/plain') || '';
        }
        if (!id) return;

        if (t.kind === 'sort') {
          // 同列内排序：只重排该列的 id 数组，不碰分类归属。
          const list = items.filter((it) => it.group === colKey).map((it) => it.id);
          const target = t.cardEl.dataset.clsCard;
          const rest = list.filter((x) => x !== id);
          const at = rest.indexOf(target);
          if (at < 0) return;
          rest.splice(t.after ? at + 1 : at, 0, id);
          draggingCard = '';
          cb.onSortItems(colKey, rest);
          return;
        }

        draggingCard = '';
        cb.onMove(id, colKey);
      });

      render();

      return {
        el,
        setData(next) {
          const d = next || {};
          categories = d.categories || [];
          items = d.items || [];
          if ('readonly' in d) readonly = !!d.readonly;
          render();
        },
        setReadonly(v) {
          readonly = !!v;
          render();
        },
        destroy() { el.remove(); },
      };
    },
  };
  /* ---------- 箱子来源分类（全局缓存） ---------- */

  // 网页里所有「手提箱」相关展示统一从这里取分类：
  // load() 拉一次 /api/boxes/sources 并缓存；badge(configId) 返回「色点 + 分类名」HTML。
  // 页面在 enter 时 await load()，渲染箱子名时用 badge()，保证看板、下拉、物品卡、
  // 平衡表看到的是同一份分类（含自定义分类与覆盖）。
  comp.boxSources = {
    categories: [],
    list: [],
    byId: {},
    // boxOrder 是「分类 key → 该分类内的箱子 configId 顺序」。
    // 组件必须一起缓存它：④ 要用它排块内的箱子，否则「在分类页拖好的顺序」
    // 到④就退回中文名排序，两个页面看到的顺序不一致。
    boxOrder: {},
    loaded: false,
    async load(force) {
      if (this.loaded && !force) return this;
      const d = await D.api('GET', '/api/boxes/sources');
      this.categories = d.categories || [];
      this.list = d.boxes || [];
      this.boxOrder = d.boxOrder || {};
      this.byId = {};
      for (const it of this.list) this.byId[it.configId] = it;
      this.loaded = true;
      return this;
    },
    get(configId) { return this.byId[configId] || null; },
    category(configId) {
      const it = this.get(configId);
      if (!it) return null;
      return this.categories.find((c) => c.key === it.group) || null;
    },
    label(configId) {
      const cat = this.category(configId);
      return cat ? cat.label : '';
    },
    // 「默认隐藏」标签：分类级开关，选择栏等调用方用下面这组函数做过滤，
    // 不用自己判断 hidden 字段，保证所有入口的展开/收起逻辑一致。
    hiddenCount() { return this.categories.filter((c) => c.hidden).length; },
    isHiddenCategory(key) {
      const c = this.categories.find((x) => x.key === key);
      return !!(c && c.hidden);
    },
    isHidden(configId) {
      const it = this.get(configId);
      return it ? this.isHiddenCategory(it.group) : false;
    },
    visibleCategories(showHidden) {
      return this.categories.filter((c) => showHidden || !c.hidden);
    },
    visibleList(showHidden) {
      return this.list.filter((it) => showHidden || !this.isHiddenCategory(it.group));
    },
    // 返回空串表示没有分类信息（例如目录缺失），调用方按无标签处理。
    badge(configId) {
      const cat = this.category(configId);
      if (!cat) return '';
      return `<span class="box-src"><span class="box-src-dot" style="--dot-color:${D.esc(cat.color || '#9e9e9e')}"></span>${D.esc(cat.label)}</span>`;
    },
  };

  /* ---------- 岛屿左右栏：侧栏选岛 + 主区一岛一屏 ----------

     两个按岛页面（配置表·岛屿 / 玩家存档·岛屿）用同一套骨架：左边列出全部岛，
     右边只渲染选中的那一座。做成组件而不是各写一遍，是因为「侧栏怎么标状态」
     一旦两边不一致，同一座岛在两个页面看起来就是两座不同的岛。

       islandRail.create({ onSelect }) -> { el, setData({islands, selected}) }
         islands[]: {configId, name, index, badge?, badgeTone?, meta?}
           badge      —— 行尾短标签（已通关 / 当前 / 教程）
           badgeTone  —— ok / warn / ''（对应 .tag 的配色变体）
           meta       —— 悬停提示里的补充说明
     选中态由 setData 决定，点击只回调 onSelect(configId)，重建交给调用方。 */
  comp.islandRail = {
    create(opts) {
      const o = opts || {};
      const onSelect = typeof o.onSelect === 'function' ? o.onSelect : () => {};
      const el = document.createElement('div');
      el.className = 'island-rail';

      const render = (data) => {
        const d = data || {};
        const islands = d.islands || [];
        el.innerHTML = '';
        const head = document.createElement('div');
        head.className = 'island-rail-head';
        head.textContent = `岛屿（${islands.length}）`;
        el.append(head);
        for (const is of islands) {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = 'island-rail-item' + (is.configId === d.selected ? ' active' : '');
          btn.dataset.island = is.configId;
          if (is.configId === d.selected) btn.setAttribute('aria-current', 'true');
          if (is.meta) btn.title = is.meta;
          const name = document.createElement('span');
          name.className = 'island-rail-name';
          name.textContent = is.name;
          btn.append(name);
          if (is.badge) {
            const tag = document.createElement('span');
            tag.className = 'tag' + (is.badgeTone ? ' ' + is.badgeTone : '');
            tag.textContent = is.badge;
            btn.append(tag);
          }
          btn.addEventListener('click', () => {
            if (is.configId === d.selected) return;
            onSelect(is.configId);
          });
          el.append(btn);
        }
      };

      return {
        el,
        setData(data) { render(data); },
      };
    },
  };

  /* ---------- 可折叠栏位（带记忆） ----------

     页面写 <section class="fold-sec" data-fold="key"><div class="fold-head">…</div><div class="fold-body">…</div></section>，
     mount() 负责：给标题行加折叠按钮、按 localStorage 恢复上一次的展开状态、点击时存回去。

     为什么用「点标题行折叠」而不是 <details>：<details> 的展开状态无法在不重建 DOM 的
     前提下恢复（面板会反复重绘栏位内容），而记忆必须跨刷新、跨页生效。
     storageKey 由调用方给：两页各存各的，互不覆盖。 */
  comp.folds = {
    mount(root, storageKey) {
      if (!root || !storageKey) return null;
      let state = {};
      try {
        state = JSON.parse(window.localStorage.getItem(storageKey) || '{}') || {};
      } catch (e) {
        state = {};
      }
      const save = () => {
        try { window.localStorage.setItem(storageKey, JSON.stringify(state)); } catch (e) { /* 无存储权限时只是不记忆 */ }
      };
      const sections = () => Array.from(root.querySelectorAll('[data-fold]'));
      const apply = (sec, open) => {
        const key = sec.dataset.fold;
        state[key] = open;
        sec.classList.toggle('open', open);
        const head = sec.querySelector('.fold-head');
        if (head) {
          head.setAttribute('aria-expanded', open ? 'true' : 'false');
          const caret = head.querySelector('.fold-caret');
          if (caret) caret.textContent = open ? '▾' : '▸';
        }
      };
      for (const sec of sections()) {
        const key = sec.dataset.fold;
        const head = sec.querySelector('.fold-head');
        if (!head) continue;
        const caret = document.createElement('span');
        caret.className = 'fold-caret';
        head.prepend(caret);
        head.setAttribute('role', 'button');
        head.setAttribute('tabindex', '0');
        // 默认展开：方案里的「可以收起」是可选动作，不是默认隐藏。
        apply(sec, state[key] !== false);
        const toggle = (ev) => {
          // 标题行里可能有按钮（如「全部展开」），点它们不该连带折叠整节。
          if (ev.target.closest('button, a, input, select')) return;
          apply(sec, !sec.classList.contains('open'));
          save();
        };
        head.addEventListener('click', toggle);
        head.addEventListener('keydown', (ev) => {
          if (ev.key === 'Enter' || ev.key === ' ') {
            ev.preventDefault();
            toggle(ev);
          }
        });
      }
      return {
        isOpen(key) { return state[key] !== false; },
        setOpen(key, open) {
          const sec = root.querySelector(`[data-fold="${key}"]`);
          if (sec) { apply(sec, open); save(); }
        },
        // 内容重绘后新增的栏位也要挂上折叠行为：调用方在重绘后重新 mount 一次即可，
        // 状态从同一个 storageKey 读回，用户看不到闪烁。
        refresh() { return comp.folds.mount(root, storageKey); },
      };
    },
  };

  /* ---------- 统一三态 ----------
     加载 / 空 / 错误三种占位原先由各页手拼：有的是 <div class="muted">加载中…</div>，
     有的是 <tr><td colspan=…>，字号和留白都不一致。这里给一个函数，页面只管传状态。
       state(kind, text?, opts?) -> HTMLElement
       kind: 'loading' | 'empty' | 'error'
       opts.compact  —— 收紧上下留白，用于卡片内的小块区域
       opts.block    —— 居中大留白，用于整块内容为空
       opts.retry    —— 错误态的重试回调，传了就渲染「重试」按钮 */
  comp.state = function (kind, text, opts) {
    const o = opts || {};
    const wrap = document.createElement('div');
    wrap.className = 'state ' + (kind || 'empty');
    if (o.compact) wrap.classList.add('compact');
    if (kind === 'empty' && o.block) wrap.classList.add('empty-block');
    const icons = { loading: '◌', empty: '—', error: '!' };
    wrap.append(D.el('span', { class: 'state-icon', text: icons[kind] || '—' }));
    wrap.append(D.el('span', { class: 'state-text', text: text || defaultStateText(kind) }));
    if (kind === 'error' && typeof o.retry === 'function') {
      wrap.append(D.el('span', { class: 'spacer' }));
      wrap.append(D.el('button', {
        class: 'btn mini', type: 'button', text: '重试', onclick: o.retry,
      }));
    }
    return wrap;
  };

  function defaultStateText(kind) {
    if (kind === 'loading') return '加载中…';
    if (kind === 'error') return '加载失败';
    return '暂无数据';
  }

  // 把容器内容换成某个状态：页面常见写法是「先显示加载中，拿到数据再重绘」。
  comp.showState = function (container, kind, text, opts) {
    if (!container) return null;
    container.innerHTML = '';
    const node = comp.state(kind, text, opts);
    container.append(node);
    return node;
  };
})();

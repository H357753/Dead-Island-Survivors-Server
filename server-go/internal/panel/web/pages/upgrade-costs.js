// 升级花费页：物品各等级升级要多少金币，按稀有度与类型筛选后批量改。
//
// 本页在 控制台修改方案.md 的重排里已退出导航，只保留深链 #upgrade-costs 直达：
// 同一份数据现在由「配置表 · 收集品」按自定义分类提供，且那里金币与卡数都能改。
// 这一页留着是因为「按稀有度 × 类型」的二维筛选是收集品页没有的维度。
//
// 数据口径没变：读 `/api/balance` 的 upgrades 部分；
// 用 `PUT /api/balance {kind:'upgradeBulk', cells}` 批量写、
// 单条写用 `{kind:'upgrade', guid, level, coins}`，落 `server/upgrade_costs.json`。
'use strict';

(() => {
  const BAL_TYPE = { 2: '武器', 3: '陷阱/设施', 4: '船部件', 6: '消耗品', 7: '英雄' };
  // 用词跟游戏本地化表 RarityType_*（通用/稀有/史诗/传说）。
  const BAL_RARITY = ['通用', '稀有', '史诗', '传说'];
  const API_BALANCE = '/api/balance';

  let form = null;
  let state = null;
  let refs = null;
  let syncBar = null;

  const upgradeKey = (guid, level) => `upgrade|${guid}|${level}|coins`;

  function makeButton(label, className, onClick) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = className;
    btn.textContent = label;
    btn.addEventListener('click', onClick);
    return btn;
  }

  function emptyRow(colSpan, text) {
    const tr = document.createElement('tr');
    const td = document.createElement('td');
    td.colSpan = colSpan;
    const box = document.createElement('div');
    box.className = 'empty compact';
    box.textContent = text;
    td.append(box);
    tr.append(td);
    return tr;
  }

  function setStatus(text, tone) {
    refs.statusText.textContent = text;
    refs.statusDot.className = tone ? `dot ${tone}` : 'dot';
  }

  function setBusy(next) {
    state.busy = next;
    refs.reloadBtn.disabled = next;
  }

  function applyInteger(raw) {
    if (raw === '') return null;
    const n = Number(raw);
    if (!Number.isInteger(n) || n < 0) return null;
    return n;
  }

  function refreshMarks() {
    refs.body.querySelectorAll('[data-dirty-key]').forEach((node) => {
      node.classList.toggle('dirty', form.has(node.dataset.dirtyKey));
    });
  }

  function onUpgradeInput(item, level, input) {
    const n = applyInteger(input.value);
    if (n === null) return;
    const original = item.levels[level] ? item.levels[level].coins : null;
    const key = upgradeKey(item.guid, level);
    if (n === original) {
      form.delete(key);
      input.classList.remove('dirty');
    } else {
      form.set(key, { kind: 'upgrade', guid: item.guid, level, coins: n });
      input.classList.add('dirty');
    }
  }

  function filteredUpgrades() {
    const { rarities, types } = state.bulk;
    const q = state.query;
    return state.upgrades.filter((item) => {
      // 稀有度/类型是筛选条件：选中「通用」后表格里就只剩通用，所见即所改。
      if (rarities.size > 0 && !rarities.has(item.rarity)) return false;
      if (types.size > 0 && !types.has(item.type)) return false;
      if (!q) return true;
      // 中文名、配置名、guid 都能搜：改价时手里可能只有其中一种。
      const name = (item.zh || item.name || '').toLowerCase();
      const config = (item.name || '').toLowerCase();
      const guid = (item.guid || '').toLowerCase();
      return name.includes(q) || config.includes(q) || guid.includes(q);
    });
  }

  /* ---------- 批量调整 ---------- */

  // 批量只改「当前筛选出来且被勾选」的物品：被筛掉的行就算之前勾过也不参与，
  // 否则用户看不到的行被改掉，无从核对。
  function bulkTargets() {
    const visible = new Set(filteredUpgrades().map((it) => it.guid));
    return state.upgrades.filter((it) => visible.has(it.guid) && state.bulk.selected.has(it.guid));
  }

  // bulkLevel / bulkValue 只接受非负整数：界面上的「N 级」就是 levels[N]，
  // 0 级是初始状态（固定 1 卡 0 币），所以等级从 1 起。
  function bulkLevel() {
    const raw = refs.bulkLevel.value.trim();
    if (raw === '') return null;
    const n = Number(raw);
    if (!Number.isInteger(n) || n < 1) return null;
    return n;
  }

  function bulkValue() {
    const raw = refs.bulkValue.value.trim();
    if (raw === '') return null;
    const n = Number(raw);
    if (!Number.isInteger(n) || n < 0) return null;
    return n;
  }

  // bulkCells 只算「有这一级、且值真的会变」的格子：等级数不同的物品各算各的，
  // 值没变的不标脏，避免保存按钮的计数虚高。
  function bulkCells(items, level, coins) {
    const cells = [];
    for (const it of items) {
      const levels = Array.isArray(it.levels) ? it.levels : [];
      if (level >= levels.length) continue;
      const pending = form.get(upgradeKey(it.guid, level));
      const now = pending ? pending.coins : levels[level].coins;
      if (coins === now) continue;
      cells.push({ guid: it.guid, level, coins });
    }
    return cells;
  }

  // syncBulkHeader 维护表头全选框的三态：全选 / 部分 / 未选。
  function syncBulkHeader() {
    const visible = filteredUpgrades();
    const checked = visible.filter((it) => state.bulk.selected.has(it.guid)).length;
    const box = refs.checkAll;
    if (box) {
      box.checked = visible.length > 0 && checked === visible.length;
      box.indeterminate = checked > 0 && checked < visible.length;
      box.disabled = visible.length === 0;
    }
    return { visible: visible.length, checked };
  }

  function updateBulkHint() {
    const items = bulkTargets();
    const level = bulkLevel();
    const value = bulkValue();
    const cells = (level === null || value === null) ? [] : bulkCells(items, level, value);
    const { visible, checked } = syncBulkHeader();
    const parts = [`显示 ${visible} 件`, `已勾选 ${checked} 件`];
    if (level !== null && value !== null) parts.push(`${cells.length} 格待改`);
    refs.bulkHint.textContent = parts.join(' · ');
    refs.bulkApply.disabled = cells.length === 0;
  }

  async function applyBulk() {
    const level = bulkLevel();
    const value = bulkValue();
    if (level === null || value === null) {
      DI7D.toast('等级要从 1 起，金币要填非负整数', 'err');
      return;
    }
    const items = bulkTargets();
    const cells = bulkCells(items, level, value);
    if (cells.length === 0) {
      DI7D.toast('没有勾选可改的格子', 'err');
      return;
    }
    const ok = await DI7D.confirm({
      title: '批量调整升级花费',
      body: `将把已勾选的 ${items.length} 件物品的「${level} 级」金币设为 ${value}，共 ${cells.length} 格。`
        + '没有该等级的物品会跳过；只改金币，不动卡数；保存时会自动备份旧数据。',
      confirmText: '应用',
    });
    if (!ok) return;
    for (const cell of cells) {
      form.set(upgradeKey(cell.guid, cell.level), {
        kind: 'upgrade', guid: cell.guid, level: cell.level, coins: cell.coins,
      });
    }
    renderUpgrades();
    DI7D.toast(`已标记 ${cells.length} 处改动，点「保存改动」写入`, 'ok');
  }

  function buildBulkChips() {
    refs.rarityChips.textContent = '';
    BAL_RARITY.forEach((name, index) => {
      const chip = makeButton(name, 'chip', () => toggleBulkChip('rarities', index));
      chip.classList.toggle('active', state.bulk.rarities.has(index));
      refs.rarityChips.append(chip);
    });
    refs.typeChips.textContent = '';
    Object.entries(BAL_TYPE).forEach(([raw, name]) => {
      const value = Number(raw);
      const chip = makeButton(name, 'chip', () => toggleBulkChip('types', value));
      chip.classList.toggle('active', state.bulk.types.has(value));
      refs.typeChips.append(chip);
    });
  }

  function toggleBulkChip(bucket, value) {
    const set = state.bulk[bucket];
    if (set.has(value)) set.delete(value);
    else set.add(value);
    buildBulkChips();
    // 筛选条件变了，表格要按新条件重绘；勾选集合保留，只是被筛掉的行不参与批量。
    renderUpgrades();
  }

  function renderUpgrades() {
    refs.upgradeRows.textContent = '';
    const list = filteredUpgrades();
    refs.upgradeCount.textContent = `共 ${state.upgrades.length} 件，显示 ${list.length} 件`;
    if (!list.length) {
      refs.upgradeRows.append(emptyRow(5, state.query ? '没有匹配的物品' : '没有读到升级数据'));
      return;
    }
    for (const item of list) refs.upgradeRows.append(upgradeRow(item));
    updateBulkHint();
  }

  function upgradeRow(item) {
    const tr = document.createElement('tr');
    tr.className = 'bal-row';

    // 勾选列是批量的作用域：不勾任何行时「应用到已勾选」保持禁用。
    const checkTd = document.createElement('td');
    checkTd.className = 'bal-check-cell';
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.className = 'bal-check';
    box.checked = state.bulk.selected.has(item.guid);
    tr.classList.toggle('selected', box.checked);
    box.addEventListener('change', () => {
      if (box.checked) state.bulk.selected.add(item.guid);
      else state.bulk.selected.delete(item.guid);
      tr.classList.toggle('selected', box.checked);
      updateBulkHint();
    });
    checkTd.append(box);
    tr.append(checkTd);

    const nameTd = document.createElement('td');
    // 界面上显示中文名就够；悬停不再挂配置名与 GUID——那是排查用的信息，
    // 改价的人只需要认得出这是哪件东西。
    nameTd.textContent = item.zh || item.name;
    nameTd.title = item.zh ? `${item.zh}\n${BAL_RARITY[item.rarity] || ''}` : item.name;
    tr.append(nameTd);

    const rarityTd = document.createElement('td');
    rarityTd.textContent = BAL_RARITY[item.rarity] || item.rarity;
    tr.append(rarityTd);

    const typeTd = document.createElement('td');
    typeTd.textContent = BAL_TYPE[item.type] || item.type;
    tr.append(typeTd);

    // 1→2 级金币就是 levels[1]，与展开行里的「1 级」共用同一个脏值键。
    const levels = Array.isArray(item.levels) ? item.levels : [];
    const first = levels[1];
    const coinsTd = document.createElement('td');
    coinsTd.className = 'num';
    if (first) {
      const key = upgradeKey(item.guid, 1);
      const pending = form.get(key);
      const input = document.createElement('input');
      input.type = 'number';
      input.min = '0';
      input.step = '1';
      input.className = 'cell-input';
      input.value = String(pending ? pending.coins : first.coins);
      input.dataset.dirtyKey = key;
      if (pending) input.classList.add('dirty');
      input.addEventListener('input', () => onUpgradeInput(item, 1, input));
      coinsTd.append(input);
    } else {
      coinsTd.textContent = '-';
    }
    tr.append(coinsTd);

    tr.addEventListener('click', (ev) => {
      if (ev.target.tagName === 'INPUT') return;
      toggleDetail(tr, item);
    });
    return tr;
  }

  function toggleDetail(tr, item) {
    const next = tr.nextElementSibling;
    if (next && next.classList.contains('bal-detail')) {
      next.remove();
      return;
    }
    const levels = Array.isArray(item.levels) ? item.levels : [];
    const detail = document.createElement('tr');
    detail.className = 'bal-detail';
    const td = document.createElement('td');
    td.colSpan = 5;
    const wrap = document.createElement('div');
    wrap.className = 'bal-levels';
    levels.forEach((level, index) => {
      // 0 级是初始状态，恒定 1 卡 0 币，没有可编辑意义。
      if (index === 0) return;
      const label = document.createElement('label');
      const text = document.createElement('span');
      text.textContent = `${index} 级`;
      const input = document.createElement('input');
      input.type = 'number';
      input.min = '0';
      input.step = '1';
      input.className = 'cell-input';
      const key = upgradeKey(item.guid, index);
      const pending = form.get(key);
      input.value = String(pending ? pending.coins : level.coins);
      input.dataset.dirtyKey = key;
      if (pending) input.classList.add('dirty');
      input.addEventListener('input', () => onUpgradeInput(item, index, input));
      label.append(text, input);
      wrap.append(label);
    });
    td.append(wrap);
    detail.append(td);
    tr.after(detail);
  }

  // 升级花费攒成一次 bulk 写：逐格 PUT 会有几百次往返，中途失败还会留下半截改动。
  async function flushDirty() {
    const cells = [];
    const cellKeys = [];
    form.each((key, patch) => {
      if (patch.kind === 'upgrade') {
        cells.push({ guid: patch.guid, level: patch.level, coins: patch.coins });
        cellKeys.push(key);
      }
    });
    let failure = null;
    if (cells.length > 0) {
      try {
        await DI7D.api('PUT', API_BALANCE, { kind: 'upgradeBulk', cells });
        for (const key of cellKeys) form.delete(key);
      } catch (e) {
        failure = e;
      }
    }
    refreshMarks();
    if (failure) throw failure;
  }

  async function load() {
    if (state.busy) return;
    setBusy(true);
    setStatus('加载中…', 'off');
    try {
      const data = (await DI7D.api('GET', API_BALANCE)) || {};
      state.upgrades = data.upgrades || [];
      form.clear();
      // 重新读取后搜索框里的词仍然有效，按它重算过滤，避免列表与输入框对不上。
      state.query = refs.search.value.trim().toLowerCase();
      renderUpgrades();
      setStatus(`${state.upgrades.length} 件物品`, 'on');
    } catch (e) {
      setStatus(`读取失败：${e.message}`, 'bad');
      DI7D.toast(e.message, 'err');
    } finally {
      setBusy(false);
    }
  }

  async function save() {
    const count = form.count();
    if (!count || state.busy) return;
    setBusy(true);
    let ok = false;
    try {
      ok = await DI7D.confirm({
        title: '保存升级花费',
        body: `将保存 ${count} 处数值。保存前会自动留一份旧数据。`,
        confirmText: '写入',
      });
    } catch (e) {
      DI7D.toast(e.message, 'err');
    }
    if (!ok) {
      setBusy(false);
      return;
    }
    try {
      await flushDirty();
      DI7D.toast('已写入，重启服务端后生效', 'ok');
    } catch (e) {
      DI7D.toast(`写入失败：${e.message}`, 'err');
      setBusy(false);
      return;
    }
    setBusy(false);
    // 写成功后重新读取：展开行里的数字都按数据重算，不刷新会显回旧数。
    await load();
  }

  DI7D.page({
    id: 'upgrade-costs',
    title: '升级花费',
    type: 'config',
    group: '经济',
    icon: '⊘',
    desc: '物品从 1 级升到满级各要多少金币，可按稀有度与类型批量改，改完需重启服务端',
    order: 20,
    hidden: true,

    async mount({ body, actions }) {
      form = DI7D.form.create('upgrade-costs');
      state = {
        upgrades: [],
        query: '',
        busy: false,
        // 批量调整：rarities/types 是表格筛选条件，selected 是勾选的 guid；
        // 只有「筛选结果里且被勾选」的行才会被改。
        bulk: { rarities: new Set(), types: new Set(), selected: new Set() },
      };
      refs = { body };


      const toolbar = document.createElement('div');
      toolbar.className = 'toolbar';
      toolbar.innerHTML = `
        <span class="status-line">
          <span class="dot off" data-ref="statusDot"></span>
          <span data-ref="statusText">加载中…</span>
        </span>
        <span class="spacer"></span>
      `;
      body.append(toolbar);
      refs.statusDot = toolbar.querySelector('[data-ref="statusDot"]');
      refs.statusText = toolbar.querySelector('[data-ref="statusText"]');

      syncBar = DI7D.components.gamedataSync.mount(body, {
        onStatus: (text, tone) => {
          refs.statusText.textContent = text;
          refs.statusDot.className = tone ? `dot ${tone}` : 'dot';
        },
        saveDirty: flushDirty,
        dirtyHint: () => (form.count() ? `${form.count()} 处升级花费` : ''),
        onDone: load,
      });

      body.insertAdjacentHTML('beforeend', `
        <div class="card">
          <div class="card-head">
            <h2>升级花费</h2>
            <span class="spacer"></span>
            <span class="card-sub" data-ref="upgradeCount"></span>
          </div>
          <div class="toolbar">
            <input class="input" type="search" data-ref="search" placeholder="搜索物品名，如 Hero_SamB / Flamer">
          </div>
          <div class="bulk-bar">
            <span class="bulk-title">筛选</span>
            <div class="chips" data-ref="rarityChips"></div>
            <div class="chips" data-ref="typeChips"></div>
            <span class="spacer"></span>
            <label class="bulk-field">等级
              <input class="cell-input bulk-num" type="number" min="1" step="1" data-ref="bulkLevel" value="1">
            </label>
            <label class="bulk-field">金币
              <input class="cell-input bulk-num" type="number" min="0" step="1" data-ref="bulkValue" placeholder="金币">
            </label>
            <button class="btn" type="button" data-ref="bulkApply" disabled>应用到已勾选</button>
            <span class="card-sub" data-ref="bulkHint"></span>
          </div>
          <div class="table-wrap sticky-head">
            <table class="tbl edit-tbl">
              <thead>
                <tr>
                  <th class="bal-check-cell"><input class="bal-check" type="checkbox" data-ref="checkAll" title="全选当前筛选结果"></th>
                  <th>物品</th><th>稀有度</th><th>类型</th><th class="num">1→2 级金币</th>
                </tr>
              </thead>
              <tbody data-ref="upgradeRows"></tbody>
            </table>
          </div>
          <p class="hint">点物品行展开编辑各级花费。「同步到游戏」把改动保存后，同步进客户端资产
            <span class="mono">gamedata</span>、推送到设备并冷启动客户端；服务端数值靠重启服务端生效（同步时一并完成）。</p>
        </div>
      `);

      refs.upgradeRows = body.querySelector('[data-ref="upgradeRows"]');
      refs.upgradeCount = body.querySelector('[data-ref="upgradeCount"]');
      refs.search = body.querySelector('[data-ref="search"]');
      refs.rarityChips = body.querySelector('[data-ref="rarityChips"]');
      refs.typeChips = body.querySelector('[data-ref="typeChips"]');
      refs.bulkLevel = body.querySelector('[data-ref="bulkLevel"]');
      refs.bulkValue = body.querySelector('[data-ref="bulkValue"]');
      refs.bulkApply = body.querySelector('[data-ref="bulkApply"]');
      refs.bulkHint = body.querySelector('[data-ref="bulkHint"]');
      refs.checkAll = body.querySelector('[data-ref="checkAll"]');

      refs.reloadBtn = makeButton('重新读取', 'btn', () => load());
      actions.append(refs.reloadBtn, form.button('保存改动', save));

      refs.search.addEventListener('input', () => {
        state.query = refs.search.value.trim().toLowerCase();
        renderUpgrades();
      });

      buildBulkChips();
      refs.checkAll.addEventListener('change', () => {
        const on = refs.checkAll.checked;
        for (const it of filteredUpgrades()) {
          if (on) state.bulk.selected.add(it.guid);
          else state.bulk.selected.delete(it.guid);
        }
        renderUpgrades();
      });
      refs.bulkLevel.addEventListener('input', updateBulkHint);
      refs.bulkValue.addEventListener('input', updateBulkHint);
      refs.bulkApply.addEventListener('click', applyBulk);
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

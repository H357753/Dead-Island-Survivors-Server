// 玩家存档 · 岛屿页：一整页只显示一座岛的运行态，左侧栏列出全部岛屿并标出通关状态。
//
// 布局与「配置表 · 岛屿」一致（侧栏选岛 + 主区一岛一屏），差别只在内容：
// 配置表侧改的是写进 server/*.json 的规则，这一页读写的是 server/saves/ 里
// 这一局的进度，改完下次客户端轮询就生效。
//
// 三块内容按 控制台修改方案.md 的顺序：
//   ① 已拯救幸存者 / 总数（含占比）
//   ② 幸存者峰值与当前阶段
//   ③ 实时任务：任务类型 + 剩余时间 + 移除按钮
//
// 数据来源：
//   GET /api/islands                     全部岛的进度摘要（侧栏与比分）
//   GET /api/islands/{id}/quests         选中岛的阶段、运行时任务
//   PUT /api/islands/{id}/quests         任务操作（移除、设为当前阶段）
//   PUT /api/islands                     改进度（幸存者/峰值/钢铁）
//   PUT /api/islands/current             切换当前岛——全站唯一入口，就在本页
//
// 教程岛全程只读：它的进度由 island_state.stage 折算，改 survivors 会和任务链打架。
'use strict';

(() => {
  const FOLD_KEY = 'di7d.island-progress.folds';

  let form = null;
  let state = null;
  let refs = null;
  let rail = null;
  let folds = null;

  const progressKey = (id, field) => `${id}|${field}`;

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text != null) node.textContent = text;
    return node;
  }

  function setStatus(text, tone) {
    if (!refs || !refs.statusText) return;
    refs.statusText.textContent = text;
    refs.statusDot.className = tone ? `dot ${tone}` : 'dot';
  }

  function applyInteger(raw) {
    if (raw === '') return null;
    const n = Number(raw);
    if (!Number.isInteger(n) || n < 0) return null;
    return n;
  }

  /* ---------- 侧栏 ---------- */

  function railData() {
    return {
      selected: state.selected,
      islands: state.list.map((is) => ({
        configId: is.configId,
        name: is.name,
        index: is.index,
        // 方案明确要求侧栏给出是否通关，所以这一项不折叠进悬停提示。
        badge: is.tutorial ? '教程' : (is.finished ? '已通关' : (is.current ? '当前' : (is.unlocked ? '' : '未解锁'))),
        badgeTone: is.finished ? 'ok' : (is.tutorial ? 'warn' : (is.unlocked ? '' : 'warn')),
        meta: `序号 ${is.index} · 幸存者 ${is.survivors}/${is.goal}${is.hordeCount ? ` · 尸群 ${is.hordeCount}` : ''}`,
      })),
    };
  }

  async function selectIsland(id) {
    if (!id || id === state.selected || state.loading) return;
    if (form.count() > 0) {
      const ok = await DI7D.confirm({
        title: '有未保存改动',
        body: `当前岛有 ${form.count()} 处改动还没保存，换岛后会丢失。`,
        confirmText: '继续换岛',
      });
      if (!ok) return;
    }
    state.selected = id;
    rail.setData(railData());
    await loadDetail(id);
  }

  /* ---------- 渲染 ---------- */

  function foldSection(key, title, hint) {
    const sec = el('section', 'fold-sec');
    sec.dataset.fold = key;
    const head = el('div', 'fold-head');
    head.append(el('h2', null, title));
    if (hint) head.append(el('span', 'card-sub', hint));
    const body = el('div', 'fold-body');
    sec.append(head, body);
    return { sec, body };
  }

  // 剩余时间是这一页最常看的信息，统一在表里按毫秒时间戳现算，
  // 不让服务端下发「还剩多少」——那样每次刷新都要重算一遍，且两处口径会分叉。
  function leftText(at) {
    const ms = Number(at) || 0;
    if (!ms) return '—';
    return DI7D.fmt.left(ms - Date.now());
  }

  function progressCard(island) {
    const survivors = island.survivors;
    const goal = island.goal;
    const pct = goal > 0 ? Math.min(100, Math.round((survivors / goal) * 100)) : 0;

    const sec = foldSection('progress', '幸存者进度', '已拯救人数与救援目标');
    const statRow = el('div', 'island-stats');

    // 每张卡只出现一个数字：可改的给输入框，只读的给文本。
    // 早先「文本值 + 输入框」并列，同一个数显示两遍，反倒分不清该改哪个。
    const survivorsBox = el('div', 'island-stat');
    survivorsBox.append(el('span', 'island-stat-label', '已拯救幸存者'));
    const value = el('span', 'island-stat-value');
    if (island.tutorial) {
      value.append(document.createTextNode(String(survivors)));
    } else {
      value.append(docNumber(survivors, progressKey(island.configId, 'survivors'),
        { configId: island.configId, field: 'survivors' }, {}));
    }
    value.append(el('span', 'island-stat-unit', `/ ${goal}（${pct}%）`));
    survivorsBox.append(value);
    statRow.append(survivorsBox);

    const peakBox = el('div', 'island-stat');
    peakBox.append(el('span', 'island-stat-label', '幸存者峰值'));
    const peakValue = el('span', 'island-stat-value');
    if (island.tutorial) peakValue.append(document.createTextNode(String(island.survivorsPeak)));
    else {
      peakValue.append(docNumber(island.survivorsPeak, progressKey(island.configId, 'survivorsPeak'),
        { configId: island.configId, field: 'survivorsPeak' }, {}));
    }
    peakBox.append(peakValue);
    statRow.append(peakBox);

    const stageBox = el('div', 'island-stat');
    stageBox.append(el('span', 'island-stat-label', '当前阶段'));
    const stages = state.detail && state.detail.stages ? state.detail.stages : [];
    const stageIdx = state.detail ? state.detail.progress.stageIndex : 0;
    const stageValue = el('span', 'island-stat-value island-stat-text',
      stages.length ? `第 ${stageIdx + 1} / 共 ${stages.length}` : '—');
    stageBox.append(stageValue);
    const st = stages[stageIdx];
    if (st) {
      stageBox.append(el('span', 'card-sub',
        `僵尸等级 ${st.zombieLevel} · 陷阱上限 ${st.trapLimit}`));
    }
    statRow.append(stageBox);

    const metalBox = el('div', 'island-stat');
    metalBox.append(el('span', 'island-stat-label', '钢铁'));
    const metalValue = el('span', 'island-stat-value');
    if (island.tutorial) metalValue.append(document.createTextNode(String(island.metal)));
    else {
      metalValue.append(docNumber(island.metal, progressKey(island.configId, 'metal'),
        { configId: island.configId, field: 'metal' }, {}));
    }
    metalBox.append(metalValue);
    statRow.append(metalBox);

    sec.body.append(statRow);
    sec.body.append(el('p', 'hint',
      island.tutorial
        ? '教程岛的进度由游戏按阶段自动换算，这一页对它全部只读。'
        : '改幸存者数会把游戏里的幸存者库存一起同步（两本账必须相等）；峰值只影响阶段判定，改小不会让阶段回退。'));
    return sec.sec;
  }

  function docNumber(current, key, patch, opts) {
    const o = opts || {};
    const pending = form.get(key);
    const input = document.createElement('input');
    input.type = 'number';
    input.min = '0';
    input.step = '1';
    input.className = 'cell-input island-stat-input';
    input.value = String(pending ? pending.value : current);
    input.dataset.dirtyKey = key;
    if (pending) input.classList.add('dirty');
    if (o.disabled) {
      input.disabled = true;
      if (o.hint) input.title = o.hint;
      return input;
    }
    input.addEventListener('input', () => {
      const n = applyInteger(input.value);
      if (n === null) return;
      if (n === current) {
        form.delete(key);
        input.classList.remove('dirty');
      } else {
        form.set(key, Object.assign({}, patch, { value: n }));
        input.classList.add('dirty');
      }
    });
    return input;
  }

  // 阶段切换：只抬「最高幸存者数」这一条高水位，不改当前存活人数。
  // 与 /api/islands/{id}/quests 的 stage 动作同口径，不在前端复算阶段。
  function stageRow(island) {
    const stages = state.detail && state.detail.stages ? state.detail.stages : [];
    if (!stages.length) return null;
    const wrap = el('div', 'stage-switch');
    wrap.append(el('span', 'card-sub', '阶段切换'));
    stages.forEach((st, idx) => {
      const btn = el('button', 'chip' + (idx === state.detail.progress.stageIndex ? ' active' : ''),
        `第 ${idx + 1} 阶段`);
      btn.type = 'button';
      btn.title = `需 ${st.survivorsNeeded} 名幸存者 · 僵尸等级 ${st.zombieLevel}`;
      if (island.tutorial) {
        btn.disabled = true;
        btn.title += '（教程岛不可跳阶段）';
      } else {
        btn.addEventListener('click', () => changeStage(island.configId, idx));
      }
      wrap.append(btn);
    });
    return wrap;
  }

  async function changeStage(configId, stage) {
    const ok = await DI7D.confirm({
      title: '切换阶段',
      body: `把「最高幸存者数」抬到第 ${stage + 1} 阶段的门槛？这只提高水位，不会增减当前存活人数，也不会回退到更低阶段。`,
      confirmText: '切换',
    });
    if (!ok) return;
    try {
      await DI7D.api('PUT', `/api/islands/${encodeURIComponent(configId)}/quests`, { action: 'stage', stage });
      DI7D.toast('阶段已切换', 'ok');
      await loadAll(configId);
    } catch (e) {
      DI7D.toast(e.message, 'err');
    }
  }

  /* ---------- 实时任务 ---------- */

  // 营地尸群组成非法的原因码 → 面向玩家的一句话。
  // 码由服务端玩法层给（game.HordeLegalityIssue），措辞留在前端：
  // 判定属于玩法，说法属于面板（见 docs/运维/控制面板.md §2.6）。
  const HORDE_ISSUE_TEXT = {
    too_few: '尸群数量低于这座岛的下限',
    too_many: '尸群数量超过这座岛的上限',
    missing_kind: '战利品尸群与幸存者尸群必须各至少有一股',
    protected_illegal: '营地保护期内只允许一股不攻打自己营地的战利品尸群',
  };

  // hordeLegalityHint 把合法性结论渲染成一行说明；合法时只报股数与组成。
  //
  // 「移除」是一次只删一条的操作，删完完全可能落在非法组成上；这里如实
  // 说明现状，并告诉玩家服务端下一次进岛检查会自己补回来——面板不替它补，
  // 否则玩家刚删掉的尸群会立刻原地冒出来。
  function hordeLegalityHint() {
    const d = state.detail;
    const lg = d && d.runtime && d.runtime.hordesLegal;
    if (!lg || !lg.applicable) return null;
    const parts = [`战利品 ${lg.loot} 股 · 幸存者 ${lg.survivor} 股`];
    if (lg.legal) {
      parts.push('组成合法');
      const p = el('p', 'hint', parts.join(' · '));
      return p;
    }
    const reason = HORDE_ISSUE_TEXT[lg.issue] || '组成不符合规则';
    const p = el('p', 'hint warn',
      `${parts.join(' · ')} · ${reason}（合法数量 ${lg.minimum}~${lg.maximum} 股）。` +
      '回游戏进岛时服务端会自动补到合法组成，这里不替你补。');
    return p;
  }

  // 三张表的「任务类型」由各自的分组决定，不由服务端文案决定：
  // 服务端只给任务名与时间，「这属于哪一类任务」是面板的分组语义。
  function runtimeRows() {
    const d = state.detail;
    if (!d) return [];
    const rows = [];
    for (const it of d.runtime.hordes) {
      rows.push({ kind: '营地尸群', title: it.title, state: it.state, at: it.at, id: it.id, action: 'horde-remove' });
    }
    for (const it of d.runtime.sides) {
      rows.push({ kind: '侧任务', title: it.title, state: it.state, at: it.at, id: it.id, slot: it.slot, action: 'side-remove' });
    }
    for (const it of d.runtime.events) {
      rows.push({ kind: '限时任务', title: it.title, state: it.state, at: it.at, action: 'event-remove' });
    }
    return rows;
  }

  function runtimeCard(island) {
    const rows = runtimeRows();
    const sec = foldSection('runtime', '实时任务', `${rows.length} 项进行中 · 每 4 秒刷新`);
    if (!rows.length) {
      sec.body.append(DI7D.components.state('empty',
        '这座岛当前没有进行中的任务（营地尸群、侧任务、限时任务都为空）。', { compact: true }));
      // 空列表也可能是不合法：全删光后 0 股低于下限，提示比空白有用。
      const hintEmpty = hordeLegalityHint();
      if (hintEmpty) sec.body.append(hintEmpty);
      return sec.sec;
    }
    const wrap = el('div', 'table-wrap');
    const tbl = el('table', 'tbl edit-tbl');
    tbl.innerHTML = '<thead><tr><th>类型</th><th>任务</th><th>状态</th><th class="num">剩余时间</th><th></th></tr></thead>';
    const tbody = document.createElement('tbody');
    for (const row of rows) {
      const tr = document.createElement('tr');
      tr.append(el('td', null, row.kind));
      tr.append(el('td', null, row.title));
      const stateTd = el('td');
      const tag = el('span', 'tag' + (row.state === '在途' || row.state === '存活' ? ' ok' : ''), row.state);
      stateTd.append(tag);
      tr.append(stateTd);
      const leftTd = el('td', 'num');
      leftTd.textContent = leftText(row.at);
      leftTd.title = row.at ? new Date(row.at).toLocaleString('zh-CN') : '';
      tr.append(leftTd);
      const actTd = el('td', 'num');
      const btn = el('button', 'btn mini', '移除');
      btn.type = 'button';
      btn.disabled = !!island.tutorial;
      if (island.tutorial) btn.title = '教程岛的任务不可从这里移除';
      btn.addEventListener('click', () => removeTask(island.configId, row));
      actTd.append(btn);
      tr.append(actTd);
      tbody.append(tr);
    }
    tbl.append(tbody);
    wrap.append(tbl);
    sec.body.append(wrap);
    const legality = hordeLegalityHint();
    if (legality) sec.body.append(legality);
    sec.body.append(el('p', 'hint',
      '「移除」直接删掉存档里的这条任务实例，客户端下一次轮询就不再显示它。冷却中的侧任务不出现在这里。'));
    return sec.sec;
  }

  async function removeTask(configId, row) {
    const ok = await DI7D.confirm({
      title: '移除任务',
      body: `移除这个${row.kind}「${row.title}」？只删存档里的这一条实例，不影响任务链配置。`,
      confirmText: '移除',
      danger: true,
    });
    if (!ok) return;
    const body = { action: row.action, id: row.id };
    if (row.action === 'side-remove') body.slot = row.slot;
    try {
      await DI7D.api('PUT', `/api/islands/${encodeURIComponent(configId)}/quests`, body);
      DI7D.toast('已移除', 'ok');
      await loadAll(configId);
    } catch (e) {
      DI7D.toast(e.message, 'err');
    }
  }

  /* ---------- 取数 ---------- */

  function renderIsland() {
    const island = state.list.find((it) => it.configId === state.selected);
    refs.body.textContent = '';
    if (!island) {
      refs.title.textContent = '加载中…';
      refs.body.append(DI7D.components.state('empty', '没有选中岛屿', { block: true }));
      return;
    }
    refs.title.textContent = island.name;
    const parts = [`序号 ${island.index}`];
    if (island.tutorial) parts.push('教程岛 · 只读');
    if (island.finished) parts.push('已通关');
    if (island.current) parts.push('当前岛');
    refs.sub.textContent = parts.join(' · ');

    refs.body.append(progressCard(island));
    const sw = stageRow(island);
    if (sw) refs.body.append(sw);
    refs.body.append(runtimeCard(island));

    folds = DI7D.components.folds.mount(refs.body, FOLD_KEY);
  }

  async function loadList() {
    const data = (await DI7D.api('GET', '/api/islands')) || {};
    state.list = data.islands || [];
    state.current = data.current || '';
    if (!state.selected) {
      // 默认落在当前岛：这一页最常看的就是「我现在这座」。
      state.selected = state.current || (state.list[0] && state.list[0].configId) || '';
    }
    rail.setData(railData());
  }

  async function loadDetail(id) {
    if (!id) return;
    try {
      state.detail = await DI7D.api('GET', `/api/islands/${encodeURIComponent(id)}/quests`);
    } catch (e) {
      state.detail = null;
      DI7D.toast(`读取任务失败：${e.message}`, 'err');
    }
    renderIsland();
  }

  async function loadAll(id) {
    if (state.loading) return;
    state.loading = true;
    setStatus('加载中…', 'off');
    try {
      await loadList();
      form.clear();
      await loadDetail(id || state.selected);
      const island = state.list.find((it) => it.configId === state.selected);
      setStatus(island
        ? `${island.name} · 幸存者 ${island.survivors}/${island.goal}`
        : `${state.list.length} 座岛`, 'on');
    } catch (e) {
      setStatus(`读取失败：${e.message}`, 'bad');
      DI7D.toast(e.message, 'err');
    } finally {
      state.loading = false;
    }
  }

  async function saveProgress() {
    const count = form.count();
    if (!count || state.loading) return;
    const patches = [];
    form.each((key, patch) => patches.push([key, patch]));
    const ok = await DI7D.confirm({
      title: '保存岛屿进度',
      body: `将保存 ${patches.length} 项进度。保存前会自动留一份旧数据。`,
      confirmText: '保存',
    });
    if (!ok) return;
    try {
      // 逐项提交：服务端只接受单字段定点更新，中途失败时没写的仍留在脏值里。
      for (const [key, patch] of patches) {
        await DI7D.api('PUT', '/api/islands', patch);
        form.delete(key);
      }
    } catch (e) {
      DI7D.toast('写入失败：' + e.message, 'err');
      return;
    }
    await loadAll(state.selected);
    DI7D.toast('已写入，客户端下次轮询即生效', 'ok');
  }

  function nextIsland() {
    const list = state.list;
    const idx = list.findIndex((it) => it.configId === state.selected);
    if (idx < 0) return null;
    return list[idx + 1] || null;
  }

  async function switchCurrentIsland(id) {
    const island = state.list.find((it) => it.configId === id);
    if (!island || island.current) return;
    const ok = await DI7D.confirm({
      title: '切换当前岛',
      body: `切换到 ${island.name}？客户端下次拉档案会换岛，并按新岛同步幸存者库存。`,
      confirmText: '切换',
    });
    if (!ok) return;
    try {
      await DI7D.api('PUT', '/api/islands/current', { configId: id });
      DI7D.toast('已切换', 'ok');
      await loadAll(id);
    } catch (e) {
      DI7D.toast(e.message, 'err');
    }
  }

  DI7D.page({
    id: 'island-progress',
    title: '岛屿',
    type: 'saves',
    group: '岛屿',
    icon: '⌂',
    desc: '一岛一页：已拯救人数、峰值与阶段、实时任务，教程岛只读',
    order: 10,

    async mount({ body, actions }) {
      form = DI7D.form.create('island-progress');
      state = { list: [], current: '', selected: '', detail: null, loading: false };
      refs = { body };

      const toolbar = el('div', 'toolbar');
      const statusLine = el('span', 'status-line');
      refs.statusDot = el('span', 'dot off');
      refs.statusText = el('span', null, '加载中…');
      statusLine.append(refs.statusDot, refs.statusText);
      toolbar.append(statusLine, el('span', 'spacer'));
      refs.switchBtn = el('button', 'btn mini', '把选中的岛设为当前岛');
      refs.switchBtn.type = 'button';
      refs.switchBtn.addEventListener('click', () => switchCurrentIsland(state.selected));
      toolbar.append(refs.switchBtn);
      body.append(toolbar);

      const layout = el('div', 'island-layout');
      const railWrap = el('aside', 'island-rail-wrap');
      rail = DI7D.components.islandRail.create({ onSelect: (id) => selectIsland(id) });
      railWrap.append(rail.el);

      const main = el('div', 'island-main');
      const card = el('div', 'card island-card');
      const head = el('div', 'card-head island-main-head');
      refs.title = el('h2', null, '加载中…');
      refs.sub = el('span', 'card-sub');
      head.append(refs.title, refs.sub);
      card.append(head);
      refs.body = el('div', 'island-body');
      card.append(refs.body);
      main.append(card);

      layout.append(railWrap, main);
      body.append(layout);

      const reloadBtn = el('button', 'btn', '重新读取');
      reloadBtn.type = 'button';
      reloadBtn.addEventListener('click', () => loadAll(state.selected));
      actions.append(reloadBtn, form.button('保存改动', saveProgress));

      // 展开期间的 4 秒刷新：只重拉运行时，不重绘整页（否则输入框焦点会丢）。
      state.timer = setInterval(async () => {
        if (document.hidden || !state.selected || form.count() > 0) return;
        await loadDetail(state.selected);
      }, 4000);
    },

    async enter() {
      await loadAll('');
    },

    async leave() {
      if (state && state.timer) {
        clearInterval(state.timer);
        state.timer = 0;
      }
    },
  });
})();

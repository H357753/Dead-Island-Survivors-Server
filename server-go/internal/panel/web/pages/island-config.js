// 配置表 · 岛屿页：一整页只显示一座岛，左侧栏列出全部岛屿。
//
// 为什么一岛一页：13 座岛 × 7 个阶段 × 若干奖励行铺在一张表里时，改「第 5 座岛的
// 第 3 阶段奖励」要在长表格里横竖找两遍；一岛一屏之后，侧栏选岛、主区只出现这座岛，
// 视野里没有别的岛的数据。
//
// 五个栏位按 控制台修改方案.md 的顺序：
//   ① 起始钢材     server/islands.json <configId>.startMetal
//   ② 幸存者最大人数 <configId>.goal（原版 RescueSurvivorsGoal，客户端按它算进度）
//   ③ 阶段奖励     <configId>.stages.<i>.campLevelRewards.<j>.amount / numCards
//   ④ 宝箱参数     本岛可用箱子的货架，可拖到⑤；删除卡片=本岛停用
//   ⑤ 尸群奖励     <configId>.rewards + 条目的 chance（多个箱子按概率抽一个）
//
// 改完都需要重启服务端：islands.json 是进程内缓存。同步到客户端的部分由页面顶部的
// 「同步到游戏」状态条接管（起始钢材有对应的 patch 脚本，阶段奖励目前只有服务端读）。
'use strict';

(() => {
  const API = '/api/island-config';
  const FOLD_KEY = 'di7d.island-config.folds';

  let form = null;
  let state = null;
  let refs = null;
  let syncBar = null;
  let rail = null;
  let folds = null;

  // 脏值键：三类改动各用一个前缀，flush 时按前缀分派到不同的 kind。
  const goalKey = (id) => `goal|${id}`;
  const metalKey = (id) => `metal|${id}`;
  const rewardKey = (id, stage, guid, field) => `reward|${id}|${stage}|${guid}|${field}`;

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
    const islands = state.view.islands || [];
    return {
      selected: state.selected,
      islands: islands.map((is) => ({
        configId: is.configId,
        name: is.name,
        index: is.index,
        badge: is.tutorial ? '教程' : (is.current ? '当前' : (is.finished ? '已通关' : '')),
        badgeTone: is.tutorial ? 'warn' : (is.current ? 'ok' : ''),
        meta: `序号 ${is.index}`,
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
    await load(id);
  }

  /* ---------- 渲染 ---------- */

  function renderHead(island) {
    refs.title.textContent = island.name;
    const parts = [`序号 ${island.index}`];
    if (island.tutorial) parts.push('教程岛');
    if (island.finished) parts.push('已通关');
    if (island.current) parts.push('当前岛');
    refs.sub.textContent = parts.join(' · ');
  }

  // 一个数字输入框 + 脏值登记，四类栏位共用这一处逻辑：
  // 各写一份的话，「改回原值要撤销脏标记」这种细节迟早会漏掉一处。
  function numberCell(current, key, patch, opts) {
    const o = opts || {};
    const pending = form.get(key);
    const input = document.createElement('input');
    input.type = 'number';
    input.min = o.min != null ? String(o.min) : '0';
    input.step = '1';
    input.className = 'cell-input';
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

  function foldSection(key, title, hint) {
    const sec = document.createElement('section');
    sec.className = 'fold-sec';
    sec.dataset.fold = key;
    const head = el('div', 'fold-head');
    const h = el('h2', null, title);
    head.append(h);
    if (hint) head.append(el('span', 'card-sub', hint));
    const body = el('div', 'fold-body');
    sec.append(head, body);
    return { sec, body };
  }

  function renderIsland() {
    const island = state.view.island;
    refs.body.textContent = '';
    if (!island) {
      refs.body.append(DI7D.components.state('empty', '没有选中岛屿', { block: true }));
      return;
    }
    renderHead(island);

    // ① 起始钢材 + ② 幸存者最大人数
    const basic = foldSection('basic', '基础参数', '首次进岛发放的钢材与进度上限');
    const basicGrid = el('div', 'island-field-grid');
    const metalField = el('label', 'island-field');
    metalField.append(el('span', null, '起始钢材'));
    metalField.append(numberCell(island.startMetal, metalKey(island.configId),
      { kind: 'startMetal', configId: island.configId },
      island.tutorial
        ? { disabled: true, hint: '教程岛的起始钢材由通关奖励发放，改这里不生效' }
        : {}));
    basicGrid.append(metalField);

    const goalField = el('label', 'island-field');
    goalField.append(el('span', null, '幸存者最大人数'));
    goalField.append(numberCell(island.goal, goalKey(island.configId),
      { kind: 'goal', configId: island.configId }, {}));
    basicGrid.append(goalField);

    basic.body.append(basicGrid);
    basic.body.append(el('p', 'hint',
      '最大人数是这座岛的救援目标数，客户端按它算进度条；改小到低于已救人数不会反向扣人。'
      + '起始钢材只对还没去过的岛生效，已经去过的岛不追溯。'));
    refs.body.append(basic.sec);

    // ③ 阶段奖励
    //
    // 只列**真的有奖励**的阶段。没有奖励的阶段（如教程岛第 2 阶段、Island_11
    // 的单一阶段）不占位置——这类占位只有一句「这一阶段没有阶段奖励」，
    // 既点不了也改不了，纯粹拉长页面。
    // 全岛都没有奖励时整节不渲染，也不进折叠记忆。
    //
    // 注意：块标题里的「第 N 阶段」用的是**原始 stage.index + 1**，不是过滤后的
    // 连续序号。stage.index 是写回路径 stages.<i>.campLevelRewards 的一部分，
    // 重新编号会让用户看着「第 1 阶段」却改到了第 2 个阶段的数据。
    const rewardingStages = island.stages.filter(
      (st) => ((st.rewards || []).length) > 0);
    const stage = rewardingStages.length > 0
      ? foldSection('stages', '阶段奖励',
        `${rewardingStages.length} 个阶段有奖励 · 每个阶段达成进度时发放`)
      : null;
    if (stage) for (const st of rewardingStages) {
      const box = el('div', 'stage-block');
      const head = el('div', 'stage-head');
      head.append(el('b', null, `第 ${st.index + 1} 阶段`));
      head.append(el('span', 'card-sub',
        `需 ${st.survivorsNeeded} 名幸存者 · 僵尸等级 ${st.zombieLevel} · 陷阱上限 ${st.trapLimit}`));
      box.append(head);

      // 每个奖励只有一个「数量」列：原始数据里 amount 与 numCards 是互斥的
      // （资源类填 amount、物品类填 numCards，123 条奖励里没有一条同时非零），
      // 拆成两列会让每行必有一格是 0，看起来像「有一半奖励配错了」。
      // 写入时按该行原本用的字段写回，所以合并只改展示、不改存档语义。
      const tbl = el('table', 'tbl edit-tbl');
      const thead = document.createElement('thead');
      thead.innerHTML = '<tr><th>奖励物品</th><th class="num">数量</th></tr>';
      tbl.append(thead);
      const tbody = document.createElement('tbody');
      for (const rw of st.rewards) {
        const tr = document.createElement('tr');
        // 原始数据里 amount 与 numCards 互斥，据此决定这一格写哪个字段：
        // numCards 非零 → 写 numCards（陷阱/英雄等物品的附带升级卡）；
        // 否则写 amount（金币/宝石等资源）。
        // 两者都为零时无从判断，默认按 amount 处理，并在悬停提示里说明，避免静默改错字段。
        const useCards = rw.numCards > 0;
        const field = useCards ? 'numCards' : 'amount';
        const shown = useCards ? rw.numCards : rw.amount;
        const nameTd = el('td', null, rw.zh || rw.item || rw.guid);
        // 悬停说明这一格改的是哪个字段：合并成单列后，用户看不出自己改的是
        // 「发放数量」还是「附带卡数」，这两者在存档里是两个键。
        nameTd.title = [
          rw.zh && rw.item ? rw.item : '',
          useCards ? '这一格改的是附带升级卡数（numCards）' : '这一格改的是发放数量（amount）',
        ].filter(Boolean).join(' · ');
        tr.append(nameTd);
        const amountTd = el('td', 'num');
        amountTd.append(numberCell(shown, rewardKey(island.configId, st.index, rw.guid, field),
          { kind: 'stageReward', configId: island.configId, stage: st.index, guid: rw.guid, field }, {}));
        tr.append(amountTd);
        tbody.append(tr);
      }
      tbl.append(tbody);
      const wrap = el('div', 'table-wrap');
      wrap.append(tbl);
      box.append(wrap);
      stage.body.append(box);
    }
    if (stage) {
      stage.body.append(el('p', 'hint',
        '「数量」一列按奖励类型取原始数值：物品（陷阱/英雄等）改的是随奖励附带的升级卡数，'
        + '货币与资源改的是发放数量；鼠标停在物品名上会说明这一格对应哪个字段。'
        + '这里改的是服务端发放的数值，改完需重启服务端。'));
      refs.body.append(stage.sec);
    }

    // ③' 教程关卡掉落（仅教程岛）
    //
    // 教程岛 H01–H07 的通关奖励原先硬编码在服务端常量里，界面完全改不了。
    // 现在真值落在 islands.json 的 tutorialStages[]，这里按「阶段奖励」同一套
    // 表格排布逐个关卡渲染：一关一个折叠块，每块一张「物品 / 数量」表。
    // 改的是 WinTutorial 真正发放的值（也是尸群信息弹窗里显示的值），
    // 两边同源，不会出现"界面改了、游戏里没变"。
    if (island.tutorial) {
      const list = island.tutorialStages || [];
      if (list.length) {
        const tut = foldSection('tutorialStages', '教程关卡掉落',
          `${list.length} 个关卡 · 每关打赢时发放，改完需重启服务端`);
        for (const ts of list) {
          const box = el('div', 'stage-block');
          const head = el('div', 'stage-head');
          head.append(el('b', null, ts.name || ts.horde));
          // 只读说明：模型档位与难度文字由别的字段控制，不在这里改。
          head.append(el('span', 'card-sub',
            `模型档 ${ts.hordeLevel} · 难度文字 ${ts.mutationType} · 路程 ${ts.roadPos}`));
          box.append(head);

          if (!(ts.rewards || []).length) {
            box.append(el('div', 'tier-empty', '这一关没有奖励'));
          } else {
            const tbl = el('table', 'tbl edit-tbl');
            const thead = document.createElement('thead');
            thead.innerHTML = '<tr><th>奖励物品</th><th class="num">数量</th></tr>';
            tbl.append(thead);
            const tbody = document.createElement('tbody');
            for (const rw of ts.rewards) {
              const tr = document.createElement('tr');
              // 与阶段奖励同一规则：numCards 非零写 numCards，否则写 amount。
              const useCards = rw.numCards > 0;
              const field = useCards ? 'numCards' : 'amount';
              const shown = useCards ? rw.numCards : rw.amount;
              const nameTd = el('td', null, rw.zh || rw.item || rw.guid);
              nameTd.title = [
                rw.item || '',
                useCards ? '这一格改的是附带升级卡数（numCards）' : '这一格改的是发放数量（amount）',
              ].filter(Boolean).join(' · ');
              tr.append(nameTd);
              const amountTd = el('td', 'num');
              amountTd.append(numberCell(shown,
                rewardKey(island.configId, 'tut' + ts.index, rw.guid, field),
                { kind: 'tutorialStageReward', configId: island.configId, stage: ts.index, guid: rw.guid, field },
                {}));
              tr.append(amountTd);
              tbody.append(tr);
            }
            tbl.append(tbody);
            const wrap = el('div', 'table-wrap');
            wrap.append(tbl);
            box.append(wrap);
          }
          tut.body.append(box);
        }
        tut.body.append(el('p', 'hint',
          '这里的「数量」就是该关打赢后实际发放的数量（金属/金币/幸存者填发放量，箱子填个数）。'
          + '教程岛的金属余额按「已打完各关的金属之和」折算，改这里的金属会同时改变'
          + '岛上显示的可用钢材。模型档与难度文字不在这里改：前者只决定 3D 模型与'
          + '星级指示器，后者只决定弹窗那行难度文字，两者与奖励无关。'));
        refs.body.append(tut.sec);
      }
    }

    // ④⑤ 只在普通岛出现：教程岛的箱子与尸群奖励走固定逻辑
    // （箱子由 WinTutorial 硬编码发放、奖励表只读），在这一页给它一套
    // 「可拖可改」的界面只会让人以为改了有效。整节不渲染，也不进折叠记忆。
    if (!island.tutorial) {
      // ④ 宝箱参数：本岛这一档的爆率与资源区间
      refs.body.append(boxSection(island).sec);

      // ⑤ 尸群奖励：与④同一座岛、同一页——方案要求 ④⑤ 联动，
      // 分两页时只能靠跳转来回确认同一座岛。
      refs.rewardSec = foldSection('rewards', '尸群奖励',
        '从这里接收④拖下来的箱子，按任务类型 × 难度档配置掉落与概率');
      refs.body.append(refs.rewardSec.sec);
    } else {
      // 显式清掉：切岛时 refs 是模块级变量，不清会让 ⑤ 继续渲染到上一座岛的节点里。
      refs.rewardSec = null;
    }

    folds = DI7D.components.folds.mount(refs.body, FOLD_KEY);
    renderRewardsSection();
    // 聚焦请求必须在 folds.mount 之后处理：mount 会按 localStorage 里记的
    // 折叠状态覆盖 open 类，先加会被抹掉——表现就是「点了爆率跳过来，
    // 宝箱参数还是收着的」。所以这里等 mount 完再强制展开并滚动。
    applyPendingBoxFocus();
  }

  /* ---------- 宝箱参数（按岛） ----------

     box_data.json 是**静态数据表**，不是实体：每个箱子有 levels[]，下标就是岛序
     （教程岛 0 … Island_12）。同一个箱子在不同岛的卡数、资源区间、抽卡概率都不同，
     这正是「按岛分档」的含义——箱子开什么由「哪座岛」决定，与玩家是谁无关。

     所以这一栏就是「本岛这一档」的编辑入口：切到哪座岛，看到的全是那个岛的参数。
     levels 只有 1 项的箱子是全岛共用一档，取 levels[0]——与宝箱档位页的
     「单档箱子所有岛共用一格」同一条规则，两处必须一致，否则同一个箱子
     在两个页面看到不同的数。

     读写完全复用现有接口：GET /api/balance 取数、
     PUT /api/balance {kind:'boxCellBulk'} 写入（field 支持
     totalCards / rarities.<i>.pct|min|max / resources.<i>.min|max）。
     不新增接口：这套能力本来就够用。 */
  // 用词跟游戏本地化表 RarityType_*（通用/稀有/史诗/传说）。
  const BOX_RARITY_NAMES = ['通用', '稀有', '史诗', '传说'];

  function levelForIsland(box, islandIndex) {
    const levels = Array.isArray(box.levels) ? box.levels : [];
    if (!levels.length) return null;
    // 单档箱子全岛共用；多档按岛序取，越界夹到最后一档（与 gamedata.Box.LevelFor 同口径）。
    if (levels.length === 1) return { index: 0, level: levels[0], shared: true };
    const idx = Math.min(Math.max(islandIndex, 0), levels.length - 1);
    return { index: idx, level: levels[idx], shared: levels.length === 1 };
  }

  function boxCellKey(guid, levelIndex, field) {
    return `box|${guid}|${levelIndex}|${field}`;
  }

  // 一格可编辑数字。field 直接拼成 boxCellBulk 认的点分路径（rarities.0.pct）。
  // pct 是 0~1 的比例而不是百分数，这里如实标 0~1 并在悬停里说清——
  // 把 3% 写成 3 会让爆率变成 300%。
  function boxNumberInput(box, levelIndex, field, value, opts) {
    const o = opts || {};
    const key = boxCellKey(box.guid, levelIndex, field);
    const pending = form.get(key);
    const input = document.createElement('input');
    input.type = 'number';
    input.min = o.min != null ? String(o.min) : '0';
    input.step = o.step || '1';
    input.className = 'cell-input';
    if (o.width) input.style.width = o.width;
    input.value = String(pending ? pending.value : value);
    input.dataset.dirtyKey = key;
    if (pending) input.classList.add('dirty');
    if (o.title) input.title = o.title;
    input.addEventListener('input', () => {
      const n = Number(input.value);
      if (input.value === '' || !isFinite(n) || n < 0) return;
      if (o.max != null && n > o.max) return;
      if (n === value) {
        form.delete(key);
        input.classList.remove('dirty');
      } else {
        form.set(key, {
          kind: 'boxCellBulk',
          cell: { guid: box.guid, level: levelIndex, field, value: n },
        });
        input.classList.add('dirty');
      }
    });
    return input;
  }

  // boxSection 是④「宝箱参数」：本岛**已启用**的箱子，做成可拖拽的卡片。
  //
  // 交互按方案来：这些卡片是⑤的拖拽源——把某个箱子拖到⑤的档位格上，
  // 就代表「这座岛的尸群会掉这个箱子」。所以④不是「改数字的表」，而是
  // 「本岛可用箱子的货架」：卡片正面给出本岛这一档的产出概览，点「编辑参数」
  // 才展开逐项改（卡数 / 各稀有度爆率 / 资源区间）。
  //
  // 启用语义（方案原话「宝箱可以删除箱子则代表本岛屿不启用，
  // 可以从默认配置中添加某种箱子回来则代表启用」）：
  //   卡片上的「×」= 本岛停用（只写 box_island_enabled.json，参数不动）
  //   「已停用」区点「加回本岛」= 本岛启用
  // 所以启用不是表格里的一个复选框，而是「这张卡片在不在货架上」——
  // 两种表达并存会变成两套开关，用户不知道哪个才算数。
  // boxSection 是④「宝箱参数」：本岛可用的箱子，按**宝箱分类**分组，卡片可拖到⑤。
  //
  // 方案第 18 行：「提供宝箱的自主分类的功能（仅控制台使用且控制台任何与宝箱
  // 有关的地方都必须使用这个）」。所以这一节的分组、色点、名称全部走
  // DI7D.components.boxSources（与「宝箱分类」页同一份数据，含自定义分类与覆盖），
  // 不再按 box_data 的名字前缀或「启用/停用」自己分块。
  //
  // 交互按方案：卡片是⑤的拖拽源；卡片「×」= 本岛停用（收进「已停用」），
  // 「加回本岛」= 启用。停用只是 box_island_enabled.json 的一层覆盖，
  // box_data.json 的参数不动。
  function boxSection(island) {
    const sec = foldSection('boxes', '宝箱参数',
      island ? `第 ${island.index + 1} 号岛可用的箱子（按宝箱分类，可拖到下方尸群奖励）`
        : '按岛配置箱子产出');
    const boxes = (state.balanceBoxes || []).filter((b) => !b.noise);
    if (!boxes.length) {
      sec.body.append(DI7D.components.state('empty',
        '没有读到箱子数据（box_data.json）。', { compact: true }));
      return sec;
    }
    const islandIndex = island ? island.index : 0;

    // 分类是全局的（跨岛同一套），而「启用」是按岛的：两者是不同维度，
    // 所以先按分类分组，组内再按本岛启用状态分成货架与停用两拨。
    const src = DI7D.components.boxSources;
    const catOf = (guid) => (src.category(guid) || {}).key || '';
    const labelOf = (guid) => src.label(guid) || '未分类';
    const colorOf = (guid) => (src.categories.find((c) => c.key === catOf(guid)) || {}).color || '';

    /* 顺序以「宝箱分类」接口的顺序为唯一所有者，前端不自己排。
       为什么不能直接用作页面数据的顺序：这一节的箱子来自 /api/balance
       （要它的卡数/爆率/资源），而那个接口按**配置名**排（Giant/Gold/Magic/
       Silver/Super），与宝箱分类的顺序毫无关系——直接用它就会出现
       「看板是 普通→特级→皇家→豪华→高级，这里却是 高级→特级→豪华→普通→皇家」。
       所以拿 boxSources.list 的顺序当权威，用它给 balanceBoxes 重新定序。
       也不能用 localeCompare：服务端按 Unicode 码点排中文，JS 按拼音排，
       两套算法对这几个名字的结果正好相反。 */
    const rankBySource = new Map(src.list.map((it, i) => [it.configId, i]));
    const sorted = boxes.slice().sort((a, b) => {
      const ra = rankBySource.has(a.guid) ? rankBySource.get(a.guid) : Number.MAX_SAFE_INTEGER;
      const rb = rankBySource.has(b.guid) ? rankBySource.get(b.guid) : Number.MAX_SAFE_INTEGER;
      return ra - rb;
    });

    // 「默认隐藏」标签（宝箱分类页里打的）：打了标签的分类在**货架**上默认不列，
    // 与宝箱页「加入手提箱」下拉的行为一致。但「已停用」区不隐藏——
    // 那里要能被加回，隐藏起来就找不到了。
    const hideCat = (guid) => src.isHidden(guid);
    const enabled = sorted.filter((b) => boxEnabled(b.guid) && !hideCat(b.guid));
    const enabledHidden = sorted.filter((b) => boxEnabled(b.guid) && hideCat(b.guid));
    const disabled = sorted.filter((b) => !boxEnabled(b.guid));

    sec.body.append(el('p', 'hint',
      '分组与色点来自「宝箱分类」页（全站同一套）。把卡片拖到下方「尸群奖励」的档位格里，'
      + '就代表这座岛的尸群会掉这个箱子。卡片右上「×」= 本岛不启用（参数保留，可加回）。'));

    // 货架：按分类分块。
    const shelf = el('div', 'box-shelf-root');
    if (!enabled.length) {
      shelf.append(DI7D.components.state('empty',
        '本岛还没有启用任何箱子。从下方「已停用」里加回一个。', { compact: true }));
    }
    for (const [key, list] of groupByCat(enabled, catOf)) {
      const block = el('div', 'box-cat-block');
      const head = el('div', 'box-cat-head');
      const dot = el('span', 'cat-dot');
      dot.style.setProperty('--dot-color', colorOf(list[0].guid) || '#9e9e9e');
      head.append(dot, el('b', null, key ? labelOf(list[0].guid) : '未分类'));
      head.append(el('span', 'count', String(list.length)));
      block.append(head);
      const cards = el('div', 'box-shelf');
      for (const box of list) cards.append(boxCard(box, islandIndex));
      block.append(cards);
      shelf.append(block);
    }
    sec.body.append(shelf);

    // 打了「默认隐藏」标签的分类默认收起，给一个展开入口（与宝箱页同一套说法），
    // 否则用户会在宝箱分类页设了隐藏、来这里却找不到那个箱子。
    if (enabledHidden.length) {
      const more = el('details', 'box-hidden-cat');
      more.append(el('summary', null,
        `显示隐藏分类的箱子（${enabledHidden.length}）· 这些分类在「宝箱分类」页打了「默认隐藏」标签`));
      // 这里的卡片没有分类块包裹（整块就是一个折叠区），所以用多列网格，
      // 不能用货架那套「块内单列」的样式，否则几十个箱子会竖成一条长带。
      const inner = el('div', 'box-plain-grid');
      for (const box of enabledHidden) inner.append(boxCard(box, islandIndex));
      more.append(inner);
      sec.body.append(more);
    }

    // 已停用：也按分类分组，这样「加回」时能顺着同样的分类找。
    // 收进 <details>：常态下没人需要看几十个停用箱子，但方案要求它能被加回。
    const vault = el('details', 'box-vault');
    vault.append(el('summary', null, `已停用的箱子（${disabled.length}）· 点开可加回本岛`));
    if (!disabled.length) {
      vault.append(el('p', 'hint', '没有停用的箱子——本岛全部启用。'));
    } else {
      for (const [key, list] of groupByCat(disabled, catOf)) {
        const block = el('div', 'box-cat-block');
        const head = el('div', 'box-cat-head');
        const dot = el('span', 'cat-dot');
        dot.style.setProperty('--dot-color', colorOf(list[0].guid) || '#9e9e9e');
        head.append(dot, el('b', null, key ? labelOf(list[0].guid) : '未分类'));
        head.append(el('span', 'count', String(list.length)));
        block.append(head);
        const rows = el('div', 'box-vault-list');
        for (const box of list) rows.append(vaultRow(box, islandIndex));
        block.append(rows);
        vault.append(block);
      }
    }
    sec.body.append(vault);
    return sec;
  }

  // groupByCat 按分类分组，保持传入顺序（调用方已按分类表顺序排过）。
  function groupByCat(list, catOf) {
    const map = new Map();
    for (const it of list) {
      const k = catOf(it.guid);
      if (!map.has(k)) map.set(k, []);
      map.get(k).push(it);
    }
    return map;
  }

  // boxCard 是本岛启用的一个箱子。整卡可拖拽，dataTransfer 里带 guid——
  // 与奖励池物品用同一套拖拽协议，⑤的档位格不必为「来自④」写第二条分支。
  function boxCard(box, islandIndex) {
    const picked = levelForIsland(box, islandIndex);
    const card = el('div', 'box-card');
    card.dataset.guid = box.guid;
    card.draggable = true;
    card.title = '拖到下方尸群奖励的档位格，让这座岛的尸群掉这个箱子';

    // dragstart 必须把 guid 写进 dataTransfer：只设 draggable=true 只能让浏览器
    // 画出拖拽影像，落点那边 getData() 拿到的是空串，于是 addToTier 直接 return——
    // 表现就是「拖过去毫无反应」。三个 MIME 都写，与 itemPicker/classifyBoard 同协议。
    card.addEventListener('dragstart', (ev) => {
      if (!ev.dataTransfer) return;
      ev.dataTransfer.setData('text/plain', box.guid);
      ev.dataTransfer.setData('application/x-di7d-item', box.guid);
      ev.dataTransfer.effectAllowed = 'copy';
    });

    const head = el('div', 'box-card-head');
    head.append(el('b', 'box-card-name', box.zh || box.name));
    const del = el('button', 'btn mini box-card-remove', '×');
    del.type = 'button';
    del.title = '本岛不启用这个箱子（参数保留，可从下方「已停用」加回）';
    del.addEventListener('click', (ev) => {
      ev.stopPropagation();
      setBoxEnabled(box.guid, false);
    });
    head.append(del);
    card.append(head);

    const meta = el('div', 'card-sub');
    // 分类徽标走全局组件，与「宝箱分类」页/银行/箱子页显示的是同一份。
    const badge = DI7D.components.boxSources.badge(box.guid);
    if (badge) meta.append(DI7D.h(badge));
    meta.append(document.createTextNode([
      picked ? (picked.shared ? '全岛共用一档' : `第 ${picked.index + 1} 档`) : '',
      box.openType === 0 ? '需解锁' : '立即打开',
      box.hoursToOpen ? `${box.hoursToOpen} 小时` : '',
    ].filter(Boolean).join(' · ')));
    card.append(meta);

    // 正面只给三个「一眼能比」的数，逐项编辑收进展开区。
    if (picked) {
      const brief = el('div', 'box-card-brief');
      brief.append(briefItem('卡数', String(picked.level.totalCards)));
      const pcts = (picked.level.rarities || [])
        .map((r) => `${BOX_RARITY_NAMES[r.rarity] || r.rarity} ${r.pct}`);
      brief.append(briefItem('爆率', pcts.length ? pcts.join(' / ') : '—'));
      const res = (picked.level.resources || [])
        .map((r) => `${r.zh || r.item} ${r.min}~${r.max}`);
      brief.append(briefItem('资源', res.length ? res.join(' / ') : '—'));
      card.append(brief);
    }

    const editBtn = el('button', 'btn mini box-card-edit', '编辑参数');
    editBtn.type = 'button';
    editBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const next = card.nextElementSibling;
      if (next && next.classList.contains('box-editor')) {
        next.remove();
        return;
      }
      card.after(boxEditor(box, islandIndex, picked));
    });
    card.append(editBtn);
    return card;
  }

  function briefItem(label, value) {
    const wrap = el('div', 'box-brief-item');
    wrap.append(el('span', 'box-brief-label', label));
    wrap.append(el('span', 'box-brief-value', value));
    return wrap;
  }

  // boxEditor 是逐项参数编辑区。拆出来是为了让卡片正面保持「可拖、可扫」：
  // 36 张卡片各带一堆输入框会把页面撑成一张没法浏览的表。
  function boxEditor(box, islandIndex, picked) {
    const wrap = el('div', 'box-editor');
    if (!picked) {
      wrap.append(el('p', 'hint', '这个箱子没有档位数据。'));
      return wrap;
    }
    const grid = el('div', 'box-editor-grid');

    const cardField = el('label', 'box-field');
    cardField.append(el('span', null, '卡数'));
    cardField.append(boxNumberInput(box, picked.index, 'totalCards', picked.level.totalCards,
      { title: '这一档开出多少张卡' }));
    grid.append(cardField);

    const byRarity = new Map();
    for (const r of picked.level.rarities || []) byRarity.set(r.rarity, r);
    for (const v of [0, 1, 2, 3]) {
      const hit = byRarity.get(v);
      const f = el('label', 'box-field');
      const dot = el('span', 'rarity-dot');
      dot.style.setProperty('--rarity-color', `var(--r${v})`);
      f.append(dot, el('span', null, BOX_RARITY_NAMES[v]));
      if (!hit) {
        f.append(el('span', 'muted', '—'));
        f.title = `这一档没有配置「${BOX_RARITY_NAMES[v]}」的抽卡规则`;
      } else {
        f.append(boxNumberInput(box, picked.index, `rarities.${indexOfRarity(picked.level, v)}.pct`, hit.pct,
          { step: '0.0001', max: 1, title: `每张卡命中${BOX_RARITY_NAMES[v]}的比例（0~1）`, width: '76px' }));
        f.title = `开出 ${hit.min}~${hit.max} 张`;
      }
      grid.append(f);
    }

    (picked.level.resources || []).forEach((r, ri) => {
      const f = el('label', 'box-field');
      f.append(el('span', null, r.zh || r.item || '资源'));
      f.append(boxNumberInput(box, picked.index, `resources.${ri}.min`, r.min,
        { title: '最少给多少', width: '68px' }));
      f.append(el('span', 'muted', '~'));
      f.append(boxNumberInput(box, picked.index, `resources.${ri}.max`, r.max,
        { title: '最多给多少', width: '68px' }));
      grid.append(f);
    });

    wrap.append(grid);
    wrap.append(el('p', 'hint',
      '爆率填 0~1 的比例（0.03 表示 3%）。改完点右上「保存改动」并重启服务端。'));
    return wrap;
  }

  // vaultRow 是「已停用」里的一个箱子：「加回本岛」= 启用。
  function vaultRow(box, islandIndex) {
    const row = el('div', 'box-vault-row');
    row.dataset.guid = box.guid;
    row.append(el('span', 'box-vault-name', box.zh || box.name));
    const picked = levelForIsland(box, islandIndex);
    row.append(el('span', 'card-sub',
      picked ? (picked.shared ? '全岛共用一档' : `第 ${picked.index + 1} 档`) : ''));
    const add = el('button', 'btn mini', '加回本岛');
    add.type = 'button';
    add.addEventListener('click', () => setBoxEnabled(box.guid, true));
    row.append(add);
    return row;
  }

  // boxEnabled 取「该箱子在本岛是否启用」。视图缺项按启用算
  // （后端默认启用，缺项只可能是新加的箱子）。
  function boxEnabled(guid) {
    const map = (state.view && state.view.boxEnabled) || {};
    return map[guid] !== false;
  }

  // setBoxEnabled 改某个箱子在本岛的启用状态。
  //
  // 立即写而不是攒脏值：这是「货架上有没有这个东西」的结构性改动，
  // 用户点完就要看到卡片消失/出现；攒到保存时再写会让人以为没生效。
  // 写成功后重绘④（卡片进出货架）与⑤（停用的箱子要被划掉且不参与抽签）。
  async function setBoxEnabled(guid, enabled) {
    try {
      const res = await DI7D.api('PUT', '/api/box-islands', {
        guid, island: state.view.island.index, enabled,
      });
      // 写接口的信封是 {changed, backup, data}，覆盖层在 res.data 里；
      // 取错一层会让 disabled 永远是 {}，表现就是「点了删除卡片不消失」。
      const disabled = (res && res.data && res.data.disabled) || {};
      const idx = state.view.island.index;
      state.view.boxEnabled[guid] = !(disabled[guid] || []).includes(idx);
      DI7D.toast(enabled ? '已在本岛启用' : '已从本岛移除（参数保留）', 'ok');
      // renderIsland 会把 refs.body 整个清空重建，旧的 rewardSec/refs 全部失效，
      // 所以它内部会重新赋 refs.rewardSec 并重渲染⑤——这里不要再自己碰旧节点。
      renderIsland();
    } catch (e) {
      DI7D.toast(e.message, 'err');
      renderIsland();
    }
  }

  // renderRewardsSection 把⑤交给 island-rewards 组件渲染。
  function renderRewardsSection() {
    if (!refs.rewardSec || !state.view || !state.view.island) return;
    DI7D.components.islandRewards.mount(refs.rewardSec.body, {
      islandConfigId: state.view.island.configId,
      view: state.view,
      onSaved: () => setStatus(`${state.view.island.name} · 奖励已保存`, 'on'),
    });
  }

  /* applyPendingBoxFocus 处理「从尸群奖励页点『改本岛爆率』跳过来」的定位请求。

     三件事必须按顺序做，顺序错了就等于没做：
       1. 展开「宝箱参数」这一节——它就是收着的，滚动到的是空壳；
       2. 给目标行加高亮，用户才知道哪一行是刚点的那个箱子；
       3. 滚动到视野中央，而不是顶部：36 行里滚到顶容易让人以为停在了第一行。
     聚焦是一次性请求，读完就清掉：留着一个高亮行只会让人以为出错了。 */
  function applyPendingBoxFocus() {
    const focus = sessionStorage.getItem('di7d.island-config.focusBox');
    if (!focus) return;
    sessionStorage.removeItem('di7d.island-config.focusBox');
    const sec = refs.body.querySelector('[data-fold="boxes"]');
    if (!sec) return;
    // 走组件接口而不是直接加 class：setOpen 会把状态写回 localStorage，
    // 下次进来才记得「上次是被聚焦展开的」，不会突然又收起来。
    if (folds && typeof folds.setOpen === 'function') folds.setOpen('boxes', true);
    else sec.classList.add('open');
    const row = sec.querySelector(`tr[data-guid="${CSS.escape(focus)}"]`);
    if (!row) return;
    row.classList.add('focus-row');
    requestAnimationFrame(() => row.scrollIntoView({ block: 'center', behavior: 'smooth' }));
    setTimeout(() => row.classList.remove('focus-row'), 3000);
  }

  // rarities 数组里某一档的下标。后端按数组下标定位，所以必须回查真实位置，
  // 不能拿 rarity 值当下标——数据里可能缺档（比如只有 1/2/3 没有 0）。
  function indexOfRarity(level, rarity) {
    const list = level.rarities || [];
    for (let i = 0; i < list.length; i++) {
      if (list[i].rarity === rarity) return i;
    }
    return -1;
  }

  /* ---------- 取数与保存 ---------- */

  async function load(configId) {
    if (state.loading) return;
    state.loading = true;
    setStatus('加载中…', 'off');
    refs.reloadBtn.disabled = true;
    try {
      const q = configId ? `?configId=${encodeURIComponent(configId)}` : '';
      const view = (await DI7D.api('GET', API + q)) || {};
      state.view = view;
      state.selected = view.island ? view.island.configId : view.current || '';
      // 宝箱数据与岛屿配置分属两张表、两个接口：岛屿那张表里没有箱子档位，
      // 所以这里并行拉一次 /api/balance 的 boxes 部分。
      // 拉到失败不让整页失败——宝箱参数只是一节，岛屿配置照常可用。
      try {
        const bal = (await DI7D.api('GET', '/api/balance')) || {};
        state.balanceBoxes = bal.boxes || [];
      } catch (e) {
        state.balanceBoxes = [];
      }
      // 宝箱分类是全局缓存，④ 的分组依赖它；取失败不让整页失败——
      // 没有分类时 ④ 会全部落到「未分类」，仍可操作。
      // 必须 force 刷新：分类的顺序/名称/颜色/隐藏标签都可能刚在「宝箱分类」页改过，
      // 命中旧缓存会让④显示上一个顺序（用户会以为排序没生效）。
      try { await DI7D.components.boxSources.load(true); } catch (e) { /* 无分类也能用 */ }
      // 重新读取等于以磁盘为准，未保存的输入作废。
      form.clear();
      rail.setData(railData());
      renderIsland();
      setStatus(`${view.islands.length} 座岛`, 'on');
    } catch (e) {
      setStatus(`读取失败：${e.message}`, 'bad');
      DI7D.toast(e.message, 'err');
    } finally {
      state.loading = false;
      refs.reloadBtn.disabled = false;
    }
  }

  // 改动分两条路提交：
  //   岛屿自身字段（goal/startMetal/stageReward）→ PUT /api/island-config 逐条；
  //   宝箱参数（boxCellBulk）→ 攒成一次 PUT /api/balance，因为它是「一组格子」语义，
  //   逐格发会有几十次往返，中途失败还会留下半截矩阵。
  // 两类混在一页里，所以这里按 kind 分流后各自收口，任一路失败都停下并保留未写的脏值。
  async function flushDirty() {
    const singles = [];
    const boxCells = [];
    const boxKeys = [];
    form.each((key, patch) => {
      if (patch.kind === 'boxCellBulk') {
        boxCells.push(patch.cell);
        boxKeys.push(key);
      } else {
        singles.push([key, patch]);
      }
    });
    let failure = null;
    for (const [key, patch] of singles) {
      try {
        await DI7D.api('PUT', API, patch);
        form.delete(key);
      } catch (e) {
        failure = e;
        break;
      }
    }
    if (!failure && boxCells.length) {
      try {
        await DI7D.api('PUT', '/api/balance', { kind: 'boxCellBulk', boxCells });
        for (const key of boxKeys) form.delete(key);
      } catch (e) {
        failure = e;
      }
    }
    refs.body.querySelectorAll('[data-dirty-key]').forEach((node) => {
      node.classList.toggle('dirty', form.has(node.dataset.dirtyKey));
    });
    if (failure) throw failure;
  }

  async function save() {
    const count = form.count();
    if (!count || state.loading) return;
    const ok = await DI7D.confirm({
      title: '保存岛屿配置',
      body: `将保存 ${count} 处改动。保存前会自动留一份旧数据，改完需重启服务端才生效。`,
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
    await load(state.selected);
  }

  DI7D.page({
    id: 'island-config-detail',
    title: '岛屿',
    type: 'config',
    group: '岛屿',
    icon: '⊞',
    desc: '一岛一页：起始钢材、幸存者最大人数、各阶段奖励，改完需重启服务端',
    order: 10,

    async mount({ body, actions }) {
      form = DI7D.form.create('island-config-detail');
      state = { view: null, selected: '', loading: false, balanceBoxes: [] };
      refs = { body };

      const layout = el('div', 'island-layout');
      const railWrap = el('aside', 'island-rail-wrap');
      rail = DI7D.components.islandRail.create({ onSelect: (id) => selectIsland(id) });
      railWrap.append(rail.el);
      refs.railWrap = railWrap;

      const main = el('div', 'island-main');
      const head = el('div', 'card-head island-main-head');
      refs.title = el('h2', null, '加载中…');
      refs.sub = el('span', 'card-sub');
      head.append(refs.title, refs.sub);
      const card = el('div', 'card island-card');
      card.append(head);
      refs.body = el('div', 'island-body');
      card.append(refs.body);
      main.append(card);

      layout.append(railWrap, main);

      // 顺序固定：状态行 → 同步条 → 岛屿主体。三块都用 append 依次落位，
      // 不再事后 insertBefore 调位置——两种写法混用时，任何一块后加都会跑到末尾。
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
        dirtyHint: () => (form.count() ? `${form.count()} 处岛屿配置` : ''),
        onDone: () => load(state.selected),
      });

      body.append(layout);

      refs.reloadBtn = el('button', 'btn');
      refs.reloadBtn.type = 'button';
      refs.reloadBtn.textContent = '重新读取';
      refs.reloadBtn.addEventListener('click', () => load(state.selected));
      actions.append(refs.reloadBtn, form.button('保存改动', save));
    },

    async enter() {
      await load('');
      await syncBar.load();
      syncBar.startPoll();
    },

    async leave() {
      syncBar.stop();
    },
  });
})();
